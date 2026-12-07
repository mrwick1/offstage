package reviewhtml

import (
	"encoding/base64"
	"html"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/hexadecimil/offstage/internal/checkpoint"
	"github.com/hexadecimil/offstage/internal/session"
)

func TestWriteSelectedCheckpoints(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	owner := session.Identity{SessionID: "caller"}
	foreign := session.Identity{SessionID: "other"}
	save := func(run string, pixel color.RGBA, id session.Identity) string {
		t.Helper()
		img := image.NewRGBA(image.Rect(0, 0, 1, 1))
		img.SetRGBA(0, 0, pixel)
		data, err := checkpoint.Encode(img)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := checkpoint.Save(checkpoint.Checkpoint{Run: run, Name: "frame", Source: checkpoint.SourceBare}, data, id); err != nil {
			t.Fatal(err)
		}
		return base64.StdEncoding.EncodeToString(data)
	}
	before := save("before", color.RGBA{R: 255, A: 255}, owner)
	after := save("after", color.RGBA{B: 255, A: 255}, owner)
	other := save("foreign", color.RGBA{G: 255, A: 255}, foreign)
	run := Run{Title: "<img src=x>", Item: "Tests", Status: Passed}
	for _, tc := range []struct {
		label string
		sel   Selection
		want  []string
		omit  []string
	}{
		{"owned", Selection{"before/frame", "after/frame"}, []string{before, after, "Before", "After"}, []string{"Checkpoint unavailable"}},
		{"one side", Selection{After: "after/frame"}, []string{after, "After"}, []string{before, "Before"}},
		{"missing and foreign", Selection{"before/missing", "foreign/frame"}, []string{"Checkpoint unavailable"}, []string{"data:image/png", "foreign/frame"}},
		{"omitted", Selection{}, nil, []string{"Checkpoints", "data:image/png"}},
	} {
		t.Run(tc.label, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "review.html")
			if err := Write(path, run, tc.sel, owner); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(path)
			if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
				t.Fatalf("report mode: %v, %v", info, err)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(data), "&lt;img src=x&gt;") || strings.Contains(string(data), "<img src=x>") {
				t.Fatal("the title was not escaped")
			}
			rendered := html.UnescapeString(string(data))
			for _, needle := range append(tc.want, "default-src 'none'") {
				if !strings.Contains(rendered, needle) {
					t.Errorf("missing %q", needle)
				}
			}
			for _, needle := range append(tc.omit, other, "<script", "https://", "file://") {
				if strings.Contains(rendered, needle) {
					t.Errorf("unexpected %q", needle)
				}
			}
			if err := Write(path, Run{Title: "Replacement"}, tc.sel, owner); !os.IsExist(err) {
				t.Fatalf("expected existing-file error, got %v", err)
			}
			unchanged, err := os.ReadFile(path)
			if err != nil || string(unchanged) != string(data) {
				t.Fatal("existing report changed")
			}
		})
	}
}

func TestReviewLimits(t *testing.T) {
	rows := make([]Row, maxRows+2)
	rows[len(rows)-1] = Row{Status: Failed, Line: len(rows)}
	got := reviewRows(rows)
	if len(got) != maxRows || got[maxRows-1].Line != len(rows) {
		t.Fatalf("expected %d rows including the failure on line %d", maxRows, len(rows))
	}
	longName := strings.Repeat("→", 400)
	if name := shorten("x" + longName); name != "x"+strings.Repeat("→", 341)+"…" {
		t.Fatalf("unexpected shortened name %q", name)
	}
}
