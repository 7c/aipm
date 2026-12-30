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

const installUsage = "aipm install <claude|codex|antigravity|available> [--print]    (available: every agent that is on this machine; " +
	"--print shows what it would write; for Claude Code it writes the files and shows the commands without running them)"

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

// findAgent says where the program of an agent is, "claude", "codex" or "antigravity" (agy), and
// whether its name is enough to start it.
func (a *app) findAgent(name string) (path string, onPath bool, err error) {
	lookPath := a.LookPath
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	path, err = integrations.FindAgent(name, a.userHome(), func(name string) (string, error) {
		found, err := lookPath(name)
		onPath = err == nil
		return found, err
	})
	return path, onPath, err
}

// agentProgram is how to start the program of an agent: by its name when the PATH has it, else
// by where it is.
func (a *app) agentProgram(name string) (string, error) {
	path, onPath, err := a.findAgent(name)
	if onPath {
		return integrations.AgentProgram(name), nil
	}
	return path, err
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
	opts := integrations.Options{Bin: bin, Version: a.Version, Windows: a.goos() == "windows"}
	if opts.Windows && strings.Contains(bin, " ") {
		if a.ShortPath != nil {
			opts.Bin = a.ShortPath(bin)
		} else {
			opts.Bin = shortPath(bin)
		}
		if strings.Contains(opts.Bin, " ") {
			return integrations.Options{}, fmt.Errorf("%s has a space in it, and agents on Windows cannot start a hook from there. "+
				`Put aipm.exe into a folder without a space, such as C:\Tools, and run this again there`, bin)
		}
	}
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
	case "antigravity":
		return a.installAntigravity(flags)
	case "available":
		return a.installAvailable(flags)
	}
	return usageError(installUsage)
}

// installAvailable sets AIPM up in every agent that is on this machine: the one command for a
// machine after aipm was installed or updated there. An agent that cannot be set up does not
// stand in the way of the others; the command says which one it was and ends as failed.
func (a *app) installAvailable(flags map[string][]string) error {
	type agent struct {
		program, name string
		install       func(map[string][]string) error
	}
	all := []agent{{"claude", "Claude Code", a.installClaude}, {"codex", "Codex", a.installCodex}, {"antigravity", "Antigravity", a.installAntigravity}}
	st, out, begun := a.look(), a.Stdout, false
	st.section(out, "AGENTS ON THIS MACHINE", &begun)
	var found, missing []agent
	for _, ag := range all {
		where, _, err := a.findAgent(ag.program)
		if err != nil && ag.program == "antigravity" {
			// Its app without the agy command is enough to set it up, as for aipm install antigravity.
			if where = a.antigravityApp(); where != "" {
				err = nil
			}
		}
		if err != nil {
			missing = append(missing, ag)
			fmt.Fprintf(out, "  %-12s %s\n", ag.name, st.dim("not found"))
			continue
		}
		found = append(found, ag)
		fmt.Fprintf(out, "  %-12s %s\n", st.bold(ag.name), st.dim(where))
	}
	if len(found) == 0 {
		fmt.Fprintf(out, "  None of Claude Code, Codex and Antigravity was found on this machine, so nothing was set up. Once one is there, run this again: %s\n",
			st.command("aipm install available"))
		return nil
	}
	names := func(some []agent) string {
		words := make([]string, len(some))
		for i, ag := range some {
			words[i] = ag.name
		}
		if len(words) < 2 {
			return strings.Join(words, "")
		}
		return strings.Join(words[:len(words)-1], ", ") + " and " + words[len(words)-1]
	}
	var done, failed []agent
	a.several = true
	for _, ag := range found {
		st.section(out, strings.ToUpper(ag.name), &begun)
		if err := ag.install(flags); err != nil {
			failed = append(failed, ag)
			errSt := a.errLook()
			fmt.Fprintf(a.Stderr, "%s %s\n  %s is not set up. Try again with: %s\n", errSt.failed("aipm:"), errSt.prose(err.Error()),
				ag.name, errSt.command("aipm install "+ag.program))
			continue
		}
		done = append(done, ag)
	}
	a.several = false
	if len(done) > 0 && first(flags, "print") == "" {
		// What is the same for every agent: this command, the server, and what to do about them.
		var server theServer
		var advice string
		inParallel(func() { server = a.askServer() }, func() { advice = a.pathAdvice() })
		st.section(out, "VERSIONS", &begun)
		a.showVersions([]versionRow{a.thisRow(), a.serverRow(server)})
		a.showAdvice(a.serverAdvice(server), advice)
	}
	st.section(out, "RESULT", &begun)
	switch {
	case first(flags, "print") != "":
		fmt.Fprintln(out, "  Nothing was set up: this only shows what would be done.")
	case len(done) > 0:
		fmt.Fprintf(out, "  %s AIPM is set up in %s.\n", st.ok("✔"), names(done))
	}
	if len(failed) > 0 {
		fmt.Fprintf(out, "  %s\n", st.bad("Not set up: "+names(failed)+"."))
	}
	for _, ag := range missing {
		fmt.Fprintf(out, "  %s was not found on this machine. Once it is there: %s\n", ag.name, st.command("aipm install "+ag.program))
	}
	if len(failed) > 0 {
		return exitError(1)
	}
	return nil
}

func (a *app) cmdUninstall(args []string) error {
	_, pos := parse(args)
	switch {
	case len(pos) != 1:
	case pos[0] == "claude":
		return a.uninstallClaude()
	case pos[0] == "codex":
		return a.uninstallCodex()
	case pos[0] == "antigravity":
		return a.uninstallAntigravity()
	}
	return usageError("aipm uninstall <claude|codex|antigravity>")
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
	version, _ := integrations.ClaudeVersion(a.claudeDir(nil))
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
	a.done("%s removed from Claude Code. Running sessions keep it until they restart.\n", aipmOf(version))
	return nil
}

// claudeDir is where the plugin for Claude Code is kept.
func (a *app) claudeDir(flags map[string][]string) string {
	return filepath.Join(a.home(flags), "integrations", "claude")
}

// aipmOf names AIPM with its version, when that is known.
func aipmOf(version string) string { return strings.TrimSpace("AIPM " + version) }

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
	dir := a.claudeDir(flags)
	claude, missing := a.claudeProgram()
	path, _, _ := a.findAgent("claude")
	// The files stay behind when the plugin is removed, so Claude Code knows better what it had.
	before, setUp := integrations.ClaudeVersion(dir)
	if missing == nil && first(flags, "print") == "" {
		if had := a.claudeSetUp(path); had.SetUp != nil {
			before, setUp = had.Version, had.is()
		}
	}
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
	a.showInstalled("Claude Code", path, "plugin", a.writtenBefore(setUp, before))
	fmt.Fprintln(a.Stdout, st.prose("It takes effect in every new Claude Code session, in a terminal and in an editor. Remove it with: aipm uninstall claude"))
	return nil
}
