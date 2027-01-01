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
	for _, event := range []string{"SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolBatch", "Stop", "Notification", "SessionEnd"} {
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
	before := hooks["PreToolUse"].([]any)[0].(map[string]any)
	if before["matcher"] != "Bash" || before["hooks"].([]any)[0].(map[string]any)["timeout"].(float64) > 5 {
		t.Fatalf("only shell commands wait for AIPM, and not for long: %v", before)
	}
	if _, ok := hooks["Stop"].([]any)[0].(map[string]any)["matcher"]; ok {
		t.Fatal("a matcher where none belongs")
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

// Agents are told how to live with house rules, and to look who is on a server before they change it.
func TestTheSkillExplainsHouseRulesAndSharedServers(t *testing.T) {
	skill := string(ClaudePlugin(Options{Bin: "/usr/local/bin/aipm", Version: "1"})["aipm/skills/aipm/SKILL.md"])
	for title, wants := range map[string][]string{
		"House rules":                     {"`house_rules`", "`sync`", "commit", "Only the human changes them", "`decision_ask`"},
		"Servers that other projects use": {"`ground`", "restart", "never held back", "names of the servers"},
	} {
		_, section, found := strings.Cut(skill, "\n## "+title+"\n")
		if !found {
			t.Errorf("the skill has no section %q", title)
			continue
		}
		section, _, _ = strings.Cut(section, "\n## ")
		for _, want := range wants {
			if !strings.Contains(section, want) {
				t.Errorf("%s should mention %q:\n%s", title, want, section)
			}
		}
	}
	for _, command := range []string{"aipm rules ", "aipm rules sync", "aipm ground "} {
		if !strings.Contains(skill, "\n"+command) {
			t.Errorf("the skill does not name the command %q", command)
		}
	}
}

// cmd, Git's bash and PowerShell run the hooks on Windows, depending on the agent. What all three
// take was tried there: slashes, no quotes, and no variable in front.
func TestHookCommandsOnWindows(t *testing.T) {
	o := Options{Bin: `C:\Tools\aipm.exe`, Version: "1", URL: "http://100.64.0.7:7717", Windows: true}
	const want = "C:/Tools/aipm.exe hook antigravity --url http://100.64.0.7:7717"
	if got := o.command("hook antigravity"); got != want {
		t.Errorf("%s", got)
	}
	o.URL = ""
	if got := o.command("hook claude --wait"); got != "C:/Tools/aipm.exe hook claude --wait" {
		t.Errorf("without an address: %s", got)
	}
	if got := o.mcpServer("codex")["command"]; got != `C:\Tools\aipm.exe` {
		t.Errorf("a server is started without a shell: %v", got)
	}
}

// The skill says where to ask the human what, in one place, and nowhere tells an agent to put a
// choice on the todo list.
func TestTheSkillSaysWhereToAskTheHumanWhat(t *testing.T) {
	skill := string(Skill())
	for _, want := range []string{"## Where to ask the human what", "`decision_ask`", "only they can do", "asks nothing itself", "Decide:"} {
		if !strings.Contains(skill, want) {
			t.Errorf("the skill does not say %q", want)
		}
	}
	if strings.Contains(skill, "choose a day") {
		t.Error("the skill still gives a choice as an example of a todo")
	}
}

// The skill says the format that the server holds todos and questions to, with its numbers, a
// good and a bad example, and where long things go instead.
func TestTheSkillSaysTheFormat(t *testing.T) {
	skill := string(Skill())
	for _, want := range []string{"## The format for todos and questions", "refuses", "at most 140 characters", "at most 1,200 characters", "over 500 characters",
		"at most 200 characters", "at most 2,000 characters", "at most six options", "at most 60 characters", "at most three codes",
		"a file of the project", "from before the format", "What the human writes is never refused"} {
		if !strings.Contains(skill, want) {
			t.Errorf("the skill does not say %q", want)
		}
	}
}

// The skill says where a security problem of a third party goes, what a report holds, and that
// the list is not for agents to read.
func TestTheSkillSaysWhereSecurityFindingsGo(t *testing.T) {
	skill := string(Skill())
	for _, want := range []string{"## Security problems in things of third parties", "`security_report`", "`security_answer`", "a package, a service, a docker image",
		"critical", "info", "the versions of the stack", "Only the human reads", "you cannot read it back", "never the secret itself",
		"A weakness in the project's own code does not belong there", "at most 4,000 characters", `aipm security report`, `aipm security answer S3`} {
		if !strings.Contains(skill, want) {
			t.Errorf("the skill does not say %q", want)
		}
	}
}

// The skill says what to do when AIPM tells a session that its machine is behind.
func TestTheSkillSaysWhatToDoWhenTheMachineIsBehind(t *testing.T) {
	skill := string(Skill())
	for _, want := range []string{"## When the AIPM on this machine is behind", "When a newer version is out", "Tell the human", "Updating is the human's job",
		"Never update it by yourself", "do not offer to do it", "`version` tool", "`aipm version`"} {
		if !strings.Contains(skill, want) {
			t.Errorf("the skill does not say %q", want)
		}
	}
	// Getting the human's word for it is an offer to do it.
	for _, never := range []string{"without their word", "With their word"} {
		if strings.Contains(skill, never) {
			t.Errorf("the skill still says %q", never)
		}
	}
}

// The skill says what a todo for the human needs, and what to do when the human sends one back.
func TestTheSkillSaysThatATodoForTheHumanSaysWhy(t *testing.T) {
	skill := string(Skill())
	for _, want := range []string{"### A todo for the human says why", "`Why:`", "why this is theirs to do and not yours", "what waits on it", "40 to 500 characters", "2,000 characters",
		"will not remember this session", "is refused", "### When the human sends a todo back", "asks you to revise", "keeps its code", "Never add another todo for it",
		"  Why: the deploy to staging stops at the login", "an empty line"} {
		if !strings.Contains(skill, want) {
			t.Errorf("the skill does not say %q", want)
		}
	}
	// A command that the skill shows must not be one that is refused.
	for _, line := range strings.Split(skill, "\n") {
		if strings.Contains(line, "aipm todo add") && strings.Contains(line, "--for human") && !strings.Contains(line, "--why") {
			t.Errorf("the skill shows a todo for the human without a why, which is refused: %s", line)
		}
	}
}

// The skill says how a question is changed: under its code, never by a new one.
func TestTheSkillSaysHowAQuestionIsRevised(t *testing.T) {
	skill := string(Skill())
	for _, want := range []string{"### Revising a question", "`revise` set to `D4`", "`what_changed`", "Never close a question and ask a new one to change it", "aipm ask --revise D4"} {
		if !strings.Contains(skill, want) {
			t.Errorf("the skill does not say %q", want)
		}
	}
}

// The skill says what feedback is for, what one holds, that it is not about the project the
// agent works in, and how the human and the agent go on with it.
func TestTheSkillSaysWhatFeedbackIsFor(t *testing.T) {
	skill := string(Skill())
	for _, want := range []string{"## Feedback on the things you use", "`feedback_add`", "`feedback_list`", "`feedback_update`", "a skill, a tool, a package, a service, a server",
		"Not about the project you work in", "its plan and its todos", "on your own", "40 to 500 characters", "at most 20,000 characters", "markdown, as in a `.md` file",
		"`blocking`", "`improvement`", "only what your own project handed in", "A security problem goes to `security_report`", `aipm feedback add "title" --kind bug`, `aipm feedback reply F3`} {
		if !strings.Contains(skill, want) {
			t.Errorf("the skill does not say %q", want)
		}
	}
	// The table of moments names it, so that an agent meets it where it looks first.
	moments, _, _ := strings.Cut(skill, "## Where to ask the human what")
	if !strings.Contains(moments, "`feedback_add`") {
		t.Error("the table of what to do when does not name feedback_add")
	}
}
