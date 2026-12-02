package mcpserver

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/hexadecimil/offstage/internal/screen"
)

type clipIn struct {
	Screen string `json:"screen,omitempty" jsonschema:"optional with one screen"`
	Text   string `json:"text,omitempty" jsonschema:"text (clipboard_set only)"`
}

// registerClip adds the clipboard tools.
func (s *Server) registerClip(srv *mcp.Server) {
	tool(s, srv, "clipboard_get", "Read the clipboard of a screen (not the human's clipboard).", s.clipboardGet)
	tool(s, srv, "read_selection", "Return the exact selected text of the focused window (no OCR). Sends ctrl+c: not for terminals. Restores the clipboard.", s.readSelection)
	tool(s, srv, "clipboard_set", "Put text on the clipboard of a screen (not the human's clipboard); paste it in the app with key ctrl+v.", s.clipboardSet)
}

func (s *Server) clipboardGet(in clipIn) (*mcp.CallToolResult, error) {
	if err := refuseDesktop(in.Screen, "the clipboard tools have no desktop equivalent"); err != nil {
		return nil, err
	}
	rec, _, err := s.resolve(in.Screen, false)
	if err != nil {
		return nil, err
	}
	text, err := screen.ClipboardGet(rec)
	if err != nil {
		return nil, err
	}
	return textResult(map[string]any{"screen": rec.Name, "text": text}), nil
}

func (s *Server) clipboardSet(in clipIn) (*mcp.CallToolResult, error) {
	if err := refuseDesktop(in.Screen, "the clipboard tools have no desktop equivalent"); err != nil {
		return nil, err
	}
	rec, _, err := s.resolve(in.Screen, false)
	if err != nil {
		return nil, err
	}
	if err := screen.ClipboardSet(rec, in.Text); err != nil {
		return nil, err
	}
	return textResult(map[string]string{"status": "ok"}), nil
}

func (s *Server) readSelection(in clipIn) (*mcp.CallToolResult, error) {
	if err := refuseDesktop(in.Screen, "read_selection has no desktop equivalent"); err != nil {
		return nil, err
	}
	rec, cl, err := s.resolve(in.Screen, true)
	if err != nil {
		return nil, err
	}
	text, err := screen.ReadSelection(rec, cl)
	if err != nil {
		return nil, err
	}
	return textResult(map[string]any{"screen": rec.Name, "text": text}), nil
}
