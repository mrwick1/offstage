//go:build !windows

package screen

import (
	"errors"

	"github.com/hexadecimil/offstage/internal/registry"
)

func startWindowsMirror(*registry.Screen, string) error {
	return errors.New("private Chrome mirror requires Windows")
}
