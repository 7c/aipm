//go:build unix

package audit

import "syscall"

func pipe(path string) error { return syscall.Mkfifo(path, 0o600) }
