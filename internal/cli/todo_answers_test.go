package cli

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/core"
)

// An agent answers the human on a todo, and closes one as not needed, from the command line and
// with the todo_update tool. The list shows the exchange.
func TestAgentsAnswerOnATodo(t *testing.T) {
	f := newFixture(t)
	if code, _, errOut := f.run("", "project", "--name", "Shop"); code != 0 {
		t.Fatalf("project: %d %q", code, errOut)
	}
	f.run("", "todo", "add", "Order a larger machine", "--for", "human")
	f.run("", "todo", "add", "Write the release notes")
	f.run("", "todo", "add", "Rename the old tables")
	projects, _ := f.svc.ListProjects(context.Background(), false)
	todos, _ := f.svc.ListTodos(context.Background(), projects[0].Handle, "", "")
	if _, err := f.svc.UpdateTodo(context.Background(), todos[0].Id, gen.TodoPatch{Reply: ptr("Which size do you mean?")}, core.Caller{Human: true}); err != nil {
		t.Fatal(err)
	}

	// The list shows what the human asked, so an agent that reads it sees it too.
	code, out, _ := f.run("", "todo")
	if code != 0 || !strings.Contains(out, "human") || !strings.Contains(out, "Which size do you mean?") {
		t.Fatalf("the exchange in the list: %d %q", code, out)
	}
	code, out, errOut := f.run("", "todo", "reply", "T1", "The", "64 GB one; it halves the import time")
	if code != 0 || !strings.Contains(out, "Order a larger machine (T1)") || !strings.Contains(out, "shown to the human") {
		t.Fatalf("todo reply: %d %q %q", code, out, errOut)
	}
	if code, _, _ = f.run("", "todo", "reply", "T1"); code != 2 {
		t.Fatalf("a reply without words is a usage error: %d", code)
	}
	code, out, errOut = f.run("", "todo", "done", "T2", "--not-needed", "-m", "The changelog covers it")
	if code != 0 || !strings.Contains(out, "Write the release notes (T2)") || !strings.Contains(out, "not needed") {
		t.Fatalf("todo done --not-needed: %d %q %q", code, out, errOut)
	}
	if code, out, _ = f.run("", "todo", "done", "T3", "-m", "Renamed in the migration of today"); code != 0 || !strings.Contains(out, "is done") {
		t.Fatalf("todo done with words: %d %q", code, out)
	}
	got, _ := f.svc.ListTodos(context.Background(), projects[0].Handle, "", "")
	byCode := map[string]gen.Todo{}
	for _, td := range got {
		byCode[td.Code] = td
	}
	if r := byCode["T1"].Replies; len(r) != 2 || r[1].Human || r[1].Text != "The 64 GB one; it halves the import time" {
		t.Errorf("the agent's answer: %+v", r)
	}
	if td := byCode["T2"]; td.Resolution == nil || *td.Resolution != gen.TodoResolutionNotNeeded || td.Replies[0].Text != "The changelog covers it" {
		t.Errorf("closed as not needed: %+v", td)
	}
	if td := byCode["T3"]; td.State != gen.TodoStateDone || td.Replies[0].Kind != gen.TodoReplyKindDone {
		t.Errorf("done with words: %+v", td)
	}
	code, out, _ = f.run("", "todo", "--all")
	if code != 0 || !strings.Contains(out, "not needed") {
		t.Fatalf("the list says a todo was not needed: %q", out)
	}
}

func TestMCPTodoAnswers(t *testing.T) {
	f := newFixture(t)
	cs := connectMCP(t, f, f.dir)
	call(t, cs, "project_open", map[string]any{"name": "Shop"})
	call(t, cs, "todo_add", map[string]any{"title": "Order a larger machine", "owner": "human"})
	call(t, cs, "todo_add", map[string]any{"title": "Write the release notes"})

	text, isErr := call(t, cs, "todo_update", map[string]any{"todo": "T1", "action": "reply", "text": "The 64 GB one"})
	if isErr || !strings.Contains(text, "shown to the human") {
		t.Fatalf("todo_update reply: %v %q", isErr, text)
	}
	if text, isErr = call(t, cs, "todo_update", map[string]any{"todo": "T1", "action": "reply"}); !isErr || !strings.Contains(text, "text") {
		t.Fatalf("a reply without text must say what is missing: %v %q", isErr, text)
	}
	if text, isErr = call(t, cs, "todo_update", map[string]any{"todo": "T2", "action": "not_needed", "text": "The changelog covers it"}); isErr || !strings.Contains(text, "not needed") {
		t.Fatalf("todo_update not_needed: %v %q", isErr, text)
	}
	if text, isErr = call(t, cs, "todo_list", map[string]any{"all": true}); isErr || !strings.Contains(text, "The 64 GB one") {
		t.Fatalf("todo_list shows the exchange: %v %q", isErr, text)
	}
}

// Closed as not needed is no end that nobody can take back: the board and the file can both open
// such a todo again, and the next sync does not close it once more.
func TestATodoClosedAsNotNeededCanBeOpenedAgain(t *testing.T) {
	closedAndOpened := func(t *testing.T, line string, byHuman bool, open func(f *todoFile)) gen.Todo {
		t.Helper()
		f := newTodoFile(t, "## For the human", "", "- [ ] Order a larger machine (T1)", "", "## For agents", "", line)
		f.sync()
		code := "T1"
		if !byHuman {
			code = "T2"
		}
		f.human(code, gen.TodoPatch{NotNeeded: ptr(true)})
		if out := f.sync(); !strings.Contains(f.text(), "not needed") {
			t.Fatalf("the file learns it: %s\n%s", out, f.text())
		}
		open(f)
		f.sync()
		f.sync()
		return f.board()[code]
	}
	reopen := func(code string) func(f *todoFile) {
		return func(f *todoFile) { f.human(code, gen.TodoPatch{Done: ptr(false)}) }
	}
	for _, line := range []string{"- [ ] Write the guide (T2)", "- [ ] Write the guide (T2, every week)"} {
		if td := closedAndOpened(t, line, true, reopen("T1")); td.State != gen.TodoStateOpen {
			t.Errorf("the human opened their todo again, and the sync ticked it off: %+v", td)
		}
		if td := closedAndOpened(t, line, false, reopen("T2")); td.State != gen.TodoStateOpen {
			t.Errorf("%s was opened again on the board, and the sync ticked it off: %+v", line, td)
		}
		emptied := closedAndOpened(t, line, false, func(f *todoFile) {
			f.write(strings.Split(strings.TrimSuffix(strings.Replace(strings.Replace(f.text(), "[x] Write", "[ ] Write", 1), ", not needed", "", 1), "\n"), "\n")...)
		})
		if emptied.State != gen.TodoStateOpen {
			t.Errorf("%s: its box was emptied in the file, and the board does not follow: %+v", line, emptied)
		}
	}
	// What the human closed for themselves, a file does not open again.
	if td := closedAndOpened(t, "- [ ] Write the guide (T2)", true, func(f *todoFile) {
		f.write("## For the human", "", "- [ ] Order a larger machine (T1)")
	}); td.State != gen.TodoStateDone {
		t.Errorf("the human closed it: %+v", td)
	}
}

func TestNotNeededGoesIntoBracketsOverTwoLines(t *testing.T) {
	f := newTodoFile(t, "- [ ] Update all the dependencies of the server and the web client (every", "  week)")
	f.sync()
	f.human("T1", gen.TodoPatch{NotNeeded: ptr(true)})
	f.sync()
	doc, err := parseTodoFile([]byte(f.text()))
	if err != nil || len(doc.entries) != 1 || doc.entries[0].code != "T1" || !strings.HasSuffix(doc.entries[0].title, "web client") {
		t.Errorf("the line lost its code: %v\n%s", err, f.text())
	}
	if !strings.Contains(f.text(), "week, not needed)") {
		t.Errorf("not needed belongs into the brackets that are there:\n%s", f.text())
	}
}

// An agent's words may look like flags.
func TestAReplyMayStartWithADash(t *testing.T) {
	f := newFixture(t)
	cs := connectMCP(t, f, f.dir)
	call(t, cs, "project_open", map[string]any{"name": "Shop"})
	call(t, cs, "todo_add", map[string]any{"title": "Order a larger machine", "owner": "human"})
	said := []string{"- the 64 GB one\n- or the 128 GB one", "-1 is what it returns", "--project other"}
	for _, text := range said {
		if out, isErr := call(t, cs, "todo_update", map[string]any{"todo": "T1", "action": "reply", "text": text}); isErr {
			t.Errorf("%q: %s", text, out)
		}
	}
	projects, _ := f.svc.ListProjects(context.Background(), false)
	todos, _ := f.svc.ListTodos(context.Background(), projects[0].Handle, "", "")
	for i, r := range todos[0].Replies {
		if r.Text != said[i] {
			t.Errorf("reply %d: %q", i, r.Text)
		}
	}
	if len(todos[0].Replies) != len(said) {
		t.Errorf("%d replies", len(todos[0].Replies))
	}
}

// A server from before replies ignores them. The agent must not be told that its words arrived.
func TestAnOlderServerDoesNotTakeReplies(t *testing.T) {
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		const todo = `{"id":"tod_1","code":"T1","title":"Order a larger machine","state":"done","owner":"human","metadata":{},"created_at":"2026-12-01T00:00:00Z","updated_at":"2026-12-01T00:00:00Z"}`
		switch {
		case strings.HasSuffix(r.URL.Path, "/ensure"):
			fmt.Fprint(w, `{"created":false,"project":{"id":"prj_1","handle":"0x995","name":"Shop"}}`)
		case r.Method == "GET":
			fmt.Fprint(w, "["+todo+"]")
		default:
			fmt.Fprint(w, todo)
		}
	}))
	defer old.Close()
	f := newFixture(t)
	f.url = old.URL
	for _, args := range [][]string{{"todo", "reply", "T1", "The 64 GB one"}, {"todo", "done", "T1", "--not-needed"}, {"todo", "done", "T1", "-m", "Ordered"}} {
		code, out, errOut := f.run("", args...)
		if code == 0 || !strings.Contains(errOut, "older") {
			t.Errorf("%v: %d %q %q", args, code, out, errOut)
		}
	}
	if code, _, errOut := f.run("", "todo", "done", "T1"); code != 0 {
		t.Errorf("a plain tick works as before: %s", errOut)
	}
}
