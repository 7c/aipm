package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type fakeRunner struct {
	mu    sync.Mutex
	calls []string          // what changes something
	asked []string          // what only looks
	says  map[string]string // the answers to who only looks; none is a program that does not know
	fail  map[string]string // command prefix -> output of a failing run
}

func (r *fakeRunner) run(name string, args ...string) (string, error) {
	line := name + " " + strings.Join(args, " ")
	r.mu.Lock()
	defer r.mu.Unlock()
	if strings.HasSuffix(line, " --version") || strings.HasSuffix(line, " plugin list --json") {
		r.asked = append(r.asked, line)
		if said, ok := r.says[line]; ok {
			return said, nil
		}
		return "", errors.New("exit status 1")
	}
	r.calls = append(r.calls, line)
	for prefix, out := range r.fail {
		if strings.HasPrefix(line, prefix) {
			return out, errors.New("exit status 1")
		}
	}
	return "ok", nil
}

func runInstall(t *testing.T, home string, r *fakeRunner, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	env := map[string]string{"AIPM_HOME": home}
	code := Run(Env{Args: args, Stdout: &out, Stderr: &errb, Cwd: t.TempDir(), Version: "9.9.9",
		Getenv: func(k string) string { return env[k] }, Executable: "/opt/aipm/bin/aipm", RunCommand: r.run,
		LookPath: installed, Transport: noServer{}})
	return code, out.String(), errb.String()
}

// In VS Code and Cursor Claude Code is inside the extension, and no "claude" is on the PATH.
func TestInstallClaudeFromAnEditorExtension(t *testing.T) {
	home, r := t.TempDir(), &fakeRunner{}
	install := func(args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		env := map[string]string{"HOME": home}
		code := Run(Env{Args: args, Stdout: &out, Stderr: &errb, Cwd: t.TempDir(), Version: "9.9.9",
			Getenv: func(k string) string { return env[k] }, Executable: "/opt/aipm/bin/aipm", RunCommand: r.run,
			LookPath: nowhere, Transport: noServer{}})
		return code, out.String(), errb.String()
	}
	if code, _, errOut := install("install", "claude"); code != 1 || len(r.calls) != 0 ||
		!strings.Contains(errOut, "Claude Code was not found") || !strings.Contains(errOut, "PATH") {
		t.Fatalf("no Claude Code at all: %d calls=%v %q", code, r.calls, errOut)
	}
	if code, _, errOut := install("uninstall", "claude"); code != 1 || !strings.Contains(errOut, "Claude Code was not found") {
		t.Fatalf("nothing to uninstall it with: %d %q", code, errOut)
	}

	claude := filepath.Join(home, ".vscode-server/extensions/anthropic.claude-code-2.1.348-linux-x64/resources/native-binary/claude")
	if err := os.MkdirAll(filepath.Dir(claude), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(claude, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := install("install", "claude")
	if code != 0 || len(r.calls) != 2 || !strings.HasPrefix(r.calls[0], claude+" plugin marketplace add ") || !strings.HasPrefix(r.calls[1], claude+" plugin install ") {
		t.Fatalf("install: %d calls=%v %q", code, r.calls, errOut)
	}
	if !strings.Contains(out, claude) {
		t.Errorf("it should say which Claude Code it used:\n%s", out)
	}
	if code, out, _ = install("install", "claude", "--print"); code != 0 || !strings.Contains(out, claude+" plugin install ") {
		t.Errorf("the commands to type must work as they stand: %d\n%s", code, out)
	}
	r.calls = nil
	if code, _, errOut = install("uninstall", "claude"); code != 0 || len(r.calls) != 2 || !strings.HasPrefix(r.calls[0], claude+" plugin uninstall ") {
		t.Fatalf("uninstall: %d calls=%v %q", code, r.calls, errOut)
	}
}

func TestInstallClaudePrintOnlyWritesFiles(t *testing.T) {
	home, r := t.TempDir(), &fakeRunner{}
	code, out, errOut := runInstall(t, home, r, "install", "claude", "--print")
	if code != 0 {
		t.Fatalf("install --print: %d %q", code, errOut)
	}
	dir := filepath.Join(home, "integrations", "claude")
	hooks, err := os.ReadFile(filepath.Join(dir, "aipm", "hooks", "hooks.json"))
	if err != nil || !strings.Contains(string(hooks), "'/opt/aipm/bin/aipm' hook claude") {
		t.Fatalf("hooks file should point at this binary: %v %s", err, hooks)
	}
	manifest, _ := os.ReadFile(filepath.Join(dir, "aipm", ".claude-plugin", "plugin.json"))
	if !strings.Contains(string(manifest), `"9.9.9"`) {
		t.Fatalf("manifest should carry the binary version: %s", manifest)
	}
	if len(r.calls) != 0 {
		t.Fatalf("--print must not change Claude Code: %v", r.calls)
	}
	for _, want := range []string{"claude plugin marketplace add " + dir, "claude plugin install aipm@aipm-local", "--plugin-dir " + filepath.Join(dir, "aipm")} {
		if !strings.Contains(out, want) {
			t.Errorf("output should show %q:\n%s", want, out)
		}
	}
}

func TestInstallClaudeRegistersThePlugin(t *testing.T) {
	home, r := t.TempDir(), &fakeRunner{}
	code, out, errOut := runInstall(t, home, r, "install", "claude")
	dir := filepath.Join(home, "integrations", "claude")
	want := []string{"claude plugin marketplace add " + dir, "claude plugin install aipm@aipm-local"}
	if code != 0 || strings.Join(r.calls, "\n") != strings.Join(want, "\n") || !strings.Contains(out, "new Claude Code session") {
		t.Fatalf("install: %d calls=%v out=%q err=%q", code, r.calls, out, errOut)
	}

	// Installing again refreshes what is already there.
	r = &fakeRunner{fail: map[string]string{
		"claude plugin marketplace add": "Marketplace 'aipm-local' is already installed",
		"claude plugin install":         "Plugin aipm@aipm-local is already installed",
	}}
	code, _, errOut = runInstall(t, home, r, "install", "claude")
	want = []string{"claude plugin marketplace add " + dir, "claude plugin marketplace update aipm-local",
		"claude plugin install aipm@aipm-local", "claude plugin update aipm@aipm-local"}
	if code != 0 || strings.Join(r.calls, "\n") != strings.Join(want, "\n") {
		t.Fatalf("reinstall: %d calls=%v err=%q", code, r.calls, errOut)
	}

	// A real failure is reported with what Claude Code said.
	r = &fakeRunner{fail: map[string]string{"claude plugin marketplace add": "claude: command not found"}}
	if code, _, errOut = runInstall(t, home, r, "install", "claude"); code != 1 || !strings.Contains(errOut, "command not found") {
		t.Fatalf("a failing install should explain itself: %d %q", code, errOut)
	}
}

func TestUninstallClaude(t *testing.T) {
	home, r := t.TempDir(), &fakeRunner{}
	if code, _, errOut := runInstall(t, home, r, "uninstall", "claude"); code != 0 ||
		strings.Join(r.calls, "\n") != "claude plugin uninstall aipm@aipm-local\nclaude plugin marketplace remove aipm-local" {
		t.Fatalf("uninstall: %d %v %q", code, r.calls, errOut)
	}
}

func TestUninstallClaudeSkipsWhatIsAlreadyGone(t *testing.T) {
	const (
		noPlugin      = `✘ Failed to uninstall plugin "aipm@aipm-local": Plugin "aipm@aipm-local" not found in installed plugins`
		noMarketplace = `✘ Failed to remove marketplace: Marketplace 'aipm-local' not found`
		bothSteps     = "claude plugin uninstall aipm@aipm-local\nclaude plugin marketplace remove aipm-local"
	)

	// The plugin was removed by hand: the marketplace still goes.
	r := &fakeRunner{fail: map[string]string{"claude plugin uninstall": noPlugin}}
	code, out, errOut := runInstall(t, t.TempDir(), r, "uninstall", "claude")
	if code != 0 || strings.Join(r.calls, "\n") != bothSteps || !strings.Contains(out, "removed from Claude Code") {
		t.Fatalf("a missing plugin must not stop the uninstall: %d calls=%v out=%q err=%q", code, r.calls, out, errOut)
	}

	// Nothing is installed: running it again is not an error, and it says so.
	r = &fakeRunner{fail: map[string]string{"claude plugin uninstall": noPlugin, "claude plugin marketplace remove": noMarketplace}}
	code, out, errOut = runInstall(t, t.TempDir(), r, "uninstall", "claude")
	if code != 0 || strings.Join(r.calls, "\n") != bothSteps || !strings.Contains(out, "not installed in Claude Code") {
		t.Fatalf("uninstalling twice should succeed and say nothing was there: %d calls=%v out=%q err=%q", code, r.calls, out, errOut)
	}

	// A real failure is reported with what Claude Code said.
	r = &fakeRunner{fail: map[string]string{"claude plugin uninstall": "permission denied"}}
	if code, _, errOut = runInstall(t, t.TempDir(), r, "uninstall", "claude"); code != 1 || !strings.Contains(errOut, "permission denied") {
		t.Fatalf("a failing uninstall should explain itself: %d %q", code, errOut)
	}

	// Only the step's own "nothing there" answer is skipped: a plugin that cannot be removed
	// because of its marketplace is a failure, not "already gone".
	r = &fakeRunner{fail: map[string]string{"claude plugin uninstall": noMarketplace}}
	if code, _, errOut = runInstall(t, t.TempDir(), r, "uninstall", "claude"); code != 1 || len(r.calls) != 1 || !strings.Contains(errOut, "not found") {
		t.Fatalf("an unexpected answer must stop the uninstall: %d calls=%v %q", code, r.calls, errOut)
	}

	// Without any output (claude is not on the PATH) the error itself is the explanation.
	r = &fakeRunner{fail: map[string]string{"claude plugin uninstall": ""}}
	if code, _, errOut = runInstall(t, t.TempDir(), r, "uninstall", "claude"); code != 1 || !strings.Contains(errOut, "exit status 1") {
		t.Fatalf("a failure without output should still say why: %d %q", code, errOut)
	}
}

func TestInstallNeedsAKnownAgent(t *testing.T) {
	if code, _, errOut := runInstall(t, t.TempDir(), &fakeRunner{}, "install"); code != 2 || !strings.Contains(errOut, "usage") {
		t.Fatalf("install without an agent: %d %q", code, errOut)
	}
	if code, _, errOut := runInstall(t, t.TempDir(), &fakeRunner{}, "install", "emacs"); code != 2 || !strings.Contains(errOut, "usage") {
		t.Fatalf("install for an unknown agent: %d %q", code, errOut)
	}
}

func runCodex(t *testing.T, home string, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	env := map[string]string{"HOME": home, "AIPM_HOME": filepath.Join(home, ".aipm")}
	code := Run(Env{Args: args, Stdout: &out, Stderr: &errb, Cwd: t.TempDir(), Version: "9.9.9",
		Getenv: func(k string) string { return env[k] }, Executable: "/opt/aipm/bin/aipm",
		LookPath: nowhere, Transport: noServer{},
		RunCommand: func(name string, args ...string) (string, error) {
			t.Errorf("must not run anything: %s %v", name, args)
			return "", errors.New("must not run anything")
		}})
	return code, out.String(), errb.String()
}

func TestInstallCodexMergesIntoExistingFiles(t *testing.T) {
	home := t.TempDir()
	codex := filepath.Join(home, ".codex")
	os.MkdirAll(codex, 0o755)
	os.WriteFile(filepath.Join(codex, "config.toml"), []byte("model = \"gpt-5\"\n"), 0o644)
	os.WriteFile(filepath.Join(codex, "hooks.json"), []byte(`{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"say done"}]}]}}`), 0o644)

	// --print changes nothing.
	code, out, errOut := runCodex(t, home, "install", "codex", "--print")
	config, _ := os.ReadFile(filepath.Join(codex, "config.toml"))
	if code != 0 || string(config) != "model = \"gpt-5\"\n" || !strings.Contains(out, "[mcp_servers.aipm]") || !strings.Contains(out, "hook codex") {
		t.Fatalf("install codex --print: %d %q %q", code, out, errOut)
	}

	code, out, errOut = runCodex(t, home, "install", "codex")
	if code != 0 || !strings.Contains(out, "/hooks") {
		t.Fatalf("install codex should say that Codex asks to trust new hooks: %d %q %q", code, out, errOut)
	}
	config, _ = os.ReadFile(filepath.Join(codex, "config.toml"))
	hooks, _ := os.ReadFile(filepath.Join(codex, "hooks.json"))
	skill, err := os.ReadFile(filepath.Join(home, ".agents", "skills", "aipm", "SKILL.md"))
	if !strings.HasPrefix(string(config), "model = \"gpt-5\"\n") || !strings.Contains(string(config), `command = "/opt/aipm/bin/aipm"`) {
		t.Fatalf("config.toml should keep its content and gain the MCP server:\n%s", config)
	}
	if !strings.Contains(string(hooks), "say done") || strings.Count(string(hooks), "'/opt/aipm/bin/aipm' hook codex") != 6 {
		t.Fatalf("hooks.json should keep its hooks and gain ours:\n%s", hooks)
	}
	if err != nil || !strings.Contains(string(skill), "name: aipm") {
		t.Fatalf("the skill should be installed: %v", err)
	}

	if code, _, errOut = runCodex(t, home, "install", "codex"); code != 0 {
		t.Fatalf("second install: %s", errOut)
	}
	hooks, _ = os.ReadFile(filepath.Join(codex, "hooks.json"))
	if strings.Count(string(hooks), "hook codex") != 6 {
		t.Fatalf("installing twice must not duplicate hooks:\n%s", hooks)
	}

	if code, _, errOut = runCodex(t, home, "uninstall", "codex"); code != 0 {
		t.Fatalf("uninstall codex: %s", errOut)
	}
	config, _ = os.ReadFile(filepath.Join(codex, "config.toml"))
	hooks, _ = os.ReadFile(filepath.Join(codex, "hooks.json"))
	if string(config) != "model = \"gpt-5\"\n" || strings.Contains(string(hooks), "aipm") || !strings.Contains(string(hooks), "say done") {
		t.Fatalf("uninstall should restore the files:\n%s\n%s", config, hooks)
	}
	if _, err := os.Stat(filepath.Join(home, ".agents", "skills", "aipm")); err == nil {
		t.Fatal("uninstall should remove the skill")
	}
}

func TestInstallCodexRefusesToOverwriteABrokenHooksFile(t *testing.T) {
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, ".codex"), 0o755)
	os.WriteFile(filepath.Join(home, ".codex", "hooks.json"), []byte("{broken"), 0o644)
	code, _, errOut := runCodex(t, home, "install", "codex")
	raw, _ := os.ReadFile(filepath.Join(home, ".codex", "hooks.json"))
	if code != 1 || string(raw) != "{broken" || !strings.Contains(errOut, "left untouched") {
		t.Fatalf("a broken hooks file must be reported, not replaced: %d %q %q", code, errOut, raw)
	}
}
