//go:build !windows

package driver

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

// onlyOurs refuses a program that somebody else could replace: whoever may write to it, or to a
// folder on the way to it, could read every admin login that it gets.
func onlyOurs(path string) error {
	for at := path; ; at = filepath.Dir(at) {
		info, err := os.Lstat(at)
		if err != nil {
			return err
		}
		mode := info.Mode()
		if who, ok := info.Sys().(*syscall.Stat_t); ok && who.Uid != 0 && int(who.Uid) != os.Geteuid() {
			return fmt.Errorf("%s belongs to somebody else, who could put another program there: it has to belong to root or to the user of the vault", at)
		}
		// In a folder such as /tmp nobody can replace what is not their own.
		if mode.Perm()&0o022 != 0 && (at == path || !mode.IsDir() || mode&os.ModeSticky == 0) {
			return fmt.Errorf("others may write to %s, and could put another program there: chmod go-w %s", at, at)
		}
		if at == filepath.Dir(at) {
			return nil
		}
	}
}

// alone gives a program a group of its own, and what stops the vault from the terminal does not stop
// what was begun.
func alone(program *exec.Cmd) {
	program.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	program.Cancel = func() error { return sweep(program) }
}

// sweep ends what a program has started, together with it or after it: that may hold the admin login.
func sweep(program *exec.Cmd) error { return syscall.Kill(-program.Process.Pid, syscall.SIGKILL) }
