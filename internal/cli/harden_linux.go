package cli

import "syscall"

// harden keeps other programs of the same user from reading this one's memory, and the kernel from
// writing it to a file when the program crashes. The vault's key and admin logins are in it.
func harden() {
	const prSetDumpable = 4
	_, _, _ = syscall.RawSyscall(syscall.SYS_PRCTL, prSetDumpable, 0, 0)
	_ = syscall.Setrlimit(syscall.RLIMIT_CORE, &syscall.Rlimit{})
}

// staySmall bounds the memory of a program that speaks to a service: a hostile one may announce
// more than the machine has.
func staySmall() {
	const most = 4 << 30 // of addresses; Go sets far more aside than it uses
	_ = syscall.Setrlimit(syscall.RLIMIT_AS, &syscall.Rlimit{Cur: most, Max: most})
}
