//go:build !windows

package vault

import (
	"os"
	"syscall"
)

// alone makes this process the only one that works with a folder, for as long as the file is open.
func alone(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, errNotAlone
	}
	return f, nil
}
