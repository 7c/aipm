package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/7c/aipm/internal/integrations"
)

type codexPaths struct{ hooks, config, skill string }

func (a *app) codexPaths() codexPaths {
	home := a.userHome()
	codexHome := a.Getenv("CODEX_HOME")
	if codexHome == "" {
		codexHome = filepath.Join(home, ".codex")
	}
	return codexPaths{
		hooks:  filepath.Join(codexHome, "hooks.json"),
		config: filepath.Join(codexHome, "config.toml"),
		skill:  filepath.Join(home, ".agents", "skills", "aipm", "SKILL.md"),
	}
}

func readOrEmpty(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	return b, err
}

func writeFile(path string, content []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, content, 0o644)
}

// installCodex merges the AIPM hooks and MCP server into the human's Codex files and adds
// the skill. Written from the Codex documentation; see internal/integrations/codex.go.
func (a *app) installCodex(flags map[string][]string) error {
	opts, err := a.integrationOptions()
	if err != nil {
		return err
	}
	p := a.codexPaths()
	oldHooks, err := readOrEmpty(p.hooks)
	if err != nil {
		return err
	}
	hooks, err := integrations.MergeCodexHooks(oldHooks, opts)
	if err != nil {
		return fmt.Errorf("%s: %w", p.hooks, err)
	}
	oldConfig, err := readOrEmpty(p.config)
	if err != nil {
		return err
	}
	setUp, before, _ := integrations.CodexSetUp(oldHooks, string(oldConfig))
	config, note := integrations.MergeCodexConfig(string(oldConfig), opts)

	st := a.look()
	if first(flags, "print") != "" {
		started := false
		st.section(a.Stdout, "WOULD WRITE "+p.hooks, &started)
		fmt.Fprintln(a.Stdout, string(hooks))
		st.section(a.Stdout, "WOULD WRITE "+p.config, &started)
		fmt.Fprintln(a.Stdout, config)
		st.section(a.Stdout, "WOULD WRITE "+p.skill, &started)
		fmt.Fprintln(a.Stdout, "  the AIPM skill")
		return nil
	}
	if err := writeFile(p.hooks, hooks); err != nil {
		return err
	}
	if err := writeFile(p.config, []byte(config)); err != nil {
		return err
	}
	if err := writeFile(p.skill, integrations.Skill()); err != nil {
		return err
	}
	a.done("AIPM is installed for Codex.\n")
	fmt.Fprintf(a.Stdout, "  hooks   %s\n  tools   %s\n  skill   %s\n", p.hooks, p.config, p.skill)
	if note != "" {
		fmt.Fprintln(a.Stdout, st.warn("  Note: "+note))
	}
	path, _, _ := a.findAgent("codex")
	a.showInstalled("Codex", path, "hooks+tools", a.writtenBefore(setUp, before))
	fmt.Fprintln(a.Stdout, st.warn("Codex runs new hooks only once you trust them: when it starts and offers to review them, choose Trust all (or open /hooks and press t)."))
	fmt.Fprintln(a.Stdout, st.dim("Verified with Codex 0.169 (interactive) and 0.170 (codex exec).")+st.prose(" Remove it with: aipm uninstall codex"))
	return nil
}

func (a *app) uninstallCodex() error {
	p := a.codexPaths()
	version := a.codexSetUp().Version
	if old, err := readOrEmpty(p.hooks); err != nil {
		return err
	} else if old != nil {
		hooks, err := integrations.RemoveCodexHooks(old)
		if err != nil {
			return fmt.Errorf("%s: %w", p.hooks, err)
		}
		if err := writeFile(p.hooks, hooks); err != nil {
			return err
		}
	}
	if old, err := readOrEmpty(p.config); err != nil {
		return err
	} else if old != nil {
		if err := writeFile(p.config, []byte(integrations.RemoveCodexConfig(string(old)))); err != nil {
			return err
		}
	}
	if err := os.RemoveAll(filepath.Dir(p.skill)); err != nil {
		return err
	}
	a.done("%s removed from Codex.\n", aipmOf(version))
	return nil
}
