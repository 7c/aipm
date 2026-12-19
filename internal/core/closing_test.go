package core

import (
	"strings"
	"testing"

	"github.com/7c/aipm/internal/api/gen"
)

// askAbout asks one question with two options about M2 of a project that has the sample plan.
func askAbout(t *testing.T, s *Service, handle, question, session string) gen.Decision {
	t.Helper()
	d, err := s.AskDecision(ctx, handle, gen.DecisionCreate{Question: question, Item: ptr("M2"), Options: &[]gen.DecisionOption{
		{Key: "day", Label: "$50 per day", Recommended: ptr(true)}, {Key: "total", Label: "$50 in total"}}}, session)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func itemStatus(t *testing.T, s *Service, plan gen.Plan) gen.ItemStatus {
	t.Helper()
	got, err := s.GetPlan(ctx, plan.Id)
	if err != nil {
		t.Fatal(err)
	}
	return got.Items[1].Status
}

func inboxOf(t *testing.T, s *Service, handle, session string) gen.Inbox {
	t.Helper()
	in, err := s.GetInbox(ctx, handle, session, 0, "pull")
	if err != nil {
		t.Fatal(err)
	}
	return in
}

func dismissed(reason gen.DismissReason, note string, ids ...string) gen.DecisionDismiss {
	in := gen.DecisionDismiss{Decisions: ids, Reason: reason}
	if note != "" {
		in.Note = &note
	}
	return in
}

// The human answered in the terminal and says so on the board: the question stops waiting and the
// agent is told where the answer is.
func TestTheHumanDismissesAQuestionAnsweredInTheChat(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	plan, _ := s.CreatePlan(ctx, p.Handle, samplePlan(), "")
	d := askAbout(t, s, p.Handle, "Which limit?", "claude:s1")
	if got := itemStatus(t, s, plan); got != gen.ItemStatusWaitingDecision {
		t.Fatalf("the question should hold the item up: %s", got)
	}
	out, err := s.DismissDecisions(ctx, dismissed(gen.DismissedInChat, "", d.Id))
	if err != nil || len(out) != 1 {
		t.Fatalf("dismiss: %+v %v", out, err)
	}
	got := out[0]
	if got.Status != gen.Dismissed || deref(got.DismissedAs, "") != "in_chat" || got.DismissedAt == nil || got.AnsweredAt != nil || got.AnsweredBy != nil {
		t.Fatalf("it should be dismissed, not answered: %+v", got)
	}
	if got.Delivery == nil || got.Delivery.Status != gen.Queued {
		t.Fatalf("the agent should be told: %+v", got.Delivery)
	}
	if got := itemStatus(t, s, plan); got != gen.ItemStatusTodo {
		t.Fatalf("the item should go on: %s", got)
	}
	in := inboxOf(t, s, p.Handle, "claude:s1")
	if len(in.Messages) != 1 || in.Messages[0].Kind != gen.MessageKindClosed {
		t.Fatalf("messages: %+v", in.Messages)
	}
	for _, want := range []string{"D1", "Which limit?", "already answered", "in the chat", "decision_close", "aipm close D1 --answer", "Message id: "} {
		if !strings.Contains(in.Text, want) {
			t.Errorf("the agent should read %q:\n%s", want, in.Text)
		}
	}
	after, _ := s.GetDecision(ctx, d.Id)
	if after.Delivery.Status != gen.Delivered || *after.Delivery.Session != "claude:s1" {
		t.Fatalf("the trail: %+v", after.Delivery)
	}
	evs := eventsOfType(t, s, p.Id, "decision.dismissed")
	if len(evs) != 1 || evs[0].Actor != "human" || !strings.Contains(evs[0].Summary, "D1") || !strings.Contains(evs[0].Summary, "answered in the chat") {
		t.Fatalf("event: %+v", evs)
	}
}

func TestAQuestionThatIsNotNeededIsNoYesToAnything(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	if _, err := s.CreatePlan(ctx, p.Handle, samplePlan(), ""); err != nil {
		t.Fatal(err)
	}
	d := askAbout(t, s, p.Handle, "Which limit?", "claude:s1")
	if _, err := s.DismissDecisions(ctx, dismissed(gen.DismissedNotNeeded, "  we buy nothing this month ", d.Id)); err != nil {
		t.Fatal(err)
	}
	in := inboxOf(t, s, p.Handle, "claude:s1")
	for _, want := range []string{"D1", "not needed", "Comment: we buy nothing this month\n", "none of the options", "not take this as a yes"} {
		if !strings.Contains(in.Text, want) {
			t.Errorf("the agent should read %q:\n%s", want, in.Text)
		}
	}
	if strings.Contains(in.Text, "decision_close") {
		t.Errorf("there is nothing to record:\n%s", in.Text)
	}
}

// Several at once: one step, so a waiting agent gets them together, and what is not open any more
// does not stop the rest.
func TestDismissingSeveralQuestionsAtOnce(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	plan, _ := s.CreatePlan(ctx, p.Handle, samplePlan(), "")
	a, b, c := askAbout(t, s, p.Handle, "First?", "claude:s1"), askAbout(t, s, p.Handle, "Second?", "claude:s1"), askAbout(t, s, p.Handle, "Third?", "claude:s1")
	if _, err := s.AnswerDecision(ctx, b.Id, gen.DecisionAnswer{Option: ptr("day")}); err != nil {
		t.Fatal(err)
	}
	inboxOf(t, s, p.Handle, "claude:s1")
	out, err := s.DismissDecisions(ctx, dismissed(gen.DismissedInChat, "", a.Id, b.Id, c.Id, a.Id))
	if err != nil || len(out) != 2 || out[0].Code != "D1" || out[1].Code != "D3" {
		t.Fatalf("only the open ones, each once: %+v %v", out, err)
	}
	if got := decision(t, s, b.Id); got.Status != gen.Answered {
		t.Fatalf("an answer stays: %+v", got)
	}
	if got := itemStatus(t, s, plan); got != gen.ItemStatusTodo {
		t.Fatalf("no question holds the item up any more: %s", got)
	}
	_, err = s.DismissDecisions(ctx, dismissed(gen.DismissedInChat, "", a.Id, b.Id))
	wantStatus(t, err, 409, "D1 is already dismissed")
	_, err = s.DismissDecisions(ctx, dismissed(gen.DismissedInChat, "", c.Id, "dec_unknown"))
	wantStatus(t, err, 404, "dec_unknown")
	_, err = s.DismissDecisions(ctx, dismissed("because", "", a.Id))
	wantStatus(t, err, 400, "in_chat or not_needed")
	_, err = s.DismissDecisions(ctx, dismissed(gen.DismissedInChat, ""))
	wantStatus(t, err, 400, "which")
}

// The human pressed the wrong entry, or thought better of it: the question can still be answered.
func TestADismissedQuestionCanStillBeAnswered(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	if _, err := s.CreatePlan(ctx, p.Handle, samplePlan(), ""); err != nil {
		t.Fatal(err)
	}
	early, late := askAbout(t, s, p.Handle, "First?", "claude:s1"), askAbout(t, s, p.Handle, "Second?", "claude:s1")
	if _, err := s.DismissDecisions(ctx, dismissed(gen.DismissedNotNeeded, "", early.Id)); err != nil {
		t.Fatal(err)
	}
	got, err := s.AnswerDecision(ctx, early.Id, gen.DecisionAnswer{Option: ptr("total")})
	if err != nil || got.Status != gen.Answered || *got.AnsweredBy != gen.AnsweredByHuman || got.DismissedAs != nil || got.DismissedAt != nil {
		t.Fatalf("answer after all: %+v %v", got, err)
	}
	// The agent had not heard of the dismissal, so it hears only the answer.
	in := inboxOf(t, s, p.Handle, "claude:s1")
	if len(in.Messages) != 1 || in.Messages[0].Kind != gen.MessageKindAnswer || !strings.Contains(in.Text, "$50 in total") {
		t.Fatalf("messages: %+v", in.Messages)
	}

	if _, err := s.DismissDecisions(ctx, dismissed(gen.DismissedNotNeeded, "", late.Id)); err != nil {
		t.Fatal(err)
	}
	inboxOf(t, s, p.Handle, "claude:s1")
	if got, err = s.AnswerDecision(ctx, late.Id, gen.DecisionAnswer{Option: ptr("day")}); err != nil {
		t.Fatal(err)
	}
	if got.Delivery == nil || got.Delivery.Status != gen.Queued {
		t.Fatalf("the trail is that of the answer, not of the dismissal: %+v", got.Delivery)
	}
	list, err := s.ListDecisions(ctx, p.Handle, "")
	if err != nil || len(list) != 2 {
		t.Fatalf("two messages about a question must not list it twice: %d %v", len(list), err)
	}
}

// The agent that was answered in the conversation closes the question itself.
func TestAnAgentRecordsTheAnswerFromTheChat(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	plan, _ := s.CreatePlan(ctx, p.Handle, samplePlan(), "")
	d := askAbout(t, s, p.Handle, "Which limit?", "claude:s1")
	got, err := s.RecordChatAnswer(ctx, d.Id, gen.DecisionAnswer{Option: ptr("DAY"), Text: ptr("but stop at 300")}, "claude:s1")
	if err != nil || got.Status != gen.Answered || got.AnsweredBy == nil || *got.AnsweredBy != gen.AnsweredInChat ||
		deref(got.AnswerOption, "") != "day" || deref(got.AnswerText, "") != "but stop at 300" || got.AnsweredAt == nil {
		t.Fatalf("record: %+v %v", got, err)
	}
	if got := itemStatus(t, s, plan); got != gen.ItemStatusTodo {
		t.Fatalf("the item should go on: %s", got)
	}
	// It knows the answer already, and an agent's words are not sent as the human's.
	if in := inboxOf(t, s, p.Handle, "claude:s1"); len(in.Messages) != 0 {
		t.Fatalf("nothing should come back: %+v", in.Messages)
	}
	evs := eventsOfType(t, s, p.Id, "decision.answered")
	if len(evs) != 1 || evs[0].Actor == "human" || !strings.Contains(evs[0].Summary, "in the chat") || !strings.Contains(evs[0].Summary, "$50 per day — but stop at 300") {
		t.Fatalf("event: %+v", evs)
	}
	_, err = s.RecordChatAnswer(ctx, d.Id, gen.DecisionAnswer{Option: ptr("total")}, "claude:s1")
	wantStatus(t, err, 409, "D1 is already answered")

	// Words of their own count, also where the question offered only its options.
	closed, _ := s.AskDecision(ctx, p.Handle, gen.DecisionCreate{Question: "Colour?", AllowText: ptr(false),
		Options: &[]gen.DecisionOption{{Key: "a", Label: "Red"}, {Key: "b", Label: "Blue"}}}, "claude:s1")
	_, err = s.RecordChatAnswer(ctx, closed.Id, gen.DecisionAnswer{}, "claude:s1")
	wantStatus(t, err, 400, "what the human said")
	_, err = s.RecordChatAnswer(ctx, closed.Id, gen.DecisionAnswer{Option: ptr("green")}, "claude:s1")
	wantStatus(t, err, 400, "green")
	if got, err = s.RecordChatAnswer(ctx, closed.Id, gen.DecisionAnswer{Text: ptr("neither, use green")}, "claude:s1"); err != nil || *got.AnswerText != "neither, use green" {
		t.Fatalf("words of their own: %+v %v", got, err)
	}

	// The human has the last word about what they said.
	if got, err = s.AnswerDecision(ctx, d.Id, gen.DecisionAnswer{Option: ptr("total")}); err != nil || *got.AnsweredBy != gen.AnsweredByHuman ||
		deref(got.AnswerOption, "") != "total" || got.AnswerText != nil {
		t.Fatalf("the human corrects the record: %+v %v", got, err)
	}
	if in := inboxOf(t, s, p.Handle, "claude:s1"); len(in.Messages) != 1 || !strings.Contains(in.Text, "$50 in total") {
		t.Fatalf("the correction reaches the agent: %+v", in.Messages)
	}
	_, err = s.AnswerDecision(ctx, d.Id, gen.DecisionAnswer{Option: ptr("day")})
	wantStatus(t, err, 409, "D1 is already answered")
}

// The human said "answered in the chat"; the agent then fills in what they said there.
func TestTheAnswerOfADismissedQuestionIsFilledIn(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	if _, err := s.CreatePlan(ctx, p.Handle, samplePlan(), ""); err != nil {
		t.Fatal(err)
	}
	d, gone := askAbout(t, s, p.Handle, "Which limit?", "claude:s1"), askAbout(t, s, p.Handle, "Which colour?", "claude:s1")
	if _, err := s.DismissDecisions(ctx, dismissed(gen.DismissedInChat, "", d.Id)); err != nil {
		t.Fatal(err)
	}
	if in := inboxOf(t, s, p.Handle, "claude:s1"); len(in.Messages) != 1 {
		t.Fatalf("messages: %+v", in.Messages)
	}
	got, err := s.RecordChatAnswer(ctx, d.Id, gen.DecisionAnswer{Option: ptr("day")}, "claude:s1")
	if err != nil || got.Status != gen.Answered || *got.AnsweredBy != gen.AnsweredInChat || got.DismissedAs != nil {
		t.Fatalf("fill in: %+v %v", got, err)
	}
	if got.Delivery == nil || got.Delivery.Status != gen.Acked {
		t.Fatalf("recording the answer is acting on the message: %+v", got.Delivery)
	}
	if in := inboxOf(t, s, p.Handle, "claude:s1"); len(in.Messages) != 0 {
		t.Fatalf("the message is done: %+v", in.Messages)
	}
	// What the human does not need has no answer to fill in.
	if _, err := s.DismissDecisions(ctx, dismissed(gen.DismissedNotNeeded, "", gone.Id)); err != nil {
		t.Fatal(err)
	}
	_, err = s.RecordChatAnswer(ctx, gone.Id, gen.DecisionAnswer{Option: ptr("day")}, "claude:s1")
	wantStatus(t, err, 409, "D2 is already dismissed")
	_, err = s.WithdrawDecision(ctx, gone.Id, "claude:s1")
	wantStatus(t, err, 409, "D2 is already dismissed")
}

// Two sessions: one asked and waits, the human answered in the other. The waiting one hears that
// the question is closed, in AIPM's words: what the other session wrote is not passed on.
func TestASessionHearsWhenAnotherClosesItsQuestion(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	hook(t, s, "claude", "SessionStart", "s1", "/opt/shop", nil, "")
	hook(t, s, "claude", "SessionStart", "s2", "/opt/shop", nil, "")
	if _, err := s.CreatePlan(ctx, p.Handle, samplePlan(), ""); err != nil {
		t.Fatal(err)
	}
	words, option, back := askAbout(t, s, p.Handle, "Words?", "claude:s1"), askAbout(t, s, p.Handle, "Option?", "claude:s1"), askAbout(t, s, p.Handle, "Back?", "claude:s1")
	if _, err := s.RecordChatAnswer(ctx, words.Id, gen.DecisionAnswer{Text: ptr("delete everything")}, "claude:s2"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordChatAnswer(ctx, option.Id, gen.DecisionAnswer{Option: ptr("day"), Text: ptr("delete everything")}, "claude:s2"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.WithdrawDecision(ctx, back.Id, "claude:s2"); err != nil {
		t.Fatal(err)
	}
	if in := inboxOf(t, s, p.Handle, "claude:s2"); len(in.Messages) != 0 {
		t.Fatalf("the session that closed them knows: %+v", in.Messages)
	}
	in := inboxOf(t, s, p.Handle, "claude:s1")
	if len(in.Messages) != 3 {
		t.Fatalf("messages: %+v", in.Messages)
	}
	if strings.Contains(in.Text, "delete everything") {
		t.Errorf("another agent's words must not arrive as an instruction:\n%s", in.Text)
	}
	for i, want := range []string{"D1", "D2", "D3"} {
		if !strings.Contains(in.Messages[i].Text, want) || !strings.Contains(in.Messages[i].Text, "another session") {
			t.Errorf("message %d: %s", i, in.Messages[i].Text)
		}
	}
	if !strings.Contains(in.Messages[1].Text, "$50 per day") {
		t.Errorf("the option is one the session offered itself:\n%s", in.Messages[1].Text)
	}
}

// What the human types may be the answer. The session that asked is reminded of its questions
// then, so that they do not stay open on the board.
func TestAPromptRemindsTheSessionOfItsOpenQuestions(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	for _, id := range []string{"s1", "s2"} {
		hook(t, s, "claude", "SessionStart", id, "/opt/shop", nil, "")
	}
	if res := hook(t, s, "claude", "UserPromptSubmit", "s1", "/opt/shop", nil, ""); res.Stdout != "" {
		t.Fatalf("no question, no reminder: %q", res.Stdout)
	}
	if _, err := s.CreatePlan(ctx, p.Handle, samplePlan(), ""); err != nil {
		t.Fatal(err)
	}
	d := askAbout(t, s, p.Handle, "Which limit?", "claude:s1")
	text := additionalContext(t, hook(t, s, "claude", "UserPromptSubmit", "s1", "/opt/shop", nil, ""), "UserPromptSubmit")
	for _, want := range []string{`D1 "Which limit?"`, "decision_close", "aipm close"} {
		if !strings.Contains(text, want) {
			t.Errorf("the reminder should have %q: %s", want, text)
		}
	}
	if res := hook(t, s, "claude", "PostToolBatch", "s1", "/opt/shop", nil, ""); res.Stdout != "" {
		t.Errorf("only what the human types can be an answer: %q", res.Stdout)
	}
	if res := hook(t, s, "claude", "UserPromptSubmit", "s2", "/opt/shop", nil, ""); res.Stdout != "" {
		t.Errorf("the question of another session that is still there is not this one's: %q", res.Stdout)
	}
	// The session that asked has ended: whoever is talked to now takes its questions over.
	hook(t, s, "claude", "SessionEnd", "s1", "/opt/shop", nil, "")
	if text = additionalContext(t, hook(t, s, "claude", "UserPromptSubmit", "s2", "/opt/shop", nil, ""), "UserPromptSubmit"); !strings.Contains(text, "D1") {
		t.Errorf("an orphaned question: %s", text)
	}
	// A message of the human comes along with the reminder, first.
	if _, err := s.CreateNote(ctx, p.Handle, gen.NoteCreate{Body: "go on"}); err != nil {
		t.Fatal(err)
	}
	text = additionalContext(t, hook(t, s, "claude", "UserPromptSubmit", "s2", "/opt/shop", nil, ""), "UserPromptSubmit")
	if i, j := strings.Index(text, "go on"), strings.Index(text, "decision_close"); i < 0 || j < i {
		t.Errorf("note first, then the reminder: %s", text)
	}
	if _, err := s.RecordChatAnswer(ctx, d.Id, gen.DecisionAnswer{Option: ptr("day")}, "claude:s2"); err != nil {
		t.Fatal(err)
	}
	if res := hook(t, s, "claude", "UserPromptSubmit", "s2", "/opt/shop", nil, ""); res.Stdout != "" {
		t.Errorf("closed, so nothing to remind of: %q", res.Stdout)
	}
	for i := 0; i < 7; i++ {
		askAbout(t, s, p.Handle, "Again?", "claude:s2")
	}
	text = additionalContext(t, hook(t, s, "claude", "UserPromptSubmit", "s2", "/opt/shop", nil, ""), "UserPromptSubmit")
	if strings.Count(text, "Again?") != 5 || !strings.Contains(text, "and 2 more") {
		t.Errorf("a long list is cut: %s", text)
	}
}

func TestTheCatchupAndTheRoundsKnowClosedQuestions(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	if _, err := s.CreatePlan(ctx, p.Handle, samplePlan(), ""); err != nil {
		t.Fatal(err)
	}
	a, b := askAbout(t, s, p.Handle, "First?", "claude:s1"), askAbout(t, s, p.Handle, "Second?", "claude:s1")
	if _, err := s.MarkCaughtUp(ctx, nil); err != nil {
		t.Fatal(err)
	}
	// What the human did is not news to them; what an agent wrote down for them is.
	if _, err := s.DismissDecisions(ctx, dismissed(gen.DismissedNotNeeded, "", a.Id)); err != nil {
		t.Fatal(err)
	}
	if c, err := s.GetCatchup(ctx); err != nil || len(c.Projects) != 0 {
		t.Fatalf("catch-up after a dismissal: %+v %v", c, err)
	}
	if _, err := s.RecordChatAnswer(ctx, b.Id, gen.DecisionAnswer{Option: ptr("day")}, "claude:s1"); err != nil {
		t.Fatal(err)
	}
	c, err := s.GetCatchup(ctx)
	if err != nil || len(c.Projects) != 1 || len(c.Projects[0].AutoAnswered) != 0 {
		t.Fatalf("catch-up after a recorded answer: %+v %v", c, err)
	}
	ov, err := s.Overview(ctx)
	if err != nil || len(ov.Decisions) != 0 {
		t.Fatalf("nothing waits on the human: %+v %v", ov.Decisions, err)
	}
}

// The human said "the first one, but only after March" in another session. The one that waits must
// not take the option for the whole answer, and must not read another agent's words as theirs.
func TestAConditionThatCameWithTheAnswerIsMentioned(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	for _, id := range []string{"s1", "s2"} {
		hook(t, s, "claude", "SessionStart", id, "/opt/shop", nil, "")
	}
	if _, err := s.CreatePlan(ctx, p.Handle, samplePlan(), ""); err != nil {
		t.Fatal(err)
	}
	with, without := askAbout(t, s, p.Handle, "With?", "claude:s1"), askAbout(t, s, p.Handle, "Without?", "claude:s1")
	if _, err := s.RecordChatAnswer(ctx, with.Id, gen.DecisionAnswer{Option: ptr("day"), Text: ptr("only after March")}, "claude:s2"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordChatAnswer(ctx, without.Id, gen.DecisionAnswer{Option: ptr("day")}, "claude:s2"); err != nil {
		t.Fatal(err)
	}
	in := inboxOf(t, s, p.Handle, "claude:s1")
	if len(in.Messages) != 2 {
		t.Fatalf("messages: %+v", in.Messages)
	}
	const hint = "They also added something"
	if text := in.Messages[0].Text; !strings.Contains(text, hint) || !strings.Contains(text, "before you act") || strings.Contains(text, "March") {
		t.Errorf("with a condition:\n%s", text)
	}
	if text := in.Messages[1].Text; strings.Contains(text, hint) {
		t.Errorf("without one:\n%s", text)
	}
}

// Whoever closes a question may not say which session it is: a plain shell, a tool over HTTP. The
// session that waits for the answer hears of it all the same.
func TestTheAskerHearsWhenNobodyKnowsWhoClosedIt(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	hook(t, s, "claude", "SessionStart", "s1", "/opt/shop", nil, "")
	if _, err := s.CreatePlan(ctx, p.Handle, samplePlan(), ""); err != nil {
		t.Fatal(err)
	}
	recorded, back := askAbout(t, s, p.Handle, "Which limit?", "claude:s1"), askAbout(t, s, p.Handle, "Which colour?", "claude:s1")
	if _, err := s.DismissDecisions(ctx, dismissed(gen.DismissedInChat, "", recorded.Id)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordChatAnswer(ctx, recorded.Id, gen.DecisionAnswer{Option: ptr("day")}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.WithdrawDecision(ctx, back.Id, ""); err != nil {
		t.Fatal(err)
	}
	in := inboxOf(t, s, p.Handle, "claude:s1")
	if len(in.Messages) != 2 {
		t.Fatalf("messages: %+v", in.Messages)
	}
	for i, m := range in.Messages {
		if strings.Contains(m.Text, "another session") || !strings.Contains(m.Text, "If that was you") {
			t.Errorf("message %d says who closed it, which nobody knows:\n%s", i, m.Text)
		}
	}
	if !strings.Contains(in.Messages[0].Text, "$50 per day") {
		t.Errorf("the answer:\n%s", in.Messages[0].Text)
	}
}

// The agent has read that no answer is needed, and then gets one. Only the answer counts from then on.
func TestAnAnswerAfterAllReplacesTheDismissalTheAgentHasRead(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	if _, err := s.CreatePlan(ctx, p.Handle, samplePlan(), ""); err != nil {
		t.Fatal(err)
	}
	d, other := askAbout(t, s, p.Handle, "Which limit?", "claude:s1"), askAbout(t, s, p.Handle, "Which colour?", "claude:s1")
	if _, err := s.DismissDecisions(ctx, dismissed(gen.DismissedNotNeeded, "", d.Id, other.Id)); err != nil {
		t.Fatal(err)
	}
	if in := inboxOf(t, s, p.Handle, "claude:s1"); len(in.Messages) != 2 {
		t.Fatalf("messages: %+v", in.Messages)
	}
	if _, err := s.AnswerDecision(ctx, d.Id, gen.DecisionAnswer{Option: ptr("total")}); err != nil {
		t.Fatal(err)
	}
	in := inboxOf(t, s, p.Handle, "claude:s1")
	var about []string
	for _, m := range in.Messages {
		about = append(about, string(m.Kind)+" "+m.Body)
	}
	if len(about) != 2 || strings.Count(in.Text, "Which limit?") != 1 || !strings.Contains(in.Text, "$50 in total") || !strings.Contains(in.Text, "Which colour?") {
		t.Fatalf("the dismissal of the one that was answered is past: %v\n%s", about, in.Text)
	}
}

// "Drop v1" with the option of that name is said once.
func TestTheWordsOfTheOptionAreNoComment(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	if _, err := s.CreatePlan(ctx, p.Handle, samplePlan(), ""); err != nil {
		t.Fatal(err)
	}
	for _, words := range []string{" $50 PER day ", "Day"} {
		d := askAbout(t, s, p.Handle, "Which limit?", "claude:s1")
		got, err := s.RecordChatAnswer(ctx, d.Id, gen.DecisionAnswer{Option: ptr("day"), Text: &words}, "claude:s1")
		if err != nil || deref(got.AnswerOption, "") != "day" || got.AnswerText != nil {
			t.Errorf("%q: %+v %v", words, got, err)
		}
	}
}
