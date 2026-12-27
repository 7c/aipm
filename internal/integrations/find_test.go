package integrations

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func nowhere(string) (string, error) { return "", errors.New("not on the PATH") }

func program(t *testing.T, home, path string, mode os.FileMode) string {
	t.Helper()
	full := filepath.Join(home, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte("#!/bin/sh\n"), mode); err != nil {
		t.Fatal(err)
	}
	return full
}

func TestFindAgent(t *testing.T) {
	const inside = "/resources/native-binary/claude"
	for _, c := range []struct {
		name, agent string
		there       []string // programs in the home directory
		want        string
	}{
		{"nothing is installed", "claude", nil, ""},
		{"the extension of VS Code over SSH", "claude", []string{".vscode-server/extensions/anthropic.claude-code-2.1.348-linux-x64" + inside},
			".vscode-server/extensions/anthropic.claude-code-2.1.348-linux-x64" + inside},
		// An update leaves the old one there until the editor starts again.
		{"the newest of several versions, in any editor", "claude", []string{
			".vscode/extensions/anthropic.claude-code-2.1.99-darwin-arm64" + inside,
			".vscode/extensions/anthropic.claude-code-2.1.348-darwin-arm64" + inside,
			".cursor/extensions/anthropic.claude-code-2.1.258-darwin-arm64" + inside,
		}, ".vscode/extensions/anthropic.claude-code-2.1.348-darwin-arm64" + inside},
		{"its own installer, before any extension", "claude", []string{
			".vscode/extensions/anthropic.claude-code-2.1.348-darwin-arm64" + inside, ".local/bin/claude"}, ".local/bin/claude"},
		{"an extension of somebody else", "claude", []string{".vscode/extensions/someone.claude-code-9.0.0" + inside}, ""},
		{"Codex in its extension", "codex", []string{
			".vscode-server/extensions/openai.chatgpt-26.825.51511-linux-x64/bin/linux-x86_64/codex",
			".vscode-server/extensions/openai.chatgpt-26.1212.42035-linux-x64/bin/linux-x86_64/codex",
		}, ".vscode-server/extensions/openai.chatgpt-26.1212.42035-linux-x64/bin/linux-x86_64/codex"},
		{"agy, where its installer puts it now", "antigravity", []string{".local/bin/agy"}, ".local/bin/agy"},
		{"agy, where it was put before", "antigravity", []string{".gemini/bin/agy"}, ".gemini/bin/agy"},
		{"another program", "git", []string{".local/bin/git"}, ""},
		{"on Windows", "claude", []string{".local/bin/claude.exe"}, ".local/bin/claude.exe"},
		{"in an editor on Windows", "claude", []string{".vscode/extensions/anthropic.claude-code-2.1.348-win32-x64" + inside + ".exe"},
			".vscode/extensions/anthropic.claude-code-2.1.348-win32-x64" + inside + ".exe"},
	} {
		t.Run(c.name, func(t *testing.T) {
			home := t.TempDir()
			for _, path := range c.there {
				program(t, home, path, 0o755)
			}
			got, err := FindAgent(c.agent, home, nowhere)
			if c.want == "" {
				if err == nil {
					t.Fatalf("found %s", got)
				}
				return
			}
			if err != nil || got != filepath.Join(home, c.want) {
				t.Fatalf("found %q (%v), want %s", got, err, c.want)
			}
		})
	}

	home := t.TempDir()
	program(t, home, ".local/bin/claude", 0o755)
	if got, err := FindAgent("claude", home, func(string) (string, error) { return "/usr/bin/claude", nil }); err != nil || got != "/usr/bin/claude" {
		t.Errorf("the PATH comes first: %q %v", got, err)
	}
	// Half an update: the file is there and cannot be run.
	home = t.TempDir()
	program(t, home, ".vscode/extensions/anthropic.claude-code-2.1.348-linux-x64"+inside, 0o644)
	old := program(t, home, ".vscode/extensions/anthropic.claude-code-2.1.332-linux-x64"+inside, 0o755)
	if got, err := FindAgent("claude", home, nowhere); err != nil || got != old {
		t.Errorf("only what can be run counts: %q %v", got, err)
	}
	if _, err := FindAgent("claude", "", nowhere); err == nil {
		t.Error("without a home directory there is nothing to look in")
	}
}
