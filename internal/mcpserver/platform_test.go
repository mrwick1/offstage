package mcpserver

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func toolNames(t *testing.T) []string {
	t.Helper()
	res, err := connect(t).ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tl := range res.Tools {
		names = append(names, tl.Name)
	}
	return names
}

// Windows exposes the Chrome page and native app tools and excludes desktop tools.
func TestToolsOffLinux(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	previous := goos
	goos = "windows"
	t.Cleanup(func() { goos = previous })
	got := toolNames(t)
	for _, name := range []string{"report_issue", "browser_save_test", "screen_create", "screen_destroy", "screen_list", "chrome_navigate",
		"mirror", "screenshot", "snapshot", "act", "steps", "find", "click", "type", "app_launch", "app_close", "windows", "wait"} {
		if !slices.Contains(got, name) {
			t.Errorf("tool %s missing", name)
		}
	}
	for _, name := range []string{"setup", "batch", "clipboard_get", "desktop_key", "notify_list"} {
		if slices.Contains(got, name) {
			t.Errorf("tool %s registered off Linux", name)
		}
	}
}

func TestInstructionsOffLinux(t *testing.T) {
	previous := goos
	goos = "windows"
	t.Cleanup(func() { goos = previous })
	cs := connect(t)
	if got := cs.InitializeResult().Instructions; !strings.Contains(got, "Bare") || !strings.Contains(got, "windows-apps") {
		t.Errorf("instructions: %q", got)
	}
}

// macOS has the Bare browser and the reports, and no native tool.
func TestToolsOnMacOS(t *testing.T) {
	previous := goos
	goos = "darwin"
	t.Cleanup(func() { goos = previous })
	got := toolNames(t)
	slices.Sort(got)
	if want := []string{"browser_save_test", "report_issue"}; !slices.Equal(got, want) {
		t.Errorf("tools %v, want %v", got, want)
	}
}
