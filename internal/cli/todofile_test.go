package cli

import (
	"context"
	"errors"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/core"
)

func TestReadTodoFile(t *testing.T) {
	doc, err := parseTodoFile([]byte(strings.Join([]string{
		"# TODO",                             // 1
		"",                                   // 2
		"What is to be done. [Docs](docs/)",  // 3
		"- a plain line is no todo",          // 4
		"",                                   // 5
		"```",                                // 6
		"- [ ] an example in a code block",   // 7
		"```",                                // 8
		"<!-- - [ ] a hidden one -->",        // 9
		"## For the human",                   // 10
		"- [ ] Give me the staging key (T2)", // 11
		"### Later",                          // 12
		"* [x] Approve the **budget** (T3)",  // 13
		"## For agents",                      // 14
		"- [ ] Make CI faster (T4, due 2026-12-20)", // 15
		"  It takes 20 minutes.",                    // 16
		"",                                          // 17
		"  - [ ] measure first",                     // 18
		"  - file=ci.yml",                           // 19
		"- [X] **T5** Write the guide",              // 20
		"- [ ] Update the dependencies (every 2 weeks)", // 21
		"1. [ ] Refactor the parser (see T4)",           // 22
		"",                                              // 23
		"## Ideas",                                      // 24
		"- [ ] Move the long text of this todo that goes on and on over", // 25
		"  the end of the line into the docs",                            // 26
		"- [ ] Talk to the printer (t9, for bob)\r",                      // 27
		"- [ ] T10: Try the new linter",                                  // 28
	}, "\n")))
	if err != nil {
		t.Fatal(err)
	}
	type want struct {
		line                           int
		done                           bool
		title, code, owner, every, due string
		notes                          string
	}
	wants := []want{
		{11, false, "Give me the staging key", "T2", "human", "", "", ""},
		{13, true, "Approve the budget", "T3", "human", "", "", ""},
		{15, false, "Make CI faster", "T4", "ai", "", "2026-12-20", "It takes 20 minutes.\n\n- [ ] measure first"},
		{20, true, "Write the guide", "T5", "ai", "", "", ""},
		{21, false, "Update the dependencies", "", "ai", "every 2 weeks", "", ""},
		{22, false, "Refactor the parser (see T4)", "", "ai", "", "", ""},
		{25, false, "Move the long text of this todo that goes on and on over the end of the line into the docs", "", "", "", "", ""},
		{27, false, "Talk to the printer", "T9", "bob", "", "", ""},
		{28, false, "Try the new linter", "T10", "", "", "", ""},
	}
	if len(doc.entries) != len(wants) {
		t.Fatalf("%d todos read, want %d: %+v", len(doc.entries), len(wants), doc.entries)
	}
	for i, w := range wants {
		e := doc.entries[i]
		got := want{e.line + 1, e.done, e.title, e.code, e.owner, core.RecurrenceWords(e.every), e.due, e.notes}
		if got != w {
			t.Errorf("todo %d:\n got %+v\nwant %+v", i, got, w)
		}
	}
	if doc.entries[2].meta["file"] != "ci.yml" || len(doc.entries[2].meta) != 1 {
		t.Errorf("metadata: %v", doc.entries[2].meta)
	}
}

func TestTodoFileMistakesNameTheirLine(t *testing.T) {
	for text, want := range map[string]string{
		"- [ ] One (T4)\n- [ ] Two (T4)":            "lines 1 and 2",
		"# TODO\n\n- [ ] (T4)":                      "line 3",
		"- [ ] Pay the bill (T4, due next Tuesday)": "due next Tuesday",
		"- [ ] " + strings.Repeat("long ", 60):      "line 1",
	} {
		if _, err := parseTodoFile([]byte(text)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%.40q: %v, want a word about %q", text, err, want)
		}
	}
}

// todoFile is a fixture whose project has a TODO.md.
type todoFile struct {
	*fixture
	project gen.Project
	path    string
	// whys are the todos for the human under which write put a why.
	whys map[string]bool
}

// inBrackets is what stands in brackets at the end of a todo's line: its code, rhythm, due date.
var inBrackets = regexp.MustCompile(`\s*\([^()]*\)\s*$`)

func newTodoFile(t *testing.T, lines ...string) *todoFile {
	t.Helper()
	f := &todoFile{fixture: newFixture(t)}
	if code, _, errOut := f.run("", "project", "--name", "Shop"); code != 0 {
		t.Fatal(errOut)
	}
	projects, err := f.svc.ListProjects(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	f.project, f.path = projects[0], filepath.Join(f.dir, "TODO.md")
	if len(lines) > 0 {
		f.write(lines...)
	}
	return f
}

// testWhy is the why of a todo for the human in tests that are about something else, and fileWhy
// the line that says it in a TODO.md. An agent's todo for the human needs one
// (TestATodoFileSaysWhyForTheHuman has that rule).
const (
	testWhy = "only you can do this, and the launch of the shop waits on it."
	fileWhy = "  Why: " + testWhy
)

// write writes the file. Under every new open todo of a part for the human that says no why it
// puts fileWhy, as an agent has to, and again whenever the file is written anew with that todo;
// text takes those lines out again, so that a test about something else reads as what it is
// about. A todo that came from the board with its code has the words of whoever wrote it there.
func (f *todoFile) write(lines ...string) {
	f.t.Helper()
	if f.whys == nil {
		f.whys = map[string]bool{}
	}
	var out []string
	human := false
	for i, line := range lines {
		out = append(out, line)
		if strings.HasPrefix(line, "## ") {
			human = strings.Contains(strings.ToLower(line), "for the human")
		}
		if !human || !strings.HasPrefix(line, "- [ ] ") || i+1 < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i+1]), "Why:") {
			continue
		}
		title := inBrackets.ReplaceAllString(strings.TrimPrefix(line, "- [ ] "), "")
		if isNew := title == strings.TrimPrefix(line, "- [ ] ") || !regexp.MustCompile(`\(T[0-9]+[,)]`).MatchString(line); isNew || f.whys[title] {
			f.whys[title] = true
			out = append(out, fileWhy)
		}
	}
	if err := os.WriteFile(f.path, []byte(strings.Join(out, "\n")+"\n"), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *todoFile) text() string {
	f.t.Helper()
	raw, err := os.ReadFile(f.path)
	if err != nil {
		f.t.Fatal(err)
	}
	return strings.ReplaceAll(string(raw), fileWhy+"\n", "")
}

func (f *todoFile) sync() string {
	f.t.Helper()
	code, out, errOut := f.run("", "todo", "sync")
	if code != 0 {
		f.t.Fatalf("todo sync: %d %q %q", code, out, errOut)
	}
	return out
}

func (f *todoFile) board() map[string]gen.Todo {
	f.t.Helper()
	list, err := f.svc.ListTodos(context.Background(), f.project.Handle, "", "")
	if err != nil {
		f.t.Fatal(err)
	}
	out := map[string]gen.Todo{}
	for _, td := range list {
		out[td.Code] = td
	}
	return out
}

func (f *todoFile) human(code string, in gen.TodoPatch) {
	f.t.Helper()
	if _, err := f.svc.UpdateTodo(context.Background(), f.board()[code].Id, in, core.Caller{Human: true}); err != nil {
		f.t.Fatal(err)
	}
}

func want(t *testing.T, what, text string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(text, p) {
			t.Errorf("%s: %q is missing in\n%s", what, p, text)
		}
	}
}

func TestTodoFileIsTheMainCopy(t *testing.T) {
	f := newTodoFile(t, "# TODO", "", "Kept by hand and by agents.", "", "- [ ] Make CI faster", "  It takes 20 minutes.",
		"- [ ] Update the dependencies (every week)", "- [x] Finished long ago", "", "## For the human", "", "- [ ] Give me the staging key")
	out := f.sync()
	want(t, "first sync", out, "TODO.md", "Shop", "3 to be done", "Make CI faster (T1)")
	if got := f.text(); got != strings.Join([]string{"# TODO", "", "Kept by hand and by agents.", "", "- [ ] Make CI faster (T1)", "  It takes 20 minutes.",
		"- [ ] Update the dependencies (T2, every week)", "- [x] Finished long ago", "", "## For the human", "", "- [ ] Give me the staging key (T3)", ""}, "\n") {
		t.Fatalf("only the codes are added:\n%s", got)
	}
	b := f.board()
	if len(b) != 3 || b["T1"].Notes != "It takes 20 minutes." || b["T2"].Recurrence == nil || b["T3"].Owner != "human" || b["T1"].Owner != "ai" {
		t.Fatalf("on the board: %+v", b)
	}

	// Nothing new: nothing is written, and nothing is asked for.
	before := f.text()
	out = f.sync()
	if f.text() != before || strings.Contains(out, "WRITTEN") || strings.Contains(out, "LEFT") {
		t.Fatalf("a second sync: %s", out)
	}

	// What is changed in the file arrives on the board: words, ticks, and an empty box again.
	f.write("# TODO", "- [x] Make CI twice as fast (T1)", "- [ ] Update the dependencies (T2, every week)", "## For the human", "- [ ] Give me the staging key (T3)")
	f.sync()
	if b = f.board(); b["T1"].Title != "Make CI twice as fast" || b["T1"].State != gen.TodoStateDone || b["T1"].Notes != "" {
		t.Fatalf("changed in the file: %+v", b["T1"])
	}
	f.write("# TODO", "- [ ] Make CI twice as fast (T1)", "- [ ] Update the dependencies (T2, every week)", "## For the human", "- [ ] Give me the staging key (T3)")
	f.sync()
	if b = f.board(); b["T1"].State != gen.TodoStateOpen {
		t.Fatalf("opened again in the file: %+v", b["T1"])
	}
}

func TestTodoFileGetsWhatHappenedOnTheBoard(t *testing.T) {
	f := newTodoFile(t, "# TODO", "", "- [ ] Make CI faster", "- [ ] Write the guide", "- [ ] Remove the old importer", "- [ ] Try the linter", "", "## For the human", "", "- [ ] Give me the staging key", "", "## Notes", "", "Text below.")
	f.sync()
	ctx, human := context.Background(), core.Caller{Human: true}
	f.human("T1", gen.TodoPatch{Done: ptr(true)})
	f.human("T2", gen.TodoPatch{Title: ptr("Write the guide for admins")})
	if err := f.svc.DeleteTodo(ctx, f.board()["T3"].Id, human); err != nil {
		t.Fatal(err)
	}
	f.human("T5", gen.TodoPatch{Done: ptr(true)})
	add := func(in gen.TodoCreate) {
		if _, err := f.svc.CreateTodo(ctx, f.project.Handle, in, human); err != nil {
			t.Fatal(err)
		}
	}
	add(gen.TodoCreate{Title: "Call the bank", Notes: ptr("Before noon.\n\nAsk for the card."), Metadata: &map[string]string{"file": "bank.txt"}})
	add(gen.TodoCreate{Title: "Back up the server", Owner: ptr("system"), Recurrence: &gen.TodoRecurrence{Every: 1, Unit: gen.Day}})

	out := f.sync()
	want(t, "what was written", out, "WRITTEN INTO TODO.md", "Make CI faster (T1)", "Give me the staging key (T5)", "Call the bank (T6)", "Back up the server (T7)")
	want(t, "what is left", out, "LEFT TO YOU", "line 4", "Write the guide for admins", "line 5", "Remove the old importer (T3)")
	wantText := strings.Join([]string{"# TODO", "", "- [x] Make CI faster (T1)", "- [ ] Write the guide (T2)", "- [ ] Remove the old importer (T3)", "- [ ] Try the linter (T4)", "",
		"## For the human", "", "- [x] Give me the staging key (T5)", "- [ ] Call the bank (T6)", "  Before noon.", "", "  Ask for the card.", "  - file=bank.txt", "", "## Notes", "", "Text below.", "",
		"## For the system", "", "- [ ] Back up the server (T7, every day)", ""}, "\n")
	if got := f.text(); got != wantText {
		t.Fatalf("the file after the sync:\n%s\nwant:\n%s", got, wantText)
	}
	if b := f.board(); len(b) != 6 || b["T2"].Title != "Write the guide for admins" || b["T1"].State != gen.TodoStateDone {
		t.Fatalf("the board keeps what was done there: %+v", b)
	}

	// The agent carries over what is left, and then both agree.
	f.write(strings.Split(strings.TrimSuffix(strings.NewReplacer("Write the guide", "Write the guide for admins", "- [ ] Remove the old importer (T3)\n", "").Replace(wantText), "\n"), "\n")...)
	before := f.text()
	if out = f.sync(); strings.Contains(out, "LEFT") || strings.Contains(out, "WRITTEN") || f.text() != before {
		t.Fatalf("both say the same: %s", out)
	}

	// A line that is taken out of the file is not put back, and not removed from the board either.
	f.write(strings.Split(strings.Replace(before, "- [ ] Try the linter (T4)\n", "", 1), "\n")...)
	without := f.text()
	out = f.sync()
	want(t, "a line that is gone", out, "LEFT TO YOU", "Try the linter (T4)", "aipm todo rm")
	if f.text() != without || f.board()["T4"].Code == "" {
		t.Fatalf("after a line was taken out:\n%s", f.text())
	}
}

// A question for the human is a decision, not a todo. An agent that writes one as a todo is told
// so at once, with how to ask it; nothing is refused, and it is told once, when the todo is new.
func TestATodoThatReadsLikeAQuestionIsToBeADecision(t *testing.T) {
	f := newTodoFile(t, "# TODO", "", "## For the human", "", "- [ ] Decide which statistics to store", "- [ ] Put the staging key in .env", "", "## For agents", "", "- [ ] Decide how to split the importer")
	out := f.sync()
	want(t, "the sync", out, "A QUESTION FOR THE HUMAN IS A DECISION", "Decide which statistics to store (T1)", "aipm ask", "aipm todo done T1 --not-needed")
	if strings.Contains(out, "staging key (T2) reads") || strings.Contains(out, "split the importer (T3) reads") {
		t.Errorf("what only the human can do, and what is for agents, is no question for the human:\n%s", out)
	}
	if b := f.board(); b["T1"].State != gen.TodoStateOpen {
		t.Errorf("it is on the board all the same: %+v", b["T1"])
	}
	if out = f.sync(); strings.Contains(out, "A QUESTION") {
		t.Errorf("told again with the next sync:\n%s", out)
	}

	// And with the command that adds one.
	_, out, _ = f.run("", "todo", "add", "Approve the new price list", "--for", "human", "--why", testWhy)
	want(t, "the command", out, "Approve the new price list (T4)", "reads like a question", "aipm ask", "aipm todo done T4 --not-needed")
	if _, out, _ = f.run("", "todo", "add", "Renew the domain at the registrar", "--for", "human", "--why", testWhy); strings.Contains(out, "question") {
		t.Errorf("something to do:\n%s", out)
	}
	if _, out, _ = f.run("", "todo", "add", "Decide how to cache the feed"); strings.Contains(out, "question") {
		t.Errorf("a todo for agents:\n%s", out)
	}
}

func TestTodoFileRestoresWhatAIPMLost(t *testing.T) {
	lost := newTodoFile(t, "# TODO", "", "- [ ] Make CI faster (T9)", "- [x] Write the guide (T12)", "- [ ] Just thought of", "", "## For the human", "- [ ] Give me the key (T4)", fileWhy, "- [x] Approve the budget (T11)")
	out := lost.sync()
	b := lost.board()
	if b["T9"].Title != "Make CI faster" || b["T12"].State != gen.TodoStateDone || b["T4"].Owner != "human" || b["T13"].Title != "Just thought of" ||
		b["T11"].Owner != "human" || b["T11"].State != gen.TodoStateDone {
		t.Fatalf("restored, what was finished as finished: %+v", b)
	}
	if strings.Contains(out, "LEFT") {
		t.Fatalf("a finished todo is no news: %s", out)
	}
	want(t, "the new one has the next code", lost.text(), "- [ ] Just thought of (T13)\n")
}

func TestTodoFileIsMadeFromTheBoard(t *testing.T) {
	f := newTodoFile(t)
	if out := f.sync(); !strings.Contains(out, "- [ ] ") {
		t.Fatalf("nothing anywhere: it should say what the file looks like: %s", out)
	}
	if _, err := os.Stat(f.path); err == nil {
		t.Fatal("an empty list makes no file")
	}
	f.run("", "todo", "add", "Make CI faster", "--due", "2031-01-02")
	f.run("", "todo", "add", "Give me the key", "--for", "human", "--why", testWhy)
	f.run("", "todo", "add", "Fill the printer", "--for", "bob")
	f.run("", "todo", "add", "Finished already")
	f.run("", "todo", "done", "T4")
	// From a folder below the root, as everywhere.
	code, out, errOut := f.runIn(filepath.Join(f.dir, "api", "v2"), "", "todo", "sync")
	if code != 0 {
		t.Fatal(errOut)
	}
	want(t, "made from the board", out, "TODO.md", "commit")
	want(t, "the file", f.text(), "# TODO\n", "\n## For the human\n\n- [ ] Give me the key (T2)\n", "\n## For agents\n\n- [ ] Make CI faster (T1, due 2031-01-02)\n", "- [ ] Fill the printer (T3, for bob)\n")
	if strings.Contains(f.text(), "Finished already") {
		t.Fatalf("what is finished needs no line:\n%s", f.text())
	}
	before := f.text()
	if out = f.sync(); f.text() != before || strings.Contains(out, "LEFT") || strings.Contains(out, "WRITTEN") {
		t.Fatalf("what AIPM writes it reads the same: %s\n%s", out, f.text())
	}
}

func TestTodoFileOfTheRightProject(t *testing.T) {
	f := newTodoFile(t, "- [ ] Make CI faster")
	other := filepath.Join(t.TempDir(), "blog")
	os.MkdirAll(filepath.Join(other, ".git"), 0o755)
	f.acrossProjects()
	if code, _, errOut := f.runIn(other, "", "project", "--name", "Blog"); code != 0 {
		t.Fatal(errOut)
	}
	code, _, errOut := f.runIn(other, "", "todo", "sync", "--project", f.project.Handle)
	if code != 1 || !strings.Contains(errOut, "-f") {
		t.Fatalf("the TODO.md here is not that project's: %d %q", code, errOut)
	}
	if code, _, errOut = f.runIn(other, "", "todo", "sync", "--project", f.project.Handle, "-f", f.path); code != 0 {
		t.Fatalf("a file named with -f: %d %q", code, errOut)
	}
	want(t, "the named file", f.text(), "Make CI faster (T1)")
	if code, _, errOut = f.run("", "todo", "sync", "--prune"); code != 2 {
		t.Fatalf("prune is for a JSON list: %d %q", code, errOut)
	}
	// A file that already has another spelling is the one that counts.
	if err := os.Rename(f.path, filepath.Join(f.dir, "Todo.md")); err != nil {
		t.Fatal(err)
	}
	f.path = filepath.Join(f.dir, "Todo.md")
	want(t, "another spelling", f.sync(), "Todo.md")
}

func TestTodoFileKeepsItsBytes(t *testing.T) {
	// Windows line ends, the mark some editors put first, a note below a long title, and a file
	// that other names point to: only what is added differs.
	f := newTodoFile(t)
	real := filepath.Join(f.dir, "docs-todo.md")
	long := "Replace the old importer with the one that reads the new format"
	text := "\ufeff# TODO\r\n\r\n- [ ] " + long + "\r\n  The format is in the docs.\r\n- [ ] Ship it (every month)  \r\n"
	if err := os.WriteFile(real, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, f.path); err != nil {
		t.Fatal(err)
	}
	f.run("", "todo", "add", "Ask for the invoice", "--for", "human", "--why", testWhy)
	f.sync()
	wantText := "\ufeff# TODO\r\n\r\n- [ ] " + long + " (T2)\r\n  The format is in the docs.\r\n- [ ] Ship it (T3, every month)  \r\n\r\n## For the human\r\n\r\n- [ ] Ask for the invoice (T1)\r\n" + fileWhy + "\r\n"
	raw, err := os.ReadFile(real)
	if err != nil || string(raw) != wantText {
		t.Fatalf("%v\n got %q\nwant %q", err, raw, wantText)
	}
	if info, err := os.Lstat(f.path); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the link is gone: %v %v", info, err)
	}
	if info, _ := os.Stat(real); info.Mode().Perm() != 0o600 {
		t.Fatalf("the mode changed: %v", info.Mode())
	}
	if out := f.sync(); strings.Contains(out, "LEFT") || strings.Contains(out, "WRITTEN") {
		t.Fatalf("a second sync: %s", out)
	}
}

func TestTodoFileIsNotOverwrittenWhenItChanged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "TODO.md")
	os.WriteFile(path, []byte("- [ ] Somebody else's words\n"), 0o644)
	if err := rewriteTodoFile(path, "- [ ] What I read\n", "- [ ] What I read (T1)\n"); err == nil {
		t.Fatal("a file that changed meanwhile must not be written")
	}
	if raw, _ := os.ReadFile(path); string(raw) != "- [ ] Somebody else's words\n" {
		t.Fatalf("it was written: %q", raw)
	}
}

func TestTodoFileSameTitleTwice(t *testing.T) {
	f := newTodoFile(t, "# TODO", "## Shop", "- [ ] Write the tests", "## Blog", "- [ ] Write the tests")
	f.sync()
	want(t, "two todos with the same title", f.text(), "## Shop\n- [ ] Write the tests (T1)\n", "## Blog\n- [ ] Write the tests (T2)\n")
	// A finished todo is not what a new line with the same words asks for.
	f.write("# TODO", "- [x] Write the tests (T1)", "- [x] Write the tests (T2)")
	f.sync()
	f.write("# TODO", "- [ ] Write the tests")
	f.sync()
	if b := f.board(); len(b) != 3 || b["T3"].State != gen.TodoStateOpen || b["T1"].State != gen.TodoStateDone {
		t.Fatalf("a new round of the same work: %+v", b)
	}
}

func TestTodoFileRecurringAndTheHumansOwn(t *testing.T) {
	f := newTodoFile(t, "# TODO", "- [ ] Update the dependencies (weekly)", "## For the human", "- [ ] Approve the budget")
	f.sync()
	f.run("", "todo", "done", "T1")
	before := f.text()
	if out := f.sync(); f.text() != before || strings.Contains(out, "LEFT") {
		t.Fatalf("a round that was ticked off changes nothing in the file: %s", out)
	}
	f.write("# TODO", "- [x] Update the dependencies (T1, every week)", "## For the human", "- [x] Approve the budget (T2)")
	out := f.sync()
	want(t, "a box that means nothing to the board", out, "line 2", "comes back every week")
	if strings.Contains(out, "line 4") || strings.Contains(out, "only they") {
		t.Fatalf("the human's todo ticked off in the file needs nothing more: %s", out)
	}
	// An agent ticks off the human's todo through the file, as its own work.
	if b := f.board(); b["T2"].State != gen.TodoStateDone || deref(b["T2"].DoneBy) == "human" {
		t.Fatalf("the human's todo ticked off in the file: %+v", b["T2"])
	}
}

// A todo the human wrote on the board comes into the file; ticked off there, it is ticked off on
// the board with the human's words, and what the human ticked off on the board stays ticked off.
func TestTodoFileTicksOffWhatTheHumanWrote(t *testing.T) {
	f := newTodoFile(t, "# TODO", "- [ ] Write the tests")
	f.sync()
	f.humanAdds("Renew the domain", "human", "")
	f.humanAdds("Pay the hosting bill", "human", "")
	f.sync()
	want(t, "the human's todos in the file", f.text(), "- [ ] Renew the domain (T2)", "- [ ] Pay the hosting bill (T3)")
	f.write(strings.TrimSuffix(strings.Replace(f.text(), "- [ ] Renew the domain (T2)", "- [x] Renew the domain, reworded (T2)", 1), "\n"))
	out := f.sync()
	b := f.board()
	if b["T2"].State != gen.TodoStateDone || b["T2"].Title != "Renew the domain" {
		t.Fatalf("ticked off in the file, with the human's words: %+v\n%s", b["T2"], out)
	}
	// The human opens it again on the board: the file is told so, not that only they may tick it.
	f.human("T2", gen.TodoPatch{Done: ptr(false)})
	if out := f.sync(); !strings.Contains(out, "was opened again on the board") || strings.Contains(out, "only they") || f.board()["T2"].State != gen.TodoStateOpen {
		t.Fatalf("reopened on the board after an agent ticked it off: %s %+v", out, f.board()["T2"])
	}
	// The human ticks one off on the board; the file unticked does not reopen it, it is ticked there.
	f.human("T3", gen.TodoPatch{Done: ptr(true)})
	f.sync()
	if !strings.Contains(f.text(), "- [x] Pay the hosting bill (T3)") || f.board()["T3"].State != gen.TodoStateDone {
		t.Fatalf("what the human ticked off on the board: %q %+v", f.text(), f.board()["T3"])
	}
}

func TestTodoFileThatWasDeletedIsWrittenAgain(t *testing.T) {
	f := newTodoFile(t, "# TODO", "- [ ] Make CI faster", "- [ ] Write the guide")
	f.sync()
	f.run("", "todo", "done", "T2")
	if err := os.Remove(f.path); err != nil {
		t.Fatal(err)
	}
	want(t, "the output", f.sync(), "is written from the board")
	want(t, "the file", f.text(), "## For agents\n\n- [ ] Make CI faster (T1)\n")
	f.run("", "todo", "done", "T1")
	os.Remove(f.path)
	if out := f.sync(); strings.Contains(out, "is written") {
		t.Fatalf("with nothing to be done no file is written, and none is claimed: %s", out)
	}
}

func TestTodoFileWhatTheHumanOpensAgainStaysOpen(t *testing.T) {
	f := newTodoFile(t, "# TODO", "- [ ] Make CI faster")
	f.sync()
	f.human("T1", gen.TodoPatch{Done: ptr(true)})
	f.sync() // the box is crossed in the file
	f.human("T1", gen.TodoPatch{Done: ptr(false)})
	want(t, "the output", f.sync(), "LEFT TO YOU", "opened again")
	if b := f.board(); b["T1"].State != gen.TodoStateOpen {
		t.Fatalf("the sync ticked it off again: %+v", b["T1"])
	}
}

func TestTodoFileNotesMayNameOtherTodos(t *testing.T) {
	f := newTodoFile(t, "# TODO", "- [ ] Make CI faster")
	f.sync()
	f.write("# TODO", "- [ ] Write the guide", "  Blocked by Make CI faster (T1)", "- [ ] Make CI faster (T1)")
	f.sync()
	want(t, "the file", f.text(), "- [ ] Write the guide (T2)\n  Blocked by Make CI faster (T1)\n")
	if b := f.board(); b["T1"].Title != "Make CI faster" || b["T2"].Notes != "Blocked by Make CI faster (T1)" {
		t.Fatalf("on the board: %+v", b)
	}
}

func TestTodoFileTakesBackADateAndARhythm(t *testing.T) {
	f := newTodoFile(t, "# TODO", "- [ ] Make CI faster (due 2031-01-02)", "- [ ] Update the dependencies (weekly)")
	f.sync()
	f.run("", "todo", "done", "T2")
	f.write("# TODO", "- [ ] Make CI faster (T1)", "- [ ] Update the dependencies (T2)")
	out := f.sync()
	b := f.board()
	if b["T1"].DueAt != nil || b["T2"].Recurrence != nil || strings.Contains(out, "LEFT") {
		t.Fatalf("taken out of the file: %+v\n%s", b, out)
	}
	// What the human sets there stays, and the agent hears of it.
	due := *localDay("2031-05-06")
	f.human("T1", gen.TodoPatch{DueAt: &due})
	want(t, "a date from the board", f.sync(), "LEFT TO YOU", "when it is due", "(T1, due 2031-05-06)")
	if b = f.board(); b["T1"].DueAt == nil {
		t.Fatal("the sync took the human's date away")
	}
}

func TestTodoFileThatCannotBeWrittenLosesNothing(t *testing.T) {
	if os.Getuid() == 0 {
		t.Log("root writes read-only files: the file is made a folder for a moment instead")
	}
	f := newTodoFile(t, "# TODO", "- [ ] Make CI faster")
	f.sync()
	if _, err := f.svc.CreateTodo(context.Background(), f.project.Handle, gen.TodoCreate{Title: "Deploy the hotfix", Owner: ptr("ai")}, core.Caller{Human: true}); err != nil {
		t.Fatal(err)
	}
	writeTodoFile = func(string, string, string) error { return os.ErrPermission }
	defer func() { writeTodoFile = rewriteTodoFile }()
	if code, _, errOut := f.run("", "todo", "sync"); code != 1 || !strings.Contains(errOut, "could not be written") {
		t.Fatalf("a file that cannot be written: %d %q", code, errOut)
	}
	writeTodoFile = rewriteTodoFile
	f.sync()
	want(t, "the next sync", f.text(), "- [ ] Deploy the hotfix (T2)\n")
}

func TestTodoFileOldFinishedLinesTakeNoNewTodo(t *testing.T) {
	f := newTodoFile(t, "# TODO", "- [x] Update the dependencies", "- [ ] Update the dependencies")
	if _, err := f.svc.CreateTodo(context.Background(), f.project.Handle, gen.TodoCreate{Title: "Write the guide", Owner: ptr("ai")}, core.Caller{Human: true}); err != nil {
		t.Fatal(err)
	}
	f.write("# TODO", "- [x] Write the guide", "- [x] Update the dependencies", "- [ ] Update the dependencies")
	f.sync()
	if b := f.board(); len(b) != 2 || b["T1"].State != gen.TodoStateOpen || b["T2"].State != gen.TodoStateOpen {
		t.Fatalf("on the board: %+v", b)
	}
	want(t, "the file", f.text(), "- [x] Write the guide\n- [x] Update the dependencies\n- [ ] Update the dependencies (T2)\n- [ ] Write the guide (T1)\n")
}

func TestTodoFileWithKeysThatLookLikeCodes(t *testing.T) {
	f := newTodoFile(t)
	// An older list was mirrored with keys of its own: T1 is "T2" there, and the other way round.
	if code, _, errOut := f.run(`{"todos":[{"ref":"T2","title":"First"},{"ref":"T1","title":"Second"}]}`, "todo", "sync", "-f", "-"); code != 0 {
		t.Fatal(errOut)
	}
	b := f.board()
	first, second := "", ""
	for code, td := range b {
		if td.Title == "First" {
			first = code
		} else {
			second = code
		}
	}
	f.write("# TODO", "- [ ] First", "- [x] Second ("+second+")")
	f.sync()
	want(t, "the file", f.text(), "- [ ] First ("+first+")\n- [x] Second ("+second+")\n")
	if b = f.board(); len(b) != 2 || b[first].State != gen.TodoStateOpen || b[second].State != gen.TodoStateDone || b[first].Title != "First" {
		t.Fatalf("mixed up: %+v", b)
	}
}

func TestTodoFileBracketsOverTwoLines(t *testing.T) {
	f := newTodoFile(t, "# TODO", "- [ ] Update all the dependencies of the server and the web client (every", "  week)", "  Read the release notes first.")
	f.sync()
	want(t, "the file", f.text(), "web client (T1, every\n  week)\n  Read the release notes first.\n")
	before := f.text()
	if out := f.sync(); f.text() != before || strings.Contains(out, "LEFT") || len(f.board()) != 1 || f.board()["T1"].Recurrence == nil {
		t.Fatalf("read again: %s\n%+v", out, f.board())
	}
}

func TestTodoFileTitlesAreKept(t *testing.T) {
	for line, title := range map[string]string{
		"Fix imports in __init__.py":              "Fix imports in __init__.py",
		"Explain `a**b**c` in the docs":           "Explain `a**b**c` in the docs",
		"Read [the guide](https://example.com/g)": "Read [the guide](https://example.com/g)",
		"**Approve** the budget":                  "Approve the budget",
		"T3-micro instances are too small":        "T3-micro instances are too small",
		"T4 slides for the talk":                  "T4 slides for the talk",
		"Compute 2 ** 3 and 3 ** 2":               "Compute 2 ** 3 and 3 ** 2",
	} {
		doc, err := parseTodoFile([]byte("- [ ] " + line))
		if err != nil || len(doc.entries) != 1 || doc.entries[0].title != title || doc.entries[0].code != "" {
			t.Errorf("%q is read as %+v %v", line, doc.entries, err)
		}
	}
	// The human's words on the board are not changed by a round through the file.
	f := newTodoFile(t, "# TODO")
	if _, err := f.svc.CreateTodo(context.Background(), f.project.Handle, gen.TodoCreate{Title: "Read **all** of it", Owner: ptr("ai")}, core.Caller{Human: true}); err != nil {
		t.Fatal(err)
	}
	f.sync()
	f.sync()
	if got := f.board()["T1"].Title; got != "Read **all** of it" {
		t.Fatalf("on the board: %q", got)
	}
}

// Whatever the file looks like and whatever happened on the board: a sync only adds to the
// file, and once the agent has done what it was told, a further one has nothing to say.
func TestTodoFileOnlyGrows(t *testing.T) {
	pieces := []string{
		// No part for the human: a todo for them needs a why, which lines put together by chance do
		// not have (TestATodoFileSaysWhyForTheHuman holds that rule).
		"# TODO", "## For the system", "## For agents", "### Later", "## Phase 2 (T3)", "", "", "Some text (T1) here.", "- a plain line", "  indented text", "\tindented with a tab",
		"- [ ] Make CI faster", "- [ ] Make CI faster", "- [x] Finished long ago", "* [ ] **Approve** the budget (due 2031-01-02)", "1. [ ] Update the dependencies (every 2 weeks)",
		"- [ ] A long title that a formatter has wrapped since it does not fit on", "  one line of the file", "- [ ] A long title with its brackets on two lines, such as formatters do (every", "  month)",
		"  - [ ] a step of it", "  - file=ci.yml", "  Blocked by Make CI faster (T1)", "```", "- [ ] in a code block", "```", "<!-- hidden -->", "- [ ]", "- [] no box", "- [ ] Windows line\r", "> - [ ] quoted",
	}
	for seed := range int64(40) {
		rnd := rand.New(rand.NewSource(seed))
		var lines []string
		for range 4 + rnd.Intn(14) {
			lines = append(lines, pieces[rnd.Intn(len(pieces))])
		}
		f := newTodoFile(t, lines...)
		ctx, human := context.Background(), core.Caller{Human: true}
		grown := func(before string) {
			t.Helper()
			after := strings.Split(f.text(), "\n")
			at := 0
			for _, line := range strings.Split(strings.TrimRight(before, "\n"), "\n") {
				for ; at < len(after) && !grewFrom(after[at], line); at++ {
				}
				if at == len(after) {
					t.Fatalf("seed %d: the line %q is gone or changed\nbefore:\n%s\nafter:\n%s", seed, line, before, f.text())
				}
				at++
			}
		}
		before := f.text()
		f.sync()
		grown(before)
		again := f.text()
		if out := f.sync(); f.text() != again || strings.Contains(out, "WRITTEN") || strings.Contains(out, "LEFT") {
			t.Fatalf("seed %d: the second sync has something to say: %s\n%s", seed, out, again)
		}
		for code, td := range f.board() {
			switch rnd.Intn(5) {
			case 0:
				f.human(code, gen.TodoPatch{Done: ptr(true)})
			case 1:
				f.human(code, gen.TodoPatch{Title: ptr(td.Title + " today")})
			case 2:
				if err := f.svc.DeleteTodo(ctx, td.Id, human); err != nil {
					t.Fatal(err)
				}
			}
		}
		if _, err := f.svc.CreateTodo(ctx, f.project.Handle, gen.TodoCreate{Title: "Call the bank", Notes: ptr("# Ask\n\n- [ ] for the card\n- by=phone")}, human); err != nil {
			t.Fatal(err)
		}
		board, before := f.board(), f.text()
		if doc, err := parseTodoFile([]byte(before)); err != nil || doc.open > 0 {
			if code, _, errOut := f.run("", "todo", "sync"); code != 1 || f.text() != before || !strings.Contains(errOut, "never closed") {
				t.Fatalf("seed %d: an open block: %d %q", seed, code, errOut)
			}
			continue
		}
		f.sync()
		grown(before)
		for code, td := range f.board() {
			if was := board[code]; td.Title != was.Title || td.State != was.State || td.Owner != was.Owner {
				t.Fatalf("seed %d: a sync changed the board behind the human's back: %+v, was %+v\n%s", seed, td, was, before)
			}
		}
		if len(f.board()) != len(board) {
			t.Fatalf("seed %d: %d todos on the board, %d before the sync", seed, len(f.board()), len(board))
		}
		if !strings.Contains(f.text(), "- [ ] Call the bank (T") {
			t.Fatalf("seed %d: the human's new todo is not in the file:\n%s", seed, f.text())
		}
	}
}

// grewFrom reports whether a line of the file is what was there before, with a code or a
// crossed box added at most.
func grewFrom(now, before string) bool {
	if now == before {
		return true
	}
	added := regexp.MustCompile(` \(T\d+\)|T\d+, `)
	return added.ReplaceAllString(now, "") == added.ReplaceAllString(before, "") ||
		added.ReplaceAllString(strings.Replace(now, "[x]", "[ ]", 1), "") == added.ReplaceAllString(before, "")
}

// An older server knows neither codes nor what the file said before: it would add every todo a
// second time. The command finds out before it sends anything.
func TestTodoFileNeedsAServerThatKnowsIt(t *testing.T) {
	f := newTodoFile(t, "# TODO", "- [ ] Make CI faster")
	target, _ := url.Parse(f.url)
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.ModifyResponse = func(res *http.Response) error {
		if res.Request.URL.Path == "/api/v1/health" {
			res.Body = io.NopCloser(strings.NewReader(`{"status":"ok","version":"0.1.0","time":"2026-12-16T09:00:00Z"}`))
			res.ContentLength = -1
			res.Header.Del("Content-Length")
		}
		return nil
	}
	old := httptest.NewServer(proxy)
	defer old.Close()
	before, real := f.text(), f.url
	f.url = old.URL
	code, _, errOut := f.run("", "todo", "sync")
	if code != 1 || !strings.Contains(errOut, "the server is AIPM 0.1.0 and cannot mirror a TODO.md yet") {
		t.Fatalf("an old server: %d %q", code, errOut)
	}
	// Installing a newer server is the human's job (the human, 2026-12-30): the command says so,
	// and tells whoever reads it, mostly an agent, to update nothing.
	want(t, "what it says", errOut, "Installing a newer one is the human's job: tell them", "The file stays the main copy meanwhile; nothing was changed")
	if strings.Contains(errOut, "update it") {
		t.Errorf("it tells the reader to update the server:\n%s", errOut)
	}
	if f.url = real; f.text() != before || len(f.board()) != 0 {
		t.Fatalf("something was changed: %s %+v", f.text(), f.board())
	}
}

func (f *todoFile) humanAdds(title, owner, notes string) {
	f.t.Helper()
	in := gen.TodoCreate{Title: title, Owner: &owner}
	if notes != "" {
		in.Notes = &notes
	}
	if _, err := f.svc.CreateTodo(context.Background(), f.project.Handle, in, core.Caller{Human: true}); err != nil {
		f.t.Fatal(err)
	}
}

// quiet syncs once more and expects that there is nothing to say or to write.
func (f *todoFile) quiet() {
	f.t.Helper()
	before, board := f.text(), f.board()
	if out := f.sync(); f.text() != before || strings.Contains(out, "LEFT") || strings.Contains(out, "WRITTEN") || len(f.board()) != len(board) {
		f.t.Fatalf("a further sync has something to say: %s\n%s", out, f.text())
	}
}

func TestTodoFileRefsThatAreOtherCodes(t *testing.T) {
	f := newTodoFile(t)
	f.run("", "todo", "add", "First", "--ref", "T2")
	f.run("", "todo", "add", "Second", "--ref", "T1")
	f.write("# TODO", "- [ ] First", "- [ ] Second")
	f.sync()
	want(t, "the file", f.text(), "- [ ] First (T1)\n- [ ] Second (T2)\n")
	f.quiet()
}

func TestTodoFileSameCodeOtherTodo(t *testing.T) {
	// AIPM lost its data, and the human has already written something new there: it is T1 too.
	f := newTodoFile(t, "# TODO", "- [ ] Make CI faster (T1)", "- [ ] Write the guide (T2)")
	f.humanAdds("Call the bank", "ai", "")
	out := f.sync()
	want(t, "the output", out, "LEFT TO YOU", "line 2", "Call the bank", "Make CI faster")
	if b := f.board(); b["T1"].Title != "Call the bank" || b["T2"].Title != "Write the guide" || len(b) != 2 {
		t.Fatalf("on the board: %+v", b)
	}
	f.write("# TODO", "- [ ] Make CI faster", "- [ ] Write the guide (T2)")
	f.sync()
	want(t, "the file", f.text(), "- [ ] Make CI faster (T3)\n", "- [ ] Call the bank (T1)\n")
	f.quiet()
}

func TestTodoFileNewLinesDoNotTakeTheirNeighbours(t *testing.T) {
	f := newTodoFile(t, "# TODO", "## For agents", "- Backend", "  - [ ] Fix the login", "  - [ ] Order paper", "", "Text.")
	f.sync()
	f.write("# TODO", "## For agents", "- Backend", "  - [ ] Fix the login (T1)", "  - [ ] Order paper (T2, for bob)", "", "Text.")
	f.humanAdds("Write the guide", "ai", "")
	f.sync()
	want(t, "the file", f.text(), "  - [ ] Fix the login (T1)\n  - [ ] Order paper (T2, for bob)\n- [ ] Write the guide (T3)\n\nText.\n")
	f.quiet()
	if b := f.board(); len(b) != 3 || b["T3"].Notes != "" {
		t.Fatalf("on the board: %+v", b)
	}
}

func TestTodoFileOpenBlocks(t *testing.T) {
	// What is below an open block or comment is not read, so nothing is written there.
	for _, open := range []string{"```", "<!-- later"} {
		f := newTodoFile(t, "# TODO", "- [ ] Make CI faster (T1)", open)
		f.humanAdds("Call the bank", "human", "")
		f.write("# TODO", "- [ ] Make CI faster", open, "more")
		before := f.text()
		code, _, errOut := f.run("", "todo", "sync")
		if code != 1 || !strings.Contains(errOut, "never closed") || f.text() != before {
			t.Fatalf("%s: %d %q\n%s", open, code, errOut, f.text())
		}
	}
	// One line with three backticks at both ends is no block.
	f := newTodoFile(t, "# TODO", "- [ ] Make CI faster", "", "```make ci``` does it.", "", "- [ ] Write the guide")
	f.sync()
	f.quiet()
	if len(f.board()) != 2 {
		t.Fatalf("on the board: %+v", f.board())
	}
}

func TestTodoFileKeepsTheHumansNotes(t *testing.T) {
	f := newTodoFile(t, "# TODO")
	f.humanAdds("Fix the login", "ai", "Only fails in Safari, see ticket 12")
	f.write("# TODO", "- [ ] Fix the login", "  Seen in the logs")
	want(t, "the output", f.sync(), "LEFT TO YOU", "its notes", "Only fails in Safari")
	if b := f.board(); b["T1"].Notes != "Only fails in Safari, see ticket 12" {
		t.Fatalf("on the board: %+v", b)
	}
}

func TestTodoFileTellsTheHumansWordsAsTheyAre(t *testing.T) {
	f := newTodoFile(t, "# TODO")
	notes := "- by=phone\n\n    indented  \n# Not a heading"
	f.humanAdds("T4: ask Bob about the port", "ai", notes)
	meta := map[string]string{"empty": "", "long": "two\nlines"}
	f.human("T1", gen.TodoPatch{Metadata: &meta})
	f.sync()
	f.quiet()
	b := f.board()["T1"]
	if b.Title != "T4: ask Bob about the port" || b.Notes != strings.TrimSpace(notes) || len(b.Metadata) != 2 || b.Metadata["long"] != "two\nlines" {
		t.Fatalf("on the board: %+v\n%s", b, f.text())
	}
	// And the file can still change them.
	f.write("# TODO", "- [ ] T4: ask Bob about the port (T1)", "  By mail")
	f.sync()
	if b = f.board()["T1"]; b.Notes != "By mail" || len(b.Metadata) != 0 {
		t.Fatalf("changed in the file: %+v", b)
	}
}

func TestTodoFilePutsTodosUnderTheRightHeading(t *testing.T) {
	f := newTodoFile(t, "# TODO", "## For the human", "- [ ] Check the logs", "- [ ] Approve the budget")
	f.sync()
	f.write("# TODO", "## For the human", "- [ ] Approve the budget (T2)", "- [ ] Check the disk (T3, for ai)")
	f.sync()
	f.humanAdds("Write the guide", "ai", "")
	f.humanAdds("Fill the printer", "bob", "")
	f.sync()
	f.humanAdds("Buy paper", "bob", "")
	f.sync()
	want(t, "the file", f.text(), "## For agents\n\n- [ ] Write the guide (T4)\n", "## For others\n\n- [ ] Fill the printer (T5, for bob)\n- [ ] Buy paper (T6, for bob)\n")
	if strings.Count(f.text(), "## For others") != 1 {
		t.Fatalf("one section for others is enough:\n%s", f.text())
	}
	if b := f.board(); b["T4"].Owner != "ai" || b["T6"].Owner != "bob" || b["T3"].Owner != "ai" {
		t.Fatalf("on the board: %+v", b)
	}
}

func TestTodoFileBracketsThatAreWords(t *testing.T) {
	for line, title := range map[string]string{
		"Render the logo (3D)": "Render the logo (3D)", "Swim a length (50m)": "Swim a length (50m)", "Plan the launch (day)": "Plan the launch (day)",
		"Water the plants (weekly)": "Water the plants", "Water the plants (every 3d)": "Water the plants", "Water the plants (every day)": "Water the plants",
	} {
		doc, err := parseTodoFile([]byte("- [ ] " + line))
		if err != nil || doc.entries[0].title != title || (doc.entries[0].every != nil) != (line != title) {
			t.Errorf("%q is read as %+v %v", line, doc.entries, err)
		}
	}
}

func TestTodoFileAChoreStartsOnItsDate(t *testing.T) {
	f := newTodoFile(t, "# TODO", "- [ ] Update the dependencies (due 2031-01-02)")
	f.sync()
	f.write("# TODO", "- [ ] Update the dependencies (T1, every week, due 2031-01-02)")
	f.sync()
	if b := f.board()["T1"]; b.Recurrence == nil || b.DueAt == nil || !b.DueAt.Equal(*localDay("2031-01-02")) {
		t.Fatalf("on the board: %+v", b)
	}
	f.quiet()
}

func TestTodoFileTwoSessionsAtOnce(t *testing.T) {
	// Both read the file before either has written it: the same line is the same todo.
	f := newTodoFile(t, "# TODO", "- [ ] Make CI faster", "- [ ] Make CI faster")
	writeTodoFile = func(string, string, string) error { return errors.New("the file was changed meanwhile") }
	f.run("", "todo", "sync")
	f.human("T1", gen.TodoPatch{Title: ptr("Make CI much faster")})
	f.run("", "todo", "sync")
	writeTodoFile = rewriteTodoFile
	f.sync()
	if b := f.board(); len(b) != 2 {
		t.Fatalf("doubled: %+v", b)
	}
}

// A todo closed as not needed is crossed out with "not needed" in its brackets, both ways.
func TestTodoFileSaysNotNeeded(t *testing.T) {
	f := newTodoFile(t, "# TODO", "", "- [ ] Make CI faster", "- [ ] Write the guide", "- [ ] Update the dependencies (every week)",
		"- [ ] T4: Rename the tables", "", "## For the human", "", "- [ ] Order a larger machine", "- [ ] Give me the staging key")
	f.sync()
	// The line that says T4 keeps it; the others get the codes after it.
	f.human("T8", gen.TodoPatch{NotNeeded: ptr(true), Reply: ptr("We stay on the one we have")})
	f.human("T9", gen.TodoPatch{Done: ptr(true)})
	f.human("T4", gen.TodoPatch{NotNeeded: ptr(true)})
	out := f.sync()
	want(t, "what was written", out, "Order a larger machine (T8)  closed as not needed on the board by the human")
	wantText := strings.Join([]string{"# TODO", "", "- [ ] Make CI faster (T5)", "- [ ] Write the guide (T6)", "- [ ] Update the dependencies (T7, every week)",
		"- [x] T4: Rename the tables (not needed)", "", "## For the human", "", "- [x] Order a larger machine (T8, not needed)", "- [x] Give me the staging key (T9)", ""}, "\n")
	if got := f.text(); got != wantText {
		t.Fatalf("the file after the sync:\n%s\nwant:\n%s", got, wantText)
	}
	if out = f.sync(); strings.Contains(out, "WRITTEN") || strings.Contains(out, "LEFT") {
		t.Fatalf("both say the same now: %s", out)
	}

	// An agent crosses out a line as not needed, a recurring one too: the board follows.
	f.write(strings.Split(strings.NewReplacer("- [ ] Write the guide (T6)", "- [x] Write the guide (T6, not needed)",
		"- [ ] Update the dependencies (T7, every week)", "- [x] Update the dependencies (T7, every week, not needed)").Replace(wantText), "\n")...)
	before := f.text()
	out = f.sync()
	b := f.board()
	for _, code := range []string{"T6", "T7"} {
		if td := b[code]; td.State != gen.TodoStateDone || td.Resolution == nil || *td.Resolution != gen.TodoResolutionNotNeeded {
			t.Errorf("%s crossed out as not needed in the file: %+v", code, td)
		}
	}
	if f.text() != before || strings.Contains(out, "LEFT") {
		t.Fatalf("nothing to write back: %s\n%s", out, f.text())
	}
	doc, err := parseTodoFile([]byte("- [x] Write the guide (not needed)\n- [ ] Open box (T9, not needed)\n"))
	if err != nil || !doc.entries[0].notNeeded || doc.entries[0].title != "Write the guide" || doc.entries[0].forBoard(nil).NotNeeded == nil {
		t.Fatalf("not needed without a code: %+v %v", doc.entries, err)
	}
	if doc.entries[1].forBoard(nil).NotNeeded != nil {
		t.Errorf("an open box is not closed by the words beside it: %+v", doc.entries[1])
	}
}

// The round of a chore rests that the human ticked off, and an agent crosses the chore out for
// good. Following what the sync says never loses that, and never closes what the human opened again.
func TestTodoFileSaysNotNeededWhileTheHumansRoundRests(t *testing.T) {
	f := newTodoFile(t, "# TODO", "", "## For the human", "", "- [ ] Update the dependencies (every week)")
	f.sync()
	f.human("T1", gen.TodoPatch{Done: ptr(true)})
	f.write("# TODO", "", "## For the human", "", "- [x] Update the dependencies (T1, every week, not needed)", "")
	before := f.text()
	out := f.sync()
	want(t, "what is left", out, "the human ticked off this round", "closed as not needed once it is due again", "Leave the line as it is")
	if strings.Contains(out, "leave its box empty") {
		t.Errorf("an emptied box would lose it: %s", out)
	}
	f.human("T1", gen.TodoPatch{Done: ptr(false)})
	out = f.sync()
	want(t, "opened again", out, "was opened again on the board: empty its box")
	if td := f.board()["T1"]; td.State != gen.TodoStateOpen || f.text() != before {
		t.Errorf("the human opened it again: %+v\n%s", td, f.text())
	}
}

// An agent's line for the human says why, in the file as on the board: a line "Why: ..." under
// it. Without one the list is not taken, and the answer says what to write.
func TestATodoFileSaysWhyForTheHuman(t *testing.T) {
	f := newTodoFile(t)
	lines := func(under ...string) {
		t.Helper()
		text := append([]string{"# TODO", "", "- [ ] Make CI faster", "", "## For the human", "", "- [ ] Point the domain to the new server"}, under...)
		if err := os.WriteFile(f.path, []byte(strings.Join(text, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	lines("  At the registrar.")
	code, out, errOut := f.run("", "todo", "sync")
	if code == 0 {
		t.Fatalf("a line for the human without a why was taken:\n%s", out)
	}
	want(t, "the refusal", errOut, "1 todo of the list is not in the format", `"Point the domain to the new server": the notes do not say why`,
		`begin a paragraph of the notes with "Why:"`, "why this is theirs to do and not yours", "what waits on it")
	if len(f.board()) != 0 {
		t.Errorf("nothing of a refused list is on the board: %+v", f.board())
	}

	lines("  Why: only you have the login of the registrar, and the launch on Friday waits on it.", "", "  1. Sign in at registrar.example", "  2. Set the A record to 203.0.113.7")
	if out := f.sync(); strings.Contains(out, "LEFT TO YOU") {
		t.Fatalf("with a why there is nothing left to do:\n%s", out)
	}
	td := f.board()["T2"]
	if td.Owner != "human" || deref(td.Why) != "only you have the login of the registrar, and the launch on Friday waits on it." ||
		deref(td.How) != "1. Sign in at registrar.example\n2. Set the A record to 203.0.113.7" || td.NotInFormat != nil {
		t.Fatalf("on the board: %+v", td)
	}
	raw, _ := os.ReadFile(f.path)
	want(t, "the file keeps its line", string(raw), "- [ ] Point the domain to the new server (T2)\n  Why: only you have the login of the registrar")

	// With the command, and what the command wrote comes into the file with its why.
	if code, _, errOut := f.run("", "todo", "add", "Renew the certificate of the shop", "--for", "human"); code == 0 || !strings.Contains(errOut, "the notes do not say why") {
		t.Errorf("the command without --why: %d %q", code, errOut)
	}
	if code, _, errOut := f.run("", "todo", "add", "Renew the certificate of the shop", "--for", "human", "--why", testWhy, "--note", "It runs out on the 14th."); code != 0 {
		t.Fatal(errOut)
	}
	f.sync()
	raw, _ = os.ReadFile(f.path)
	want(t, "the file after the command", string(raw), "- [ ] Renew the certificate of the shop (T3)\n  Why: "+testWhy+"\n\n  It runs out on the 14th.\n")
	// And the why can be changed alone.
	if code, _, errOut := f.run("", "todo", "edit", "T3", "--why", "the certificate is bought with your card, and the shop shows a warning from the 14th on."); code != 0 {
		t.Fatal(errOut)
	}
	if td := f.board()["T3"]; deref(td.Why) != "the certificate is bought with your card, and the shop shows a warning from the 14th on." || deref(td.How) != "It runs out on the 14th." {
		t.Errorf("a why changed with the command: %+v", td)
	}
}

// The command writes the why into the notes itself, where every server keeps it: one from before
// the rule knows no field for it, and would take the todo without its reason.
func TestTheCommandSendsTheWhyInTheNotes(t *testing.T) {
	f := newTodoFile(t)
	board, err := url.Parse(f.url)
	if err != nil {
		t.Fatal(err)
	}
	var bodies []string
	pass := httputil.NewSingleHostReverseProxy(board)
	seen := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" || r.Method == "PATCH" {
			raw, _ := io.ReadAll(r.Body)
			bodies = append(bodies, r.Method+" "+string(raw))
			r.Body = io.NopCloser(strings.NewReader(string(raw)))
		}
		pass.ServeHTTP(w, r)
	}))
	t.Cleanup(seen.Close)
	env := map[string]string{"AIPM_URL": seen.URL, "CLAUDE_CODE_SESSION_ID": "abc", "USER": "tester", "HOME": f.home}
	if code, _, errOut := f.runEnv(f.dir, env, "todo", "add", "Point the domain to the new server", "--for", "human", "--why", testWhy, "--note", "At the registrar."); code != 0 {
		t.Fatal(errOut)
	}
	last := bodies[len(bodies)-1]
	if !strings.HasPrefix(last, "POST ") || !strings.Contains(last, `"notes":"Why: `+testWhy+`\n\nAt the registrar."`) || strings.Contains(last, `"why"`) {
		t.Fatalf("what the command sent for a new todo: %s", last)
	}
	if code, _, errOut := f.runEnv(f.dir, env, "todo", "edit", "T1", "--why", "the registrar lets only the owner of the account change the address, and that is you."); code != 0 {
		t.Fatal(errOut)
	}
	last = bodies[len(bodies)-1]
	if !strings.HasPrefix(last, "PATCH ") || !strings.Contains(last, `"notes":"Why: the registrar lets only the owner of the account change the address, and that is you.\n\nAt the registrar."`) || strings.Contains(last, `"why"`) {
		t.Fatalf("what the command sent for a changed why: %s", last)
	}
	// Said twice, it says so before anything is sent.
	n := len(bodies)
	for _, note := range []string{"Why: " + testWhy, "    Why: " + testWhy + "\n\nSteps."} {
		if code, _, errOut := f.runEnv(f.dir, env, "todo", "add", "Renew the certificate", "--for", "human", "--why", testWhy, "--note", note); code == 0 ||
			!strings.Contains(errOut, "says why twice") || len(bodies) != n {
			t.Errorf("a why given twice (%q): %d %q, sent %d", note, code, errOut, len(bodies)-n)
		}
	}
}

// What the command shows as the way to write the list is taken when it is written like that.
func TestTheShownShapeOfATodoFileIsTaken(t *testing.T) {
	f := newTodoFile(t)
	if err := os.WriteFile(f.path, []byte(todoFileShape), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := f.run("", "todo", "sync"); code != 0 || strings.Contains(out, "LEFT TO YOU") {
		t.Fatalf("the shape that the command shows: %d %q\n%s", code, errOut, out)
	}
	if td := f.board()["T1"]; td.Owner != "human" || td.Why == nil {
		t.Errorf("its todo for the human: %+v", td)
	}
}

// A line that says why is the first of the notes, also in small letters under a title so long
// that the next line could be the rest of it.
func TestAWhyLineIsNeverTheRestOfATitle(t *testing.T) {
	f := newTodoFile(t)
	title := "Point the domain of the shop to the new server at the registrar of the old company"
	if err := os.WriteFile(f.path, []byte("# TODO\n\n## For the human\n\n- [ ] "+title+"\n  why: only you have the login of the registrar, and the launch on Friday waits on it.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.sync()
	if td := f.board()["T1"]; td.Title != title || deref(td.Why) != "only you have the login of the registrar, and the launch on Friday waits on it." {
		t.Fatalf("the todo: %+v", td)
	}
}
