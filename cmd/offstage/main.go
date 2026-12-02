// Command offstage gives AI agents their own virtual screen on Hyprland.
// See docs/development.md for the architecture.
package main

import (
	"os"

	"github.com/hexadecimil/offstage/internal/cli"
)

func main() {
	if runtimeDirFallback("/run/user") {
		os.Setenv("OFFSTAGE_XDG_RUNTIME_FALLBACK", "1")
	}
	legacyEnv()
	legacyDirs()
	os.Exit(cli.Run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
