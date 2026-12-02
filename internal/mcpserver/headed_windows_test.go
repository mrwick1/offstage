package mcpserver

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/hexadecimil/offstage/internal/registry"
	"github.com/hexadecimil/offstage/internal/screen"
	"golang.org/x/sys/windows"
)

func TestWindowsHeadedMirror(t *testing.T) {
	exe := os.Getenv("OFFSTAGE_TEST_WINDOWS_EXE")
	if exe == "" {
		t.Skip("set OFFSTAGE_TEST_WINDOWS_EXE to a Windows build in a dedicated interactive test session")
	}
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Setenv("TMP", t.TempDir())
	cs := connect(t)
	mustCall(t, cs, "screen_create", map[string]any{"kind": "windows-chrome", "name": "mirror-test", "size": "640x480"})
	rec, err := registry.Load("hc-mirror-test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if screen.Alive(rec) {
			mustCall(t, cs, "screen_destroy", map[string]any{"screen": rec.Name})
		}
	})

	args := map[string]any{"screen": rec.Name}
	mustCall(t, cs, "chrome_navigate", map[string]any{"screen": rec.Name,
		"url": "data:text/html,<body style='background:steelblue;color:white'><button style='position:absolute;top:8px;left:8px' onclick=\"document.body.style.background='lime'\">Click me</button>"})
	if result := text(mustCall(t, cs, "snapshot", args)); !strings.Contains(result, "Click me") {
		t.Fatalf("snapshot did not find button: %s", result)
	}

	const wmClose = 0x0010
	user32 := windows.NewLazySystemDLL("user32.dll")
	findWindow := user32.NewProc("FindWindowW")
	foreground := user32.NewProc("GetForegroundWindow")
	title := windows.StringToUTF16Ptr("Offstage · " + rec.Name + " · Read-only")
	before, _, _ := foreground.Call()
	openMirror := func() {
		cmd := exec.Command(exe, "mirror", rec.Name)
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("offstage mirror: %v: %s", err, output)
		}
	}
	openMirror()
	defer screen.StopMirror(rec.Name)
	hwnd, _, _ := findWindow.Call(0, uintptr(unsafe.Pointer(title)))
	if visible, _, _ := user32.NewProc("IsWindowVisible").Call(hwnd); visible == 0 {
		t.Fatal("mirror window is missing or hidden")
	}
	waitForMirrorPixel(t, hwnd, 0x00b48246) // steelblue in COLORREF byte order
	mustCall(t, cs, "click", map[string]any{"screen": rec.Name, "x": 20, "y": 20})
	waitForMirrorPixel(t, hwnd, 0x0000ff00) // lime
	if after, _, _ := foreground.Call(); before != after {
		t.Fatalf("mirror opening changed foreground from %x to %x", before, after)
	}
	if ok, _, err := user32.NewProc("PostMessageW").Call(hwnd, wmClose, 0, 0); ok == 0 {
		t.Fatal(err)
	}
	deadline := time.Now().Add(8 * time.Second)
	for _, live := screen.ReadMirror(rec.Name); live; _, live = screen.ReadMirror(rec.Name) {
		if time.Now().After(deadline) {
			t.Fatal("mirror did not close")
		}
		time.Sleep(50 * time.Millisecond)
	}
	mustCall(t, cs, "screenshot", args)
	openMirror()
	mustCall(t, cs, "screen_destroy", args)
	if screen.Alive(rec) {
		t.Fatal("Chrome survived screen_destroy")
	}
	if _, live := screen.ReadMirror(rec.Name); live {
		t.Fatal("mirror survived screen_destroy")
	}
	if profiles, err := filepath.Glob(filepath.Join(os.TempDir(), screen.ProfilePrefix(rec.Name)+"*")); err != nil || len(profiles) > 0 {
		t.Fatalf("profiles remain: %v (%v)", profiles, err)
	}
}

func waitForMirrorPixel(t *testing.T, hwnd uintptr, want uint32) {
	t.Helper()
	user32 := windows.NewLazySystemDLL("user32.dll")
	getDC := user32.NewProc("GetDC")
	releaseDC := user32.NewProc("ReleaseDC")
	getPixel := windows.NewLazySystemDLL("gdi32.dll").NewProc("GetPixel")
	deadline := time.Now().Add(8 * time.Second)
	for {
		dc, _, _ := getDC.Call(hwnd)
		pixel, _, _ := getPixel.Call(dc, 200, 200)
		releaseDC.Call(hwnd, dc)
		// Chrome encodes live screencast frames as JPEG. Allow rounding in each channel.
		if pixel != 0xffffffff && closeColor(uint32(pixel), want) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("mirror displayed pixel %#x, want %#x", pixel, want)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func closeColor(got, want uint32) bool {
	for _, shift := range []uint{0, 8, 16} {
		diff := int((got>>shift)&0xff) - int((want>>shift)&0xff)
		if diff < -3 || diff > 3 {
			return false
		}
	}
	return true
}
