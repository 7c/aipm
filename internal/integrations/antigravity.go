package integrations

import (
	_ "embed"
	"encoding/json"
	"os"
	"path/filepath"
)

//go:embed files/logo.svg
var logo []byte

// AntigravityPlugin returns the files of the AIPM plugin for Google's Antigravity, keyed by path
// relative to the plugin's folder (~/.gemini/config/plugins/aipm). Antigravity reads plugin.json,
// hooks.json and mcp_config.json from the folder's root and finds the plugin without a restart.
// Its hooks block the agent while they run, so there is no idle waiter as in Claude Code: the
// human's answers come with the next turn, the next step of a turn, or when the agent stops.
func AntigravityPlugin(o Options) map[string][]byte {
	command := []map[string]any{{"type": "command", "command": o.command("hook antigravity"), "timeout": 10}}
	return map[string][]byte{
		"plugin.json": mustJSON(map[string]any{
			"name": PluginName, "version": o.Version, "description": description,
			"author": map[string]string{"name": "AIPM"}, "logo": "assets/logo.svg",
		}),
		"hooks.json": mustJSON(map[string]any{PluginName: map[string]any{
			"SessionStart": command, "PreInvocation": command, "Stop": command,
			// Only shell commands, which may go to a server another project is on.
			"PreToolUse": []map[string]any{{"matcher": "run_command", "hooks": command}},
		}}),
		"mcp_config.json":      mustJSON(map[string]any{"mcpServers": map[string]any{"aipm": o.mcpServer("antigravity")}}),
		"skills/aipm/SKILL.md": skill,
		"assets/logo.svg":      logo,
	}
}

// AntigravityVersion reads which aipm wrote the plugin in dir; ok is false when there is none.
func AntigravityVersion(dir string) (version string, ok bool) {
	raw, err := os.ReadFile(filepath.Join(dir, "plugin.json"))
	var manifest struct{ Version string }
	if err != nil || json.Unmarshal(raw, &manifest) != nil {
		return "", false
	}
	return manifest.Version, true
}
