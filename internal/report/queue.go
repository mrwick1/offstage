package report

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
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
	st, err := os.Lstat(dir)
	return err == nil && st.IsDir() && regularFile(filepath.Join(dir, approvedFile))
}

func regularFile(path string) bool {
	st, err := os.Lstat(path)
	return err == nil && st.Mode().IsRegular()
}

// Entry is a saved bundle, in the queue or in the preview directory.
type Entry struct {
	ID      string // the directory name
	Dir     string
	Preview bool // in PreviewDir, not yet confirmed
	Legacy  bool // in QueueDir without consent: only the human sends it
	Meta    relay.Meta
	Files   []string // names inside the zip
	zipHash [sha256.Size]byte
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
	dir, err := saveBundle(PreviewDir(), b, false)
	if err != nil {
		return Entry{}, err
	}
	return Entry{ID: filepath.Base(dir), Dir: dir, Preview: true, Meta: b.Meta, Files: b.Files, zipHash: sha256.Sum256(b.Zip)}, nil
}

// Adopt moves the original saved preview into the queue.
func Adopt(e Entry) (string, error) {
	if !e.Preview || !claim(e.Dir) {
		return "", errors.New("cannot claim preview " + e.ID)
	}
	defer os.Remove(e.Dir + lockSuffix)
	metaPath, zipPath := filepath.Join(e.Dir, "meta.json"), filepath.Join(e.Dir, "bundle.zip")
	if st, err := os.Lstat(e.Dir); err != nil || !st.IsDir() || !regularFile(metaPath) || !regularFile(zipPath) {
		return "", errors.New("preview " + e.ID + " is missing or invalid")
	}
	meta, _ := json.MarshalIndent(e.Meta, "", "  ")
	savedMeta, metaErr := os.ReadFile(metaPath)
	savedZip, zipErr := os.ReadFile(zipPath)
	if metaErr != nil || zipErr != nil || !bytes.Equal(meta, savedMeta) || sha256.Sum256(savedZip) != e.zipHash {
		return "", errors.New("preview " + e.ID + " has changed")
	}
	if err := os.MkdirAll(QueueDir(), 0o700); err != nil {
		return "", err
	}
	marker := filepath.Join(e.Dir, approvedFile)
	f, err := os.OpenFile(marker, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	_ = f.Close()
	dst := filepath.Join(QueueDir(), e.ID)
	if err := os.Rename(e.Dir, dst); err != nil {
		_ = os.Remove(marker)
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
	data, err := os.ReadFile(filepath.Join(e.Dir, "bundle.zip"))
	if err != nil {
		return "", err
	}
	b := Bundle{Meta: e.Meta, Zip: data}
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
