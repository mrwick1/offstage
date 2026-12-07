package cli

import (
	"bytes"
	"image"
	"strings"
	"testing"

	"github.com/hexadecimil/offstage/internal/checkpoint"
	"github.com/hexadecimil/offstage/internal/session"
)

func runCLI(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := Run(append([]string{"checkpoint"}, args...), strings.NewReader(""), &out, &errb)
	return code, out.String(), errb.String()
}

func TestCheckpointCLI(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	id := session.Current()
	save := func(run string, w, h int) {
		data, err := checkpoint.Encode(image.NewRGBA(image.Rect(0, 0, w, h)))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := checkpoint.Save(checkpoint.Checkpoint{Run: run, Name: "home", Source: checkpoint.SourceScreen, Screen: "s"}, data, id); err != nil {
			t.Fatal(err)
		}
	}
	save("a", 20, 10)
	save("b", 20, 10)
	save("c", 30, 10)
	code, out, _ := runCLI("compare", "--diff", "a", "b", "home")
	if code != ExitOK || !strings.Contains(out, `"ratio": 0`) || !strings.Contains(out, `"run": "b"`) {
		t.Fatalf("compare: %d %s", code, out)
	}
	if code, _, msg := runCLI("compare", "a", "c", "home"); code == ExitOK || !strings.Contains(msg, "different dimensions") {
		t.Fatalf("mismatch: %d %s", code, msg)
	}
	if code, _, _ := runCLI("compare", "a", "../b", "home"); code == ExitOK {
		t.Fatal("path accepted")
	}
	// Invalid input fails before any screen is touched.
	if code, _, msg := runCLI("capture", "--run", "../x", "--name", "n", "s1"); code == ExitOK || !strings.Contains(msg, "invalid run") {
		t.Fatalf("capture: %d %s", code, msg)
	}
	if code, _, _ := runCLI("capture", "--run", "a"); code == ExitOK {
		t.Fatal("capture without screen accepted")
	}
}
