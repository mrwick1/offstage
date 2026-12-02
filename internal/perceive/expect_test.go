package perceive

import (
	"context"
	"strings"
	"testing"
)

func expectFixture() (*fakeSource, *Table) {
	nodes := []Node{
		{Key: "k1", Role: "button", Name: "Save", X: 10, Y: 10},
		{Key: "k2", Role: "button", Name: "Cancel", X: 20, Y: 10, States: []string{"disabled"}},
		{Key: "k3", Role: "checkbox", Name: "Remember", X: 30, Y: 10, States: []string{"checked", "focused"}},
		{Key: "k4", Role: "textbox", Name: "Email", Value: "a@b.co", X: 40, Y: 10},
		{Key: "k5", Role: "button", Name: "Far", Offscreen: true},
		{Key: "k6", Role: "button", Name: "Save as", X: 50, Y: 10},
	}
	src := &fakeSource{name: "atspi", reads: [][]Node{nodes}}
	tb := NewTable()
	cp := append([]Node(nil), nodes...)
	tb.Assign(cp) // e1..e6 in order
	return src, tb
}

func TestExpectLines(t *testing.T) {
	src, tb := expectFixture()
	cases := []struct {
		line string
		fail string // "" means the line holds; else a part of what was found
	}{
		{`ref=e1 visible`, ""},
		{`expect role=button name="Save" enabled`, ""},
		{`role=button name="Cancel" disabled`, ""},
		{`role=button name="Cancel" enabled`, `button "Cancel"`},
		{`role=checkbox checked`, ""},
		{`role=checkbox selected`, `checkbox "Remember"`},
		{`role=checkbox focused`, ""},
		{`role=button name="Save" unchecked`, ""},
		{`role=checkbox unchecked`, `checkbox "Remember"`},
		{`name~"save" count 2`, ""},
		{`role=button count 3`, "count 4"},
		{`role=textbox value="a@b.co"`, ""},
		{`role=textbox value~"B.CO"`, ""},
		{`role=textbox value="x"`, `[e4] textbox "Email" value="a@b.co"`},
		{`role=textbox text="Email"`, ""},
		{`name="Far" hidden`, ""},
		{`name="Nope" hidden`, ""},
		{`name="Save" hidden`, "visible:"},
		{`name="Far" visible`, `button "Far"`},
		{`name="Nope" visible`, "no element matches"},
		{`name="Nope" count 0`, ""},
		{`ref=e99 visible`, "unknown ref e99"},
		{`name~"Save" visible`, ""},
	}
	for _, c := range cases {
		lines, err := ParseExpect(c.line)
		if err != nil {
			t.Fatalf("%s: %v", c.line, err)
		}
		got, ok := CheckExpect(context.Background(), src, tb, lines)
		switch {
		case c.fail == "" && (!ok || got != "expect: ok"):
			t.Errorf("%s: want ok, got %q", c.line, got)
		case c.fail != "" && (ok || !strings.Contains(got, "FAILED") || !strings.Contains(got, c.fail)):
			t.Errorf("%s: want failure with %q, got %q", c.line, c.fail, got)
		}
	}
}

func TestExpectParseErrors(t *testing.T) {
	for _, l := range []string{`visible`, `role=button`, `role=button flying`, `name="x`, `role=button count`, `role=button count x`, `role=button visible hidden`, `size=3 visible`, `role=button text="a" value="b"`} {
		if _, err := ParseExpect(l); err == nil {
			t.Errorf("%q parsed", l)
		}
	}
}

func TestExpectParseMany(t *testing.T) {
	lines, err := ParseExpect("# c\n\nexpect ref=e1 visible\nname=\"a \\\"q\\\" b\" count 0\n")
	if err != nil || len(lines) != 2 || lines[1].name != `a "q" b` {
		t.Fatalf("%v %+v", err, lines)
	}
}

func TestExpectReportsEveryFailure(t *testing.T) {
	src, tb := expectFixture()
	lines, _ := ParseExpect("name=\"Cancel\" enabled\nname=\"Save\" visible\nname=\"Nope\" visible")
	got, ok := CheckExpect(context.Background(), src, tb, lines)
	if ok || strings.Count(got, "FAILED") != 2 {
		t.Fatalf("%v %q", ok, got)
	}
}
