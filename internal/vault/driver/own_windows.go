package driver

import "os/exec"

// Windows says in lists of its own who may write where, and they are not read here.
func onlyOurs(string) error { return nil }

func alone(*exec.Cmd) {}

func sweep(*exec.Cmd) error { return nil }
