package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/7c/aipm/internal/api/gen"
)

func rule(code, title, text string, changedIn int, to gen.RuleScopeTo, values ...string) gen.HouseRule {
	return gen.HouseRule{Code: code, Title: title, Text: text, ChangedIn: changedIn, Scope: gen.RuleScope{To: to, Values: &values}}
}

var twoRules = []gen.HouseRule{rule("R1", "Commit after every tested step", "Small ones.\nSay why.", 3, gen.Everyone), rule("R4", "Write in English", "", 7, gen.Everyone)}

// project makes a directory with these files and returns it.
func filesIn(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestTheBlockOfHouseRulesInAFile(t *testing.T) {
	block := rulesBlock(7, twoRules)
	for _, want := range []string{"## House rules", "- Commit after every tested step (R1): Small ones.\n  Say why.\n", "- Write in English (R4)\n", "R1@3,R4@7", "version=7"} {
		if !strings.Contains(block, want) {
			t.Errorf("%q is missing in:\n%s", want, block)
		}
	}
	before := "# My project\n\nMine.\n"
	text, err := withBlock(before, block)
	if err != nil || !strings.HasPrefix(text, before) || !strings.HasSuffix(text, block) {
		t.Fatalf("what was there stays, the block comes last: %v\n%s", err, text)
	}
	b, err := findBlock(text)
	if err != nil || b == nil || b.version != 7 || b.edited || strings.Join(b.rules, " ") != "R1@3 R4@7" {
		t.Fatalf("read back: %v %+v", err, b)
	}
	// Written again it is the same, wherever it stands now.
	moved := "# My project\n\n" + block + "\nMine.\n"
	if again, err := withBlock(moved, block); err != nil || again != moved {
		t.Fatalf("%v\n%s", err, again)
	}
	newer, err := withBlock(moved, rulesBlock(8, twoRules[:1]))
	if err != nil || strings.Contains(newer, "English") || !strings.HasPrefix(newer, "# My project\n\n<!--") || !strings.HasSuffix(newer, "-->\n\nMine.\n") {
		t.Fatalf("only the block changes: %v\n%s", err, newer)
	}
	if gone, err := withBlock(moved, ""); err != nil || gone != "# My project\n\nMine.\n" {
		t.Fatalf("taken out: %v\n%q", err, gone)
	}
	if gone, err := withBlock(text, ""); err != nil || gone != before {
		t.Fatalf("taken out at the end: %v\n%q", err, gone)
	}
	if none, err := withBlock(before, ""); err != nil || none != before {
		t.Fatalf("nothing to take out: %v\n%q", err, none)
	}
	// A new file, one without a line end, and one from Windows.
	if text, _ = withBlock("", block); text != block {
		t.Fatalf("a new file is the block: %q", text)
	}
	if text, _ = withBlock("Mine.", block); text != "Mine.\n\n"+block {
		t.Fatalf("no line end: %q", text)
	}
	if text, _ = withBlock("Mine.\r\nToo.\r\n", block); strings.Count(text, "\r\n") != strings.Count(text, "\n") {
		t.Fatalf("Windows line ends stay: %q", text)
	}
	if b, err = findBlock(text); err != nil || b == nil || b.edited || b.version != 7 {
		t.Fatalf("read with Windows line ends: %v %+v", err, b)
	}
}

func TestABlockThatWasEditedByHand(t *testing.T) {
	text := "Mine.\n\n" + rulesBlock(7, twoRules)
	b, err := findBlock(strings.Replace(text, "Small ones.", "Big ones.", 1))
	if err != nil || b == nil || !b.edited {
		t.Fatalf("%v %+v", err, b)
	}
	if b, err = findBlock(strings.Replace(text, "R4@7", "R4@9", 1)); err != nil || !b.edited {
		t.Fatalf("the marks were edited: %v %+v", err, b)
	}
	// A formatter that only moves white space changes nothing.
	reflowed := strings.Replace(strings.Replace(text, "\n  Say why.", " Say\n  why.", 1), "## House rules\n", "## House rules\n\n", 1)
	if b, err = findBlock(reflowed); err != nil || b.edited {
		t.Fatalf("only white space: %v %+v", err, b)
	}
}

// AIPM changes no file whose marks it cannot make out: it could remove what is not its own.
func TestBrokenMarksAreRefused(t *testing.T) {
	block := rulesBlock(7, twoRules)
	start, rest, _ := strings.Cut(block, "\n")
	end := strings.TrimSpace(block[strings.LastIndex(strings.TrimSpace(block), "\n"):])
	for name, text := range map[string]string{
		"no end": start + "\nMine.\n", "no start": "Mine.\n" + end + "\n", "two blocks": block + "\n" + block,
		"the end first": end + "\n" + start + "\n", "start in the block": start + "\n" + start + "\n" + rest,
	} {
		if b, err := findBlock(text); err == nil {
			t.Errorf("%s: read as %+v", name, b)
		}
		if got, err := withBlock(text, block); err == nil || got != text {
			t.Errorf("%s: changed: %v\n%s", name, err, got)
		}
	}
}

// The rules of a project are in its AGENTS.md, whatever else is there.
func TestWhichFileHoldsTheRules(t *testing.T) {
	dir := filesIn(t, map[string]string{"docs/agents.md": "# Mine\n", "README.md": "@AGENTS.md\n"})
	if file, name, err := rulesFileOf(dir); err != nil || name != "AGENTS.md" || file != filepath.Join(dir, "AGENTS.md") {
		t.Errorf("not there yet: %q %q %v", file, name, err)
	}
	// Where the home folder is a project, it may be a file that an agent reads in every folder.
	if _, _, err := rulesFileOf(dir, filepath.Join(dir, "AGENTS.md")); err == nil || !strings.Contains(err.Error(), "in every folder") {
		t.Errorf("the machine's: %v", err)
	}
	// A link: what changes, and is to be committed, is the file it leads to.
	if err := os.Symlink("docs/agents.md", filepath.Join(dir, "AGENTS.md")); err != nil {
		t.Skip("no links here")
	}
	if file, name, err := rulesFileOf(dir); err != nil || name != "docs/agents.md" || file != filepath.Join(dir, "AGENTS.md") {
		t.Errorf("a link: %q %q %v", file, name, err)
	}
	outside := filesIn(t, map[string]string{"shared.md": "# Ours\n"})
	other := t.TempDir()
	if err := os.Symlink(filepath.Join(outside, "shared.md"), filepath.Join(other, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := rulesFileOf(other); err == nil || !strings.Contains(err.Error(), "outside of the project") {
		t.Errorf("a link out of the project, where others may read it: %v", err)
	}
	if err := os.Remove(filepath.Join(outside, "shared.md")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := rulesFileOf(other); err == nil || !strings.Contains(err.Error(), "leads nowhere") {
		t.Errorf("a broken link: %v", err)
	}
}

// What a session that starts says of the files: which rules they have, and whether this agent
// reads them by itself.
func TestTheRulesFilesASessionReads(t *testing.T) {
	block := rulesBlock(7, twoRules)
	home := filesIn(t, map[string]string{".claude/rules/aipm.md": rulesBlock(6, twoRules[:1]), ".codex/AGENTS.md": "# Mine\n"})
	says := func(dir, agent string, env map[string]string) string {
		var out []string
		cwd := dir
		if env["CWD"] != "" {
			cwd = filepath.Join(dir, env["CWD"])
		}
		for _, f := range rulesFilesSeen(dir, cwd, agent, home, func(k string) string { return env[k] }) {
			line := f.Path + ":" + strings.Join(f.Rules, ",")
			if f.Version == 0 {
				line = f.Path + ":none"
			}
			if deref2(f.MachineWide) {
				line += " machine"
			}
			if deref2(f.Loaded) {
				line += " loaded"
			}
			out = append(out, line)
		}
		return strings.Join(out, "; ")
	}
	only := filesIn(t, map[string]string{"AGENTS.md": block})
	edited := filesIn(t, map[string]string{"AGENTS.md": strings.Replace(block, "Small", "Big", 1)})
	long := filesIn(t, map[string]string{"AGENTS.md": strings.Repeat("Mine and long.\n", 2300) + block})
	override := filesIn(t, map[string]string{"AGENTS.md": block, "AGENTS.override.md": "# Other\n"})
	broken := filesIn(t, map[string]string{"AGENTS.md": strings.Split(block, "\n")[0] + "\n"})
	const machine = "~/.claude/rules/aipm.md:R1@3 machine loaded"
	for _, c := range []struct{ name, dir, agent, want string }{
		// It does where a project has no instructions for Claude alone. AIPM does not look for
		// those: a rule told twice is better than one not heard.
		{"nobody knows whether Claude reads AGENTS.md here", only, "claude", "AGENTS.md:R1@3,R4@7; " + machine},
		{"Codex reads AGENTS.md", only, "codex", "AGENTS.md:R1@3,R4@7 loaded"},
		{"Antigravity reads AGENTS.md", only, "antigravity", "AGENTS.md:R1@3,R4@7 loaded"},
		{"edited by hand: a block is there, with nobody knows what in it", edited, "codex", "AGENTS.md: loaded"},
		{"behind what Codex reads", long, "codex", "AGENTS.md:R1@3,R4@7"},
		{"behind what Antigravity reads", long, "antigravity", "AGENTS.md:R1@3,R4@7"},
		{"Codex reads the override instead", override, "codex", "AGENTS.md:R1@3,R4@7"},
		{"broken marks", broken, "codex", "AGENTS.md:none loaded"},
		{"no file at all", t.TempDir(), "codex", ""},
	} {
		if got := says(c.dir, c.agent, nil); got != c.want {
			t.Errorf("%s:\n  %q\n  want %q", c.name, got, c.want)
		}
	}
	// Codex reads from the root of the repository down to where it works, and only there without
	// one. Where that is not the project's folder, the rules are told.
	below := map[string]string{"CWD": "web"}
	repository := filesIn(t, map[string]string{".git/HEAD": "", "AGENTS.md": block, "web/a.ts": ""})
	inner := filesIn(t, map[string]string{".git/HEAD": "", "AGENTS.md": block, "web/.git": "gitdir: elsewhere\n"})
	plain := filesIn(t, map[string]string{"AGENTS.md": block, "web/a.ts": ""})
	big := filesIn(t, map[string]string{".git/HEAD": "", "AGENTS.md": "# All\n", "shop/AGENTS.md": block})
	for _, c := range []struct {
		name, dir, agent string
		env              map[string]string
		loaded           bool
	}{
		{"below the root of the repository", repository, "codex", below, true},
		{"in a repository inside of it", inner, "codex", below, false},
		{"below a project that is no repository", plain, "codex", below, false},
		{"a project that is a folder of a repository", filepath.Join(big, "shop"), "codex", nil, false},
		{"with a limit of its own", only, "codex", map[string]string{"CODEX_HOME": filesIn(t, map[string]string{"config.toml": "project_doc_max_bytes = 0\n"})}, false},
		{"Antigravity below the project", repository, "antigravity", below, false},
	} {
		if got := says(c.dir, c.agent, c.env); got != "AGENTS.md:R1@3,R4@7"+map[bool]string{true: " loaded"}[c.loaded] {
			t.Errorf("%s: %q, loaded should be %v", c.name, got, c.loaded)
		}
	}
	// A file of the machine is not read as a whole either, or not everywhere.
	for agent, file := range map[string]map[string]string{
		"antigravity": {".gemini/GEMINI.md": strings.Repeat("Mine and long.\n", 2300) + block},
		"claude":      {".claude/rules/aipm.md": "---\npaths: src/**\n---\n" + block},
	} {
		home = filesIn(t, file)
		if got := says(t.TempDir(), agent, nil); !strings.HasSuffix(got, ":R1@3,R4@7 machine") {
			t.Errorf("%s: %q", agent, got)
		}
	}
	home = t.TempDir()
	// The folders of the agents can be elsewhere.
	other := filesIn(t, map[string]string{"AGENTS.md": block})
	if got := says(t.TempDir(), "codex", map[string]string{"CODEX_HOME": other}); got != other+"/AGENTS.md:R1@3,R4@7 machine loaded" {
		t.Errorf("CODEX_HOME: %q", got)
	}
	settings := filesIn(t, map[string]string{"rules/aipm.md": block})
	if got := says(t.TempDir(), "claude", map[string]string{"CLAUDE_CONFIG_DIR": settings}); got != settings+"/rules/aipm.md:R1@3,R4@7 machine loaded" {
		t.Errorf("CLAUDE_CONFIG_DIR: %q", got)
	}
}

func deref2(b *bool) bool { return b != nil && *b }
