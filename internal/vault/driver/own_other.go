//go:build !linux

package driver

// confine does something on Linux only, where a vault is expected to run.
func confine(int) {}
