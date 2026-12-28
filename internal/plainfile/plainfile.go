// Package plainfile opens files in folders where somebody may have put something else under their
// name: a named pipe holds up for ever whoever opens it, and a link leads elsewhere.
package plainfile

import (
	"errors"
	"fmt"
	"io"
	"os"
)

// ErrOther is that there is something under this name, but no plain file.
var ErrOther = errors.New("this is not a plain file")

// Open opens a plain file, and nothing else. It never waits.
func Open(path string, flag int, perm os.FileMode) (*os.File, error) {
	f, err := os.OpenFile(path, flag|careful, perm)
	if err != nil {
		if is, e := os.Lstat(path); e == nil && !is.Mode().IsRegular() {
			return nil, fmt.Errorf("%s: %w", path, ErrOther)
		}
		return nil, err
	}
	if is, err := f.Stat(); err != nil || !is.Mode().IsRegular() {
		f.Close()
		return nil, errors.Join(err, fmt.Errorf("%s: %w", path, ErrOther))
	}
	return f, nil
}

// Read reads a plain file, unless it has more than so many bytes.
func Read(path string, most int64) ([]byte, error) {
	f, err := Open(path, os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, most+1))
	if err == nil && int64(len(raw)) > most {
		return nil, fmt.Errorf("%s has more than %d bytes", path, most)
	}
	return raw, err
}
