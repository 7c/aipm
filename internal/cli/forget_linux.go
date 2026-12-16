package cli

import (
	"os"

	"golang.org/x/sys/unix"
)

// forgetTyped drops what was typed into a terminal and not read yet.
func forgetTyped(stream any) {
	if f, ok := stream.(*os.File); ok && f != nil {
		_ = unix.IoctlSetInt(int(f.Fd()), unix.TCFLSH, unix.TCIFLUSH) // not a terminal: nothing was typed
	}
}
