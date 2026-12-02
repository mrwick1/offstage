package mcpserver

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/hexadecimil/offstage/internal/bare"
	"github.com/hexadecimil/offstage/internal/config"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// listWithBare lists the tools of a server that has the native tools and
// the proxied Bare tools. It skips when Bare is not installed.
func listWithBare(t *testing.T, tools string) (names []string, chars int) {
	t.Helper()
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	if _, err := bare.Find(); err != nil {
		t.Skip(err)
	}
	cfg := config.Default()
	cfg.Tools = tools
	s := newServer(cfg)
	srv := s.mcpServer()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := s.registerBare(ctx, srv); err != nil {
		t.Fatal(err)
	}
	defer s.closeBare()
	st, ct := mcp.NewInMemoryTransports()
	ss, err := srv.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	res, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	for _, tl := range res.Tools {
		names = append(names, tl.Name)
	}
	return names, len(raw)
}

func TestToolProfiles(t *testing.T) {
	all, allChars := listWithBare(t, "all")
	core, coreChars := listWithBare(t, "core")
	t.Logf("tools/list: all=%d tools %d chars, core=%d tools %d chars", len(all), allChars, len(core), coreChars)
	for _, name := range coreHidden {
		if !slices.Contains(all, name) {
			t.Errorf("hidden name %s is not a tool in the all profile", name)
		}
		if slices.Contains(core, name) {
			t.Errorf("core still lists %s", name)
		}
	}
	for _, name := range []string{"act", "steps", "snapshot", "find", "screen_create", "app_launch",
		"browser_open", "browser_act", "browser_snapshot", "browser_run_steps"} {
		if !slices.Contains(core, name) {
			t.Errorf("core lacks %s", name)
		}
	}
	if len(all)-len(core) != len(coreHidden) {
		t.Errorf("core hides %d tools, want %d", len(all)-len(core), len(coreHidden))
	}
	if coreChars >= allChars {
		t.Errorf("core is not smaller: %d >= %d chars", coreChars, allChars)
	}
}

// The native filter needs no Bare: default lists the low-level tools, core does not.
func TestNativeProfile(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	cfg := config.Default()
	if got := toolNames(t); !slices.Contains(got, "click") || !slices.Contains(got, "mirror") {
		t.Errorf("default lacks click or mirror: %v", got)
	}
	cfg.Tools = "core"
	res, err := connectCfg(t, cfg).ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tl := range res.Tools {
		if slices.Contains(coreHidden, tl.Name) {
			t.Errorf("core lists %s", tl.Name)
		}
	}
	if len(res.Tools) == 0 {
		t.Error("core lists no tools")
	}
}
