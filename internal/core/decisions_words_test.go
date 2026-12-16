package core

import (
	"strings"
	"testing"

	"github.com/7c/aipm/internal/api/gen"
)

// The agent goes on with other work while a question that does not block is open. Saying that it
// blocks its item would have the human hurry for nothing.
func TestOnlyABlockingQuestionIsSaidToBlock(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "mia@studio:/srv/shop")
	if _, err := s.CreatePlan(ctx, p.Handle, gen.PlanCreate{Title: "Offline mode", Items: &[]gen.ItemInput{
		{Ref: "M1", Title: "Local store"}, {Ref: "M2", Title: "Conflict handling"}}}, "claude:s1"); err != nil {
		t.Fatal(err)
	}
	for item, blocking := range map[string]bool{"M1": true, "M2": false} {
		if _, err := s.AskDecision(ctx, p.Handle, gen.DecisionCreate{Question: "Which way for " + item + "?", Item: ptr(item), Blocking: ptr(blocking)}, "claude:s1"); err != nil {
			t.Fatal(err)
		}
	}
	evs, err := s.ListEvents(ctx, p.Handle, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	var asked []string
	for _, e := range evs {
		if e.Type == "decision.asked" {
			asked = append(asked, e.Summary)
		}
	}
	status, err := s.StatusText(ctx, p.Handle)
	if err != nil {
		t.Fatal(err)
	}
	proj, err := s.projectByRef(ctx, s.db, p.Handle)
	if err != nil {
		t.Fatal(err)
	}
	digest, err := s.digest(ctx, s.db, proj)
	if err != nil {
		t.Fatal(err)
	}
	for where, text := range map[string]string{"the activity": strings.Join(asked, "\n"), "the status": status, "the text at session start": digest} {
		for _, want := range []string{"(blocks Local store (M1))", "(about Conflict handling (M2), not blocking)"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s should say %q:\n%s", where, want, text)
			}
		}
	}
}
