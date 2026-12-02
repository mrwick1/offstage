package mirror

import (
	"context"
	"fmt"
	"image"
	"os"
	"runtime"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/hexadecimil/offstage/internal/headless"
	"github.com/hexadecimil/offstage/internal/registry"
	"github.com/hexadecimil/offstage/internal/screen"
	"github.com/hexadecimil/offstage/internal/session"
	"golang.org/x/sys/windows"
)

var (
	user32 = windows.NewLazySystemDLL("user32.dll")
	gdi32  = windows.NewLazySystemDLL("gdi32.dll")
)

type rect struct{ left, top, right, bottom int32 }

type paintStruct struct {
	dc       uintptr
	erase    int32
	area     rect
	restore  int32
	update   int32
	reserved [32]byte
}

type windowClass struct {
	style    uint32
	proc     uintptr
	extra    [2]int32
	instance windows.Handle
	icon     uintptr
	cursor   uintptr
	brush    uintptr
	menu     *uint16
	name     *uint16
}

type message struct {
	window         uintptr
	id             uint32
	wparam, lparam uintptr
	time           uint32
	point          [2]int32
	private        uint32
}

type bitmapHeader struct {
	size          uint32
	width, height int32
	planes, bits  uint16
	compression   uint32
	imageSize     uint32
	xPels, yPels  int32
	colorsUsed    uint32
	colorsNeeded  uint32
}

type frame struct {
	header bitmapHeader
	pixels []byte
}

const frameReady = 0x8001 // WM_APP + 1

// Run shows a read-only preview of a Chrome page on the user's desktop.
func Run(rec *registry.Screen, opts Options) int {
	if err := runWindows(rec, opts); err != nil {
		if opts.Log != nil {
			opts.Log("mirror: %v", err)
		}
		return ExitError
	}
	return ExitClosed
}

func runWindows(rec *registry.Screen, opts Options) error {
	if !rec.Headed || !screen.Alive(rec) {
		return fmt.Errorf("mirror needs a live Windows headed Chrome screen")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	b, err := headless.Attach(ctx, rec.DebugPort, rec.DebugPID, rec.Width, rec.Height)
	cancel()
	if err != nil {
		return err
	}
	defer b.Detach()
	cast, err := b.StartScreencast()
	if err != nil {
		return err
	}
	defer cast.Stop()

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	img, err := b.Capture(false)
	if err != nil {
		return fmt.Errorf("capture the first mirror frame: %w", err)
	}
	var latest atomic.Pointer[frame]
	latest.Store(toBitmap(img))
	invalidate := user32.NewProc("InvalidateRect")
	defWindowProc := user32.NewProc("DefWindowProcW")
	postQuit := user32.NewProc("PostQuitMessage")
	callback := syscall.NewCallback(func(hwnd, msg, wparam, lparam uintptr) uintptr {
		switch msg {
		case 0x0002: // WM_DESTROY
			postQuit.Call(0)
		case 0x000f: // WM_PAINT
			paint(hwnd, latest.Load())
		case frameReady:
			invalidate.Call(hwnd, 0, 0)
		default:
			result, _, _ := defWindowProc.Call(hwnd, msg, wparam, lparam)
			return result
		}
		return 0
	})
	var module windows.Handle
	if err := windows.GetModuleHandleEx(2, nil, &module); err != nil {
		return err
	}
	class := windows.StringToUTF16Ptr("OffstageChromeMirror")
	arrow, _, _ := user32.NewProc("LoadCursorW").Call(0, 32512) // IDC_ARROW
	wc := windowClass{style: 3, proc: callback, instance: module, cursor: arrow, name: class}
	if atom, _, err := user32.NewProc("RegisterClassW").Call(uintptr(unsafe.Pointer(&wc))); atom == 0 {
		return fmt.Errorf("register mirror window: %w", err)
	}
	defer user32.NewProc("UnregisterClassW").Call(uintptr(unsafe.Pointer(class)), uintptr(module))

	title := windows.StringToUTF16Ptr("Offstage · " + rec.Name + " · Read-only")
	const useDefault = 0x80000000
	hwnd, _, err := user32.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)),
		0x00cf0000, useDefault, useDefault, uintptr(min(rec.Width+16, 1100)), uintptr(min(rec.Height+39, 800)),
		0, 0, uintptr(module), 0)
	if hwnd == 0 {
		return fmt.Errorf("create mirror window: %w", err)
	}
	defer user32.NewProc("DestroyWindow").Call(hwnd)
	user32.NewProc("ShowWindow").Call(hwnd, 4) // SW_SHOWNOACTIVATE
	user32.NewProc("UpdateWindow").Call(hwnd)
	pid := os.Getpid()
	start, err := session.ProcStart(pid)
	if err != nil {
		return err
	}
	if err := screen.WriteMirror(rec.Name, screen.MirrorState{PID: pid, PIDStart: start}); err != nil {
		return err
	}
	defer os.Remove(screen.MirrorPath(rec.Name))

	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(time.Second / time.Duration(min(max(opts.FPS, 1), 30)))
		defer ticker.Stop()
		post := user32.NewProc("PostMessageW")
		var previous *image.RGBA
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
			}
			img, err := cast.Capture(false)
			if err != nil {
				if !b.Alive() || !screen.Alive(rec) {
					post.Call(hwnd, 0x0010, 0, 0) // WM_CLOSE
					return
				}
				continue
			}
			if previous == img {
				continue
			}
			previous = img
			latest.Store(toBitmap(img))
			post.Call(hwnd, frameReady, 0, 0)
		}
	}()
	defer func() { close(stop); <-done }()
	var msg message
	getMessage := user32.NewProc("GetMessageW")
	dispatch := user32.NewProc("DispatchMessageW")
	for {
		value, _, err := getMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		switch int32(value) {
		case -1:
			return fmt.Errorf("read mirror messages: %w", err)
		case 0:
			return nil
		}
		dispatch.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

func toBitmap(img *image.RGBA) *frame {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	pixels := make([]byte, w*h*4)
	for y := range h {
		src := img.Pix[y*img.Stride : y*img.Stride+w*4]
		dst := pixels[y*w*4 : (y+1)*w*4]
		for x := 0; x < len(src); x += 4 {
			dst[x], dst[x+1], dst[x+2] = src[x+2], src[x+1], src[x]
		}
	}
	return &frame{header: bitmapHeader{size: 40, width: int32(w), height: -int32(h), planes: 1, bits: 32}, pixels: pixels}
}

func paint(hwnd uintptr, frame *frame) {
	var ps paintStruct
	dc, _, _ := user32.NewProc("BeginPaint").Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	defer user32.NewProc("EndPaint").Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	var area rect
	user32.NewProc("GetClientRect").Call(hwnd, uintptr(unsafe.Pointer(&area)))
	brush, _, _ := gdi32.NewProc("GetStockObject").Call(4) // BLACK_BRUSH
	user32.NewProc("FillRect").Call(dc, uintptr(unsafe.Pointer(&area)), brush)
	if frame == nil || area.right == 0 || area.bottom == 0 {
		return
	}
	width, height := frame.header.width, -frame.header.height
	w, h := area.right, area.bottom
	if w*height > h*width {
		w = h * width / height
	} else {
		h = w * height / width
	}
	gdi32.NewProc("StretchDIBits").Call(dc, uintptr((area.right-w)/2), uintptr((area.bottom-h)/2), uintptr(w), uintptr(h),
		0, 0, uintptr(width), uintptr(height), uintptr(unsafe.Pointer(&frame.pixels[0])),
		uintptr(unsafe.Pointer(&frame.header)), 0, 0x00cc0020) // DIB_RGB_COLORS, SRCCOPY
}
