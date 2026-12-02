package mcpserver

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/hexadecimil/offstage/internal/perceive"
)

// Replies go into the agent's context on every call. Each bound is about 1.5x
// the size measured when the test was written; a reply that grows past it
// needs a reason.
func TestReplyBudget(t *testing.T) {
	ctx := context.Background()
	nodes := []perceive.Node{
		button("save", "Save"), button("cancel", "Cancel"),
		{Key: "atspi:1:/name", Role: "textbox", Name: "Name", X: 9, Y: 9},
		{Key: "atspi:1:/saved", Role: "text", Name: "Saved", X: 1, Y: 1},
	}
	check := func(name, reply string, bound int) {
		t.Helper()
		t.Logf("%s: %d chars (bound %d)", name, len(reply), bound)
		if len(reply) > bound {
			t.Errorf("%s reply is %d chars, over %d:\n%s", name, len(reply), bound, reply)
		}
	}

	// A native act click: a small diff and an expect line that holds.
	tb := perceive.NewTable()
	tb.Assign(append([]perceive.Node(nil), nodes...))
	diff := perceive.Diff{Added: []perceive.Node{{Key: "atspi:1:/dlg", Ref: "e9", Role: "dialog", Name: "Saved", X: 3, Y: 3}}, Removed: []perceive.Node{{Key: "atspi:1:/old", Ref: "e2"}}}
	res := plain(diff.String())
	lines, err := perceive.ParseExpect(`name="Save" enabled`)
	if err != nil {
		t.Fatal(err)
	}
	applyExpect(ctx, res, fakeNodes{nodes}, tb, lines)
	check("act click", text(res), 85) // measured 56

	// steps: ok, and the first failure.
	env, _, _ := newStepEnv(t, nodes...)
	steps, err := parseSteps("click role=button name=\"Save\"\nexpect role=text name=\"Saved\" visible")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if why := env.run(ctx, steps, time.Second); why != "" {
		t.Fatal(why)
	}
	// The same format as the steps handler, which needs a live screen.
	check("steps ok", fmt.Sprintf("ok (%d steps, %d ms)", len(steps), time.Since(start).Milliseconds()), 30) // measured 18; the ms count may grow to 5 digits
	steps, err = parseSteps(`click role=button name="Sav"`)
	if err != nil {
		t.Fatal(err)
	}
	check("steps FAILED", env.run(ctx, steps, time.Second), 170) // measured 114

	// snapshot of the fixture, first read.
	out, err := perceive.SnapshotRev(ctx, fakeNodes{nodes}, perceive.NewTable(), perceive.SnapOpts{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	check("snapshot", out, 180) // measured 121, four nodes
}
