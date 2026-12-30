package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/7c/aipm/internal/api/gen"
)

// What agents write for the human has a format (the server enforces it: core/format.go). A todo
// or question that is older than the format and does not fit stays on the board as it is, and is
// named to the agents of its project until one of them has shortened it.

// olderNamed is how many of them one listing names.
const olderNamed = 10

// measured is what a todo or question does not meet, without the advice that the refusal of a
// new one gives: "the notes have 2,039 characters (at most 1,200); a paragraph of …".
func measured(problems []string) string {
	out := make([]string, len(problems))
	for i, p := range problems {
		if head, _, cut := strings.Cut(p, "): "); cut {
			p = head + ")"
		}
		out[i] = p
	}
	return strings.Join(out, "; ")
}

// counted says how many: "1 todo", "3 todos".
func counted(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %ss", n, one)
}

// olderThanFormat prints, for the agents of a project, its open todos and questions that are
// from before the format and not in it, and how each kind is shortened.
func olderThanFormat(w io.Writer, st style, todos []gen.Todo, questions []gen.Decision, started *bool) {
	type line struct{ name, off string }
	var lines []line
	nTodos, nQuestions, revise := 0, 0, ""
	for _, t := range todos {
		if t.NotInFormat != nil {
			nTodos++
			lines = append(lines, line{st.named(t.Title, t.Code), measured(*t.NotInFormat)})
		}
	}
	for _, d := range questions {
		if d.NotInFormat != nil {
			nQuestions++
			if revise == "" {
				revise = d.Code
			}
			lines = append(lines, line{st.named(d.Question, d.Code), measured(*d.NotInFormat)})
		}
	}
	if len(lines) == 0 {
		return
	}
	var what []string
	if nTodos > 0 {
		what = append(what, counted(nTodos, "todo"))
	}
	if nQuestions > 0 {
		what = append(what, counted(nQuestions, "question"))
	}
	verb := "are"
	if len(lines) == 1 {
		verb = "is"
	}
	st.section(w, fmt.Sprintf("LEFT TO YOU: %s %s from before the format and not in it", strings.Join(what, " and "), verb), started)
	for i, l := range lines {
		if i == olderNamed {
			fmt.Fprintln(w, st.dim(fmt.Sprintf("  and %d more", len(lines)-i)))
			break
		}
		fmt.Fprintf(w, "  %s\n      %s\n", l.name, st.dim(l.off))
	}
	var how []string
	if nTodos > 0 {
		how = append(how, "shorten a todo in TODO.md, then aipm todo sync")
	}
	if nQuestions > 0 {
		how = append(how, fmt.Sprintf("revise a question under its code: aipm ask --revise %s --changed \"shorter\" with the new --context", revise))
	}
	fmt.Fprintln(w, "  "+st.dim(strings.Join(how, "; ")))
	fmt.Fprintln(w, "  "+st.dim("what is long belongs in a file of the project: name the file"))
	if saysNoWhy(todos) {
		fmt.Fprintln(w, "  "+st.dim(whyHint))
	}
}

// whyHint says how a todo for the human gets its why, where one that lacks it is named.
const whyHint = `a todo for the human says why: a line "Why: ..." under it in TODO.md, on why it is theirs to do and what waits on it, and an empty line before how to do it`

// saysNoWhy is whether one of the todos is named for not saying why.
func saysNoWhy(todos []gen.Todo) bool {
	for _, t := range todos {
		if t.NotInFormat != nil && strings.Contains(strings.Join(*t.NotInFormat, " "), "do not say why") {
			return true
		}
	}
	return false
}
