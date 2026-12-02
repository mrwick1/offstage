package report

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"encoding/json"
	"io"
	"strings"
	"testing"
)

func readZip(t *testing.T, z []byte) map[string]string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(z), int64(len(z)))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, f := range zr.File {
		rc, _ := f.Open()
		data, _ := io.ReadAll(rc)
		rc.Close()
		out[f.Name] = string(data)
	}
	return out
}

type manifestDoc struct {
	Format  int
	Files   map[string]string
	Missing []string
}

func manifestOf(t *testing.T, files map[string]string) manifestDoc {
	t.Helper()
	var m manifestDoc
	if err := json.Unmarshal([]byte(files["manifest.json"]), &m); err != nil {
		t.Fatalf("manifest: %v: %q", err, files["manifest.json"])
	}
	return m
}

func TestManifestListsBareFilesAndScrubsThem(t *testing.T) {
	home(t)
	b, err := Build(Request{Title: "bare problem", Extra: map[string][]byte{
		"bare/network.txt":  []byte("GET https://x.test/a?token=abc by joel@example.com"),
		"bare/diagnose.txt": []byte("ok"),
		"notes.txt":         []byte("bare console: timed out\n"),
	}})
	if err != nil {
		t.Fatal(err)
	}
	files := readZip(t, b.Zip)
	m := manifestOf(t, files)
	if m.Format != 1 || m.Files["bare/network.txt"] != "bare" || m.Files["bare/diagnose.txt"] != "bare" || m.Files["trace.jsonl"] != "bundle" {
		t.Errorf("manifest %+v", m)
	}
	if len(m.Missing) != 1 || m.Missing[0] != "bare console: timed out" {
		t.Errorf("missing %v", m.Missing)
	}
	for _, bad := range []string{"token=abc", "joel@example.com"} {
		if strings.Contains(files["bare/network.txt"], bad) {
			t.Errorf("bare/network.txt still has %q: %s", bad, files["bare/network.txt"])
		}
	}
}

func TestOversizedBareScreenshotIsDroppedFirst(t *testing.T) {
	big := make([]byte, maxZip+1)
	_, _ = rand.Read(big)
	z, _, err := zipFiles(map[string][]byte{"trace.jsonl": []byte("{}\n"), "bare/screenshot.png": big, "bare/network.txt": []byte("n"), "screenshot.png": []byte("s")})
	if err != nil {
		t.Fatal(err)
	}
	files := readZip(t, z)
	m := manifestOf(t, files)
	if _, ok := files["bare/screenshot.png"]; ok {
		t.Error("bare/screenshot.png still in the zip")
	}
	if _, ok := m.Files["bare/screenshot.png"]; ok {
		t.Error("manifest lists the dropped file")
	}
	if m.Files["bare/network.txt"] != "bare" || m.Files["screenshot.png"] != "mcp" {
		t.Errorf("later files were dropped too: %+v", m.Files)
	}
	if len(m.Missing) != 1 || m.Missing[0] != "dropped bare/screenshot.png" {
		t.Errorf("missing %v", m.Missing)
	}
}
