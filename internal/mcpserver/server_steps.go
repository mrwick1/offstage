package mcpserver

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/hexadecimil/offstage/internal/desktop"
	"github.com/hexadecimil/offstage/internal/perceive"
	"github.com/hexadecimil/offstage/internal/registry"
	"github.com/hexadecimil/offstage/internal/screen"
)

type stepsIn struct {
	Ack       string `json:"ack,omitempty" jsonschema:"reason for an ack_required block"`
	Screen    string `json:"screen,omitempty"`
	Window    string `json:"window,omitempty" jsonschema:"screen desktop: window of the snapshot"`
	Steps     string `json:"steps" jsonschema:"one step per line; # starts a comment"`
	TimeoutMs int    `json:"timeout_ms,omitempty" jsonschema:"ms an expect line waits, default 2000"`
}

const (
	stepsTimeout    = 2 * time.Minute
	defaultExpectMs = 2000
)

// stepsPoll is the wait between two reads of an expect line.
var stepsPoll = 100 * time.Millisecond

func (s *Server) registerSteps(srv *mcp.Server) {
	tool(s, srv, "steps", `Run native-app steps in one call, by locator instead of ref. One per line: click|double_click|hover LOC, type LOC "text", scroll LOC up|down, key ctrl+s, expect LOC CHECK (retries until timeout_ms). LOC is role=button name="Save" (name~"part" for a substring). Stops at the first failure: a missing or ambiguous LOC fails. The reply starts with "ok (" or "FAILED line N".`, s.steps)
}

// step is one parsed line.
type step struct {
	n      int // line number in the script, from 1
	raw    string
	verb   string // click, double_click, hover, type, scroll, key or expect
	loc    perceive.ExpectLine
	text   string
	dir    string
	keys   []string
	expect []perceive.ExpectLine
}

// parseSteps parses the script. An error reads "FAILED line N: ..." so that
// a bad line reports like a failed one, and before any step runs.
func parseSteps(script string) ([]step, error) {
	var out []step
	for i, raw := range strings.Split(script, "\n") {
		raw = strings.TrimSpace(raw)
		if raw == "" || strings.HasPrefix(raw, "#") {
			continue
		}
		st, err := parseStep(raw)
		if err != nil {
			return nil, fmt.Errorf("FAILED line %d: %s: %v", i+1, raw, err)
		}
		st.n = i + 1
		out = append(out, st)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("FAILED line 0: steps has no step")
	}
	return out, nil
}

func parseStep(raw string) (step, error) {
	verb, rest, _ := strings.Cut(raw, " ")
	rest = strings.TrimSpace(rest)
	st := step{raw: raw, verb: verb}
	var err error
	switch verb {
	case "click", "double_click", "hover":
		st.loc, err = perceive.ParseLoc(rest)
	case "type":
		i := quotedStart(rest)
		if i < 0 {
			return st, fmt.Errorf(`type needs LOC "text"`)
		}
		if st.text, err = strconv.Unquote(rest[i:]); err != nil {
			return st, fmt.Errorf("the text is not a quoted string: %v", err)
		}
		st.loc, err = perceive.ParseLoc(rest[:i])
	case "scroll":
		i := strings.LastIndex(rest, " ")
		if i < 0 || !slices.Contains([]string{"up", "down", "left", "right"}, rest[i+1:]) {
			return st, fmt.Errorf("scroll needs LOC up, down, left or right")
		}
		st.dir = rest[i+1:]
		st.loc, err = perceive.ParseLoc(rest[:i])
	case "key":
		if st.keys = strings.Fields(rest); len(st.keys) == 0 {
			return st, fmt.Errorf("key needs keys, for example ctrl+s")
		}
	case "expect":
		if st.expect, err = perceive.ParseExpect(rest); err == nil && len(st.expect) == 0 {
			err = fmt.Errorf("expect needs LOC CHECK")
		}
	default:
		err = fmt.Errorf("unknown step %q (click, double_click, hover, type, scroll, key, expect)", verb)
	}
	return st, err
}

// quotedStart returns the index of the first quote that starts a word, so
// that the quotes of name="..." do not count, or -1.
func quotedStart(s string) int {
	in := false
	for i := 0; i < len(s); i++ {
		switch {
		case in && s[i] == '\\':
			i++
		case in && s[i] == '"':
			in = false
		case s[i] == '"' && i > 0 && s[i-1] == ' ':
			return i
		case s[i] == '"':
			in = true
		}
	}
	return -1
}

// stepEnv is what the steps run against. act is the act tool.
type stepEnv struct {
	src perceive.Source
	t   *perceive.Table
	in  stepsIn
	act func(context.Context, actIn) (*mcp.CallToolResult, error)
}

// run runs the steps. It returns "" when all pass, else the report of the
// first failure, which starts with "FAILED line N".
func (e stepEnv) run(ctx context.Context, steps []step, expectWait time.Duration) string {
	for _, st := range steps {
		var why string
		if st.verb == "expect" {
			why = e.expect(ctx, st, expectWait)
		} else {
			why = e.action(ctx, st)
		}
		if why != "" {
			return fmt.Sprintf("FAILED line %d: %s: %s", st.n, st.raw, why)
		}
	}
	return ""
}

// action resolves the one node of the step and acts on it as act does. A
// key step has no locator: act still needs a ref, so any node serves.
func (e stepEnv) action(ctx context.Context, st step) string {
	got, near, err := perceive.Locate(ctx, e.src, e.t, st.loc)
	switch {
	case err != nil:
		return err.Error()
	case len(got) == 0 && st.verb == "key":
		return "not_found: no element on the screen"
	case len(got) == 0:
		why := "not_found: no element matches"
		if len(near) > 0 {
			why += "\nnearest: " + strings.Join(near, ", ")
		}
		return why
	case len(got) > 1 && st.verb != "key":
		names := make([]string, 0, 3)
		for _, n := range got[:min(len(got), 3)] {
			names = append(names, fmt.Sprintf("%s %q", n.Role, n.Name))
		}
		return fmt.Sprintf("duplicate: %d elements match (%s); add role= or an exact name=", len(got), strings.Join(names, ", "))
	}
	off := false // the expect lines are the check
	res, err := e.act(ctx, actIn{Ack: e.in.Ack, Screen: e.in.Screen, Window: e.in.Window, Ref: got[0].Ref, Op: st.verb,
		Text: st.text, Keys: st.keys, Direction: st.dir, Verify: &off})
	switch {
	case err != nil:
		return err.Error()
	case res != nil && res.IsError:
		return resultText(res)
	}
	return ""
}

// expect reads the screen every stepsPoll until the line holds or wait ends.
func (e stepEnv) expect(ctx context.Context, st step, wait time.Duration) string {
	deadline := time.Now().Add(wait)
	for {
		report, ok := perceive.CheckExpect(ctx, e.src, e.t, st.expect)
		if ok {
			return ""
		}
		if !time.Now().Before(deadline) || ctx.Err() != nil {
			return fmt.Sprintf("not met after %d ms\n%s", wait.Milliseconds(), report)
		}
		select {
		case <-ctx.Done():
		case <-time.After(stepsPoll):
		}
	}
}

// stepsSource is the source steps reads, given the screen's pinned one.
// Steps finds each node again by locator, so it needs no pin for its refs.
// An OCR pin has no roles, and a snapshot taken before the app joined
// AT-SPI leaves one, so steps chooses again.
func stepsSource(pin string) string {
	if pin == "ocr" {
		return "auto"
	}
	return pin
}

func (s *Server) steps(in stepsIn) (*mcp.CallToolResult, error) {
	if err := noWindow(in.Screen, in.Window); err != nil {
		return nil, err
	}
	steps, err := parseSteps(in.Steps)
	if err != nil {
		return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), stepsTimeout)
	defer cancel()
	var src perceive.Source
	var t *perceive.Table
	if desktop.IsDesktop(in.Screen) {
		conn, target, err := s.desktopTarget(in.Window)
		if err != nil {
			return nil, err
		}
		defer conn.CL.Close()
		t = s.tableAt(desktopKey(in.Window))
		if src, err = perceive.ChooseDesktop(ctx, conn, target, stepsSource(t.SourceName())); err != nil {
			return nil, err
		}
	} else {
		var cl screen.Surface
		var rec *registry.Screen
		if cl, src, t, rec, err = s.source(ctx, in.Screen, ""); err != nil {
			return nil, err
		}
		if want := stepsSource(src.Name()); want != src.Name() {
			if again, err := perceive.Choose(ctx, rec, cl, want); err == nil {
				src.Close()
				src = again
			}
		}
	}
	defer src.Close()
	wait := defaultExpectMs * time.Millisecond
	if in.TimeoutMs > 0 {
		wait = time.Duration(in.TimeoutMs) * time.Millisecond
	}
	start := time.Now()
	env := stepEnv{src: src, t: t, in: in, act: s.actContext}
	if why := env.run(ctx, steps, wait); why != "" {
		return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: why}}}, nil
	}
	return plain(fmt.Sprintf("ok (%d steps, %d ms)", len(steps), time.Since(start).Milliseconds())), nil
}
