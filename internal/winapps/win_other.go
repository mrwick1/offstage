//go:build !windows

package winapps

import (
	"errors"
	"syscall"
	"time"

	"github.com/hexadecimil/offstage/internal/registry"
)

var errWindows = errors.New("windows-apps screens exist only on Windows")

// Window is one top-level window.
type Window struct {
	HWND  uint64 `json:"id"`
	PID   int    `json:"pid"`
	Title string `json:"title"`
	Image string `json:"app_id"`
}

func noWindow() *syscall.SysProcAttr { return nil }

func Visible() map[uint64]bool { return nil }
func Foreground() uint64       { return 0 }
func Restore(uint64) bool      { return false }
func Hide(uint64)              {}
func Launch([]string, string, map[string]string) (registry.App, error) {
	return registry.App{}, errWindows
}
func Claim(*registry.Screen, registry.App, map[uint64]bool, time.Time) []Window { return nil }
func Refresh(*registry.Screen) bool                                             { return false }
func List(*registry.Screen) []Window                                            { return []Window{} }
func Close(uint64) error                                                        { return errWindows }
func End(*registry.Screen) error                                                { return nil }
