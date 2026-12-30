package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// only makes a machine on which these programs are on the PATH, and no other.
func only(programs ...string) func(string) (string, error) {
	return func(name string) (string, error) {
		for _, p := range programs {
			if p == name {
				return "/usr/bin/" + name, nil
			}
		}
		return "", errors.New("not found")
	}
}

func runAvailable(t *testing.T, home string, r *fakeRunner, lookPath func(string) (string, error), args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	env := map[string]string{"HOME": home, "AIPM_HOME": filepath.Join(home, ".aipm")}
	code := Run(Env{Args: append([]string{"install", "available"}, args...), Stdout: &out, Stderr: &errb, Cwd: t.TempDir(), Version: "9.9.9",
		Getenv: func(k string) string { return env[k] }, Executable: "/opt/aipm/bin/aipm", RunCommand: r.run,
		LookPath: lookPath, Transport: noServer{}})
	return code, out.String(), errb.String()
}

// One command for a machine after aipm was installed or updated there: it finds the agents that
// are on it and sets AIPM up in each.
func TestInstallAvailableSetsUpEveryAgentItFinds(t *testing.T) {
	home, r := t.TempDir(), &fakeRunner{}
	code, out, errOut := runAvailable(t, home, r, only("claude", "codex"))
	if code != 0 {
		t.Fatalf("install available: %d\n%s\n%s", code, out, errOut)
	}
	want(t, "what it found", out, "AGENTS ON THIS MACHINE", "Claude Code", "/usr/bin/claude", "Codex", "/usr/bin/codex", "Antigravity", "not found")
	want(t, "what it did", out, "CLAUDE CODE", "AIPM is installed in Claude Code", "CODEX", "AIPM is installed for Codex.", "RESULT", "AIPM is set up in Claude Code and Codex.",
		"Antigravity was not found on this machine. Once it is there: aipm install antigravity")
	if strings.Contains(out, "ANTIGRAVITY") {
		t.Errorf("it has a part for an agent that is not there:\n%s", out)
	}
	dir := filepath.Join(home, ".aipm", "integrations", "claude")
	if calls := strings.Join(r.calls, "\n"); calls != "claude plugin marketplace add "+dir+"\nclaude plugin install aipm@aipm-local" {
		t.Errorf("what it ran: %q", calls)
	}
	if config, err := os.ReadFile(filepath.Join(home, ".codex", "config.toml")); err != nil || !strings.Contains(string(config), "[mcp_servers.aipm]") {
		t.Errorf("the files of Codex: %q %v", config, err)
	}
	// What is the same for every agent is said once, at the end: this command, the server, and
	// what to do about them.
	for _, once := range []string{"VERSIONS", "this aipm", "WHAT TO DO", "No AIPM server answers"} {
		if n := strings.Count(out, once); n != 1 {
			t.Errorf("%q stands there %d times, want once:\n%s", once, n, out)
		}
	}
	want(t, "each agent's own versions", out, "plugin       9.9.9", "hooks+tools  9.9.9")
	// The parts stand in the order of the list, each after the one before it is done.
	if a, b, c := strings.Index(out, "CLAUDE CODE"), strings.Index(out, "\nCODEX"), strings.Index(out, "RESULT"); !(a < b && b < c) {
		t.Errorf("the parts are out of order:\n%s", out)
	}
}

// Where no agent is, nothing is set up and nothing went wrong.
func TestInstallAvailableWhereThereIsNoAgent(t *testing.T) {
	home, r := t.TempDir(), &fakeRunner{}
	code, out, errOut := runAvailable(t, home, r, nowhere)
	if code != 0 || len(r.calls) != 0 {
		t.Fatalf("install available without an agent: %d calls=%v\n%s\n%s", code, r.calls, out, errOut)
	}
	want(t, "what it says", out, "AGENTS ON THIS MACHINE", "None of Claude Code, Codex and Antigravity was found on this machine, so nothing was set up",
		"aipm install available")
	if _, err := os.Stat(filepath.Join(home, ".codex")); err == nil {
		t.Error("it wrote files for an agent that is not there")
	}
	if strings.Contains(out, "RESULT") || strings.Contains(out, "is set up in") {
		t.Errorf("it says that something was set up:\n%s", out)
	}
}

// One agent that cannot be set up does not stand in the way of the others, and the command says
// which one it was and ends as failed.
func TestInstallAvailableGoesOnWhenOneAgentFails(t *testing.T) {
	home := t.TempDir()
	r := &fakeRunner{fail: map[string]string{"claude plugin install": "the plugin store cannot be reached"}}
	code, out, errOut := runAvailable(t, home, r, only("claude", "codex"))
	if code == 0 {
		t.Fatalf("it ended well though Claude Code was not set up:\n%s\n%s", out, errOut)
	}
	want(t, "what went wrong", errOut, "the plugin store cannot be reached", "Claude Code is not set up. Try again with: aipm install claude")
	want(t, "what went well all the same", out, "AIPM is installed for Codex.", "RESULT", "AIPM is set up in Codex.", "Not set up: Claude Code.")
	if config, err := os.ReadFile(filepath.Join(home, ".codex", "config.toml")); err != nil || !strings.Contains(string(config), "[mcp_servers.aipm]") {
		t.Errorf("the files of Codex: %q %v", config, err)
	}
}

// --print shows for every agent what would be done, and sets nothing up.
func TestInstallAvailablePrintChangesNothing(t *testing.T) {
	home, r := t.TempDir(), &fakeRunner{}
	code, out, errOut := runAvailable(t, home, r, only("claude", "codex"), "--print")
	if code != 0 || len(r.calls) != 0 {
		t.Fatalf("install available --print: %d calls=%v\n%s\n%s", code, r.calls, out, errOut)
	}
	want(t, "what it shows", out, "CLAUDE CODE", "claude plugin install aipm@aipm-local", "CODEX", "[mcp_servers.aipm]", "Nothing was set up: this only shows what would be done.")
	if _, err := os.Stat(filepath.Join(home, ".codex", "config.toml")); err == nil {
		t.Error("it wrote the files of Codex")
	}
	if strings.Contains(out, "is set up in") {
		t.Errorf("it says that something was set up:\n%s", out)
	}
}

// Antigravity counts as there when only its app is, as it does for aipm install antigravity.
func TestInstallAvailableFindsAntigravityByItsApp(t *testing.T) {
	home, r := t.TempDir(), &fakeRunner{}
	if err := os.MkdirAll(filepath.Join(home, ".gemini", "antigravity"), 0o755); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runAvailable(t, home, r, nowhere, "--print")
	if code != 0 {
		t.Fatalf("install available with the app of Antigravity alone: %d\n%s\n%s", code, out, errOut)
	}
	want(t, "what it found", out, "Antigravity", "ANTIGRAVITY")
	if strings.Contains(out, "None of Claude Code") {
		t.Errorf("it says that no agent is there:\n%s", out)
	}
}

func TestTheHelpNamesInstallAvailable(t *testing.T) {
	if !strings.Contains(usage, "aipm install available") || !strings.Contains(installUsage, "available") {
		t.Errorf("the help does not name it:\n%s", installUsage)
	}
	if code, _, errOut := runInstall(t, t.TempDir(), &fakeRunner{}, "install"); code != 2 || !strings.Contains(errOut, "available") {
		t.Errorf("install without an agent does not name it: %d %q", code, errOut)
	}
}
