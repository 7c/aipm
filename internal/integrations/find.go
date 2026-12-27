package integrations

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// agentPlaces is where an agent's program is in the home directory when it is not on the PATH:
// where its own installer puts it, and inside its extension for VS Code, Cursor and their
// relatives (~/.vscode, ~/.vscode-server, ~/.cursor, …), which bring their own copy of it.
var agentPlaces = map[string]struct {
	installed []string
	extension string // its directory, up to the version; empty when no editor brings it
	program   string // in there
}{
	"claude": {[]string{".local/bin/claude", ".claude/local/claude"}, "anthropic.claude-code-", "resources/native-binary/claude"},
	"codex":  {[]string{".local/bin/codex"}, "openai.chatgpt-", "bin/*/codex"},
	// Antigravity's installer puts agy in the first one now, and its IDE in the second one.
	"antigravity": {installed: []string{".local/bin/agy", ".gemini/bin/agy"}},
}

// AgentProgram is the name of an agent's program: agy for Antigravity, else the agent's name.
func AgentProgram(agent string) string {
	if agent == "antigravity" {
		return "agy"
	}
	return agent
}

// FindAgent finds the program of an agent, "claude", "codex" or "antigravity": the one on the
// PATH, else the one its installer left in the home directory, else that of the newest extension
// of any editor. An extension's directory goes with its next update, so the answer is for now only.
func FindAgent(name, home string, onPath func(string) (string, error)) (string, error) {
	found, err := onPath(AgentProgram(name))
	if err == nil {
		return found, nil
	}
	places, known := agentPlaces[name]
	if !known || home == "" {
		return "", err
	}
	root := os.DirFS(home)
	runs := func(file string) bool {
		info, err := fs.Stat(root, file)
		// On Windows the name says that it is a program, and nothing else does.
		return err == nil && info.Mode().IsRegular() && (info.Mode()&0o111 != 0 || strings.HasSuffix(file, ".exe"))
	}
	for _, file := range places.installed {
		for _, file := range []string{file, file + ".exe"} {
			if runs(file) {
				return filepath.Join(home, filepath.FromSlash(file)), nil
			}
		}
	}
	best, newest := "", []int(nil)
	var inside []string
	if places.extension != "" {
		program := path.Join(".*/extensions", places.extension+"*", places.program)
		inside, _ = fs.Glob(root, program)
		exe, _ := fs.Glob(root, program+".exe")
		inside = append(inside, exe...)
	}
	for _, file := range inside {
		version := versionIn(strings.Split(file, "/")[2][len(places.extension):])
		if runs(file) && (best == "" || slices.Compare(version, newest) > 0) {
			best, newest = file, version
		}
	}
	if best == "" {
		return "", fmt.Errorf("%w, and neither in the home directory nor in an editor's extensions", err)
	}
	return filepath.Join(home, filepath.FromSlash(best)), nil
}

// versionIn reads the numbers at the start of "2.1.348-linux-x64".
func versionIn(text string) []int {
	text, _, _ = strings.Cut(text, "-")
	var out []int
	for _, part := range strings.Split(text, ".") {
		n, err := strconv.Atoi(part)
		if err != nil {
			break
		}
		out = append(out, n)
	}
	return out
}
