//go:build linux

package main

import (
	"os"
	"path/filepath"
	"strconv"
	"syscall"
)

// runtimeDirFallback sets XDG_RUNTIME_DIR to base/<uid> when the variable is
// empty and that directory is the user's own, with mode 0700. Some MCP
// launchers strip the variable. It reports whether it set the variable.
func runtimeDirFallback(base string) bool {
	if os.Getenv("XDG_RUNTIME_DIR") != "" {
		return false
	}
	dir := filepath.Join(base, strconv.Itoa(os.Getuid()))
	fi, err := os.Stat(dir)
	if err != nil || !fi.IsDir() || fi.Mode().Perm() != 0o700 {
		return false
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); !ok || int(st.Uid) != os.Getuid() {
		return false
	}
	return os.Setenv("XDG_RUNTIME_DIR", dir) == nil
}
