package mcpserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hexadecimil/offstage/internal/config"
	"github.com/hexadecimil/offstage/internal/report"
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
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" {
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
	queue := t.TempDir()
	if _, err := s.fileReport(reportIn{Title: "bare broke", Area: "bare"}, queue); err != nil {
		t.Fatal(err)
	}
	files := queuedBundle(t, queue)
	for _, n := range []string{"network.txt", "console.txt", "snapshot.txt", "screenshot.png"} {
		if _, ok := files["bare/"+n]; ok {
			t.Errorf("bare/%s is in a report with images and logs off", n)
		}
	}
	if files["bare/diagnose.txt"] == "" {
		t.Error("the diagnose text is missing")
	}
	s.cfg.Report.Logs = true
	queue = t.TempDir()
	if _, err := s.fileReport(reportIn{Title: "bare broke", Area: "bare"}, queue); err != nil {
		t.Fatal(err)
	}
	files = queuedBundle(t, queue)
	if files["bare/network.txt"] == "" || files["bare/console.txt"] == "" || files["bare/snapshot.txt"] != "" {
		t.Errorf("logs on, images off: network %q console %q snapshot %q", files["bare/network.txt"], files["bare/console.txt"], files["bare/snapshot.txt"])
	}
}

func TestConfirmationSendsTheSavedPreview(t *testing.T) {
	s := reportServer(t, &reportFakeBare{})
	s.cfg.Report.Diagnostics = false
	res, err := s.reportIssue(reportIn{Title: "first title", Area: "bare"})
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
	if _, err := s.reportIssue(reportIn{Title: "other", Confirmed: true}); err != nil {
		t.Fatal(err)
	}
	if dirs, _ := filepath.Glob(filepath.Join(report.QueueDir(), "*")); len(dirs) != 0 {
		t.Fatalf("confirmed without a preview id queued %v", dirs)
	}
	// The arguments of the confirming call do not change the saved report.
	if _, err := s.reportIssue(reportIn{Title: "changed title", Confirmed: true, PreviewID: pv.PreviewID}); err != nil {
		t.Fatal(err)
	}
	metas, _ := filepath.Glob(filepath.Join(report.QueueDir(), "*", "meta.json"))
	if len(metas) != 1 {
		t.Fatalf("queue %v", metas)
	}
	if data, _ := os.ReadFile(metas[0]); !strings.Contains(string(data), "first title") || strings.Contains(string(data), "changed") {
		t.Errorf("meta: %s", data)
	}
	if _, err := s.reportIssue(reportIn{Title: "x", Confirmed: true, PreviewID: "../x"}); err == nil {
		t.Error("a path was accepted as a preview id")
	}
}
