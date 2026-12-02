//go:build linux

package main

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestRuntimeDirFallback(t *testing.T) {
	cases := []struct {
		name string
		env  string
		mode os.FileMode // 0 means the user directory is missing
		want string      // "" means the variable stays as it was
	}{
		{"unset, good dir", "", 0o700, "dir"},
		{"unset, wrong mode", "", 0o755, ""},
		{"unset, missing", "", 0, ""},
		{"already set", "/custom", 0o700, "/custom"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			base := t.TempDir()
			dir := filepath.Join(base, strconv.Itoa(os.Getuid()))
			if c.mode != 0 {
				if err := os.Mkdir(dir, c.mode); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(dir, c.mode); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("XDG_RUNTIME_DIR", c.env)
			got := runtimeDirFallback(base)
			want := c.want
			if want == "dir" {
				want = dir
			}
			if want == "" {
				want = c.env
			}
			if env := os.Getenv("XDG_RUNTIME_DIR"); env != want {
				t.Errorf("XDG_RUNTIME_DIR = %q, want %q", env, want)
			}
			if wantUsed := c.want == "dir"; got != wantUsed {
				t.Errorf("returned %v, want %v", got, wantUsed)
			}
		})
	}
}
