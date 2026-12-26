package cli

import (
	"bytes"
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
	if err != nil || bytes.IndexByte(raw, 0) >= 0 { // UTF-16, or no text at all
		return "", false
	}
	return string(raw), true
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
// in every folder. An error says why the file is not the project's own: then it can have no rules
// that are for this project, and those in it are somebody else's.
func rulesFileOf(dir string, machine ...string) (file, name string, err error) {
	file = filepath.Join(dir, agentsFile)
	if slices.ContainsFunc(machine, func(other string) bool { return isSameFile(other, file) }) {
		return file, "", fmt.Errorf("the %s here is what an agent on this machine reads in every folder, so it cannot have the rules of this project only", agentsFile)
	}
	info, err := os.Lstat(file)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		return file, agentsFile, nil
	}
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return file, "", err
	}
	real, err := filepath.EvalSymlinks(file)
	if err != nil {
		return file, "", fmt.Errorf("the %s here is a link that leads nowhere", agentsFile)
	}
	rel, err := filepath.Rel(root, real)
	if err != nil || !filepath.IsLocal(rel) {
		return file, "", fmt.Errorf("the %s here is a link to a file outside of the project, where other projects may read it", agentsFile)
	}
	return file, filepath.ToSlash(rel), nil
}

// What agents read at most: a block behind it does not reach them.
const (
	codexReads       = 32 << 10 // of all its files together
	antigravityReads = 24000    // of one file
)

// machineRulesFiles are the files of instructions that an agent looks for in every folder. It
// reads the first; the others may have the rules from before that one was there.
func machineRulesFiles(agent, home string, getenv func(string) string) []string {
	or := func(v, other string) string {
		if v != "" {
			return v
		}
		return other
	}
	// The first of these with something in it, or that which every installation knows.
	first := func(usual, dir string, names ...string) []string {
		files := make([]string, len(names))
		for i, name := range names {
			files[i] = filepath.Join(dir, name)
		}
		read := slices.IndexFunc(files, func(file string) bool {
			text, ok := readInstructions(file)
			return ok && strings.TrimSpace(text) != ""
		})
		if read < 0 {
			read = slices.Index(names, usual)
		}
		files[0], files[read] = files[read], files[0]
		return files
	}
	switch agent {
	case "claude":
		// Claude Code reads every file in this folder, so the rules have one of their own.
		return []string{filepath.Join(or(getenv("CLAUDE_CONFIG_DIR"), filepath.Join(home, ".claude")), "rules", "aipm.md")}
	case "codex":
		return first("AGENTS.md", or(getenv("CODEX_HOME"), filepath.Join(home, ".codex")), "AGENTS.override.md", "AGENTS.md")
	case "antigravity":
		return first("GEMINI.md", filepath.Join(home, ".gemini"), "GEMINI.md", "AGENTS.md")
	}
	return nil
}

// machineRulesFile is the one that the agent reads.
func machineRulesFile(agent, home string, getenv func(string) string) string {
	if files := machineRulesFiles(agent, home, getenv); len(files) > 0 {
		return files[0]
	}
	return ""
}

// machineFile is a file that agents read in every folder, with all who read it: one may be a link
// to that of another.
type machineFile struct {
	file    string
	readers []string
}

// machineFilesOf are the files that these agents read in every folder, each once, and behind them
// those that they do not read now and that have the rules from before.
func machineFilesOf(agents []string, home string, getenv func(string) string) []machineFile {
	var out []machineFile
	add := func(file string, reads func(agent string) bool) {
		if !filepath.IsAbs(file) || slices.ContainsFunc(out, func(m machineFile) bool { return isSameFile(m.file, file) }) {
			return
		}
		m := machineFile{file: file}
		for _, agent := range theAgents {
			if reads(agent) {
				m.readers = append(m.readers, agent)
			}
		}
		out = append(out, m)
	}
	for _, agent := range agents {
		file := machineRulesFile(agent, home, getenv)
		add(file, func(other string) bool { return isSameFile(file, machineRulesFile(other, home, getenv)) })
	}
	for _, agent := range agents {
		for _, file := range machineRulesFiles(agent, home, getenv) {
			text, _ := readInstructions(file)
			if b, err := findBlock(text); err == nil && b != nil {
				add(file, func(other string) bool { return other == agent })
			}
		}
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
// and its machine: which rules they have, and whether this agent reads them by itself when it
// starts in cwd. Where that is not certain it is a no: a rule that is told twice is better than
// one that is not heard.
func rulesFilesSeen(dir, cwd, agent, home string, getenv func(string) string) []gen.RulesFile {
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
	file, name, notOurs := rulesFileOf(dir, machinePaths(home, getenv)...)
	if text, ok := readInstructions(file); ok && notOurs == nil {
		f, end := seen(text)
		f.Path = name
		loaded := false
		switch agent {
		case "codex":
			// It reads from the root of the repository down to where it works, until its limit.
			// Without a repository it reads only where it works.
			_, err := os.Stat(filepath.Join(dir, "AGENTS.override.md"))
			settings, _ := readInstructions(filepath.Join(filepath.Dir(machine), "config.toml"))
			loaded = err != nil && isSameFile(FindRoot(cwd), dir) && size+end <= codexReads && !strings.Contains(settings, "project_doc") && !strings.Contains(settings, "project_root")
		case "antigravity":
			loaded = isSameFile(cwd, dir) && end <= antigravityReads
		}
		// Claude Code reads it only where a project has no instructions for Claude alone. AIPM does
		// not look for those.
		f.Loaded = &loaded
		out = append(out, f)
	}
	if f, end := seen(machineText); end > 0 {
		loaded := true
		switch agent {
		case "claude":
			loaded = !strings.HasPrefix(machineText, "---") // such a head can say for which files it is
		case "antigravity":
			loaded = end <= antigravityReads
		}
		f.Path, f.MachineWide, f.Loaded = homely(machine, home), ptr(true), &loaded
		out = append(out, f)
	}
	return out
}
