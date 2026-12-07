package mcpserver

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hexadecimil/offstage/internal/audit"
	"github.com/hexadecimil/offstage/internal/bare"
	"github.com/hexadecimil/offstage/internal/report"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const savePage = "data:text/html,<label>Email<input></label><button%20onclick=document.title='Done'>Go</button>"

// journalCall writes the journal lines of one Bare call, as the Bare handler does.
func journalCall(tool string, args map[string]any, failed error) {
	writeJournal(journalEntries(tool, args), failed, nil, 0)
}

func saveTestSetup(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(root, "state"))
	audit.SetSession("save-test", "test")
	journalCall("open", map[string]any{"session": "one", "url": savePage}, nil)
	journalCall("act", map[string]any{"session": "one", "op": "fill", "loc": `label="Email"`, "text": "hunter2secret"}, nil)
	journalCall("act", map[string]any{"session": "one", "op": "click", "loc": `text="Nope"`}, errors.New("no such element"))
	journalCall("act", map[string]any{"session": "one", "op": "click", "loc": `text="Go"`, "expect": "expect title=\"Done\"\nexpect js \"document.cookie\""}, nil)
	journalCall("act", map[string]any{"session": "one", "op": "click", "ref": "e7", "expect": `expect text="x"`}, nil)
	journalCall("step", map[string]any{"session": "one", "steps": "cookie set sid hunter2secret\nfill label=\"Email\" \"hunter2secret\"\nexpect cookie sid value=\"hunter2secret\""}, nil)
	journalCall("act", map[string]any{"session": "other", "op": "click", "loc": `text="Other"`}, nil)
	return filepath.Join(root, "tests", "login.steps")
}

func TestSaveTestWritesStepFile(t *testing.T) {
	path := saveTestSetup(t)
	res, err := saveTest(saveTestIn{Session: "one", Path: path})
	if err != nil {
		t.Fatal(err)
	}
	reply := resultText(res)
	data, _ := os.ReadFile(path)
	got := string(data)
	want := `# bare-drive steps from the offstage Bare journal
# set these variables (the journal keeps no typed text): TEXT_1 TEXT_2
open ` + savePage + `
fill label="Email" "${TEXT_1}"
click text="Go"
expect title="Done"
# expect
# ref e7: find the element by its name (click)
# expect text="x"
# cookie (hidden by the journal)
fill label="Email" "${TEXT_2}"
# expect cookie sid value="<hidden>" (hidden by the journal)
`
	if got != want {
		t.Fatalf("file:\n%s\nwant:\n%s", got, want)
	}
	if strings.Contains(got, "hunter2secret") || strings.Contains(got, "Other") || strings.Contains(got, "Nope") {
		t.Fatalf("file leaks or keeps a failed call:\n%s", got)
	}
	if !strings.Contains(reply, path) || !strings.Contains(reply, "5 steps") || !strings.Contains(reply, "skipped 1 failed call(s)") {
		t.Fatalf("reply: %q", reply)
	}

	if _, err := saveTest(saveTestIn{Session: "one", Path: path}); err == nil || !strings.Contains(err.Error(), "overwrite") {
		t.Fatalf("second save without overwrite: %v", err)
	}
	if _, err := saveTest(saveTestIn{Session: "one", Path: path, Overwrite: true, From: 2}); err == nil || !strings.Contains(err.Error(), "starts with open") {
		t.Fatalf("from without open: %v", err)
	}
	if after, _ := os.ReadFile(path); string(after) != want {
		t.Fatal("a refused save changed the file")
	}
	if _, err := saveTest(saveTestIn{Path: filepath.Join(t.TempDir(), "x.txt")}); err == nil {
		t.Fatal("a path without .steps was accepted")
	}
	if _, err := saveTest(saveTestIn{Session: "none", Path: filepath.Join(t.TempDir(), "x.steps")}); err == nil {
		t.Fatal("an empty journal was saved")
	}
}

func TestSaveTestWithoutSessionID(t *testing.T) {
	if path := os.Getenv("OFFSTAGE_TEST_SAVE_PATH"); path != "" {
		audit.SetSession("", "codex")
		journalCall("open", map[string]any{"url": "data:text/html," + filepath.Base(path)}, nil)
		if _, err := saveTest(saveTestIn{Path: path}); err != nil {
			t.Fatal(err)
		}
		return
	}

	root := t.TempDir()
	t.Setenv("XDG_STATE_HOME", root)
	if err := report.LogJournal(report.JournalEntry{Browser: "main", Tool: "open", URL: "data:text/html,legacy"}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"first.steps", "second.steps"} {
		path := filepath.Join(root, name)
		cmd := exec.Command(os.Args[0], "-test.run=^TestSaveTestWithoutSessionID$")
		cmd.Env = append(os.Environ(), "OFFSTAGE_TEST_SAVE_PATH="+path)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, output)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		want := "# bare-drive steps from the offstage Bare journal\nopen data:text/html," + name + "\n"
		if string(data) != want {
			t.Fatalf("%s: got %q, want %q", name, data, want)
		}
	}
}

// TestSaveTestFileRunsInBare runs the saved file with a live Bare. It needs
// OFFSTAGE_LIVE_BARE=1 and a current bare-mcp.
func TestSaveTestFileRunsInBare(t *testing.T) {
	if os.Getenv("OFFSTAGE_LIVE_BARE") != "1" {
		t.Skip("set OFFSTAGE_LIVE_BARE=1 to run against a live Bare")
	}
	path := filepath.Join(t.TempDir(), "login.steps")
	root := t.TempDir()
	t.Setenv("XDG_STATE_HOME", root)
	audit.SetSession("live-save", "test")
	journalCall("open", map[string]any{"session": "one", "url": savePage}, nil)
	journalCall("act", map[string]any{"session": "one", "op": "fill", "loc": `label="Email"`, "text": "hunter2secret"}, nil)
	journalCall("act", map[string]any{"session": "one", "op": "click", "loc": `text="Go"`, "expect": `expect title="Done"`}, nil)
	if _, err := saveTest(saveTestIn{Session: "one", Path: path}); err != nil {
		t.Fatal(err)
	}
	steps, _ := os.ReadFile(path)
	ctx := context.Background()
	b, err := bare.Start(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	res, err := b.CallTool(ctx, &mcp.CallToolParams{Name: "run_steps", Arguments: map[string]any{"steps": string(steps), "session": "saved", "report": true, "vars": map[string]string{"TEXT_1": "me@x.test"}}})
	if err != nil || res.IsError || !strings.Contains(textResultText(res), `"ok":true`) {
		t.Fatalf("run_steps: %v %+v\n%s", err, res, steps)
	}
	t.Log(textResultText(res))
}
