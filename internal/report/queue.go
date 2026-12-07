package report

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/hexadecimil/offstage/internal/relay"
)

// approvedFile marks a bundle that was saved with consent: diagnostics on,
// or a human who confirmed it. A bundle without it is a legacy bundle.
const approvedFile = "approved"

func approved(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, approvedFile))
	return err == nil
}

// Entry is a saved bundle, in the queue or in the preview directory.
type Entry struct {
	ID      string // the directory name
	Dir     string
	Preview bool // in PreviewDir, not yet confirmed
	Legacy  bool // in QueueDir without consent: only the human sends it
	Meta    relay.Meta
	Files   []string // names inside the zip
}

// Entries lists the saved bundles of root, oldest first.
func Entries(root string, preview bool) []Entry {
	dirs, _ := filepath.Glob(filepath.Join(root, "*"))
	sort.Strings(dirs)
	var out []Entry
	for _, d := range dirs {
		if strings.HasSuffix(d, ".rejected") || strings.HasSuffix(d, lockSuffix) {
			continue
		}
		if st, err := os.Lstat(d); err != nil || !st.IsDir() {
			continue // a symlink or a stray file is not a bundle
		}
		e := Entry{ID: filepath.Base(d), Dir: d, Preview: preview, Legacy: !preview && !approved(d)}
		meta, err := os.ReadFile(filepath.Join(d, "meta.json"))
		if err != nil || json.Unmarshal(meta, &e.Meta) != nil {
			continue
		}
		if zr, err := zip.OpenReader(filepath.Join(d, "bundle.zip")); err == nil {
			for _, f := range zr.File {
				e.Files = append(e.Files, f.Name)
			}
			_ = zr.Close()
		}
		out = append(out, e)
	}
	return out
}

// Lookup finds a saved bundle by the name of its directory, in the preview
// directory first, then in the queue.
func Lookup(id string) (Entry, error) {
	if id == "" || id != filepath.Base(id) || id == "." || id == ".." || strings.ContainsAny(id, `/\`) {
		return Entry{}, fmt.Errorf("%q is not a bundle id", id)
	}
	for _, e := range append(Entries(PreviewDir(), true), Entries(QueueDir(), false)...) {
		if e.ID == id {
			return e, nil
		}
	}
	return Entry{}, fmt.Errorf("no saved bundle %q; offstage report list shows them", id)
}

// SavePreview writes a bundle that waits for a human's confirmation. Flush
// never reads it.
func SavePreview(b *Bundle) (Entry, error) {
	dir, err := SaveTo(PreviewDir(), b)
	if err != nil {
		return Entry{}, err
	}
	_ = os.Remove(filepath.Join(dir, approvedFile)) // a preview is not consent
	return Entry{ID: filepath.Base(dir), Dir: dir, Preview: true, Meta: b.Meta, Files: b.Files}, nil
}

// Adopt moves a confirmed preview into the queue, so a flush sends it.
func Adopt(id string) (string, error) {
	e, err := Lookup(id)
	if err != nil {
		return "", err
	}
	if !e.Preview {
		return "", errors.New("bundle " + id + " is not a preview")
	}
	if err := os.MkdirAll(QueueDir(), 0o700); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(e.Dir, approvedFile), nil, 0o600); err != nil {
		return "", err
	}
	dst := filepath.Join(QueueDir(), e.ID)
	if err := os.Rename(e.Dir, dst); err != nil {
		_ = os.Remove(filepath.Join(e.Dir, approvedFile))
		return "", err
	}
	return dst, nil
}

// SendEntry sends one saved bundle and removes it. The human chose it.
func SendEntry(url, key string, e Entry) (string, error) {
	if !claim(e.Dir) {
		return "", errors.New("another process is sending bundle " + e.ID)
	}
	lock := e.Dir + lockSuffix
	defer os.Remove(lock)
	b := Bundle{Meta: e.Meta}
	b.Zip, _ = os.ReadFile(filepath.Join(e.Dir, "bundle.zip"))
	res, err := Send(url, key, &b)
	if err != nil {
		return "", err
	}
	_ = os.RemoveAll(e.Dir)
	msg := "filed " + res.ID
	if res.Duplicate {
		msg = "known problem " + res.ID + ": this report was added to it"
	}
	if res.Warning != "" {
		msg += " (" + res.Warning + ")"
	}
	return msg, nil
}

// Discard deletes one saved bundle.
func Discard(e Entry) error {
	if !claim(e.Dir) {
		return errors.New("another process is sending bundle " + e.ID)
	}
	defer os.Remove(e.Dir + lockSuffix)
	return os.RemoveAll(e.Dir)
}
