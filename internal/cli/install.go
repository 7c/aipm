package cli

import (
	"errors"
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

// agentProgram is how to start the program of an agent, "claude" or "codex": by its name when the
// PATH has it, else by where it is.
func (a *app) agentProgram(name string) (string, error) {
	lookPath := a.LookPath
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	home := a.Getenv("HOME")
	if home == "" {
		home = a.Getenv("USERPROFILE")
	}
	onPath := false
	program, err := integrations.FindAgent(name, home, func(name string) (string, error) {
		found, err := lookPath(name)
		onPath = err == nil
		return found, err
	})
	if onPath {
		return name, nil
	}
	return program, err
}

// claudeProgram is agentProgram for Claude Code, with words for a person when there is none.
func (a *app) claudeProgram() (string, error) {
	program, err := a.agentProgram("claude")
	if err != nil {
		return "", errors.New("Claude Code was not found on this machine: no claude on the PATH, in ~/.local/bin, or in the extensions of VS Code or Cursor. " +
			"If it is somewhere else, add its directory to the PATH and run this again")
	}
	return program, nil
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
	claude, err := a.claudeProgram()
	if err != nil {
		return err
	}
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
		out, err := a.runCommand(claude, step.args...)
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
// itself when it printed nothing.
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
	claude, missing := a.claudeProgram()
	if first(flags, "print") != "" {
		if missing != nil {
			claude = "claude"
		}
		typed := shellWord(claude)
		fmt.Fprintf(a.Stdout, "Plugin files written to %s\n", st.bold(dir))
		for _, name := range names {
			fmt.Fprintf(a.Stdout, "  %s\n", name)
		}
		fmt.Fprintf(a.Stdout, "\nTo install for every Claude Code session:\n  %s\n  %s\n",
			st.command(typed+" plugin marketplace add "+shellWord(dir)), st.command(typed+" plugin install "+id))
		fmt.Fprintf(a.Stdout, "\nTo try it in one session only:\n  %s\n", st.command(typed+" --plugin-dir "+shellWord(pluginDir)))
		return nil
	}
	if missing != nil {
		return missing
	}

	steps := []struct {
		args, fallback []string
	}{
		{[]string{"plugin", "marketplace", "add", dir}, []string{"plugin", "marketplace", "update", integrations.MarketplaceName}},
		{[]string{"plugin", "install", id}, []string{"plugin", "update", id}},
	}
	for _, step := range steps {
		out, err := a.runCommand(claude, step.args...)
		if err != nil && strings.Contains(strings.ToLower(out), "already") {
			out, err = a.runCommand(claude, step.fallback...)
		}
		if err != nil {
			return claudeFailure(step.args, out, err)
		}
	}
	fmt.Fprintf(a.Stdout, "%s (hooks, MCP tools and skill) from %s\n", st.ok("AIPM is installed in Claude Code"), dir)
	if claude != "claude" {
		fmt.Fprintf(a.Stdout, "  with %s\n", st.dim(claude))
	}
	fmt.Fprintln(a.Stdout, st.prose("It takes effect in every new Claude Code session, in a terminal and in an editor. Remove it with: aipm uninstall claude"))
	return nil
}
