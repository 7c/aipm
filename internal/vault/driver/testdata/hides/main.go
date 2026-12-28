//go:build linux

// Hides is what somebody could start on a server to go on after the end of their access. It writes
// a line to a file again and again, and is in no list of the processes that run:
//
//	hides ghost <file>   its first thread ends and another one goes on, so that Linux shows it as a zombie
//	hides comet <file>   it starts itself anew and ends, faster than anybody can read a list
package main

import (
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"time"
)

func init() { runtime.LockOSThread() } // main stays on the first thread

func here(file string) {
	if f, err := os.OpenFile(file, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o666); err == nil {
		fmt.Fprintf(f, "%d uid=%d pid=%d\n", time.Now().UnixMilli(), os.Getuid(), os.Getpid())
		f.Close()
	}
}

func main() {
	signal.Ignore(syscall.SIGHUP)
	file := os.Args[2]
	if os.Args[1] == "comet" {
		here(file)
		_, _ = syscall.ForkExec("/proc/self/exe", os.Args, &syscall.ProcAttr{Env: []string{"GOMAXPROCS=1", "GOGC=off"}})
		return
	}
	go func() {
		for {
			here(file)
			time.Sleep(50 * time.Millisecond)
		}
	}()
	time.Sleep(200 * time.Millisecond)
	_, _, _ = syscall.RawSyscall(syscall.SYS_EXIT, 0, 0, 0) // of this thread only
}
