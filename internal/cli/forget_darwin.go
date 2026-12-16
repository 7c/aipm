package cli

import (
	"os"

	"golang.org/x/sys/unix"
)

const inputQueue = 1 // FREAD in <sys/fcntl.h>

// forgetTyped drops what was typed into a terminal and not read yet.
func forgetTyped(stream any) {
	if f, ok := stream.(*os.File); ok && f != nil {
		_ = unix.IoctlSetPointerInt(int(f.Fd()), unix.TIOCFLUSH, inputQueue) // not a terminal: nothing was typed
	}
}
