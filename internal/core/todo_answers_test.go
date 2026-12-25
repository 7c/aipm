package core

import (
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

func answerTodo(t *testing.T, s *Service, id string, in gen.TodoPatch, who Caller) gen.Todo {
	t.Helper()
	out, err := s.UpdateTodo(ctx, id, in, who)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func mustSay(t *testing.T, text string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("the agent's message should say %q:\n%s", want, text)
		}
	}
}

func TestTheHumanRepliesToATodoAndTheAgentAnswersOnIt(t *testing.T) {
	s, clock, p, _, todos := waitingShop(t)
	clock.advance(time.Minute)

	// A reply leaves the todo open and goes to the agents as the human's words.
	td := answerTodo(t, s, todos["T5"].Id, gen.TodoPatch{Reply: ptr("  Which one, the wildcard?  ")}, asHuman)
	if td.State != gen.TodoStateOpen || td.Resolution != nil || len(td.Replies) != 1 {
		t.Fatalf("a reply keeps the todo open: %+v", td)
	}
	r := td.Replies[0]
	if !r.Human || r.By != "human" || r.Kind != gen.TodoReplyKindReply || r.Text != "Which one, the wildcard?" || r.MessageId == nil {
		t.Errorf("the human's reply: %+v", r)
	}
	told := messagesOf(t, s, p.Handle, gen.MessageKindTodo)
	if len(told) != 1 {
		t.Fatalf("the agent is told once: %+v", told)
	}
	m := told[0]
	if m.Id != *r.MessageId || m.Body != "Which one, the wildcard?" || m.ItemPath != nil {
		t.Errorf("the message: %+v", m)
	}
	mustSay(t, m.Text, `The human replied about their todo "Renew the certificate" (T5)`, "It stays open.",
		"Which one, the wildcard?", "todo_update", `aipm todo reply T5`, "aipm ack "+m.Id)

	// The agent answers on the todo. That is shown to the human and sent into no session.
	td = answerTodo(t, s, todos["T5"].Id, gen.TodoPatch{Reply: ptr("The wildcard; it runs out on 10 January")}, asAgentA)
	if len(td.Replies) != 2 || td.Replies[1].Human || td.Replies[1].By != agentA || td.Replies[1].MessageId != nil ||
		td.Replies[1].Text != "The wildcard; it runs out on 10 January" {
		t.Errorf("the agent's answer: %+v", td.Replies)
	}
	if told := messagesOf(t, s, p.Handle, gen.MessageKindTodo); len(told) != 1 {
		t.Errorf("an agent's words go to no agent: %d messages", len(told))
	}

	// The exchange is part of the list, and a todo without one has an empty list.
	list, err := s.ListTodos(ctx, p.Handle, "", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range list {
		if x.Replies == nil {
			t.Errorf("%s has no list of replies", x.Code)
		}
		if x.Code == "T5" && len(x.Replies) != 2 {
			t.Errorf("T5 in the list: %+v", x.Replies)
		}
	}
}

func TestTheHumanClosesATodoAsNotNeeded(t *testing.T) {
	s, clock, p, plan, todos := waitingShop(t)
	clock.advance(time.Minute)

	// T2 is named in the note of Refund flow (M2), which waits on it. One message says it all.
	td := answerTodo(t, s, todos["T2"].Id, gen.TodoPatch{NotNeeded: ptr(true), Reply: ptr("We stay on the machine we have")}, asHuman)
	if td.State != gen.TodoStateDone || td.Resolution == nil || *td.Resolution != gen.TodoResolutionNotNeeded ||
		deref(td.DoneBy, "") != "human" || len(td.Replies) != 1 || td.Replies[0].Kind != gen.TodoReplyKindNotNeeded {
		t.Fatalf("closed as not needed: %+v", td)
	}
	told := messagesOf(t, s, p.Handle, gen.MessageKindTodo)
	if len(told) != 1 {
		t.Fatalf("the agent is told once: %+v", told)
	}
	mustSay(t, told[0].Text, `The human closed their todo "Order a larger database machine" (T2)`, "not needed any more",
		"We stay on the machine we have", "Do not do it", "Refund flow (M2) waits on it", "todo_sync")
	if told[0].ItemPath == nil || *told[0].ItemPath != "M2" {
		t.Errorf("the message is about the item that waited: %+v", told[0])
	}
	if it := planItem(t, s, plan.Id, "M2"); codes(it.TodosForYou) != "[T1]" || it.RepliedAt == nil {
		t.Errorf("M2 waits on T1 alone now and counts the close as an answer: %s %v", codes(it.TodosForYou), it.RepliedAt)
	}

	// Without words it still tells the agent, as it may be waiting for the todo.
	answerTodo(t, s, todos["T5"].Id, gen.TodoPatch{NotNeeded: ptr(true)}, asHuman)
	told = messagesOf(t, s, p.Handle, gen.MessageKindTodo)
	if len(told) != 2 || strings.Contains(told[0].Text, "They wrote") || told[0].Body != "Not needed any more: Renew the certificate (T5)" {
		t.Errorf("closed without words: %+v", told)
	}

	// A recurring todo closed as not needed is finished for good instead of resting.
	weekly := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Look at the backups", Owner: ptr("human"),
		Recurrence: &gen.TodoRecurrence{Every: 1, Unit: gen.Week}}, asAgentA)
	td = answerTodo(t, s, weekly.Id, gen.TodoPatch{NotNeeded: ptr(true)}, asHuman)
	if td.State != gen.TodoStateDone || *td.Resolution != gen.TodoResolutionNotNeeded {
		t.Errorf("a recurring todo closed as not needed: %+v", td)
	}
	// What the human closed, only they open again; then it is to be done once more.
	if _, err := s.UpdateTodo(ctx, weekly.Id, gen.TodoPatch{Done: ptr(false)}, asAgentA); err == nil {
		t.Error("an agent reopened what the human closed")
	}
	td = answerTodo(t, s, weekly.Id, gen.TodoPatch{Done: ptr(false)}, asHuman)
	if td.State != gen.TodoStateOpen || td.Resolution != nil {
		t.Errorf("reopened: %+v", td)
	}
	td = answerTodo(t, s, weekly.Id, gen.TodoPatch{Done: ptr(true)}, asHuman)
	if td.State != gen.TodoStateResting || td.Resolution == nil || *td.Resolution != gen.TodoResolutionDone {
		t.Errorf("ticked off, a recurring todo rests again: %+v", td)
	}
}

func TestTheHumanTicksOffATodoWithWords(t *testing.T) {
	s, clock, p, _, todos := waitingShop(t)
	clock.advance(time.Minute)

	td := answerTodo(t, s, todos["T1"].Id, gen.TodoPatch{Done: ptr(true), Reply: ptr("Monday the 4th")}, asHuman)
	if td.State != gen.TodoStateDone || *td.Resolution != gen.TodoResolutionDone || td.Replies[0].Kind != gen.TodoReplyKindDone {
		t.Fatalf("ticked off with words: %+v", td)
	}
	told := messagesOf(t, s, p.Handle, gen.MessageKindTodo)
	if len(told) != 1 {
		t.Fatalf("one message, not one for the tick and one for the words: %+v", told)
	}
	mustSay(t, told[0].Text, `The human ticked off their todo "Choose the day of the launch" (T1)`, "Monday the 4th",
		"Refund flow (M2) waits on it", "todo_sync")

	// A tick without words on a todo nothing waits on tells nobody, as before.
	answerTodo(t, s, todos["T5"].Id, gen.TodoPatch{Done: ptr(true)}, asHuman)
	if told := messagesOf(t, s, p.Handle, gen.MessageKindTodo); len(told) != 1 {
		t.Errorf("a plain tick of a todo nothing waits on: %d messages", len(told))
	}
	// Words for the agents' own todo go to them as well.
	td = answerTodo(t, s, todos["T3"].Id, gen.TodoPatch{Reply: ptr("Keep them short")}, asHuman)
	told = messagesOf(t, s, p.Handle, gen.MessageKindTodo)
	if len(told) != 2 || td.State != gen.TodoStateOpen {
		t.Fatalf("a reply on the agents' todo: %+v", told)
	}
	mustSay(t, told[0].Text, `The human replied about the todo "Write the release notes" (T3) for ai`, "Keep them short") // newest first
}

func TestWhatATodoAnswerMustBe(t *testing.T) {
	s, _, p, _, todos := waitingShop(t)
	for name, c := range map[string]struct {
		id string
		in gen.TodoPatch
	}{
		"empty words":                     {todos["T5"].Id, gen.TodoPatch{Reply: ptr("   ")}},
		"too many words":                  {todos["T5"].Id, gen.TodoPatch{Reply: ptr(strings.Repeat("w", 4001))}},
		"not needed and reopened at once": {todos["T5"].Id, gen.TodoPatch{NotNeeded: ptr(true), Done: ptr(false)}},
		"not needed after it was done":    {todos["T4"].Id, gen.TodoPatch{NotNeeded: ptr(true)}},
	} {
		if _, err := s.UpdateTodo(ctx, c.id, c.in, asHuman); err == nil {
			t.Errorf("%s: must be refused", name)
		}
	}
	if got := todoState(t, s, todos["T5"].Id); got.State != gen.TodoStateOpen || len(got.Replies) != 0 {
		t.Errorf("a refused answer changes nothing: %+v", got)
	}

	// An agent may close a todo as not needed, the human's too, as it may tick it off; it tells nobody.
	td := answerTodo(t, s, todos["T3"].Id, gen.TodoPatch{NotNeeded: ptr(true), Reply: ptr("Covered by the changelog")}, asAgentA)
	if *td.Resolution != gen.TodoResolutionNotNeeded || td.Replies[0].Human {
		t.Errorf("the agent closed its todo: %+v", td)
	}
	answerTodo(t, s, todos["T5"].Id, gen.TodoPatch{NotNeeded: ptr(true)}, asAgentA)
	if told := messagesOf(t, s, p.Handle, gen.MessageKindTodo); len(told) != 0 {
		t.Errorf("what agents do is told to no agent: %+v", told)
	}
	// Not needed again changes nothing and is no error.
	if _, err := s.UpdateTodo(ctx, todos["T5"].Id, gen.TodoPatch{NotNeeded: ptr(true)}, asHuman); err != nil {
		t.Errorf("closing what is closed: %v", err)
	}
}

func TestAMirroredListClosesATodoAsNotNeeded(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	sync := func(entries ...gen.TodoSyncEntry) map[string]gen.Todo {
		t.Helper()
		out, err := s.SyncTodos(ctx, p.Handle, gen.TodoSync{Todos: entries}, asAgentA)
		if err != nil {
			t.Fatal(err)
		}
		byRef := map[string]gen.Todo{}
		for _, td := range out {
			byRef[deref(td.Ref, td.Code)] = td
		}
		return byRef
	}
	notNeeded := func(td gen.Todo) bool { return td.Resolution != nil && *td.Resolution == gen.TodoResolutionNotNeeded }
	weekly := &gen.TodoRecurrence{Every: 1, Unit: gen.Week}

	got := sync(
		gen.TodoSyncEntry{Ref: "ci", Title: "Make CI faster"},
		gen.TodoSyncEntry{Ref: "docs", Title: "Write the guide", Done: ptr(true), NotNeeded: ptr(true)},
		gen.TodoSyncEntry{Ref: "deps", Title: "Update the dependencies", Recurrence: weekly},
		gen.TodoSyncEntry{Ref: "key", Title: "Put the key in .env", Owner: ptr("human")},
		gen.TodoSyncEntry{Ref: "notes", Title: "Write the release notes", Done: ptr(true)},
	)
	if !notNeeded(got["docs"]) || got["ci"].State != gen.TodoStateOpen {
		t.Fatalf("a new entry crossed out as not needed: %+v", got["docs"])
	}
	// The list says so later: the todo is closed, a recurring one too, and no agent is told.
	got = sync(
		gen.TodoSyncEntry{Ref: "ci", Title: "Make CI faster", Done: ptr(true), NotNeeded: ptr(true)},
		gen.TodoSyncEntry{Ref: "docs", Title: "Write the guide", Done: ptr(true), NotNeeded: ptr(true)},
		gen.TodoSyncEntry{Ref: "deps", Title: "Update the dependencies", Recurrence: weekly, NotNeeded: ptr(true)},
		gen.TodoSyncEntry{Ref: "key", Title: "Put the key in .env", Owner: ptr("human")},
		gen.TodoSyncEntry{Ref: "notes", Title: "Write the release notes", Done: ptr(true), NotNeeded: ptr(true)},
	)
	if !notNeeded(got["ci"]) || !notNeeded(got["deps"]) || got["deps"].State != gen.TodoStateDone {
		t.Errorf("closed by the list: %+v %+v", got["ci"], got["deps"])
	}
	if notNeeded(got["notes"]) || got["notes"].State != gen.TodoStateDone {
		t.Errorf("a todo that was done stays done: %+v", got["notes"])
	}
	if told := messagesOf(t, s, p.Handle, gen.MessageKindTodo); len(told) != 0 {
		t.Errorf("what a list says is told to no agent: %+v", told)
	}
	// The human closed one on the board; a list that only has it ticked off leaves it closed.
	if _, err := s.UpdateTodo(ctx, got["key"].Id, gen.TodoPatch{NotNeeded: ptr(true)}, asHuman); err != nil {
		t.Fatal(err)
	}
	got = sync(gen.TodoSyncEntry{Ref: "key", Title: "Put the key in .env", Owner: ptr("human"), Done: ptr(true)})
	if !notNeeded(got["key"]) {
		t.Errorf("an entry without not_needed changes nothing about how a todo was finished: %+v", got["key"])
	}
}

// An agent's answer brings the todo back to the human: on Home and in the rounds, until they
// write again or finish it.
func TestAnAnsweredTodoNeedsTheHumanAgain(t *testing.T) {
	s, clock, p, _, todos := waitingShop(t)
	answered := func() []gen.RoundStop {
		t.Helper()
		o, err := s.Overview(ctx)
		if err != nil {
			t.Fatal(err)
		}
		r, err := s.GetRounds(ctx)
		if err != nil {
			t.Fatal(err)
		}
		pick := func(stops []gen.RoundStop) []gen.RoundStop {
			out := []gen.RoundStop{}
			for _, st := range stops {
				if st.Kind == gen.TodoAnswered {
					out = append(out, st)
				}
			}
			return out
		}
		home, rounds := pick(o.Waiting), pick(r.Stops)
		if len(home) != len(rounds) {
			t.Fatalf("home lists %d, the rounds %d", len(home), len(rounds))
		}
		return home
	}
	say := func(code, words string, who Caller) {
		t.Helper()
		clock.advance(time.Minute)
		answerTodo(t, s, todos[code].Id, gen.TodoPatch{Reply: &words}, who)
	}

	// An agent that writes without having been asked does not call the human.
	say("T5", "The certificate runs out in January", asAgentA)
	// The human's own words wait on the agent.
	say("T5", "Which one, the wildcard?", asHuman)
	if got := answered(); len(got) != 0 {
		t.Fatalf("nobody answered yet: %+v", got)
	}
	say("T5", "The wildcard", asAgentA)
	clock.advance(time.Hour)
	got := answered()
	if len(got) != 1 {
		t.Fatalf("the agent answered: %+v", got)
	}
	st := got[0]
	if st.Id != "todo:"+todos["T5"].Id || st.Title != "Renew the certificate" || deref(st.Detail, "") != "The wildcard" || deref(st.Agent, "") != "claude" ||
		codes(st.Todos) != "[T5]" || len((*st.Todos)[0].Replies) != 3 || st.WaitingSeconds < 3600 || st.WaitingSeconds > 3700 ||
		st.ProjectHandle != p.Handle || st.Url != "/p/"+p.Handle+"/todos" {
		t.Errorf("the stop: %+v", st)
	}
	say("T5", "Then renew it", asHuman)
	if got := answered(); len(got) != 0 {
		t.Errorf("the human wrote again: %+v", got)
	}
	say("T5", "Done as far as I can; the payment is yours", asAgentA)
	tickOff(t, s, todos["T5"].Id, true, asHuman)
	if got := answered(); len(got) != 0 {
		t.Errorf("the todo is finished: %+v", got)
	}

	// Refund flow (M2) waits on T1 and lists it already; the agents' own todo is not the human's.
	for _, code := range []string{"T1", "T3"} {
		say(code, "When?", asHuman)
		say(code, "Next week", asAgentA)
	}
	if got := answered(); len(got) != 0 {
		t.Errorf("one thing is not listed twice, and T3 is for agents: %+v", got)
	}

	// The words about one round of a chore do not come back with the next round.
	weekly := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Look at the backups", Owner: ptr("human"),
		Recurrence: &gen.TodoRecurrence{Every: 1, Unit: gen.Week}}, asAgentA)
	todos["T6"] = weekly
	say("T6", "All of them?", asHuman)
	say("T6", "Only the nightly one", asAgentA)
	if got := answered(); len(got) != 1 {
		t.Fatalf("a chore that was answered: %+v", got)
	}
	tickOff(t, s, weekly.Id, true, asHuman)
	clock.advance(8 * 24 * time.Hour)
	if td := todoState(t, s, weekly.Id); td.State != gen.TodoStateOpen {
		t.Fatalf("the chore is due again: %s", td.State)
	}
	if got := answered(); len(got) != 0 {
		t.Errorf("last week's answer: %+v", got)
	}
}

func TestAReplyAboutAFinishedTodoDoesNotSayItIsOpen(t *testing.T) {
	s, _, p, _, todos := waitingShop(t)
	answerTodo(t, s, todos["T4"].Id, gen.TodoPatch{Reply: ptr("It looks great")}, asHuman)
	told := messagesOf(t, s, p.Handle, gen.MessageKindTodo)
	if len(told) != 1 || strings.Contains(told[0].Text, "stays open") {
		t.Fatalf("T4 was ticked off before: %+v", told)
	}
	mustSay(t, told[0].Text, "It was finished before and stays so.", "It looks great")
}
