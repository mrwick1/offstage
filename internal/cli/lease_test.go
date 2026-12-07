//go:build linux

package cli

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hexadecimil/offstage/internal/registry"
	"github.com/hexadecimil/offstage/internal/screen"
	"github.com/hexadecimil/offstage/internal/session"
)

// With the screen paused, every command that changes it fails with the
// human_control exit code, and the ones that look still reach the screen.
func TestCLIMutationsRefusedWhilePaused(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	rec := &registry.Screen{Name: "hc-cli", Version: screen.RecordVersion, State: "ready", CagePID: os.Getpid(), Owner: session.Current().Owner()}
	rec.CagePIDStart, _ = session.ProcStart(rec.CagePID)
	if err := registry.Save(rec); err != nil {
		t.Fatal(err)
	}
	lease, err := screen.Takeover(rec, "mirror", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (int, string) {
		var out, errb bytes.Buffer
		code := Run(args, strings.NewReader(""), &out, &errb)
		return code, errb.String()
	}
	for _, args := range [][]string{
		{"click", "hc-cli", "1", "1"},
		{"move", "hc-cli", "1", "1"},
		{"scroll", "hc-cli", "1", "1", "down"},
		{"drag", "hc-cli", "1", "1", "2", "2"},
		{"type", "hc-cli", "x"},
		{"key", "hc-cli", "a"},
		{"close", "hc-cli", "1"},
		{"mirror", "-close", "hc-cli"},
		{"mirror", "-recover", "hc-cli"},
		{"clip", "set", "hc-cli", "x"},
		{"launch", "hc-cli", "--", "true"},
	} {
		code, stderr := run(args...)
		if code != ExitScreen || !strings.Contains(stderr, "human_control") {
			t.Errorf("%v: exit %d, %q", args, code, stderr)
		}
	}
	for _, args := range [][]string{{"shot", "hc-cli"}, {"windows", "hc-cli"}, {"snapshot", "hc-cli"}} {
		if _, stderr := run(args...); strings.Contains(stderr, "human_control") {
			t.Errorf("%v was paused: %q", args, stderr)
		}
	}
	if _, err := screen.Handback(rec.Name, lease.Token); err != nil {
		t.Fatal(err)
	}
	if _, stderr := run("click", "hc-cli", "1", "1"); strings.Contains(stderr, "human_control") {
		t.Errorf("click after resume: %q", stderr)
	}
}
