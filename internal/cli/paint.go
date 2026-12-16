package cli

import (
	"regexp"
	"strings"

	"github.com/7c/aipm/internal/api/gen"
)

// Colours for whole pieces of text: the help, a command to type, a sentence, a message. They
// are laid over the text and never change a letter of it, so a captured output is the same
// text without them (TestPaintingChangesNoLetter).

// heading is the colour of a part's title, label the one of a word that announces the rest.
func (s style) heading(t string) string { return s.paint(t, cBold, cMagenta) }
func (s style) label(t string) string   { return s.paint(t, cBold, cYellow) }
func (s style) failed(t string) string  { return s.paint(t, cBold, cRed) }

// named is how everything with a ref is shown: the title first, the ref beside it.
func (s style) named(title, ref string) string { return s.bold(title) + " (" + s.ref(ref) + ")" }

// status is the word for an item's status, in the colour its badge has.
func (s style) status(status string) string {
	return s.paint(statusWord(status), statusLook[status].colour)
}

// longest is how much text is searched for commands. No person reads more than that for its
// colours, and the search takes ever longer.
const longest = 4096

var (
	commandPart = regexp.MustCompile(`(?s)"[^"\n]*"|<[^<>\n]*>|--?[A-Za-z][A-Za-z0-9-]*|\.\.\.|[\[\]|]|\s+|[^\s\[\]|"<>]+|.`)
	commandWord = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	programPath = regexp.MustCompile(`^\S*/aipm$`)
	variable    = regexp.MustCompile(`^[A-Z][A-Z_]*=`)
	flagWord    = regexp.MustCompile(`^--?[A-Za-z]`)
)

// command paints a command as it is typed or described: the command itself, its flags, and
// what is to be filled in.
func (s style) command(text string) string {
	if !s.on || len(text) > longest {
		return text
	}
	var b strings.Builder
	words, spaces := "", "" // the command's words so far, and the space after them
	flush := func() {
		b.WriteString(s.paint(words, cBold, cCyan) + spaces)
		words, spaces = "", ""
	}
	// A plain word is part of the command only where a command can stand: at the start (also
	// after VARIABLE=value), at the start of [...], and after a | with space around it.
	// Elsewhere it is something filled in.
	start := true
	parts := commandPart.FindAllString(text, -1)
	at := func(i int) string {
		if i < 0 || i >= len(parts) {
			return ""
		}
		return parts[i]
	}
	for i, part := range parts {
		switch {
		case strings.TrimSpace(part) == "":
			if words != "" && !strings.Contains(part, "\n") {
				spaces += part
				continue
			}
			flush()
			b.WriteString(part)
			start = start || strings.Contains(part, "\n")
		case part == "[", part == "]", part == "|", part == "...":
			flush()
			b.WriteString(s.dim(part))
			start = part == "[" || part == "|" && strings.TrimSpace(at(i-1)) == ""
		case flagWord.MatchString(part):
			flush()
			b.WriteString(s.paint(part, cGreen))
			start = false
		case start && commandWord.MatchString(part) && !(at(i-1) == "[" && at(i+1) == "]"),
			start && words == "" && programPath.MatchString(part):
			words, spaces = words+spaces+part, ""
		case start && words == "" && variable.MatchString(part):
			b.WriteString(s.paint(part, cYellow))
		default:
			flush()
			b.WriteString(s.paint(part, cYellow))
			start = false
		}
	}
	flush()
	return b.String()
}

var (
	usageLine = regexp.MustCompile(`^(\s*)((?:aipm\s|\[).*)$`)
	// The explanation stands behind the first wide gap.
	explained = regexp.MustCompile(`^(.*?\S)(\s{2,}\S.*)$`)
)

// usage paints the commands of a usage text and leaves their explanations as they are.
func (s style) usage(text string) string {
	return s.lines(text, s.usageLine)
}

func (s style) lines(text string, paint func(string) string) string {
	if !s.on {
		return text
	}
	lines := strings.Split(text, "\n")
	for i := range lines {
		lines[i] = paint(lines[i])
	}
	return strings.Join(lines, "\n")
}

func (s style) usageLine(line string) string {
	m := usageLine.FindStringSubmatch(line)
	if m == nil {
		return s.prose(line)
	}
	what := ""
	if e := explained.FindStringSubmatch(m[2]); e != nil {
		m[2], what = e[1], e[2]
	}
	return m[1] + s.command(m[2]) + what
}

var (
	helpTitle = regexp.MustCompile(`^(aipm)( — .*)$`)
	helpList  = regexp.MustCompile(`^([A-Z][^:]*:)(.*)$`)
	helpPart  = regexp.MustCompile(`^([A-Z][^(]*?)( \(.*)?$`)
	helpWord  = regexp.MustCompile(`https?://[^\s)]+|[A-Z]+(?:_[A-Z]+)+|[a-z]+(?:_[a-z]+)*`)
)

// help paints the text of `aipm help`.
func (s style) help(text string) string {
	list := false // inside "Environment: ...", which goes on in the next lines
	return s.lines(text, func(line string) string {
		if m := helpTitle.FindStringSubmatch(line); m != nil {
			return s.heading(m[1]) + s.bold(m[2])
		}
		if m := helpList.FindStringSubmatch(line); m != nil {
			list = true
			return s.heading(m[1]) + s.helpWords(m[2])
		}
		if m := helpPart.FindStringSubmatch(line); m != nil {
			list = false
			return s.heading(m[1]) + s.dim(m[2])
		}
		switch {
		case strings.TrimSpace(line) == "":
			list = false
			return line
		case list:
			return s.helpWords(line)
		case usageLine.MatchString(line):
			return s.usageLine(line)
		}
		return s.warn(line)
	})
}

// helpWords paints the words of a list in the help: statuses as they look on the board,
// variables as flags, addresses.
func (s style) helpWords(text string) string {
	return helpWord.ReplaceAllStringFunc(text, func(word string) string {
		switch look, ok := statusLook[word]; {
		case ok:
			return s.paint(word, look.colour)
		case strings.HasPrefix(word, "http"):
			return s.ref(word)
		case strings.ToUpper(word) == word:
			return s.paint(word, cGreen)
		}
		return word
	})
}

// toType finds what a sentence tells to type: what stands in `backticks`, and the command after
// a colon, "ask again: aipm connect <address>". A name in quotes is found first and left as it
// is, whatever it looks like.
var toType = regexp.MustCompile(`"(?:[^"\\\n]|\\.)*"` + "|`[^`\n]+`|: (?:[A-Z_]+=\\S+ )*aipm [^();`\n]*[^();`\\s]")

// prose paints the commands in a sentence.
func (s style) prose(text string) string {
	if !s.on || len(text) > longest {
		return text
	}
	return toType.ReplaceAllStringFunc(text, func(m string) string {
		switch inner := m[1 : len(m)-1]; {
		case m[0] == '"':
			return m
		case m[0] == ':':
			return ": " + s.command(m[2:])
		case strings.HasPrefix(inner, "aipm "):
			return "`" + s.command(inner) + "`"
		default:
			return "`" + s.ref(inner) + "`"
		}
	})
}

// messages paints what the inbox holds; text is the same as agents get it.
func (s style) messages(list []gen.Message, text string) string {
	if !s.on {
		return text
	}
	parts := make([]string, 0, len(list))
	for _, m := range list {
		parts = append(parts, s.message(m))
	}
	return strings.Join(parts, "\n\n")
}

// message paints a message of the human: what AIPM wrote around the words, not the words.
// A line of theirs may look like one of AIPM's, so only the places count where AIPM writes
// (core: renderAnswer, renderStandingAnswer, renderNote, messageFooter).
func (s style) message(m gen.Message) string {
	if !s.on {
		return m.Text
	}
	lines := strings.Split(m.Text, "\n")
	last := len(lines) - 1
	label := func(i int, word string) bool {
		rest, ok := strings.CutPrefix(lines[i], word)
		if ok {
			lines[i] = s.label(word) + rest
		}
		return ok
	}
	if m.DecisionId != nil && last > 1 {
		end := last
		if m.ItemTitle != nil && label(last-1, "This unblocks:") {
			end--
		}
		answer, comment := answerLines(strings.Join(lines[:end], "\n"), m.Body)
		if answer > 0 {
			label(answer, "Answer:")
			label(1, "Question:")
		}
		if comment > 0 {
			label(comment, "Comment:")
		}
	}
	lines[0] = s.heading(lines[0])
	if last > 0 {
		lines[last] = s.dim(lines[last])
	}
	return strings.Join(lines, "\n")
}

// answerLines finds the lines at the end of text where the answer and the comment on it start;
// 0 is none. Body is what the human wrote, or the option they chose: "label", "label — comment".
func answerLines(text, body string) (answer, comment int) {
	line := func(at int) int { return strings.Count(text[:at+1], "\n") }
	if before, ok := strings.CutSuffix(text, "\nAnswer: "+body); ok {
		return line(len(before)), 0
	}
	// The option's key stands behind its label: Drop (option "drop").
	option := func(text, label string) int {
		at := strings.LastIndex(text, "\nAnswer: "+label+" (option ")
		if at < 0 || strings.Contains(text[at+1:], "\n") {
			return 0
		}
		return line(at)
	}
	if at := option(text, body); at > 0 {
		return at, 0
	}
	const dash = " — "
	for i := strings.Index(body, dash); i >= 0; {
		if before, ok := strings.CutSuffix(text, "\nComment: "+body[i+len(dash):]); ok {
			if at := option(before, body[:i]); at > 0 {
				return at, line(len(before))
			}
		}
		next := strings.Index(body[i+len(dash):], dash)
		if next < 0 {
			break
		}
		i += len(dash) + next
	}
	return 0, 0
}
