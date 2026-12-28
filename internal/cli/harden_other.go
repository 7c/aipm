//go:build !linux

package cli

// Both do something on Linux only, where a vault is expected to run.
func harden() {}

func staySmall() {}
