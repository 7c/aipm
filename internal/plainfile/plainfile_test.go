//go:build unix

package plainfile

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestOnlyPlainFilesAreOpened(t *testing.T) {
	dir := t.TempDir()
	at := func(name string) string { return filepath.Join(dir, name) }
	if err := errors.Join(os.WriteFile(at("file"), []byte("hello"), 0o600), os.Symlink(at("file"), at("link")), os.Mkdir(at("folder"), 0o700),
		syscall.Mkfifo(at("pipe"), 0o600)); err != nil {
		t.Fatal(err)
	}
	if raw, err := Read(at("file"), 5); err != nil || string(raw) != "hello" {
		t.Errorf("%q %v", raw, err)
	}
	if _, err := Read(at("file"), 4); err == nil {
		t.Error("it is longer than that")
	}
	if _, err := Read(at("none"), 4); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("one that is not there: %v", err)
	}
	for _, name := range []string{"link", "folder", "pipe", "pipe with somebody at it", "/dev/zero"} {
		path := at(name)
		switch name {
		case "/dev/zero":
			path = name
		case "pipe with somebody at it":
			path = at("pipe")
			f, err := os.OpenFile(path, os.O_RDWR, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
		}
		for _, flag := range []int{os.O_RDONLY, os.O_CREATE | os.O_WRONLY | os.O_APPEND} {
			done := make(chan error, 1)
			go func() {
				f, err := Open(path, flag, 0o600)
				if err == nil {
					f.Close()
				}
				done <- err
			}()
			select {
			case err := <-done:
				if !errors.Is(err, ErrOther) {
					t.Errorf("%s, %d: %v", name, flag, err)
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("%s, %d: it waits", name, flag)
			}
		}
	}
}
