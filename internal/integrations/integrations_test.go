package integrations

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func parse(t *testing.T, files map[string][]byte, name string) map[string]any {
	t.Helper()
	raw, ok := files[name]
	if !ok {
		t.Fatalf("missing file %s; have %v", name, keys(files))
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("%s is not valid JSON: %v\n%s", name, err, raw)
	}
	return out
}

func keys(m map[string][]byte) (out []string) {
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestClaudePluginFiles(t *testing.T) {
	files := ClaudePlugin(Options{Bin: "/Users/a b/bin/aipm", Version: "1.2.3"})

	market := parse(t, files, ".claude-plugin/marketplace.json")
	plugins := market["plugins"].([]any)
	if market["name"] != MarketplaceName || len(plugins) != 1 || plugins[0].(map[string]any)["name"] != PluginName ||
		plugins[0].(map[string]any)["source"] != "./aipm" {
		t.Fatalf("marketplace: %v", market)
	}
	manifest := parse(t, files, "aipm/.claude-plugin/plugin.json")
	if manifest["name"] != PluginName || manifest["version"] != "1.2.3" || manifest["description"] == "" {
		t.Fatalf("plugin manifest: %v", manifest)
	}

	hooks := parse(t, files, "aipm/hooks/hooks.json")["hooks"].(map[string]any)
	for _, event := range []string{"SessionStart", "UserPromptSubmit", "PostToolBatch", "Stop", "Notification", "SessionEnd"} {
		groups, ok := hooks[event].([]any)
		if !ok || len(groups) == 0 {
			t.Fatalf("no hook for %s", event)
		}
		for _, h := range groups[0].(map[string]any)["hooks"].([]any) {
			hook := h.(map[string]any)
			cmd := hook["command"].(string)
			if hook["type"] != "command" || !strings.Contains(cmd, `'/Users/a b/bin/aipm' hook claude`) {
				t.Fatalf("%s hook must call the quoted binary: %v", event, hook)
			}
		}
	}
	stop := hooks["Stop"].([]any)[0].(map[string]any)["hooks"].([]any)
	if len(stop) != 2 {
		t.Fatalf("Stop needs the gate and the idle waiter, got %v", stop)
	}
	gate, waiter := stop[0].(map[string]any), stop[1].(map[string]any)
	if strings.Contains(gate["command"].(string), "--wait") || gate["asyncRewake"] != nil {
		t.Fatalf("the first Stop hook is the synchronous gate: %v", gate)
	}
	if !strings.HasSuffix(waiter["command"].(string), "--wait") || waiter["asyncRewake"] != true || waiter["timeout"].(float64) < 3600 {
		t.Fatalf("the idle waiter must be an asyncRewake hook with a long timeout: %v", waiter)
	}

	mcp := parse(t, files, "aipm/.mcp.json")["mcpServers"].(map[string]any)["aipm"].(map[string]any)
	if mcp["command"] != "/Users/a b/bin/aipm" || fmt.Sprint(mcp["args"]) != "[mcp --agent claude]" {
		t.Fatalf("mcp entry: %v", mcp)
	}
	skill := string(files["aipm/skills/aipm/SKILL.md"])
	if !strings.HasPrefix(skill, "---\nname: aipm\ndescription: ") || !strings.Contains(skill, "plan_submit") || !strings.Contains(skill, "aipm wait") {
		t.Fatalf("skill is missing its frontmatter or content:\n%.200s", skill)
	}
}

func TestCustomServerAddressIsPassedToHooksAndMCP(t *testing.T) {
	files := ClaudePlugin(Options{Bin: "/usr/local/bin/aipm", Version: "1", URL: "http://127.0.0.1:9999"})
	if !strings.Contains(string(files["aipm/hooks/hooks.json"]), "AIPM_URL='http://127.0.0.1:9999' '/usr/local/bin/aipm' hook claude") {
		t.Fatalf("hooks should carry the server address:\n%s", files["aipm/hooks/hooks.json"])
	}
	mcp := parse(t, files, "aipm/.mcp.json")["mcpServers"].(map[string]any)["aipm"].(map[string]any)
	if mcp["env"].(map[string]any)["AIPM_URL"] != "http://127.0.0.1:9999" {
		t.Fatalf("mcp entry should carry the server address: %v", mcp)
	}
}

func TestWriteReplacesTheDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "claude")
	os.MkdirAll(filepath.Join(dir, "aipm", "old"), 0o755)
	os.WriteFile(filepath.Join(dir, "aipm", "old", "stale.json"), []byte("{}"), 0o644)
	files := ClaudePlugin(Options{Bin: "/usr/local/bin/aipm", Version: "1"})
	if err := Write(dir, files); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(got) != string(content) {
			t.Fatalf("%s not written correctly: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "aipm", "old", "stale.json")); err == nil {
		t.Fatal("stale files from an earlier install should be removed")
	}
}

// The skill tells every agent, by default, what never goes on the board, and none of its own
// examples asks anyone to hand a secret over through it.
func TestTheSkillKeepsPrivateDataOffTheBoard(t *testing.T) {
	skill := string(ClaudePlugin(Options{Bin: "/usr/local/bin/aipm", Version: "1"})["aipm/skills/aipm/SKILL.md"])
	_, section, found := strings.Cut(skill, "\n## What never goes on the board\n")
	if !found {
		t.Fatal("the skill has no section on what never goes on the board")
	}
	section, _, _ = strings.Cut(section, "\n## ")
	for _, want := range []string{"Personal data", "Credentials", "health", "passwords", "where it is kept", "tell the human"} {
		if !strings.Contains(section, want) {
			t.Errorf("the section should mention %q:\n%s", want, section)
		}
	}
	if strings.Contains(skill, "Give me the staging key") {
		t.Error("an example asks the human to hand a key over through the board")
	}
}
