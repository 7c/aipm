package cli

import (
	"fmt"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// terminal opens a real terminal: what is written to keyboard is typed, screen is what the
// command reads from.
func terminal(t *testing.T) (keyboard, screen *os.File) {
	t.Helper()
	keyboard, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skip("no terminals here:", err)
	}
	t.Cleanup(func() { keyboard.Close() })
	if err := unix.IoctlSetPointerInt(int(keyboard.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	n, err := unix.IoctlGetInt(int(keyboard.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	screen, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { screen.Close() })
	return keyboard, screen
}

func TestForgetTyped(t *testing.T) {
	keyboard, screen := terminal(t)
	keyboard.WriteString("\nyes\n")
	time.Sleep(50 * time.Millisecond) // until the terminal has it
	forgetTyped(screen)
	keyboard.WriteString("later\n")
	got := make(chan string, 1)
	go func() {
		buf := make([]byte, 64)
		n, _ := screen.Read(buf)
		got <- string(buf[:n])
	}()
	select {
	case line := <-got:
		if line != "later\n" {
			t.Errorf("read %q, want only what was typed afterwards", line)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("nothing to read")
	}
	forgetTyped(nil) // not a terminal: nothing happens
	forgetTyped((*os.File)(nil))
}
