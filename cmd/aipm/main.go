// Command aipm is the self-contained AIPM binary: server, web UI, CLI, hook pipe and MCP server.
package main

import (
	"os"
	"runtime/debug"
	"strings"

	"github.com/7c/aipm/internal/cli"
)

// version is set by make with -ldflags "-X main.version=...".
var version string

func main() {
	info, _ := debug.ReadBuildInfo()
	os.Exit(cli.Run(cli.Env{Args: os.Args[1:], Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr, Version: versionOf(version, info)}))
}

// versionOf is the version this binary says it is. Nobody passes a flag to `go install`; there
// the module itself knows its version, v0.1.0 or one that names a commit.
func versionOf(linked string, info *debug.BuildInfo) string {
	if linked != "" {
		return linked
	}
	if info == nil || info.Main.Version == "" || info.Main.Version == "(devel)" {
		return "dev"
	}
	return strings.TrimPrefix(info.Main.Version, "v")
}
