package cli

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/core"
)

// TODO.md is the main copy of a project's todo list: agents and people keep it like any other
// file of the project, and `aipm todo sync` mirrors it on the board. This file reads that
// format and writes the few things into it that AIPM adds.

// todoFileShape shows what AIPM reads in a TODO.md.
const todoFileShape = `# TODO

## For the human

- [ ] Put the staging key in .env
  Why: the deploy to staging stops at the login, and only you have the key.

## For agents

- [ ] Make CI faster (due 2026-12-20)
  It takes 20 minutes. Indented lines are notes.
  - file=ci.yml
- [ ] Update the dependencies (every week)
- [x] Write the guide
`

const (
	maxTodoFile  = 1 << 20
	maxTitle     = 200 // what the server takes
	wrappedAfter = 60  // a title this long goes on below when the next line starts in the middle of a sentence
)

// todoEntry is one todo as a TODO.md says it.
type todoEntry struct {
	line, last, end int // its first line, the line its title ends on, and the line after its notes; from 0
	section         int // the line of the heading above it, or -1
	done            bool
	notNeeded       bool // "not needed" in its brackets: closed as not needed any more
	title, code     string
	owner           string // empty: the file does not say
	heading         string // who the headings above it are for
	every           *gen.TodoRecurrence
	due             string // YYYY-MM-DD
	notes           string
	meta            map[string]string
}

type todoDoc struct {
	mark    string // what some editors put before the text to say it is UTF-8
	lines   []string
	entries []todoEntry
	owners  map[int]string // headings that say who the todos below are for, by their line
	open    int            // the line, from 1, of a code block or comment that is never closed
}

var (
	boxRe       = regexp.MustCompile(`^(\s*)(?:[-*+]|\d{1,9}[.)])\s+\[([ xX])\]\s+(\S.*)$`)
	headingRe   = regexp.MustCompile(`^ {0,3}(#{1,6})\s+(.*?)[\s#]*$`)
	bulletRe    = regexp.MustCompile(`^\s*(?:[-*+]|\d{1,9}[.)])\s`)
	metaLineRe  = regexp.MustCompile(`^\s*[-*+]\s+([A-Za-z0-9_.-]{1,40})=(.*)$`)
	likeMetaRe  = regexp.MustCompile(`^(\s*[-*+]\s+[A-Za-z0-9_.-]{1,40})(\\*=)`) // a note that looks like metadata is written with \=
	meantNoteRe = regexp.MustCompile(`^(\s*[-*+]\s+[A-Za-z0-9_.-]{1,40})\\(\\*=)`)
	fieldsRe    = regexp.MustCompile(`^(.*?)\s*\(([^()]*)\)$`)
	codeRe      = regexp.MustCompile(`^[Tt][1-9][0-9]{0,5}$`)
	codeFirstRe = regexp.MustCompile(`^(?:\*\*([Tt][1-9][0-9]{0,5}):?\*\*:?|\[([Tt][1-9][0-9]{0,5})\]:?|([Tt][1-9][0-9]{0,5})(?::|\s+[–—-]))\s+(\S.*)$`)
	dueRe       = regexp.MustCompile(`^due (\d{4}-\d{2}-\d{2})$`)
	boldRe      = regexp.MustCompile(`\*\*([^\s*](?:[^*]*[^\s*])?)\*\*`)
)

// plainTitle is a title without the stars that only make it bold; what is in `code` stays.
func plainTitle(s string) string {
	parts := strings.Split(s, "`")
	for i := range parts {
		if i%2 == 0 {
			parts[i] = boldRe.ReplaceAllString(parts[i], "$1")
		}
	}
	return strings.Join(strings.Fields(strings.Join(parts, "`")), " ")
}

// ownerWords are the names a heading can have to say who the todos below it are for.
var ownerWords = map[string]string{
	"human": "human", "humans": "human", "me": "human", "you": "human", "user": "human", "owner": "human",
	"ai": "ai", "agent": "ai", "agents": "ai", "ai agents": "ai", "claude": "ai", "codex": "ai", "assistant": "ai",
	"system": "system", "automation": "system",
}

// headingOwner reads who a heading says its todos are for: "For the human", "Agents (AI)".
func headingOwner(text string) string {
	text, _, _ = strings.Cut(plainTitle(text), "(")
	words := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) })
	for _, skip := range []string{"todos", "todo", "for", "the"} {
		if len(words) > 1 && words[0] == skip {
			words = words[1:]
		}
	}
	return ownerWords[strings.Join(words, " ")]
}

func indentOf(line string) int {
	n := 0
	for _, r := range line {
		switch r {
		case ' ':
			n++
		case '\t':
			n += 4 - n%4
		default:
			return n
		}
	}
	return n
}

func blank(line string) bool { return strings.TrimSpace(line) == "" }

// fence is the mark a code block starts with on this line, if one does.
func fence(line string) string {
	line = strings.TrimSpace(line)
	for _, mark := range []string{"```", "~~~"} {
		if rest, ok := strings.CutPrefix(line, mark); ok && !strings.Contains(rest, "`") { // else it is code within a line
			return mark
		}
	}
	return ""
}

// parseTodoFile reads the todos of a TODO.md: every line with a box. Other text is left alone.
func parseTodoFile(raw []byte) (*todoDoc, error) {
	doc := &todoDoc{owners: map[int]string{}}
	text, marked := strings.CutPrefix(string(raw), byteOrderMark)
	if marked {
		doc.mark = byteOrderMark
	}
	doc.lines = strings.Split(text, "\n")
	owner, ownerLevel, section := "", 0, -1
	byCode := map[string]int{}
	for i := 0; i < len(doc.lines); i++ {
		line := strings.TrimRight(doc.lines[i], " \t\r")
		if mark := fence(line); mark != "" {
			at := i + 1
			for i++; i < len(doc.lines) && fence(doc.lines[i]) != mark; i++ {
			}
			if i == len(doc.lines) {
				doc.open = at
			}
			continue
		}
		if strings.HasPrefix(strings.TrimSpace(line), "<!--") {
			at := i + 1
			for ; i < len(doc.lines) && !strings.Contains(doc.lines[i], "-->"); i++ {
			}
			if i == len(doc.lines) {
				doc.open = at
			}
			continue
		}
		if m := headingRe.FindStringSubmatch(line); m != nil {
			section = i
			if who := headingOwner(m[2]); who != "" {
				owner, ownerLevel = who, len(m[1])
				doc.owners[i] = who
			} else if len(m[1]) <= ownerLevel {
				owner, ownerLevel = "", 0
			}
			continue
		}
		m := boxRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		e := todoEntry{line: i, section: section, done: m[2] != " ", owner: owner, heading: owner, end: doc.blockEnd(i)}
		if err := doc.readTitle(&e, m[3]); err != nil {
			return nil, err
		}
		doc.readNotes(&e)
		if e.code != "" {
			if at, twice := byCode[e.code]; twice {
				return nil, fmt.Errorf("lines %d and %d are both %s: give one of them another todo's code, or take its code away to make it a todo of its own", at+1, i+1, e.code)
			}
			byCode[e.code] = i
		}
		doc.entries = append(doc.entries, e)
		i = e.end - 1
	}
	return doc, nil
}

// blockEnd is the line after everything that belongs to the todo on line i: what is indented
// further than its box, with the blank lines between.
func (d *todoDoc) blockEnd(i int) int {
	own, end := indentOf(d.lines[i]), i+1
	for j := i + 1; j < len(d.lines); j++ {
		if blank(d.lines[j]) {
			continue
		}
		if indentOf(d.lines[j]) <= own {
			break
		}
		end = j + 1
	}
	return end
}

// readTitle reads the title of a todo with what stands in brackets at its end. A title may
// go on over the next lines.
func (d *todoDoc) readTitle(e *todoEntry, text string) error {
	e.last = e.line
	found, err := e.takeFields(text)
	if err != nil {
		return fmt.Errorf("line %d: %w", e.line+1, err)
	}
	// The next line belongs to the title when this one is long and the next one starts in the
	// middle of a sentence or with the brackets; else it is the first of the notes.
	// A line that says why is the first of the notes, in small letters too.
	goesOn := func(line, next string) bool {
		return len(line) >= wrappedAfter && !strings.ContainsAny(line[len(line)-1:], ".!?:;)") && !core.SaysWhy(next) &&
			(strings.HasPrefix(next, "(") || strings.IndexFunc(next, unicode.IsLower) == 0)
	}
	joined := text
	for j := e.line + 1; !found && j < e.end; j++ {
		above, next := strings.TrimSpace(d.lines[j-1]), strings.TrimSpace(d.lines[j])
		if !goesOn(above, next) || len(joined)+len(next) > maxTitle+40 {
			break
		}
		joined += " " + next
		whole := *e
		if found, err = whole.takeFields(joined); err != nil {
			return fmt.Errorf("line %d: %w", j+1, err)
		}
		whole.last = j
		*e = whole
	}
	switch {
	case e.title == "":
		return fmt.Errorf("line %d: this todo has no title", e.line+1)
	case len(e.title) > maxTitle:
		return fmt.Errorf("line %d: the title is too long (at most %d characters); put the rest on an indented line below it", e.line+1, maxTitle)
	}
	return nil
}

// takeFields reads the text of a todo: its title, and at the end in brackets its code, how
// often it comes back, when it is due and who it is for, such as (T5, every week). Brackets
// with anything else in them belong to the title.
func (e *todoEntry) takeFields(text string) (bool, error) {
	text = strings.TrimSpace(text)
	e.title = plainTitle(text)
	found, err := e.takeBrackets(text)
	if err != nil || e.code != "" {
		return found, err // a code at the end: whatever stands in front is the title
	}
	if m := codeFirstRe.FindStringSubmatch(text); m != nil {
		e.code, e.title = strings.ToUpper(m[1]+m[2]+m[3]), plainTitle(m[4])
		if _, err := e.takeBrackets(m[4]); err != nil {
			return false, err
		}
	}
	return found, nil
}

func (e *todoEntry) takeBrackets(text string) (bool, error) {
	m := fieldsRe.FindStringSubmatch(strings.TrimSpace(text))
	if m == nil {
		return false, nil
	}
	got := *e
	parts := strings.FieldsFunc(m[2], func(r rune) bool { return r == ',' || r == ';' || r == '·' })
	coded := len(parts) > 0 && codeRe.MatchString(strings.TrimSpace(parts[0]))
	for i, part := range parts {
		part = strings.Join(strings.Fields(part), " ")
		lower := strings.ToLower(part)
		due := dueRe.FindStringSubmatch(lower)
		every := rhythm(lower)
		switch {
		case i == 0 && coded:
			got.code = strings.ToUpper(part)
		case every != nil:
			got.every = every
		case due != nil:
			if _, err := parseDue(due[1]); err != nil {
				return false, err
			}
			got.due = due[1]
		case lower == "not needed":
			got.notNeeded = true
		case coded && strings.HasPrefix(lower, "for "):
			got.owner = strings.TrimPrefix(lower, "for ")
		case coded:
			return false, fmt.Errorf("%q in (%s) is not understood; write it like (%s, every week), (%s, due 2026-12-20), (%s, for bob) or (%s, not needed)", part, m[2], got.code, got.code, got.code, got.code)
		default:
			return false, nil // brackets that are part of the title
		}
	}
	if len(parts) == 0 {
		return false, nil
	}
	got.title = plainTitle(m[1])
	*e = got
	return true, nil
}

// rhythm reads how often a chore comes back: "every week", "every 3 days", "weekly". What
// parseEvery takes beyond that ("3d") may be an ordinary word of a title.
func rhythm(text string) *gen.TodoRecurrence {
	every, ok := strings.CutPrefix(text, "every ")
	if !ok && text != "daily" && text != "weekly" && text != "monthly" {
		return nil
	}
	r, err := parseEvery(every)
	if err != nil {
		return nil
	}
	return r
}

// readNotes takes the indented lines below a todo: key=value bullets are its metadata, the
// rest are its notes.
func (d *todoDoc) readNotes(e *todoEntry) {
	var notes []string
	for _, line := range d.lines[e.last+1 : e.end] {
		line = strings.TrimRight(line, " \t\r")
		if m := metaLineRe.FindStringSubmatch(line); m != nil {
			if e.meta == nil {
				e.meta = map[string]string{}
			}
			e.meta[m[1]] = strings.TrimSpace(m[2])
			continue
		}
		notes = append(notes, meantNoteRe.ReplaceAllString(line, "$1$2"))
	}
	e.notes = cleanNotes(notes)
}

// cleanNotes takes away the indentation all lines share, and blank lines around them.
func cleanNotes(lines []string) string {
	shared := -1
	for _, line := range lines {
		if !blank(line) && (shared < 0 || indentOf(line) < shared) {
			shared = indentOf(line)
		}
	}
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if blank(line) {
			out = append(out, "")
			continue
		}
		out = append(out, strings.Repeat(" ", indentOf(line)-shared)+strings.TrimSpace(line))
	}
	return strings.TrimSpace(strings.Join(out, "\n")) // as the server keeps them
}

func notesOf(t gen.Todo) string {
	return cleanNotes(strings.Split(strings.ReplaceAll(t.Notes, "\r\n", "\n"), "\n"))
}

// dueDay is the date a one-time todo is due, as a TODO.md says it.
func dueDay(t gen.Todo) string {
	if t.DueAt == nil || t.Recurrence != nil {
		return ""
	}
	return t.DueAt.Local().Format("2006-01-02")
}

func ownSection(owner string) bool { return owner == "human" || owner == "ai" || owner == "system" }

// todoFileLines is how a TODO.md says a todo.
func todoFileLines(t gen.Todo) []string {
	fields := []string{t.Code}
	if t.Recurrence != nil {
		fields = append(fields, core.RecurrenceWords(t.Recurrence))
	}
	if due := dueDay(t); due != "" {
		fields = append(fields, "due "+due)
	}
	if !ownSection(t.Owner) {
		fields = append(fields, "for "+t.Owner)
	}
	if notNeeded(t) {
		fields = append(fields, "not needed")
	}
	box := "[ ]"
	if t.State == gen.TodoStateDone {
		box = "[x]"
	}
	out := []string{fmt.Sprintf("- %s %s (%s)", box, t.Title, strings.Join(fields, ", "))}
	if notes := notesOf(t); notes != "" {
		for _, line := range strings.Split(notes, "\n") {
			if line != "" {
				line = "  " + likeMetaRe.ReplaceAllString(line, `$1\$2`)
			}
			out = append(out, line)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(t.Metadata)) {
		out = append(out, "  - "+k+"="+strings.Join(strings.Fields(t.Metadata[k]), " "))
	}
	return out
}

func ownerSection(owner string) string {
	switch owner {
	case "human":
		return "## For the human"
	case "ai":
		return "## For agents"
	case "system":
		return "## For the system"
	}
	return "## For others"
}

// todoFileEdit collects what AIPM adds to a TODO.md. It only ever adds: the code behind a new
// todo, the cross in a box, and lines for todos that were added on the board.
type todoFileEdit struct {
	doc     *todoDoc
	lines   map[int]string
	inserts map[int][]string // before this line
	changed bool
}

func (d *todoDoc) edit() *todoFileEdit {
	return &todoFileEdit{doc: d, lines: map[int]string{}, inserts: map[int][]string{}}
}

func (ed *todoFileEdit) line(i int) string {
	if l, ok := ed.lines[i]; ok {
		return l
	}
	return ed.doc.lines[i]
}

func (ed *todoFileEdit) addCode(e todoEntry, code string) {
	ed.changed = true
	if e.every != nil || e.due != "" { // there are brackets already, perhaps opened on a line above
		for i := e.last; i >= e.line; i-- {
			if at := strings.LastIndex(ed.line(i), "("); at >= 0 {
				ed.lines[i] = ed.line(i)[:at+1] + code + ", " + ed.line(i)[at+1:]
				return
			}
		}
	}
	raw := ed.line(e.last)
	text := strings.TrimRight(raw, " \t\r")
	ed.lines[e.last] = text + " (" + code + ")" + raw[len(text):]
}

func (ed *todoFileEdit) tick(e todoEntry) {
	ed.lines[e.line], ed.changed = strings.Replace(ed.line(e.line), "[ ]", "[x]", 1), true
}

// notNeeded writes "not needed" into the brackets at the end of a todo, or in new ones when its
// code stands in front.
func (ed *todoFileEdit) notNeeded(e todoEntry) {
	ed.changed = true
	raw := ed.line(e.last)
	text := strings.TrimRight(raw, " \t\r")
	var whole []string // the brackets may have been opened on a line above
	for i := e.line; i < e.last; i++ {
		whole = append(whole, strings.TrimSpace(ed.line(i)))
	}
	var probe todoEntry
	if found, err := probe.takeBrackets(strings.Join(append(whole, text), " ")); err == nil && found {
		ed.lines[e.last] = text[:len(text)-1] + ", not needed)" + raw[len(text):]
		return
	}
	ed.lines[e.last] = text + " (not needed)" + raw[len(text):]
}

// add puts todos from the board where the file has others for the same owner, else in a
// section of their own at the end.
func (ed *todoFileEdit) add(todos []gen.Todo) {
	slices.SortStableFunc(todos, func(a, b gen.Todo) int { return ownerRank(a.Owner) - ownerRank(b.Owner) })
	end := map[string][]string{}
	var order []string
	for _, t := range todos {
		ed.changed = true
		if at := ed.placeFor(t.Owner); at >= 0 {
			ed.inserts[at] = append(ed.inserts[at], todoFileLines(t)...)
			continue
		}
		head := ownerSection(t.Owner)
		if end[head] == nil {
			order = append(order, head)
		}
		end[head] = append(end[head], todoFileLines(t)...)
	}
	last := len(ed.doc.lines)
	for last > 0 && blank(ed.doc.lines[last-1]) {
		last--
	}
	for _, head := range order {
		if last > 0 || len(ed.inserts[last]) > 0 {
			ed.inserts[last] = append(ed.inserts[last], "")
		}
		ed.inserts[last] = append(append(ed.inserts[last], head, ""), end[head]...)
	}
}

// placeFor is the line after the last todo below a heading for owner, or after the heading
// itself, or -1. A file with one plain list takes what is for agents there.
func (ed *todoFileEdit) placeFor(owner string) int {
	doc, at, sections, named := ed.doc, -1, map[int]bool{}, false
	below := func(e todoEntry) bool { return e.heading == owner }
	heads := []int{}
	if ownSection(owner) {
		for i, who := range doc.owners {
			if who == owner {
				heads = append(heads, i)
			}
		}
	} else {
		others := strings.TrimPrefix(ownerSection(owner), "## ")
		for i, line := range doc.lines {
			if m := headingRe.FindStringSubmatch(strings.TrimRight(line, "\r")); m != nil && strings.EqualFold(m[2], others) {
				heads = append(heads, i)
			}
		}
		below = func(e todoEntry) bool { return slices.Contains(heads, e.section) }
	}
	for _, e := range doc.entries {
		sections[e.section] = true
		named = named || e.heading != ""
		if below(e) {
			at = e.end
		}
	}
	switch {
	case at >= 0:
	case len(heads) > 0:
		at = slices.Min(heads) + 1
	case owner == "ai" && !named && len(sections) == 1:
		at = doc.entries[len(doc.entries)-1].end
	default:
		return -1
	}
	// Not between a line and what is indented below it: that would become part of the new todo.
	for i := at; i < len(doc.lines); i++ {
		if blank(doc.lines[i]) {
			continue
		}
		if indentOf(doc.lines[i]) == 0 {
			break
		}
		at = i + 1
	}
	return at
}

// added is what comes before line i, with a blank line first under a heading.
func (ed *todoFileEdit) added(i int) []string {
	add := ed.inserts[i]
	if i > 0 && len(add) > 0 && add[0] != "" && headingRe.MatchString(strings.TrimRight(ed.doc.lines[i-1], "\r")) {
		return append([]string{""}, add...)
	}
	return add
}

func (ed *todoFileEdit) text() string {
	var out []string
	end := ""
	if strings.HasSuffix(ed.doc.lines[0], "\r") {
		end = "\r"
	}
	for i := 0; i <= len(ed.doc.lines); i++ {
		for _, line := range ed.added(i) {
			out = append(out, line+end)
		}
		if i < len(ed.doc.lines) {
			out = append(out, ed.line(i))
		}
	}
	text := ed.doc.mark + strings.Join(out, "\n")
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return text
}

// lineNow is the number, from 1, that a line of the file has after the edit.
func (ed *todoFileEdit) lineNow(i int) int {
	n := i + 1
	for at := range ed.inserts {
		if at <= i {
			n += len(ed.added(at))
		}
	}
	return n
}

// findTodoFile is the TODO.md in dir, however it is spelled there.
func findTodoFile(dir string) string {
	if list, err := os.ReadDir(dir); err == nil {
		for _, name := range []string{"TODO.md", ""} {
			for _, f := range list {
				if f.Name() == name || name == "" && strings.EqualFold(f.Name(), "TODO.md") {
					return filepath.Join(dir, f.Name())
				}
			}
		}
	}
	return filepath.Join(dir, "TODO.md")
}

// createTodoFile writes a new TODO.md, and refuses when somebody made one meanwhile.
func createTodoFile(path, text string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = f.WriteString(text)
	return errors.Join(err, f.Close())
}

// writeTodoFile is rewriteTodoFile; a test makes it fail.
var writeTodoFile = rewriteTodoFile

// rewriteTodoFile replaces the text of the file in place, so that it keeps its owner, its mode
// and the links to it. It refuses when somebody changed the file meanwhile, and puts the old
// text back when the disk does not take the new one.
func rewriteTodoFile(path, old, text string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	now, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if string(now) != old {
		return errors.New("the file was changed meanwhile")
	}
	if _, err = f.WriteAt([]byte(text), 0); err == nil {
		if err = f.Truncate(int64(len(text))); err == nil {
			return f.Sync()
		}
	}
	_, _ = f.WriteAt([]byte(old), 0)
	_ = f.Truncate(int64(len(old)))
	return err
}

// localDay is a YYYY-MM-DD on this machine, as parseDue keeps it.
func localDay(day string) *time.Time {
	t, err := parseDue(day)
	if err != nil {
		return nil
	}
	return t
}
