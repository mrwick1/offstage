package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hexadecimil/offstage/internal/config"
	"github.com/hexadecimil/offstage/internal/report"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// optIn writes a config with report.diagnostics = true in a temporary
// config directory.
func optIn(t *testing.T) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := os.MkdirAll(filepath.Dir(config.Path()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.Path(), []byte("[report]\ndiagnostics = true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// An install from before diagnostics were opt-in has a config with the old
// template values, a beta key and a queue. None of them is consent.
func TestOldConfigKeyAndQueueDoNotOptIn(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" && runtime.GOOS != "darwin" {
		t.Skip("reports are for linux and windows")
	}
	root := t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(root, "state"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))
	t.Setenv("OFFSTAGE_BETA_KEY", "osk_abcdefghijklmnopqrstuvwxyz")
	var hits atomic.Int32
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(201)
		_, _ = w.Write([]byte(`{"id":"OFS-1"}`))
	}))
	defer relay.Close()
	cfgPath := config.Path()
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
		t.Fatal(err)
	}
	old := "[report]\nurl = \"" + relay.URL + "\"\nconfirm = false\nscreenshots = true\nagent_rule = true\n"
	if err := os.WriteFile(cfgPath, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	// A bundle that an old build queued: meta.json and bundle.zip only.
	legacy := filepath.Join(report.QueueDir(), "20260101-000000.000000000")
	if err := os.MkdirAll(legacy, 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(legacy, "bundle.zip"), []byte("PK"), 0o600)
	_ = os.WriteFile(filepath.Join(legacy, "meta.json"), []byte(`{"title":"old"}`), 0o600)

	s := newServer(cfg)
	stop := make(chan struct{})
	defer close(stop)
	go flushReports(cfg.Report.URL, stop)
	wakeReports()
	autoEnabled = true
	defer func() { autoEnabled = false }()
	autoReports = newAutoState()
	autoReport(entry("act", "hc-a", "internal"), "offstage broke", []*Server{s})

	time.Sleep(600 * time.Millisecond)
	if n := hits.Load(); n != 0 {
		t.Errorf("the relay got %d requests; an old key and queue are not consent", n)
	}
	if dirs, _ := filepath.Glob(filepath.Join(report.QueueDir(), "*")); len(dirs) != 1 {
		t.Errorf("queue holds %v; only the legacy bundle belongs there", dirs)
	}
}

func TestReportOmitsImagesAndLogsByDefault(t *testing.T) {
	s := reportServer(t, &reportFakeBare{})
	s.cfg.Report.Images, s.cfg.Report.Logs = false, false
	if _, err := s.reportIssue(reportIn{Title: "bare broke", Area: "bare"}, nil); err != nil {
		t.Fatal(err)
	}
	files := savedReportFiles(t, report.PreviewDir())
	for _, n := range []string{"diagnose.txt", "network.txt", "console.txt", "sessions.txt", "snapshot.txt", "screenshot.png"} {
		if _, ok := files["bare/"+n]; ok {
			t.Errorf("bare/%s is in a report with images and logs off", n)
		}
	}
	s.cfg.Report.Logs = true
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	if _, err := s.reportIssue(reportIn{Title: "bare broke", Area: "bare"}, nil); err != nil {
		t.Fatal(err)
	}
	files = savedReportFiles(t, report.PreviewDir())
	if files["bare/network.txt"] == "" || files["bare/console.txt"] == "" || files["bare/snapshot.txt"] != "" {
		t.Errorf("logs on, images off: network %q console %q snapshot %q", files["bare/network.txt"], files["bare/console.txt"], files["bare/snapshot.txt"])
	}
}

func TestConfirmationSendsTheSavedPreview(t *testing.T) {
	s := reportServer(t, &reportFakeBare{})
	s.cfg.Report.Diagnostics = false
	res, err := s.reportIssue(reportIn{Title: "first title", Area: "bare"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var pv struct {
		PreviewID string `json:"preview_id"`
	}
	if err := json.Unmarshal([]byte(resultText(res)), &pv); err != nil || pv.PreviewID == "" {
		t.Fatalf("preview: %s %v", resultText(res), err)
	}
	if dirs, _ := filepath.Glob(filepath.Join(report.QueueDir(), "*")); len(dirs) != 0 {
		t.Fatalf("a preview queued %v", dirs)
	}
	// Confirming without the preview id makes a new preview, not a send.
	if _, err := s.reportIssue(reportIn{Title: "other", Confirmed: true}, nil); err != nil {
		t.Fatal(err)
	}
	if dirs, _ := filepath.Glob(filepath.Join(report.QueueDir(), "*")); len(dirs) != 0 {
		t.Fatalf("confirmed without a preview id queued %v", dirs)
	}
	// The arguments of the confirming call do not change the saved report.
	if _, err := s.reportIssue(reportIn{Title: "changed title", Confirmed: true, PreviewID: pv.PreviewID}, nil); err != nil {
		t.Fatal(err)
	}
	metas, _ := filepath.Glob(filepath.Join(report.QueueDir(), "*", "meta.json"))
	if len(metas) != 1 {
		t.Fatalf("queue %v", metas)
	}
	if data, _ := os.ReadFile(metas[0]); !strings.Contains(string(data), "first title") || strings.Contains(string(data), "changed") {
		t.Errorf("meta: %s", data)
	}
	if _, err := s.reportIssue(reportIn{Title: "x", Confirmed: true, PreviewID: "../x"}, nil); err == nil {
		t.Error("a path was accepted as a preview id")
	}
}

func TestReportIssueSDKConsent(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("OFFSTAGE_BETA_KEY", "")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	connect := func(srv *mcp.Server) *mcp.ClientSession {
		t.Helper()
		ct, st := mcp.NewInMemoryTransports()
		ss, err := srv.Connect(ctx, st, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ss.Close() })
		cs, err := mcp.NewClient(&mcp.Implementation{Name: "report-client"}, nil).Connect(ctx, ct, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cs.Close() })
		return cs
	}
	call := func(cs *mcp.ClientSession, args map[string]any, wantError bool) *mcp.CallToolResult {
		t.Helper()
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "report_issue", Arguments: args})
		if err != nil || res.IsError != wantError {
			t.Fatalf("report_issue %v: %v %v", args, res, err)
		}
		return res
	}
	for _, diagnostics := range []bool{true, false} {
		cfg := config.Default()
		cfg.Report.Diagnostics = diagnostics
		srv := newServer(cfg).mcpServer()
		author, other := connect(srv), connect(srv)
		restarted := connect(newServer(cfg).mcpServer())
		res := call(author, map[string]any{"title": "SDK preview"}, false)
		var pv struct {
			ID string `json:"preview_id"`
		}
		if err := json.Unmarshal([]byte(resultText(res)), &pv); err != nil || pv.ID == "" {
			t.Errorf("diagnostics=%v: expected preview, got %s", diagnostics, resultText(res))
			continue
		}
		confirm := map[string]any{"preview_id": pv.ID, "confirmed": true}
		call(other, confirm, true)
		call(restarted, confirm, true)
		call(author, confirm, false)
		call(author, confirm, true)
	}
}

// TestReportConsentStaged drives the built binary over stdio with a local relay.
func TestReportConsentStaged(t *testing.T) {
	bin := os.Getenv("OFFSTAGE_TEST_BINARY")
	if bin == "" {
		t.Skip("set OFFSTAGE_TEST_BINARY to a built offstage with Bare on PATH")
	}
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("USERPROFILE", root)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(root, "state"))
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(root, "runtime"))
	t.Setenv("OFFSTAGE_BETA_KEY", "osk_abcdefghijklmnopqrstuvwxyz")
	t.Setenv("OFFSTAGE_NO_AUTO_UPDATE", "1")
	t.Setenv("OFFSTAGE_TOOLS", "all")

	type upload struct {
		meta string
		zip  []byte
	}
	uploads := make(chan upload, 2)
	var hits atomic.Int32
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Method != http.MethodPost || r.URL.Path != "/v1/reports" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		f, _, err := r.FormFile("bundle")
		if err != nil {
			t.Error(err)
			http.Error(w, "missing bundle", http.StatusBadRequest)
			return
		}
		defer f.Close()
		data, err := io.ReadAll(f)
		if err != nil {
			t.Error(err)
		}
		select {
		case uploads <- upload{r.FormValue("meta"), data}:
		default:
			t.Error("unexpected additional upload")
		}
		_, _ = io.WriteString(w, `{"id":"OFS-staged"}`)
	}))
	defer relay.Close()
	write := func(path, data string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	oldConfig := "[report]\nurl = \"" + relay.URL + "\"\nconfirm = false\nscreenshots = true\nagent_rule = true\n"
	write(config.Path(), oldConfig+"diagnostics = true\n")
	legacy := filepath.Join(report.QueueDir(), "20260101-000000.000000000")
	write(filepath.Join(legacy, "bundle.zip"), "legacy bytes")
	write(filepath.Join(legacy, "meta.json"), `{"title":"legacy report"}`)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	connect := func() *mcp.ClientSession {
		t.Helper()
		cmd := exec.Command(bin, "mcp")
		cmd.Stderr = os.Stderr
		cs, err := mcp.NewClient(&mcp.Implementation{Name: "staged-report-client"}, nil).Connect(ctx, &mcp.CommandTransport{Command: cmd, TerminateDuration: time.Second}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cs.Close() })
		return cs
	}
	call := func(cs *mcp.ClientSession, args map[string]any, wantError bool) string {
		t.Helper()
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "report_issue", Arguments: args})
		if err != nil || res.IsError != wantError {
			t.Fatalf("report_issue %v: %v %v", args, res, err)
		}
		return resultText(res)
	}
	preview := func(cs *mcp.ClientSession, title string) string {
		t.Helper()
		reply := call(cs, map[string]any{"title": title}, false)
		var p struct {
			ID string `json:"preview_id"`
		}
		if err := json.Unmarshal([]byte(reply), &p); err != nil || p.ID == "" {
			t.Fatalf("preview: %q, %v", reply, err)
		}
		return p.ID
	}
	first := connect()
	oldID := preview(first, "preview before restart")
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	write(config.Path(), oldConfig)
	second := connect()
	call(second, map[string]any{"preview_id": oldID, "confirmed": true}, true)
	id := preview(second, "preview after opt-out")
	saved := filepath.Join(report.PreviewDir(), id)
	wantZip, err := os.ReadFile(filepath.Join(saved, "bundle.zip"))
	if err != nil {
		t.Fatal(err)
	}
	wantMeta, err := os.ReadFile(filepath.Join(saved, "meta.json"))
	if err != nil {
		t.Fatal(err)
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("relay received %d requests before confirmation", n)
	}
	confirm := map[string]any{"preview_id": id, "confirmed": true}
	if reply := call(second, confirm, false); !strings.Contains(reply, "queued") {
		t.Fatalf("confirmation: %s", reply)
	}
	select {
	case uploaded := <-uploads:
		var compact bytes.Buffer
		if err := json.Compact(&compact, wantMeta); err != nil {
			t.Fatal(err)
		}
		if uploaded.meta != compact.String() || !bytes.Equal(uploaded.zip, wantZip) {
			t.Fatal("relay received different metadata or ZIP bytes")
		}
	case <-ctx.Done():
		t.Fatal("relay did not receive the confirmed report")
	}
	call(second, confirm, true)
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}
	if n := hits.Load(); n != 1 {
		t.Fatalf("relay received %d requests, want exactly one", n)
	}
	for _, dir := range []string{legacy, filepath.Join(report.PreviewDir(), oldID)} {
		if _, err := os.Stat(filepath.Join(dir, "meta.json")); err != nil {
			t.Fatal(err)
		}
	}
	t.Log("legacy queue and restarted preview stayed local; relay received one confirmed upload with matching metadata and ZIP bytes")
}
