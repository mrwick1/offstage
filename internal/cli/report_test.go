package cli

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hexadecimil/offstage/internal/config"
	"github.com/hexadecimil/offstage/internal/report"
)

func reportCLI(t *testing.T, args ...string) (int, string) {
	t.Helper()
	var out bytes.Buffer
	code := Run(append([]string{"report"}, args...), strings.NewReader(""), &out, &out)
	return code, out.String()
}

func TestReportPreviewSendAndLegacyNeedConfirmation(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("USERPROFILE", root)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(root, "state"))
	t.Setenv("OFFSTAGE_BETA_KEY", "osk_abcdefghijklmnopqrstuvwxyz")
	var hits atomic.Int32
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(201)
		_, _ = w.Write([]byte(`{"id":"OFS-5"}`))
	}))
	defer relay.Close()
	if err := os.MkdirAll(filepath.Join(root, "config", "offstage"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "config", "offstage", "config.toml"), []byte("[report]\nurl = \""+relay.URL+"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(report.QueueDir(), "20260101-000000.000000000")
	_ = os.MkdirAll(legacy, 0o700)
	_ = os.WriteFile(filepath.Join(legacy, "bundle.zip"), []byte("PK"), 0o600)
	_ = os.WriteFile(filepath.Join(legacy, "meta.json"), []byte(`{"title":"old one"}`), 0o600)

	// A report is a preview: nothing is sent, and flush leaves the legacy bundle.
	code, out := reportCLI(t, "--title", "it broke", "--type", "doubt", "--dry-run")
	if code != ExitOK || !strings.Contains(out, "Nothing was sent") || hits.Load() != 0 {
		t.Fatalf("preview: %d %q hits %d", code, out, hits.Load())
	}
	if code, out = reportCLI(t, "flush"); code != ExitOK || hits.Load() != 0 || !strings.Contains(out, "1 legacy") {
		t.Fatalf("flush: %d %q hits %d", code, out, hits.Load())
	}
	code, out = reportCLI(t, "list")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if code != ExitOK || len(lines) != 2 || !strings.Contains(out, "preview") || !strings.Contains(out, "legacy") {
		t.Fatalf("list: %d %q", code, out)
	}
	previewID := strings.Fields(lines[0])[0]
	if !strings.Contains(lines[0], "preview") {
		previewID = strings.Fields(lines[1])[0]
	}
	// Send and discard need --yes.
	if code, _ = reportCLI(t, "send", "20260101-000000.000000000"); code == ExitOK || hits.Load() != 0 {
		t.Fatal("send without --yes")
	}
	if code, _ = reportCLI(t, "discard", "20260101-000000.000000000"); code == ExitOK {
		t.Fatal("discard without --yes")
	}
	if code, out = reportCLI(t, "inspect", previewID); code != ExitOK || !strings.Contains(out, "it broke") {
		t.Fatalf("inspect: %d %q", code, out)
	}
	if code, out = reportCLI(t, "send", previewID, "--yes"); code != ExitOK || !strings.Contains(out, "OFS-5") || hits.Load() != 1 {
		t.Fatalf("send: %d %q hits %d", code, out, hits.Load())
	}
	if code, _ = reportCLI(t, "discard", "20260101-000000.000000000", "--yes"); code != ExitOK {
		t.Fatal("discard --yes failed")
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Errorf("legacy bundle still there: %v", err)
	}
	if code, _ = reportCLI(t, "send", "../x", "--yes"); code == ExitOK {
		t.Error("a path was accepted as a bundle id")
	}
}

func TestAgentRuleInstallHonorsOptIn(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("USERPROFILE", root)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))
	_ = os.MkdirAll(filepath.Join(root, ".claude"), 0o700)
	var out bytes.Buffer
	if code := Run([]string{"agent-rule", "install"}, strings.NewReader(""), &out, &out); code != ExitOK || !strings.Contains(out.String(), "report.diagnostics is off") {
		t.Fatalf("install: %d %q", code, out.String())
	}
	if _, err := os.Stat(filepath.Join(root, ".claude", "CLAUDE.md")); err == nil {
		if data, _ := os.ReadFile(filepath.Join(root, ".claude", "CLAUDE.md")); strings.Contains(string(data), "offstage") {
			t.Errorf("rule installed without opt-in: %s", data)
		}
	}
	_ = os.MkdirAll(filepath.Join(root, "config", "offstage"), 0o700)
	_ = os.WriteFile(filepath.Join(root, "config", "offstage", "config.toml"), []byte("[report]\ndiagnostics = true\n"), 0o600)
	out.Reset()
	if code := Run([]string{"agent-rule", "install"}, strings.NewReader(""), &out, &out); code != ExitOK || !strings.Contains(out.String(), "claude") && !strings.Contains(out.String(), "CLAUDE.md") {
		t.Fatalf("opted-in install: %d %q", code, out.String())
	}
}

func TestReportEnabledRequiresValidConfig(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	path := config.Path()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		text string
		on   bool
	}{
		{"[report]\nagent_rule = true\n", false},
		{"[report]\ndiagnostics = true\n", true},
		{"[report]\ndiagnostics = true\ndiagnostics = false\n", false},
	} {
		if err := os.WriteFile(path, []byte(tc.text), 0o600); err != nil {
			t.Fatal(err)
		}
		if code, _ := reportCLI(t, "enabled"); (code == ExitOK) != tc.on {
			t.Fatalf("enabled returned %d for %q", code, tc.text)
		}
	}
}
