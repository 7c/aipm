package core

import (
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

func roundDecisions(t *testing.T, s *Service) string {
	t.Helper()
	r, err := s.GetRounds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	codes := []string{}
	for _, stop := range r.Stops {
		if stop.Decision != nil {
			codes = append(codes, stop.Decision.Code)
		}
	}
	return strings.Join(codes, " ")
}

// The human sends a question back with a question of their own, and the agent comes back with
// a revised version. It is the same question under the same code, and says which version it is.
func TestAQuestionIsRevisedUnderItsCode(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	d := askWith(t, s, p.Handle, askSpec{question: "Keep v1 webhooks?", blocking: true, recommended: []string{"drop"}})
	if d.Version != 1 || d.Revision != nil || d.WhatChanged != nil || len(d.Earlier) != 0 {
		t.Fatalf("a question as it was first asked: %+v", d)
	}
	clock.advance(time.Minute)

	asked, err := s.AskRevision(ctx, d.Id, gen.DecisionRevisionAsk{Text: "  How many partners still use v1?  "})
	if err != nil {
		t.Fatal(err)
	}
	if asked.Status != gen.Open || asked.Version != 1 || asked.Revision == nil || asked.Revision.Text != "How many partners still use v1?" ||
		asked.Revision.AnsweredIn != nil || asked.Revision.Delivery == nil || asked.Revision.Delivery.Status != gen.Queued {
		t.Fatalf("a revision is asked for, and the question stays open: %+v %+v", asked, asked.Revision)
	}
	told := messagesOf(t, s, p.Handle, gen.MessageKindRevision)
	if len(told) != 1 || told[0].Body != "How many partners still use v1?" || deref(told[0].DecisionCode, "") != "D1" {
		t.Fatalf("the agent is told: %+v", told)
	}
	mustSay(t, told[0].Text, `asks you to revise your question D1`, `"Keep v1 webhooks?"`, "How many partners still use v1?",
		"decision_ask with revise set to D1", "what_changed", "Do not withdraw it and ask a new one")
	if got := roundDecisions(t, s); got != "" {
		t.Errorf("it waits on the agent now, and the rounds still ask the human: %s", got)
	}
	if proj := mustProject(t, s, "/opt/shop"); proj.OpenDecisions != 0 {
		t.Errorf("it counts as waiting on the human: %d", proj.OpenDecisions)
	}
	if o, err := s.Overview(ctx); err != nil || len(o.Decisions) != 0 {
		t.Errorf("Home has it among what needs the human: %v %+v", err, o.Decisions)
	}
	if detail, err := s.GetProject(ctx, p.Handle); err != nil || len(detail.Decisions) != 1 || detail.Decisions[0].Revision == nil {
		t.Errorf("the project still shows it, with what was asked: %v %+v", err, detail.Decisions)
	}

	// The agent comes back. Options that it leaves out stay; what it gives replaces what was there.
	clock.advance(time.Minute)
	options := []gen.DecisionOption{{Key: "keep", Label: "Keep v1 for the two partners"}, {Key: "drop", Label: "Drop v1 in March", Recommended: ptr(true)}}
	revised, err := s.ReviseDecision(ctx, d.Id, gen.DecisionRevise{Context: ptr("Two partners still use v1, both asked for time until March."),
		Options: &options, WhatChanged: "  Two partners still use it; the options say what happens to them.  "}, agentA)
	if err != nil {
		t.Fatal(err)
	}
	if revised.Id != d.Id || revised.Code != "D1" || revised.Version != 2 || revised.Question != "Keep v1 webhooks?" ||
		revised.Context != "Two partners still use v1, both asked for time until March." || revised.Options[1].Label != "Drop v1 in March" ||
		deref(revised.WhatChanged, "") != "Two partners still use it; the options say what happens to them." || revised.RevisedAt == nil {
		t.Fatalf("the second version: %+v", revised)
	}
	if revised.Revision == nil || deref(revised.Revision.AnsweredIn, 0) != 2 || revised.Revision.Text != "How many partners still use v1?" {
		t.Errorf("it answers what the human asked: %+v", revised.Revision)
	}
	if len(revised.Earlier) != 1 || revised.Earlier[0].Version != 1 || revised.Earlier[0].Options[1].Label != "Drop v1" || revised.Earlier[0].Context != "" ||
		!revised.Earlier[0].At.Equal(d.CreatedAt) {
		t.Errorf("the version before stays readable: %+v", revised.Earlier)
	}
	if got := roundDecisions(t, s); got != "D1" {
		t.Errorf("it waits on the human again: %q", got)
	}
	if proj := mustProject(t, s, "/opt/shop"); proj.OpenDecisions != 1 {
		t.Errorf("and counts as that: %d", proj.OpenDecisions)
	}
	if o, err := s.Overview(ctx); err != nil || len(o.Decisions) != 1 || o.Decisions[0].Version != 2 {
		t.Errorf("Home has the second version: %v %+v", err, o.Decisions)
	}
	if got := eventTypes(t, s, p.Handle); !strings.Contains(got, "decision.revised") || !strings.Contains(got, "decision.revision_asked") {
		t.Errorf("the history: %s", got)
	}

	// An answer is to the version that was read.
	if _, err := s.AnswerDecision(ctx, d.Id, gen.DecisionAnswer{Option: ptr("drop"), Version: ptr(1)}); err == nil || !strings.Contains(err.Error(), "was revised") {
		t.Errorf("an answer to the first version is taken for the second: %v", err)
	}
	ans, err := s.AnswerDecision(ctx, d.Id, gen.DecisionAnswer{Option: ptr("drop"), Version: ptr(2)})
	if err != nil || ans.Status != gen.Answered || ans.Version != 2 {
		t.Fatalf("answered: %v %+v", err, ans)
	}
	answers := messagesOf(t, s, p.Handle, gen.MessageKindAnswer)
	if len(answers) != 1 {
		t.Fatalf("the answer goes out: %+v", answers)
	}
	mustSay(t, answers[0].Text, "Drop v1 in March")
	if _, err := s.ReviseDecision(ctx, d.Id, gen.DecisionRevise{Question: ptr("Keep v1?"), WhatChanged: "shorter"}, agentA); err == nil || !strings.Contains(err.Error(), "answered") {
		t.Errorf("an answered question is revised: %v", err)
	}
	if _, err := s.AskRevision(ctx, d.Id, gen.DecisionRevisionAsk{Text: "And v2?"}); err == nil {
		t.Error("a revision is asked for of an answered question")
	}
}

// What a revision has to be, and what happens around it.
func TestWhatARevisionMustBe(t *testing.T) {
	s, clock := newTestService(t)
	p := standingProject(t, s, "/opt/shop", ptr(10))
	d := askWith(t, s, p.Handle, askSpec{question: "Keep v1 webhooks?", blocking: false, recommended: []string{"drop"}})

	if _, err := s.AskRevision(ctx, d.Id, gen.DecisionRevisionAsk{Text: "   "}); err == nil || !strings.Contains(err.Error(), "needs words") {
		t.Errorf("a request without words: %v", err)
	}
	if _, err := s.ReviseDecision(ctx, d.Id, gen.DecisionRevise{Question: ptr("Keep v1?")}, agentA); err == nil || !strings.Contains(err.Error(), "what changed") {
		t.Errorf("a revision that does not say what changed: %v", err)
	}
	if _, err := s.ReviseDecision(ctx, d.Id, gen.DecisionRevise{Question: ptr("  "), WhatChanged: "nothing"}, agentA); err == nil {
		t.Error("a revision to an empty question")
	}
	same := []gen.DecisionOption{{Key: "a", Label: "One"}, {Key: "A", Label: "Other"}}
	if _, err := s.ReviseDecision(ctx, d.Id, gen.DecisionRevise{Options: &same, WhatChanged: "new options"}, agentA); err == nil || !strings.Contains(err.Error(), "used twice") {
		t.Errorf("options are checked as when it is asked: %v", err)
	}
	if got := decision(t, s, d.Id); got.Version != 1 || len(got.Earlier) != 0 {
		t.Fatalf("nothing of that changed it: %+v", got)
	}

	// While a revision is asked for, no standing answer is given: the human did not like the question as it was.
	if _, err := s.AskRevision(ctx, d.Id, gen.DecisionRevisionAsk{Text: "Who uses v1?"}); err != nil {
		t.Fatal(err)
	}
	clock.advance(time.Hour)
	if _, err := s.ApplyStandingAnswers(ctx); err != nil {
		t.Fatal(err)
	}
	if got := decision(t, s, d.Id); got.Status != gen.Open || got.AutoAnswerAt != nil {
		t.Fatalf("a question that waits for its revision got a standing answer: %+v", got)
	}
	// Asked again before the agent came back: the words are replaced, and what had not gone out is not sent.
	again, err := s.AskRevision(ctx, d.Id, gen.DecisionRevisionAsk{Text: "Who uses v1, and since when?"})
	if err != nil || again.Revision.Text != "Who uses v1, and since when?" {
		t.Fatalf("asked again: %v %+v", err, again.Revision)
	}
	if told := messagesOf(t, s, p.Handle, gen.MessageKindRevision); len(told) != 1 || told[0].Body != "Who uses v1, and since when?" {
		t.Errorf("one message with the words that hold: %+v", told)
	}
	// The human may answer all the same. The request is over with that.
	if ans, err := s.AnswerDecision(ctx, d.Id, gen.DecisionAnswer{Option: ptr("keep")}); err != nil || ans.Status != gen.Answered {
		t.Fatalf("answered while a revision was asked for: %v %+v", err, ans)
	}
	if told := messagesOf(t, s, p.Handle, gen.MessageKindRevision); len(told) != 0 {
		t.Errorf("the request still goes out after the answer: %+v", told)
	}

	// An agent revises on its own account too, and the time of a standing answer starts anew.
	own := askWith(t, s, p.Handle, askSpec{question: "Which region?", blocking: false, recommended: []string{"drop"}})
	clock.advance(8 * time.Minute)
	revised, err := s.ReviseDecision(ctx, own.Id, gen.DecisionRevise{Question: ptr("Which region for the new machine?"), WhatChanged: "It says what the region is for."}, agentA)
	if err != nil || revised.Version != 2 || revised.Revision != nil || revised.AutoAnswerAt == nil || !revised.AutoAnswerAt.After(clock.now().Add(9*time.Minute)) {
		t.Fatalf("revised unasked, with ten minutes from now: %v %+v", err, revised)
	}
	third, err := s.ReviseDecision(ctx, own.Id, gen.DecisionRevise{Context: ptr("Frankfurt or Paris."), WhatChanged: "The two regions are named."}, agentA)
	if err != nil || third.Version != 3 || len(third.Earlier) != 2 || third.Earlier[1].Question != "Which region for the new machine?" ||
		deref(third.Earlier[1].WhatChanged, "") != "It says what the region is for." || third.Earlier[0].WhatChanged != nil {
		t.Fatalf("a third version, with both before it: %v %+v", err, third.Earlier)
	}
}
