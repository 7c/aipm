package core

import (
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// eventTypes are the kinds of what happened in a project, newest first.
func eventTypes(t *testing.T, s *Service, project string) string {
	t.Helper()
	events, err := s.ListEvents(ctx, project, 0, 200)
	if err != nil {
		t.Fatal(err)
	}
	kinds := make([]string, len(events))
	for i, e := range events {
		kinds[i] = e.Type
	}
	return strings.Join(kinds, " ")
}

func undoTodo(t *testing.T, s *Service, id string, who Caller) gen.Todo {
	t.Helper()
	out, err := s.UndoTodo(ctx, id, who)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// A tick by mistake is taken back, and the todo is as it was: not merely open again.
func TestATickIsTakenBack(t *testing.T) {
	s, clock, p, _, todos := waitingShop(t)
	clock.advance(time.Minute)

	// A todo with a day, which the human had put off.
	day := clock.now().Add(72 * time.Hour)
	before := answerTodo(t, s, todos["T5"].Id, gen.TodoPatch{DueAt: &day, LaterDays: ptr(2)}, asHuman)
	if before.LaterUntil == nil || before.DueAt == nil || before.UndoUntil != nil {
		t.Fatalf("put off, with a day, and nothing to take back: %+v", before)
	}
	clock.advance(time.Minute)
	ticked := answerTodo(t, s, before.Id, gen.TodoPatch{Done: ptr(true)}, asHuman)
	if ticked.State != gen.TodoStateDone || ticked.UndoUntil == nil || ticked.UndoUntil.Sub(*ticked.DoneAt).Round(time.Second) != undoFor {
		t.Fatalf("ticked off, to be taken back for ten minutes: %+v", ticked)
	}
	clock.advance(time.Minute)
	back := undoTodo(t, s, before.Id, asHuman)
	if back.State != gen.TodoStateOpen || back.DoneAt != nil || back.DoneBy != nil || back.DoneCount != 0 || back.Resolution != nil ||
		back.DueAt == nil || !back.DueAt.Equal(*before.DueAt) || back.LaterUntil == nil || !back.LaterUntil.Equal(*before.LaterUntil) || back.UndoUntil != nil {
		t.Errorf("it is not as it was before: %+v", back)
	}
	if _, err := s.UndoTodo(ctx, before.Id, asHuman); err == nil || !strings.Contains(err.Error(), "nothing to take back") {
		t.Errorf("taken back twice: %v", err)
	}
	if got := eventTypes(t, s, p.Handle); !strings.Contains(got, "todo.undone") {
		t.Errorf("the history does not say that it was taken back: %s", got)
	}
}

// A chore that was ticked by mistake has not been done once more, and is due when it was.
func TestTheRoundOfAChoreIsTakenBack(t *testing.T) {
	s, clock, p, _, _ := waitingShop(t)
	weekly := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Look at the backups", Owner: ptr("human"), Recurrence: &gen.TodoRecurrence{Every: 1, Unit: gen.Week}}, asAgentA)
	clock.advance(time.Hour)
	first := answerTodo(t, s, weekly.Id, gen.TodoPatch{Done: ptr(true)}, asHuman)
	clock.advance(8 * 24 * time.Hour) // due again, a day late
	due := todoState(t, s, weekly.Id)
	if due.State != gen.TodoStateOpen || due.DoneCount != 1 || due.UndoUntil != nil {
		t.Fatalf("due again, and the first round can no longer be taken back: %+v", due)
	}
	ticked := answerTodo(t, s, weekly.Id, gen.TodoPatch{Done: ptr(true)}, asHuman)
	if ticked.State != gen.TodoStateResting || ticked.DoneCount != 2 {
		t.Fatalf("ticked off again: %+v", ticked)
	}
	clock.advance(30 * time.Second)
	back := undoTodo(t, s, weekly.Id, asHuman)
	if back.State != gen.TodoStateOpen || back.DoneCount != 1 || back.DueAt == nil || !back.DueAt.Equal(*due.DueAt) ||
		back.DoneAt == nil || !back.DoneAt.Equal(*first.DoneAt) || deref(back.DoneBy, "") != "human" {
		t.Errorf("the second round is not taken back as it was: %+v, due before %v", back, due.DueAt)
	}

	// Closed as not needed while it rests, and taken back: it rests on.
	ticked = answerTodo(t, s, weekly.Id, gen.TodoPatch{Done: ptr(true)}, asHuman)
	clock.advance(time.Minute)
	closed := answerTodo(t, s, weekly.Id, gen.TodoPatch{NotNeeded: ptr(true)}, asHuman)
	if closed.State != gen.TodoStateDone || closed.UndoUntil == nil {
		t.Fatalf("closed for good: %+v", closed)
	}
	back = undoTodo(t, s, weekly.Id, asHuman)
	if back.State != gen.TodoStateResting || back.Resolution == nil || *back.Resolution != gen.TodoResolutionDone || back.DoneCount != 2 || !back.DueAt.Equal(*ticked.DueAt) {
		t.Errorf("the close is not taken back to the round that rests: %+v", back)
	}
}

// Who ticked it takes it back, nobody else, and not for ever.
func TestWhoTakesATickBackAndUntilWhen(t *testing.T) {
	s, clock, p, _, todos := waitingShop(t)
	clock.advance(time.Minute)
	id := todos["T5"].Id
	if _, err := s.UndoTodo(ctx, id, asHuman); err == nil || !strings.Contains(err.Error(), "nothing to take back") {
		t.Errorf("an open todo: %v", err)
	}
	if _, err := s.UndoTodo(ctx, "tdo_none", asHuman); err == nil {
		t.Error("a todo that is not there")
	}
	answerTodo(t, s, id, gen.TodoPatch{Done: ptr(true)}, asHuman)
	if _, err := s.UndoTodo(ctx, id, asAgentA); err == nil || !strings.Contains(err.Error(), "only who ticked it off") {
		t.Errorf("an agent takes back the human's tick: %v", err)
	}
	clock.advance(undoFor + time.Second)
	if td := todoState(t, s, id); td.UndoUntil != nil {
		t.Errorf("it still says until when: %+v", td.UndoUntil)
	}
	if _, err := s.UndoTodo(ctx, id, asHuman); err == nil || !strings.Contains(err.Error(), "too late") {
		t.Errorf("after ten minutes: %v", err)
	}

	// An agent takes back its own tick, the human does not: they reopen it if they want it open.
	mine := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Tidy the logs", Owner: ptr("ai")}, asAgentA)
	answerTodo(t, s, mine.Id, gen.TodoPatch{Done: ptr(true)}, asAgentA)
	if _, err := s.UndoTodo(ctx, mine.Id, asHuman); err == nil || !strings.Contains(err.Error(), "only who ticked it off") {
		t.Errorf("the human takes back an agent's tick: %v", err)
	}
	if back := undoTodo(t, s, mine.Id, asAgentA); back.State != gen.TodoStateOpen {
		t.Errorf("an agent takes back its own tick: %+v", back)
	}

	// What was changed since is not taken back: opened again by hand, or its rhythm.
	answerTodo(t, s, id, gen.TodoPatch{Done: ptr(false)}, asHuman)
	answerTodo(t, s, id, gen.TodoPatch{Done: ptr(true)}, asHuman)
	answerTodo(t, s, id, gen.TodoPatch{Done: ptr(false)}, asHuman)
	if td := todoState(t, s, id); td.UndoUntil != nil {
		t.Errorf("opened again by hand, and there is still something to take back: %+v", td)
	}
	answerTodo(t, s, id, gen.TodoPatch{Done: ptr(true)}, asHuman)
	answerTodo(t, s, id, gen.TodoPatch{Recurrence: &gen.TodoRecurrence{Every: 1, Unit: gen.Week}}, asHuman)
	if td := todoState(t, s, id); td.UndoUntil != nil {
		t.Errorf("it became a chore since, and there is still something to take back: %+v", td)
	}
}

// What the tick told the agents is taken back with it: withdrawn when it has not gone out, and
// followed by a line when it has.
func TestWhatATickToldTheAgentsIsTakenBack(t *testing.T) {
	s, clock, p, plan, todos := waitingShop(t)
	clock.advance(time.Minute)

	// T1 belongs to Refund flow (M2), which waits: a plain tick tells the agent. Nobody has read it yet.
	answerTodo(t, s, todos["T1"].Id, gen.TodoPatch{Done: ptr(true)}, asHuman)
	if told := messagesOf(t, s, p.Handle, gen.MessageKindTodo); len(told) != 1 {
		t.Fatalf("the agent is told of the tick: %+v", told)
	}
	undoTodo(t, s, todos["T1"].Id, asHuman)
	if told := messagesOf(t, s, p.Handle, gen.MessageKindTodo); len(told) != 0 {
		t.Errorf("what had not gone out is still there: %+v", told)
	}
	if it := planItem(t, s, plan.Id, "M2"); !strings.Contains(codes(it.TodosForYou), "T1") {
		t.Errorf("M2 no longer waits on T1: %s", codes(it.TodosForYou))
	}

	// Ticked with words, which stand in the exchange. Not gone out: the words go with the tick.
	answerTodo(t, s, todos["T2"].Id, gen.TodoPatch{Done: ptr(true), Reply: ptr("Ordered, it comes on Friday")}, asHuman)
	if back := undoTodo(t, s, todos["T2"].Id, asHuman); len(back.Replies) != 0 {
		t.Errorf("the words of a tick that never went out stay: %+v", back.Replies)
	}
	if told := messagesOf(t, s, p.Handle, gen.MessageKindTodo); len(told) != 0 {
		t.Errorf("the words still go out: %+v", told)
	}

	// Gone out: the agent has read it. The words stay, and one line says that it was taken back.
	answerTodo(t, s, todos["T2"].Id, gen.TodoPatch{NotNeeded: ptr(true), Reply: ptr("We stay on the machine we have")}, asHuman)
	if _, err := s.GetInbox(ctx, p.Handle, agentA, 0, "poll"); err != nil {
		t.Fatal(err)
	}
	clock.advance(time.Minute)
	back := undoTodo(t, s, todos["T2"].Id, asHuman)
	if back.State != gen.TodoStateOpen || back.Resolution != nil || len(back.Replies) != 1 {
		t.Errorf("open again, with the words that the agent has read: %+v", back)
	}
	told := messagesOf(t, s, p.Handle, gen.MessageKindTodo)
	if len(told) != 2 {
		t.Fatalf("the agent is told that it was taken back: %+v", told)
	}
	mustSay(t, told[0].Text, `The human took back that they closed their todo "Order a larger database machine" (T2)`, "It is to be done again", "by mistake")
	if told[0].Status != gen.Queued || told[0].Body != "Taken back: Order a larger database machine (T2)" {
		t.Errorf("the line about it: %+v", told[0])
	}
}
