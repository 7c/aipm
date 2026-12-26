package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/7c/aipm/internal/api/gen"
)

// withRules is the project Shop with three house rules: for everyone, for Codex, for another stack.
func withRules(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t)
	f.run("", "project", "--name", "Shop", "--stack", "go")
	saveHouseRules(t, f, twoRules[0], rule("", "Use the task list", "", 0, gen.Agents, "codex"), rule("", "Run the type checker", "", 0, gen.Stacks, "react"))
	return f
}

func saveHouseRules(t *testing.T, f *fixture, rules ...gen.HouseRule) {
	t.Helper()
	ctx := context.Background()
	now, err := f.svc.GetRules(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	in := gen.HouseRulesSave{BaseVersion: now.Version}
	for _, r := range rules {
		input := gen.HouseRuleInput{Title: r.Title, Text: &r.Text, Scope: &r.Scope}
		for _, is := range now.Rules {
			if is.Title == r.Title {
				input.Code = &is.Code
			}
		}
		in.Rules = append(in.Rules, input)
	}
	if out, err := f.svc.SaveRules(ctx, in); err != nil || !out.Saved {
		t.Fatalf("%v %+v", err, out)
	}
}

func (f *fixture) keepRules(t *testing.T, kept gen.RulesKept) {
	t.Helper()
	if _, err := f.svc.PatchProjectRules(context.Background(), f.handle(), gen.ProjectRulesPatch{Kept: &kept}); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) read(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(f.dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func (f *fixture) write(t *testing.T, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.dir, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRulesShowsWhatHoldsHere(t *testing.T) {
	f := withRules(t)
	code, out, errOut := f.run("", "rules")
	if code != 0 || errOut != "" {
		t.Fatalf("%d %q", code, errOut)
	}
	for _, want := range []string{"HOUSE RULES", "version 1", "Commit after every tested step (R1)", "Small ones.", "Say why.", "Use the task list (R2)", "for Codex only",
		"NOT IN THIS PROJECT", "Run the type checker (R3)", "for react projects", "AIPM tells the agents"} {
		if !strings.Contains(out, want) {
			t.Errorf("%q is missing in:\n%s", want, out)
		}
	}
	var rules gen.ProjectRules
	if code, out, _ = f.run("", "rules", "--json"); code != 0 || json.Unmarshal([]byte(out), &rules) != nil || len(rules.Rules) != 3 {
		t.Fatalf("for machines: %d %s", code, out)
	}
	// Outside a project: all of them, and for whom.
	if code, out, _ = f.runIn(t.TempDir(), "", "rules"); code != 0 || !strings.Contains(out, "Run the type checker (R3)") || !strings.Contains(out, "for react projects") {
		t.Fatalf("%d %s", code, out)
	}
	if code, _, errOut = f.run("", "rules", "add", "Something"); code != 2 || !strings.Contains(errOut, "aipm rules") {
		t.Fatalf("agents write no rules: %d %q", code, errOut)
	}
}

func TestRulesBeforeThereAreAny(t *testing.T) {
	f := newFixture(t)
	f.run("", "project", "--name", "Shop")
	for _, args := range [][]string{{"rules"}, {"rules", "sync"}} {
		if code, out, errOut := f.run("", args...); code != 0 || !strings.Contains(out, "no house rules yet") {
			t.Errorf("%v: %d %q %q", args, code, out, errOut)
		}
	}
	if code, out, _ := f.run("", "status"); code != 0 || strings.Contains(out, "HOUSE RULES") {
		t.Errorf("%d %s", code, out)
	}
}

func TestStatusNamesTheHouseRules(t *testing.T) {
	f := withRules(t)
	code, out, _ := f.run("", "status")
	if code != 0 || !strings.Contains(out, "HOUSE RULES") || !strings.Contains(out, "Commit after every tested step (R1)") || !strings.Contains(out, "aipm rules") ||
		strings.Contains(out, "type checker") {
		t.Fatalf("%d %s", code, out)
	}
	text, _ := call(t, connectMCP(t, f, f.dir), "status", nil)
	if !strings.Contains(text, "house_rules") {
		t.Fatalf("the tool names the tool: %s", text)
	}
}

func TestRulesSyncWritesThemIntoTheRepository(t *testing.T) {
	f := withRules(t)
	// The human keeps them on the board: nothing is written.
	f.write(t, "AGENTS.md", "# Shop\n")
	if code, out, _ := f.run("", "rules", "sync"); code != 0 || !strings.Contains(out, "on the board") || f.read(t, "AGENTS.md") != "# Shop\n" {
		t.Fatalf("%d %s", code, out)
	}
	f.keepRules(t, gen.RulesKeptRepository)
	code, out, errOut := f.run("", "rules", "sync")
	if code != 0 || errOut != "" || !strings.Contains(out, "AGENTS.md") || !strings.Contains(out, "ommit") {
		t.Fatalf("%d %q %q", code, out, errOut)
	}
	text := f.read(t, "AGENTS.md")
	if !strings.HasPrefix(text, "# Shop\n\n<!-- aipm:rules version=1 rules=R1@1 ") || strings.Contains(text, "task list") {
		t.Fatalf("the rules of this project whoever works in it, behind what was there:\n%s", text)
	}
	standing := func() gen.RulesStanding {
		pr, err := f.svc.GetProjectRules(context.Background(), f.handle())
		if err != nil {
			t.Fatal(err)
		}
		return pr.Standing
	}
	if st := standing(); st.State != gen.RulesStandingStateCurrent || st.Version != 1 {
		t.Fatalf("the board knows at once: %+v", st)
	}
	if code, out, _ = f.run("", "rules", "sync"); code != 0 || !strings.Contains(out, "Nothing to change") || f.read(t, "AGENTS.md") != text {
		t.Fatalf("again: %d %s", code, out)
	}
	// The human changes the rules.
	saveHouseRules(t, f, twoRules[0], twoRules[1])
	if code, out, _ = f.run("", "rules", "sync"); code != 0 || !strings.Contains(out, "version 2") || !strings.Contains(f.read(t, "AGENTS.md"), "- Write in English (R4)") {
		t.Fatalf("%d %s\n%s", code, out, f.read(t, "AGENTS.md"))
	}
	// And back to the board only: the block goes.
	f.keepRules(t, gen.RulesKeptBoard)
	if code, out, _ = f.run("", "rules", "sync"); code != 0 || !strings.Contains(out, "taken out") || f.read(t, "AGENTS.md") != "# Shop\n" {
		t.Fatalf("%d %s\n%q", code, out, f.read(t, "AGENTS.md"))
	}
	if st := standing(); st.State != gen.RulesStandingStateCurrent {
		t.Fatalf("%+v", st)
	}
	// A file that held nothing else goes with it.
	f.keepRules(t, gen.RulesKeptRepository)
	f.write(t, "AGENTS.md", "")
	f.run("", "rules", "sync")
	f.keepRules(t, gen.RulesKeptBoard)
	if code, out, _ = f.run("", "rules", "sync"); code != 0 || !strings.Contains(out, "held nothing else") {
		t.Fatalf("%d %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(f.dir, "AGENTS.md")); err == nil {
		t.Fatal("AGENTS.md held nothing else")
	}
}

func TestRulesSyncSaysWhatItReplacedAndRefusesBrokenMarks(t *testing.T) {
	f := withRules(t)
	f.keepRules(t, gen.RulesKeptRepository)
	f.write(t, "AGENTS.md", "# Shop\n")
	f.run("", "rules", "sync")
	f.write(t, "AGENTS.md", strings.Replace(f.read(t, "AGENTS.md"), "- Commit", "- Never sleep\n- Commit", 1))
	code, out, _ := f.run("", "rules", "sync")
	if code != 0 || !strings.Contains(out, "changed by hand") || !strings.Contains(out, "- Never sleep") || strings.Contains(f.read(t, "AGENTS.md"), "Never sleep") {
		t.Fatalf("%d %s", code, out)
	}
	broken := strings.Replace(f.read(t, "AGENTS.md"), "<!-- /aipm:rules -->", "", 1)
	f.write(t, "AGENTS.md", broken)
	code, _, errOut := f.run("", "rules", "sync")
	if code != 1 || !strings.Contains(errOut, "AGENTS.md") || !strings.Contains(errOut, "do not belong together") || f.read(t, "AGENTS.md") != broken {
		t.Fatalf("no file is changed: %d %q", code, errOut)
	}
}

func TestRulesSyncOnlyInTheProjectItself(t *testing.T) {
	f := withRules(t)
	f.keepRules(t, gen.RulesKeptRepository)
	other := t.TempDir()
	if code, _, errOut := f.runIn(other, "", "rules", "sync", "--project", f.handle()); code != 1 || !strings.Contains(errOut, "not the project Shop") {
		t.Fatalf("%d %q", code, errOut)
	}
	if list, _ := os.ReadDir(other); len(list) != 0 {
		t.Fatalf("nothing is written elsewhere: %v", list)
	}
}

func TestTheHouseRulesTool(t *testing.T) {
	f := withRules(t)
	f.keepRules(t, gen.RulesKeptRepository)
	cs := connectMCP(t, f, f.dir)
	if text, isErr := call(t, cs, "house_rules", nil); isErr || !strings.Contains(text, "Commit after every tested step (R1)") {
		t.Fatalf("%v %s", isErr, text)
	}
	if text, isErr := call(t, cs, "house_rules", map[string]any{"action": "sync"}); isErr || !strings.Contains(text, "AGENTS.md") || !strings.Contains(f.read(t, "AGENTS.md"), "R1@1") {
		t.Fatalf("%v %s", isErr, text)
	}
	if text, isErr := call(t, cs, "house_rules", map[string]any{"action": "add"}); !isErr || !strings.Contains(text, "show or sync") {
		t.Fatalf("%v %s", isErr, text)
	}
}

// The rules for every folder of a machine, also where no project is.
func TestRulesInstallWritesTheMachinesFile(t *testing.T) {
	f := withRules(t)
	home := filesIn(t, map[string]string{".claude/settings.json": "{}", ".codex/AGENTS.md": "# Mine\n"})
	run := func(args ...string) (int, string, string) { return f.runWith(map[string]string{"HOME": home}, args...) }
	code, out, errOut := run("rules", "install")
	if code != 0 || !strings.Contains(out, "~/.claude/rules/aipm.md") || !strings.Contains(out, "~/.codex/AGENTS.md") || strings.Contains(out, "gemini") {
		t.Fatalf("each agent there is: %d %q %q", code, out, errOut)
	}
	claude, _ := readInstructions(filepath.Join(home, ".claude", "rules", "aipm.md"))
	codex, _ := readInstructions(filepath.Join(home, ".codex", "AGENTS.md"))
	if !strings.HasPrefix(claude, "<!-- aipm:rules version=1 rules=R1@1 ") || !strings.HasPrefix(codex, "# Mine\n\n") || !strings.Contains(codex, "rules=R1@1,R2@1 ") {
		t.Fatalf("those for everyone and for that agent:\n%s\n%s", claude, codex)
	}
	// A sync in any project brings them up to date.
	saveHouseRules(t, f, twoRules[0], twoRules[1])
	if code, out, _ = run("rules", "sync"); code != 0 || !strings.Contains(out, "~/.claude/rules/aipm.md") {
		t.Fatalf("%d %s", code, out)
	}
	if claude, _ = readInstructions(filepath.Join(home, ".claude", "rules", "aipm.md")); !strings.Contains(claude, "version=2") {
		t.Fatal(claude)
	}
	if code, out, _ = run("rules", "uninstall"); code != 0 || !strings.Contains(out, "~/.codex/AGENTS.md") {
		t.Fatalf("%d %s", code, out)
	}
	if claude, _ = readInstructions(filepath.Join(home, ".claude", "rules", "aipm.md")); claude != "" {
		t.Fatalf("a file of ours alone is gone: %q", claude)
	}
	if codex, _ = readInstructions(filepath.Join(home, ".codex", "AGENTS.md")); codex != "# Mine\n" {
		t.Fatalf("%q", codex)
	}
	if code, out, _ = run("rules", "uninstall", "claude"); code != 0 || !strings.Contains(out, "has no house rules") {
		t.Fatalf("%d %s", code, out)
	}
	if code, _, errOut = run("rules", "install", "antigravity"); code != 1 || !strings.Contains(errOut, "not found") {
		t.Fatalf("%d %q", code, errOut)
	}
	if code, _, errOut = run("rules", "install", "nobody"); code != 2 || !strings.Contains(errOut, "claude|codex|antigravity") {
		t.Fatalf("%d %q", code, errOut)
	}
}

// A session that starts is told the rules it does not have in a file it reads.
func TestTheHookReadsTheFilesAtTheStart(t *testing.T) {
	f := withRules(t)
	start := `{"hook_event_name":"SessionStart","session_id":"abc","cwd":"` + f.dir + `","source":"startup"}`
	if _, out, _ := f.run(start, "hook", "claude"); !strings.Contains(out, "Commit after every tested step (R1)") {
		t.Fatalf("on the board only, so AIPM says them: %s", out)
	}
	f.keepRules(t, gen.RulesKeptRepository)
	if _, out, _ := f.run(start, "hook", "claude"); !strings.Contains(out, "aipm rules sync") {
		t.Fatalf("they are to be in the repository: %s", out)
	}
	f.run("", "rules", "sync")
	if _, out, _ := f.run(start, "hook", "claude"); !strings.Contains(out, "(R1)") || strings.Contains(out, "aipm rules sync") {
		t.Fatalf("Claude may have instructions of its own here and not read AGENTS.md: %s", out)
	}
	if _, out, _ := f.run(strings.Replace(start, "abc", "cba", 1), "hook", "codex"); strings.Contains(out, "(R1)") || !strings.Contains(out, "(R2)") {
		t.Fatalf("Codex reads it, and is told only what is for Codex alone: %s", out)
	}
}

func TestRulesWithAnOlderServer(t *testing.T) {
	f := newFixture(t)
	f.run("", "project", "--name", "Shop")
	real := f.url
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/rules") {
			http.NotFound(w, r)
			return
		}
		http.Redirect(w, r, real+r.URL.String(), http.StatusTemporaryRedirect)
	}))
	defer old.Close()
	f.url = old.URL
	for _, args := range [][]string{{"rules"}, {"rules", "sync"}, {"rules", "install", "claude"}} {
		if code, _, errOut := f.run("", args...); code != 1 || !strings.Contains(errOut, "0.9.0") {
			t.Errorf("%v: %d %q", args, code, errOut)
		}
	}
	if code, out, errOut := f.run("", "status"); code != 0 || !strings.Contains(out, "Shop") || errOut != "" {
		t.Errorf("status goes on: %d %q", code, errOut)
	}
}

// link makes name a link to target, both in the project.
func (f *fixture) link(t *testing.T, target, name string) {
	t.Helper()
	if err := os.Symlink(target, filepath.Join(f.dir, name)); err != nil {
		t.Skip("no links here")
	}
}

// AGENTS.md may be a link: the file behind it is written, once, and that is the one to commit.
func TestRulesSyncWritesALinkedFileOnce(t *testing.T) {
	f := withRules(t)
	f.keepRules(t, gen.RulesKeptRepository)
	if err := os.Mkdir(filepath.Join(f.dir, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	const file = "docs/agents.md"
	f.write(t, file, "# Mine\n")
	f.link(t, file, "AGENTS.md")
	for i := 1; i <= 3; i++ {
		code, out, errOut := f.run("", "rules", "sync")
		if text := f.read(t, file); code != 0 || strings.Count(text, "<!-- aipm:rules") != 1 || !strings.HasPrefix(text, "# Mine\n") {
			t.Fatalf("sync %d: %d %q %q\n%s", i, code, out, errOut, text)
		}
		if said := strings.Contains(out, "Nothing to change"); said != (i > 1) {
			t.Fatalf("sync %d: %q", i, out)
		}
		if i == 1 && !strings.Contains(out, "Commit "+file+" with") {
			t.Fatalf("the file to commit is the real one: %q", out)
		}
	}
	saveHouseRules(t, f, twoRules[0], twoRules[1])
	if code, _, errOut := f.run("", "rules", "sync"); code != 0 || !strings.Contains(f.read(t, file), "version=2") {
		t.Fatalf("the next version: %d %q", code, errOut)
	}
	f.keepRules(t, gen.RulesKeptBoard)
	if code, _, errOut := f.run("", "rules", "sync"); code != 0 || f.read(t, file) != "# Mine\n" {
		t.Fatalf("out again: %d %q %q", code, errOut, f.read(t, file))
	}
}

// Two agents may read one file of the machine. It is written once, with the rules that are for
// both of them.
func TestRulesInstallIntoAFileThatTwoAgentsRead(t *testing.T) {
	f := withRules(t)
	home := filesIn(t, map[string]string{".gemini/GEMINI.md": "# Mine\n", ".codex/config.toml": ""})
	if err := os.Symlink("../.gemini/GEMINI.md", filepath.Join(home, ".codex", "AGENTS.md")); err != nil {
		t.Skip("no links here")
	}
	run := func(args ...string) (int, string, string) { return f.runWith(map[string]string{"HOME": home}, args...) }
	text := func() string { s, _ := readInstructions(filepath.Join(home, ".gemini", "GEMINI.md")); return s }
	code, out, errOut := run("rules", "install")
	if code != 0 || !strings.Contains(text(), "rules=R1@1 ") {
		t.Fatalf("the rule for Codex only is not for Antigravity: %d %q %q\n%s", code, out, errOut, text())
	}
	if !strings.Contains(out, "Codex and Antigravity read") || !strings.Contains(out, "Use the task list (R2)") {
		t.Fatalf("it says which rule is not in it, and why: %q", out)
	}
	for _, args := range [][]string{{"rules", "install"}, {"rules", "install", "codex"}, {"rules", "sync"}} {
		was := text()
		if code, _, errOut = run(args...); code != 0 || text() != was {
			t.Fatalf("%v changes nothing: %d %q\n%s", args, code, errOut, text())
		}
	}
	saveHouseRules(t, f, twoRules[0], twoRules[1])
	if code, _, errOut = run("rules", "sync"); code != 0 || !strings.Contains(text(), "version=2") {
		t.Fatalf("the next version: %d %q", code, errOut)
	}
	if code, _, errOut = run("rules", "uninstall"); code != 0 || text() != "# Mine\n" {
		t.Fatalf("out again: %d %q %q", code, errOut, text())
	}
}

// Where the home folder is a project, the machine's file is in it too and is not the
// project's: a sync leaves the rules there.
func TestRulesInAHomeFolderThatIsAProject(t *testing.T) {
	f := withRules(t)
	f.home = f.dir
	run := f.run
	if err := os.Mkdir(filepath.Join(f.dir, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := run("", "rules", "install", "claude"); code != 0 {
		t.Fatalf("%d %q", code, errOut)
	}
	start := `{"hook_event_name":"SessionStart","session_id":"abc","cwd":"` + f.dir + `","source":"startup"}`
	if _, out, _ := run(start, "hook", "claude"); strings.Contains(out, "rules sync") || strings.Contains(out, "(R1)") {
		t.Fatalf("nothing is to be taken out, and Claude Code reads them there: %s", out)
	}
	if code, _, errOut := run("", "rules", "sync"); code != 0 || !strings.Contains(f.read(t, ".claude/rules/aipm.md"), "R1@1") {
		t.Fatalf("the machine keeps its rules: %d %q", code, errOut)
	}
	f.keepRules(t, gen.RulesKeptRepository)
	if code, _, errOut := run("", "rules", "sync"); code != 0 || !strings.Contains(f.read(t, "AGENTS.md"), "R1@1") || !strings.Contains(f.read(t, ".claude/rules/aipm.md"), "R1@1") {
		t.Fatalf("the project has its own: %d %q", code, errOut)
	}
	// Codex with its settings there reads AGENTS.md in every folder. That cannot be the project's too.
	code, _, errOut := f.runWith(map[string]string{"HOME": f.dir, "CODEX_HOME": f.dir}, "rules", "sync")
	if code != 1 || !strings.Contains(errOut, "in every folder") {
		t.Fatalf("%d %q", code, errOut)
	}
}

// A file that held the rules and nothing else goes with them, unless somebody wrote into it since.
func TestAFileThatWasWrittenToIsNotDeleted(t *testing.T) {
	file := filepath.Join(t.TempDir(), "AGENTS.md")
	text := rulesBlock(1, twoRules)
	if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := planRules(file, "AGENTS.md", 0, nil)
	if err != nil || c.text != "" {
		t.Fatalf("%v %q", err, c.text)
	}
	if err := os.WriteFile(file, []byte(text+"Mine.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := c.write(); err == nil || !strings.Contains(err.Error(), "changed meanwhile") {
		t.Fatalf("it is not what was planned for: %v", err)
	}
	if now, _ := readInstructions(file); now != text+"Mine.\n" {
		t.Fatalf("%q", now)
	}
}

// A file that several projects share through links has no rules of one of them.
func TestRulesSyncLeavesAFileOutsideOfTheProject(t *testing.T) {
	f := withRules(t)
	shared := filepath.Join(filesIn(t, map[string]string{"agents.md": "# Ours\n" + rulesBlock(1, twoRules)}), "agents.md")
	was, _ := readInstructions(shared)
	f.link(t, shared, "AGENTS.md")
	if code, out, errOut := f.run("", "rules", "sync"); code != 0 || !strings.Contains(out, "on the board") || strings.Contains(out, "Commit") {
		t.Fatalf("on the board only: %d %q %q", code, out, errOut)
	}
	f.keepRules(t, gen.RulesKeptRepository)
	if code, _, errOut := f.run("", "rules", "sync"); code != 1 || !strings.Contains(errOut, "outside of the project") {
		t.Fatalf("%d %q", code, errOut)
	}
	if now, _ := readInstructions(shared); now != was {
		t.Fatalf("another project's rules may be in it: %q", now)
	}
}

// Of two files of the machine an agent prefers one. The block may be in the other, from before.
func TestRulesUninstallFindsTheBlockInTheOtherFile(t *testing.T) {
	f := withRules(t)
	home := filesIn(t, map[string]string{".codex/AGENTS.md": "# Mine\n"})
	run := func(args ...string) (int, string, string) { return f.runWith(map[string]string{"HOME": home}, args...) }
	text := func() string { s, _ := readInstructions(filepath.Join(home, ".codex", "AGENTS.md")); return s }
	if code, _, errOut := run("rules", "install", "codex"); code != 0 {
		t.Fatalf("%d %q", code, errOut)
	}
	if err := os.WriteFile(filepath.Join(home, ".codex", "AGENTS.override.md"), []byte("# Now this\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	saveHouseRules(t, f, twoRules[0], twoRules[1])
	if code, _, errOut := run("rules", "sync"); code != 0 || !strings.Contains(text(), "version=2") {
		t.Fatalf("%d %q %s", code, errOut, text())
	}
	if code, out, _ := run("rules", "uninstall"); code != 0 || !strings.Contains(out, "~/.codex/AGENTS.md") || text() != "# Mine\n" {
		t.Fatalf("%d %q %q", code, out, text())
	}
}

func TestRulesInstallWithSettingsNobodyFinds(t *testing.T) {
	f := withRules(t)
	for _, verb := range []string{"install", "uninstall"} {
		for _, agent := range []string{"claude", "codex"} {
			code, out, errOut := f.runWith(map[string]string{"CLAUDE_CONFIG_DIR": "settings", "CODEX_HOME": "."}, "rules", verb, agent)
			if code != 1 || !strings.Contains(errOut, "full path") {
				t.Errorf("%s %s: %d %q %q", verb, agent, code, out, errOut)
			}
		}
	}
}

// UTF-8 behind UTF-16 would make a file that nobody can read.
func TestRulesSyncLeavesAFileOfAnotherEncoding(t *testing.T) {
	f := withRules(t)
	f.keepRules(t, gen.RulesKeptRepository)
	const other = "\xff\xfe#\x00 \x00M\x00i\x00n\x00e\x00"
	f.write(t, "AGENTS.md", other)
	if code, _, errOut := f.run("", "rules", "sync"); code != 1 || !strings.Contains(errOut, "UTF-8") || f.read(t, "AGENTS.md") != other {
		t.Fatalf("%d %q %q", code, errOut, f.read(t, "AGENTS.md"))
	}
}
