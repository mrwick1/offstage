package mcpserver

import (
	"context"
	"fmt"
	"image"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/hexadecimil/offstage/internal/registry"
	"github.com/hexadecimil/offstage/internal/screen"
	"github.com/hexadecimil/offstage/internal/winapps"
	"github.com/hexadecimil/offstage/internal/wl"
)

// launchNoteWindows is the warning that app_launch carries on Windows.
const launchNoteWindows = " On Windows, launch into a windows-apps screen. Tell the human first: the new window can show and take the focus for a moment, before offstage puts it behind their windows."

const windowsAppsNote = "tell the human before each app_launch: the window can show and take the focus for a moment. Use snapshot, find and act; coordinates are pixels of the newest window's capture. Call screen_destroy when done"

// createApps records a windows-apps screen. It starts nothing: app_launch
// starts the apps on the human's desktop and puts their windows behind the
// human's windows.
func (s *Server) createApps(c *screen.Ctx, opts screen.CreateOptions) (*registry.Screen, error) {
	release, err := screen.Reserve(c, &opts)
	if err != nil {
		return nil, err
	}
	defer release()
	rec := &registry.Screen{
		Name: opts.Name, CreatedAt: time.Now(), State: "ready", Version: screen.RecordVersion,
		Kind: screen.KindApps, Owner: opts.Owner, Width: opts.Width, Height: opts.Height,
		MirrorNote: "a windows-apps screen has no mirror: its windows wait behind the human's windows",
	}
	return rec, registry.Save(rec)
}

// appsLaunch starts an app without activating it, claims the windows that
// it opens, and puts them behind the human's windows.
func (s *Server) appsLaunch(rec *registry.Screen, in launchIn) (*mcp.CallToolResult, error) {
	if in.Debug || in.Workspace != 0 {
		return nil, fmt.Errorf("debug and workspace do not apply to a windows-apps screen")
	}
	wait := int(s.cfg.WindowTimeout / time.Millisecond)
	if in.WaitWindowMs != nil {
		wait = *in.WaitWindowMs
	}
	fg := winapps.Foreground()
	before := winapps.Visible()
	launched := time.Now()
	app, err := winapps.Launch(in.Command, in.Cwd, in.Env)
	if err != nil {
		return nil, err
	}
	rec.Apps = append(rec.Apps, app)
	var got []winapps.Window
	var settle time.Time
	for deadline := launched.Add(time.Duration(wait) * time.Millisecond); ; {
		got = append(got, winapps.Claim(rec, app, before, launched)...)
		if len(got) > 0 && settle.IsZero() {
			settle = time.Now().Add(500 * time.Millisecond) // a second window, such as a splash's successor
		}
		if now := time.Now(); now.After(deadline) || (!settle.IsZero() && now.After(settle)) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	out := map[string]any{"pid": app.PID, "screen": rec.Name, "windows": got}
	if !slices.Contains(rec.Windows, fg) {
		out["focus_restored"] = winapps.Restore(fg)
	}
	if err := registry.Save(rec); err != nil {
		return nil, err
	}
	if len(got) == 0 {
		out["note"] = fmt.Sprintf("no new window within %d ms; the app may still be starting (use wait with title=...)", wait)
	}
	return textResult(out), nil
}

// appsSurface is the Surface of a windows-apps screen. It captures win, or
// the newest window when win is 0. It has no pointer or keyboard: they
// would act on the human's desktop.
type appsSurface struct {
	rec *registry.Screen
	win uint64
}

var _ screen.Surface = appsSurface{}

func (appsSurface) refuse(what string) error {
	return screen.Errf(screen.CodeUnsupported, "use snapshot, then act with a ref",
		"%s is not available on a windows-apps screen: pointer and keyboard input would land on the human's desktop", what)
}

func (a appsSurface) Move(int, int) error               { return a.refuse("pointer input") }
func (a appsSurface) PressButton(wl.Button, bool) error { return a.refuse("pointer input") }
func (a appsSurface) Scroll(wl.Axis, int) error         { return a.refuse("pointer input") }
func (a appsSurface) HoldModifiers([]string) error      { return a.refuse("keyboard input") }
func (a appsSurface) Type(string) error                 { return a.refuse("keyboard input") }
func (a appsSurface) Key(string) error                  { return a.refuse("keyboard input") }
func (a appsSurface) Capture(bool) (*image.RGBA, error) { return a.capture(0) }
func (a appsSurface) CloseToplevel(id uint32) error     { return a.close(id) }
func (a appsSurface) Toplevels() ([]wl.Toplevel, error) { return a.toplevels(), nil }

// window maps a window id to its HWND; 0 picks the newest open window.
func (a appsSurface) window(id uint32) (uint64, error) {
	open := winapps.List(a.rec)
	if len(open) == 0 {
		return 0, screen.Errf(screen.CodeNoSource, "launch an app with app_launch", "screen %s has no open window", a.rec.Name)
	}
	if id == 0 && a.win != 0 && slices.ContainsFunc(open, func(w winapps.Window) bool { return w.HWND == a.win }) {
		return a.win, nil
	}
	if id == 0 {
		return open[len(open)-1].HWND, nil
	}
	for _, w := range open {
		if uint32(w.HWND) == id {
			return w.HWND, nil
		}
	}
	return 0, fmt.Errorf("window %d is not on screen %s; take ids from windows", id, a.rec.Name)
}

func (a appsSurface) capture(id uint32) (*image.RGBA, error) {
	h, err := a.window(id)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return winapps.Shot(ctx, h)
}

func (a appsSurface) close(id uint32) error {
	h, err := a.window(id)
	if err != nil {
		return err
	}
	return winapps.Close(h)
}

func (a appsSurface) toplevels() []wl.Toplevel {
	out := []wl.Toplevel{}
	for _, w := range winapps.List(a.rec) {
		out = append(out, wl.Toplevel{ID: uint32(w.HWND), Title: w.Title, AppID: w.Image})
	}
	return out
}

// appsShot captures one window, named by its id from windows, of a
// windows-apps screen.
func (s *Server) appsShot(rec *registry.Screen, window string) (*image.RGBA, error) {
	id, err := strconv.ParseUint(window, 10, 32)
	if err != nil || id == 0 {
		return nil, fmt.Errorf("window must be a window id from windows, got %q", window)
	}
	return appsSurface{rec: rec}.capture(uint32(id))
}

// onWindow points a windows-apps surface at the window of a uia node key
// ("uia:<hwnd hex>:<runtime id>"), so that verify and screenshot_after
// capture the window that act touches.
func onWindow(cl screen.Surface, key string) screen.Surface {
	a, ok := cl.(appsSurface)
	if !ok {
		return cl
	}
	hex, _, _ := strings.Cut(strings.TrimPrefix(key, "uia:"), ":")
	if h, err := strconv.ParseUint(hex, 16, 64); err == nil {
		a.win = h
	}
	return a
}
