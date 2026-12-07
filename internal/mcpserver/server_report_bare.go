package mcpserver

import (
	"context"
	"strings"
	"time"

	"github.com/hexadecimil/offstage/internal/config"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// bareReportTimeout limits each Bare call made for a report.
var bareReportTimeout = 10 * time.Second

const maxBareSnapshot = 128 << 10

// bareTarget picks the Bare client key and session for a report. recKey is
// the table key of the named cage screen, empty when there is none. It
// returns an empty session when no Bare session is known.
func (s *Server) bareTarget(recKey, session string) (key, name string) {
	key = ""
	if recKey != "" && s.bare[recKey] != nil {
		key = recKey
	}
	if s.bare[key] == nil {
		return "", ""
	}
	if session != "" {
		return key, session
	}
	return key, s.hint(key)
}

// bareExtra reads the page data of a live Bare session for a report. It
// calls the Bare client directly: the caller holds s.mu, so no client closes
// during the calls. network and console use peek, so the agent's
// "since last call" position does not move.
func (s *Server) bareExtra(key, session string, rc config.Report) (files map[string][]byte, notes []string) {
	files = map[string][]byte{}
	b := s.bare[key]
	call := func(tool string, args map[string]any) *mcp.CallToolResult {
		ctx, cancel := context.WithTimeout(context.Background(), bareReportTimeout)
		defer cancel()
		args["session"] = session
		res, err := b.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
		reason := ""
		switch {
		case err != nil:
			reason = err.Error()
		case res == nil:
			reason = "no result"
		case res.IsError:
			reason = resultText(res)
		}
		if reason == "" {
			return res
		}
		if args["peek"] == true && strings.Contains(strings.ToLower(reason), "peek") {
			reason = "skipped, Bare too old for peek"
		} else {
			reason = strings.Join(strings.Fields(reason), " ")
			if len(reason) > 160 {
				reason = reason[:160]
			}
		}
		notes = append(notes, "bare "+tool+": "+reason)
		return nil
	}
	text := func(file, tool string, args map[string]any, limit int) {
		if res := call(tool, args); res != nil {
			t := resultText(res)
			if limit > 0 && len(t) > limit {
				t = t[:limit]
			}
			files["bare/"+file] = []byte(t)
		}
	}
	if rc.Logs {
		text("diagnose.txt", "diagnose", map[string]any{}, 0)
		text("network.txt", "network", map[string]any{"failed_only": false, "since_last": false, "max": 200, "peek": true}, 0)
		text("console.txt", "console", map[string]any{"level": "all", "since_last": false, "max": 200, "peek": true}, 0)
	}
	if rc.Images {
		text("snapshot.txt", "snapshot", map[string]any{}, maxBareSnapshot)
		if res := call("screenshot", map[string]any{"inline": true}); res != nil {
			found := false
			for _, c := range res.Content {
				if img, ok := c.(*mcp.ImageContent); ok {
					files["bare/screenshot.png"] = img.Data
					found = true
					break
				}
			}
			if !found {
				notes = append(notes, "bare screenshot: no image in the result")
			}
		}
	}
	if rc.Logs {
		text("sessions.txt", "sessions", map[string]any{}, 0)
	}
	return files, notes
}
