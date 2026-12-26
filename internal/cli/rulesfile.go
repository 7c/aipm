package cli

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/core"
)

// The house rules in a file of instructions, such as AGENTS.md: one block between two marks.
// AIPM writes and replaces the block and touches nothing else in the file. The first mark says
// which rules it holds and a check of its words, so that a block edited by hand is noticed. Agents
// do not see the marks: they are HTML comments.

var (
	rulesStartRe = regexp.MustCompile(`(?m)^[ \t]*<!--[ \t]*aipm:rules\b([^\n]*?)-->[ \t\r]*$`)
	rulesEndRe   = regexp.MustCompile(`(?m)^[ \t]*<!--[ \t]*/aipm:rules[ \t]*-->[ \t\r]*$`)
)

const rulesIntro = "What the human wants every agent to do, in their words. Where one of them disagrees with a project's own instructions, " +
	"go by the project's and ask the human which one holds."

// rulesInFile is the block of a file.
type rulesInFile struct {
	start, end int // where it is in the text, the line end included
	version    int
	rules      []string // stamps such as R3@7
	edited     bool     // its words or marks are not as AIPM wrote them
	body       string
}

// rulesBlock is the block for these rules, with the marks around it.
func rulesBlock(version int, rules []gen.HouseRule) string {
	stamps := make([]string, len(rules))
	for i, r := range rules {
		stamps[i] = core.Stamp(r)
	}
	list := strings.Join(stamps, ",")
	body := "<!-- Written by `aipm rules sync`. The human changes these rules in AIPM: a change made here is lost. -->\n" +
		"## House rules\n\n" + rulesIntro + "\n\n" + core.RuleList(rules) + "\n"
	return fmt.Sprintf("<!-- aipm:rules version=%d rules=%s check=%s -->\n%s<!-- /aipm:rules -->\n", version, list, rulesCheck(strconv.Itoa(version), list, body), body)
}

// rulesCheck is a short sum of a block without its white space, which formatters move about.
func rulesCheck(version, stamps, body string) string {
	words := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, version+"|"+stamps+"|"+body)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(words)))[:12]
}

// findBlock finds the block in a text; nil when there is none. Marks that do not belong together
// are an error: what is AIPM's and what is not cannot be told then.
func findBlock(text string) (*rulesInFile, error) {
	starts, ends := rulesStartRe.FindAllStringSubmatchIndex(text, -1), rulesEndRe.FindAllStringIndex(text, -1)
	if len(starts) == 0 && len(ends) == 0 {
		return nil, nil
	}
	if len(starts) != 1 || len(ends) != 1 || ends[0][0] < starts[0][1] {
		return nil, errors.New("the marks of the house rules (<!-- aipm:rules … --> and <!-- /aipm:rules -->) do not belong together: one of them is missing or there twice. Put that right by hand first")
	}
	b := &rulesInFile{start: starts[0][0], end: ends[0][1]}
	if b.end < len(text) {
		b.end++ // the line end
	}
	b.body = strings.TrimPrefix(text[starts[0][1]:ends[0][0]], "\n")
	said := map[string]string{}
	for _, part := range strings.Fields(text[starts[0][2]:starts[0][3]]) {
		if key, value, ok := strings.Cut(part, "="); ok {
			said[key] = value
		}
	}
	b.version, _ = strconv.Atoi(said["version"])
	if said["rules"] != "" {
		b.rules = strings.Split(said["rules"], ",")
	}
	b.edited = b.version < 1 || said["check"] != rulesCheck(said["version"], said["rules"], b.body)
	return b, nil
}

// withBlock is the text with this block in the place of the one it has, or at its end; an empty
// block takes it out.
func withBlock(text, block string) (string, error) {
	has, err := findBlock(text)
	if err != nil {
		return text, err
	}
	if strings.Contains(text, "\r\n") {
		block = strings.ReplaceAll(block, "\n", "\r\n")
	}
	switch {
	case has == nil && block == "":
		return text, nil
	case has == nil && strings.TrimSpace(text) == "":
		return block, nil
	case has == nil:
		end := "\n"
		if strings.Contains(text, "\r\n") {
			end = "\r\n"
		}
		if !strings.HasSuffix(text, "\n") {
			text += end
		}
		return text + end + block, nil
	case block != "":
		return text[:has.start] + block + text[has.end:], nil
	}
	before, after := text[:has.start], text[has.end:]
	// The empty line that came with the block goes with it.
	for _, end := range []string{"\r\n", "\n"} {
		if !strings.HasSuffix(before, "\n"+end) {
			continue
		}
		if rest, ok := strings.CutPrefix(after, end); ok {
			after = rest
		} else if after == "" {
			before = strings.TrimSuffix(before, end)
		}
		break
	}
	return before + after, nil
}

const maxInstructions = 1 << 20

// readInstructions reads a file of instructions; ok is false when there is none that can be read.
func readInstructions(file string) (string, bool) {
	info, err := os.Stat(file)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxInstructions {
		return "", false
	}
	raw, err := os.ReadFile(file)
	return string(raw), err == nil
}

// isSameFile says whether two paths are one file.
func isSameFile(a, b string) bool {
	if a == b {
		return true
	}
	x, errX := os.Stat(a)
	y, errY := os.Stat(b)
	return errX == nil && errY == nil && os.SameFile(x, y)
}

// agentsFile is where a project has its instructions for agents, and the rules when they are kept
// in the repository. All agents know the name.
const agentsFile = "AGENTS.md"

// rulesFileOf is that file, and how to call it to a person who is to commit it: where it is a link
// to another file of the project, by the name of that one. machine are the files that agents read
// in every folder. With the home folder as a project it may be one of those: it is not the
// project's then, and has no name.
func rulesFileOf(dir string, machine ...string) (file, name string) {
	file = filepath.Join(dir, agentsFile)
	if slices.ContainsFunc(machine, func(other string) bool { return isSameFile(other, file) }) {
		return file, ""
	}
	root, errRoot := filepath.EvalSymlinks(dir)
	real, errReal := filepath.EvalSymlinks(file)
	if errRoot == nil && errReal == nil {
		if rel, err := filepath.Rel(root, real); err == nil && filepath.IsLocal(rel) {
			return file, filepath.ToSlash(rel)
		}
	}
	return file, agentsFile
}

// What agents read at most: a block behind it does not reach them.
const (
	codexReads       = 32 << 10 // of all its files together
	antigravityReads = 24000    // of one file
)

// machineRulesFile is the file of instructions that an agent reads in every folder.
func machineRulesFile(agent, home string, getenv func(string) string) string {
	first := func(dir string, names ...string) string {
		for _, name := range names {
			if text, ok := readInstructions(filepath.Join(dir, name)); ok && strings.TrimSpace(text) != "" {
				return filepath.Join(dir, name)
			}
		}
		return ""
	}
	or := func(v, other string) string {
		if v != "" {
			return v
		}
		return other
	}
	switch agent {
	case "claude":
		// Claude Code reads every file in this folder, so the rules have one of their own.
		return filepath.Join(or(getenv("CLAUDE_CONFIG_DIR"), filepath.Join(home, ".claude")), "rules", "aipm.md")
	case "codex":
		dir := or(getenv("CODEX_HOME"), filepath.Join(home, ".codex"))
		return or(first(dir, "AGENTS.override.md", "AGENTS.md"), filepath.Join(dir, "AGENTS.md"))
	case "antigravity":
		dir := filepath.Join(home, ".gemini")
		return or(first(dir, "GEMINI.md", "AGENTS.md"), filepath.Join(dir, "GEMINI.md"))
	}
	return ""
}

// machineFile is a file that agents read in every folder, with all who read it: one may be a link
// to that of another.
type machineFile struct {
	file    string
	readers []string
}

// machineFilesOf are the files that these agents read in every folder, each once.
func machineFilesOf(agents []string, home string, getenv func(string) string) []machineFile {
	var out []machineFile
	for _, agent := range agents {
		file := machineRulesFile(agent, home, getenv)
		if !filepath.IsAbs(file) || slices.ContainsFunc(out, func(m machineFile) bool { return isSameFile(m.file, file) }) {
			continue
		}
		m := machineFile{file: file}
		for _, other := range theAgents {
			if isSameFile(file, machineRulesFile(other, home, getenv)) {
				m.readers = append(m.readers, other)
			}
		}
		out = append(out, m)
	}
	return out
}

// machinePaths are the paths of all files that agents read in every folder.
func machinePaths(home string, getenv func(string) string) []string {
	var out []string
	for _, m := range machineFilesOf(theAgents, home, getenv) {
		out = append(out, m.file)
	}
	return out
}

// homely writes a path under the home directory with ~.
func homely(file, home string) string {
	if rest, ok := strings.CutPrefix(file, home+string(filepath.Separator)); ok && home != "" {
		return "~/" + filepath.ToSlash(rest)
	}
	return file
}

// rulesFilesSeen is what a session that starts says of the files of instructions of its project
// and its machine: which rules they have, and whether this agent reads them by itself.
func rulesFilesSeen(dir, agent, home string, getenv func(string) string) []gen.RulesFile {
	out := []gen.RulesFile{}
	machine, size := machineRulesFile(agent, home, getenv), 0
	machineText, ok := readInstructions(machine)
	if ok {
		size = len(machineText)
	}
	seen := func(text string) (gen.RulesFile, int) {
		f, end := gen.RulesFile{Rules: []string{}}, 0
		if b, err := findBlock(text); err == nil && b != nil {
			// A block that somebody edited is there, but what is in it nobody knows.
			end, f.Version = b.end, max(b.version, 1)
			if !b.edited {
				f.Rules = append(f.Rules, b.rules...)
			}
		}
		return f, end
	}
	file, name := rulesFileOf(dir, machinePaths(home, getenv)...)
	if text, ok := readInstructions(file); ok && name != "" {
		f, end := seen(text)
		f.Path = name
		loaded := false
		switch agent {
		case "codex":
			_, err := os.Stat(filepath.Join(dir, "AGENTS.override.md"))
			loaded = err != nil && size+end <= codexReads
		case "antigravity":
			loaded = end <= antigravityReads
		}
		// Claude Code reads it only where a project has no instructions for Claude alone. AIPM does
		// not look for those: a rule that is told twice is better than one that is not heard.
		f.Loaded = &loaded
		out = append(out, f)
	}
	if f, end := seen(machineText); end > 0 {
		f.Path, f.MachineWide, f.Loaded = homely(machine, home), ptr(true), ptr(true)
		out = append(out, f)
	}
	return out
}
