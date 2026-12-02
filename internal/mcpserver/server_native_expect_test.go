package mcpserver

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/hexadecimil/offstage/internal/perceive"
)

type fakeNodes struct{ nodes []perceive.Node }

func (f fakeNodes) Name() string { return "atspi" }
func (f fakeNodes) Nodes(context.Context) ([]perceive.Node, error) {
	return append([]perceive.Node(nil), f.nodes...), nil
}
func (fakeNodes) Reveal(context.Context, string) (perceive.Node, error) {
	return perceive.Node{}, nil
}
func (fakeNodes) Press(context.Context, string) error { return nil }
func (fakeNodes) Close() error                        { return nil }

func TestApplyExpect(t *testing.T) {
	nodes := []perceive.Node{
		{Key: "atspi:1:/a", Role: "button", Name: "Save", X: 5, Y: 5},
		{Key: "atspi:1:/b", Role: "button", Name: "Cancel", X: 9, Y: 5, States: []string{"disabled"}},
	}
	tb := perceive.NewTable()
	tb.Assign(append([]perceive.Node(nil), nodes...))
	src := fakeNodes{nodes}
	run := func(expect string) *mcp.CallToolResult {
		lines, err := perceive.ParseExpect(expect)
		if err != nil {
			t.Fatal(err)
		}
		res := plain("no change")
		applyExpect(context.Background(), res, src, tb, lines)
		return res
	}
	if res := run(`name="Save" enabled`); res.IsError || !strings.Contains(text(res), "expect: ok") {
		t.Errorf("ok: isError=%v %q", res.IsError, text(res))
	}
	res := run("name=\"Save\" enabled\nname=\"Cancel\" enabled")
	got := text(res)
	if !res.IsError || !strings.Contains(got, `expect: FAILED name="Cancel" enabled`) || !strings.Contains(got, "the action ran") || strings.Contains(got, `FAILED name="Save"`) {
		t.Errorf("failed: isError=%v %q", res.IsError, got)
	}
	if res := run(""); res.IsError || strings.Contains(text(res), "expect") {
		t.Errorf("no expect changed the result: %q", text(res))
	}
}

// A malformed expect is refused before the action runs.
func TestBadExpectRefusedBeforeAction(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	cs := connect(t)
	for name, args := range map[string]map[string]any{
		"act":   {"ref": "e1", "op": "click", "expect": "visible"},
		"batch": {"actions": []map[string]any{{"op": "click", "x": 1, "y": 1}}, "expect": "role=button flying"},
	} {
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
		msg := ""
		if err != nil {
			msg = err.Error()
		} else if res.IsError {
			msg = text(res)
		}
		if !strings.Contains(msg, "expect") {
			t.Errorf("%s: err=%v text=%q", name, err, msg)
		}
	}
}
