package vault

import (
	"os"
	"syscall"
)

// alone makes this process the only one that works with a folder, for as long as the file is open:
// nobody else can open it then.
func alone(path string) (*os.File, error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, errNotAlone
	}
	return os.NewFile(uintptr(h), path), nil
}
