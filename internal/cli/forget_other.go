//go:build !linux && !darwin

package cli

// forgetTyped drops what was typed into a terminal and not read yet; not known how here.
func forgetTyped(any) {}
