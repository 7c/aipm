package cli

import "syscall"

// shortPath is the second name that Windows keeps of a file on most disks, without spaces:
// C:\Users\ANNLEE~1\aipm.exe. Where there is none it is the name itself.
func shortPath(path string) string {
	long, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return path
	}
	buf := make([]uint16, 1024)
	n, err := syscall.GetShortPathName(long, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || int(n) > len(buf) {
		return path
	}
	return syscall.UTF16ToString(buf[:n])
}
