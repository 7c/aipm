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

// Agents may tick off the human's todos (the human, 2026-12-22: "most agents maintain TODO.md
// themselves anyway") and reopen what an agent ticked off. What the human ticked off only the
// human reopens; giving the human's todo to someone else, and changing or removing one the human
// wrote for themselves, stay theirs.
func TestAgentsMayTickOffTheHumansTodos(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	own := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Renew the domain"}, asHuman)
	asked := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Give me the staging key", Owner: ptr("human")}, asAgentA)
	refused := func(name string, err error, words string) {
		t.Helper()
		var ce *Error
		if err == nil || !errors.As(err, &ce) || ce.Status != 403 || !strings.Contains(err.Error(), words) {
			t.Errorf("%s: want a refusal saying %q, got %v", name, words, err)
		}
	}

	for _, td := range []gen.Todo{own, asked} {
		out, err := s.UpdateTodo(ctx, td.Id, gen.TodoPatch{Done: ptr(true)}, asAgentA)
		if err != nil || out.State != gen.TodoStateDone || deref(out.DoneBy, "") != agentA {
			t.Fatalf("an agent ticking off %q: %+v %v", td.Title, out, err)
		}
		// Ticked off by mistake: the agent may take its own tick back.
		if out, err = s.UpdateTodo(ctx, td.Id, gen.TodoPatch{Done: ptr(false)}, asAgentA); err != nil || out.State != gen.TodoStateOpen {
			t.Fatalf("an agent reopening what it ticked off: %+v %v", out, err)
		}
	}
	// What the human ticked off stays ticked off.
	if _, err := s.UpdateTodo(ctx, own.Id, gen.TodoPatch{Done: ptr(true)}, asHuman); err != nil {
		t.Fatal(err)
	}
	_, err := s.UpdateTodo(ctx, own.Id, gen.TodoPatch{Done: ptr(false)}, asAgentA)
	refused("reopening what the human ticked off", err, "only they can reopen it")

	// The rest is as before.
	_, err = s.UpdateTodo(ctx, asked.Id, gen.TodoPatch{Owner: ptr("ai")}, asAgentA)
	refused("giving the human's todo to an agent", err, "cannot give it to someone else")
	_, err = s.UpdateTodo(ctx, own.Id, gen.TodoPatch{Title: ptr("Renew it some day")}, asAgentA)
	refused("rewording what the human wrote for themselves", err, "cannot change or remove it")
	refused("removing what the human wrote for themselves", s.DeleteTodo(ctx, own.Id, asAgentA), "cannot change or remove it")
	if out, err := s.UpdateTodo(ctx, asked.Id, gen.TodoPatch{Title: ptr("Give me the staging key, please")}, asAgentA); err != nil || out.Title != "Give me the staging key, please" {
		t.Fatalf("rewording what an agent asked of the human: %+v %v", out, err)
	}

	// A mirrored list ticks off the human's todo too, also one the human wrote for themselves,
	// whose words stay theirs.
	key := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Pay the hosting bill"}, asHuman)
	list, err := s.SyncTodos(ctx, p.Handle, gen.TodoSync{Todos: []gen.TodoSyncEntry{
		{Ref: "bill", Code: ptr(key.Code), Title: "Pay the bill (reworded in the file)", Done: ptr(true)},
	}}, asAgentA)
	if err != nil {
		t.Fatal(err)
	}
	if got := todoState(t, s, key.Id); got.State != gen.TodoStateDone || got.Title != "Pay the hosting bill" || deref(got.DoneBy, "") != agentA {
		t.Fatalf("a list ticking off the human's own todo: %+v (list %d)", got, len(list))
	}

	// A line for the human that comes to the board already ticked is added as done, the same
	// as a line for agents, so a list that outlived the board brings back what was finished.
	if _, err := s.SyncTodos(ctx, p.Handle, gen.TodoSync{Todos: []gen.TodoSyncEntry{
		{Ref: "bill", Code: ptr(key.Code), Title: "Pay the hosting bill", Done: ptr(true)},
		{Ref: "budget", Title: "Approve the budget", Owner: ptr("human"), Notes: ptr(testWhy), Done: ptr(true)},
		{Ref: "ci", Title: "Make CI faster", Done: ptr(true)},
	}}, asAgentA); err != nil {
		t.Fatal(err)
	}
	all, err := s.ListTodos(ctx, p.Handle, "", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"Approve the budget", "Make CI faster"} {
		var found *gen.Todo
		for i := range all {
			if all[i].Title == title {
				found = &all[i]
			}
		}
		if found == nil || found.State != gen.TodoStateDone || deref(found.DoneBy, "") != agentA {
			t.Fatalf("a ticked line %q comes to the board done: %+v", title, found)
		}
	}
}

// Changing the rhythm or the due date of the human's todo ticks it off or reopens it as surely
// as done does: an agent may do the first, and not reopen what the human ticked off.
func TestAgentsCannotReopenWhatTheHumanTickedOffThroughRhythmOrDueDate(t *testing.T) {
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
	resting2 := ask(gen.TodoCreate{Title: "Back up the mail", Recurrence: weekly})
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
	} {
		_, err := s.UpdateTodo(ctx, c.todo.Id, c.patch, asAgentA)
		var ce *Error
		if err == nil || !errors.As(err, &ce) || ce.Status != 403 || !strings.Contains(err.Error(), "only they can reopen it") {
			t.Errorf("%s: want a refusal, got %v", c.name, err)
		}
		if got := todoState(t, s, c.todo.Id); got.State != c.state {
			t.Errorf("%s: the todo became %s", c.name, got.State)
		}
	}
	// What ticks off is allowed, as done is.
	if out, err := s.UpdateTodo(ctx, due.Id, gen.TodoPatch{DueAt: &future}, asAgentA); err != nil || out.State != gen.TodoStateResting {
		t.Fatalf("moving a due one's date far ahead: %+v %v", out, err)
	}
	if out, err := s.UpdateTodo(ctx, resting2.Id, gen.TodoPatch{ClearRecurrence: ptr(true)}, asAgentA); err != nil || out.State != gen.TodoStateDone {
		t.Fatalf("making a resting one one-time: %+v %v", out, err)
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
	key := mirror(gen.TodoSyncEntry{Ref: "key", Title: "Give me the staging key", Owner: ptr("human"), Notes: ptr(testWhy)})
	if _, err := s.UpdateTodo(ctx, key.Id, gen.TodoPatch{Done: ptr(true)}, asHuman); err != nil {
		t.Fatal(err)
	}
	if got := mirror(gen.TodoSyncEntry{Ref: "key", Title: "Give me the staging key", Owner: ptr("human"), Notes: ptr(testWhy), Recurrence: weekly}); got.State != gen.TodoStateDone {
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
		{Ref: "key", Title: "Give me the staging key", Owner: ptr("human"), Notes: ptr(testWhy)},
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

// Up to 0.5.0 a mirror remembered that the list ticked off the human's todo while it refused
// the tick. After the upgrade such an earlier [x] must tick it off, not read as "the board
// reopened it".
func TestAnEarlierRefusedTickOfTheHumansTodoCountsAfterTheUpgrade(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	own := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Renew the domain"}, asHuman)
	asked := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Give me the staging key", Owner: ptr("human")}, asAgentA)
	list := func(done bool) []gen.TodoSyncEntry {
		return []gen.TodoSyncEntry{
			{Ref: own.Code, Code: ptr(own.Code), Title: own.Title, Owner: ptr("human"), Notes: ptr(testWhy), Done: ptr(done)},
			{Ref: asked.Code, Code: ptr(asked.Code), Title: asked.Title, Owner: ptr("human"), Notes: ptr(testWhy), Done: ptr(done)},
		}
	}
	if _, err := s.SyncTodos(ctx, p.Handle, gen.TodoSync{Todos: list(false)}, asAgentA); err != nil {
		t.Fatal(err)
	}
	// What 0.5.0 left behind: the list said [x], the todo stayed open and was never ticked off.
	if _, err := s.db.ExecContext(ctx, `UPDATE todos SET listed = json_set(listed, '$.done', json('true')) WHERE listed IS NOT NULL`); err != nil {
		t.Fatal(err)
	}
	for _, td := range []gen.Todo{own, asked} {
		if got := todoState(t, s, td.Id); got.State != gen.TodoStateOpen || got.DoneCount != 0 {
			t.Fatalf("the state 0.5.0 left: %+v", got)
		}
	}
	if _, err := s.SyncTodos(ctx, p.Handle, gen.TodoSync{Todos: list(true)}, asAgentA); err != nil {
		t.Fatal(err)
	}
	for _, td := range []gen.Todo{own, asked} {
		if got := todoState(t, s, td.Id); got.State != gen.TodoStateDone || deref(got.DoneBy, "") != agentA {
			t.Errorf("%s after the upgrade: %+v", td.Title, got)
		}
	}
	// What the board really reopened stays open while the list still says [x].
	if _, err := s.UpdateTodo(ctx, own.Id, gen.TodoPatch{Done: ptr(false)}, asHuman); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SyncTodos(ctx, p.Handle, gen.TodoSync{Todos: list(true)}, asAgentA); err != nil {
		t.Fatal(err)
	}
	if got := todoState(t, s, own.Id); got.State != gen.TodoStateOpen {
		t.Errorf("what the human reopened came back ticked: %+v", got)
	}
}

// A change of the due date that lets a due round rest counts as a tick by whoever made it, so
// that only the reopen rule of that one applies, for the human and for agents.
func TestWhoMadeARoundRestIsWhoTickedItOff(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	weekly := &gen.TodoRecurrence{Every: 1, Unit: gen.Week}
	byHuman := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Review the invoices", Owner: ptr("human"), Recurrence: weekly}, asAgentA)
	byAgent := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Back up the mail", Owner: ptr("human"), Recurrence: weekly}, asAgentA)
	if _, err := s.UpdateTodo(ctx, byHuman.Id, gen.TodoPatch{Done: ptr(true)}, asHuman); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateTodo(ctx, byAgent.Id, gen.TodoPatch{Done: ptr(true)}, asAgentA); err != nil {
		t.Fatal(err)
	}
	clock.advance(8 * 24 * time.Hour) // both are due again
	ahead, past := clock.now().Add(3*24*time.Hour), clock.now().Add(-time.Hour)

	// The agent lets the round the human ticked last rest, and may take that back.
	if out, err := s.UpdateTodo(ctx, byHuman.Id, gen.TodoPatch{DueAt: &ahead}, asAgentA); err != nil || out.State != gen.TodoStateResting || deref(out.DoneBy, "") != agentA {
		t.Fatalf("the agent lets it rest: %+v %v", out, err)
	}
	if out, err := s.UpdateTodo(ctx, byHuman.Id, gen.TodoPatch{DueAt: &past}, asAgentA); err != nil || out.State != gen.TodoStateOpen {
		t.Fatalf("the agent takes its own rest back: %+v %v", out, err)
	}
	// The human lets the round an agent ticked last rest: an agent cannot take that back.
	if out, err := s.UpdateTodo(ctx, byAgent.Id, gen.TodoPatch{DueAt: &ahead}, asHuman); err != nil || deref(out.DoneBy, "") != "human" {
		t.Fatalf("the human lets it rest: %+v %v", out, err)
	}
	if _, err := s.UpdateTodo(ctx, byAgent.Id, gen.TodoPatch{DueAt: &past}, asAgentA); err == nil || !strings.Contains(err.Error(), "only they can reopen it") {
		t.Fatalf("an agent undoing the human's rest: %v", err)
	}
}
