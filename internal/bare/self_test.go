package bare

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// The installer puts a symlink on PATH. Self must give the file in the payload.
func TestSelfThroughSymlink(t *testing.T) {
	if os.Getenv("OFFSTAGE_TEST_SELF") == "1" {
		fmt.Print(Self())
		os.Exit(0)
	}
	if runtime.GOOS == "windows" {
		t.Skip("the Windows installer makes no symlink")
	}
	want, err := filepath.EvalSymlinks(Self())
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "offstage")
	if err := os.Symlink(want, link); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(link, "-test.run", "^TestSelfThroughSymlink$")
	cmd.Env = append(os.Environ(), "OFFSTAGE_TEST_SELF=1")
	out, err := cmd.Output()
	if err != nil || string(out) != want {
		t.Fatalf("Self() = %q, %v; want %q", out, err, want)
	}
}
