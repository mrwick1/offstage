//go:build !windows

package headless

import "errors"

func startHeaded([]string, chan struct{}) (int, func(), error) {
	return 0, nil, errors.New("private headed Chrome requires Windows")
}
