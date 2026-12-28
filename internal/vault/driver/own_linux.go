package driver

import "golang.org/x/sys/unix"

// confine bounds the memory of a program that has just started, and of all that it starts later: a
// hostile service may send without end. This counts what is written to, and not the addresses that
// are only set aside, of which some languages take very many.
func confine(pid int) {
	const most = 2 << 30
	// It fails only where less is allowed already.
	_ = unix.Prlimit(pid, unix.RLIMIT_DATA, &unix.Rlimit{Cur: most, Max: most}, nil)
}
