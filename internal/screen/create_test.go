package screen

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hexadecimil/offstage/internal/lock"
	"github.com/hexadecimil/offstage/internal/registry"
)

func TestAtoi(t *testing.T) {
	for in, want := range map[string]int{"4242": 4242, "": 0, "12a": 0, "0": 0} {
		if got := atoi(in); got != want {
			t.Errorf("atoi(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestRemoveProfiles(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("TMP", tmp) // the temp directory on Windows
	mine := filepath.Join(tmp, "hc-chrome-hc-a-123")
	other := filepath.Join(tmp, "hc-chrome-hc-a-b-456")
	unrelated := filepath.Join(tmp, "hc-a-789")
	for _, d := range []string{mine, other, unrelated} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	removeProfiles("hc-a")
	if _, err := os.Stat(mine); !os.IsNotExist(err) {
		t.Error("the profile of hc-a is still there")
	}
	for _, d := range []string{other, unrelated} {
		if _, err := os.Stat(d); err != nil {
			t.Errorf("%s is gone: %v", d, err)
		}
	}
}

// A saved profile lives outside the temp directory, so removeProfiles never
// reaches it, even when its name looks like a temp profile.
func TestRemoveProfilesKeepsNamedProfile(t *testing.T) {
	tmp, data := t.TempDir(), t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("TMP", tmp) // the temp directory on Windows
	t.Setenv("XDG_DATA_HOME", data)
	named := filepath.Join(data, "offstage", "profiles", "hc-chrome-hc-a-123")
	if err := os.MkdirAll(named, 0o700); err != nil {
		t.Fatal(err)
	}
	removeProfiles("hc-a")
	if _, err := os.Stat(named); err != nil {
		t.Errorf("named profile is gone: %v", err)
	}
}

// Cage inherits XDG_RUNTIME_DIR. Without it, cage cannot publish a socket,
// so startCage answers at once instead of after the socket wait.
func TestStartCageNeedsRuntimeDir(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "")
	os.Unsetenv("XDG_RUNTIME_DIR")
	_, err := startCage(nil, &registry.Screen{Name: "hc-x"}, "cage", "offstage", "pixman", false)
	var e *Error
	if !errors.As(err, &e) || e.Code != CodeCageFailed {
		t.Fatalf("got %v, want code %s", err, CodeCageFailed)
	}
}

// Cage takes the first socket name whose lock file it can lock. While a
// screen starts, that must not be wayland-0, the default of every client.
func TestHoldDefaultSocket(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", dir)
	path := filepath.Join(dir, "wayland-0.lock")
	release := holdDefaultSocket()
	if _, err := lock.File(path, 0); !errors.Is(err, lock.ErrBusy) {
		t.Fatalf("wayland-0 is free while a screen starts: %v", err)
	}
	holdDefaultSocket()() // a name that is already taken is left alone
	release()
	free, err := lock.File(path, 0)
	if err != nil {
		t.Fatalf("wayland-0 stays locked after the start: %v", err)
	}
	free()
}

// A cold GPU can hold cage in EGL setup for several seconds (OFS-72). The
// wait must cover that, and must end at once when cage itself exits.
func TestCageStartTimeoutCoversSlowGPU(t *testing.T) {
	if cageStartTimeout < 15*time.Second {
		t.Fatalf("cageStartTimeout = %s, want at least 15s", cageStartTimeout)
	}
}

func TestWaitInnerReadsLateSocket(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	if _, err := registry.EnsureDir(); err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(300 * time.Millisecond)
		_ = registry.WriteAtomic(registry.InnerPath("hc-x"), []byte("WAYLAND_DISPLAY=wayland-9\n"), 0o600)
	}()
	m, err := waitInner("hc-x", 5*time.Second, make(chan struct{}))
	if err != nil || m["WAYLAND_DISPLAY"] != "wayland-9" {
		t.Fatalf("got %v, %v", m, err)
	}
}

func TestWaitInnerStopsWhenCageExits(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	exited := make(chan struct{})
	close(exited)
	start := time.Now()
	_, err := waitInner("hc-x", 10*time.Second, exited)
	var e *Error
	if !errors.As(err, &e) || e.Code != CodeCageFailed {
		t.Fatalf("got %v, want code %s", err, CodeCageFailed)
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("waited %s after cage exited", d)
	}
}
