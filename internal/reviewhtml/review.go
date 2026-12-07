// Package reviewhtml writes an offline review of test outcomes.
package reviewhtml

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"errors"
	"html/template"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/hexadecimil/offstage/internal/checkpoint"
	"github.com/hexadecimil/offstage/internal/session"
)

const (
	Passed     = "Passed"
	Failed     = "Failed"
	Incomplete = "Incomplete"
	NotRun     = "Not run"
	Unknown    = "Unknown"

	maxRows       = 1000
	maxFrameBytes = 4 << 20
	maxPixels     = 8_000_000
)

type Row struct {
	Name, Status, Reason string
	Line                 int
}

// Run contains display names and fixed outcome descriptions. Callers must
// not put scripts, raw errors or trace data in it.
type Run struct {
	Title, Item, Status, Reason string
	Rows                        []Row
}

type Selection struct {
	Before, After string
}

type frame struct {
	Side, Caption string
	PNG           template.URL
	Width, Height int
}

type document struct {
	Run
	Frames  []frame
	Omitted int
}

//go:embed review.html
var page string

var view = template.Must(template.New("review").Parse(page))

// Write creates a private HTML file in an existing directory. It publishes
// the complete file atomically and refuses to replace any existing file.
func Write(path string, run Run, selection Selection, id session.Identity) error {
	if !strings.EqualFold(filepath.Ext(path), ".html") {
		return errors.New("review path must end in .html")
	}
	d := document{Run: run}
	d.Title = shorten(run.Title)
	d.Rows = reviewRows(run.Rows)
	d.Omitted = len(run.Rows) - len(d.Rows)
	for i := range d.Rows {
		d.Rows[i].Name = shorten(d.Rows[i].Name)
	}
	if selection.Before != "" {
		d.Frames = append(d.Frames, loadFrame("Before", selection.Before, id))
	}
	if selection.After != "" {
		d.Frames = append(d.Frames, loadFrame("After", selection.After, id))
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".offstage-review-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := errors.Join(view.Execute(f, d), f.Close()); err != nil {
		return err
	}
	return os.Link(f.Name(), path)
}

func shorten(s string) string {
	const maxNameBytes = 1024
	if len(s) <= maxNameBytes {
		return s
	}
	n := maxNameBytes
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

// Keep failures visible when a long run needs to omit rows.
func reviewRows(rows []Row) []Row {
	if len(rows) <= maxRows {
		return append([]Row(nil), rows...)
	}
	failures := 0
	for _, row := range rows {
		if row.Status == Failed {
			failures++
		}
	}
	other := maxRows - min(maxRows, failures)
	out := make([]Row, 0, maxRows)
	for _, row := range rows {
		if len(out) == maxRows {
			break
		}
		if row.Status != Failed {
			if other == 0 {
				continue
			}
			other--
		}
		out = append(out, row)
	}
	return out
}

func loadFrame(side, ref string, id session.Identity) frame {
	out := frame{Side: side}
	run, name, ok := strings.Cut(ref, "/")
	if !ok {
		return out
	}
	_, data, err := checkpoint.LoadLimited(run, name, id, maxFrameBytes)
	if err != nil {
		return out
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxPixels/cfg.Height {
		return out
	}
	out.Caption = ref
	out.Width, out.Height = cfg.Width, cfg.Height
	// Only a fixed PNG media type and standard base64 bytes enter this URL.
	out.PNG = template.URL("data:image/png;base64," + base64.StdEncoding.EncodeToString(data))
	return out
}
