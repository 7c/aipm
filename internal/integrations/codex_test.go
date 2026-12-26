package integrations

import (
	"encoding/json"
	"strings"
	"testing"
)

func codexHookCommands(t *testing.T, raw []byte) map[string][]string {
	t.Helper()
	var doc struct {
		Hooks map[string][]struct {
			Hooks []map[string]any `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("hooks file is not valid JSON: %v\n%s", err, raw)
	}
	out := map[string][]string{}
	for event, groups := range doc.Hooks {
		for _, g := range groups {
			for _, h := range g.Hooks {
				if h["asyncRewake"] != nil {
					t.Errorf("%s: Codex has no asyncRewake hooks", event)
				}
				out[event] = append(out[event], h["command"].(string))
			}
		}
	}
	return out
}

func TestCodexHooksAreAddedWithoutTouchingOthers(t *testing.T) {
	o := Options{Bin: "/opt/aipm/bin/aipm", Version: "1"}
	existing := []byte(`{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"python3 notify.py","timeout":30}]}],
		"PreToolUse":[{"matcher":"shell","hooks":[{"type":"command","command":"./guard.sh"}]}]}}`)

	merged, err := MergeCodexHooks(existing, o)
	if err != nil {
		t.Fatal(err)
	}
	got := codexHookCommands(t, merged)
	for _, event := range []string{"SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "Stop", "SessionEnd"} {
		found := false
		for _, cmd := range got[event] {
			if cmd == "'/opt/aipm/bin/aipm' hook codex" {
				found = true
			}
		}
		if !found {
			t.Errorf("%s should call the AIPM hook pipe: %v", event, got[event])
		}
	}
	if len(got["Stop"]) != 2 || got["Stop"][0] != "python3 notify.py" || len(got["PreToolUse"]) != 2 || got["PreToolUse"][0] != "./guard.sh" {
		t.Fatalf("existing hooks must be kept, and kept first: %v", got)
	}
	if !strings.Contains(string(merged), `"matcher": "Bash"`) {
		t.Fatalf("only shell commands go through the hook before a tool:\n%s", merged)
	}
	if !strings.Contains(string(merged), `"matcher": "shell"`) {
		t.Fatalf("fields of other hooks must survive:\n%s", merged)
	}

	// Installing again, also from another path, replaces our entries instead of adding more.
	again, err := MergeCodexHooks(merged, Options{Bin: "/usr/local/bin/aipm", Version: "2"})
	if err != nil {
		t.Fatal(err)
	}
	got = codexHookCommands(t, again)
	if len(got["Stop"]) != 2 || got["Stop"][1] != "'/usr/local/bin/aipm' hook codex" || len(got["SessionStart"]) != 1 {
		t.Fatalf("reinstall should be idempotent: %v", got)
	}

	// Removing leaves the file as it was.
	removed, err := RemoveCodexHooks(again)
	if err != nil {
		t.Fatal(err)
	}
	got = codexHookCommands(t, removed)
	if len(got) != 2 || len(got["Stop"]) != 1 || got["Stop"][0] != "python3 notify.py" {
		t.Fatalf("uninstall should remove only our hooks: %v", got)
	}

	if fresh, err := MergeCodexHooks(nil, o); err != nil || len(codexHookCommands(t, fresh)) != 6 {
		t.Fatalf("a missing hooks file should be created: %v", err)
	}
	if _, err := MergeCodexHooks([]byte("{not json"), o); err == nil {
		t.Fatal("a hooks file we cannot read must not be overwritten")
	}
}

func TestCodexToolsAreApprovedUpFrontAndSayWhichAgentTheyServe(t *testing.T) {
	merged, _ := MergeCodexConfig("", Options{Bin: "/opt/aipm/bin/aipm"})
	// Verified against Codex 0.170: without this, every tool call is refused under `codex exec`
	// and prompts in the terminal otherwise.
	for _, want := range []string{`default_tools_approval_mode = "approve"`, `args = ["mcp", "--agent", "codex"]`} {
		if !strings.Contains(merged, want) {
			t.Errorf("the Codex MCP entry should contain %q:\n%s", want, merged)
		}
	}
}

func TestCodexConfigGetsAMarkedMCPBlock(t *testing.T) {
	o := Options{Bin: "/opt/aipm/bin/aipm", Version: "1", URL: "http://127.0.0.1:9999"}
	existing := "model = \"gpt-5\"\n\n[mcp_servers.other]\ncommand = \"other\"\n"

	merged, note := MergeCodexConfig(existing, o)
	if note != "" {
		t.Fatalf("unexpected note: %s", note)
	}
	for _, want := range []string{existing, "[mcp_servers.aipm]", `command = "/opt/aipm/bin/aipm"`, `args = ["mcp", "--agent", "codex"]`, "tool_timeout_sec = 600",
		`AIPM_URL = "http://127.0.0.1:9999"`, "# >>> aipm", "# <<< aipm"} {
		if !strings.Contains(merged, want) {
			t.Errorf("merged config should contain %q:\n%s", want, merged)
		}
	}
	again, _ := MergeCodexConfig(merged, Options{Bin: "/usr/local/bin/aipm"})
	if strings.Count(again, "[mcp_servers.aipm]") != 1 || !strings.Contains(again, `command = "/usr/local/bin/aipm"`) || strings.Contains(again, "AIPM_URL") {
		t.Fatalf("reinstall should replace our block:\n%s", again)
	}
	if removed := RemoveCodexConfig(again); removed != existing {
		t.Fatalf("uninstall should restore the file:\n%q\nwant\n%q", removed, existing)
	}

	// A server entry the human wrote by hand is left alone.
	manual := "[mcp_servers.aipm]\ncommand = \"my-aipm\"\n"
	if kept, note := MergeCodexConfig(manual, o); kept != manual || note == "" {
		t.Fatalf("a hand-written entry must not be replaced: %q note=%q", kept, note)
	}
	if fresh, _ := MergeCodexConfig("", o); !strings.HasPrefix(fresh, "# >>> aipm") {
		t.Fatalf("an empty config gets just our block:\n%s", fresh)
	}
}

func TestSkillIsSharedWithCodex(t *testing.T) {
	if !strings.HasPrefix(string(Skill()), "---\nname: aipm\n") {
		t.Fatal("the skill needs its frontmatter")
	}
}

// Codex runs SessionEnd hooks for at most 3 seconds and warns about any longer timeout on
// every start ("clamping SessionEnd hook timeout to 3s"), seen live with Codex 0.169.
func TestCodexSessionEndHookStaysWithinCodexsLimit(t *testing.T) {
	merged, err := MergeCodexHooks(nil, Options{Bin: "/opt/aipm/bin/aipm", Version: "1"})
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Timeout float64 `json:"timeout"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(merged, &doc); err != nil {
		t.Fatal(err)
	}
	for event, groups := range doc.Hooks {
		got := groups[0].Hooks[0].Timeout
		want := 10.0
		if event == "SessionEnd" {
			want = 3
		}
		if event == "PreToolUse" {
			want = 5
		}
		if got != want {
			t.Errorf("%s timeout = %v, want %v", event, got, want)
		}
	}
}
