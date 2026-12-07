package perceive

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/hexadecimil/offstage/internal/hypr"
)

func TestATSPIDesktopOffset(t *testing.T) {
	app := obj("/app", "application", "thunar", [4]int{})
	win := obj("/win", "frame", "Home", [4]int{0, 0, 500, 400})
	win.Parent = "/app"
	btn := obj("/btn", "push button", "Back", [4]int{5, 15, 10, 10}) // centre (10,20) in the window
	btn.Parent = "/win"
	wins := []hypr.Client{{Address: "0xa", PID: 1, Title: "Home", At: [2]int{100, 200}, Size: [2]int{500, 400}}}
	nodes, err := newDesktopATSPIWith(&fakeTree{objs: []accessible{app, win, btn}}, wins, false).Nodes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range nodes {
		if n.Name == "Back" {
			if n.X != 110 || n.Y != 220 {
				t.Fatalf("Back at (%d,%d), want (110,220)", n.X, n.Y)
			}
			return
		}
	}
	t.Fatalf("no Back node in %+v", nodes)
}

func TestATSPIDesktopKeepsNamedWindow(t *testing.T) {
	app := obj("/app", "application", "app", [4]int{})
	a := obj("/a", "frame", "A", [4]int{0, 0, 100, 100})
	a.Parent = "/app"
	inA := obj("/a1", "push button", "InA", [4]int{0, 0, 10, 10})
	inA.Parent = "/a"
	b := obj("/b", "frame", "B", [4]int{0, 0, 100, 100})
	b.Parent = "/app"
	inB := obj("/b1", "push button", "InB", [4]int{0, 0, 10, 10})
	inB.Parent = "/b"
	pop := obj("/p", "window", "", [4]int{0, 0, 50, 80})
	pop.Parent = "/app"
	item := obj("/p1", "menu item", "Open", [4]int{0, 0, 40, 10})
	item.Parent = "/p"
	f := &fakeTree{objs: []accessible{app, a, inA, b, inB, pop, item}}
	win := hypr.Client{Address: "0xa", PID: 1, Title: "A"}
	nodes, err := newDesktopATSPIWith(f, []hypr.Client{win}, true).Nodes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range nodes {
		if n.Name == "B" || n.Name == "InB" {
			t.Fatalf("node %q of window B in %+v", n.Name, nodes)
		}
	}
	for _, want := range []string{"InA", "Open"} {
		if !slices.ContainsFunc(nodes, func(n Node) bool { return n.Name == want }) {
			t.Fatalf("no %s in %+v (a popup menu stays with its app's window)", want, nodes)
		}
	}
	win.Title = "C"
	_, err = newDesktopATSPIWith(f, []hypr.Client{win}, true).Nodes(context.Background())
	if err == nil || !strings.Contains(err.Error(), "unsupported_input") {
		t.Fatalf("unmatched title of two windows: err %v, want unsupported_input", err)
	}
}

func TestATSPIDesktopFiltersPIDs(t *testing.T) {
	mine := obj("/a", "push button", "Mine", [4]int{0, 0, 10, 10})
	other := obj("/b", "push button", "Other", [4]int{0, 0, 10, 10})
	other.Bus, other.PID = ":1.9", 2
	wins := []hypr.Client{{Address: "0xa", PID: 1}}
	nodes, err := newDesktopATSPIWith(&fakeTree{objs: []accessible{mine, other}}, wins, false).Nodes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 1 || nodes[0].Name != "Mine" {
		t.Fatalf("got %+v, want only Mine", nodes)
	}
}

func TestChooseDesktopOrder(t *testing.T) {
	stubChoose(t, false, true)
	p, a, c, n := devToolsPort, pidsHaveApps, newCDP, newDesktopATSPI
	t.Cleanup(func() { devToolsPort, pidsHaveApps, newCDP, newDesktopATSPI = p, a, c, n })
	newCDP = func(context.Context, int) (Source, error) { return &fakeSource{name: "cdp"}, nil }
	newDesktopATSPI = func(context.Context, []hypr.Client, bool) (Source, error) { return &fakeSource{name: "atspi"}, nil }
	target := Target{Windows: []hypr.Client{{Address: "0xa", PID: 7}}}
	for _, c := range []struct {
		port int
		apps bool
		want string
	}{{9222, true, "cdp"}, {0, true, "atspi"}, {0, false, "ocr"}} {
		devToolsPort = func(int) int { return c.port }
		pidsHaveApps = func(context.Context, []int) bool { return c.apps }
		src, err := ChooseDesktop(context.Background(), nil, target, "auto")
		if err != nil || src.Name() != c.want {
			t.Fatalf("port=%d apps=%v: got %v, %v, want %s", c.port, c.apps, src, err, c.want)
		}
	}
	ocrOK = func() bool { return false }
	if _, err := ChooseDesktop(context.Background(), nil, target, "auto"); err == nil {
		t.Fatal("no source accepted")
	}
}
