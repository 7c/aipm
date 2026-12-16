package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/7c/aipm/internal/integrations"
)

const installUsage = "aipm install <claude|codex> [--print]    (--print writes the files and shows the commands without running them)"

func (a *app) executable() (string, error) {
	if a.Executable != "" {
		return a.Executable, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return exe, nil
}

func (a *app) runCommand(name string, args ...string) (string, error) {
	if a.RunCommand != nil {
		return a.RunCommand(name, args...)
	}
	out, err := exec.Command(name, args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func (a *app) integrationOptions() (integrations.Options, error) {
	bin, err := a.executable()
	if err != nil {
		return integrations.Options{}, err
	}
	opts := integrations.Options{Bin: bin, Version: a.Version}
	if url := a.Getenv("AIPM_URL"); url != "" && url != DefaultURL {
		opts.URL = url
	}
	return opts, nil
}

func (a *app) cmdInstall(args []string) error {
	flags, pos := parse(args, "data")
	if len(pos) != 1 {
		return usageError(installUsage)
	}
	switch pos[0] {
	case "claude":
		return a.installClaude(flags)
	case "codex":
		return a.installCodex(flags)
	}
	return usageError(installUsage)
}

func (a *app) cmdUninstall(args []string) error {
	_, pos := parse(args)
	if len(pos) == 1 && pos[0] == "codex" {
		return a.uninstallCodex()
	}
	if len(pos) != 1 || pos[0] != "claude" {
		return usageError("aipm uninstall <claude|codex>")
	}
	return a.uninstallClaude()
}

// uninstallClaude removes the plugin and its local marketplace from Claude Code. A part
// that is already gone is skipped, so running it twice is not an error.
func (a *app) uninstallClaude() error {
	id := integrations.PluginName + "@" + integrations.MarketplaceName
	steps := []struct {
		args []string
		gone string // what Claude Code 2.1 answers, in lower case, when there is nothing to remove
	}{
		{[]string{"plugin", "uninstall", id}, "not found in installed plugins"},
		{[]string{"plugin", "marketplace", "remove", integrations.MarketplaceName}, "marketplace '" + integrations.MarketplaceName + "' not found"},
	}
	removed := false
	for _, step := range steps {
		out, err := a.runCommand("claude", step.args...)
		if err == nil {
			removed = true
		} else if !strings.Contains(strings.ToLower(out), step.gone) {
			return claudeFailure(step.args, out, err)
		}
	}
	if !removed {
		fmt.Fprintln(a.Stdout, a.look().dim("AIPM is not installed in Claude Code; nothing to remove."))
		return nil
	}
	a.done("AIPM removed from Claude Code. Running sessions keep it until they restart.\n")
	return nil
}

// claudeFailure says which claude command failed and why: what it printed, or the error
// itself when it printed nothing (claude is not on the PATH).
func claudeFailure(step []string, out string, err error) error {
	if out == "" {
		out = err.Error()
	}
	return fmt.Errorf("claude %s failed: %s", strings.Join(step, " "), out)
}

// installClaude writes a local plugin marketplace and registers it with Claude Code. The
// plugin carries the hooks, the MCP server entry and the skill.
func (a *app) installClaude(flags map[string][]string) error {
	opts, err := a.integrationOptions()
	if err != nil {
		return err
	}
	dir := filepath.Join(a.home(flags), "integrations", "claude")
	files := integrations.ClaudePlugin(opts)
	if err := integrations.Write(dir, files); err != nil {
		return err
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	id := integrations.PluginName + "@" + integrations.MarketplaceName
	pluginDir := filepath.Join(dir, integrations.PluginName)

	st := a.look()
	if first(flags, "print") != "" {
		fmt.Fprintf(a.Stdout, "Plugin files written to %s\n", st.bold(dir))
		for _, name := range names {
			fmt.Fprintf(a.Stdout, "  %s\n", name)
		}
		fmt.Fprintf(a.Stdout, "\nTo install for every Claude Code session:\n  %s\n  %s\n",
			st.command("claude plugin marketplace add "+dir), st.command("claude plugin install "+id))
		fmt.Fprintf(a.Stdout, "\nTo try it in one session only:\n  %s\n", st.command("claude --plugin-dir "+pluginDir))
		return nil
	}

	steps := []struct {
		args, fallback []string
	}{
		{[]string{"plugin", "marketplace", "add", dir}, []string{"plugin", "marketplace", "update", integrations.MarketplaceName}},
		{[]string{"plugin", "install", id}, []string{"plugin", "update", id}},
	}
	for _, step := range steps {
		out, err := a.runCommand("claude", step.args...)
		if err != nil && strings.Contains(strings.ToLower(out), "already") {
			out, err = a.runCommand("claude", step.fallback...)
		}
		if err != nil {
			return claudeFailure(step.args, out, err)
		}
	}
	fmt.Fprintf(a.Stdout, "%s (hooks, MCP tools and skill) from %s\n", st.ok("AIPM is installed in Claude Code"), dir)
	fmt.Fprintln(a.Stdout, st.prose("It takes effect in every new Claude Code session. Remove it with: aipm uninstall claude"))
	return nil
}
