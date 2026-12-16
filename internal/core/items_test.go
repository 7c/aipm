package core

import (
	"strings"
	"testing"

	"github.com/7c/aipm/internal/api/gen"
)

// An agent that names an item of another plan learns which plan it searched and where the
// item is, instead of a bare "not found in this plan".
func TestAnItemNotFoundNamesThePlanAndTheOneThatHasIt(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	current := samplePlan()
	current.Status = ptr(gen.PlanStatus("active"))
	if _, err := s.CreatePlan(ctx, p.Handle, current, "claude:s"); err != nil {
		t.Fatal(err)
	}
	chores := gen.PlanCreate{Title: "Chores", Status: ptr(gen.PlanStatus("planned")), Items: &[]gen.ItemInput{{Ref: "M24", Title: "Firefox tests"}}}
	if _, err := s.CreatePlan(ctx, p.Handle, chores, "claude:s"); err != nil {
		t.Fatal(err)
	}
	_, err := s.ReportProgress(ctx, p.Handle, gen.ProgressReport{Item: "M24", Status: status("in_progress")}, "claude:s")
	if err == nil {
		t.Fatal("M24 is not in the current plan")
	}
	for _, want := range []string{`"M24"`, `"Stripe migration" (PL1)`, `"Chores" (PL2)`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q should mention %s", err, want)
		}
	}
}
