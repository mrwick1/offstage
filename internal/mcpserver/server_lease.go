package mcpserver

import (
	"encoding/json"

	"github.com/hexadecimil/offstage/internal/desktop"
	"github.com/hexadecimil/offstage/internal/registry"
	"github.com/hexadecimil/offstage/internal/screen"
)

// nativeMutators are the native tools that change what a cage screen shows
// or holds, and so stop while the human has the screen (screen.Gate).
// Observation and teardown are not in it: screenshot, snapshot, find, wait,
// watch and screen_destroy keep working. read_page scrolls the page,
// read_selection presses ctrl+c and clipboard_set writes the clipboard, so
// they count. TestEveryToolIsClassified keeps this list complete.
var nativeMutators = map[string]bool{
	"app_launch": true, "app_close": true, "chrome_navigate": true, "mirror": true,
	"click": true, "double_click": true, "move": true, "scroll": true, "drag": true,
	"type": true, "key": true, "batch": true,
	"act": true, "steps": true,
	"read_page": true, "read_selection": true, "clipboard_set": true,
}

// bareReadOnly are the Bare tools that never change the page. Every other
// Bare tool is gated on a visible screen. JavaScript evaluation can mutate
// the page even when a tool description asks callers to only observe.
var bareReadOnly = map[string]bool{
	"snapshot": true, "read": true, "find": true, "screenshot": true,
	"console": true, "network": true, "diagnose": true, "sessions": true,
	"save_state": true, "save_test": true,
}

func bareMutates(name string) bool { return !bareReadOnly[name] }

// gateScreen takes the gate for the resolved screen, including short names
// and the default screen of the session.
func (s *Server) gateScreen(in any) (func(), error) {
	var a struct{ Screen string }
	b, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &a); err != nil {
		return nil, err
	}
	if desktop.IsDesktop(a.Screen) {
		return func() {}, nil
	}
	rec, _, err := s.resolve(a.Screen, false)
	if err != nil {
		// Let the handler validate its arguments, but keep subsequent
		// resolutions from switching to a screen that appeared meanwhile.
		s.mutating = &mutationTarget{request: a.Screen, resolveErr: err}
		return func() { s.mutating = nil }, nil
	}
	return s.gateTarget(a.Screen, rec)
}

type mutationTarget struct {
	request    string
	record     *registry.Screen
	resolveErr error
}

// gateTarget binds later resolutions in this call to the same screen.
func (s *Server) gateTarget(name string, rec *registry.Screen) (func(), error) {
	release, err := screen.Gate(rec.Name)
	if err != nil {
		return nil, err
	}
	s.mutating = &mutationTarget{request: name, record: rec}
	return func() {
		s.mutating = nil
		release()
	}, nil
}
