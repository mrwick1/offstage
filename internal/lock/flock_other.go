//go:build !linux && !darwin && !windows

package lock

import (
	"errors"
	"os"
)

func tryLock(f *os.File) (bool, error) {
	return false, errors.New("lock: file locks need Linux, macOS or Windows")
}

func tryLockShared(f *os.File) (bool, error) {
	return false, errors.New("lock: file locks need Linux, macOS or Windows")
}

func unlock(f *os.File) {}
