package integrations

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func TestAntigravityPluginFiles(t *testing.T) {
	files := AntigravityPlugin(Options{Bin: "/Users/a b/bin/aipm", Version: "1.2.3"})
	names := keys(files)
	sort.Strings(names)
	if fmt.Sprint(names) != "[assets/logo.svg hooks.json mcp_config.json plugin.json skills/aipm/SKILL.md]" {
		t.Fatalf("files: %v", names)
	}

	// agy plugin validate warns about a name that is not kebab-case and about a missing logo.
	manifest := parse(t, files, "plugin.json")
	if manifest["name"] != PluginName || manifest["version"] != "1.2.3" || manifest["description"] == "" ||
		manifest["logo"] != "assets/logo.svg" || !strings.HasPrefix(string(files["assets/logo.svg"]), "<svg") {
		t.Fatalf("plugin manifest: %v", manifest)
	}

	// Antigravity's hooks block the agent, so there is no idle waiter; and it knows no other events AIPM needs.
	all := parse(t, files, "hooks.json")
	if len(all) != 1 || all[PluginName] == nil {
		t.Fatalf("the hooks are named after the plugin: %v", all)
	}
	hooks := all[PluginName].(map[string]any)
	if len(hooks) != 4 {
		t.Fatalf("hooks for SessionStart, PreInvocation, PreToolUse and Stop only: %v", hooks)
	}
	before := hooks["PreToolUse"].([]any)[0].(map[string]any)
	if before["matcher"] != "run_command" || before["hooks"].([]any)[0].(map[string]any)["command"] != `'/Users/a b/bin/aipm' hook antigravity` {
		t.Fatalf("only shell commands go through the hook before a tool: %v", before)
	}
	for _, event := range []string{"SessionStart", "PreInvocation", "Stop"} {
		list, ok := hooks[event].([]any)
		if !ok || len(list) != 1 {
			t.Fatalf("one hook for %s: %v", event, hooks[event])
		}
		hook := list[0].(map[string]any)
		if hook["type"] != "command" || hook["command"] != `'/Users/a b/bin/aipm' hook antigravity` || hook["timeout"] != float64(10) {
			t.Fatalf("%s hook: %v", event, hook)
		}
	}

	mcp := parse(t, files, "mcp_config.json")["mcpServers"].(map[string]any)["aipm"].(map[string]any)
	if mcp["command"] != "/Users/a b/bin/aipm" || fmt.Sprint(mcp["args"]) != "[mcp --agent antigravity]" || mcp["env"] != nil {
		t.Fatalf("mcp entry: %v", mcp)
	}
	if string(files["skills/aipm/SKILL.md"]) != string(Skill()) {
		t.Fatal("the skill is AIPM's skill")
	}

	other := AntigravityPlugin(Options{Bin: "/usr/local/bin/aipm", Version: "1", URL: "http://127.0.0.1:9999"})
	if !strings.Contains(string(other["hooks.json"]), "AIPM_URL='http://127.0.0.1:9999' '/usr/local/bin/aipm' hook antigravity") {
		t.Fatalf("the hooks carry the server address:\n%s", other["hooks.json"])
	}
	mcp = parse(t, other, "mcp_config.json")["mcpServers"].(map[string]any)["aipm"].(map[string]any)
	if mcp["env"].(map[string]any)["AIPM_URL"] != "http://127.0.0.1:9999" {
		t.Fatalf("the tools carry the server address: %v", mcp)
	}
}

func TestAntigravityVersionReadsThePluginFolder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "plugins", "aipm")
	if _, ok := AntigravityVersion(dir); ok {
		t.Fatal("nothing is there yet")
	}
	if err := Write(dir, AntigravityPlugin(Options{Bin: "/usr/local/bin/aipm", Version: "0.8.0"})); err != nil {
		t.Fatal(err)
	}
	if v, ok := AntigravityVersion(dir); !ok || v != "0.8.0" {
		t.Fatalf("version %q %v", v, ok)
	}
}

// Antigravity's program is agy: on the PATH, or where Antigravity's installer puts it.
func TestFindAntigravity(t *testing.T) {
	home := t.TempDir()
	asked := ""
	onPath := func(name string) (string, error) { asked = name; return "/usr/local/bin/agy", nil }
	if got, err := FindAgent("antigravity", home, onPath); err != nil || got != "/usr/local/bin/agy" || asked != "agy" {
		t.Fatalf("on the PATH it is agy: %q %v, asked for %q", got, err, asked)
	}
	if _, err := FindAgent("antigravity", home, nowhere); err == nil {
		t.Fatal("found where nothing is")
	}
	want := program(t, home, ".gemini/bin/agy", 0o755)
	if got, err := FindAgent("antigravity", home, nowhere); err != nil || got != want {
		t.Fatalf("Antigravity's own place: %q %v", got, err)
	}
	if AgentProgram("antigravity") != "agy" || AgentProgram("claude") != "claude" {
		t.Fatal("the programs are claude, codex and agy")
	}
}
