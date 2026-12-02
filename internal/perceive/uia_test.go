package perceive

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/hexadecimil/offstage/internal/registry"
	"github.com/hexadecimil/offstage/internal/screen"
	"github.com/hexadecimil/offstage/internal/winapps"
)

// fakeUIA replaces the helper: one window with a button and a field.
func fakeUIA(t *testing.T, do func(key, act, text string) error) *[]string {
	t.Helper()
	var calls []string
	oldTree, oldDo := uiaTree, uiaDo
	t.Cleanup(func() { uiaTree, uiaDo = oldTree, oldDo })
	uiaTree = func(context.Context, []uint64) ([]winapps.Node, bool, error) {
		return []winapps.Node{
			{Key: "a:1", Role: "dialog", Name: "Calc", X: 100, Y: 100, W: 200, H: 200},
			{Key: "a:2", Parent: "a:1", Role: "button", Name: "Seven", X: 20, Y: 30, W: 10, H: 10},
			{Key: "a:3", Parent: "a:1", Role: "textbox", Name: "Note", X: 50, Y: 60, W: 40, H: 10},
		}, false, nil
	}
	uiaDo = func(_ context.Context, key, act, text, _ string) (string, error) {
		calls = append(calls, act+" "+key+" "+text)
		return "", do(key, act, text)
	}
	return &calls
}

// A windows-apps screen reads through uia, whatever auto would pick.
func TestChooseUIA(t *testing.T) {
	rec := &registry.Screen{Name: "w", Kind: screen.KindApps, Windows: []uint64{1}}
	src, err := Choose(context.Background(), rec, nil, "auto")
	if err != nil || src.Name() != "uia" {
		t.Fatalf("auto: %v %v", src, err)
	}
	if _, err := Choose(context.Background(), rec, nil, "atspi"); err == nil {
		t.Fatal("atspi on windows-apps: no error")
	}
}

// act sends click and type to the helper, with no pointer input.
func TestUIAActUsesHelper(t *testing.T) {
	fastTiming(t)
	calls := fakeUIA(t, func(string, string, string) error { return nil })
	src, tab := newUIA(&registry.Screen{Windows: []uint64{1}}), NewTable()
	if _, _, err := Snapshot(context.Background(), src, tab, SnapOpts{}); err != nil {
		t.Fatal(err)
	}
	seven, note := refOf(t, tab, "Seven"), refOf(t, tab, "Note")
	if _, err := act(context.Background(), nil, src, tab, ActOp{Ref: seven, Op: "click"}); err != nil {
		t.Fatal(err)
	}
	if _, err := act(context.Background(), nil, src, tab, ActOp{Ref: note, Op: "type", Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(*calls, "|"); got != "click a:2 |type a:3 hi" {
		t.Fatalf("calls %q", got)
	}
}

// key and hover would need the human's focus or pointer: refused.
func TestUIARefusesKey(t *testing.T) {
	fastTiming(t)
	fakeUIA(t, func(string, string, string) error { return nil })
	src, tab := newUIA(&registry.Screen{Windows: []uint64{1}}), NewTable()
	if _, _, err := Snapshot(context.Background(), src, tab, SnapOpts{}); err != nil {
		t.Fatal(err)
	}
	ref := refOf(t, tab, "Seven")
	for _, op := range []string{"key", "hover"} {
		_, err := act(context.Background(), nil, src, tab, ActOp{Ref: ref, Op: op, Keys: []string{"Return"}})
		var se *screen.Error
		if !errors.As(err, &se) || se.Code != screen.CodeUnsupported {
			t.Errorf("%s: %v", op, err)
		}
	}
}

// The helper's unsupported reply and stale key become offstage error codes.
func TestUIAErrorCodes(t *testing.T) {
	src := &uiaSource{hwnds: []uint64{1}}
	for want, err := range map[screen.Code]error{
		screen.CodeUnsupported: &winapps.UnsupportedError{Msg: "no pattern"},
		screen.CodeStaleRef:    errors.New("stale key a:9"),
	} {
		fakeUIA(t, func(string, string, string) error { return err })
		got := src.Do(context.Background(), "uia:a:9", ActOp{Op: "click"})
		var se *screen.Error
		if !errors.As(got, &se) || se.Code != want {
			t.Errorf("%v: got %v", err, got)
		}
	}
}

func refOf(t *testing.T, tab *Table, name string) string {
	t.Helper()
	for _, n := range tab.Nodes() {
		if n.Name == name {
			return n.Ref
		}
	}
	t.Fatalf("no ref for %s", name)
	return ""
}
