package cli

import (
	"context"
	"encoding/json"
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
	f.run("", "todo", "add", "Order a larger machine", "--for", "human", "--why", testWhy)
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
	call(t, cs, "todo_add", map[string]any{"title": "Order a larger machine", "owner": "human", "why": testWhy})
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
	call(t, cs, "todo_add", map[string]any{"title": "Order a larger machine", "owner": "human", "why": testWhy})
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

// A todo that the human sent back is the agent's to reword: the status names it first, in the
// words of the command and of the tools, and the rewording comes back under its code.
func TestATodoThatWaitsForItsRevisionIsLeftToTheAgent(t *testing.T) {
	f := newTodoFile(t)
	if code, _, errOut := f.run("", "todo", "add", "Point the domain to the new server", "--for", "human", "--why", testWhy, "--note", "At the registrar."); code != 0 {
		t.Fatal(errOut)
	}
	f.human("T1", gen.TodoPatch{Revise: ptr(true), Reply: ptr("Which registrar, and where is the new address?")})
	_, out, _ := f.run("", "status")
	want(t, "the status", out, "LEFT TO YOU: the human asks for a revision", "Point the domain to the new server", "Which registrar, and where is the new address?",
		`reword it under its code: aipm todo edit T1 --why "..." --note "..."`, "aipm todo sync")
	if left, waiting := strings.Index(out, "LEFT TO YOU: the human asks for a revision"), strings.Index(out, "WAITING ON YOU"); left < 0 || waiting < left {
		t.Errorf("what is left to the agent comes before what waits on the human:\n%s", out)
	}

	cs := connectMCP(t, f.fixture, f.dir)
	text, isErr := call(t, cs, "status", nil)
	if isErr || !strings.Contains(text, "reword it under its code: todo_update with action edit, todo T1, with title, why or note (or change its line in TODO.md, then call todo_sync)") ||
		strings.Contains(text, "aipm todo edit") || strings.Contains(text, "aipm todo sync") {
		t.Errorf("the status in the words of the tools: %v\n%s", isErr, text)
	}
	// The human's request reached the session, with what to do about it.
	inbox, _ := call(t, cs, "inbox_check", nil)
	want(t, "the message", inbox, "The human asks you to revise their todo", "Which registrar, and where is the new address?", "todo_update", "It keeps its code T1")

	if text, isErr = call(t, cs, "todo_update", map[string]any{"todo": "T1", "action": "edit",
		"why": "only the owner of the account at registrar.example can change the address, and that is you.", "note": "At registrar.example, under DNS: set the A record to 203.0.113.7."}); isErr {
		t.Fatalf("rewording it with the tool: %s", text)
	}
	td := f.board()["T1"]
	if td.RevisionAskedAt != nil || deref(td.Why) != "only the owner of the account at registrar.example can change the address, and that is you." ||
		deref(td.How) != "At registrar.example, under DNS: set the A record to 203.0.113.7." {
		t.Fatalf("the reworded todo: %+v", td)
	}
	if last := td.Replies[len(td.Replies)-1]; last.Kind != gen.TodoReplyKindRevised || deref(last.BeforeNotes) != "Why: "+testWhy+"\n\nAt the registrar." {
		t.Errorf("what it said before: %+v", last)
	}
	if _, out, _ = f.run("", "status"); strings.Contains(out, "the human asks for a revision") {
		t.Errorf("it is still named as left to the agent:\n%s", out)
	}
	// The list says what happened: who reworded it, and what it said before.
	_, out, _ = f.run("", "todo")
	want(t, "the list after the rewording", out, "human, just now: asks for a revised version: Which registrar, and where is the new address?", "agent, just now: reworded it")

	// A second request, without words: the status says this one, not the words of the one before.
	f.human("T1", gen.TodoPatch{Revise: ptr(true)})
	_, out, _ = f.run("", "status")
	want(t, "the status of the second request", out, "LEFT TO YOU: the human asks for a revision", "they did not say what is missing")
	if at := strings.Index(out, "LEFT TO YOU: the human asks for a revision"); strings.Contains(out[at:strings.Index(out, "WAITING ON YOU")], "Which registrar") {
		t.Errorf("the status names the words of an earlier request:\n%s", out)
	}
	_, out, _ = f.run("", "todo")
	want(t, "the list while it waits", out, "human, just now: asks for a revised version\n", "the human asks for a revised version")
	if code, _, errOut := f.run("", "todo", "reply", "T1", "It is as it should be: the registrar is named in the contract."); code != 0 {
		t.Fatal(errOut)
	}

	// The tool asks for the why by name, and says what to write when it is missing.
	tools, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if tool.Name != "todo_add" && tool.Name != "todo_update" {
			continue
		}
		schema, _ := json.Marshal(tool.InputSchema)
		want(t, tool.Name, string(schema), `"why"`)
		want(t, tool.Name, tool.Description, "A todo for the human says why")
		if tool.Name == "todo_add" {
			want(t, "the why of todo_add", string(schema), "why this is theirs to do and not yours", "what waits on it")
		} else {
			want(t, "todo_update", tool.Description, "asks for a revised version of a todo", "keeps its code")
		}
	}
	text, isErr = call(t, cs, "todo_add", map[string]any{"title": "Renew the certificate of the shop", "owner": "human", "note": "It runs out on the 14th."})
	if !isErr || !strings.Contains(text, "the notes do not say why") || !strings.Contains(text, "the why of the tool writes it") {
		t.Errorf("todo_add for the human without a why: %v %q", isErr, text)
	}
	if text, isErr = call(t, cs, "todo_add", map[string]any{"title": "Renew the certificate of the shop", "owner": "human", "why": testWhy, "note": "It runs out on the 14th."}); isErr {
		t.Errorf("with a why: %q", text)
	}
}

// For a todo of the agents that the human sent back, the status does not offer a why: it is
// nobody's to explain as the human's.
func TestTheStatusOfATodoForAgentsThatWaitsForItsRevision(t *testing.T) {
	f := newTodoFile(t)
	if code, _, errOut := f.run("", "todo", "add", "Make CI faster"); code != 0 {
		t.Fatal(errOut)
	}
	f.human("T1", gen.TodoPatch{Revise: ptr(true)})
	_, out, _ := f.run("", "status")
	want(t, "the status", out, "LEFT TO YOU: the human asks for a revision", "the human asks for a revised version of this todo: they did not say what is missing: say what is to be done, and how",
		`reword it under its code: aipm todo edit T1 --title "..." --note "..."`)
	if strings.Contains(out, "--why") || strings.Contains(out, "before they do it") {
		t.Errorf("a todo for agents is spoken of as the human's:\n%s", out)
	}
	cs := connectMCP(t, f.fixture, f.dir)
	if text, _ := call(t, cs, "status", nil); !strings.Contains(text, "todo_update with action edit, todo T1, with title or note (or change its line in TODO.md, then call todo_sync)") {
		t.Errorf("in the words of the tools:\n%s", text)
	}
}
