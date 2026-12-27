package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/7c/aipm/internal/integrations"
)

// antigravityDir is where Antigravity finds the AIPM plugin: its folder of global plugins.
func (a *app) antigravityDir() string {
	return filepath.Join(a.userHome(), ".gemini", "config", "plugins", integrations.PluginName)
}

// antigravityApp is the folder where Antigravity's app keeps its data, empty when there is none. The
// app does not bring the agy command along.
func (a *app) antigravityApp() string {
	dir := filepath.Join(a.userHome(), ".gemini", "antigravity")
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return ""
	}
	return dir
}

const onlyTheApp = "its app, without the agy command"

// antigravitySetUp asks agy what it has of the AIPM plugin, and reads the plugin's folder when
// agy cannot say. Whether it is switched on only agy knows.
func (a *app) antigravitySetUp(program string) whatIsSetUp {
	if program != "" {
		if said, err := a.ask(program, "plugin", "list", "--json"); err == nil {
			var plugins []struct {
				Name, Version string
				Enabled       *bool
			}
			if json.Unmarshal([]byte(said), &plugins) == nil {
				yes, no := true, false
				found := whatIsSetUp{SetUp: &no}
				for _, p := range plugins {
					if p.Name == integrations.PluginName {
						found = whatIsSetUp{SetUp: &yes, Enabled: p.Enabled, Version: p.Version}
					}
				}
				return found
			}
		}
	}
	version, ok := integrations.AntigravityVersion(a.antigravityDir())
	return whatIsSetUp{SetUp: &ok, Version: version}
}

// antigravityOn is what switches the AIPM plugin on in Antigravity.
func (a *app) antigravityOn() string {
	program, err := a.agentProgram("antigravity")
	if err != nil {
		program = "agy"
	}
	return shellWord(program) + " plugin enable " + integrations.PluginName
}

// installAntigravity writes the AIPM plugin into Antigravity's folder of global plugins, where
// Antigravity finds it by itself, in its IDE and its agy command alike.
func (a *app) installAntigravity(flags map[string][]string) error {
	opts, err := a.integrationOptions()
	if err != nil {
		return err
	}
	home := a.userHome()
	if home == "" {
		return errors.New("there is no home folder to find Antigravity in")
	}
	path, _, missing := a.findAgent("antigravity")
	if missing != nil && a.antigravityApp() == "" {
		return errors.New("Antigravity was not found on this machine: no agy on the PATH or in ~/.gemini/bin, and no ~/.gemini/antigravity. " +
			"If agy is somewhere else, add its directory to the PATH and run this again")
	}
	dir := a.antigravityDir()
	files := integrations.AntigravityPlugin(opts)
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)

	st := a.look()
	if first(flags, "print") != "" {
		started := false
		st.section(a.Stdout, "WOULD WRITE "+dir, &started)
		for _, name := range names {
			fmt.Fprintf(a.Stdout, "  %s\n", name)
		}
		for _, name := range []string{"hooks.json", "mcp_config.json"} {
			st.section(a.Stdout, "WOULD WRITE "+filepath.Join(dir, name), &started)
			fmt.Fprint(a.Stdout, string(files[name]))
		}
		return nil
	}
	had := a.antigravitySetUp(path)
	if err := integrations.Write(dir, files); err != nil {
		return err
	}
	fmt.Fprintf(a.Stdout, "%s (hooks, MCP tools and skill) in %s\n", st.ok("AIPM is installed in Antigravity"), dir)
	if had.off() {
		fmt.Fprintln(a.Stdout, st.warn("AIPM is switched off in Antigravity, so its conversations report nothing. Switch it on with: "+a.antigravityOn()))
	}
	a.showInstalled("Antigravity", path, "plugin", a.writtenBefore(had.is(), had.Version))
	fmt.Fprintln(a.Stdout, st.prose("It takes effect in new conversations, in the IDE and with agy. Remove it with: aipm uninstall antigravity"))
	return nil
}

// uninstallAntigravity removes the plugin's folder. What Antigravity keeps of its own about
// the plugin, whether it is switched on, stays.
func (a *app) uninstallAntigravity() error {
	dir := a.antigravityDir()
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		fmt.Fprintln(a.Stdout, a.look().dim("AIPM is not installed in Antigravity; nothing to remove."))
		return nil
	}
	version, _ := integrations.AntigravityVersion(dir)
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	a.done("%s removed from Antigravity.\n", aipmOf(version))
	return nil
}
