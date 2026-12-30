package cli

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// aWall is what an agent must not write as notes or background: one block of two thousand characters.
var aWall = strings.TrimSpace(strings.Repeat("the release waits for the numbers ", 60))

// before the format: writes straight into the server's data what the server refuses today.
func (f *fixture) beforeTheFormat(statement string, args ...any) {
	f.t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(f.data, "aipm.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		f.t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(statement, args...); err != nil {
		f.t.Fatal(err)
	}
}

// An agent that writes a row of codes above a wall of text is told every point at once, and
// nothing of it reaches the board.
func TestTheCommandSaysWhatIsNotInTheFormat(t *testing.T) {
	f := newFixture(t)
	if code, _, errOut := f.run("", "project", "--name", "Shop"); code != 0 {
		t.Fatal(errOut)
	}
	code, _, errOut := f.run("", "todo", "add", "A1 A2 A3 A4 moved", "--note", aWall)
	if code == 0 {
		t.Fatal("a wall of text was taken")
	}
	want(t, "the refusal of a todo", errOut, "not in the format for todos", "the title names 4 codes (A1, A2, A3 and 1 more; at most 3)",
		"the notes have 2,039 characters (at most 1,200)", "a paragraph of the notes has 2,039 characters (at most 500)", "The format: a title of at most 140 characters")
	if n := strings.Count(strings.TrimSpace(errOut), "\n"); n < 4 {
		t.Errorf("every point on its own line, to be read: %q", errOut)
	}

	code, _, errOut = f.run("", "ask", "Keep the old address for partners?", "--context", aWall, "--option", "keep=Keep it", "--option", "drop="+strings.Repeat("Drop it ", 9))
	if code == 0 {
		t.Fatal("a question with a wall behind it was asked")
	}
	want(t, "the refusal of a question", errOut, "not in the format for questions", "the background has 2,039 characters (at most 2,000)",
		"a paragraph of the background", "the label of option 2 has 71 characters (at most 60)")

	// The list: refused as a whole, with the line named; the file is left as it was.
	list := "# TODO\n\n## For agents\n\n- [ ] Make CI faster\n- [ ] Shorten the report\n  " + aWall + "\n"
	f.write(t, "TODO.md", list)
	code, out, errOut := f.run("", "todo", "sync")
	if code == 0 {
		t.Fatalf("a list with a wall in it was mirrored:\n%s", out)
	}
	want(t, "the refusal of a list", errOut, "1 todo of the list is not in the format for todos", "nothing of the list was taken", `"Shorten the report"`, "a paragraph of the notes has 2,039 characters")
	if got, _ := os.ReadFile(filepath.Join(f.dir, "TODO.md")); string(got) != list {
		t.Errorf("the file was changed though the list was refused:\n%s", got)
	}
	if todos, err := f.svc.ListTodos(t.Context(), f.handle(), "", ""); err != nil || len(todos) != 0 {
		t.Errorf("something of a refused list is on the board: %d, %v", len(todos), err)
	}

	// The same as short paragraphs and a list is taken, and comes to the board as it was written.
	f.write(t, "TODO.md", "# TODO\n\n## For agents\n\n- [ ] Make CI faster\n- [ ] Shorten the report\n  Why: nobody reads 40 pages.\n\n  - keep the numbers\n  - drop the history\n\n  More in docs/report.md.\n")
	if code, _, errOut := f.run("", "todo", "sync"); code != 0 {
		t.Fatal(errOut)
	}
	todos, err := f.svc.ListTodos(t.Context(), f.handle(), "", "")
	if err != nil || len(todos) != 2 {
		t.Fatalf("both are on the board: %d, %v", len(todos), err)
	}
	for _, td := range todos {
		if td.Title == "Shorten the report" && td.Notes != "Why: nobody reads 40 pages.\n\n- keep the numbers\n- drop the history\n\nMore in docs/report.md." {
			t.Errorf("paragraphs and a list do not survive the file: %q", td.Notes)
		}
	}
}

// What stood on the board before the format is named to the agents of its project until it is
// shortened: in the status, and after every sync of the list.
func TestTheStatusNamesWhatDoesNotFitYet(t *testing.T) {
	f := newFixture(t)
	if code, _, errOut := f.run("", "project", "--name", "Shop"); code != 0 {
		t.Fatal(errOut)
	}
	f.write(t, "TODO.md", "# TODO\n\n## For agents\n\n- [ ] Make CI faster\n- [ ] Shorten the report\n\n## For the human\n\n- [ ] Look at the staging site\n"+fileWhy+"\n")
	if code, _, errOut := f.run("", "todo", "sync"); code != 0 {
		t.Fatal(errOut)
	}
	if code, _, errOut := f.run("", "ask", "Keep the old address for partners?"); code != 0 {
		t.Fatal(errOut)
	}
	_, out, _ := f.run("", "status")
	if strings.Contains(out, "not in the format") {
		t.Errorf("everything fits:\n%s", out)
	}

	f.beforeTheFormat(`UPDATE todos SET notes = ? WHERE title IN ('Shorten the report', 'Look at the staging site')`, aWall)
	f.beforeTheFormat(`UPDATE decisions SET context = ?`, aWall)
	_, out, _ = f.run("", "status")
	want(t, "the status", out, "LEFT TO YOU: 2 todos and 1 question are from before the format and not in it",
		"Shorten the report", "Look at the staging site", "Keep the old address for partners?",
		"the notes have 2,039 characters (at most 1,200)", "the background has 2,039 characters (at most 2,000)",
		"shorten a todo in TODO.md, then aipm todo sync", `aipm ask --revise D1 --changed`, "a file of the project")
	if strings.Contains(out, "Make CI faster\n      the") {
		t.Errorf("a todo that fits is named:\n%s", out)
	}

	// The sync says it too, where the agent is at work on the list. The list has had these notes
	// all along: what it does not change is not refused.
	older := "# TODO\n\n## For agents\n\n- [ ] Make CI faster (T1)\n- [ ] Shorten the report (T2)\n  " + aWall +
		"\n\n## For the human\n\n- [ ] Look at the staging site (T3)\n  " + aWall + "\n"
	f.write(t, "TODO.md", older)
	code, out, errOut := f.run("", "todo", "sync")
	if code != 0 {
		t.Fatal(errOut)
	}
	want(t, "the sync", out, "LEFT TO YOU: 2 open todos are from before the format and not in it", "Shorten the report (T2)", "the notes have 2,039 characters")

	// Shortened in the file, it is in the format, and nobody is asked again.
	f.write(t, "TODO.md", strings.ReplaceAll(older, aWall, "Why: nobody reads 40 pages. More in docs/report.md."))
	code, out, errOut = f.run("", "todo", "sync")
	if code != 0 || strings.Contains(out, "not in it") {
		t.Errorf("shortened in the file: %d %s\n%s", code, errOut, out)
	}
	if _, out, _ = f.run("", "status"); !strings.Contains(out, "LEFT TO YOU: 1 question is from before the format and not in it") {
		t.Errorf("the todos are in the format now, the question is not:\n%s", out)
	}
}

// Agents that use the tools are told the format before they write: in the opening, and on each
// tool that writes a todo or a question. A refusal and what is left to them come in tool words.
func TestMCPSaysTheFormat(t *testing.T) {
	f := newFixture(t)
	cs := connectMCP(t, f, f.dir)
	opening := cs.InitializeResult().Instructions
	for _, part := range []string{"have a format", "refused", "140", "1,200", "200", "2,000", "a file of the project"} {
		if !strings.Contains(opening, part) {
			t.Errorf("the opening does not say %q:\n%s", part, opening)
		}
	}
	if len(opening) > 4000 {
		t.Errorf("the opening has %d characters: clients cut it at 4000", len(opening))
	}
	tools, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	says := map[string][]string{
		"todo_add":     {"at most 140 characters", "at most 1,200", "refused"},
		"todo_update":  {"at most 140 characters", "at most 1,200"},
		"todo_sync":    {"at most 140 characters", "at most 1,200", "refused"},
		"decision_ask": {"at most 200 characters", "at most 2,000", "at most 60", "refused"},
	}
	for _, tool := range tools.Tools {
		for _, part := range says[tool.Name] {
			if !strings.Contains(tool.Description, part) {
				t.Errorf("%s does not say %q: %s", tool.Name, part, tool.Description)
			}
		}
		delete(says, tool.Name)
	}
	if len(says) > 0 {
		t.Errorf("tools that are not there: %v", says)
	}

	if _, isErr := call(t, cs, "project_open", map[string]any{"name": "Shop"}); isErr {
		t.Fatal("project_open failed")
	}
	text, isErr := call(t, cs, "todo_add", map[string]any{"title": "A1 A2 A3 A4 moved", "note": aWall})
	if !isErr || !strings.Contains(text, "not in the format for todos") || !strings.Contains(text, "the title names 4 codes") || strings.Contains(text, "aipm ") {
		t.Errorf("a wall of text through the tools: %v %q", isErr, text)
	}
	text, isErr = call(t, cs, "decision_ask", map[string]any{"question": "Keep the old address for partners?", "context": aWall})
	if !isErr || !strings.Contains(text, "not in the format for questions") || !strings.Contains(text, "the background has 2,039 characters") {
		t.Errorf("a question with a wall behind it through the tools: %v %q", isErr, text)
	}

	// What is from before the format, in the words of the tools.
	if _, isErr := call(t, cs, "todo_add", map[string]any{"title": "Shorten the report"}); isErr {
		t.Fatal("todo_add failed")
	}
	if _, isErr := call(t, cs, "decision_ask", map[string]any{"question": "Keep the old address for partners?"}); isErr {
		t.Fatal("decision_ask failed")
	}
	f.beforeTheFormat(`UPDATE todos SET notes = ?`, aWall)
	f.beforeTheFormat(`UPDATE decisions SET context = ?`, aWall)
	text, isErr = call(t, cs, "status", nil)
	if isErr {
		t.Fatal(text)
	}
	want(t, "the status tool", text, "LEFT TO YOU: 1 todo and 1 question are from before the format and not in it",
		"shorten a todo in TODO.md, then call todo_sync", "revise a question under its code: decision_ask with what_changed, the new context and revise set to D1")
	if strings.Contains(text, "aipm ask") || strings.Contains(text, "aipm todo sync") {
		t.Errorf("command words in what a tool says:\n%s", text)
	}
}
