package core

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

const agentA = "claude:s1"

// Who acts in these tests, as the transport layer would have authenticated them.
var (
	asHuman  = Caller{Human: true}
	asAgentA = Caller{Session: agentA}
)

// testWhy is the why of a todo for the human in tests that are about something else.
const testWhy = "Why: only you can do this, and the launch of the shop waits on it."

// addTodo adds a todo. An agent's todo for the human says why (todo_why_test.go has that rule):
// where a test says none, this says one for it, as an agent would have to.
func addTodo(t *testing.T, s *Service, project string, in gen.TodoCreate, who Caller) gen.Todo {
	t.Helper()
	owner, _ := normalizeOwner(deref(in.Owner, ownerAI))
	if _, _, found := whyOf(deref(in.Notes, "")); !who.Human && owner == ownerHuman && in.Why == nil && !found {
		in.Why = ptr(strings.TrimPrefix(testWhy, "Why: "))
	}
	out, err := s.CreateTodo(ctx, project, in, who)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func todoState(t *testing.T, s *Service, id string) gen.Todo {
	t.Helper()
	out, err := s.GetTodo(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestTodosHaveOwnersCodesAndMetadata(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	if _, err := s.CreatePlan(ctx, p.Handle, samplePlan(), agentA); err != nil {
		t.Fatal(err)
	}

	// Who it is for defaults to who adds it.
	mine := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "  Rotate the API key  "}, asHuman)
	theirs := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Write the migration tests", Item: ptr("M1/P2"),
		Notes: ptr("Cover the **backfill**"), Metadata: &map[string]string{"file": "db/migrate.go", "priority": "high"}}, asAgentA)
	if mine.Owner != "human" || mine.Code != "T1" || mine.Title != "Rotate the API key" || mine.CreatedBy != "human" || mine.State != gen.TodoStateOpen {
		t.Fatalf("the human's todo: %+v", mine)
	}
	if theirs.Owner != "ai" || theirs.Code != "T2" || theirs.CreatedBy != agentA || theirs.ItemPath == nil || *theirs.ItemPath != "M1/P2" ||
		theirs.ItemTitle == nil || *theirs.ItemTitle != "Backfill customers" || theirs.Metadata["priority"] != "high" || theirs.Notes != "Cover the **backfill**" {
		t.Fatalf("the agent's todo: %+v", theirs)
	}
	// Any short name can own a todo; common spellings are tidied.
	for give, want := range map[string]string{"System": "system", " QA team ": "qa team", "agent": "ai", "Claude": "ai", "me": "human", "user": "human"} {
		td := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "For " + want, Owner: ptr(give)}, asAgentA)
		if td.Owner != want {
			t.Errorf("owner %q became %q, want %q", give, td.Owner, want)
		}
	}

	bad := []gen.TodoCreate{
		{Title: "   "},
		{Title: "T7"}, // a bare code is not a title
		{Title: strings.Repeat("x", 300)},
		{Title: "ok", Owner: ptr("no/slashes")},
		{Title: "ok", Item: ptr("M9")},
		{Title: "ok", Metadata: &map[string]string{"bad key": "v"}},
		{Title: "ok", Metadata: &map[string]string{"k": strings.Repeat("v", 600)}},
		{Title: "ok", Recurrence: &gen.TodoRecurrence{Every: 0, Unit: gen.Week}},
		{Title: "ok", Recurrence: &gen.TodoRecurrence{Every: 2, Unit: "fortnight"}},
	}
	for _, in := range bad {
		if _, err := s.CreateTodo(ctx, p.Handle, in, asAgentA); err == nil {
			t.Errorf("this todo must be refused: %+v", in)
		}
	}

	// Listing, by owner and by state.
	all, _ := s.ListTodos(ctx, p.Handle, "", "")
	forMe, _ := s.ListTodos(ctx, p.Handle, "human", "")
	if len(all) != 8 || len(forMe) != 3 {
		t.Fatalf("listing: %d in all, %d for the human", len(all), len(forMe))
	}
	detail, _ := s.GetProject(ctx, p.Handle)
	if detail.Todos == nil || len(*detail.Todos) != 8 || detail.Project.TodosOpen == nil || *detail.Project.TodosOpen != 8 ||
		detail.Project.TodosHuman == nil || *detail.Project.TodosHuman != 3 {
		t.Fatalf("the project does not carry its todos: %v %v", detail.Project.TodosOpen, detail.Project.TodosHuman)
	}

	// Changing: title, notes, metadata (replaced as a whole), owner.
	out, err := s.UpdateTodo(ctx, theirs.Id, gen.TodoPatch{Title: ptr("Write the backfill tests"), Metadata: &map[string]string{"file": "db/backfill_test.go"},
		Owner: ptr("system")}, asAgentA)
	if err != nil || out.Title != "Write the backfill tests" || len(out.Metadata) != 1 || out.Owner != "system" || out.Code != "T2" {
		t.Fatalf("update: %+v %v", out, err)
	}
	if _, err := s.UpdateTodo(ctx, "tod_nope", gen.TodoPatch{Title: ptr("x y")}, asHuman); err == nil {
		t.Fatal("updating an unknown todo must fail")
	}
	if err := s.DeleteTodo(ctx, theirs.Id, asAgentA); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetTodo(ctx, theirs.Id); err == nil {
		t.Fatal("a deleted todo is still there")
	}
	// A code is never reused.
	if next := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "One more thing"}, asAgentA); next.Code != "T9" {
		t.Fatalf("next code: %s", next.Code)
	}
}

func TestTodoDoneReopenAndRecurring(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")

	once := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Tag the release"}, asAgentA)
	out, err := s.UpdateTodo(ctx, once.Id, gen.TodoPatch{Done: ptr(true)}, asAgentA)
	if err != nil || out.State != gen.TodoStateDone || out.DoneAt == nil || out.DoneBy == nil || *out.DoneBy != agentA || out.DoneCount != 1 {
		t.Fatalf("done: %+v %v", out, err)
	}
	if out, _ = s.UpdateTodo(ctx, once.Id, gen.TodoPatch{Done: ptr(true)}, asAgentA); out.DoneCount != 1 {
		t.Fatalf("ticking twice counted twice: %d", out.DoneCount)
	}
	if out, _ = s.UpdateTodo(ctx, once.Id, gen.TodoPatch{Done: ptr(false)}, asHuman); out.State != gen.TodoStateOpen || out.DoneAt != nil {
		t.Fatalf("reopen: %+v", out)
	}

	// A recurring todo is due at once, rests after it is done, and comes back by itself.
	weekly := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Update the dependencies", Recurrence: &gen.TodoRecurrence{Every: 1, Unit: gen.Week}}, asAgentA)
	if weekly.State != gen.TodoStateOpen || weekly.DueAt == nil || weekly.Recurrence == nil || weekly.Recurrence.Every != 1 {
		t.Fatalf("new recurring todo: %+v", weekly)
	}
	clock.advance(2 * time.Hour)
	out, _ = s.UpdateTodo(ctx, weekly.Id, gen.TodoPatch{Done: ptr(true)}, asAgentA)
	doneAt := clock.now()
	if out.State != gen.TodoStateResting || out.DoneCount != 1 || out.DoneAt == nil || out.DueAt == nil {
		t.Fatalf("recurring todo after done: %+v", out)
	}
	if d := out.DueAt.Sub(doneAt); d < 7*24*time.Hour-time.Minute || d > 7*24*time.Hour+time.Minute {
		t.Fatalf("it should be due again a week after it was done, got %s", d)
	}
	open, _ := s.ListTodos(ctx, p.Handle, "", "open")
	resting, _ := s.ListTodos(ctx, p.Handle, "", "resting")
	if len(open) != 1 || open[0].Id != once.Id || len(resting) != 1 || resting[0].Id != weekly.Id {
		t.Fatalf("by state: open %d resting %d", len(open), len(resting))
	}
	clock.advance(6 * 24 * time.Hour)
	if todoState(t, s, weekly.Id).State != gen.TodoStateResting {
		t.Fatal("it came back too early")
	}
	clock.advance(2 * 24 * time.Hour)
	if back := todoState(t, s, weekly.Id); back.State != gen.TodoStateOpen || back.DoneCount != 1 {
		t.Fatalf("it did not come back: %+v", back)
	}
	// Done again: still recurring, counted, due a week after this time.
	out, _ = s.UpdateTodo(ctx, weekly.Id, gen.TodoPatch{Done: ptr(true)}, asHuman)
	if out.State != gen.TodoStateResting || out.DoneCount != 2 || *out.DoneBy != "human" {
		t.Fatalf("second round: %+v", out)
	}
	// Reopening a resting one makes it due now.
	if out, _ = s.UpdateTodo(ctx, weekly.Id, gen.TodoPatch{Done: ptr(false)}, asHuman); out.State != gen.TodoStateOpen {
		t.Fatalf("reopening a resting todo: %+v", out)
	}

	// Other rhythms, a first due date, and turning recurrence off and on.
	due := clock.now().Add(48 * time.Hour)
	monthly := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Review the invoices", Recurrence: &gen.TodoRecurrence{Every: 2, Unit: gen.Month}, DueAt: &due}, asHuman)
	if monthly.DueAt == nil || !monthly.DueAt.Equal(due) || monthly.State != gen.TodoStateOpen {
		t.Fatalf("recurring with a first date: %+v", monthly)
	}
	out, _ = s.UpdateTodo(ctx, monthly.Id, gen.TodoPatch{Done: ptr(true)}, asHuman)
	if got := out.DueAt.Sub(clock.now()); got < 58*24*time.Hour || got > 63*24*time.Hour {
		t.Fatalf("two months later, got %s", got)
	}
	if out, _ = s.UpdateTodo(ctx, monthly.Id, gen.TodoPatch{ClearRecurrence: ptr(true)}, asHuman); out.Recurrence != nil || out.State != gen.TodoStateDone {
		t.Fatalf("a recurring todo that was done and is made one-time is done: %+v", out)
	}
	if out, _ = s.UpdateTodo(ctx, once.Id, gen.TodoPatch{Recurrence: &gen.TodoRecurrence{Every: 3, Unit: gen.Day}}, asHuman); out.Recurrence == nil || out.State != gen.TodoStateOpen || out.DueAt == nil {
		t.Fatalf("a one-time todo made recurring: %+v", out)
	}
	if out, _ = s.UpdateTodo(ctx, once.Id, gen.TodoPatch{DueAt: &due}, asHuman); !out.DueAt.Equal(due) {
		t.Fatalf("setting a due date: %+v", out)
	}

	// The events say what happened, by title.
	events, _ := s.ListEvents(ctx, p.Handle, 0, 100)
	seen := ""
	for _, ev := range events {
		seen += ev.Type + ":" + ev.Summary + "\n"
	}
	for _, want := range []string{"todo.created", "todo.done", "todo.reopened", "Update the dependencies (T2)"} {
		if !strings.Contains(seen, want) {
			t.Errorf("events are missing %q:\n%s", want, seen)
		}
	}
}

func TestAgentsTickOffButDoNotTakeWhatBelongsToTheHuman(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	own := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Call the bank"}, asHuman)
	asked := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Approve the staging deploy", Owner: ptr("human")}, asAgentA)
	forAI := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Fix the flaky test", Owner: ptr("ai")}, asHuman)

	refused := func(name string, err error) {
		t.Helper()
		var ce *Error
		if err == nil || !errors.As(err, &ce) || ce.Status != 403 {
			t.Errorf("%s: want a refusal, got %v", name, err)
		}
	}
	_, err := s.UpdateTodo(ctx, asked.Id, gen.TodoPatch{Owner: ptr("ai")}, asAgentA)
	refused("taking a todo away from the human", err)
	_, err = s.UpdateTodo(ctx, own.Id, gen.TodoPatch{Title: ptr("Call the bank tomorrow")}, asAgentA)
	refused("rewording what the human wrote for themselves", err)
	refused("deleting what the human wrote for themselves", s.DeleteTodo(ctx, own.Id, asAgentA))

	// What an agent asked the human for, it may reword or withdraw.
	if out, err := s.UpdateTodo(ctx, asked.Id, gen.TodoPatch{Title: ptr("Approve the staging deploy of v2")}, asAgentA); err != nil || out.Title != "Approve the staging deploy of v2" {
		t.Fatalf("rewording its own request: %+v %v", out, err)
	}
	// Done is done, whoever did it: an agent may tick off what is the human's.
	if out, err := s.UpdateTodo(ctx, asked.Id, gen.TodoPatch{Done: ptr(true)}, asAgentA); err != nil || out.State != gen.TodoStateDone {
		t.Fatalf("an agent ticking off a todo it filed for the human: %+v %v", out, err)
	}
	if err := s.DeleteTodo(ctx, asked.Id, asAgentA); err != nil {
		t.Fatalf("withdrawing its own request: %v", err)
	}
	// What the human gave to agents, agents work on freely; the human can do anything.
	if out, err := s.UpdateTodo(ctx, forAI.Id, gen.TodoPatch{Done: ptr(true)}, asAgentA); err != nil || out.State != gen.TodoStateDone {
		t.Fatalf("an agent finishing its own todo: %+v %v", out, err)
	}
	if out, err := s.UpdateTodo(ctx, own.Id, gen.TodoPatch{Done: ptr(true)}, asHuman); err != nil || out.State != gen.TodoStateDone {
		t.Fatalf("the human finishing theirs: %+v %v", out, err)
	}
}

func TestAgentsMirrorTheirTodoList(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	human := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Call the bank"}, asHuman)
	loose := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Added by hand, no ref"}, asAgentA)

	sync := func(prune bool, entries ...gen.TodoSyncEntry) []gen.Todo {
		t.Helper()
		out, err := s.SyncTodos(ctx, p.Handle, gen.TodoSync{Todos: entries, Prune: &prune}, asAgentA)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	byRef := func(list []gen.Todo, ref string) *gen.Todo {
		for i := range list {
			if list[i].Ref != nil && *list[i].Ref == ref {
				return &list[i]
			}
		}
		return nil
	}
	list := sync(false,
		gen.TodoSyncEntry{Ref: "deps", Title: "Update the dependencies", Recurrence: &gen.TodoRecurrence{Every: 1, Unit: gen.Week}},
		gen.TodoSyncEntry{Ref: "ci", Title: "Make CI faster", Metadata: &map[string]string{"source": "TODO.md"}},
		gen.TodoSyncEntry{Ref: "key", Title: "Give me the staging key", Owner: ptr("human"), Notes: ptr(testWhy)},
		gen.TodoSyncEntry{Ref: "old", Title: "Remove the old importer", Done: ptr(true)},
	)
	if len(list) != 6 || byRef(list, "deps").Recurrence == nil || byRef(list, "ci").Metadata["source"] != "TODO.md" ||
		byRef(list, "key").Owner != "human" || byRef(list, "old").State != gen.TodoStateDone || byRef(list, "ci").Owner != "ai" {
		t.Fatalf("first mirror: %d todos", len(list))
	}
	ciCode := byRef(list, "ci").Code

	// Mirroring again updates in place: same todo, same code, new words, and done states follow.
	list = sync(false,
		gen.TodoSyncEntry{Ref: "ci", Title: "Make CI twice as fast", Done: ptr(true)},
		gen.TodoSyncEntry{Ref: "key", Title: "Give me the staging key", Owner: ptr("human"), Notes: ptr(testWhy), Done: ptr(true)},
		gen.TodoSyncEntry{Ref: "old", Title: "Remove the old importer", Done: ptr(false)},
	)
	if len(list) != 6 || byRef(list, "ci").Code != ciCode || byRef(list, "ci").Title != "Make CI twice as fast" || byRef(list, "ci").State != gen.TodoStateDone ||
		byRef(list, "old").State != gen.TodoStateOpen {
		t.Fatalf("second mirror: %+v", list)
	}
	// A mirror ticks off the human's todo too.
	if byRef(list, "key").State != gen.TodoStateDone {
		t.Fatal("a mirror did not tick off the human's todo")
	}
	// Without prune nothing is removed; with prune, only what was mirrored and is gone, and
	// never what is for the human (the agent can withdraw that one by deleting it).
	list = sync(true, gen.TodoSyncEntry{Ref: "ci", Title: "Make CI twice as fast"})
	if len(list) != 4 || byRef(list, "ci") == nil || byRef(list, "deps") != nil || byRef(list, "key") == nil {
		t.Fatalf("after pruning: %+v", list)
	}
	ids := map[string]bool{}
	for _, td := range list {
		ids[td.Id] = true
	}
	if !ids[human.Id] || !ids[loose.Id] {
		t.Fatal("pruning removed a todo that was never mirrored")
	}
	// A mirror entry needs a ref and a real title, and refs are unique in one call.
	for _, bad := range [][]gen.TodoSyncEntry{
		{{Ref: " ", Title: "No ref"}},
		{{Ref: "a", Title: " "}},
		{{Ref: "a", Title: "First"}, {Ref: "a", Title: "Second"}},
	} {
		if _, err := s.SyncTodos(ctx, p.Handle, gen.TodoSync{Todos: bad}, asAgentA); err == nil {
			t.Errorf("this mirror must be refused: %+v", bad)
		}
	}
}

func TestTodosInTheAgentBrief(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Fix the flaky test", Owner: ptr("ai")}, asHuman)
	addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Update the dependencies", Recurrence: &gen.TodoRecurrence{Every: 1, Unit: gen.Week}}, asAgentA)
	addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Call the bank"}, asHuman)
	done := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Already finished"}, asAgentA)
	s.UpdateTodo(ctx, done.Id, gen.TodoPatch{Done: ptr(true)}, asAgentA)

	text, err := s.StatusText(ctx, p.Handle)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Fix the flaky test (T1)", "Update the dependencies (T2)", "every week", "1 todo is for the human"} {
		if !strings.Contains(text, want) {
			t.Errorf("the brief is missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "Already finished") {
		t.Errorf("the brief lists a finished todo:\n%s", text)
	}
}
