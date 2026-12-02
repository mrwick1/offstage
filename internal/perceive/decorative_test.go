package perceive

import (
	"slices"
	"strings"
	"testing"
)

// A GTK combo box holds a button with the same box.
func gtkCombo() *fakeTree {
	return &fakeTree{objs: []accessible{
		obj("/win", "frame", "Dialog", [4]int{0, 0, 800, 600}),
		{Bus: ":1.5", Path: "/combo", Parent: "/win", Role: "combo box", Extents: [4]int{600, 100, 127, 28}, States: []string{"showing", "enabled"}, PID: 1},
		{Bus: ":1.5", Path: "/combo/btn", Parent: "/combo", Role: "push button", Extents: [4]int{600, 100, 127, 28}, States: []string{"showing", "enabled"}, PID: 1},
		{Bus: ":1.5", Path: "/named", Parent: "/combo", Role: "push button", Name: "Open", Extents: [4]int{600, 100, 127, 28}, States: []string{"showing", "enabled"}, PID: 1},
		{Bus: ":1.5", Path: "/smaller", Parent: "/combo", Role: "push button", Extents: [4]int{700, 100, 27, 28}, States: []string{"showing", "enabled"}, PID: 1},
		{Bus: ":1.5", Path: "/focused", Parent: "/combo", Role: "push button", Extents: [4]int{600, 100, 127, 28}, States: []string{"showing", "enabled", "focused"}, PID: 1},
	}}
}

func TestInteractiveDropsDecorativeATSPI(t *testing.T) {
	nodes := nodesOf(t, gtkCombo(), 1)
	got := Filter(nodes, ModeInteractive, "")
	var names []string
	for _, n := range got {
		names = append(names, n.Role+":"+n.Name+"@"+n.Key[strings.LastIndex(n.Key, ":")+1:])
	}
	want := "combobox:@/combo button:Open@/named button:@/smaller button:@/focused"
	if strings.Join(names, " ") != want {
		t.Fatalf("got %v want %s", names, want)
	}
	// The kept children now nest under the combo box.
	for _, n := range got[1:] {
		if n.Depth != 1 {
			t.Errorf("%s depth %d", n.Key, n.Depth)
		}
	}
}

func TestFullModeKeepsDecorative(t *testing.T) {
	nodes := nodesOf(t, gtkCombo(), 1)
	full := Filter(nodes, ModeFull, "")
	if len(full) != len(nodes) {
		t.Fatalf("full dropped %d of %d", len(nodes)-len(full), len(nodes))
	}
	if !strings.Contains(Render(Header{}, full), `button ""`) {
		t.Error("full lost the unnamed button")
	}
}

func TestInteractiveDropsDecorativeUIA(t *testing.T) {
	box := func(n Node) Node { n.X, n.Y, n.W, n.H = 10, 10, 50, 20; return n }
	nodes := []Node{
		box(Node{Key: "uia:1", Role: "combobox"}),
		box(Node{Key: "uia:2", Parent: "uia:1", Role: "button"}),
		box(Node{Key: "uia:3", Parent: "uia:1", Role: "button", Name: "Drop"}),
	}
	got := Filter(nodes, ModeInteractive, "")
	if len(got) != 2 || got[1].Key != "uia:3" {
		t.Fatalf("%+v", got)
	}
}

// Only a node that has a size and the parent's box is dropped, and only for AT-SPI and UIA.
func TestDecorativeStaysNarrow(t *testing.T) {
	zero := []Node{
		{Key: "atspi:1:/p", Role: "combobox"},
		{Key: "atspi:1:/c", Parent: "atspi:1:/p", Role: "button", Offscreen: true},
	}
	if got := Filter(zero, ModeInteractive, ""); len(got) != 2 {
		t.Errorf("a node with no size was dropped: %+v", got)
	}
	cdp := []Node{
		{Key: "cdp:1:1", Role: "combobox", X: 1, Y: 1, W: 5, H: 5},
		{Key: "cdp:1:2", Parent: "cdp:1:1", Role: "button", X: 1, Y: 1, W: 5, H: 5},
	}
	if got := Filter(cdp, ModeInteractive, ""); len(got) != 2 {
		t.Errorf("a CDP node was dropped: %+v", got)
	}
}

// The unnamed location bar of Thunar fills its parent box: it must stay.
func TestDecorativeKeepsUnnamedTextbox(t *testing.T) {
	nodes := nodesOf(t, thunarTree(t), thunarPID)
	got := Filter(nodes, ModeInteractive, "")
	for _, n := range nodes {
		if Interactive(n.Role) && !slices.ContainsFunc(got, func(g Node) bool { return g.Key == n.Key }) {
			t.Errorf("dropped %s %q at (%d,%d)", n.Role, n.Name, n.X, n.Y)
		}
	}
}
