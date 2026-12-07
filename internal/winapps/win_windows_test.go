package winapps

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/hexadecimil/offstage/internal/registry"
)

// Run the fixture as ApplicationFrameHost.exe. It opens a frame with no
// CoreWindow, as the packaged app host does during startup.
func TestPackagedSplashIsNotClaimed(t *testing.T) {
	if os.Getenv("OFFSTAGE_TEST_SPLASH") == "1" {
		runtime.LockOSThread()
		class, _ := windows.UTF16PtrFromString("STATIC")
		title, _ := windows.UTF16PtrFromString("Offstage packaged app fixture")
		h, _, err := user32.NewProc("CreateWindowExW").Call(
			0x08000000, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)),
			0x10cf0000, 0, 0, 200, 100, 0, 0, 0, 0)
		if h == 0 {
			t.Fatal(err)
		}
		fmt.Println("ready")
		var msg [64]byte
		for {
			r, _, _ := user32.NewProc("GetMessageW").Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
			if int32(r) <= 0 {
				return
			}
			user32.NewProc("DispatchMessageW").Call(uintptr(unsafe.Pointer(&msg)))
		}
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	fixture := filepath.Join(t.TempDir(), "ApplicationFrameHost.exe")
	if err := os.WriteFile(fixture, binary, 0700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(fixture, "-test.run=^TestPackagedSplashIsNotClaimed$")
	cmd.Env = append(os.Environ(), "OFFSTAGE_TEST_SPLASH=1")
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	before := Visible()
	launched := time.Now()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	if ready, err := bufio.NewReader(stdout).ReadString('\n'); ready != "ready\n" || err != nil {
		t.Fatalf("start fixture: %q, %v", ready, err)
	}
	rec := &registry.Screen{}
	got := Claim(rec, registry.App{PID: cmd.Process.Pid, Image: "other.exe"}, before, launched)
	if len(got) != 0 || len(rec.Windows) != 0 || len(rec.Apps) != 0 {
		t.Fatalf("claimed the unready packaged window: %+v", got)
	}
}
