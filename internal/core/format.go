package core

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/7c/aipm/internal/api/gen"
)

// What agents write for the human to read has a format: todos and questions. The human follows
// dozens of projects on one board, and a title that is a row of codes above one block of three
// thousand characters is not read. So an agent's todo or question that does not fit is refused,
// with every point at once, and what is long goes where long things belong: into a file of the
// project, which the todo or question names.
//
// The numbers come from what stood on a board of some fifty projects when the format was made:
// they refuse about the longest tenth of it. What the human writes is not held to any of them.
const (
	formatTitle     = 140  // characters of a todo's title
	formatNotes     = 1200 // characters of its notes, and of an agent's reply about it
	formatParagraph = 500  // characters of one paragraph or point of a list
	formatQuestion  = 200  // characters of a question
	formatContext   = 2000 // characters of its background
	formatOptions   = 6    // options of a question
	formatLabel     = 60   // characters of an option's label: it stands on a button
	formatOption    = 200  // characters of an option's description
	formatCodes     = 3    // codes such as M4 in a title or a question
	formatWhyMin    = 40   // characters of the why of a todo for the human, at least
	formatWhy       = 500  // and at most: it is one paragraph
	formatListed    = 20   // todos of a list that a refusal names
)

// TodoFormat is the format for todos in words, as agents are told it.
func TodoFormat() string {
	return fmt.Sprintf("a title of at most %d characters that says in words what is to be done, with at most %d codes such as M4 in it; "+
		"notes in markdown of at most %s characters, in short paragraphs or a list (none over %d characters). "+
		"What is longer belongs in a file of the project: name the file in the notes. "+
		"A todo for the human says why: a paragraph of its notes that begins with \"Why:\" (the why of the tool writes it), of %d to %d characters, "+
		"on why this is theirs to do and not yours, and what waits on it or goes wrong without it; below it, after an empty line, how: the steps and where. "+
		"Its notes may have %s characters",
		formatTitle, formatCodes, grouped(formatNotes), formatParagraph, formatWhyMin, formatWhy, grouped(formatContext))
}

// QuestionFormat is the format for questions in words, as agents are told it.
func QuestionFormat() string {
	return fmt.Sprintf("one question of at most %d characters, with at most %d codes such as M4 in it; "+
		"a background in markdown of at most %s characters, in short paragraphs or a list (none over %d characters); "+
		"at most %d options, each a label of at most %d characters with a description of at most %d. "+
		"What is longer belongs in a file of the project: name the file in the background",
		formatQuestion, formatCodes, grouped(formatContext), formatParagraph, formatOptions, formatLabel, formatOption)
}

// grouped writes a number as people read it: 2,600.
func grouped(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

var (
	// beginsBlock is a line that a reader of markdown sees as the start of something new: a point
	// of a list, a heading, a quote, a row of a table.
	beginsBlock = regexp.MustCompile(`^(?:[-*+]\s|\d{1,3}[.)]\s|#{1,6}\s|>|\|)`)
	// codeWord is a code as plans, todos and questions carry them: M4, PL2, T12, D46.1.
	codeWord = regexp.MustCompile(`^[A-Z]{1,4}[0-9]+(?:\.[0-9]+)*$`)
)

// paragraphs are the blocks a reader of markdown sees. Lines that run on are one of them; a
// blank line, a point of a list, a heading, a quote, a row of a table and every line of a block
// of code begin another.
func paragraphs(text string) []string {
	var out []string
	cur, fenced := "", false
	end := func() {
		if cur != "" {
			out = append(out, cur)
			cur = ""
		}
	}
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "```"), strings.HasPrefix(line, "~~~"):
			end()
			fenced = !fenced
		case line == "":
			end()
		case fenced, beginsBlock.MatchString(line):
			end()
			cur = line
		case cur == "":
			cur = line
		default:
			cur += " " + line
		}
	}
	end()
	return out
}

// codesIn are the codes a line names, in its order.
func codesIn(line string) []string {
	var out []string
	for _, word := range strings.FieldsFunc(line, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '.' }) {
		if word = strings.Trim(word, "."); codeWord.MatchString(word) {
			out = append(out, word)
		}
	}
	return out
}

// tooManyCodes is the sentence about a line that is a row of codes, "" when it is not.
func tooManyCodes(what, line string) string {
	codes := codesIn(line)
	if len(codes) <= formatCodes {
		return ""
	}
	return fmt.Sprintf("the %s names %d codes (%s and %d more; at most %d): say it in words, a row of codes tells the human nothing",
		what, len(codes), strings.Join(codes[:formatCodes], ", "), len(codes)-formatCodes, formatCodes)
}

// tooLong are the sentences about a text in markdown that is too long as a whole or in one of
// its paragraphs: of that, only the longest is named.
func tooLong(what, text, rest string, most int) []string {
	var out []string
	if n := utf8.RuneCountInString(text); n > most {
		verb := "has"
		if strings.HasSuffix(what, "s") {
			verb = "have"
		}
		out = append(out, fmt.Sprintf("the %s %s %s characters (at most %s): %s", what, verb, grouped(n), grouped(most), rest))
	}
	longest, size := "", 0
	for _, p := range paragraphs(text) {
		if n := utf8.RuneCountInString(p); n > size {
			longest, size = p, n
		}
	}
	if size > formatParagraph {
		out = append(out, fmt.Sprintf("a paragraph of the %s has %s characters (at most %d): break it into short paragraphs or a list (it begins %q)",
			what, grouped(size), formatParagraph, string([]rune(longest)[:30])))
	}
	return out
}

// todoFormat is what a todo for owner does not meet of the format for todos, one sentence each;
// none when it fits.
func todoFormat(title, notes, owner string) []string {
	return append(titleFormat(title), notesFormat(notes, owner)...)
}

func titleFormat(title string) []string {
	var out []string
	if n := utf8.RuneCountInString(title); n > formatTitle {
		out = append(out, fmt.Sprintf("the title has %d characters (at most %d): say what is to be done in one short line, the rest goes into the notes", n, formatTitle))
	}
	if codes := tooManyCodes("title", title); codes != "" {
		out = append(out, codes)
	}
	return out
}

// notesFormat is the same for the notes alone. Those of a todo for the human say why, and have
// the room of a question's background for it.
func notesFormat(notes, owner string) []string {
	var out []string
	most := formatNotes
	if owner == ownerHuman {
		out, most = whyFormat(notes), formatContext
	}
	return append(out, tooLong("notes", notes, "keep what is needed to act on it, write the rest into a file of the project and name that file", most)...)
}

// A todo for the human says why. The human follows dozens of projects, and a title with a line
// under it does not tell them weeks later why this was theirs to do, or what stood still for it
// (the human, 2026-12-30: "they should explain why i should be doing this … i tend to forget
// reasons"). The why is a paragraph of the notes, so that a TODO.md and a command from before
// carry it without knowing of it.

// whyLine is the beginning of that paragraph: the word, a colon, and what markdown may put around them.
var whyLine = regexp.MustCompile(`(?i)^[*_]{0,2}why[*_]{0,2}[ \t]*:[*_]{0,2}[ \t]*`)

// whyOf finds the paragraph of the notes that says why: what it says, without the word, and the
// notes without it, which keep their lines as they are. The paragraph begins at a line that
// begins with "Why:" and ends before an empty line, and before a list, a heading, a quote or a
// block of code: agents write the steps right below it. What is code is no why.
func whyOf(notes string) (why, how string, found bool) { return paragraphOf(notes, whyLine) }

// paragraphOf finds the paragraph of a text that begins with a word and a colon, as begins reads
// it: what it says, without the word, and the text without it.
func paragraphOf(notes string, begins *regexp.Regexp) (said, rest string, found bool) {
	lines := strings.Split(strings.ReplaceAll(notes, "\r\n", "\n"), "\n")
	fence := func(line string) bool { return strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") }
	from, fenced := -1, "" // fenced: the three marks that opened the block of code a line is in
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		switch {
		case fenced != "":
			if strings.HasPrefix(trimmed, fenced) {
				fenced = "" // closed by the marks that opened it, not by the other kind
			}
		case fence(trimmed):
			fenced = trimmed[:3]
		case strings.HasPrefix(line, "    "), strings.HasPrefix(line, "\t"):
		case begins.MatchString(trimmed):
			from = i
		}
		if from >= 0 {
			break
		}
	}
	if from < 0 {
		return "", "", false
	}
	to := from + 1
	for ; to < len(lines); to++ {
		if next := strings.TrimSpace(lines[to]); next == "" || fence(next) || beginsBlock.MatchString(next) {
			break
		}
	}
	first := strings.TrimSpace(lines[from])
	words := []string{first[begins.FindStringIndex(first)[1]:]}
	for _, line := range lines[from+1 : to] {
		words = append(words, strings.TrimSpace(line))
	}
	before, after := withoutEmptyEnds(lines[:from]), withoutEmptyEnds(lines[to:])
	rest = strings.Join(before, "\n")
	if len(before) > 0 && len(after) > 0 {
		rest += "\n\n"
	}
	return strings.TrimSpace(strings.Join(words, "\n")), rest + strings.Join(after, "\n"), true
}

// SaysWhy says whether the notes of a todo have a paragraph that says why.
func SaysWhy(notes string) bool {
	_, _, found := whyOf(notes)
	return found
}

// WithWhy gives the notes with why as their first paragraph, in place of the one they had. The
// command writes it there itself: a server from before the rule knows no field for it, and
// would take the todo without its reason.
func WithWhy(notes, why string) string { return withWhy(notes, why) }

// withoutEmptyEnds are the lines without the empty ones at their beginning and their end.
func withoutEmptyEnds(lines []string) []string {
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// withWhy gives the notes with why as their first paragraph, in place of the one they had; an
// empty why takes it out. A why that comes in several lines or paragraphs is one paragraph here:
// only the first of them would be read as the why.
func withWhy(notes, why string) string {
	_, how, found := whyOf(notes)
	if !found {
		how = strings.TrimSpace(notes)
	}
	why = strings.TrimSpace(why)
	if at := whyLine.FindStringIndex(why); at != nil {
		why = why[at[1]:] // the word came along
	}
	why = strings.Join(strings.Fields(why), " ")
	switch {
	case why == "":
		return how
	case how == "":
		return "Why: " + why
	}
	return "Why: " + why + "\n\n" + how
}

// whyFormat is what the notes of a todo for the human lack of a why.
func whyFormat(notes string) []string {
	const say = "say why this is theirs to do and not yours, and what waits on it or goes wrong without it"
	why, _, found := whyOf(notes)
	switch n := utf8.RuneCountInString(why); {
	case !found:
		return []string{fmt.Sprintf("the notes do not say why, and a todo for the human needs that: begin a paragraph of the notes with \"Why:\" (the why of the tool writes it) and %s, in %d to %d characters", say, formatWhyMin, formatWhy)}
	case n < formatWhyMin:
		return []string{fmt.Sprintf("the why has %d characters (at least %d): %s", n, formatWhyMin, say)}
	case n > formatWhy:
		return []string{fmt.Sprintf("the why has %d characters (at most %d): the reason in two or three sentences; how to do it goes below it, after an empty line", n, formatWhy)}
	}
	return nil
}

// replyFormat is the same for what an agent says about a todo: it is read in the same place.
func replyFormat(words string) []string {
	return tooLong("reply", words, "say what became of it, write the rest into a file of the project and name that file", formatNotes)
}

// questionFormat is what a question does not meet of the format for questions.
func questionFormat(question, context string, options []gen.DecisionOption) []string {
	var out []string
	if n := utf8.RuneCountInString(question); n > formatQuestion {
		out = append(out, fmt.Sprintf("the question has %d characters (at most %d): ask one thing in one sentence, the rest goes into the background", n, formatQuestion))
	}
	if codes := tooManyCodes("question", question); codes != "" {
		out = append(out, codes)
	}
	out = append(out, tooLong("background", context, "keep what is needed to decide, write the rest into a file of the project and name that file", formatContext)...)
	if len(options) > formatOptions {
		out = append(out, fmt.Sprintf("there are %d options (at most %d): offer the few ways that really differ", len(options), formatOptions))
	}
	for i, o := range options {
		if n := utf8.RuneCountInString(o.Label); n > formatLabel {
			out = append(out, fmt.Sprintf("the label of option %d has %d characters (at most %d): it stands on a button, what it means goes into its description", i+1, n, formatLabel))
		}
		if n := utf8.RuneCountInString(deref(o.Description, "")); n > formatOption {
			out = append(out, fmt.Sprintf("the description of option %d has %d characters (at most %d)", i+1, n, formatOption))
		}
	}
	return out
}

// offFormat is the refusal of one todo or question that is not in its format. It is a bad
// request like any other; a list of todos collects them, to name every line at once.
type offFormat struct {
	told     *Error
	title    string
	problems []string
}

func (e *offFormat) Error() string { return e.told.Message }
func (e *offFormat) Unwrap() error { return e.told }

// notInFormat refuses what (a todo, a reply, a question) for its problems; nil when it has none.
func notInFormat(what, title string, problems []string, format string) error {
	if len(problems) == 0 {
		return nil
	}
	told := errBad("this %s is not in the format for %s, so it was not taken:\n  - %s\nThe format: %s.",
		what, formatOf(what), strings.Join(problems, "\n  - "), format)
	told.Code = "not_in_format"
	return &offFormat{told: told, title: title, problems: problems}
}

func formatOf(what string) string {
	switch what {
	case "question":
		return "questions"
	case "report":
		return "security reports"
	case "feedback":
		return "feedback"
	case "answer":
		return "answers on a security finding"
	}
	return "todos"
}

// refusedList is the refusal of a whole list for the lines of it that are not in the format.
func refusedList(lines []*offFormat) error {
	if len(lines) == 0 {
		return nil
	}
	var b strings.Builder
	if len(lines) == 1 {
		b.WriteString("1 todo of the list is not in the format for todos")
	} else {
		fmt.Fprintf(&b, "%d todos of the list are not in the format for todos", len(lines))
	}
	b.WriteString(", so nothing of the list was taken. Change them in the list and mirror it again:")
	for i, line := range lines {
		if i == formatListed {
			fmt.Fprintf(&b, "\n  - and %d more", len(lines)-i)
			break
		}
		fmt.Fprintf(&b, "\n  - %q: %s", line.title, strings.Join(line.problems, "; "))
	}
	fmt.Fprintf(&b, "\nThe format: %s. Todos that are ticked off in the list are not held to it.", TodoFormat())
	told := errBad("%s", b.String())
	told.Code = "not_in_format"
	return told
}

// asOffFormat is err as the refusal of one todo for its format, if it is one.
func asOffFormat(err error) (*offFormat, bool) {
	var off *offFormat
	return off, errors.As(err, &off)
}

// heldToFormat is whether a todo's words are held to the format when it is shown: an agent
// wrote them, and the todo is still to be done.
func heldToFormat(td gen.Todo) bool {
	return td.State != gen.TodoStateDone && td.CreatedBy != ownerHuman
}
