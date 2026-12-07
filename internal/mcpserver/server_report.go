package mcpserver

import (
	"context"
	"fmt"
	"math"
	"strings"

	"github.com/hexadecimil/offstage/internal/audit"
	"github.com/hexadecimil/offstage/internal/desktop"
	"github.com/hexadecimil/offstage/internal/registry"
	"github.com/hexadecimil/offstage/internal/report"
	"github.com/hexadecimil/offstage/internal/screen"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type reportIn struct {
	Title     string `json:"title,omitempty" jsonschema:"required for a new preview: one line that names the offstage problem"`
	Expected  string `json:"expected,omitempty" jsonschema:"for a bug: what the tool should have done"`
	Actual    string `json:"actual,omitempty" jsonschema:"for a bug: what it did instead, with the error text; for other types: the details"`
	Screen    string `json:"screen,omitempty" jsonschema:"the agent screen it happened on; its tool calls go into the report"`
	Session   string `json:"session,omitempty" jsonschema:"the Bare browser session the problem happened in; default: the last Bare session of this agent"`
	Area      string `json:"area,omitempty" jsonschema:"crash, isolation-leak (a tool touched the human's desktop, cursor or focus), install, desktop or bare (a problem with the bare browser server, bare-mcp)"`
	Type      string `json:"type,omitempty" jsonschema:"bug (default), doubt, suggestion or feedback"`
	Confirmed bool   `json:"confirmed,omitempty" jsonschema:"true only after the human saw the preview and agreed to send it"`
	PreviewID string `json:"preview_id,omitempty" jsonschema:"with confirmed:true: the preview_id of the preview the human agreed to; that saved report is sent as it is"`
}

const reportDesc = "Report a problem with offstage itself (area bare: the bare browser server), never the app under test. type bug (default): an error your arguments did not cause, a success that did not happen, a touch on the human's desktop, cursor or focus, or a crash. doubt: unsure how to use offstage. suggestion: a tool or option that would help. feedback: once after a task that used offstage heavily; expected and actual may be empty for these three. One report per distinct item. It creates a local preview. Logs and images require their own settings. Show the preview to the human. After they agree, call again in the same session with only preview_id and confirmed:true."

type reportPreview struct {
	session *mcp.ServerSession
	entry   report.Entry
}

func (s *Server) registerReport(srv *mcp.Server) {
	addRequest(srv, "report_issue", reportDesc, func(_ context.Context, req *mcp.CallToolRequest, in reportIn) (*mcp.CallToolResult, []audit.Option, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		res, err := s.reportIssue(in, req.Session)
		return res, nil, err
	}, s)
}

func (s *Server) reportIssue(in reportIn, session *mcp.ServerSession) (*mcp.CallToolResult, error) {
	if in.Confirmed && in.PreviewID != "" {
		return s.confirmReport(in.PreviewID, session)
	}
	b, err := s.buildReport(in)
	if err != nil {
		return nil, err
	}
	p, err := report.SavePreview(b)
	if err != nil {
		return nil, screen.Errf(screen.CodeUnsupported, "", "save the preview: %v", err)
	}
	if s.reportPreviews == nil {
		s.reportPreviews = make(map[string]reportPreview)
	}
	s.reportPreviews[p.ID] = reportPreview{session: session, entry: p}
	return textResult(map[string]any{
		"preview":    fmt.Sprintf("Title: %s\nPlatform: %s\nVersion: %s\n\n%s", b.Meta.Title, b.Meta.Platform, b.Meta.Version, b.Meta.Body),
		"preview_id": p.ID,
		"files":      b.Files,
		"bytes":      len(b.Zip),
		"next":       "This bundle is saved locally. Show the preview and file list to the human. After they agree, call report_issue in this session with only preview_id and confirmed:true to queue this saved bundle.",
	}), nil
}

func (s *Server) buildReport(in reportIn) (*report.Bundle, error) {
	if desktop.IsDesktop(in.Screen) {
		return nil, screen.Errf(screen.CodeUnsupported, "name the agent screen, or leave screen empty", "a report never reads the human's desktop")
	}
	if strings.TrimSpace(in.Title) == "" {
		return nil, screen.Errf(screen.CodeUnsupported, "", "a report needs a title")
	}
	req := report.Request{Title: in.Title, Expected: in.Expected, Actual: in.Actual, Area: in.Area, Type: in.Type, Logs: s.cfg.Report.Logs, Extra: map[string][]byte{}}
	var recKey string
	var resolveErr error
	if in.Screen != "" {
		var rec *registry.Screen
		if rec, _, resolveErr = s.resolve(in.Screen, false); resolveErr == nil {
			req.Screen = rec.Name
			recKey = tableKey(rec)
		} else {
			req.Screen = in.Screen // the screen may be gone; its log lines are still useful
		}
	}
	bareKey, bareSession := s.bareTarget(recKey, in.Session)
	var notes []string
	if in.Screen != "" && resolveErr != nil && bareSession != "" {
		notes = append(notes, "screen "+in.Screen+" is not a cage screen; used Bare session "+bareSession)
	} else if req.Screen != "" && s.cfg.Report.Images {
		if res, err := s.snapshot(snapIn{Screen: req.Screen, Mode: "full"}); err == nil {
			req.Extra["snapshot.txt"] = []byte(resultText(res))
		} else {
			notes = append(notes, "snapshot: "+err.Error())
		}
		if _, cl, err := s.resolve(req.Screen, true); err == nil {
			shot, err := screen.Shot(cl, screen.ShotOptions{Scale: 1, Format: "png", Cursor: true, MaxSide: s.cfg.ShotMaxSide, MaxBytes: math.MaxInt32})
			if err == nil {
				req.Extra["screenshot.png"] = shot.Data
			} else {
				notes = append(notes, "screenshot: "+err.Error())
			}
		} else {
			notes = append(notes, "screen: "+err.Error())
		}
	}
	if bareSession != "" {
		files, bnotes := s.bareExtra(bareKey, bareSession, s.cfg.Report)
		for n, d := range files {
			req.Extra[n] = d
		}
		notes = append(notes, bnotes...)
	}
	if len(notes) > 0 {
		req.Extra["notes.txt"] = []byte(strings.Join(notes, "\n") + "\n")
	}
	b, err := report.Build(req)
	if err != nil {
		return nil, screen.Errf(screen.CodeUnsupported, "", "%v", err)
	}
	return b, nil
}

// confirmReport queues the saved preview from the caller's MCP session.
func (s *Server) confirmReport(id string, session *mcp.ServerSession) (*mcp.CallToolResult, error) {
	p, ok := s.reportPreviews[id]
	if !ok || p.session != session {
		return nil, screen.Errf(screen.CodeUnsupported, "ask for a new preview", "preview %q was not created in this MCP session", id)
	}
	if _, err := report.Adopt(p.entry); err != nil {
		return nil, screen.Errf(screen.CodeUnsupported, "ask for a new preview", "%v", err)
	}
	delete(s.reportPreviews, id)
	return queuedResult(), nil
}

func queuedResult() *mcp.CallToolResult {
	wakeReports()
	msg := "queued; it is sent in the background. Continue your task."
	if report.Key() == "" {
		msg = "queued; it is sent when the human runs offstage report login. Continue your task."
	}
	return textResult(map[string]string{"result": msg})
}

func resultText(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}
