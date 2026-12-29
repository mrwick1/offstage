// Package bare connects offstage to the bundled browser over its native MCP protocol.
package bare

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Find looks beside offstage first, then on PATH. Bare needs its driver too.
func Find() (string, error) {
	suffix := ""
	if runtime.GOOS == "windows" {
		suffix = ".exe"
	}
	return find(filepath.Dir(Self()), suffix, os.Getenv("PATH"))
}

// Self returns the file of the running program, or "" when the system does not tell.
// macOS gives the path that started it, which is the installer's symlink outside the payload.
func Self() string {
	exe, _ := os.Executable()
	if runtime.GOOS == "darwin" {
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			return real
		}
	}
	return exe
}

func find(installed, suffix, path string) (string, error) {
	dirs := []string{installed}
	// A manifest pins both executables to this payload. A loose browser on
	// PATH must not make a damaged managed payload look healthy.
	if _, err := os.Stat(filepath.Join(installed, "release.tsv")); os.IsNotExist(err) {
		dirs = append(dirs, filepath.SplitList(path)...)
	}
	for _, dir := range dirs {
		server := filepath.Join(dir, "bare-mcp"+suffix)
		driver := filepath.Join(dir, "bare-drive"+suffix)
		if executable(server) && executable(driver) {
			return server, nil
		}
	}
	return "", fmt.Errorf("Bare is required: reinstall offstage to install bare-mcp and bare-drive")
}

func executable(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir() && (runtime.GOOS == "windows" || st.Mode()&0111 != 0)
}

// Environment keeps visible browser windows on the supplied cage socket.
// A headless browser cannot connect to the human's compositor by accident.
// BARE_MCP_TOOLS=all lists every Bare tool: offstage copies the list once at start.
func Environment(display string) []string {
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "WAYLAND_DISPLAY", "DISPLAY", "HYPRLAND_INSTANCE_SIGNATURE", "BARE_MCP_REPORT", "BARE_MCP_TOOLS", "GDK_SCALE", "GDK_DPI_SCALE", "QT_SCALE_FACTOR":
			continue
		}
		env = append(env, kv)
	}
	return append(env, "WAYLAND_DISPLAY="+display, "BARE_MCP_TOOLS=all")
}

// Start creates a browser process. Close the returned session to reap it.
func Start(ctx context.Context, display string) (*mcp.ClientSession, error) {
	bin, err := Find()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(bin)
	cmd.Env = Environment(display)
	cmd.Stderr = os.Stderr
	client := mcp.NewClient(&mcp.Implementation{Name: "offstage", Version: "1"}, nil)
	return client.Connect(ctx, &mcp.CommandTransport{Command: cmd, TerminateDuration: time.Second}, nil)
}
