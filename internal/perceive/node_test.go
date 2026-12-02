package perceive

import (
	"fmt"
	"strings"
	"testing"
)

func TestRenderLine(t *testing.T) {
	n := Node{Ref: "e12", Role: "button", Name: "Save", X: 640, Y: 388, States: []string{"focused"}}
	got := strings.Split(Render(Header{Source: "cdp", Nodes: 1}, []Node{n}), "\n")[1]
	if want := `[e12] button "Save" (640,388) focused`; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestRenderHeader(t *testing.T) {
	out := Render(Header{Source: "cdp", Nodes: 2}, []Node{{Ref: "e1", Role: "button"}, {Ref: "e2", Role: "link"}})
	if first := strings.Split(out, "\n")[0]; first != "source=cdp nodes=2 truncated=false" {
		t.Fatalf("header %q", first)
	}
}

func TestRenderEscapes(t *testing.T) {
	out := Render(Header{Source: "cdp"}, []Node{{Ref: "e1", Role: "button", Name: "a \"b\"\nc"}})
	lines := strings.Split(out, "\n")
	if len(lines) != 2 {
		t.Fatalf("node spans %d lines: %q", len(lines)-1, out)
	}
	if !strings.Contains(lines[1], `"a \"b\" c"`) {
		t.Fatalf("not escaped: %q", lines[1])
	}

	long := strings.Repeat("é", 130)
	line := strings.Split(Render(Header{}, []Node{{Ref: "e1", Role: "text", Name: long}}), "\n")[1]
	if want := `"` + strings.Repeat("é", 120) + `…"`; !strings.Contains(line, want) {
		t.Fatalf("not cut to 120 runes: %q", line)
	}

	for _, c := range []struct{ in, want string }{
		{`x\`, `"x\\"`},
		{"\x1b[31mred", `" [31mred"`},
		{"a\rb\tc", `"a b c"`},
		{"a\u2028b\u2029c", `"a b c"`},
		{strings.Repeat("x", 120), `"` + strings.Repeat("x", 120) + `"`},
	} {
		got := strings.Split(Render(Header{}, []Node{{Ref: "e1", Role: "text", Name: c.in}}), "\n")[1]
		if want := `[e1] text ` + c.want + ` (0,0)`; got != want {
			t.Errorf("name %q: got %q, want %q", c.in, got, want)
		}
	}

	line = strings.Split(Render(Header{}, []Node{{Ref: "e1", Role: "textbox", Value: strings.Repeat("v", 121)}}), "\n")[1]
	if want := ` value="` + strings.Repeat("v", 120) + `…"`; !strings.Contains(line, want) {
		t.Fatalf("value not cut to 120 runes: %q", line)
	}
}

func TestRenderTruncates(t *testing.T) {
	out := Render(Header{Source: "atspi", Nodes: 300, Truncated: true}, nil)
	if first := strings.Split(out, "\n")[0]; first != "source=atspi nodes=300 truncated=true" {
		t.Fatalf("header %q", first)
	}
}

func TestFilterInteractive(t *testing.T) {
	nodes := []Node{{Key: "g", Role: "generic"}, {Key: "b", Role: "button"}}
	if got := Filter(nodes, ModeInteractive, ""); len(got) != 1 || got[0].Key != "b" {
		t.Fatalf("interactive: %+v", got)
	}
	if got := Filter(nodes, ModeFull, ""); len(got) != 2 {
		t.Fatalf("full: %+v", got)
	}
}

func TestFilterRoot(t *testing.T) {
	nodes := []Node{
		{Key: "top", Role: "main"},
		{Key: "mid", Parent: "top", Role: "form"},
		{Key: "leaf", Parent: "mid", Role: "button"},
		{Key: "other", Parent: "top", Role: "link"},
	}
	got := Filter(nodes, ModeFull, "mid")
	if len(got) != 2 || got[0].Key != "mid" || got[1].Key != "leaf" {
		t.Fatalf("root filter: %+v", got)
	}
}

func TestDiff(t *testing.T) {
	before := []Node{{Key: "a", Ref: "e1", Role: "button", Name: "Save"}}
	after := []Node{
		{Key: "a", Ref: "e1", Role: "button", Name: "Saved"},
		{Key: "b", Ref: "e2", Role: "link", Name: "Home"},
	}
	d := DiffNodes(before, after)
	if len(d.Changed) != 1 || d.Changed[0].After.Key != "a" || len(d.Added) != 1 || d.Added[0].Key != "b" || len(d.Removed) != 0 {
		t.Fatalf("diff: %+v", d)
	}
	s := d.String()
	if !strings.Contains(s, "~ [") || !strings.Contains(s, "+ [") {
		t.Fatalf("string: %q", s)
	}
	if d.Empty() {
		t.Fatal("diff reported empty")
	}
}

func TestDiffIgnoresMovesAndStateOrder(t *testing.T) {
	before := []Node{{Key: "a", Role: "checkbox", X: 1, States: []string{"checked", "focused"}}}
	after := []Node{{Key: "a", Role: "checkbox", X: 9, States: []string{"focused", "checked"}}}
	d := DiffNodes(before, after)
	if !d.Empty() || d.String() != "no change" {
		t.Fatalf("diff: %+v", d)
	}
}

func TestRenderMatches(t *testing.T) {
	if got := RenderMatches(nil); got != "matches=0" {
		t.Errorf("empty: %q", got)
	}
	got := RenderMatches([]Node{{Ref: "e1", Role: "button", Name: "OK", X: 1, Y: 2}})
	if want := "matches=1\n[e1] button \"OK\" (1,2)"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestRenderActionOnly(t *testing.T) {
	n := Node{Ref: "e7", Role: "menuitem", Name: "Open Parent", X: 135, Y: 18, ActionOnly: true}
	if got, want := line(n), `[e7] menuitem "Open Parent" (action)`; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if got, want := (Diff{Added: []Node{n}}).String(), `+ [e7] menuitem "Open Parent" (action)`; got != want {
		t.Fatalf("diff %q, want %q", got, want)
	}
}

func TestDiffCap(t *testing.T) {
	var after []Node
	for i := 0; i < 700; i++ {
		after = append(after, Node{Key: fmt.Sprintf("k%d", i), Role: "option", Name: "opt"})
	}
	count := func(d Diff) int { return strings.Count(d.String(), "\n") + 1 }
	d := DiffNodes(nil, after)
	if got := count(d.Cap(0)); got != DefaultMaxChanges+1 {
		t.Fatalf("default cap: %d lines", got)
	}
	if s := d.Cap(0).String(); !strings.HasSuffix(s, "+ +650 more added") {
		t.Fatalf("summary: %q", s[len(s)-30:])
	}
	if got := count(d.Cap(10)); got != 11 {
		t.Fatalf("max_changes 10: %d lines", got)
	}
	if got := count(d.Cap(-1)); got != 700 {
		t.Fatalf("negative: %d lines", got)
	}
	r := DiffNodes(after, nil).Cap(0).String()
	if !strings.HasSuffix(r, "- +650 more removed") {
		t.Fatalf("removed summary: %q", r[len(r)-30:])
	}
	small := DiffNodes(nil, after[:3])
	if small.Cap(0).String() != small.String() || small.Cap(0).MoreAdded != 0 {
		t.Fatal("small diff changed")
	}
}

func TestRenderATSPINested(t *testing.T) {
	nodes := []Node{
		{Key: "atspi:b:/w", Role: "dialog", Name: "Sound"},
		{Key: "atspi:b:/p", Parent: "atspi:b:/w", Role: "panel", Name: "Output"},
		{Key: "atspi:b:/s", Parent: "atspi:b:/p", Role: "slider", Name: "Volume", Value: "40", Range: "0..100", Desc: "Master volume"},
		{Key: "atspi:b:/t", Parent: "atspi:b:/p", Role: "textbox", Name: "Email", Value: "a b"},
	}
	got := strings.Split(Render(Header{Source: "atspi"}, Filter(nodes, ModeFull, "")), "\n")
	want := []string{
		`[] dialog "Sound" (0,0)`,
		`  [] panel "Output" (0,0)`,
		`    [] slider "Volume" = 40 [0..100] (desc: "Master volume") (0,0)`,
		`    [] textbox "Email" = "a b" (0,0)`,
	}
	if len(got) != 5 {
		t.Fatalf("got %q", got)
	}
	for i, w := range want {
		if got[i+1] != w {
			t.Errorf("line %d: got %q, want %q", i, got[i+1], w)
		}
	}
	// Interactive: the panel is dropped, so the controls nest under the dialog.
	got = strings.Split(Render(Header{Source: "atspi"}, Filter(nodes, ModeInteractive, "")), "\n")
	if got[2] != `  [] slider "Volume" = 40 [0..100] (desc: "Master volume") (0,0)` {
		t.Errorf("interactive: %q", got)
	}
	// A CDP node keeps the flat format.
	if l := Render(Header{Source: "cdp"}, []Node{{Key: "cdp:t:1", Role: "slider", Value: "4", Depth: 2}}); !strings.Contains(l, "\n[] slider \"\" value=\"4\" (0,0)") {
		t.Errorf("cdp: %q", l)
	}
}

func TestDiffRemovedAsRefs(t *testing.T) {
	d := Diff{
		Removed:     []Node{{Ref: "e8", Role: "tab", Name: "A"}, {Ref: "e9", Role: "tab", Name: "B"}, {Ref: "e10", Role: "tab", Name: "C"}},
		MoreRemoved: 2,
	}
	if got, want := d.String(), "- removed: e8 e9 e10 (5)"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	d = Diff{Removed: []Node{{Role: "tab", Name: "A"}}}
	if got := d.String(); got != `- [] tab "A"` && !strings.HasPrefix(got, "- ") {
		t.Fatalf("no-ref node: %q", got)
	}
}
