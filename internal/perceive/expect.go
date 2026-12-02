package perceive

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// ExpectLine is one parsed check: a locator and a predicate.
//
//	[expect] LOC visible|hidden|enabled|disabled|checked|unchecked|focused
//	[expect] LOC count N
//	[expect] LOC text="x" | text~"x" | value="x" | value~"x"
//
// LOC is one or more of ref=e7, role=button, name="Save", name~"part".
// "=" is an exact match. "~" is a case-insensitive substring match.
type ExpectLine struct {
	Raw             string
	ref, role, name string
	nameSub         bool
	pred            string // a bare predicate, "count", "text" or "value"
	n               int    // count
	arg             string // text or value
	sub             bool   // text or value: substring
}

// expectTok is a word, or a key with its operator and value.
type expectTok struct{ key, op, val string }

func scanExpect(s string) ([]expectTok, error) {
	var toks []expectTok
	r := []rune(s)
	for i := 0; i < len(r); {
		if r[i] == ' ' || r[i] == '\t' {
			i++
			continue
		}
		j := i
		for j < len(r) && !strings.ContainsRune(" \t=~", r[j]) {
			j++
		}
		if j == len(r) || r[j] == ' ' || r[j] == '\t' {
			toks = append(toks, expectTok{key: string(r[i:j])})
			i = j
			continue
		}
		t := expectTok{key: string(r[i:j]), op: string(r[j])}
		j++
		var b strings.Builder
		if j < len(r) && r[j] == '"' {
			for j++; ; j++ {
				if j >= len(r) {
					return nil, fmt.Errorf("unterminated quote after %s%s", t.key, t.op)
				}
				if r[j] == '"' {
					j++
					break
				}
				if r[j] == '\\' && j+1 < len(r) {
					j++
				}
				b.WriteRune(r[j])
			}
		} else {
			for ; j < len(r) && r[j] != ' ' && r[j] != '\t'; j++ {
				b.WriteRune(r[j])
			}
		}
		t.val = b.String()
		toks = append(toks, t)
		i = j
	}
	return toks, nil
}

// ParseExpect parses expect lines, one per line. Blank lines and lines that
// start with # are skipped. A line may start with the word "expect".
func ParseExpect(s string) ([]ExpectLine, error) {
	var out []ExpectLine
	for _, raw := range strings.Split(s, "\n") {
		raw = strings.TrimSpace(raw)
		if raw == "" || strings.HasPrefix(raw, "#") {
			continue
		}
		l, err := parseExpectLine(raw)
		if err != nil {
			return nil, fmt.Errorf("expect %q: %v", raw, err)
		}
		out = append(out, l)
	}
	return out, nil
}

func parseExpectLine(raw string) (ExpectLine, error) {
	toks, err := scanExpect(raw)
	if err != nil {
		return ExpectLine{}, err
	}
	if len(toks) > 0 && toks[0].key == "expect" && toks[0].op == "" {
		toks = toks[1:]
	}
	l := ExpectLine{Raw: raw}
	hasLoc := false
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if t.op != "" && t.op != "=" && t.op != "~" {
			return l, fmt.Errorf("unknown operator %q", t.op)
		}
		switch {
		case t.op != "" && t.key == "ref" && t.op == "=":
			l.ref, hasLoc = t.val, true
		case t.op != "" && t.key == "role" && t.op == "=":
			l.role, hasLoc = t.val, true
		case t.op != "" && t.key == "name":
			l.name, l.nameSub, hasLoc = t.val, t.op == "~", true
		case t.op != "" && (t.key == "text" || t.key == "value"):
			if l.pred != "" {
				return l, fmt.Errorf("more than one check")
			}
			l.pred, l.arg, l.sub = t.key, t.val, t.op == "~"
		case t.op != "":
			return l, fmt.Errorf("unknown locator or check %s%s", t.key, t.op)
		case t.key == "count":
			if l.pred != "" || i+1 >= len(toks) || toks[i+1].op != "" {
				return l, fmt.Errorf("count needs a number")
			}
			n, err := strconv.Atoi(toks[i+1].key)
			if err != nil || n < 0 {
				return l, fmt.Errorf("count needs a number")
			}
			l.pred, l.n = "count", n
			i++
		case slices.Contains([]string{"visible", "hidden", "enabled", "disabled", "checked", "unchecked", "focused", "selected", "expanded", "collapsed"}, t.key):
			if l.pred != "" {
				return l, fmt.Errorf("more than one check")
			}
			l.pred = t.key
		default:
			return l, fmt.Errorf("unknown word %q", t.key)
		}
	}
	switch {
	case !hasLoc:
		return l, fmt.Errorf("no locator (ref=, role=, name=)")
	case l.pred == "":
		return l, fmt.Errorf("no check (visible, hidden, enabled, disabled, checked, unchecked, focused, count N, text=, value=)")
	}
	return l, nil
}

func eqOrSub(have, want string, sub bool) bool {
	if sub {
		return strings.Contains(strings.ToLower(have), strings.ToLower(want))
	}
	return have == want
}

// matches returns the nodes the locator names.
func (l ExpectLine) matches(nodes []Node, t *Table) ([]Node, error) {
	var out []Node
	if l.ref != "" {
		old, ok := t.Lookup(l.ref)
		if !ok {
			return nil, fmt.Errorf("unknown ref %s", l.ref)
		}
		for _, n := range nodes {
			if n.Key == old.Key {
				n.Ref = l.ref
				out = append(out, n)
			}
		}
	} else {
		out = slices.Clone(nodes)
		t.fillRefs(out)
	}
	return slices.DeleteFunc(out, func(n Node) bool {
		return (l.role != "" && n.Role != l.role) || (l.name != "" && !eqOrSub(n.Name, l.name, l.nameSub))
	}), nil
}

// check returns "" when the line holds, else what was found.
func (l ExpectLine) check(nodes []Node, t *Table) string {
	m, err := l.matches(nodes, t)
	if err != nil {
		return err.Error()
	}
	if l.pred == "count" {
		if len(m) == l.n {
			return ""
		}
		return fmt.Sprintf("count %d", len(m))
	}
	if l.pred == "hidden" {
		if i := slices.IndexFunc(m, func(n Node) bool { return !n.Offscreen }); i >= 0 {
			return "visible: " + found(m[i:i+1], len(m))
		}
		return ""
	}
	if len(m) == 0 {
		return "no element matches"
	}
	ok := func(n Node) bool {
		switch l.pred {
		case "visible":
			return !n.Offscreen
		case "enabled":
			return !slices.Contains(n.States, "disabled")
		case "disabled", "checked", "focused", "selected", "expanded":
			return slices.Contains(n.States, l.pred)
		case "unchecked":
			return !slices.Contains(n.States, "checked")
		case "collapsed":
			return !slices.Contains(n.States, "expanded")
		case "text":
			return eqOrSub(n.Name, l.arg, l.sub) || eqOrSub(n.Value, l.arg, l.sub)
		}
		return eqOrSub(n.Value, l.arg, l.sub) // value
	}
	if slices.ContainsFunc(m, ok) {
		return ""
	}
	return found(m[:1], len(m))
}

func found(m []Node, total int) string {
	s := line(m[0])
	if total > 1 {
		s += fmt.Sprintf(" (+%d more)", total-1)
	}
	return s
}

// CheckExpect reads src once, after the action, and checks every line. It
// returns the report text and whether every line held. It never polls: Act
// has already waited for the tree to settle.
func CheckExpect(ctx context.Context, src Source, t *Table, lines []ExpectLine) (string, bool) {
	nodes, err := src.Nodes(ctx)
	if err != nil {
		return fmt.Sprintf("expect: FAILED %s: cannot read the screen: %v", lines[0].Raw, err), false
	}
	nodes = Filter(nodes, ModeFull, "")
	var fails []string
	for _, l := range lines {
		if f := l.check(nodes, t); f != "" {
			fails = append(fails, fmt.Sprintf("expect: FAILED %s: %s", l.Raw, f))
		}
	}
	if len(fails) == 0 {
		return "expect: ok", true
	}
	return strings.Join(fails, "\n"), false
}
