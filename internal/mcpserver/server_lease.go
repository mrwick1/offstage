package mcpserver

import (
	"encoding/json"

	"github.com/hexadecimil/offstage/internal/desktop"
	"github.com/hexadecimil/offstage/internal/screen"
)

// nativeMutators are the native tools that change what a cage screen shows
// or holds, and so stop while the human has the screen (screen.Gate).
// Observation and teardown are not in it: screenshot, snapshot, find, wait,
// watch and screen_destroy keep working. read_page scrolls the page,
// read_selection presses ctrl+c and clipboard_set writes the clipboard, so
// they count. TestEveryToolIsClassified keeps this list complete.
var nativeMutators = map[string]bool{
	"app_launch": true, "app_close": true, "chrome_navigate": true,
	"click": true, "double_click": true, "move": true, "scroll": true, "drag": true,
	"type": true, "key": true, "batch": true,
	"act": true, "steps": true,
	"read_page": true, "read_selection": true, "clipboard_set": true,
}

// bareReadOnly are the Bare tools that never change the page. Every other
// Bare tool, one that a later Bare adds included, is a mutation. eval is
// read-only by contract (see the tool description).
var bareReadOnly = map[string]bool{
	"snapshot": true, "read": true, "find": true, "screenshot": true,
	"console": true, "network": true, "diagnose": true, "sessions": true,
	"eval": true, "save_state": true, "save_test": true,
}

func bareMutates(name string) bool { return !bareReadOnly[name] }

// gateScreen takes the gate of the screen that a native call targets. The
// human's desktop has no lease. A call whose screen cannot be found passes:
// its handler reports that.
func (s *Server) gateScreen(in any) (func(), error) {
	noop := func() {}
	b, err := json.Marshal(in)
	if err != nil {
		return noop, nil
	}
	var a struct{ Screen string }
	if json.Unmarshal(b, &a) != nil || desktop.IsDesktop(a.Screen) {
		return noop, nil
	}
	name := a.Screen
	if name == "" {
		rec, _, err := s.resolve("", false)
		if err != nil {
			return noop, nil
		}
		name = rec.Name
	}
	if screen.ValidateName(name) != nil {
		return noop, nil
	}
	return screen.Gate(name)
}
