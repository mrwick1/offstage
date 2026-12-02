package perceive

import (
	"context"
	"strings"
	"testing"
)

func revSource() *fakeSource {
	a := []Node{button("k1", "Save", 1, 1), button("k2", "Open", 2, 2)}
	b := []Node{button("k1", "Save", 1, 1), button("k3", "Close", 3, 3)}
	return &fakeSource{name: "cdp", reads: [][]Node{a, b, b, b, b}}
}

func TestSnapshotRevCounts(t *testing.T) {
	src, tb := revSource(), NewTable()
	ctx := context.Background()
	out, err := SnapshotRev(ctx, src, tb, SnapOpts{}, 0)
	if err != nil || !strings.HasPrefix(out, "rev: 1\nsource=cdp nodes=2 truncated=false\n") {
		t.Fatalf("%v %q", err, out)
	}
	out, _ = SnapshotRev(ctx, src, tb, SnapOpts{}, 0)
	if !strings.HasPrefix(out, "rev: 2\nsource=cdp") {
		t.Fatalf("%q", out)
	}
}

func TestSnapshotSinceReturnsDiff(t *testing.T) {
	src, tb := revSource(), NewTable()
	ctx := context.Background()
	SnapshotRev(ctx, src, tb, SnapOpts{}, 0) // rev 1: Save, Open
	out, err := SnapshotRev(ctx, src, tb, SnapOpts{}, 1)
	if err != nil {
		t.Fatal(err)
	}
	want := "rev: 2\n- removed: e2 (1)\n+ [e3] button \"Close\" (3,3)"
	if out != want {
		t.Fatalf("got %q want %q", out, want)
	}
	// Nothing changed since rev 2.
	if out, _ = SnapshotRev(ctx, src, tb, SnapOpts{}, 2); out != "rev: 3\nno change" {
		t.Fatalf("%q", out)
	}
}

func TestSnapshotSinceUnknownRev(t *testing.T) {
	ctx := context.Background()
	for name, since := range map[string]int{"older": 1, "future": 9, "negative": -1} {
		src, tb := revSource(), NewTable()
		SnapshotRev(ctx, src, tb, SnapOpts{}, 0)
		SnapshotRev(ctx, src, tb, SnapOpts{}, 0) // rev 2
		out, err := SnapshotRev(ctx, src, tb, SnapOpts{}, since)
		if err != nil || !strings.HasPrefix(out, "rev: 3\nsince: unknown rev, full outline\nsource=cdp nodes=2") {
			t.Errorf("%s: %v %q", name, err, out)
		}
	}
}

// since never diffs two different views.
func TestSnapshotSinceOtherScopeIsFull(t *testing.T) {
	src, tb := revSource(), NewTable()
	ctx := context.Background()
	SnapshotRev(ctx, src, tb, SnapOpts{}, 0)
	out, _ := SnapshotRev(ctx, src, tb, SnapOpts{Mode: ModeFull}, 1)
	if !strings.Contains(out, "since: unknown rev, full outline") {
		t.Fatalf("%q", out)
	}
}

func TestSnapshotHeaderExtra(t *testing.T) {
	src := &fakeSource{name: "atspi", reads: [][]Node{{button("k1", "Save", 1, 1)}}}
	out, err := SnapshotRev(context.Background(), src, NewTable(), SnapOpts{HeaderExtra: "windows=0xa,0xb"}, 0)
	if err != nil || !strings.HasPrefix(out, "rev: 1\nsource=atspi nodes=1 truncated=false windows=0xa,0xb\n") {
		t.Fatalf("%v %q", err, out)
	}
}
