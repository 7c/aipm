package core

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// finish reports every module of the sample plan done, which makes the plan done.
func finish(t *testing.T, s *Service, handle, plan string) {
	t.Helper()
	for _, item := range []string{"M1", "M2"} {
		if _, err := s.ReportProgress(ctx, handle, gen.ProgressReport{Item: item, Plan: ptr(plan), Status: status("done")}, agentA); err != nil {
			t.Fatal(err)
		}
	}
}

// sameMoment says whether two times of the test clock, which moves a little on every reading, are
// the same moment.
func sameMoment(a, b time.Time) bool { d := a.Sub(b); return d < time.Second && d > -time.Second }

func planOf(t *testing.T, s *Service, id string) gen.Plan {
	t.Helper()
	p, err := s.GetPlan(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func refused(t *testing.T, what string, err error, status int, words string) {
	t.Helper()
	var ce *Error
	if err == nil || !errors.As(err, &ce) || ce.Status != status || !strings.Contains(err.Error(), words) {
		t.Fatalf("%s: want %d with %q, got %v", what, status, words, err)
	}
}

// A plan knows when it was finished: done or abandoned, by its modules or by being told.
func TestAPlanKnowsWhenItWasFinished(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	plan, err := s.CreatePlan(ctx, p.Handle, samplePlan(), agentA)
	if err != nil {
		t.Fatal(err)
	}
	if plan.FinishedAt != nil || plan.ArchivedAt != nil {
		t.Fatalf("a new plan is not finished: %+v", plan)
	}
	clock.advance(time.Hour)
	finish(t, s, p.Handle, plan.Code)
	got := planOf(t, s, plan.Id)
	if got.Status != gen.Done || got.FinishedAt == nil || !sameMoment(*got.FinishedAt, clock.now()) {
		t.Fatalf("done by its modules: %+v", got)
	}
	clock.advance(time.Hour)
	if _, err := s.ReportProgress(ctx, p.Handle, gen.ProgressReport{Item: "M2", Plan: ptr(plan.Code), Status: status("in_progress")}, agentA); err != nil {
		t.Fatal(err)
	}
	if got := planOf(t, s, plan.Id); got.Status != gen.Active || got.FinishedAt != nil {
		t.Fatalf("opened again by a module: %+v", got)
	}
	abandoned := gen.Abandoned
	if got, err := s.PatchPlan(ctx, plan.Id, gen.PlanPatch{Status: &abandoned}, asAgentA); err != nil || got.FinishedAt == nil || !sameMoment(*got.FinishedAt, clock.now()) {
		t.Fatalf("abandoned: %+v %v", got, err)
	}
	created, err := s.CreatePlan(ctx, p.Handle, gen.PlanCreate{Title: "Done before it was uploaded", Status: ptr(gen.Done)}, agentA)
	if err != nil || created.FinishedAt == nil {
		t.Fatalf("a plan uploaded as done: %+v %v", created, err)
	}
}

// A finished plan can be archived by an agent or the human, and restored. An archived plan is
// never the current plan, and one that is opened again is not archived any more.
func TestAFinishedPlanIsArchivedAndRestored(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	old, err := s.CreatePlan(ctx, p.Handle, samplePlan(), agentA)
	if err != nil {
		t.Fatal(err)
	}
	refused(t, "archiving an open plan", func() error {
		_, err := s.PatchPlan(ctx, old.Id, gen.PlanPatch{Archived: ptr(true)}, asAgentA)
		return err
	}(), 400, "only a done or abandoned plan")
	refused(t, "keeping an open plan", func() error {
		_, err := s.PatchPlan(ctx, old.Id, gen.PlanPatch{Kept: ptr(true)}, asAgentA)
		return err
	}(), 400, "only a done or abandoned plan")

	finish(t, s, p.Handle, old.Code)
	clock.advance(time.Minute)
	newer, err := s.CreatePlan(ctx, p.Handle, gen.PlanCreate{Title: "Refunds", Items: &[]gen.ItemInput{{Ref: "M1", Title: "Refund flow"}}}, agentA)
	if err != nil {
		t.Fatal(err)
	}
	finish2 := func() {
		if _, err := s.ReportProgress(ctx, p.Handle, gen.ProgressReport{Item: "M1", Plan: ptr(newer.Code), Status: status("done")}, agentA); err != nil {
			t.Fatal(err)
		}
	}
	finish2()
	clock.advance(time.Minute)

	got, err := s.PatchPlan(ctx, newer.Id, gen.PlanPatch{Archived: ptr(true)}, asAgentA)
	if err != nil || got.ArchivedAt == nil || deref(got.ArchivedBy, "") != agentA || got.Status != gen.Done {
		t.Fatalf("an agent archives a done plan: %+v %v", got, err)
	}
	detail, err := s.GetProject(ctx, p.Handle)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Project.ActivePlan == nil || detail.Project.ActivePlan.Id != old.Id {
		t.Fatalf("the archived plan must not be the current one: %+v", detail.Project.ActivePlan)
	}
	if len(detail.Plans) != 2 {
		t.Fatalf("archived plans are still listed, for the picker: %d", len(detail.Plans))
	}
	if got, err := s.PatchPlan(ctx, old.Id, gen.PlanPatch{Archived: ptr(true)}, asHuman); err != nil || deref(got.ArchivedBy, "") != "human" {
		t.Fatalf("the human archives one: %+v %v", got, err)
	}
	if detail, _ := s.GetProject(ctx, p.Handle); detail.Project.ActivePlan != nil {
		t.Fatalf("with every plan archived there is no current one: %+v", detail.Project.ActivePlan)
	}
	if _, err := s.ReportProgress(ctx, p.Handle, gen.ProgressReport{Item: "M1", Status: status("done")}, agentA); err == nil {
		t.Fatal("without a plan ref, an archived plan is not where progress goes")
	}

	// Restored by the human, or by being opened again.
	if got, err := s.PatchPlan(ctx, old.Id, gen.PlanPatch{Archived: ptr(false)}, asHuman); err != nil || got.ArchivedAt != nil || got.ArchivedBy != nil {
		t.Fatalf("restored: %+v %v", got, err)
	}
	if _, err := s.ReportProgress(ctx, p.Handle, gen.ProgressReport{Item: "M1", Plan: ptr(newer.Code), Status: status("in_progress")}, agentA); err != nil {
		t.Fatal(err)
	}
	if got := planOf(t, s, newer.Id); got.Status != gen.Active || got.ArchivedAt != nil || got.FinishedAt != nil {
		t.Fatalf("an archived plan that is opened again is not archived any more: %+v", got)
	}

	// Keeping a finished plan is remembered.
	finish2()
	if got, err := s.PatchPlan(ctx, newer.Id, gen.PlanPatch{Kept: ptr(true)}, asAgentA); err != nil || got.KeptAt == nil || !sameMoment(*got.KeptAt, clock.now()) {
		t.Fatalf("kept: %+v %v", got, err)
	}

	// The history says who did what.
	events, err := s.ListEvents(ctx, p.Handle, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	var said []string
	for _, e := range events {
		if e.Type == "plan.updated" {
			said = append(said, e.Actor+": "+e.Summary)
		}
	}
	all := strings.Join(said, "\n")
	for _, want := range []string{agentA + `: Plan "Refunds" (PL2) archived`, `human: Plan "Stripe migration" (PL1) archived`,
		`human: Plan "Stripe migration" (PL1) restored`, agentA + `: Plan "Refunds" (PL2) kept: still relevant`} {
		if !strings.Contains(all, want) {
			t.Errorf("the history lacks %q:\n%s", want, all)
		}
	}
}

// 14 days after a plan was finished, or after an agent last kept it, the agent is asked to
// decide; archived plans are named, not listed in full.
func TestAgentsAreAskedAboutAPlanFinishedTwoWeeksAgo(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	plan, err := s.CreatePlan(ctx, p.Handle, samplePlan(), agentA)
	if err != nil {
		t.Fatal(err)
	}
	finish(t, s, p.Handle, plan.Code)
	ask := `"Stripe migration" (PL1) was finished`
	texts := func() (string, string) {
		t.Helper()
		status, err := s.StatusText(ctx, p.Handle)
		if err != nil {
			t.Fatal(err)
		}
		proj, err := s.projectByRef(ctx, s.db, p.Handle)
		if err != nil {
			t.Fatal(err)
		}
		start, err := s.digest(ctx, s.db, proj)
		if err != nil {
			t.Fatal(err)
		}
		return status, start
	}

	clock.advance(13 * 24 * time.Hour)
	if status, start := texts(); strings.Contains(status, ask) || strings.Contains(start, ask) {
		t.Fatalf("not yet after 13 days:\n%s\n%s", status, start)
	}
	clock.advance(25 * time.Hour)
	status, start := texts()
	for where, text := range map[string]string{"status": status, "the session start": start} {
		for _, want := range []string{ask + " 14 days ago", "still relevant", "plan_archive", "archive", "keep"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s lacks %q:\n%s", where, want, text)
			}
		}
	}

	if _, err := s.PatchPlan(ctx, plan.Id, gen.PlanPatch{Kept: ptr(true)}, asAgentA); err != nil {
		t.Fatal(err)
	}
	clock.advance(13 * 24 * time.Hour)
	if status, _ := texts(); strings.Contains(status, ask) {
		t.Fatalf("asked again too soon after it was kept:\n%s", status)
	}
	clock.advance(25 * time.Hour)
	if status, _ := texts(); !strings.Contains(status, ask+" 28 days ago") {
		t.Fatalf("asked again 14 days after it was kept:\n%s", status)
	}

	if _, err := s.PatchPlan(ctx, plan.Id, gen.PlanPatch{Archived: ptr(true)}, asAgentA); err != nil {
		t.Fatal(err)
	}
	status, start = texts()
	if strings.Contains(status, ask) || strings.Contains(status, "Schema changes") || !strings.Contains(status, `Archived plans: "Stripe migration" (PL1)`) {
		t.Fatalf("an archived plan is named, not listed in full:\n%s", status)
	}
	if strings.Contains(start, "No plan has been submitted yet") || !strings.Contains(start, "archived") {
		t.Fatalf("the session start with only archived plans:\n%s", start)
	}
}

// Plans finished before finished_at existed take their last change as that time, and what an
// older version opened again is not finished or archived any more. This is repaired at every
// start, since an older version may be used again for a while.
func TestPlansAnOlderVersionChangedAreRepairedAtTheStart(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	p := mustProject(t, s, "/opt/shop")
	done, err := s.CreatePlan(ctx, p.Handle, samplePlan(), agentA)
	if err != nil {
		t.Fatal(err)
	}
	finish(t, s, p.Handle, done.Code)
	reopened, err := s.CreatePlan(ctx, p.Handle, gen.PlanCreate{Title: "Refunds", Status: ptr(gen.Done)}, agentA)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.PatchPlan(ctx, reopened.Id, gen.PlanPatch{Archived: ptr(true)}, asAgentA); err != nil {
		t.Fatal(err)
	}
	s.Close()

	// What an older version leaves: a finished plan without finished_at, and an archived plan
	// that it opened again.
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "aipm.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`UPDATE plans SET finished_at = NULL, updated_at = '2026-11-01T10:00:00Z' WHERE code = 'PL1'`,
		`UPDATE plans SET status = 'active' WHERE code = 'PL2'`} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()

	s2, err := Open(Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if got := planOf(t, s2, done.Id); got.FinishedAt == nil || got.FinishedAt.Format(time.RFC3339) != "2026-11-01T10:00:00Z" {
		t.Fatalf("a finished plan without finished_at: %+v", got.FinishedAt)
	}
	if got := planOf(t, s2, reopened.Id); got.FinishedAt != nil || got.ArchivedAt != nil || got.ArchivedBy != nil {
		t.Fatalf("an archived plan an older version opened again: %+v", got)
	}
}

// What the review before 0.7.0 found.

// A plan the human brings back is relevant: the 14 days count again from then, instead of the
// agents being asked at once to archive it again.
func TestARestoredPlanIsNotDueAtOnce(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	plan, err := s.CreatePlan(ctx, p.Handle, samplePlan(), agentA)
	if err != nil {
		t.Fatal(err)
	}
	finish(t, s, p.Handle, plan.Code)
	clock.advance(20 * 24 * time.Hour)
	if _, err := s.PatchPlan(ctx, plan.Id, gen.PlanPatch{Archived: ptr(true)}, asAgentA); err != nil {
		t.Fatal(err)
	}
	got, err := s.PatchPlan(ctx, plan.Id, gen.PlanPatch{Archived: ptr(false)}, asHuman)
	if err != nil || got.ReviewDue {
		t.Fatalf("restored, it is not due at once: %+v %v", got, err)
	}
	clock.advance(13 * 24 * time.Hour)
	if planOf(t, s, plan.Id).ReviewDue {
		t.Fatal("due 13 days after it was restored")
	}
	clock.advance(25 * time.Hour)
	if !planOf(t, s, plan.Id).ReviewDue {
		t.Fatal("not due 14 days after it was restored")
	}
}

// Keeping, archiving or restoring an old plan does not make it the current plan, where progress
// without a plan code would go.
func TestDecidingAboutAnOldPlanLeavesTheCurrentOne(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	old, err := s.CreatePlan(ctx, p.Handle, samplePlan(), agentA)
	if err != nil {
		t.Fatal(err)
	}
	finish(t, s, p.Handle, old.Code)
	clock.advance(time.Hour)
	newer, err := s.CreatePlan(ctx, p.Handle, samplePlan(), agentA)
	if err != nil {
		t.Fatal(err)
	}
	finish(t, s, p.Handle, newer.Code)
	current := func(when string) {
		t.Helper()
		detail, err := s.GetProject(ctx, p.Handle)
		if err != nil {
			t.Fatal(err)
		}
		if detail.Project.ActivePlan == nil || detail.Project.ActivePlan.Id != newer.Id {
			t.Fatalf("%s, the current plan is still the newer one: %+v", when, detail.Project.ActivePlan)
		}
	}
	current("both done")
	clock.advance(15 * 24 * time.Hour)
	for _, step := range []struct {
		what  string
		patch gen.PlanPatch
	}{{"kept", gen.PlanPatch{Kept: ptr(true)}}, {"archived", gen.PlanPatch{Archived: ptr(true)}}, {"restored", gen.PlanPatch{Archived: ptr(false)}}} {
		if _, err := s.PatchPlan(ctx, old.Id, step.patch, asAgentA); err != nil {
			t.Fatal(err)
		}
		current("the old one " + step.what)
	}
}

// Archiving what is archived, or restoring what is not, changes nothing and is not in the history.
func TestArchivingTwiceChangesNothing(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	plan, err := s.CreatePlan(ctx, p.Handle, samplePlan(), agentA)
	if err != nil {
		t.Fatal(err)
	}
	finish(t, s, p.Handle, plan.Code)
	updates := func() int {
		t.Helper()
		events, err := s.ListEvents(ctx, p.Handle, 0, 100)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, e := range events {
			if e.Type == "plan.updated" {
				n++
			}
		}
		return n
	}
	before := updates()
	if _, err := s.PatchPlan(ctx, plan.Id, gen.PlanPatch{Archived: ptr(false)}, asAgentA); err != nil {
		t.Fatal(err)
	}
	if n := updates() - before; n != 0 {
		t.Fatalf("restoring a plan that is not archived is in the history: %d", n)
	}
	first, err := s.PatchPlan(ctx, plan.Id, gen.PlanPatch{Archived: ptr(true)}, asAgentA)
	if err != nil {
		t.Fatal(err)
	}
	clock.advance(time.Hour)
	again, err := s.PatchPlan(ctx, plan.Id, gen.PlanPatch{Archived: ptr(true)}, asHuman)
	if err != nil || deref(again.ArchivedBy, "") != agentA || !again.ArchivedAt.Equal(*first.ArchivedAt) {
		t.Fatalf("archived again: who and when stay as they were: %+v %v", again, err)
	}
	if n := updates() - before; n != 1 {
		t.Fatalf("archiving twice is in the history %d times", n)
	}
}

// With no plan in progress or done, the words say what the plans are: archived, abandoned, or both.
func TestNoCurrentPlanSaysWhatThePlansAre(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	done, err := s.CreatePlan(ctx, p.Handle, samplePlan(), agentA)
	if err != nil {
		t.Fatal(err)
	}
	finish(t, s, p.Handle, done.Code)
	if _, err := s.PatchPlan(ctx, done.Id, gen.PlanPatch{Archived: ptr(true)}, asAgentA); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreatePlan(ctx, p.Handle, gen.PlanCreate{Title: "Old idea", Status: ptr(gen.Abandoned),
		Items: &[]gen.ItemInput{{Ref: "M1", Title: "Something"}}}, agentA); err != nil {
		t.Fatal(err)
	}
	_, err = s.ReportProgress(ctx, p.Handle, gen.ProgressReport{Item: "M1", Status: status("done")}, agentA)
	refused(t, "progress without a plan code", err, 404, "every plan of this project is abandoned or archived")
	_, err = s.AskDecision(ctx, p.Handle, gen.DecisionCreate{Question: "Drop the old table?", Item: ptr("M1")}, agentA)
	refused(t, "a question about an item without a plan code", err, 400, "every plan of this project is abandoned or archived")
	proj, err := s.projectByRef(ctx, s.db, p.Handle)
	if err != nil {
		t.Fatal(err)
	}
	start, err := s.digest(ctx, s.db, proj)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(start, "Every plan of this project is abandoned or archived (2).") {
		t.Fatalf("the session start:\n%s", start)
	}
}

// Work in review in a plan that is archived leaves the rounds.
func TestAnArchivedPlanLeavesTheRounds(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	plan, err := s.CreatePlan(ctx, p.Handle, samplePlan(), agentA)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReportProgress(ctx, p.Handle, gen.ProgressReport{Item: "M2", Status: status("review")}, agentA); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PatchPlan(ctx, plan.Id, gen.PlanPatch{Status: ptr(gen.Abandoned)}, asAgentA); err != nil {
		t.Fatal(err)
	}
	reviews := func() int {
		t.Helper()
		r, err := s.GetRounds(ctx)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, st := range r.Stops {
			if st.Kind == gen.Review {
				n++
			}
		}
		return n
	}
	if n := reviews(); n != 1 {
		t.Fatalf("before it is archived, the work in review is in the rounds: %d", n)
	}
	if _, err := s.PatchPlan(ctx, plan.Id, gen.PlanPatch{Archived: ptr(true)}, asAgentA); err != nil {
		t.Fatal(err)
	}
	if n := reviews(); n != 0 {
		t.Fatalf("archived, it is still in the rounds: %d", n)
	}
}

// A project with many old plans asks about three at the start of a session, and says how many more
// there are; status lists them all.
func TestTheSessionStartAsksAboutThreePlansAtATime(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	for i := 1; i <= 5; i++ {
		plan, err := s.CreatePlan(ctx, p.Handle, gen.PlanCreate{Title: "Plan " + string(rune('A'-1+i)), Items: &[]gen.ItemInput{{Ref: "M1", Title: "Work"}}}, agentA)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.ReportProgress(ctx, p.Handle, gen.ProgressReport{Item: "M1", Plan: ptr(plan.Code), Status: status("done")}, agentA); err != nil {
			t.Fatal(err)
		}
	}
	clock.advance(15 * 24 * time.Hour)
	proj, err := s.projectByRef(ctx, s.db, p.Handle)
	if err != nil {
		t.Fatal(err)
	}
	start, err := s.digest(ctx, s.db, proj)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(start, "was finished"); n != 3 || !strings.Contains(start, "2 more finished plans") {
		t.Fatalf("the session start asks about %d plans:\n%s", n, start)
	}
	status, err := s.StatusText(ctx, p.Handle)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(status, "was finished"); n != 5 {
		t.Fatalf("status asks about %d plans:\n%s", n, status)
	}
}
