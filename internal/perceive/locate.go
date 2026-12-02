package perceive

import (
	"context"
	"fmt"
)

// ParseLoc parses a locator alone: role=button name="Save" name~"part".
func ParseLoc(s string) (ExpectLine, error) {
	return parseExpectLine(s + " visible")
}

// maxNear caps the names that Locate offers when nothing matches.
const maxNear = 8

// Locate reads src and returns the nodes that l names, with refs assigned
// and the table updated as a snapshot would. It looks at interactive nodes
// first, then at every node. When nothing matches, near lists the names of
// the nodes that have the role of l, to correct a typo.
func Locate(ctx context.Context, src Source, t *Table, l ExpectLine) (got []Node, near []string, err error) {
	all, err := src.Nodes(ctx)
	if err != nil {
		return nil, nil, err
	}
	var set []Node
	for _, m := range []Mode{mode(src, ModeInteractive), ModeFull} {
		set = Filter(all, m, "")
		t.Assign(set)
		t.SetSource(src.Name())
		if got, err = l.matches(set, t); err != nil || len(got) > 0 {
			return got, nil, err
		}
	}
	for _, n := range set {
		if n.Name != "" && (l.role == "" || n.Role == l.role) && len(near) < maxNear {
			near = append(near, fmt.Sprintf("%s %q", n.Role, n.Name))
		}
	}
	return nil, near, nil
}
