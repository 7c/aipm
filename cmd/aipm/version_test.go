package main

import (
	"runtime/debug"
	"testing"
)

// The number comes from make (-ldflags), and from the module itself when somebody ran
// `go install github.com/7c/aipm/cmd/aipm@v0.1.0`: then nobody passes flags.
func TestWhichVersionThisIs(t *testing.T) {
	module := func(v string) *debug.BuildInfo { return &debug.BuildInfo{Main: debug.Module{Version: v}} }
	for _, c := range []struct {
		name, linked string
		info         *debug.BuildInfo
		want         string
	}{
		{"built with make", "0.2.0-dev+1a2b3c4", module("(devel)"), "0.2.0-dev+1a2b3c4"},
		{"made by a release", "0.2.0", module("v9.9.9"), "0.2.0"},
		{"go install of a version", "", module("v0.1.0"), "0.1.0"},
		{"go install of a commit", "", module("v0.1.1-0.20260102030405-0123456789ab"), "0.1.1-0.20260102030405-0123456789ab"},
		{"go build by hand", "", module("(devel)"), "dev"},
		{"nothing known", "", module(""), "dev"},
		{"no build information", "", nil, "dev"},
	} {
		if got := versionOf(c.linked, c.info); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
