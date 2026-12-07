//go:build linux

package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/hexadecimil/offstage/internal/config"
	"github.com/hexadecimil/offstage/internal/registry"
	"github.com/hexadecimil/offstage/internal/screen"
	"github.com/hexadecimil/offstage/internal/session"
)

// Every tool is either gated (nativeMutators) or listed here as one that
// the takeover leaves working, so a new tool forces the decision.
var leaseExempt = map[string]string{
	"setup": "no screen", "screen_create": "makes a screen", "screen_list": "observation",
	"screen_destroy": "teardown", "task_create": "no screen", "task_inspect": "observation",
	"task_launch": "non-graphical task process, not a screen action", "task_close": "teardown",
	"task_wait": "observation", "task_timeline": "observation",
	"screenshot": "observation", "snapshot": "observation", "find": "observation",
	"wait": "observation", "watch": "observation", "windows": "observation",
	"checkpoint_capture": "observation", "checkpoint_compare": "saved frames",
	"clipboard_get": "observation", "condition_cursor": "observation", "condition_wait": "observation with a separately gated optional action",
	"record_start": "observation", "record_stop": "observation", "report_issue": "no screen",
	"browser_save_test": "writes a file", "notify_list": "human's desktop", "notify_act": "human's desktop",
	"notify_wait": "human's desktop", "desktop_focus": "human's desktop", "desktop_key": "human's desktop",
	"desktop_move": "human's desktop", "desktop_type": "human's desktop", "desktop_windows": "human's desktop",
	"desktop_workspace": "human's desktop",
}

func TestEveryToolIsClassified(t *testing.T) {
	_, cs := guardServer(t, nil)
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, tl := range res.Tools {
		seen[tl.Name] = true
		if nativeMutators[tl.Name] == (leaseExempt[tl.Name] != "") {
			t.Errorf("tool %s must be in exactly one of nativeMutators and leaseExempt", tl.Name)
		}
	}
	for n := range nativeMutators {
		if !seen[n] && n != "chrome_navigate" { // Windows only
			t.Errorf("nativeMutators names %s, which is not a tool", n)
		}
	}
}

func TestBareToolClassification(t *testing.T) {
	for _, n := range []string{"open", "act", "step", "run_steps", "run_suite", "close", "ensure_session", "eval", "a_future_tool"} {
		if !bareMutates(n) {
			t.Errorf("%s must be gated", n)
		}
	}
	for _, n := range []string{"snapshot", "read", "find", "screenshot", "console", "network", "diagnose", "sessions"} {
		if bareMutates(n) {
			t.Errorf("%s observes only and must not be gated", n)
		}
	}
}

// fakeCage saves a cage screen of this session whose cage is this process.
func fakeCage(t *testing.T, name string) *registry.Screen {
	t.Helper()
	rec := &registry.Screen{Name: name, Version: screen.RecordVersion, State: "ready", CagePID: os.Getpid(), Owner: session.Current().Owner()}
	rec.CagePIDStart, _ = session.ProcStart(rec.CagePID)
	if err := registry.Save(rec); err != nil {
		t.Fatal(err)
	}
	return rec
}

// Over the real protocol: with the screen paused, every native mutation
// fails with human_control, a batch included and before its first action,
// and observation does not.
func TestNativeMutationsRefusedWhilePaused(t *testing.T) {
	_, cs := guardServer(t, nil)
	rec := fakeCage(t, "hc-lease")
	lease, err := screen.Takeover(rec, "mirror", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	s := rec.Name
	calls := map[string]map[string]any{
		"click":          {"screen": s, "x": 1, "y": 1},
		"double_click":   {"screen": s, "x": 1, "y": 1},
		"move":           {"screen": s, "x": 1, "y": 1},
		"scroll":         {"screen": s, "x": 1, "y": 1, "direction": "down"},
		"drag":           {"screen": s, "x1": 1, "y1": 1, "x2": 2, "y2": 2},
		"type":           {"screen": s, "text": "x"},
		"key":            {"screen": s, "keys": []string{"a"}},
		"batch":          {"screen": s, "actions": []map[string]any{{"op": "wait", "ms": 1}, {"op": "key", "keys": []string{"a"}}}},
		"act":            {"screen": s, "ref": "e1", "op": "click"},
		"steps":          {"screen": s, "steps": "key a"},
		"read_page":      {"screen": s},
		"read_selection": {"screen": s},
		"clipboard_set":  {"screen": s, "text": "x"},
		"mirror":         {"screen": s, "open": false},
		"app_launch":     {"screen": s, "command": []string{"true"}},
		"app_close":      {"screen": s, "toplevel": 1},
	}
	for name, args := range calls {
		if out := call(t, cs, name, args); !strings.Contains(out, "human_control") {
			t.Errorf("%s on a paused screen: %s", name, out)
		}
	}
	// Observation reaches the screen and fails on the missing cage socket,
	// not on the lease.
	for name, args := range map[string]map[string]any{
		"screenshot": {"screen": s}, "snapshot": {"screen": s}, "windows": {"screen": s}, "clipboard_get": {"screen": s},
	} {
		if out := call(t, cs, name, args); strings.Contains(out, "human_control") {
			t.Errorf("%s was paused: %s", name, out)
		}
	}
	// The same screen can also be addressed without its prefix.
	if out := call(t, cs, "click", map[string]any{"screen": "lease", "x": 1, "y": 1}); !strings.Contains(out, "human_control") {
		t.Errorf("click with a short name: %s", out)
	}
	if out := call(t, cs, "condition_wait", map[string]any{
		"screen": s, "success": []map[string]any{{"kind": "element", "text": "fixture"}},
		"action": map[string]any{"ref": "e1", "op": "click"},
	}); !strings.Contains(out, "human_control") {
		t.Errorf("condition_wait with an action: %s", out)
	}
	// Without a screen name the session's only screen is the target.
	if out := call(t, cs, "click", map[string]any{"x": 1, "y": 1}); !strings.Contains(out, "human_control") {
		t.Errorf("click without screen: %s", out)
	}
	if ok, err := screen.Handback(s, lease.Token); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if out := call(t, cs, "click", map[string]any{"screen": s, "x": 1, "y": 1}); strings.Contains(out, "human_control") {
		t.Errorf("click after resume: %s", out)
	}
}

// A gated tool holds the gate for the whole call, so a takeover waits for
// it. A tool that only sleeps stands in for a long batch or steps run.
func TestGatedCallHoldsTheGateWhileItRuns(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	nativeMutators["zz_slow"] = true
	t.Cleanup(func() { delete(nativeMutators, "zz_slow") })
	s := newServer(config.Default())
	srv := mcp.NewServer(&mcp.Implementation{Name: "t", Version: "0"}, nil)
	running := make(chan struct{})
	tool(s, srv, "zz_slow", "test", func(in screenIn) (*mcp.CallToolResult, error) {
		close(running)
		time.Sleep(600 * time.Millisecond)
		return textResult("done"), nil
	})
	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()
	if _, err := srv.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	rec := fakeCage(t, "hc-slow")
	done := make(chan string, 1)
	go func() { done <- call(t, cs, "zz_slow", map[string]any{"screen": rec.Name}) }()
	<-running
	start := time.Now()
	_, err = screen.Takeover(rec, "mirror", 100*time.Millisecond)
	var se *screen.Error
	if !errors.As(err, &se) || se.Code != screen.CodeTimeout {
		t.Fatalf("takeover during the call = %v, want timeout", err)
	}
	if time.Since(start) < 90*time.Millisecond {
		t.Fatal("takeover did not wait")
	}
	if !strings.Contains(<-done, "done") {
		t.Fatal("the call did not finish")
	}
	if _, err := screen.Takeover(rec, "mirror", 2*time.Second); err != nil {
		t.Fatalf("takeover after the call: %v", err)
	}
}

// Bare on a visible cage: mutations fail before any engine starts, and
// observation passes the gate.
func TestBareMutationsRefusedWhilePaused(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	s := newServer(config.Default())
	rec := fakeCage(t, "hc-bare")
	if _, err := screen.Takeover(rec, "mirror", time.Second); err != nil {
		t.Fatal(err)
	}
	for _, tl := range []string{"open", "act", "step", "run_steps", "run_suite", "close", "ensure_session", "eval"} {
		_, err := s.callBare(context.Background(), tl, map[string]any{"screen": rec.Name, "session": "a"}, false)
		var se *screen.Error
		if err == nil || !errors.As(err, &se) || se.Code != screen.CodeTakeover {
			t.Errorf("browser_%s on a paused screen: %v", tl, err)
		}
	}
	if _, err := s.callBare(context.Background(), "eval", map[string]any{"screen": "bare"}, false); !strings.Contains(fmt.Sprint(err), "human_control") {
		t.Errorf("browser_eval with a short name: %v", err)
	}
	// Remove the record so that observation stops at the screen lookup, not at an engine start.
	_ = os.Remove(registry.Path(rec.Name))
	for _, tl := range []string{"snapshot", "read", "find", "screenshot", "console", "network"} {
		_, err := s.callBare(context.Background(), tl, map[string]any{"screen": rec.Name, "session": "a"}, false)
		if err == nil || strings.Contains(err.Error(), "human_control") {
			t.Errorf("browser_%s: %v, want the screen lookup error", tl, err)
		}
	}
	// A headless call has no screen and no lease.
	if err := func() error {
		_, err := s.callBare(context.Background(), "open", map[string]any{"session": "a"}, false)
		return err
	}(); err != nil && strings.Contains(err.Error(), "human_control") {
		t.Errorf("headless call paused: %v", err)
	}
}
