package integrations

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Codex support: hooks in ~/.codex/hooks.json, the MCP server in ~/.codex/config.toml, the
// skill under ~/.agents/skills. Verified against Codex 0.169 interactive and 0.170 exec.
// Unlike the Claude Code plugin, these are files the human may already own, so everything
// here merges and can be undone.

// codexEvents are the Codex hook events AIPM listens to. Codex has no batch event and no
// idle waiter, so messages arrive at session start, with a prompt, after a tool call, or
// through the Stop hook.
var codexEvents = []string{"SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "Stop", "SessionEnd"}

// codexHookTimeout is how many seconds Codex lets an AIPM hook run. Codex cuts SessionEnd
// hooks off after 3 seconds and warns on every start about a longer timeout; reporting the
// end takes milliseconds.
func codexHookTimeout(event string) int {
	switch event {
	case "SessionEnd":
		return 3
	case "PreToolUse":
		return 5 // a command waits for it
	}
	return 10
}

const hookMarker = " hook codex"

// Skill returns the agent skill shared by all agents.
func Skill() []byte { return skill }

func isOurs(group any) bool {
	g, ok := group.(map[string]any)
	if !ok {
		return false
	}
	hooks, _ := g["hooks"].([]any)
	if len(hooks) == 0 {
		return false
	}
	for _, h := range hooks {
		hm, _ := h.(map[string]any)
		cmd, _ := hm["command"].(string)
		if !strings.Contains(cmd, "aipm") || !strings.HasSuffix(cmd, hookMarker) {
			return false
		}
	}
	return true
}

func parseHooks(existing []byte) (map[string]any, map[string]any, error) {
	doc := map[string]any{}
	if len(strings.TrimSpace(string(existing))) > 0 {
		if err := json.Unmarshal(existing, &doc); err != nil {
			return nil, nil, fmt.Errorf("the existing hooks file is not valid JSON and was left untouched: %w", err)
		}
	}
	hooks, _ := doc["hooks"].(map[string]any)
	if hooks == nil {
		hooks = map[string]any{}
	}
	return doc, hooks, nil
}

func withoutOurs(hooks map[string]any) {
	for event, v := range hooks {
		groups, _ := v.([]any)
		kept := make([]any, 0, len(groups))
		for _, g := range groups {
			if !isOurs(g) {
				kept = append(kept, g)
			}
		}
		if len(kept) == 0 {
			delete(hooks, event)
		} else {
			hooks[event] = kept
		}
	}
}

// MergeCodexHooks adds the AIPM hooks to a Codex hooks file, keeping every other hook and
// replacing AIPM entries from an earlier install.
func MergeCodexHooks(existing []byte, o Options) ([]byte, error) {
	doc, hooks, err := parseHooks(existing)
	if err != nil {
		return nil, err
	}
	withoutOurs(hooks)
	for _, event := range codexEvents {
		groups, _ := hooks[event].([]any)
		group := map[string]any{
			"hooks": []any{map[string]any{"type": "command", "command": o.command("hook codex"), "timeout": codexHookTimeout(event)}},
		}
		if event == "PreToolUse" {
			group["matcher"] = "Bash" // only shell commands, which may go to a server another project is on
		}
		hooks[event] = append(groups, group)
	}
	doc["hooks"] = hooks
	return mustJSON(doc), nil
}

// RemoveCodexHooks takes the AIPM hooks out of a Codex hooks file.
func RemoveCodexHooks(existing []byte) ([]byte, error) {
	doc, hooks, err := parseHooks(existing)
	if err != nil {
		return nil, err
	}
	withoutOurs(hooks)
	doc["hooks"] = hooks
	return mustJSON(doc), nil
}

const (
	blockStart = "# >>> aipm (managed by `aipm install codex`; remove with `aipm uninstall codex`)"
	blockEnd   = "# <<< aipm"
	// versionLine says which aipm wrote the block, for whoever asks later.
	versionLine = "# version "
)

func codexBlock(o Options) string {
	var b strings.Builder
	b.WriteString(blockStart + "\n" + versionLine + o.Version + "\n[mcp_servers.aipm]\n")
	fmt.Fprintf(&b, "command = %q\nargs = [\"mcp\", \"--agent\", \"codex\"]\n", o.Bin)
	// Waiting for the human's answer is a long tool call.
	b.WriteString("tool_timeout_sec = 600\n")
	// The tools only talk to the local AIPM server. Without this Codex refuses every call
	// under `codex exec` and asks in the terminal otherwise (verified with Codex 0.170).
	b.WriteString("default_tools_approval_mode = \"approve\"\n")
	if o.URL != "" {
		fmt.Fprintf(&b, "env = { AIPM_URL = %q }\n", o.URL)
	}
	b.WriteString(blockEnd + "\n")
	return b.String()
}

func cutBlock(config string) (before, after string, found bool) {
	start := strings.Index(config, "# >>> aipm")
	if start < 0 {
		return config, "", false
	}
	end := strings.Index(config[start:], blockEnd)
	if end < 0 {
		return config, "", false
	}
	rest := config[start+end+len(blockEnd):]
	return config[:start], strings.TrimPrefix(rest, "\n"), true
}

// CodexSetUp reads from the files of Codex whether AIPM is set up there and by which version:
// empty when that version did not write it down. ours is false when there is no block of AIPM
// in config.toml, because the human wrote the entry.
func CodexSetUp(hooks []byte, config string) (setUp bool, version string, ours bool) {
	before, after, ours := cutBlock(config)
	if ours {
		block := config[len(before) : len(config)-len(after)]
		for _, line := range strings.Split(block, "\n") {
			if v, ok := strings.CutPrefix(line, versionLine); ok {
				version = strings.TrimSpace(v)
			}
		}
	}
	_, events, err := parseHooks(hooks)
	if err != nil {
		return ours, version, ours
	}
	for _, v := range events {
		groups, _ := v.([]any)
		for _, g := range groups {
			if isOurs(g) {
				return true, version, ours
			}
		}
	}
	return ours, version, ours
}

// MergeCodexConfig adds the AIPM MCP server to a Codex config.toml inside a marked block.
// A hand-written [mcp_servers.aipm] entry is left alone; the note says so.
func MergeCodexConfig(existing string, o Options) (merged, note string) {
	before, after, found := cutBlock(existing)
	if !found && strings.Contains(existing, "[mcp_servers.aipm]") {
		return existing, "config.toml already has an [mcp_servers.aipm] entry that AIPM did not write; it was left as it is"
	}
	if found {
		return before + codexBlock(o) + after, ""
	}
	if existing != "" && !strings.HasSuffix(existing, "\n") {
		existing += "\n"
	}
	if existing != "" {
		existing += "\n"
	}
	return existing + codexBlock(o), ""
}

// RemoveCodexConfig takes the marked AIPM block out of a Codex config.toml.
func RemoveCodexConfig(existing string) string {
	before, after, found := cutBlock(existing)
	if !found {
		return existing
	}
	if after == "" {
		return strings.TrimSuffix(before, "\n")
	}
	return before + after
}
