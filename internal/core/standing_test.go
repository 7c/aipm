package core

import (
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// standingProject is a project with a plan and, when after is not nil, a standing answer.
func standingProject(t *testing.T, s *Service, dir string, after *int) gen.Project {
	t.Helper()
	p := mustProject(t, s, dir)
	if _, err := s.CreatePlan(ctx, p.Handle, samplePlan(), "claude:s1"); err != nil {
		t.Fatal(err)
	}
	if after != nil {
		if _, err := s.PatchProject(ctx, p.Handle, gen.ProjectPatch{StandingAnswer: &gen.StandingAnswerPatch{Enabled: true, AfterMinutes: after}}); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

type askSpec struct {
	question    string
	blocking    bool
	recommended []string // keys of the recommended options
}

func askWith(t *testing.T, s *Service, handle string, a askSpec) gen.Decision {
	t.Helper()
	options := []gen.DecisionOption{{Key: "keep", Label: "Keep v1"}, {Key: "drop", Label: "Drop v1"}}
	for i := range options {
		for _, k := range a.recommended {
			if options[i].Key == k {
				options[i].Recommended = ptr(true)
			}
		}
	}
	d, err := s.AskDecision(ctx, handle, gen.DecisionCreate{Question: a.question, Blocking: ptr(a.blocking), Options: &options}, "claude:s1")
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func decision(t *testing.T, s *Service, id string) gen.Decision {
	t.Helper()
	d, err := s.GetDecision(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestAStandingAnswerTakesTheRecommendationOnceTheTimeIsUp(t *testing.T) {
	s, clock := newTestService(t)
	p := standingProject(t, s, "/opt/shop", ptr(10))
	asked := askWith(t, s, p.Handle, askSpec{question: "Keep the v1 webhooks?", recommended: []string{"drop"}})
	if asked.AutoAnswerAt == nil || !asked.AutoAnswerAt.Equal(asked.CreatedAt.Add(10*time.Minute)) {
		t.Fatalf("an open question says when the standing answer takes it: %v (asked %v)", asked.AutoAnswerAt, asked.CreatedAt)
	}

	clock.advance(9 * time.Minute)
	if n, err := s.ApplyStandingAnswers(ctx); err != nil || n != 0 {
		t.Fatalf("before the time is up nothing is answered: %d %v", n, err)
	}
	clock.advance(2 * time.Minute)
	if n, err := s.ApplyStandingAnswers(ctx); err != nil || n != 1 {
		t.Fatalf("once the time is up the question is answered: %d %v", n, err)
	}
	d := decision(t, s, asked.Id)
	if d.Status != gen.Answered || deref(d.AnswerOption, "") != "drop" || d.AnsweredBy == nil || *d.AnsweredBy != gen.AnsweredByStandingAnswer || d.AutoAnswerAt != nil {
		t.Fatalf("answered with the recommendation and marked as such: %+v", d)
	}
	if n, _ := s.ApplyStandingAnswers(ctx); n != 0 {
		t.Fatalf("an answered question is not answered again: %d", n)
	}

	msgs, err := s.ListMessages(ctx, p.Handle)
	if err != nil || len(msgs) != 1 {
		t.Fatalf("the agent gets one answer: %v %v", msgs, err)
	}
	for _, want := range []string{"standing answer", "not typed", "Drop v1", "after 10 minutes"} {
		if !strings.Contains(msgs[0].Text, want) {
			t.Errorf("the agent is told the answer came from the rule (%q): %s", want, msgs[0].Text)
		}
	}
	evs, err := s.ListEvents(ctx, p.Handle, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	var answered *gen.Event
	for i := range evs {
		if evs[i].Type == "decision.answered" {
			answered = &evs[i]
		}
	}
	if answered == nil || answered.Actor != "system" || !strings.Contains(answered.Summary, "standing answer") {
		t.Fatalf("the event (and so the audit log) marks the automatic answer: %+v", answered)
	}
}

func TestAStandingAnswerLeavesAloneWhatItMustNot(t *testing.T) {
	s, clock := newTestService(t)
	p := standingProject(t, s, "/opt/shop", ptr(5))
	none := standingProject(t, s, "/opt/blog", nil)

	untouched := []gen.Decision{
		askWith(t, s, p.Handle, askSpec{question: "A question that blocks work", blocking: true, recommended: []string{"drop"}}),
		askWith(t, s, p.Handle, askSpec{question: "No recommendation"}),
		askWith(t, s, p.Handle, askSpec{question: "Two recommendations", recommended: []string{"keep", "drop"}}),
		askWith(t, s, none.Handle, askSpec{question: "A project without a rule", recommended: []string{"drop"}}),
	}
	snoozed := askWith(t, s, p.Handle, askSpec{question: "Snoozed by the human", recommended: []string{"drop"}})
	if _, err := s.SnoozeDecision(ctx, snoozed.Id, 1); err != nil {
		t.Fatal(err)
	}
	untouched = append(untouched, snoozed)
	answered := askWith(t, s, p.Handle, askSpec{question: "Answered by the human in time", recommended: []string{"drop"}})
	if _, err := s.AnswerDecision(ctx, answered.Id, gen.DecisionAnswer{Option: ptr("keep")}); err != nil {
		t.Fatal(err)
	}

	clock.advance(time.Hour)
	if n, err := s.ApplyStandingAnswers(ctx); err != nil || n != 0 {
		t.Fatalf("nothing here is the standing answer's to take: %d %v", n, err)
	}
	for _, u := range untouched {
		d := decision(t, s, u.Id)
		if d.Status != gen.Open || d.AutoAnswerAt != nil {
			t.Errorf("%q must stay open with no automatic answer coming: %s %v", d.Question, d.Status, d.AutoAnswerAt)
		}
	}
	if d := decision(t, s, answered.Id); deref(d.AnswerOption, "") != "keep" || d.AnsweredBy == nil || *d.AnsweredBy != gen.AnsweredByHuman {
		t.Fatalf("the human's own answer stands and is marked as theirs: %+v", d)
	}
}

func TestAStandingAnswerAtOnceAnswersAsTheQuestionIsAsked(t *testing.T) {
	s, _ := newTestService(t)
	p := standingProject(t, s, "/opt/shop", ptr(0))
	d := askWith(t, s, p.Handle, askSpec{question: "Rename the field?", recommended: []string{"keep"}})
	if d.Status != gen.Answered || deref(d.AnswerOption, "") != "keep" || d.AnsweredBy == nil || *d.AnsweredBy != gen.AnsweredByStandingAnswer {
		t.Fatalf("at once means the asking agent already gets the answer: %+v", d)
	}
}

func TestAStandingAnswerCountsFromWhenTheRuleWasSet(t *testing.T) {
	s, clock := newTestService(t)
	p := standingProject(t, s, "/opt/shop", nil)
	old := askWith(t, s, p.Handle, askSpec{question: "Asked before the rule", recommended: []string{"drop"}})
	clock.advance(2 * time.Hour)
	before := clock.now()
	if _, err := s.PatchProject(ctx, p.Handle, gen.ProjectPatch{StandingAnswer: &gen.StandingAnswerPatch{Enabled: true, AfterMinutes: ptr(30)}}); err != nil {
		t.Fatal(err)
	}
	after := clock.now()
	if n, _ := s.ApplyStandingAnswers(ctx); n != 0 {
		t.Fatal("switching the rule on must not answer an old question at once")
	}
	at := decision(t, s, old.Id).AutoAnswerAt
	if at == nil || at.Before(before.Add(30*time.Minute)) || at.After(after.Add(30*time.Minute)) {
		t.Fatalf("the old question gets the full 30 minutes from when the rule was set (%v): %v", before, at)
	}
}

func TestTurningTheStandingAnswerOffStopsIt(t *testing.T) {
	s, clock := newTestService(t)
	p := standingProject(t, s, "/opt/shop", ptr(10))
	asked := askWith(t, s, p.Handle, askSpec{question: "Keep the v1 webhooks?", recommended: []string{"drop"}})
	proj, err := s.PatchProject(ctx, p.Handle, gen.ProjectPatch{StandingAnswer: &gen.StandingAnswerPatch{Enabled: false}})
	if err != nil || proj.StandingAnswer != nil {
		t.Fatalf("the project has no rule any more: %+v %v", proj.StandingAnswer, err)
	}
	clock.advance(time.Hour)
	if n, _ := s.ApplyStandingAnswers(ctx); n != 0 || decision(t, s, asked.Id).Status != gen.Open {
		t.Fatal("with the rule off the question waits for the human")
	}
}

func TestAStandingAnswerNeedsAValidTime(t *testing.T) {
	s, _ := newTestService(t)
	p := standingProject(t, s, "/opt/shop", nil)
	for _, bad := range []gen.StandingAnswerPatch{{Enabled: true}, {Enabled: true, AfterMinutes: ptr(-1)}, {Enabled: true, AfterMinutes: ptr(1441)}} {
		if _, err := s.PatchProject(ctx, p.Handle, gen.ProjectPatch{StandingAnswer: &bad}); err == nil {
			t.Errorf("%+v should be refused", bad)
		}
	}
	proj, err := s.PatchProject(ctx, p.Handle, gen.ProjectPatch{StandingAnswer: &gen.StandingAnswerPatch{Enabled: true, AfterMinutes: ptr(10)}})
	if err != nil || proj.StandingAnswer == nil || proj.StandingAnswer.AfterMinutes != 10 {
		t.Fatalf("a valid rule is kept and shown on the project: %+v %v", proj.StandingAnswer, err)
	}
}

func TestTheCatchupListsWhatTheStandingAnswerAnswered(t *testing.T) {
	s, clock := newTestService(t)
	p := standingProject(t, s, "/opt/shop", ptr(10))
	if _, err := s.MarkCaughtUp(ctx, nil); err != nil {
		t.Fatal(err)
	}
	askWith(t, s, p.Handle, askSpec{question: "Keep the v1 webhooks?", recommended: []string{"drop"}})
	clock.advance(11 * time.Minute)
	if _, err := s.ApplyStandingAnswers(ctx); err != nil {
		t.Fatal(err)
	}
	c := catchup(t, s)
	if len(c.Projects) != 1 {
		t.Fatalf("the shop has news: %+v", c)
	}
	got := c.Projects[0].AutoAnswered
	if len(got) != 1 || got[0].Code != "D1" || got[0].Answer != "Drop v1" || got[0].Question != "Keep the v1 webhooks?" {
		t.Fatalf("the catch-up names the automatic answer: %+v", got)
	}
}
