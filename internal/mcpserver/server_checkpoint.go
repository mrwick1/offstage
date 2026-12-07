package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/hexadecimil/offstage/internal/audit"
	"github.com/hexadecimil/offstage/internal/checkpoint"
	"github.com/hexadecimil/offstage/internal/desktop"
	"github.com/hexadecimil/offstage/internal/screen"
	"github.com/hexadecimil/offstage/internal/session"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type checkpointCaptureIn struct {
	Run     string `json:"run" jsonschema:"run you choose, for example before or after; letters, digits, _ and -; it belongs to your session"`
	Name    string `json:"name" jsonschema:"checkpoint name, same rules; a second capture of the name replaces the first"`
	Source  string `json:"source" jsonschema:"screen: native capture of an owned cage screen. bare: screenshot of a Bare session"`
	Screen  string `json:"screen,omitempty" jsonschema:"the owned screen to capture (source screen); for source bare, the cage screen that shows the browser, if any"`
	Session string `json:"session,omitempty" jsonschema:"the open Bare session (source bare)"`
}

type checkpointCompareIn struct {
	RunA string `json:"run_a" jsonschema:"first run"`
	RunB string `json:"run_b" jsonschema:"second run"`
	Name string `json:"name" jsonschema:"checkpoint captured in both runs"`
	Diff bool   `json:"diff,omitempty" jsonschema:"also return the changed-pixel ratio and bounding box"`
}

// checkpointSurface opens the screen behind a native checkpoint. A test replaces it.
var checkpointSurface = func(s *Server, name string) (screen.Surface, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, cl, err := s.resolve(name, true)
	return cl, err
}

const (
	checkpointCaptureDesc = "Store one named frame in a run you choose. It captures only when you call it, never on its own. source screen: native capture of an owned screen. source bare: screenshot of an open Bare session (session, and screen if the browser is in a cage). It records run, name, source and the real size of the frame. The human's desktop is refused."
	checkpointCompareDesc = "Return checkpoint name of two runs as two labeled images. Frames of different size are refused. diff:true adds the changed-pixel ratio and bounding box."
)

// registerCheckpoint adds checkpoint_capture and checkpoint_compare. They run
// outside the server lock: a Bare capture takes it itself.
func (s *Server) registerCheckpoint(srv *mcp.Server) {
	addContext(srv, "checkpoint_capture", checkpointCaptureDesc, func(ctx context.Context, in checkpointCaptureIn) (*mcp.CallToolResult, []audit.Option, error) {
		res, err := s.checkpointCapture(ctx, in)
		return res, nil, err
	}, s)
	add(srv, "checkpoint_compare", checkpointCompareDesc, func(in checkpointCompareIn) (*mcp.CallToolResult, []audit.Option, error) {
		res, err := checkpointCompare(in)
		return res, nil, err
	}, s)
}

func (s *Server) checkpointCapture(ctx context.Context, in checkpointCaptureIn) (*mcp.CallToolResult, error) {
	id := session.Current()
	if err := checkpoint.Authorize(in.Run, id); err != nil {
		return nil, err
	}
	if err := checkpoint.ValidName("name", in.Name); err != nil {
		return nil, err
	}
	var data []byte
	switch in.Source {
	case checkpoint.SourceScreen:
		if in.Screen == "" {
			return nil, fmt.Errorf("source screen needs screen")
		}
		if desktop.IsDesktop(in.Screen) {
			return nil, fmt.Errorf("a checkpoint never captures the human's desktop")
		}
		cl, err := checkpointSurface(s, in.Screen)
		if err != nil {
			return nil, err
		}
		if data, err = checkpoint.Capture(cl); err != nil {
			return nil, err
		}
	case checkpoint.SourceBare:
		if in.Session == "" {
			return nil, fmt.Errorf("source bare needs session")
		}
		args := map[string]any{"session": in.Session, "inline": true}
		if in.Screen != "" {
			if desktop.IsDesktop(in.Screen) {
				return nil, fmt.Errorf("a checkpoint never captures the human's desktop")
			}
			args["screen"] = in.Screen
		}
		res, err := s.callBare(ctx, "screenshot", args, false)
		if err != nil {
			return nil, err
		}
		if res.IsError {
			return nil, fmt.Errorf("Bare screenshot failed: %s", strings.TrimSpace(textResultText(res)))
		}
		for _, c := range res.Content {
			if img, ok := c.(*mcp.ImageContent); ok {
				data = img.Data
				break
			}
		}
		if data == nil {
			return nil, fmt.Errorf("Bare returned no image")
		}
	default:
		return nil, fmt.Errorf("invalid source %q: use %s or %s", in.Source, checkpoint.SourceScreen, checkpoint.SourceBare)
	}
	c, err := checkpoint.Save(checkpoint.Checkpoint{Run: in.Run, Name: in.Name, Source: in.Source, Screen: in.Screen, Session: in.Session}, data, id)
	if err != nil {
		return nil, err
	}
	return textResult(c), nil
}

func checkpointCompare(in checkpointCompareIn) (*mcp.CallToolResult, error) {
	p, err := checkpoint.LoadPair(in.RunA, in.RunB, in.Name, session.Current())
	if err != nil {
		return nil, err
	}
	label := func(side string, c *checkpoint.Checkpoint) *mcp.TextContent {
		return &mcp.TextContent{Text: fmt.Sprintf("%s: run %s, checkpoint %s, source %s, %dx%d, %s", side, c.Run, c.Name, c.Source, c.Width, c.Height, c.Time)}
	}
	summary := map[string]any{"run_a": in.RunA, "run_b": in.RunB, "name": in.Name, "width": p.A.Width, "height": p.A.Height}
	if in.Diff {
		d, err := p.Diff()
		if err != nil {
			return nil, err
		}
		summary["diff"] = map[string]any{"ratio": d.Ratio, "bbox": map[string]int{"x": d.BBox.Min.X, "y": d.BBox.Min.Y, "w": d.BBox.Dx(), "h": d.BBox.Dy()}}
	}
	raw, _ := json.Marshal(summary)
	return &mcp.CallToolResult{Content: []mcp.Content{
		label("A", p.A), &mcp.ImageContent{Data: p.DataA, MIMEType: "image/png"},
		label("B", p.B), &mcp.ImageContent{Data: p.DataB, MIMEType: "image/png"},
		&mcp.TextContent{Text: string(raw)},
	}}, nil
}
