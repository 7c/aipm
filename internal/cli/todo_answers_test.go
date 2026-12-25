package cli

import (
	"context"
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
