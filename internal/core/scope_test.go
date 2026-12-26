package core

import (
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

func TestAProjectSaysHowMuchWasAddedAndHowMuchDone(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	module := func(ref, title string) gen.ItemInput { return gen.ItemInput{Ref: ref, Title: title} }
	plan, err := s.CreatePlan(ctx, p.Handle, gen.PlanCreate{Title: "Shop", Items: &[]gen.ItemInput{
		{Ref: "M1", Title: "Checkout page", Children: &[]gen.ItemInput{module("P1", "Totals in cents")}}, module("M2", "Refund flow"), module("M3", "Printed invoices")}}, "claude:s1")
	if err != nil {
		t.Fatal(err)
	}
	report := func(item string, status gen.ItemStatus) {
		t.Helper()
		if _, err := s.ReportProgress(ctx, p.Handle, gen.ProgressReport{Item: item, Status: &status}, "claude:s1"); err != nil {
			t.Fatal(err)
		}
	}
	detail := func() gen.ProjectDetail {
		t.Helper()
		d, err := s.GetProject(ctx, p.Handle)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	if w := detail().Project.Week; w == nil || w.Added != 3 || w.Done != 0 {
		t.Fatalf("three modules came with the plan; phases are no modules: %+v", w)
	}

	clock.advance(8 * 24 * time.Hour)
	report("M1", gen.ItemStatusDone)
	items := []gen.ItemInput{module("M1", "Checkout page"), module("M2", "Refund flow"), module("M3", "Printed invoices"), module("M4", "Gift cards"), module("M5", "Loyalty points")}
	if _, err := s.SyncItems(ctx, plan.Id, gen.ItemsSync{Items: items}, "claude:s1"); err != nil {
		t.Fatal(err)
	}
	report("M3", gen.ItemStatusSkipped)

	d := detail()
	if w := d.Project.Week; w.Added != 2 || w.Done != 1 {
		t.Errorf("in the last 7 days: %+v", w)
	}
	if got := deref(d.Plans[0].Added, -1); got != 2 {
		t.Errorf("added since the plan began: %d", got)
	}
	days := *d.Scope
	if len(days) != 9 {
		t.Fatalf("a point for the start, each day since and now: %d", len(days))
	}
	// What was skipped was never to be done.
	if first, last := days[0], days[len(days)-1]; first.Planned != 2 || first.Done != 0 || last.Planned != 4 || last.Done != 1 || clock.now().Sub(last.At) > time.Second {
		t.Errorf("from %+v to %+v", first, last)
	}
	if yesterday := days[len(days)-2]; yesterday.Planned != 2 || yesterday.Done != 0 {
		t.Errorf("yesterday: %+v", yesterday)
	}

	// Work of a plan that was given up is not to be done any more.
	abandoned := gen.Abandoned
	if _, err := s.PatchPlan(ctx, plan.Id, gen.PlanPatch{Status: &abandoned}, asAgentA); err != nil {
		t.Fatal(err)
	}
	if last := (*detail().Scope)[8]; last.Planned != 1 || last.Done != 1 {
		t.Errorf("only what was done stays: %+v", last)
	}

	// Long projects are shown for eight weeks, with what was there before.
	clock.advance(100 * 24 * time.Hour)
	if days := *detail().Scope; len(days) != 57 || days[0].Planned != 1 || days[0].Done != 1 {
		t.Errorf("eight weeks: %d points, %+v", len(days), days[0])
	}
}

func TestAProjectWithoutAPlanHasNoScope(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	d, err := s.GetProject(ctx, p.Handle)
	if err != nil || d.Scope == nil || len(*d.Scope) != 0 || d.Project.Week == nil || *d.Project.Week != (gen.WorkFlow{}) {
		t.Fatalf("nothing planned: %+v %+v %v", d.Scope, d.Project.Week, err)
	}
}
