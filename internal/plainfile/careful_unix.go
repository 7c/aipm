//go:build unix

package plainfile

import "syscall"

const careful = syscall.O_NONBLOCK | syscall.O_NOFOLLOW
