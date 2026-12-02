package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/hexadecimil/offstage/internal/audit"
	"github.com/hexadecimil/offstage/internal/bare"
	"github.com/hexadecimil/offstage/internal/registry"
	"github.com/hexadecimil/offstage/internal/report"
	"github.com/hexadecimil/offstage/internal/screen"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// registerBare copies the bundled engine's schemas rather than maintaining
// another set of browser commands. Native app tools keep their screen schemas.
func (s *Server) registerBare(ctx context.Context, srv *mcp.Server) error {
	b, err := bare.Start(ctx, "")
	if err != nil {
		return err
	}
	if s.bare == nil {
		s.bare = map[string]*mcp.ClientSession{}
	}
	s.bare[""] = b
	for t, err := range b.Tools(ctx, nil) {
		if err != nil {
			s.closeBare()
			return err
		}
		original := t.Name
		copy := *t
		copy.Name = "browser_" + original
		copy.Description = "Bare browser. Use browser_* tools for this session. With screen, the browser runs inside that owned offstage screen; without screen it runs headlessly. " + t.Description
		raw, err := json.Marshal(t.InputSchema)
		if err != nil {
			s.closeBare()
			return err
		}
		var schema map[string]any
		if err := json.Unmarshal(raw, &schema); err != nil {
			s.closeBare()
			return err
		}
		props, _ := schema["properties"].(map[string]any)
		if props == nil {
			props = map[string]any{}
			schema["properties"] = props
		}
		props["screen"] = map[string]any{"type": "string", "description": "owned offstage cage screen for a visible browser; omit for headless"}
		copy.InputSchema = schema
		_, hasWindow := props["window"]
		if hasWindow {
			props["window"] = map[string]any{"type": "boolean", "description": "Managed by offstage: pass screen to show the browser in a cage; headless otherwise"}
		}
		srv.AddTool(&copy, func(ctx context.Context, req *mcp.CallToolRequest) (result *mcp.CallToolResult, err error) {
			// Handler errors are tool failures, not JSON-RPC protocol failures.
			defer func() {
				if err != nil {
					result = plain(err.Error())
					result.IsError = true
					err = nil
				}
			}()
			var entry *audit.Entry
			s.mu.Lock()
			defer func() {
				s.mu.Unlock()
				if entry != nil {
					s.recordTimeline(*entry, result)
				}
			}()
			var args map[string]any
			if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
				return nil, err
			}
			if args == nil {
				args = map[string]any{}
			}
			metadata := timelineMetadata(args)
			journal := journalEntries(original, args)
			start := time.Now()
			result, err = s.callBare(ctx, original, args, hasWindow)
			normalizeBareResult(original, result)
			// The audit keeps only the code of err, never its text.
			failed := err
			if err == nil && result != nil && result.IsError {
				failed = fmt.Errorf("Bare tool failed")
				if strings.HasPrefix(textResultText(result), "withheld:") {
					failed = &screen.Error{Code: screen.CodeWithheld, Msg: "Bare withheld a capture"}
				} else if strings.HasPrefix(textResultText(result), "FAILED page: status ") {
					failed = &screen.Error{Code: screen.CodePageStatus, Msg: "the page answered with an HTTP error status"}
				} else if sc, ok := result.StructuredContent.(map[string]any); ok {
					if f, ok := sc["failure"].(map[string]any); ok && f["code"] == string(screen.CodeInvalidArgs) {
						failed = &screen.Error{Code: screen.CodeInvalidArgs, Msg: "Bare refused the arguments"}
					}
				}
			}
			// Bare arguments can contain credentials and scripts. Log metadata only.
			metadata = append(metadata, audit.WithDuration(time.Since(start)))
			recordedEntry := audit.Record(copy.Name, struct{}{}, failed, metadata...)
			entry = &recordedEntry
			writeJournal(journal, failed, result, time.Since(start))
			msg := ""
			if failed != nil {
				msg = logBlock(recordedEntry, err, result)
			}
			autoReport(recordedEntry, msg, []*Server{s})
			return result, err
		})
	}
	return nil
}

func (s *Server) callBare(ctx context.Context, name string, args map[string]any, hasWindow bool) (*mcp.CallToolResult, error) {
	key := ""
	if v, ok := args["screen"]; ok {
		screenName, ok := v.(string)
		if !ok || screenName == "" {
			return nil, fmt.Errorf("screen must name an owned cage screen")
		}
		rec, _, err := s.resolve(screenName, false)
		if err != nil {
			return nil, err
		}
		if rec.Headed {
			return nil, fmt.Errorf("use chrome_navigate, snapshot and act on a headed Chrome screen")
		}
		if rec.Kind == screen.KindHeadless {
			return nil, fmt.Errorf("use browser_open without screen for a headless Bare session")
		}
		key = tableKey(rec)
		if s.bare[key] == nil {
			display := rec.InnerDisplay
			if display == "" {
				inner, err := registry.ReadInner(rec.Name)
				if err != nil {
					return nil, err
				}
				display = inner["WAYLAND_DISPLAY"]
			}
			if display == "" {
				return nil, fmt.Errorf("screen %s has no Wayland socket", rec.Name)
			}
			b, err := bare.Start(ctx, display)
			if err != nil {
				return nil, err
			}
			s.bare[key] = b
		}
	}
	delete(args, "screen")
	// Window creation is controlled by the cage binding, never by the host desktop.
	if hasWindow {
		args["window"] = key != ""
	}
	b := s.bare[key]
	if b == nil {
		return nil, fmt.Errorf("Bare is unavailable; restart the offstage MCP server")
	}
	result, err := b.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err == nil && result != nil {
		if s.bareSessionHints == nil {
			s.bareSessionHints = map[string]string{}
		}
		sessionName, _ := args["session"].(string)
		if sessionName == "" {
			sessionName = "main"
		}
		if name == "close" && !result.IsError {
			delete(s.bareSessionHints, key)
		} else {
			s.bareSessionHints[key] = sessionName
		}
	}
	return result, err
}

func (s *Server) closeBare() {
	for key, b := range s.bare {
		_ = b.Close()
		delete(s.bare, key)
	}
}

// Bare's report tools use a documented compact receipt or a JSON report.
// Page text and diagnostic tools must never be classified from their contents.
func normalizeBareResult(name string, result *mcp.CallToolResult) {
	if result == nil {
		return
	}
	switch name {
	case "open", "act", "step", "run_steps", "run_suite", "close":
	default:
		return
	}
	text := strings.TrimSpace(textResultText(result))
	var report struct {
		OK *bool `json:"ok"`
	}
	failed := false
	known := false
	if json.Unmarshal([]byte(text), &report) == nil && report.OK != nil {
		failed = !*report.OK
		known = true
	} else if strings.HasPrefix(text, "FAILED ") {
		failed = true
		known = true
	} else if strings.HasPrefix(text, "ok (") {
		known = true
	}
	if failed {
		result.IsError = true
	}
	if known && result.StructuredContent == nil {
		// Some MCP clients show only the structured content, so it carries the receipt text too.
		result.StructuredContent = map[string]any{"ok": !failed, "result_source": "bare_report", "text": text}
	} else if sc, ok := result.StructuredContent.(map[string]any); ok && text != "" && sc["text"] == nil {
		// Bare's act sends a status object; the receipt and diff are only in the text block.
		sc["text"] = text
	}
}

func textResultText(res *mcp.CallToolResult) string {
	for _, c := range res.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			return t.Text
		}
	}
	return ""
}

// journalEntries builds the journal lines of one Bare call from a copy of its
// arguments. It keeps no typed text, eval code, URL query, cookie or secret:
// only the arguments named here are read. A steps call gives one line per step.
func journalEntries(tool string, args map[string]any) []report.JournalEntry {
	str := func(k string) string { v, _ := args[k].(string); return v }
	browser := str("session")
	if browser == "" {
		browser = "main"
	}
	e := report.JournalEntry{Browser: browser, Tool: tool, Op: str("op"), Key: str("key")}
	if u := str("url"); u != "" && (tool == "open" || e.Op == "goto") {
		e.URL = report.URLPath(u)
	}
	if v, ok := args["dy"].(float64); ok {
		e.DY = v
	}
	if ref := str("ref"); ref != "" {
		e.Loc = "ref=" + ref
	} else if loc := str("loc"); loc != "" {
		e.Loc = loc
	} else if tool == "find" {
		var parts []string
		for _, k := range []string{"role", "name", "label", "text", "placeholder", "css"} {
			if v := str(k); v != "" {
				parts = append(parts, fmt.Sprintf("%s=%q", k, v))
			}
		}
		e.Loc = strings.Join(parts, " ")
	}
	if e.Op == "type" || e.Op == "fill" {
		e.TextLen = len([]rune(str("text")))
	}
	if code := str("js"); tool == "eval" && code != "" {
		e.CodeLen, e.CodeHash = len([]rune(code)), report.CodeHash(code)
	}
	if ex := str("expect"); ex != "" {
		var lines []string
		for _, l := range strings.Split(ex, "\n") {
			if l = report.StepLine(l); l != "" {
				lines = append(lines, l)
			}
		}
		e.Expect = strings.Join(lines, "; ")
	}
	if steps := str("steps"); steps != "" && (tool == "step" || tool == "run_steps") {
		var out []report.JournalEntry
		for _, l := range strings.Split(steps, "\n") {
			l = report.StepLine(l)
			if l == "" || strings.HasPrefix(l, "#") {
				continue
			}
			se := report.JournalEntry{Browser: browser, Tool: tool, Op: strings.Fields(l)[0], Loc: l}
			out = append(out, se)
		}
		if len(out) > 0 {
			return out
		}
	}
	return []report.JournalEntry{e}
}

// writeJournal finishes the journal lines with the result and writes them.
// A write error never fails the tool call.
func writeJournal(entries []report.JournalEntry, failed error, result *mcp.CallToolResult, d time.Duration) {
	status, page, failure := "ok", "", ""
	if result != nil {
		if sc, ok := result.StructuredContent.(map[string]any); ok {
			page, _ = sc["page_status"].(string)
			if f, ok := sc["failure"].(map[string]any); ok {
				failure, _ = f["code"].(string)
			}
		}
	}
	if failed != nil {
		status = "error"
		var se *screen.Error
		if errors.As(failed, &se) {
			status = string(se.Code)
		} else if failure != "" {
			status = failure
		}
	}
	id, client := audit.Session()
	for _, e := range entries {
		e.Session, e.Client = id, client
		e.Status, e.PageStatus, e.Failure = status, page, failure
		if len(entries) == 1 {
			e.Ms = d.Milliseconds()
		}
		_ = report.LogJournal(e)
	}
}
