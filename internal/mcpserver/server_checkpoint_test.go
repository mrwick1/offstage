package mcpserver

import (
	"context"
	"encoding/json"
	"image"
	"image/color"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hexadecimil/offstage/internal/bare"
	"github.com/hexadecimil/offstage/internal/config"
	"github.com/hexadecimil/offstage/internal/registry"
	"github.com/hexadecimil/offstage/internal/screen"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// shotSurface is a screen whose frame the test sets and whose captures it counts.
type shotSurface struct {
	fakeSurface
	frame    *image.RGBA
	captures int
}

func (f *shotSurface) Capture(bool) (*image.RGBA, error) {
	f.captures++
	return f.frame, nil
}

func solid(w, h int, c color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, c.A
	}
	return img
}

// checkpointFixture serves the checkpoint tools over the public MCP entry
// point, with a private state dir and fake screens named by the test.
func checkpointFixture(t *testing.T, screens map[string]*shotSurface) *mcp.ClientSession {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	old := checkpointSurface
	checkpointSurface = func(_ *Server, name string) (screen.Surface, error) {
		sf, ok := screens[name]
		if !ok {
			return nil, &screen.Error{Code: screen.CodeNotFound, Msg: "no screen " + name}
		}
		return sf, nil
	}
	t.Cleanup(func() { checkpointSurface = old })
	return connect(t)
}

func images(res *mcp.CallToolResult) (n int) {
	for _, c := range res.Content {
		if _, ok := c.(*mcp.ImageContent); ok {
			n++
		}
	}
	return n
}

func TestCheckpointTwoRunsCompare(t *testing.T) {
	sf := &shotSurface{frame: solid(40, 30, color.RGBA{10, 20, 30, 255})}
	cs := checkpointFixture(t, map[string]*shotSurface{"s1": sf})
	if sf.captures != 0 {
		t.Fatal("capture without a checkpoint call")
	}
	res := mustCall(t, cs, "checkpoint_capture", map[string]any{"run": "before", "name": "home", "source": "screen", "screen": "s1"})
	var cp struct {
		Run, Name, Source, Screen string
		Width, Height             int
	}
	if err := json.Unmarshal([]byte(text(res)), &cp); err != nil {
		t.Fatal(err, text(res))
	}
	if cp.Run != "before" || cp.Name != "home" || cp.Source != "screen" || cp.Screen != "s1" || cp.Width != 40 || cp.Height != 30 {
		t.Fatalf("checkpoint = %+v", cp)
	}
	sf.frame = solid(40, 30, color.RGBA{10, 20, 30, 255})
	for x := 5; x < 25; x++ {
		for y := 4; y < 14; y++ {
			sf.frame.SetRGBA(x, y, color.RGBA{200, 0, 0, 255})
		}
	}
	mustCall(t, cs, "checkpoint_capture", map[string]any{"run": "after", "name": "home", "source": "screen", "screen": "s1"})
	if sf.captures != 2 {
		t.Fatalf("captures = %d, want 2", sf.captures)
	}
	plain := mustCall(t, cs, "checkpoint_compare", map[string]any{"run_a": "before", "run_b": "after", "name": "home"})
	if images(plain) != 2 || !strings.Contains(text(plain), "before") || !strings.Contains(text(plain), "after") {
		t.Fatalf("want two labeled images: %d %s", images(plain), text(plain))
	}
	if strings.Contains(text(plain), "ratio") {
		t.Fatal("diff reported without diff:true")
	}
	diff := mustCall(t, cs, "checkpoint_compare", map[string]any{"run_a": "before", "run_b": "after", "name": "home", "diff": true})
	if !strings.Contains(text(diff), `"ratio":0.1666`) || !strings.Contains(text(diff), `"bbox"`) {
		t.Fatalf("diff = %s", text(diff))
	}
	if sf.captures != 2 {
		t.Fatalf("compare captured: %d", sf.captures)
	}
}

func TestCheckpointRejects(t *testing.T) {
	sf := &shotSurface{frame: solid(40, 30, color.RGBA{1, 2, 3, 255})}
	cs := checkpointFixture(t, map[string]*shotSurface{"s1": sf})
	cap := func(args map[string]any) *mcp.CallToolResult {
		return hcall(t, cs, "checkpoint_capture", args)
	}
	mustCall(t, cs, "checkpoint_capture", map[string]any{"run": "a", "name": "home", "source": "screen", "screen": "s1"})
	sf.frame = solid(50, 30, color.RGBA{1, 2, 3, 255})
	mustCall(t, cs, "checkpoint_capture", map[string]any{"run": "b", "name": "home", "source": "screen", "screen": "s1"})
	res := hcall(t, cs, "checkpoint_compare", map[string]any{"run_a": "a", "run_b": "b", "name": "home"})
	if !res.IsError || !strings.Contains(text(res), "40x30") || !strings.Contains(text(res), "50x30") {
		t.Fatalf("mismatch accepted: %v %s", res.IsError, text(res))
	}
	for name, args := range map[string]map[string]any{
		"traversal run":   {"run": "../x", "name": "n", "source": "screen", "screen": "s1"},
		"separator name":  {"run": "r", "name": "a/b", "source": "screen", "screen": "s1"},
		"empty run":       {"run": "", "name": "n", "source": "screen", "screen": "s1"},
		"dot name":        {"run": "r", "name": "..", "source": "screen", "screen": "s1"},
		"missing screen":  {"run": "r", "name": "n", "source": "screen", "screen": "nope"},
		"no screen given": {"run": "r", "name": "n", "source": "screen"},
		"desktop":         {"run": "r", "name": "n", "source": "screen", "screen": "desktop"},
		"bad source":      {"run": "r", "name": "n", "source": "file", "screen": "s1"},
		"bare no session": {"run": "r", "name": "n", "source": "bare"},
	} {
		if r := cap(args); !r.IsError {
			t.Errorf("%s accepted: %s", name, text(r))
		}
	}
	for _, args := range []map[string]any{
		{"run_a": "../a", "run_b": "b", "name": "home"},
		{"run_a": "a", "run_b": "b", "name": "../home"},
		{"run_a": "a", "run_b": "ghost", "name": "home"},
		{"run_a": "a", "run_b": "b", "name": "ghost"},
	} {
		if r := hcall(t, cs, "checkpoint_compare", args); !r.IsError {
			t.Errorf("compare %v accepted", args)
		}
	}
	// A rejected call stores nothing; the store holds only runs a and b.
	root := filepath.Join(os.Getenv("XDG_STATE_HOME"), "offstage", "checkpoints")
	ents, err := os.ReadDir(root)
	if err != nil || len(ents) != 2 {
		t.Fatalf("store = %v %v", ents, err)
	}
	if st, _ := os.Stat(root); st.Mode().Perm() != 0o700 {
		t.Fatalf("store mode %v", st.Mode().Perm())
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("XDG_STATE_HOME"), "offstage", "x")); err == nil {
		t.Fatal("path escaped the store")
	}
}

func TestCheckpointRunOwnership(t *testing.T) {
	sf := &shotSurface{frame: solid(8, 8, color.RGBA{1, 2, 3, 255})}
	cs := checkpointFixture(t, map[string]*shotSurface{"s1": sf})
	mustCall(t, cs, "checkpoint_capture", map[string]any{"run": "mine", "name": "n", "source": "screen", "screen": "s1"})
	mustCall(t, cs, "checkpoint_capture", map[string]any{"run": "theirs", "name": "n", "source": "screen", "screen": "s1"})
	meta := filepath.Join(os.Getenv("XDG_STATE_HOME"), "offstage", "checkpoints", "theirs", "owner.json")
	raw, _ := json.Marshal(registry.Owner{SessionID: "someone-else", PID: 1, PIDStart: 1})
	if err := os.WriteFile(meta, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	before := sf.captures
	if r := hcall(t, cs, "checkpoint_capture", map[string]any{"run": "theirs", "name": "m", "source": "screen", "screen": "s1"}); !r.IsError || !strings.Contains(text(r), "another session") {
		t.Fatalf("foreign run capture: %v %s", r.IsError, text(r))
	}
	if sf.captures != before {
		t.Fatal("captured into a foreign run")
	}
	if r := hcall(t, cs, "checkpoint_compare", map[string]any{"run_a": "mine", "run_b": "theirs", "name": "n"}); !r.IsError || !strings.Contains(text(r), "another session") {
		t.Fatalf("foreign run compare: %v %s", r.IsError, text(r))
	}
}

func TestCheckpointBare(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	if _, err := bare.Find(); err != nil {
		t.Skip(err)
	}
	pages := map[string]string{"a": "ready", "b": "changed"}
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<title>x</title><body style="margin:0"><h1>` + pages[r.URL.Query().Get("v")] + `</h1>`))
	}))
	defer page.Close()
	cfg := config.Default()
	cfg.Tools = "all"
	s := newServer(cfg)
	srv := s.mcpServer()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := s.registerBare(ctx, srv); err != nil {
		t.Fatal(err)
	}
	defer s.closeBare()
	st, ct := mcp.NewInMemoryTransports()
	if _, err := srv.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	if r := hcall(t, cs, "checkpoint_capture", map[string]any{"run": "r1", "name": "home", "source": "bare", "session": "ghost"}); !r.IsError {
		t.Fatalf("missing Bare session accepted: %s", text(r))
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("XDG_STATE_HOME"), "offstage", "checkpoints", "r1")); err == nil {
		t.Fatal("failed capture left a run behind")
	}
	for i, v := range []string{"a", "b"} {
		mustCall(t, cs, "browser_open", map[string]any{"url": page.URL + "?v=" + v, "session": "fx"})
		res := mustCall(t, cs, "checkpoint_capture", map[string]any{"run": []string{"r1", "r2"}[i], "name": "home", "source": "bare", "session": "fx"})
		if !strings.Contains(text(res), `"source": "bare"`) || !strings.Contains(text(res), `"width": 1280`) {
			t.Fatal(text(res))
		}
	}
	cmp := mustCall(t, cs, "checkpoint_compare", map[string]any{"run_a": "r1", "run_b": "r2", "name": "home", "diff": true})
	if images(cmp) != 2 {
		t.Fatalf("bare compare: %d %s", images(cmp), text(cmp))
	}
	var summary struct {
		Diff struct{ Ratio float64 }
	}
	last := cmp.Content[len(cmp.Content)-1].(*mcp.TextContent)
	if err := json.Unmarshal([]byte(last.Text), &summary); err != nil || summary.Diff.Ratio <= 0 {
		t.Fatalf("wanted a nonzero change: %s (%v)", last.Text, err)
	}
	mustCall(t, cs, "browser_close", map[string]any{"session": "fx"})
}
