// Package integrations generates the files that connect an agent to AIPM: hooks, the MCP
// server entry and the skill. Everything is embedded in the binary and written on install.
package integrations

import (
	_ "embed"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

//go:embed files/SKILL.md
var skill []byte

const (
	// PluginName is the Claude Code plugin name.
	PluginName = "aipm"
	// MarketplaceName is the local marketplace the plugin is installed from.
	MarketplaceName = "aipm-local"
	// IdleWaiterTimeout is how long the idle waiter hook may run, in seconds.
	IdleWaiterTimeout = 86400
	description       = "Report plans and progress to AIPM and receive the human's answers in the session"
)

// Options describe the installation the files should point at.
type Options struct {
	Bin     string // absolute path of the aipm binary
	Version string
	URL     string // server address when it is not the default
	Windows bool   // the hooks run on Windows
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// command is what a hook runs. On Windows the agents use different shells for it, cmd, Git's bash or
// PowerShell: slashes, no quotes and no variable in front are what all three understand. A folder with
// a space in its name cannot be written that way; whoever installs gives another name of it.
func (o Options) command(args string) string {
	if o.Windows {
		cmd := strings.ReplaceAll(o.Bin, `\`, "/") + " " + args
		if o.URL != "" {
			cmd += " --url " + o.URL
		}
		return cmd
	}
	cmd := shellQuote(o.Bin) + " " + args
	if o.URL != "" {
		cmd = "AIPM_URL=" + shellQuote(o.URL) + " " + cmd
	}
	return cmd
}

func mustJSON(v any) []byte {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		panic(err)
	}
	return append(b, '\n')
}

type hook struct {
	Type        string `json:"type"`
	Command     string `json:"command"`
	Timeout     int    `json:"timeout,omitempty"`
	AsyncRewake bool   `json:"asyncRewake,omitempty"`
}

type hookGroup struct {
	Matcher string `json:"matcher,omitempty"` // the tools it is for, where an event is about a tool
	Hooks   []hook `json:"hooks"`
}

func (o Options) hooks(agent string, idleWaiter bool, events ...string) map[string][]hookGroup {
	out := map[string][]hookGroup{}
	for _, event := range events {
		group := hookGroup{Hooks: []hook{{Type: "command", Command: o.command("hook " + agent), Timeout: 10}}}
		if event == "PreToolUse" {
			// Only shell commands, which wait for it: AIPM says when another project is on the server they go to.
			group.Matcher, group.Hooks[0].Timeout = "Bash", 5
		}
		if event == "Stop" && idleWaiter {
			// The waiter long-polls AIPM while the session is idle and wakes it (exit code 2)
			// when the human answers.
			group.Hooks = append(group.Hooks, hook{Type: "command", Command: o.command("hook " + agent + " --wait"),
				Timeout: IdleWaiterTimeout, AsyncRewake: true})
		}
		out[event] = []hookGroup{group}
	}
	return out
}

// mcpServer is the MCP entry for an agent. The tools are told which agent they serve, so
// they can find their own session when the agent gives them no session id.
func (o Options) mcpServer(agent string) map[string]any {
	server := map[string]any{"command": o.Bin, "args": []string{"mcp", "--agent", agent}}
	if o.URL != "" {
		server["env"] = map[string]string{"AIPM_URL": o.URL}
	}
	return server
}

// ClaudePlugin returns the files of a local Claude Code marketplace holding the AIPM plugin,
// keyed by path relative to the marketplace directory.
func ClaudePlugin(o Options) map[string][]byte {
	return map[string][]byte{
		".claude-plugin/marketplace.json": mustJSON(map[string]any{
			"name":  MarketplaceName,
			"owner": map[string]string{"name": "AIPM"},
			"plugins": []map[string]any{{
				"name": PluginName, "source": "./" + PluginName, "description": description, "version": o.Version,
			}},
		}),
		PluginName + "/.claude-plugin/plugin.json": mustJSON(map[string]any{
			"name": PluginName, "version": o.Version, "description": description, "author": map[string]string{"name": "AIPM"},
		}),
		PluginName + "/hooks/hooks.json": mustJSON(map[string]any{
			"description": description,
			"hooks":       o.hooks("claude", true, "SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolBatch", "Stop", "Notification", "SessionEnd"),
		}),
		PluginName + "/.mcp.json":            mustJSON(map[string]any{"mcpServers": map[string]any{"aipm": o.mcpServer("claude")}}),
		PluginName + "/skills/aipm/SKILL.md": skill,
	}
}

// ClaudeVersion reads which aipm wrote the plugin in dir; ok is false when there is none.
func ClaudeVersion(dir string) (version string, ok bool) {
	raw, err := os.ReadFile(filepath.Join(dir, PluginName, ".claude-plugin", "plugin.json"))
	var manifest struct{ Version string }
	if err != nil || json.Unmarshal(raw, &manifest) != nil {
		return "", false
	}
	return manifest.Version, true
}

// Write replaces dir with the given files.
func Write(dir string, files map[string][]byte) error {
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, content, 0o644); err != nil {
			return err
		}
	}
	return nil
}
