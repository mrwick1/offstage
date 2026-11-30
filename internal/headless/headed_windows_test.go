package headless

import (
	"context"
	"image/color"
	"os"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestHeadedWindowsLifecycle(t *testing.T) {
	chrome, err := FindChrome()
	if err != nil {
		t.Skip(err)
	}
	user32 := windows.NewLazySystemDLL("user32.dll")
	foreground := user32.NewProc("GetForegroundWindow")
	cursor := user32.NewProc("GetCursorPos")
	beforeWindow, _, _ := foreground.Call()
	beforeCursor := cursorPosition(t, cursor)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	first, err := Start(ctx, Options{Chrome: chrome, Headed: true, Width: 640, Height: 480})
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := Start(ctx, Options{Chrome: chrome, Headed: true, Width: 640, Height: 480})
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	const page = "data:text/html,<body style='background:red'><button autofocus onclick=\"document.body.style.background='lime'\">Change color</button>"
	for _, browser := range []*Browser{first, second} {
		if err := browser.Navigate(ctx, page); err != nil {
			t.Fatal(err)
		}
	}
	assertPageColor(t, first, color.RGBA{R: 255, A: 255})
	if err := first.Key("Return"); err != nil {
		t.Fatal(err)
	}
	assertPageColor(t, first, color.RGBA{G: 255, A: 255})
	assertPageColor(t, second, color.RGBA{R: 255, A: 255})
	if after, _, _ := foreground.Call(); after != beforeWindow {
		t.Fatalf("foreground changed from %x to %x", beforeWindow, after)
	}
	if after := cursorPosition(t, cursor); after != beforeCursor {
		t.Fatalf("cursor moved from %v to %v", beforeCursor, after)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(first.profile); !os.IsNotExist(err) {
		t.Fatalf("profile still exists: %v", err)
	}
	assertPageColor(t, second, color.RGBA{R: 255, A: 255})
}

func cursorPosition(t *testing.T, cursor *windows.LazyProc) [2]int32 {
	t.Helper()
	var point [2]int32
	if ok, _, err := cursor.Call(uintptr(unsafe.Pointer(&point))); ok == 0 {
		t.Fatal(err)
	}
	return point
}

func assertPageColor(t *testing.T, browser *Browser, want color.RGBA) {
	t.Helper()
	frame, err := browser.Capture(false)
	if err != nil {
		t.Fatal(err)
	}
	if frame.Bounds().Dx() != 640 || frame.Bounds().Dy() != 480 {
		t.Fatalf("unexpected frame bounds: %v", frame.Bounds())
	}
	if got := frame.RGBAAt(320, 240); got != want {
		t.Fatalf("page color %v, want %v", got, want)
	}
}
