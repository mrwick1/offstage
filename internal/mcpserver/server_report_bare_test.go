package mcpserver

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hexadecimil/offstage/internal/config"
	"github.com/hexadecimil/offstage/internal/report"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// reportFakeBare is an in-memory stand-in for bare-mcp.
type reportFakeBare struct {
	rejectPeek   bool
	blockDiag    bool
	networkCalls atomic.Int32
}

// reportServer returns a Server with a fake Bare session "one" as the headless Bare.
func reportServer(t *testing.T, f *reportFakeBare) *Server {
	t.Helper()
	root := t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(root, "state"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))
	t.Setenv("OFFSTAGE_BETA_KEY", "")
	fb := mcp.NewServer(&mcp.Implementation{Name: "fake-bare"}, nil)
	for _, name := range []string{"diagnose", "network", "console", "snapshot", "screenshot", "sessions", "open", "act"} {
		fb.AddTool(&mcp.Tool{Name: name, InputSchema: map[string]any{"type": "object"}}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var args map[string]any
			_ = json.Unmarshal(req.Params.Arguments, &args)
			switch name {
			case "diagnose":
				if f.blockDiag {
					select {
					case <-ctx.Done():
					case <-time.After(30 * time.Second):
					}
					return plain("late"), nil
				}
			case "network":
				f.networkCalls.Add(1)
				if _, ok := args["peek"]; ok && f.rejectPeek {
					return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "unknown argument peek"}}}, nil
				}
			case "screenshot":
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.ImageContent{Data: []byte("PNGDATA"), MIMEType: "image/png"}}}, nil
			}
			return plain(name + " of " + args["session"].(string)), nil
		})
	}
	ct, st := mcp.NewInMemoryTransports()
	ctx := context.Background()
	ss, err := fb.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "c"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	cfg := config.Default()
	cfg.Report.Confirm = false
	cfg.Report.Diagnostics, cfg.Report.Images, cfg.Report.Logs = true, true, true
	s := newServer(cfg)
	s.bare = map[string]*mcp.ClientSession{"": cs}
	s.bareSessionHints = map[string]string{"": "one"}
	return s
}

// queuedBundle returns the files of the one report in the queue.
func queuedBundle(t *testing.T, queue string) map[string]string {
	t.Helper()
	zips, _ := filepath.Glob(filepath.Join(queue, "*", "bundle.zip"))
	if len(zips) != 1 {
		t.Fatalf("queued bundles: %v", zips)
	}
	data, err := os.ReadFile(zips[0])
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, f := range zr.File {
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		rc.Close()
		out[f.Name] = string(b)
	}
	return out
}

func TestReportCarriesLiveBareSession(t *testing.T) {
	s := reportServer(t, &reportFakeBare{})
	queue := t.TempDir()
	if _, err := s.fileReport(reportIn{Title: "bare broke", Area: "bare"}, queue); err != nil {
		t.Fatal(err)
	}
	files := queuedBundle(t, queue)
	for _, n := range []string{"diagnose.txt", "network.txt", "console.txt", "snapshot.txt", "screenshot.png", "sessions.txt"} {
		if files["bare/"+n] == "" {
			t.Errorf("bare/%s missing", n)
		}
	}
	if files["bare/diagnose.txt"] != "diagnose of one" {
		t.Errorf("diagnose: %q", files["bare/diagnose.txt"])
	}
	var names []string
	for n := range files {
		names = append(names, n)
	}
	t.Logf("files: %v\nmanifest: %s", names, files["manifest.json"])
}

func TestReportSkipsPeekOnOldBare(t *testing.T) {
	f := &reportFakeBare{rejectPeek: true}
	s := reportServer(t, f)
	queue := t.TempDir()
	if _, err := s.fileReport(reportIn{Title: "bare broke"}, queue); err != nil {
		t.Fatal(err)
	}
	files := queuedBundle(t, queue)
	if !strings.Contains(files["notes.txt"], "bare network: skipped, Bare too old for peek") {
		t.Errorf("notes: %q", files["notes.txt"])
	}
	if _, ok := files["bare/network.txt"]; ok {
		t.Error("bare/network.txt exists")
	}
	if n := f.networkCalls.Load(); n != 1 {
		t.Errorf("network called %d times", n)
	}
}

func TestReportDoesNotWaitForSlowBare(t *testing.T) {
	old := bareReportTimeout
	bareReportTimeout = 200 * time.Millisecond
	t.Cleanup(func() { bareReportTimeout = old })
	s := reportServer(t, &reportFakeBare{blockDiag: true})
	queue := t.TempDir()
	start := time.Now()
	if _, err := s.fileReport(reportIn{Title: "bare hangs"}, queue); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 12*time.Second {
		t.Errorf("report took %v", d)
	}
	files := queuedBundle(t, queue)
	if !strings.Contains(files["notes.txt"], "bare diagnose:") {
		t.Errorf("notes: %q", files["notes.txt"])
	}
	if files["bare/network.txt"] == "" {
		t.Error("later calls were skipped")
	}
}

func TestReportWithNonCageScreenUsesBareSession(t *testing.T) {
	s := reportServer(t, &reportFakeBare{})
	if _, err := s.reportIssue(reportIn{Title: "bare broke", Screen: "no-such-screen"}); err != nil {
		t.Fatal(err)
	}
	files := queuedBundle(t, report.QueueDir())
	notes := files["notes.txt"]
	if !strings.Contains(notes, "screen no-such-screen is not a cage screen; used Bare session one") || strings.Contains(notes, "screen_not_found") {
		t.Errorf("notes: %q", notes)
	}
	if files["bare/diagnose.txt"] == "" {
		t.Error("bare data missing")
	}
}
