package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/hexadecimil/offstage/internal/headless"
	"github.com/hexadecimil/offstage/internal/registry"
	"github.com/hexadecimil/offstage/internal/screen"
	"github.com/hexadecimil/offstage/internal/session"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Keep connections to legacy headless records until their screens are destroyed.
func (s *Server) cacheBrowser(rec *registry.Screen, b *headless.Browser) {
	if s.browsers == nil {
		s.browsers = map[string]*headless.Browser{}
	}
	s.browsers[tableKey(rec)] = b
}

// browserFor returns the Browser of a headless screen. It dials the screen's
// Chrome again when this process has none, or when its connection died, so
// that a restarted server or another process can drive the screen.
func (s *Server) browserFor(rec *registry.Screen) (*headless.Browser, error) {
	if b := s.browsers[tableKey(rec)]; b != nil && b.Alive() {
		return b, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	b, err := headless.Attach(ctx, rec.DebugPort, rec.DebugPID, rec.Width, rec.Height)
	if err != nil {
		return nil, screen.Errf(screen.CodeCDP, "offstage destroy "+rec.Name, "cannot reach the browser of screen %s: %v", rec.Name, err)
	}
	s.cacheBrowser(rec, b)
	return b, nil
}

// dropBrowser closes the cached connection before screen destruction.
func (s *Server) dropBrowser(rec *registry.Screen) {
	k := tableKey(rec)
	if b := s.browsers[k]; b != nil {
		if rec.Headed {
			_ = b.Detach()
		} else {
			_ = b.Close()
		}
		delete(s.browsers, k)
	}
}

type chromeNavigateIn struct {
	Screen string `json:"screen,omitempty" jsonschema:"headed Chrome screen name"`
	URL    string `json:"url" jsonschema:"URL to open in the screen's Chrome page"`
}

func (s *Server) chromeNavigate(in chromeNavigateIn) (*mcp.CallToolResult, error) {
	if strings.TrimSpace(in.URL) == "" {
		return nil, fmt.Errorf("url is required")
	}
	rec, _, err := s.resolve(in.Screen, false)
	if err != nil {
		return nil, err
	}
	if !rec.Headed {
		return nil, fmt.Errorf("chrome_navigate requires a windows-chrome screen")
	}
	b, err := s.browserFor(rec)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := b.Navigate(ctx, in.URL); err != nil {
		return nil, err
	}
	return textResult(map[string]string{"screen": rec.Name, "url": in.URL}), nil
}

func (s *Server) createHeaded(c *screen.Ctx, opts screen.CreateOptions) (*registry.Screen, error) {
	release, err := screen.Reserve(c, &opts)
	if err != nil {
		return nil, err
	}
	defer release()
	rec := &registry.Screen{
		Name: opts.Name, CreatedAt: time.Now(), State: "starting", Version: screen.RecordVersion,
		Kind: screen.KindHeadless, Headed: true, Owner: opts.Owner, Width: opts.Width, Height: opts.Height,
		MirrorNote: "open with offstage mirror " + opts.Name,
	}
	if err := registry.Save(rec); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	b, err := headless.Start(ctx, headless.Options{
		Headed: true, Width: opts.Width, Height: opts.Height, ProfilePrefix: screen.ProfilePrefix(rec.Name),
	})
	if err != nil {
		return nil, errors.Join(err, registry.Delete(rec.Name))
	}
	rec.DebugPort, rec.DebugPID = b.Port(), b.PID()
	rec.DebugPIDStart, err = session.ProcStart(rec.DebugPID)
	if err != nil {
		return nil, errors.Join(err, b.Close(), registry.Delete(rec.Name))
	}
	rec.State = "ready"
	if err := registry.Save(rec); err != nil {
		return nil, errors.Join(err, b.Close(), registry.Delete(rec.Name))
	}
	s.cacheBrowser(rec, b)
	if opts.Mirror != nil && *opts.Mirror {
		if exe, err := os.Executable(); err != nil {
			rec.MirrorNote = err.Error()
		} else if err := screen.StartMirror(c, rec, exe, false); err != nil {
			rec.MirrorNote = err.Error()
		} else {
			rec.MirrorNote = ""
		}
	}
	return rec, nil
}
