package core

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// Edge cases of the todo rules.

// A recurring todo that came back (open, done before) and is made one-time is still to be
// done; only a resting one, done for this round, ends up done.
func TestMakingAnOpenRecurringTodoOneTimeKeepsItOpen(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	weekly := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Update the dependencies", Recurrence: &gen.TodoRecurrence{Every: 1, Unit: gen.Week}}, asHuman)
	if _, err := s.UpdateTodo(ctx, weekly.Id, gen.TodoPatch{Done: ptr(true)}, asHuman); err != nil {
		t.Fatal(err)
	}
	clock.advance(8 * 24 * time.Hour)
	if back := todoState(t, s, weekly.Id); back.State != gen.TodoStateOpen {
		t.Fatalf("it did not come back: %+v", back)
	}
	out, err := s.UpdateTodo(ctx, weekly.Id, gen.TodoPatch{ClearRecurrence: ptr(true)}, asHuman)
	if err != nil || out.Recurrence != nil || out.State != gen.TodoStateOpen || out.DoneCount != 1 {
		t.Fatalf("an open recurring todo made one-time must stay open: %+v %v", out, err)
	}
}

// Changing the rhythm or the due date of the human's todo must not tick it off or reopen it
// for an agent either.
func TestAgentsCannotTickOffTheHumansTodoThroughRhythmOrDueDate(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	weekly := &gen.TodoRecurrence{Every: 1, Unit: gen.Week}
	ask := func(in gen.TodoCreate) gen.Todo {
		t.Helper()
		in.Owner = ptr("human")
		td := addTodo(t, s, p.Handle, in, asAgentA)
		if _, err := s.UpdateTodo(ctx, td.Id, gen.TodoPatch{Done: ptr(true)}, asHuman); err != nil {
			t.Fatal(err)
		}
		return td
	}
	due := ask(gen.TodoCreate{Title: "Review the invoices", Recurrence: weekly})
	clock.advance(8 * 24 * time.Hour) // due again
	ticked := ask(gen.TodoCreate{Title: "Approve the release"})
	resting := ask(gen.TodoCreate{Title: "Renew the certificate", Recurrence: weekly})
	past, future := clock.now().Add(-time.Hour), clock.now().Add(300*24*time.Hour)

	for _, c := range []struct {
		name  string
		todo  gen.Todo
		patch gen.TodoPatch
		state gen.TodoState
	}{
		{"making a ticked-off one recurring", ticked, gen.TodoPatch{Recurrence: &gen.TodoRecurrence{Every: 1, Unit: gen.Day}}, gen.TodoStateDone},
		{"clearing the due date of a resting one", resting, gen.TodoPatch{ClearDue: ptr(true)}, gen.TodoStateResting},
		{"moving a resting one's due date to the past", resting, gen.TodoPatch{DueAt: &past}, gen.TodoStateResting},
		{"moving a due one's date far ahead", due, gen.TodoPatch{DueAt: &future}, gen.TodoStateOpen},
		{"making a resting one one-time", resting, gen.TodoPatch{ClearRecurrence: ptr(true)}, gen.TodoStateResting},
	} {
		_, err := s.UpdateTodo(ctx, c.todo.Id, c.patch, asAgentA)
		var ce *Error
		if err == nil || !errors.As(err, &ce) || ce.Status != 403 {
			t.Errorf("%s: want a refusal, got %v", c.name, err)
		}
		if got := todoState(t, s, c.todo.Id); got.State != c.state {
			t.Errorf("%s: the todo became %s", c.name, got.State)
		}
	}
	// What does not tick off or reopen stays allowed, and the human may do all of it.
	if out, err := s.UpdateTodo(ctx, resting.Id, gen.TodoPatch{Recurrence: &gen.TodoRecurrence{Every: 2, Unit: gen.Week}}, asAgentA); err != nil || out.State != gen.TodoStateResting {
		t.Fatalf("changing the rhythm alone: %+v %v", out, err)
	}
	if out, err := s.UpdateTodo(ctx, resting.Id, gen.TodoPatch{ClearDue: ptr(true)}, asHuman); err != nil || out.State != gen.TodoStateOpen {
		t.Fatalf("the human bringing it back: %+v %v", out, err)
	}

	// A mirror leaves it as it is, without failing.
	mirror := func(e gen.TodoSyncEntry) gen.Todo {
		t.Helper()
		list, err := s.SyncTodos(ctx, p.Handle, gen.TodoSync{Todos: []gen.TodoSyncEntry{e}}, asAgentA)
		if err != nil {
			t.Fatalf("the mirror must not fail: %v", err)
		}
		for _, td := range list {
			if deref(td.Ref, "") == e.Ref {
				return td
			}
		}
		t.Fatalf("%s is not in the list", e.Ref)
		return gen.Todo{}
	}
	key := mirror(gen.TodoSyncEntry{Ref: "key", Title: "Give me the staging key", Owner: ptr("human")})
	if _, err := s.UpdateTodo(ctx, key.Id, gen.TodoPatch{Done: ptr(true)}, asHuman); err != nil {
		t.Fatal(err)
	}
	if got := mirror(gen.TodoSyncEntry{Ref: "key", Title: "Give me the staging key", Owner: ptr("human"), Recurrence: weekly}); got.State != gen.TodoStateDone {
		t.Fatalf("a mirror reopened the human's todo: %+v", got)
	}
}

// Sending the same mirror again changes nothing, also after its todos were ticked off.
func TestRepeatingAMirrorChangesNothing(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	firstDue, later := clock.now().Add(-48*time.Hour), clock.now().Add(72*time.Hour)
	entries := []gen.TodoSyncEntry{
		{Ref: "invoices", Title: "Review the invoices", Recurrence: &gen.TodoRecurrence{Every: 1, Unit: gen.Month}, DueAt: &firstDue, Done: ptr(true)},
		{Ref: "deps", Title: "Update the dependencies", Recurrence: &gen.TodoRecurrence{Every: 1, Unit: gen.Week}, Done: ptr(false)},
		{Ref: "ci", Title: "Make CI faster", Metadata: &map[string]string{"source": "TODO.md", "file": "ci.yml"}, DueAt: &later},
	}
	mirror := func() map[string]gen.Todo {
		t.Helper()
		list, err := s.SyncTodos(ctx, p.Handle, gen.TodoSync{Todos: entries}, asAgentA)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]gen.Todo{}
		for _, td := range list {
			out[deref(td.Ref, "")] = td
		}
		return out
	}
	first := mirror()
	if first["invoices"].State != gen.TodoStateResting || first["invoices"].DoneCount != 1 {
		t.Fatalf("first mirror: %+v", first["invoices"])
	}
	// The weekly chore is done while the agent's list still has it unticked.
	if _, err := s.UpdateTodo(ctx, first["deps"].Id, gen.TodoPatch{Done: ptr(true)}, asHuman); err != nil {
		t.Fatal(err)
	}
	clock.advance(time.Hour)
	before, _ := s.ListEvents(ctx, p.Handle, 0, 1000)
	again := mirror()
	after, _ := s.ListEvents(ctx, p.Handle, 0, 1000)

	if inv := again["invoices"]; inv.State != gen.TodoStateResting || inv.DoneCount != 1 || !inv.DueAt.Equal(*first["invoices"].DueAt) {
		t.Errorf("the monthly todo came back or was ticked off again: %+v", inv)
	}
	if deps := again["deps"]; deps.State != gen.TodoStateResting {
		t.Errorf("the mirror reopened the chore that was just done: %+v", deps)
	}
	if ci := again["ci"]; !ci.UpdatedAt.Equal(first["ci"].UpdatedAt) {
		t.Errorf("an unchanged entry was written again: %v then %v", first["ci"].UpdatedAt, ci.UpdatedAt)
	}
	if len(after) != len(before) {
		t.Errorf("an identical mirror made %d events", len(after)-len(before))
	}

	// A real change still goes through, and a one-time todo still follows the list.
	entries[2].Metadata = &map[string]string{"source": "TODO.md"}
	entries[2].Done = ptr(true)
	if ci := mirror()["ci"]; len(ci.Metadata) != 1 || ci.State != gen.TodoStateDone {
		t.Errorf("a changed entry was not applied: %+v", ci)
	}
	entries[2].Done = ptr(false)
	if ci := mirror()["ci"]; ci.State != gen.TodoStateOpen {
		t.Errorf("a one-time todo did not follow the list: %+v", ci)
	}
}

// Prune never removes the human's todos, also not the ones an agent filed for them.
func TestPruningLeavesTheHumansTodos(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	if _, err := s.SyncTodos(ctx, p.Handle, gen.TodoSync{Todos: []gen.TodoSyncEntry{
		{Ref: "key", Title: "Give me the staging key", Owner: ptr("human")},
		{Ref: "ci", Title: "Make CI faster"},
	}}, asAgentA); err != nil {
		t.Fatal(err)
	}
	list, err := s.SyncTodos(ctx, p.Handle, gen.TodoSync{Todos: []gen.TodoSyncEntry{}, Prune: ptr(true)}, asAgentA)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Owner != "human" || deref(list[0].Ref, "") != "key" {
		t.Fatalf("after pruning: %+v", list)
	}
}

// A ref that is taken is a conflict, said in words, not a database error.
func TestCreatingATodoWithATakenRefIsAConflict(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Make CI faster", Ref: ptr("ci")}, asAgentA)
	_, err := s.CreateTodo(ctx, p.Handle, gen.TodoCreate{Title: "Make CI even faster", Ref: ptr("ci")}, asAgentA)
	var ce *Error
	if err == nil || !errors.As(err, &ce) || ce.Status != 409 || !strings.Contains(ce.Message, "Make CI faster (T1)") {
		t.Fatalf("want a conflict naming the todo that has the ref, got %v", err)
	}
	// Another project may use the same ref.
	other := mustProject(t, s, "/opt/blog")
	addTodo(t, s, other.Handle, gen.TodoCreate{Title: "Make CI faster", Ref: ptr("ci")}, asAgentA)
}

// A monthly todo lands on the last day of a shorter month instead of skipping it.
func TestMonthlyTodosDoNotSkipShortMonths(t *testing.T) {
	day := func(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 10, 30, 0, 0, time.UTC) }
	for _, c := range []struct {
		from  time.Time
		every int
		want  time.Time
	}{
		{day(2027, 1, 31), 1, day(2027, 2, 28)},
		{day(2028, 1, 31), 1, day(2028, 2, 29)},
		{day(2027, 3, 31), 1, day(2027, 4, 30)},
		{day(2026, 12, 31), 2, day(2027, 2, 28)},
		{day(2027, 8, 31), 6, day(2028, 2, 29)},
		{day(2027, 1, 15), 1, day(2027, 2, 15)},
		{day(2027, 11, 30), 3, day(2028, 2, 29)},
		{day(2027, 1, 31), 12, day(2028, 1, 31)},
	} {
		if got := nextDue(c.from, c.every, "month"); !got.Equal(c.want) {
			t.Errorf("%s + %d months: got %s, want %s", c.from.Format("2006-01-02"), c.every, got.Format("2006-01-02"), c.want.Format("2006-01-02"))
		}
	}
}

// In a mirror, done on a recurring todo that already exists is ignored; agents tick off a
// round with todo_update. A list that says [x] must not tick off every new round.
func TestAMirrorNeverTicksOffARecurringTodoThatCameBack(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	entries := []gen.TodoSyncEntry{{Ref: "deps", Title: "Update the dependencies", Recurrence: &gen.TodoRecurrence{Every: 1, Unit: gen.Week}, Done: ptr(true)}}
	list, err := s.SyncTodos(ctx, p.Handle, gen.TodoSync{Todos: entries}, asAgentA)
	if err != nil || len(list) != 1 || list[0].State != gen.TodoStateResting || list[0].DoneCount != 1 {
		t.Fatalf("a new recurring todo mirrored as done is done for its first round: %+v %v", list, err)
	}
	clock.advance(8 * 24 * time.Hour)
	list, err = s.SyncTodos(ctx, p.Handle, gen.TodoSync{Todos: entries}, asAgentA)
	if err != nil || list[0].State != gen.TodoStateOpen || list[0].DoneCount != 1 {
		t.Fatalf("the round that came back must stay due: %+v %v", list, err)
	}
	if td, err := s.UpdateTodo(ctx, list[0].Id, gen.TodoPatch{Done: ptr(true)}, asAgentA); err != nil || td.State != gen.TodoStateResting || td.DoneCount != 2 {
		t.Fatalf("todo_update still ticks a round off: %+v %v", td, err)
	}
}
