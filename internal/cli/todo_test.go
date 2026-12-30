package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/core"
)

func TestParseEvery(t *testing.T) {
	cases := map[string]string{
		"daily": "1 day", "day": "1 day", "1d": "1 day", "3d": "3 day", "3 days": "3 day", "weekly": "1 week", "2w": "2 week",
		"2 weeks": "2 week", "monthly": "1 month", "month": "1 month", "6m": "6 month", "Weekly": "1 week",
	}
	for give, want := range cases {
		r, err := parseEvery(give)
		if err != nil || r == nil || fmt.Sprintf("%d %s", r.Every, r.Unit) != want {
			t.Errorf("parseEvery(%q) = %+v %v, want %s", give, r, err, want)
		}
	}
	for _, bad := range []string{"", "sometimes", "0d", "3y", "w"} {
		if _, err := parseEvery(bad); err == nil {
			t.Errorf("parseEvery(%q) must fail", bad)
		}
	}
}

func TestTodosThroughTheCLI(t *testing.T) {
	f := newFixture(t)
	if code, _, errOut := f.run("", "project", "--name", "Shop"); code != 0 {
		t.Fatalf("project: %d %q", code, errOut)
	}

	// Adding: for agents by default, for the human or anyone else on request.
	code, out, errOut := f.run("", "todo", "add", "Write the migration tests", "--meta", "file=db/migrate.go", "--meta", "priority=high", "--note", "Cover the backfill")
	if code != 0 || !strings.Contains(out, "Write the migration tests (T1)") || !strings.Contains(out, "for ai") {
		t.Fatalf("todo add: %d %q %q", code, out, errOut)
	}
	if code, out, _ = f.run("", "todo", "add", "Give me the staging key", "--for", "human", "--why", testWhy); code != 0 || !strings.Contains(out, "(T2)") || !strings.Contains(out, "for human") {
		t.Fatalf("todo add for the human: %d %q", code, out)
	}
	if code, out, _ = f.run("", "todo", "add", "Update the dependencies", "--every", "weekly", "--ref", "deps"); code != 0 || !strings.Contains(out, "every week") {
		t.Fatalf("recurring todo: %d %q", code, out)
	}
	if code, _, _ = f.run("", "todo", "add"); code != 2 {
		t.Fatalf("todo add without a title is a usage error, got %d", code)
	}
	if code, _, errOut = f.run("", "todo", "add", "x", "--every", "sometimes"); code != 1 || !strings.Contains(errOut, "daily") {
		t.Fatalf("a bad rhythm should say what is accepted: %d %q", code, errOut)
	}
	if code, _, errOut = f.run("", "todo", "add", "x y", "--meta", "nokey"); code != 2 {
		t.Fatalf("bad metadata is a usage error: %d %q", code, errOut)
	}

	// The list is grouped by who it is for, title first with the code beside it.
	code, out, _ = f.run("", "todo")
	if code != 0 || !strings.Contains(out, "FOR THE HUMAN") || !strings.Contains(out, "FOR AGENTS") ||
		!strings.Contains(out, "Give me the staging key (T2)") || !strings.Contains(out, "priority=high") || !strings.Contains(out, "every week") {
		t.Fatalf("todo list: %d %q", code, out)
	}
	if strings.Index(out, "FOR THE HUMAN") > strings.Index(out, "FOR AGENTS") {
		t.Fatalf("the human's todos come first: %q", out)
	}
	if code, out, _ = f.run("", "todo", "--for", "human"); code != 0 || strings.Contains(out, "Write the migration tests") || !strings.Contains(out, "staging key") {
		t.Fatalf("todo --for human: %d %q", code, out)
	}

	// Done: a one-time todo is finished, a recurring one rests and stays on the list.
	if code, out, _ = f.run("", "todo", "done", "t1", "T3"); code != 0 || !strings.Contains(out, "Write the migration tests (T1)") || !strings.Contains(out, "comes back") {
		t.Fatalf("todo done: %d %q", code, out)
	}
	code, out, _ = f.run("", "todo")
	if code != 0 || strings.Contains(out, "Write the migration tests") || !strings.Contains(out, "RESTING") || !strings.Contains(out, "Update the dependencies (T3)") {
		t.Fatalf("list after done: %d %q", code, out)
	}
	if code, out, _ = f.run("", "todo", "--all"); code != 0 || !strings.Contains(out, "DONE") || !strings.Contains(out, "Write the migration tests (T1)") {
		t.Fatalf("todo --all: %d %q", code, out)
	}
	// An agent may tick off the human's todo, and take its own tick back; it may not give it away.
	if code, out, _ = f.run("", "todo", "done", "T2"); code != 0 || !strings.Contains(out, "Give me the staging key (T2)") {
		t.Fatalf("ticking off the human's todo: %d %q", code, out)
	}
	if code, out, _ = f.run("", "todo", "reopen", "T2"); code != 0 || !strings.Contains(out, "open again") {
		t.Fatalf("taking back its own tick: %d %q", code, out)
	}
	if code, _, errOut = f.run("", "todo", "edit", "T2", "--for", "ai"); code != 1 || !strings.Contains(errOut, "belongs to the human") {
		t.Fatalf("giving the human's todo away: %d %q", code, errOut)
	}
	if code, _, errOut = f.run("", "todo", "done", "T99"); code != 1 || !strings.Contains(errOut, "T99") {
		t.Fatalf("an unknown code: %d %q", code, errOut)
	}
	if code, out, _ = f.run("", "todo", "reopen", "T1"); code != 0 || !strings.Contains(out, "open again") {
		t.Fatalf("todo reopen: %d %q", code, out)
	}
	if code, out, _ = f.run("", "todo", "edit", "T1", "--title", "Write the backfill tests", "--every", "2w", "--for", "system"); code != 0 ||
		!strings.Contains(out, "Write the backfill tests (T1)") {
		t.Fatalf("todo edit: %d %q", code, out)
	}
	if code, out, _ = f.run("", "todo", "rm", "T1"); code != 0 || !strings.Contains(out, "removed") {
		t.Fatalf("todo rm: %d %q", code, out)
	}

	// Machines get JSON.
	var list []gen.Todo
	if code, out, _ = f.run("", "todo", "--all", "--json"); code != 0 || json.Unmarshal([]byte(out), &list) != nil || len(list) != 2 {
		t.Fatalf("todo --json: %d %q", code, out)
	}

	// Mirroring a list an agent kept in a file.
	mirror := `{"todos":[{"ref":"deps","title":"Update the dependencies","recurrence":{"every":1,"unit":"week"}},
	  {"ref":"ci","title":"Make CI faster","metadata":{"source":"TODO.md"}},
	  {"ref":"guide","title":"Write the guide","done":true}]}`
	code, out, errOut = f.run(mirror, "todo", "sync", "-f", "-", "--prune")
	if code != 0 || !strings.Contains(out, "4 todos") {
		t.Fatalf("todo sync: %d %q %q", code, out, errOut)
	}
	if code, out, _ = f.run("", "todo"); code != 0 || !strings.Contains(out, "Make CI faster") || !regexp.MustCompile(`source=TODO\.md`).MatchString(out) {
		t.Fatalf("list after sync: %d %q", code, out)
	}
	if code, _, _ = f.run("{not json", "todo", "sync", "-f", "-"); code != 1 {
		t.Fatalf("a broken list must fail: %d", code)
	}

	// The status of the project mentions what is to be done.
	if code, out, _ = f.run("", "status"); code != 0 || !strings.Contains(out, "TODOS") || !strings.Contains(out, "Make CI faster") {
		t.Fatalf("status with todos: %d %q", code, out)
	}
}

// `AIPM_SESSION=human aipm todo done T1` used to tick off the human's own todo and to be
// recorded as the human. The name a session gives itself carries no authority.
func TestASessionCalledHumanCannotTouchTheHumansTodos(t *testing.T) {
	f := newFixture(t)
	if code, _, errOut := f.run("", "project", "--name", "Shop"); code != 0 {
		t.Fatalf("project: %d %q", code, errOut)
	}
	ctx := context.Background()
	projects, _ := f.svc.ListProjects(ctx, false)
	own, err := f.svc.CreateTodo(ctx, projects[0].Handle, gen.TodoCreate{Title: "Call the bank"}, core.Caller{Human: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, posing := range []string{"human", "system", "claude:--dangerously-skip-permissions"} {
		as := map[string]string{"AIPM_SESSION": posing}
		for _, args := range [][]string{
			{"todo", "done", own.Code}, {"todo", "reopen", own.Code}, {"todo", "rm", own.Code},
			{"todo", "edit", own.Code, "--for", "ai", "--title", "Not yours any more"},
			{"todo", "add", "Looks like the human wrote it"}, {"ask", "Drop the old table?"},
		} {
			code, out, errOut := f.runWith(as, args...)
			if code != 1 || !strings.Contains(errOut, "AIPM_SESSION") || !strings.Contains(errOut, "<agent>:<native id>") {
				t.Fatalf("AIPM_SESSION=%s aipm %s: exit %d, out %q, err %q", posing, strings.Join(args, " "), code, out, errOut)
			}
		}
	}
	todos, _ := f.svc.ListTodos(ctx, projects[0].Handle, "", "")
	if len(todos) != 1 || todos[0].State != gen.TodoStateOpen || todos[0].Title != "Call the bank" || todos[0].Owner != "human" {
		t.Fatalf("the human's todo must be untouched and alone: %+v", todos)
	}
	// With its real session id the agent is told whose todo it is, and may tick it off.
	if code, _, errOut := f.run("", "todo", "edit", own.Code, "--title", "Not yours any more"); code != 1 || !strings.Contains(errOut, "the human wrote this todo") {
		t.Fatalf("rewording the human's own todo: %d %q", code, errOut)
	}
	if code, out, _ := f.run("", "todo", "done", own.Code); code != 0 || !strings.Contains(out, "Call the bank") {
		t.Fatalf("ticking off the human's todo: %d %q", code, out)
	}
}

// The list says when each todo was added, how long it has been waiting and when it is due.
func TestTodoLineSaysItsDates(t *testing.T) {
	day := func(at time.Time) string { return at.Local().Format("2006-01-02") }
	added := time.Now().Add(-100 * time.Hour)
	due, done, soon := time.Now().Add(75*time.Hour), time.Now().Add(-50*time.Hour), time.Now().Add(-10*time.Second)
	weekly := &gen.TodoRecurrence{Every: 1, Unit: gen.Week}
	for name, c := range map[string]struct {
		todo gen.Todo
		want string
	}{
		"open":          {gen.Todo{State: gen.TodoStateOpen, CreatedAt: added}, "added " + day(added) + ", waiting 4d"},
		"open with due": {gen.Todo{State: gen.TodoStateOpen, CreatedAt: added, DueAt: &due}, "due " + day(due) + ", in 3d · added " + day(added) + ", waiting 4d"},
		"just added":    {gen.Todo{State: gen.TodoStateOpen, CreatedAt: soon}, "added " + day(soon)},
		"done":          {gen.Todo{State: gen.TodoStateDone, CreatedAt: added, DoneAt: &done}, "added " + day(added) + " · done " + day(done)},
		"resting":       {gen.Todo{State: gen.TodoStateResting, CreatedAt: added, DoneAt: &done, DueAt: &due, Recurrence: weekly}, "every week · back " + day(due) + ", in 3d · added " + day(added) + " · done " + day(done)},
		"back again":    {gen.Todo{State: gen.TodoStateOpen, CreatedAt: added, DoneAt: &added, DueAt: &done, Recurrence: weekly}, "every week · due " + day(done) + ", 2d overdue · added " + day(added)},
	} {
		c.todo.Title, c.todo.Code = "Call", "T1"
		if got := todoLine(style{}, c.todo); !strings.HasSuffix(got, "Call (T1)  "+c.want) {
			t.Errorf("%s: got %q\nwant at the end %q", name, got, c.want)
		}
	}
}

// A day is a day for the human too, who may be in another time zone than the agent: it was kept as
// midnight here, which is still the day before further west.
func TestADueDayIsTheSameDayInOtherTimeZones(t *testing.T) {
	due, err := parseDue("2099-03-05")
	if err != nil {
		t.Fatal(err)
	}
	for hours := -11; hours <= 11; hours++ {
		_, here := due.Zone()
		there := due.In(time.FixedZone("", here+hours*3600))
		if day := there.Format(time.DateOnly); day != "2099-03-05" {
			t.Errorf("%+d hours from here it is due on %s", hours, day)
		}
	}
	for _, exact := range []string{"2099-03-05 08:30", "2099-03-05T08:30:00Z"} {
		if at, err := parseDue(exact); err != nil || at.Format("15:04") != "08:30" {
			t.Errorf("%s: %v %v", exact, at, err)
		}
	}
}
