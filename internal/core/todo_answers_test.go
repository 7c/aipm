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

// What the human writes on a todo goes to the agents as a message. The todo says what became of
// it: waiting, delivered to which session, acknowledged, and what the agent said it did with it.
func TestAReplyOnATodoSaysWhatBecameOfIt(t *testing.T) {
	s, clock, p, _, todos := waitingShop(t)
	clock.advance(time.Minute)
	id := todos["T2"].Id
	td := answerTodo(t, s, id, gen.TodoPatch{Reply: ptr("Take the 64 GB one")}, asHuman)
	said := td.Replies[0]
	if said.Delivery == nil || said.Delivery.Status != gen.Queued || said.Delivery.MessageId != deref(said.MessageId, "") || said.Delivery.Session != nil || said.Delivery.Reply != nil {
		t.Fatalf("waiting for an agent: %+v", said.Delivery)
	}
	clock.advance(time.Minute)
	inbox, err := s.GetInbox(ctx, p.Handle, agentA, 0, "poll")
	if err != nil || len(inbox.Messages) != 1 {
		t.Fatalf("the agent reads it: %v %+v", err, inbox)
	}
	said = todoState(t, s, id).Replies[0]
	if said.Delivery == nil || said.Delivery.Status != gen.Delivered || deref(said.Delivery.Session, "") != agentA || deref(said.Delivery.Via, "") != "poll" || said.Delivery.At == nil {
		t.Fatalf("delivered, to whom and how: %+v", said.Delivery)
	}
	delivered := *said.Delivery.At
	clock.advance(time.Minute)
	if _, err := s.AckInbox(ctx, p.Handle, []string{inbox.Messages[0].Id}, "Ordered the 64 GB machine", agentA); err != nil {
		t.Fatal(err)
	}
	// The agent answers on the todo as well: its words go into no session, and say nothing of that kind.
	td = answerTodo(t, s, id, gen.TodoPatch{Reply: ptr("It comes on Friday")}, asAgentA)
	said = td.Replies[0]
	if said.Delivery == nil || said.Delivery.Status != gen.Acked || deref(said.Delivery.Reply, "") != "Ordered the 64 GB machine" || said.Delivery.At == nil || !said.Delivery.At.After(delivered) {
		t.Errorf("acknowledged, with what the agent did: %+v", said.Delivery)
	}
	if len(td.Replies) != 2 || td.Replies[1].Human || td.Replies[1].Delivery != nil {
		t.Errorf("an agent's words: %+v", td.Replies)
	}
	// And in a list of todos, as in one.
	all, err := s.ListTodos(ctx, p.Handle, "", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, one := range all {
		if one.Id == id && (len(one.Replies) != 2 || one.Replies[0].Delivery == nil || one.Replies[0].Delivery.Status != gen.Acked) {
			t.Errorf("in the list: %+v", one.Replies)
		}
	}
}

// The human asks back on a todo, and the agent rewords it. The todo keeps its code, says that it
// was revised and what it said before, and is the human's to look at again.
func TestATodoThatAnAgentRewordsSaysSo(t *testing.T) {
	s, clock, _, _, todos := waitingShop(t)
	clock.advance(time.Minute)
	id := todos["T2"].Id
	answerTodo(t, s, id, gen.TodoPatch{Reply: ptr("Which size, and from whom?")}, asHuman)
	clock.advance(time.Minute)
	td := answerTodo(t, s, id, gen.TodoPatch{Title: ptr("Order the 64 GB database machine from the usual supplier"), Reply: ptr("It names the size and the supplier now")}, asAgentA)
	if td.Code != "T2" || td.Title != "Order the 64 GB database machine from the usual supplier" || len(td.Replies) != 3 {
		t.Fatalf("reworded under its code: %+v", td)
	}
	revised, said := td.Replies[1], td.Replies[2]
	if revised.Kind != gen.TodoReplyKindRevised || revised.Human || deref(revised.Before, "") != "Order a larger database machine" || revised.Text != "" || revised.By != agentA {
		t.Errorf("the exchange says that it was reworded, and what it said before: %+v", revised)
	}
	if said.Kind != gen.TodoReplyKindReply || said.Text != "It names the size and the supplier now" {
		t.Errorf("and the agent's words about it: %+v", said)
	}
	if last, ok := agentAnswered(td); !ok || last.Id != said.Id {
		t.Errorf("it is the human's to look at again: %v %+v", ok, last)
	}
	// Reworded without a word about it: that alone brings it back to the human who had asked.
	clock.advance(time.Minute)
	answerTodo(t, s, id, gen.TodoPatch{Reply: ptr("From the cheaper one, please")}, asHuman)
	td = answerTodo(t, s, id, gen.TodoPatch{Title: ptr("Order the 64 GB database machine from the cheaper supplier")}, asAgentA)
	if last, ok := agentAnswered(td); !ok || last.Kind != gen.TodoReplyKindRevised || deref(last.Before, "") != "Order the 64 GB database machine from the usual supplier" {
		t.Errorf("reworded without words: %v %+v", ok, last)
	}

	// The same title again, the details, a todo for agents, and the human's own rewording say nothing of the kind.
	before := len(td.Replies)
	td = answerTodo(t, s, id, gen.TodoPatch{Title: ptr("Order the 64 GB database machine from the cheaper supplier"), Notes: ptr(testWhy + "\n\nBy Friday.")}, asAgentA)
	td = answerTodo(t, s, id, gen.TodoPatch{Title: ptr("Order the machine")}, asHuman)
	if len(td.Replies) != before {
		t.Errorf("entries that no rewording by an agent made: %+v", td.Replies[before:])
	}
	mine := answerTodo(t, s, todos["T3"].Id, gen.TodoPatch{Title: ptr("Write the release notes for 2.0")}, asAgentA)
	if len(mine.Replies) != 0 {
		t.Errorf("a todo for agents: %+v", mine.Replies)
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
		gen.TodoSyncEntry{Ref: "key", Title: "Put the key in .env", Owner: ptr("human"), Notes: ptr(testWhy)},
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
		gen.TodoSyncEntry{Ref: "key", Title: "Put the key in .env", Owner: ptr("human"), Notes: ptr(testWhy)},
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
	got = sync(gen.TodoSyncEntry{Ref: "key", Title: "Put the key in .env", Owner: ptr("human"), Notes: ptr(testWhy), Done: ptr(true)})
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

func stopsWaiting(t *testing.T, s *Service) string {
	t.Helper()
	r, err := s.GetRounds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, stop := range r.Stops {
		if stop.Kind == gen.Waiting {
			out = append(out, deref(stop.ItemPath, ""))
		}
	}
	return strings.Join(out, " ")
}

func TestAnAnswerHandsBackEveryModuleThatWaitsOnTheTodo(t *testing.T) {
	for _, in := range []gen.TodoPatch{
		{Done: ptr(true)},
		{Done: ptr(true), Reply: ptr("Go ahead.")},
		{NotNeeded: ptr(true)},
		{NotNeeded: ptr(true), Reply: ptr("We keep the old one")},
	} {
		s, clock, p, _, todos := waitingShop(t)
		noteAs(t, s, p.Handle, "M1", "waiting_decision", "Waits for the certificate (T5)", agentA)
		noteAs(t, s, p.Handle, "M2", "waiting_decision", "Waits for the certificate (T5) only", agentA)
		tickOff(t, s, todos["T1"].Id, true, asHuman)
		clock.advance(time.Minute)
		if got := stopsWaiting(t, s); got != "M1 M2" && got != "M2 M1" {
			t.Fatalf("both wait on T5: %q", got)
		}
		answerTodo(t, s, todos["T5"].Id, in, asHuman)
		if got := stopsWaiting(t, s); got != "" {
			t.Errorf("%+v leaves %s waiting on the human, who answered", in, got)
		}
		// The agent sets one to wait again: that is new.
		clock.advance(time.Minute)
		noteAs(t, s, p.Handle, "M1", "waiting_decision", "Waits for your look at the site", agentA)
		if got := stopsWaiting(t, s); got != "M1" {
			t.Errorf("waits again: %q", got)
		}
	}
}

func TestATodoClosedAsNotNeededIsNotCountedAsOpen(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	weekly := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Look at the backups", Owner: ptr("human"),
		Recurrence: &gen.TodoRecurrence{Every: 1, Unit: gen.Week}}, asAgentA)
	clock.advance(time.Hour)
	answerTodo(t, s, weekly.Id, gen.TodoPatch{NotNeeded: ptr(true)}, asHuman)
	count := func() [2]int {
		t.Helper()
		got, err := s.GetProject(ctx, p.Handle)
		if err != nil {
			t.Fatal(err)
		}
		return [2]int{*got.Project.TodosOpen, *got.Project.TodosHuman}
	}
	if got := count(); got != [2]int{0, 0} {
		t.Errorf("a chore closed for good is counted as open: %v", got)
	}
	answerTodo(t, s, weekly.Id, gen.TodoPatch{Done: ptr(false)}, asHuman)
	clock.advance(time.Second)
	if got := count(); got != [2]int{1, 1} {
		t.Errorf("opened again: %v", got)
	}
}

func TestAClosedTodoThatBecomesAChoreComesBack(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	td := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Look at the backups"}, asAgentA)
	answerTodo(t, s, td.Id, gen.TodoPatch{NotNeeded: ptr(true)}, asAgentA)
	td = answerTodo(t, s, td.Id, gen.TodoPatch{Recurrence: &gen.TodoRecurrence{Every: 1, Unit: gen.Week}}, asAgentA)
	if td.State != gen.TodoStateOpen || td.Resolution != nil {
		t.Fatalf("a chore starts a round now: %+v", td)
	}
	if td = answerTodo(t, s, td.Id, gen.TodoPatch{Done: ptr(true)}, asAgentA); td.State != gen.TodoStateResting || *td.Resolution != gen.TodoResolutionDone {
		t.Errorf("its first round is done and it rests: %+v", td)
	}
	clock.advance(8 * 24 * time.Hour)
	if got, _ := s.ListTodos(ctx, p.Handle, "", ""); got[0].State != gen.TodoStateOpen {
		t.Errorf("a week later it is due again: %+v", got[0])
	}
}

func TestAnAgentCannotUndoTheHumansTickByClosingTheChore(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	weekly := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Look at the backups", Owner: ptr("human"),
		Recurrence: &gen.TodoRecurrence{Every: 1, Unit: gen.Week}}, asAgentA)
	tickOff(t, s, weekly.Id, true, asHuman)
	_, err := s.UpdateTodo(ctx, weekly.Id, gen.TodoPatch{NotNeeded: ptr(true)}, asAgentA)
	if e, ok := err.(*Error); !ok || e.Status != 403 {
		t.Errorf("an agent closed the round the human ticked off: %v", err)
	}
	// A list that says so does not fail as a whole, it only changes nothing here.
	if _, err := s.SyncTodos(ctx, p.Handle, gen.TodoSync{Todos: []gen.TodoSyncEntry{{Ref: weekly.Code, Title: weekly.Title, NotNeeded: ptr(true)}}}, asAgentA); err != nil {
		t.Errorf("the sync: %v", err)
	}
	if got, _ := s.ListTodos(ctx, p.Handle, "", ""); got[0].State != gen.TodoStateResting || *got[0].DoneBy != "human" {
		t.Errorf("the human's round: %+v", got[0])
	}
	if td := answerTodo(t, s, weekly.Id, gen.TodoPatch{NotNeeded: ptr(true)}, asHuman); td.State != gen.TodoStateDone {
		t.Errorf("the human closes it at any time: %+v", td)
	}
}

func TestAReplyIsMeasuredInCharacters(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	td := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Look at the backups"}, asAgentA)
	answerTodo(t, s, td.Id, gen.TodoPatch{Reply: ptr(strings.Repeat("ж", 4000))}, asHuman)
	if _, err := s.UpdateTodo(ctx, td.Id, gen.TodoPatch{Reply: ptr(strings.Repeat("ж", 4001))}, asHuman); err == nil {
		t.Error("4001 characters are too many")
	}
}

func TestTheHistorySaysWhatTheHumanDidWithATodo(t *testing.T) {
	s, _, p, _, todos := waitingShop(t)
	answerTodo(t, s, todos["T5"].Id, gen.TodoPatch{Reply: ptr("Which one?")}, asHuman)
	answerTodo(t, s, todos["T2"].Id, gen.TodoPatch{NotNeeded: ptr(true)}, asHuman)
	hook(t, s, "claude", "UserPromptSubmit", "s1", "/opt/shop", nil, gen.Sync)
	events, err := s.ListEvents(ctx, p.Handle, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, e := range events {
		if e.Type == "message.queued" || e.Type == "message.delivered" {
			seen++
			if strings.Contains(e.Summary, "ticked off") || strings.Contains(e.Summary, "ticked-off") {
				t.Errorf("nothing was ticked off: %s", e.Summary)
			}
		}
	}
	if seen != 4 {
		t.Errorf("%d events about two messages", seen)
	}
}

// oneEntry mirrors a list with one entry, as an agent's sync does, and says how the todo is then.
func oneEntry(t *testing.T, s *Service, handle string, e gen.TodoSyncEntry) gen.Todo {
	t.Helper()
	all, err := s.SyncTodos(ctx, handle, gen.TodoSync{Todos: []gen.TodoSyncEntry{e}}, asAgentA)
	if err != nil {
		t.Fatal(err)
	}
	return all[0]
}

// A round that was ticked off is none of the list's business, also when the list had closed the
// chore for good some time before.
func TestAListDoesNotUndoTheRoundOfAChoreItOnceClosed(t *testing.T) {
	weekly := &gen.TodoRecurrence{Every: 1, Unit: gen.Week}
	for _, owner := range []string{"ai", "human"} {
		for name, who := range map[string]Caller{"the human": asHuman, "an agent": asAgentA} {
			s, clock := newTestService(t)
			p := mustProject(t, s, "/opt/shop")
			line := gen.TodoSyncEntry{Ref: "guide", Title: "Write the guide", Owner: &owner, Notes: ptr(testWhy), Recurrence: weekly}
			closed, emptied := line, line
			closed.Done, closed.NotNeeded = ptr(true), ptr(true)
			emptied.Done = ptr(false)
			oneEntry(t, s, p.Handle, emptied)
			td := oneEntry(t, s, p.Handle, closed)
			answerTodo(t, s, td.Id, gen.TodoPatch{Done: ptr(false)}, asHuman)
			clock.advance(time.Second)
			tickOff(t, s, td.Id, true, who)
			if td = oneEntry(t, s, p.Handle, emptied); td.State != gen.TodoStateResting {
				t.Errorf("for %s: %s ticked the round off, and the list opened it again: %s", owner, name, td.State)
			}
		}
	}
	// One that is still closed is opened again by the list, as before.
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	oneEntry(t, s, p.Handle, gen.TodoSyncEntry{Ref: "guide", Title: "Write the guide", Recurrence: weekly, Done: ptr(true), NotNeeded: ptr(true)})
	if td := oneEntry(t, s, p.Handle, gen.TodoSyncEntry{Ref: "guide", Title: "Write the guide", Recurrence: weekly, Done: ptr(false)}); td.State != gen.TodoStateOpen {
		t.Errorf("the list takes back that it is not needed: %s", td.State)
	}
}

// The same list gives the same result every time, also one that is behind the board.
func TestAListThatIsBehindDoesNotTickOffOnItsSecondTry(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	line := func(done bool, notNeeded *bool) gen.TodoSyncEntry {
		return gen.TodoSyncEntry{Ref: "machine", Title: "Order a machine", Done: &done, NotNeeded: notNeeded}
	}
	td := oneEntry(t, s, p.Handle, line(true, ptr(true)))
	answerTodo(t, s, td.Id, gen.TodoPatch{Done: ptr(false)}, asHuman)
	for i := 1; i <= 3; i++ {
		if td = oneEntry(t, s, p.Handle, line(true, nil)); td.State != gen.TodoStateOpen {
			t.Fatalf("sync %d of the same list ticked off what the human opened again: %+v", i, td)
		}
	}
	// Its box is emptied and crossed again: that is new.
	oneEntry(t, s, p.Handle, line(false, nil))
	if td = oneEntry(t, s, p.Handle, line(true, nil)); td.State != gen.TodoStateDone || *td.Resolution != gen.TodoResolutionDone {
		t.Errorf("done now: %+v", td)
	}
}

// "Not needed" is refused while the round rests that the human ticked off. Once the chore is due
// again it counts: the list still says so.
func TestNotNeededOfAListCountsWhenTheHumansRoundIsOver(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	weekly := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Look at the backups", Owner: ptr("human"),
		Recurrence: &gen.TodoRecurrence{Every: 1, Unit: gen.Week}}, asAgentA)
	tickOff(t, s, weekly.Id, true, asHuman)
	line := gen.TodoSyncEntry{Ref: weekly.Code, Title: weekly.Title, NotNeeded: ptr(true)}
	for range 2 {
		if td := oneEntry(t, s, p.Handle, line); td.State != gen.TodoStateResting {
			t.Fatalf("the human's round: %+v", td)
		}
	}
	clock.advance(8 * 24 * time.Hour)
	if td := oneEntry(t, s, p.Handle, line); td.State != gen.TodoStateDone || *td.Resolution != gen.TodoResolutionNotNeeded {
		t.Errorf("due again, and the list says that nobody needs it: %+v", td)
	}
	// The human wants it after all: the list says nothing new.
	answerTodo(t, s, weekly.Id, gen.TodoPatch{Done: ptr(false)}, asHuman)
	if td := oneEntry(t, s, p.Handle, line); td.State != gen.TodoStateOpen {
		t.Errorf("opened again on the board: %+v", td)
	}
}

// The human opens the round again themselves: what the list had said before is older than that.
func TestNotNeededOfAListDoesNotCountAfterTheHumanOpensTheRoundAgain(t *testing.T) {
	weekly := &gen.TodoRecurrence{Every: 1, Unit: gen.Week}
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	td := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Look at the backups", Owner: ptr("human"), Recurrence: weekly}, asAgentA)
	tickOff(t, s, td.Id, true, asHuman)
	open := gen.TodoSyncEntry{Ref: td.Code, Title: td.Title, Recurrence: weekly, Done: ptr(false)}
	crossed := open
	crossed.Done, crossed.NotNeeded = ptr(true), ptr(true)
	if td = oneEntry(t, s, p.Handle, crossed); td.State != gen.TodoStateResting {
		t.Fatalf("the human's round: %+v", td)
	}
	clock.advance(time.Hour)
	answerTodo(t, s, td.Id, gen.TodoPatch{Done: ptr(false)}, asHuman)
	for i := 1; i <= 3; i++ {
		clock.advance(3 * 24 * time.Hour)
		if td = oneEntry(t, s, p.Handle, crossed); td.State != gen.TodoStateOpen {
			t.Fatalf("sync %d of the same list closed what the human opened again: %+v", i, td)
		}
	}
	// Its box is emptied and crossed again: that is new.
	oneEntry(t, s, p.Handle, open)
	if td = oneEntry(t, s, p.Handle, crossed); td.State != gen.TodoStateDone || *td.Resolution != gen.TodoResolutionNotNeeded {
		t.Errorf("not needed now: %+v", td)
	}
}

// A chore that the human once opened again is closed by a list that says so for the first time.
func TestNotNeededOfAListCountsForAChoreOpenedAgainLongAgo(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	td := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Look at the backups", Owner: ptr("human"),
		Recurrence: &gen.TodoRecurrence{Every: 1, Unit: gen.Week}}, asAgentA)
	oneEntry(t, s, p.Handle, gen.TodoSyncEntry{Ref: td.Code, Title: td.Title, Done: ptr(false)})
	tickOff(t, s, td.Id, true, asHuman)
	answerTodo(t, s, td.Id, gen.TodoPatch{Done: ptr(false)}, asHuman)
	clock.advance(24 * time.Hour)
	td = oneEntry(t, s, p.Handle, gen.TodoSyncEntry{Ref: td.Code, Title: td.Title, Done: ptr(true), NotNeeded: ptr(true)})
	if td.State != gen.TodoStateDone || *td.Resolution != gen.TodoResolutionNotNeeded {
		t.Errorf("the list says it for the first time: %+v", td)
	}
}

// A list may close a todo with not_needed alone, and take that back with done false.
func TestAListTakesBackNotNeededThatItSaidWithoutDone(t *testing.T) {
	for name, every := range map[string]*gen.TodoRecurrence{"once": nil, "every week": {Every: 1, Unit: gen.Week}} {
		s, _ := newTestService(t)
		p := mustProject(t, s, "/opt/shop")
		line := gen.TodoSyncEntry{Ref: "guide", Title: "Write the guide", Recurrence: every, NotNeeded: ptr(true)}
		if td := oneEntry(t, s, p.Handle, line); td.State != gen.TodoStateDone {
			t.Fatalf("%s: closed: %+v", name, td)
		}
		line.NotNeeded, line.Done = nil, ptr(false)
		if td := oneEntry(t, s, p.Handle, line); td.State != gen.TodoStateOpen {
			t.Errorf("%s: the list takes it back: %+v", name, td)
		}
	}
}

// What is written on the todo after the human answered it does not take the answer back.
func TestWordsAfterTheAnswerDoNotBringTheModulesBack(t *testing.T) {
	for _, in := range []gen.TodoPatch{{Done: ptr(true), Reply: ptr("Go ahead.")}, {NotNeeded: ptr(true)}} {
		for name, who := range map[string]Caller{"the agent": asAgentA, "the human": asHuman} {
			s, clock, p, _, todos := waitingShop(t)
			noteAs(t, s, p.Handle, "M1", "waiting_decision", "Waits for the certificate (T5)", agentA)
			noteAs(t, s, p.Handle, "M2", "waiting_decision", "Waits for the certificate (T5) only", agentA)
			tickOff(t, s, todos["T1"].Id, true, asHuman)
			clock.advance(time.Minute)
			answerTodo(t, s, todos["T5"].Id, in, asHuman)
			clock.advance(time.Minute)
			answerTodo(t, s, todos["T5"].Id, gen.TodoPatch{Reply: ptr("Thanks, going on")}, who)
			if got := stopsWaiting(t, s); got != "" {
				t.Errorf("%s wrote after the answer, and %s waits on the human again", name, got)
			}
		}
	}
}
