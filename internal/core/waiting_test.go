package core

import (
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// An item that waits on the human says what for, and the human answers it where it waits: with a
// reply about it, or by ticking off a todo it waits on. AIPM never changes the status an agent set:
// the agent learns what the human did and moves the item on itself.

func itemIn(items []gen.Item, path string) *gen.Item {
	for i := range items {
		if items[i].Path == path {
			return &items[i]
		}
		if it := itemIn(items[i].Children, path); it != nil {
			return it
		}
	}
	return nil
}

func planItem(t *testing.T, s *Service, planID, path string) gen.Item {
	t.Helper()
	plan, err := s.GetPlan(ctx, planID)
	if err != nil {
		t.Fatal(err)
	}
	it := itemIn(plan.Items, path)
	if it == nil {
		t.Fatalf("no item %s in plan %s", path, plan.Code)
	}
	return *it
}

func codes(todos *[]gen.Todo) string {
	if todos == nil {
		return "none"
	}
	out := []string{}
	for _, td := range *todos {
		out = append(out, td.Code)
	}
	return "[" + strings.Join(out, " ") + "]"
}

func noteAs(t *testing.T, s *Service, project, item, st, note, session string) {
	t.Helper()
	in := gen.ProgressReport{Item: item, Note: &note}
	if st != "" {
		in.Status = status(st)
	}
	if _, err := s.ReportProgress(ctx, project, in, session); err != nil {
		t.Fatal(err)
	}
}

func tickOff(t *testing.T, s *Service, id string, done bool, who Caller) {
	t.Helper()
	if _, err := s.UpdateTodo(ctx, id, gen.TodoPatch{Done: &done}, who); err != nil {
		t.Fatal(err)
	}
}

func messagesOf(t *testing.T, s *Service, project string, kind gen.MessageKind) []gen.Message {
	t.Helper()
	all, err := s.ListMessages(ctx, project)
	if err != nil {
		t.Fatal(err)
	}
	out := []gen.Message{}
	for _, m := range all {
		if m.Kind == kind {
			out = append(out, m)
		}
	}
	return out
}

// waitingShop is a project whose agent set Refund flow (M2) to wait on the human. Its todos:
// T1 for the human, added for M2; T2 for the human, named in M2's note; T3 for the agent and T4,
// ticked off, both named too; T5 for the human and about nothing.
func waitingShop(t *testing.T) (*Service, *fakeClock, gen.Project, gen.Plan, map[string]gen.Todo) {
	t.Helper()
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	plan, err := s.CreatePlan(ctx, p.Handle, samplePlan(), agentA)
	if err != nil {
		t.Fatal(err)
	}
	todos := map[string]gen.Todo{}
	for _, in := range []gen.TodoCreate{
		{Title: "Choose the day of the launch", Owner: ptr("human"), Item: ptr("M2")},
		{Title: "Order a larger database machine", Owner: ptr("human")},
		{Title: "Write the release notes", Owner: ptr("ai")},
		{Title: "Look at the staging site", Owner: ptr("human")},
		{Title: "Renew the certificate", Owner: ptr("human")},
	} {
		td := addTodo(t, s, p.Handle, in, asAgentA)
		todos[td.Code] = td
	}
	tickOff(t, s, todos["T4"].Id, true, asHuman)
	clock.advance(time.Minute)
	noteAs(t, s, p.Handle, "M2", "waiting_decision", "Your call on the machine (T2); T3, T4 and T12 are on the way", agentA)
	return s, clock, p, plan, todos
}

func TestAnItemWaitingOnTheHumanSaysWhatFor(t *testing.T) {
	s, _, p, plan, _ := waitingShop(t)
	// Only codes of the project count, as whole words: T20 is not T2.
	noteAs(t, s, p.Handle, "M1/P1", "in_progress", "T2 is not needed for this", agentA)
	noteAs(t, s, p.Handle, "M1/P2", "blocked", "Waits for T20 and PT5", agentA)

	if got := codes(planItem(t, s, plan.Id, "M2").TodosForYou); got != "[T1 T2]" {
		t.Errorf("M2 waits on the human for %s, want [T1 T2]: the one added for it and the one its note names, both open and theirs", got)
	}
	if got := codes(planItem(t, s, plan.Id, "M1/P2").TodosForYou); got != "[]" {
		t.Errorf("a blocked item names no todo of the project: %s", got)
	}
	if got := codes(planItem(t, s, plan.Id, "M1/P1").TodosForYou); got != "none" {
		t.Errorf("an item at work waits on nobody: %s", got)
	}
	if it := planItem(t, s, plan.Id, "M2"); it.RepliedAt != nil {
		t.Errorf("nobody replied yet: %v", it.RepliedAt)
	}
	// The project page shows the same plans.
	detail, err := s.GetProject(ctx, p.Handle)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Plans) != 1 || codes(itemIn(detail.Plans[0].Items, "M2").TodosForYou) != "[T1 T2]" {
		t.Errorf("the project page does not say what M2 waits on")
	}
	// What an agent gets back when it reports on the item says so too.
	it, err := s.ReportProgress(ctx, p.Handle, gen.ProgressReport{Item: "M2", Note: ptr("Still your call (T2)")}, agentA)
	if err != nil || codes(it.TodosForYou) != "[T1 T2]" {
		t.Errorf("the agent's report: %s %v", codes(it.TodosForYou), err)
	}
}

func TestTheHumanRepliesToAnItemThatWaits(t *testing.T) {
	s, clock, p, plan, _ := waitingShop(t)
	// A note from before the item began waiting is no reply to that.
	if _, err := s.CreateNote(ctx, p.Handle, gen.NoteCreate{Body: "Mind the old schema", Item: ptr("M1")}); err != nil {
		t.Fatal(err)
	}
	clock.advance(time.Minute)
	noteAs(t, s, p.Handle, "M1", "waiting_decision", "Which schema?", agentA)
	if it := planItem(t, s, plan.Id, "M1"); it.RepliedAt != nil {
		t.Errorf("M1 began waiting after the note: %v", it.RepliedAt)
	}

	clock.advance(time.Minute)
	msg, err := s.CreateNote(ctx, p.Handle, gen.NoteCreate{Body: "Tuesday works", Item: ptr("M2"), Plan: ptr(plan.Code)})
	if err != nil {
		t.Fatal(err)
	}
	if msg.ItemPath == nil || *msg.ItemPath != "M2" || !strings.Contains(msg.Text, `about Refund flow (M2):`) || !strings.Contains(msg.Text, "Tuesday works") {
		t.Errorf("the agent is told what the reply is about: %+v", msg)
	}
	it := planItem(t, s, plan.Id, "M2")
	if it.RepliedAt == nil || !it.RepliedAt.Equal(msg.CreatedAt) {
		t.Errorf("replied at %v, want %v", it.RepliedAt, msg.CreatedAt)
	}
	if it.Status != gen.ItemStatusWaitingDecision {
		t.Errorf("only the agent moves the item on: %s", it.Status)
	}
}

func TestTickingOffWhatAnItemWaitsOnTellsTheAgent(t *testing.T) {
	s, clock, p, plan, todos := waitingShop(t)
	clock.advance(time.Minute)
	tickOff(t, s, todos["T1"].Id, true, asHuman)

	told := messagesOf(t, s, p.Handle, gen.MessageKindTodo)
	if len(told) != 1 {
		t.Fatalf("the agent is told once: %+v", told)
	}
	m := told[0]
	// The title is the todo's, maybe an agent's words: it is quoted, as something to read, not to do.
	for _, want := range []string{`The human ticked off their todo "Choose the day of the launch" (T1)`, "Refund flow (M2) waits on it", "todo_sync", "aipm ack " + m.Id} {
		if !strings.Contains(m.Text, want) {
			t.Errorf("the agent's message should say %q:\n%s", want, m.Text)
		}
	}
	if m.ItemPath == nil || *m.ItemPath != "M2" || m.Body != "Ticked off: Choose the day of the launch (T1)" {
		t.Errorf("the message: %+v", m)
	}
	it := planItem(t, s, plan.Id, "M2")
	if it.Status != gen.ItemStatusWaitingDecision || codes(it.TodosForYou) != "[T2]" || it.RepliedAt == nil || !it.RepliedAt.Equal(m.CreatedAt) {
		t.Errorf("the item still waits, now for T2 only, and counts the tick as an answer: %s %s %v", it.Status, codes(it.TodosForYou), it.RepliedAt)
	}
	in, err := s.GetInbox(ctx, p.Handle, agentA, 0, "pull")
	if err != nil || len(in.Messages) != 1 || in.Messages[0].Id != m.Id {
		t.Errorf("the agent's inbox: %+v %v", in.Messages, err)
	}

	// A todo the note names counts the same. Taking a tick back, a todo of nobody's waiting item and
	// one for the agent tell nobody anything.
	tickOff(t, s, todos["T2"].Id, true, asHuman)
	tickOff(t, s, todos["T1"].Id, false, asHuman)
	tickOff(t, s, todos["T5"].Id, true, asHuman)
	tickOff(t, s, todos["T3"].Id, true, asAgentA)
	tickOff(t, s, todos["T3"].Id, false, asAgentA)
	tickOff(t, s, todos["T3"].Id, true, asHuman)
	if told := messagesOf(t, s, p.Handle, gen.MessageKindTodo); len(told) != 2 || !strings.Contains(told[0].Text, "(T2)") {
		t.Errorf("only T1 and T2 were waited on: %d messages", len(told))
	}
	// Nor does a tick when the item no longer waits.
	tickOff(t, s, todos["T1"].Id, false, asHuman)
	noteAs(t, s, p.Handle, "M2", "in_progress", "Going on", agentA)
	tickOff(t, s, todos["T1"].Id, true, asHuman)
	if told := messagesOf(t, s, p.Handle, gen.MessageKindTodo); len(told) != 2 {
		t.Errorf("M2 is at work again: %d messages", len(told))
	}
	// What the human did with a todo is not offered again as something they said before.
	off, err := s.GetSendoff(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, said := range off.SaidBefore {
		if strings.Contains(said.Body, "Ticked off") {
			t.Errorf("a tick is no instruction: %+v", said)
		}
	}
}

func TestHomeAndRoundsListWhatWaitsOnTheHuman(t *testing.T) {
	s, clock, p, plan, todos := waitingShop(t)
	ask := func(item string) gen.Decision {
		d, err := s.AskDecision(ctx, p.Handle, gen.DecisionCreate{Question: "Which schema?", Item: ptr(item),
			Options: &[]gen.DecisionOption{{Key: "a", Label: "A"}, {Key: "b", Label: "B"}}}, agentA)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	waiting := func() []gen.RoundStop {
		t.Helper()
		o, err := s.Overview(ctx)
		if err != nil {
			t.Fatal(err)
		}
		r, err := s.GetRounds(ctx)
		if err != nil {
			t.Fatal(err)
		}
		inRounds := []gen.RoundStop{}
		for _, st := range r.Stops {
			if st.Kind == gen.Waiting {
				inRounds = append(inRounds, st)
			}
		}
		if len(inRounds) != len(o.Waiting) {
			t.Fatalf("home lists %d, the rounds %d", len(o.Waiting), len(inRounds))
		}
		return o.Waiting
	}
	// A question about an item is answered as a question; it is not listed twice.
	ask("M1/P1")
	clock.advance(time.Hour)

	got := waiting()
	if len(got) != 1 {
		t.Fatalf("one item waits without a question: %+v", got)
	}
	st := got[0]
	m2 := planItem(t, s, plan.Id, "M2")
	if st.Id != "waiting:"+m2.Id || st.Title != "Refund flow" || deref(st.ItemPath, "") != "M2" || deref(st.ItemRef, "") != "M2" ||
		deref(st.PlanCode, "") != plan.Code || codes(st.Todos) != "[T1 T2]" || deref(st.Detail, "") != "Your call on the machine (T2); T3, T4 and T12 are on the way" ||
		st.Url != "/p/"+p.Handle+"?plan="+plan.Code+"&item=M2" || st.WaitingSeconds < 3600 || st.ProjectHandle != p.Handle {
		t.Errorf("the stop: %+v", st)
	}
	r, _ := s.GetRounds(ctx)
	if names := stopNames(r); len(names) != 2 || names[0] != "question shop: Which schema?" || names[1] != "waiting shop: Refund flow" || deref(r.Stops[1].PlanTitle, "") != "Stripe migration" {
		t.Errorf("questions first, then what waits without one: %v", names)
	}

	// Replying hands it to the agent, as long as no todo of the human is left open.
	if _, err := s.CreateNote(ctx, p.Handle, gen.NoteCreate{Body: "Tuesday works", Item: ptr("M2")}); err != nil {
		t.Fatal(err)
	}
	if len(waiting()) != 1 {
		t.Errorf("T1 and T2 are still for the human")
	}
	tickOff(t, s, todos["T1"].Id, true, asHuman)
	tickOff(t, s, todos["T2"].Id, true, asHuman)
	if got := waiting(); len(got) != 0 {
		t.Errorf("the human did all they could: %+v", got)
	}
	// Until the agent writes to the item again.
	clock.advance(time.Minute)
	noteAs(t, s, p.Handle, "M2", "", "Tuesday is too early, what about Thursday?", agentA)
	if got := waiting(); len(got) != 1 || deref(got[0].Detail, "") != "Tuesday is too early, what about Thursday?" {
		t.Errorf("the agent's new words put it back: %+v", got)
	}
	// A question about it takes its place; an archived project lists nothing.
	ask("M2")
	if got := waiting(); len(got) != 0 {
		t.Errorf("the question is the stop now: %+v", got)
	}
	noteAs(t, s, p.Handle, "M1", "waiting_decision", "Look at the staging site", agentA)
	if len(waiting()) != 1 {
		t.Fatalf("M1 waits")
	}
	if _, err := s.PatchProject(ctx, p.Handle, gen.ProjectPatch{Archived: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	if got := waiting(); len(got) != 0 {
		t.Errorf("an archived project: %+v", got)
	}
}

func TestAnAgentThatWaitsOnTheHumanIsNotAlsoListedAsStopped(t *testing.T) {
	s, _, p, _, _ := waitingShop(t)
	hookIn(t, s, "s1", "SessionStart", "/opt/shop", nil)
	hookIn(t, s, "s1", "Stop", "/opt/shop", nil)
	r, err := s.GetRounds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if names := stopNames(r); len(names) != 1 || names[0] != "waiting shop: Refund flow" {
		t.Errorf("it stopped because it waits on the human: %v (%s)", names, p.Handle)
	}
}

func TestAReplyFindsItsItemInItsOwnPlan(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	first, err := s.CreatePlan(ctx, p.Handle, samplePlan(), agentA)
	if err != nil {
		t.Fatal(err)
	}
	second := gen.PlanCreate{Title: "Second plan", Items: &[]gen.ItemInput{{Ref: "M2", Title: "Invoices"}}}
	if _, err := s.CreatePlan(ctx, p.Handle, second, agentA); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		plan *string
		want string
	}{{nil, "Invoices"}, {ptr(first.Code), "Refund flow"}, {ptr(first.Id), "Refund flow"}} {
		msg, err := s.CreateNote(ctx, p.Handle, gen.NoteCreate{Body: "Go on", Item: ptr("M2"), Plan: c.plan})
		if err != nil || deref(msg.ItemTitle, "") != c.want {
			t.Errorf("a note about M2 in plan %v is about %v, want %s (%v)", deref(c.plan, "the current one"), deref(msg.ItemTitle, ""), c.want, err)
		}
		q, err := s.AddToQueue(ctx, p.Handle, gen.QueueAdd{Body: "Later", Item: ptr("M2"), Plan: c.plan})
		if err != nil || deref(q.Entries[len(q.Entries)-1].ItemTitle, "") != c.want {
			t.Errorf("an entry about M2 in plan %v: %+v %v", deref(c.plan, "the current one"), q.Entries, err)
		}
	}
	if _, err := s.CreateNote(ctx, p.Handle, gen.NoteCreate{Body: "Go on", Item: ptr("M2"), Plan: ptr("PL9")}); err == nil {
		t.Errorf("a plan that is not there")
	}
}

// waitingNow lists what Home shows as waiting on the human.
func waitingNow(t *testing.T, s *Service) []string {
	t.Helper()
	o, err := s.Overview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, st := range o.Waiting {
		out = append(out, deref(st.ItemPath, "")+" "+codes(st.Todos))
	}
	return out
}

func TestWhatWaitsInAPlanThatEndedWaitsOnNobody(t *testing.T) {
	for _, end := range []gen.PlanStatus{gen.Abandoned, gen.Done, gen.Paused} {
		s, _, p, plan, todos := waitingShop(t)
		if got := waitingNow(t, s); len(got) != 1 {
			t.Fatalf("M2 waits: %v", got)
		}
		if _, err := s.PatchPlan(ctx, plan.Id, gen.PlanPatch{Status: &end}, asAgentA); err != nil {
			t.Fatal(err)
		}
		if got := waitingNow(t, s); len(got) != 0 {
			t.Errorf("a plan that is %s keeps nobody waiting: %v", end, got)
		}
		tickOff(t, s, todos["T1"].Id, true, asHuman)
		if told := messagesOf(t, s, p.Handle, gen.MessageKindTodo); len(told) != 0 {
			t.Errorf("nobody works on a plan that is %s: %+v", end, told)
		}
	}
}

func TestAnInstructionLinedUpBeforeTheWaitIsNoReplyToIt(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	plan, err := s.CreatePlan(ctx, p.Handle, samplePlan(), agentA)
	if err != nil {
		t.Fatal(err)
	}
	// Lined up while the agent works on M2; it goes out when the agent ends its turn, after
	// the agent set M2 to wait.
	if _, err := s.AddToQueue(ctx, p.Handle, gen.QueueAdd{Body: "Also update the README", Item: ptr("M2")}); err != nil {
		t.Fatal(err)
	}
	clock.advance(time.Minute)
	hookIn(t, s, "s1", "SessionStart", "/opt/shop", nil)
	noteAs(t, s, p.Handle, "M2", "waiting_decision", "Which day?", "claude:s1")
	clock.advance(time.Minute)
	hookIn(t, s, "s1", "Stop", "/opt/shop", nil)
	if sent := messagesOf(t, s, p.Handle, gen.MessageKindNote); len(sent) != 1 || deref(sent[0].ItemPath, "") != "M2" {
		t.Fatalf("the entry went out: %+v", sent)
	}
	if it := planItem(t, s, plan.Id, "M2"); it.RepliedAt != nil {
		t.Errorf("written before M2 began waiting, it answers nothing: %v", it.RepliedAt)
	}
	if got := waitingNow(t, s); len(got) != 1 {
		t.Errorf("M2 still waits on the human: %v", got)
	}
	// One lined up after the wait began is a reply when it goes out.
	if _, err := s.AddToQueue(ctx, p.Handle, gen.QueueAdd{Body: "Thursday", Item: ptr("M2")}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetInbox(ctx, p.Handle, "claude:s1", 0, "pull"); err != nil {
		t.Fatal(err)
	}
	clock.advance(time.Minute)
	hookIn(t, s, "s1", "Stop", "/opt/shop", nil)
	if it := planItem(t, s, plan.Id, "M2"); it.RepliedAt == nil {
		t.Errorf("lined up after the wait began, it answers it")
	}
	if got := waitingNow(t, s); len(got) != 0 {
		t.Errorf("answered: %v", got)
	}
}

func TestAQuestionAboutAnItemDoesNotHideATodoItWaitsOn(t *testing.T) {
	s, _, p, _, _ := waitingShop(t)
	if _, err := s.AskDecision(ctx, p.Handle, gen.DecisionCreate{Question: "Which machine?", Item: ptr("M2"),
		Options: &[]gen.DecisionOption{{Key: "a", Label: "A"}, {Key: "b", Label: "B"}}}, agentA); err != nil {
		t.Fatal(err)
	}
	if got := waitingNow(t, s); len(got) != 1 || got[0] != "M2 [T1 T2]" {
		t.Errorf("the question has its card; the todos are listed too: %v", got)
	}
}
