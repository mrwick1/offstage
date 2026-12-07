// Package checkpoint stores named frames that an agent captures on request,
// and compares matching frames of two runs. A run is a name the caller
// chooses. It belongs to the session that first captured into it. Nothing
// here captures on its own.
package checkpoint

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/hexadecimil/offstage/internal/audit"
	"github.com/hexadecimil/offstage/internal/lock"
	"github.com/hexadecimil/offstage/internal/perceive"
	"github.com/hexadecimil/offstage/internal/registry"
	"github.com/hexadecimil/offstage/internal/screen"
	"github.com/hexadecimil/offstage/internal/session"
)

// Sources of a checkpoint.
const (
	SourceScreen = "screen" // native capture of an owned screen
	SourceBare   = "bare"   // screenshot of a Bare session
)

// Checkpoint is the record of one stored frame. Width and Height are those
// of the stored PNG, never a requested size.
type Checkpoint struct {
	Run     string `json:"run"`
	Name    string `json:"name"`
	Source  string `json:"source"`
	Screen  string `json:"screen,omitempty"`
	Session string `json:"session,omitempty"`
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	Time    string `json:"time"`
	Path    string `json:"path,omitempty"`
}

var validName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// ValidName accepts a run or checkpoint name: 1 to 64 letters, digits, "_" or
// "-", starting with a letter or digit. It cannot hold a path.
func ValidName(kind, s string) error {
	if !validName.MatchString(s) {
		return fmt.Errorf("invalid %s %q: use 1 to 64 letters, digits, _ or -, starting with a letter or digit", kind, s)
	}
	return nil
}

// Root is the private store: checkpoints/ beside the action log.
func Root() string { return filepath.Join(filepath.Dir(audit.Path()), "checkpoints") }

type runMeta struct {
	Owner registry.Owner `json:"owner"`
}

func runDir(run string) string { return filepath.Join(Root(), run) }

// checkOwner reads the owner of an existing run and applies the screen rule.
// exists is false when the run has no owner file yet.
func checkOwner(run string, id session.Identity) (exists bool, err error) {
	raw, err := os.ReadFile(filepath.Join(runDir(run), "owner.json"))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var m runMeta
	if err := json.Unmarshal(raw, &m); err != nil {
		return true, fmt.Errorf("run %s: unreadable owner: %w", run, err)
	}
	if screen.CheckOwner(&registry.Screen{Name: run, Owner: m.Owner}, id) != nil {
		return true, &screen.Error{Code: screen.CodeNotOwner, Msg: fmt.Sprintf("run %s belongs to another session", run)}
	}
	return true, nil
}

// Authorize fails when run is invalid or belongs to another session. A run
// that does not exist yet is allowed: Save creates it.
func Authorize(run string, id session.Identity) error {
	if err := ValidName("run", run); err != nil {
		return err
	}
	_, err := checkOwner(run, id)
	return err
}

// Encode scales nothing and crops nothing: it returns the whole frame as PNG
// with its actual size.
func Encode(img *image.RGBA) ([]byte, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Capture takes the whole frame of a surface, without the pointer, as PNG.
func Capture(cl screen.Surface) ([]byte, error) {
	img, err := cl.Capture(false)
	if err != nil {
		return nil, err
	}
	return Encode(img)
}

// Save stores data (a PNG) as checkpoint run/name and returns its record. It
// replaces an earlier checkpoint of the same name. It claims the run for the
// caller when the run is new. The size comes from the PNG itself.
func Save(c Checkpoint, data []byte, id session.Identity) (*Checkpoint, error) {
	if err := ValidName("run", c.Run); err != nil {
		return nil, err
	}
	if err := ValidName("name", c.Name); err != nil {
		return nil, err
	}
	if c.Source != SourceScreen && c.Source != SourceBare {
		return nil, fmt.Errorf("invalid source %q: use %s or %s", c.Source, SourceScreen, SourceBare)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("checkpoint frame is not a PNG: %w", err)
	}
	c.Width, c.Height = cfg.Width, cfg.Height
	c.Time = time.Now().UTC().Format(time.RFC3339)
	dir := runDir(c.Run)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	release, err := lock.File(filepath.Join(dir, ".lock"), 2*time.Second)
	if err != nil {
		return nil, err
	}
	defer release()
	exists, err := checkOwner(c.Run, id)
	if err != nil {
		return nil, err
	}
	if !exists {
		raw, _ := json.Marshal(runMeta{Owner: id.Owner()})
		if err := writeFile(filepath.Join(dir, "owner.json"), raw); err != nil {
			return nil, err
		}
	}
	previous, err := loadRecord(dir, c.Name)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	frame, err := os.CreateTemp(dir, c.Name+".*.png")
	if err != nil {
		return nil, err
	}
	path := frame.Name()
	committed := false
	defer func() {
		if !committed {
			os.Remove(path)
		}
	}()
	_, err = frame.Write(data)
	if err := errors.Join(err, frame.Close()); err != nil {
		return nil, err
	}
	c.Path = filepath.Base(path)
	raw, _ := json.Marshal(c)
	if err := writeFile(filepath.Join(dir, c.Name+".json"), raw); err != nil {
		return nil, err
	}
	committed = true
	c.Path = path
	if previous != nil {
		os.Remove(previous.Path)
	}
	return &c, nil
}

func writeFile(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil { // CreateTemp makes the file 0600
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Load reads checkpoint run/name and its PNG. The run must exist and belong
// to the caller.
func Load(run, name string, id session.Identity) (*Checkpoint, []byte, error) {
	return load(run, name, id, 0)
}

// LoadLimited applies the same ownership check as Load and reads at most
// maxBytes plus one byte to detect a frame that exceeds the limit.
func LoadLimited(run, name string, id session.Identity, maxBytes int64) (*Checkpoint, []byte, error) {
	if maxBytes <= 0 {
		return nil, nil, errors.New("checkpoint byte limit must be positive")
	}
	return load(run, name, id, maxBytes)
}

func load(run, name string, id session.Identity, maxBytes int64) (*Checkpoint, []byte, error) {
	if err := ValidName("run", run); err != nil {
		return nil, nil, err
	}
	if err := ValidName("name", name); err != nil {
		return nil, nil, err
	}
	dir := runDir(run)
	release, err := lock.File(filepath.Join(dir, ".lock"), 2*time.Second)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, fmt.Errorf("run %s has no checkpoints", run)
	}
	if err != nil {
		return nil, nil, err
	}
	defer release()
	exists, err := checkOwner(run, id)
	if err != nil {
		return nil, nil, err
	}
	if !exists {
		return nil, nil, fmt.Errorf("run %s has no checkpoints", run)
	}
	c, err := loadRecord(dir, name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, fmt.Errorf("run %s has no checkpoint %s", run, name)
	}
	if err != nil {
		return nil, nil, err
	}
	if maxBytes == 0 {
		data, err := os.ReadFile(c.Path)
		return c, data, err
	}
	f, err := os.Open(c.Path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes))
	if err != nil {
		return nil, nil, err
	}
	if int64(len(data)) == maxBytes {
		var extra [1]byte
		if _, err := io.ReadFull(f, extra[:]); err != io.EOF {
			if err == nil {
				err = errors.New("checkpoint exceeds the byte limit")
			}
			return nil, nil, err
		}
	}
	return c, data, nil
}

// The metadata rename commits the new frame. A failed write leaves the old
// metadata and image in place. Load holds the run lock while reading both.
func loadRecord(dir, name string) (*Checkpoint, error) {
	raw, err := os.ReadFile(filepath.Join(dir, name+".json"))
	if err != nil {
		return nil, err
	}
	var c Checkpoint
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, err
	}
	if c.Path != filepath.Base(c.Path) || !strings.HasPrefix(c.Path, name+".") || !strings.HasSuffix(c.Path, ".png") {
		return nil, fmt.Errorf("invalid frame filename in checkpoint %s", name)
	}
	c.Path = filepath.Join(dir, c.Path)
	return &c, nil
}

// Pair is two matching checkpoints of two runs.
type Pair struct {
	A, B         *Checkpoint
	DataA, DataB []byte
}

// LoadPair loads checkpoint name of runs a and b. It rejects frames of
// different size: a diff of those would mean nothing.
func LoadPair(a, b, name string, id session.Identity) (*Pair, error) {
	ca, da, err := Load(a, name, id)
	if err != nil {
		return nil, err
	}
	cb, db, err := Load(b, name, id)
	if err != nil {
		return nil, err
	}
	if ca.Width != cb.Width || ca.Height != cb.Height {
		return nil, fmt.Errorf("checkpoint %s has different dimensions: run %s is %dx%d, run %s is %dx%d",
			name, a, ca.Width, ca.Height, b, cb.Width, cb.Height)
	}
	return &Pair{A: ca, B: cb, DataA: da, DataB: db}, nil
}

// Diff returns the frame difference of the pair.
func (p *Pair) Diff() (perceive.FrameDiff, error) {
	ia, err := decode(p.DataA)
	if err != nil {
		return perceive.FrameDiff{}, err
	}
	ib, err := decode(p.DataB)
	if err != nil {
		return perceive.FrameDiff{}, err
	}
	return perceive.Compare(ia, ib), nil
}

func decode(data []byte) (*image.RGBA, error) {
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	out := image.NewRGBA(img.Bounds())
	draw.Draw(out, out.Bounds(), img, img.Bounds().Min, draw.Src)
	return out, nil
}
