package cli

import "syscall"

// harden keeps other programs of the same user from reading this one's memory, and the kernel from
// writing it to a file when the program crashes. The vault's key and admin logins are in it.
func harden() {
	const prSetDumpable = 4
	_, _, _ = syscall.RawSyscall(syscall.SYS_PRCTL, prSetDumpable, 0, 0)
	_ = syscall.Setrlimit(syscall.RLIMIT_CORE, &syscall.Rlimit{})
}
