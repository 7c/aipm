//go:build !linux

package cli

// harden does something on Linux only, where a vault is expected to run.
func harden() {}
