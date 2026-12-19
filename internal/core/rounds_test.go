package core

import (
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

func report(t *testing.T, s *Service, project, item, st string) {
	t.Helper()
	reportAs(t, s, project, item, st, "claude:s1")
}

func reportAs(t *testing.T, s *Service, project, item, st, session string) {
	t.Helper()
	if _, err := s.ReportProgress(ctx, project, gen.ProgressReport{Item: item, Status: status(st)}, session); err != nil {
		t.Fatal(err)
	}
}

func catchup(t *testing.T, s *Service) gen.Catchup {
	t.Helper()
	c, err := s.GetCatchup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// near allows for the few milliseconds the test clock moves on every reading.
func near(got int64, want time.Duration) bool {
	d := got - int64(want.Seconds())
	return d >= -2 && d <= 2
}

func TestCatchupSaysWhatChangedSinceTheHumanLastLooked(t *testing.T) {
	s, clock := newTestService(t)
	shop := mustProject(t, s, "/opt/shop")
	mustProject(t, s, "/opt/quiet")
	plan, err := s.CreatePlan(ctx, shop.Handle, samplePlan(), "claude:s1")
	if err != nil {
		t.Fatal(err)
	}

	// Before the human ever said "caught up", everything so far is news.
	c := catchup(t, s)
	if c.Since != nil || c.SinceSeq != 0 || len(c.Projects) != 2 || c.Quiet != 0 || c.Seq == 0 {
		t.Fatalf("first catch-up: %+v", c)
	}

	c, err = s.MarkCaughtUp(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.Since == nil || len(c.Projects) != 0 || c.Quiet != 2 || c.SinceSeq != c.Seq {
		t.Fatalf("right after catching up nothing is news: %+v", c)
	}

	// The agent works for 30 and 20 minutes, then waits on the human for 15.
	clock.advance(10 * time.Minute)
	report(t, s, shop.Handle, "M1/P1", "in_progress")
	clock.advance(30 * time.Minute)
	report(t, s, shop.Handle, "M1/P1", "done")
	report(t, s, shop.Handle, "M1/P2", "in_progress")
	clock.advance(20 * time.Minute)
	dec, err := s.AskDecision(ctx, shop.Handle, gen.DecisionCreate{Question: "Keep the old table?", Item: ptr("M1/P2")}, "claude:s1")
	if err != nil {
		t.Fatal(err)
	}
	clock.advance(15 * time.Minute)

	c = catchup(t, s)
	if len(c.Projects) != 1 || c.Quiet != 1 {
		t.Fatalf("only the project that changed is listed: %+v", c)
	}
	p := c.Projects[0]
	if p.Handle != shop.Handle || p.Name != shop.Name || p.Events < 4 || p.PhasesDone != 1 || len(p.ModulesDone) != 0 ||
		p.QuestionsAsked != 1 || p.QuestionsOpen != 1 || p.Attention != gen.AttentionNeedsYou {
		t.Fatalf("summary: %+v", p)
	}
	if !near(p.WorkedSeconds, 50*time.Minute) || !near(p.WaitedSeconds, 15*time.Minute) {
		t.Fatalf("worked %ds (want 50 min), waited %ds (want 15 min)", p.WorkedSeconds, p.WaitedSeconds)
	}

	// The human answers; the agent finishes the phase and with it the module.
	if _, err := s.AnswerDecision(ctx, dec.Id, gen.DecisionAnswer{Text: ptr("drop it")}); err != nil {
		t.Fatal(err)
	}
	report(t, s, shop.Handle, "M1/P2", "done")
	p = catchup(t, s).Projects[0]
	if p.PhasesDone != 2 || len(p.ModulesDone) != 1 || p.ModulesDone[0].Title != "Schema changes" || p.ModulesDone[0].Path != "M1" ||
		p.QuestionsAsked != 1 || p.QuestionsOpen != 0 {
		t.Fatalf("after the module finished: %+v", p)
	}
	if p.Now != nil && strings.Contains(*p.Now, "Backfill") {
		t.Fatalf("the now line is stale: %q", *p.Now)
	}

	// Catching up to what was on screen keeps what happened afterwards as news.
	seen := catchup(t, s).Seq
	report(t, s, shop.Handle, "M2", "in_progress")
	c, err = s.MarkCaughtUp(ctx, &seen)
	if err != nil {
		t.Fatal(err)
	}
	if c.SinceSeq != seen || len(c.Projects) != 1 || c.Projects[0].PhasesDone != 0 || len(c.Projects[0].ModulesDone) != 0 {
		t.Fatalf("marking an older view must keep newer news: %+v", c)
	}
	// The marker never moves back, and never past what exists.
	old := int64(1)
	if c, _ = s.MarkCaughtUp(ctx, &old); c.SinceSeq != seen {
		t.Fatalf("the marker moved back to %d", c.SinceSeq)
	}
	far := c.Seq + 1000
	if c, _ = s.MarkCaughtUp(ctx, &far); c.SinceSeq != c.Seq || len(c.Projects) != 0 {
		t.Fatalf("a marker past the end: %+v", c)
	}

	// Work that simply went on counts once the agent reports again.
	clock.advance(40 * time.Minute)
	if _, err := s.ReportProgress(ctx, shop.Handle, gen.ProgressReport{Item: "M2", Note: ptr("half way")}, "claude:s1"); err != nil {
		t.Fatal(err)
	}
	p = catchup(t, s).Projects[0]
	if !near(p.WorkedSeconds, 40*time.Minute) || p.WaitedSeconds != 0 {
		t.Fatalf("ongoing work: worked %ds, waited %ds", p.WorkedSeconds, p.WaitedSeconds)
	}

	// What the human did themselves is not news to them.
	s.MarkCaughtUp(ctx, nil)
	if _, err := s.PatchProject(ctx, shop.Handle, gen.ProjectPatch{Theme: ptr("ocean")}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateNote(ctx, shop.Handle, gen.NoteCreate{Body: "carry on"}); err != nil {
		t.Fatal(err)
	}
	if c = catchup(t, s); len(c.Projects) != 0 {
		t.Fatalf("the human's own actions are listed as news: %+v", c.Projects)
	}
	_ = plan
}

func hookIn(t *testing.T, s *Service, session, event, root string, extra map[string]any) {
	t.Helper()
	native := map[string]any{"hook_event_name": event, "session_id": session, "cwd": root}
	for k, v := range extra {
		native[k] = v
	}
	mode := gen.Sync
	if _, err := s.HandleHook(ctx, "claude", gen.HookRequest{Native: native,
		Ctx: gen.HookContext{Cwd: root, Root: &root, Host: ptr("testhost"), User: ptr("root"), Mode: &mode}}); err != nil {
		t.Fatal(err)
	}
}

func stopNames(r gen.Rounds) []string {
	out := []string{}
	for _, st := range r.Stops {
		out = append(out, string(st.Kind)+" "+st.ProjectName+": "+st.Title)
	}
	return out
}

func TestRoundsGoThroughWhatNeedsTheHumanInOrder(t *testing.T) {
	s, clock := newTestService(t)
	project := func(path, name string) gen.Project {
		loc := "root@testhost:" + path
		res, err := s.EnsureProject(ctx, gen.ProjectEnsure{Location: &loc, Name: &name}, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.CreatePlan(ctx, res.Project.Handle, samplePlan(), "claude:s-"+strings.ToLower(name)); err != nil {
			t.Fatal(err)
		}
		return *res.Project
	}
	shop, app, docs, old := project("/opt/shop", "Shop"), project("/opt/app", "App"), project("/opt/docs", "Docs"), project("/opt/old", "Old")
	if r, _ := s.GetRounds(ctx); len(r.Stops) != 0 || r.Snoozed != 0 {
		t.Fatalf("nothing needs the human yet: %v", stopNames(r))
	}

	ask := func(p gen.Project, question string, blocking bool, item *string) gen.Decision {
		clock.advance(time.Minute)
		d, err := s.AskDecision(ctx, p.Handle, gen.DecisionCreate{Question: question, Blocking: &blocking, Item: item,
			Options: &[]gen.DecisionOption{{Key: "yes", Label: "Yes", Recommended: ptr(true)}, {Key: "no", Label: "No"}}}, "claude:s-"+strings.ToLower(p.Name))
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	later := ask(shop, "Nice to know?", false, nil)
	first := ask(app, "Which database?", true, ptr("M1/P1"))
	second := ask(shop, "Ship on Friday?", true, nil)
	ask(old, "Anyone there?", true, nil)
	if _, err := s.PatchProject(ctx, old.Handle, gen.ProjectPatch{Archived: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	// An agent waiting at a permission prompt, one that stopped with work left, one with work to review.
	hookIn(t, s, "s-shop", "SessionStart", "/opt/shop", nil)
	hookIn(t, s, "s-shop", "Notification", "/opt/shop", map[string]any{"notification_type": "permission_prompt", "message": "Claude needs your permission to use Bash"})
	hookIn(t, s, "s-docs", "SessionStart", "/opt/docs", nil)
	reportAs(t, s, docs.Handle, "M2", "done", "claude:s-docs")
	hookIn(t, s, "s-docs", "Stop", "/opt/docs", nil)
	reportAs(t, s, app.Handle, "M2", "review", "claude:s-app")
	clock.advance(5 * time.Minute)

	r, err := s.GetRounds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"question App: Which database?",
		"question Shop: Ship on Friday?",
		"question Shop: Nice to know?",
		"terminal Shop: Claude is waiting for you in the terminal",
		"idle Docs: Claude stopped with the plan unfinished",
		"review App: Refund flow",
	}
	if got := stopNames(r); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("order of stops:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	q := r.Stops[0]
	if q.Decision == nil || q.Decision.Id != first.Id || q.WaitingSeconds < 5*60 || q.Url != "/p/"+app.Handle+"/decisions?d="+first.Code ||
		q.ItemPath == nil || *q.ItemPath != "M1/P1" || q.Id != "decision:"+first.Id {
		t.Fatalf("question stop: %+v", q)
	}
	term := r.Stops[3]
	if term.Session == nil || term.Detail == nil || !strings.Contains(*term.Detail, "permission") || term.Agent == nil || *term.Agent != "claude" {
		t.Fatalf("terminal stop: %+v", term)
	}
	idle := r.Stops[4]
	if idle.Detail == nil || !strings.Contains(*idle.Detail, "1 of 2") || idle.Url != "/p/"+docs.Handle {
		t.Fatalf("idle stop: %+v %v", idle, idle.Detail)
	}
	rev := r.Stops[5]
	if rev.ItemPath == nil || *rev.ItemPath != "M2" || rev.WaitingSeconds < 5*60 || deref(rev.ItemRef, "") != "M2" || deref(rev.PlanCode, "") != "PL1" {
		t.Fatalf("review stop: %+v", rev)
	}

	// Snoozing leaves a question out for a while; it stays open and comes back by itself.
	d, err := s.SnoozeDecision(ctx, second.Id, 60)
	if err != nil || d.SnoozedUntil == nil || d.Status != gen.Open {
		t.Fatalf("snooze: %+v %v", d, err)
	}
	r, _ = s.GetRounds(ctx)
	if got := stopNames(r); len(got) != 5 || r.Snoozed != 1 || strings.Contains(strings.Join(got, "\n"), "Ship on Friday") {
		t.Fatalf("a snoozed question is still in the round: %v snoozed=%d", got, r.Snoozed)
	}
	clock.advance(61 * time.Minute)
	if r, _ = s.GetRounds(ctx); len(r.Stops) != 6 || r.Snoozed != 0 || r.Stops[1].Decision.Id != second.Id {
		t.Fatalf("the snooze did not end: %v", stopNames(r))
	}
	// Zero minutes ends a snooze at once.
	s.SnoozeDecision(ctx, later.Id, 600)
	if d, err = s.SnoozeDecision(ctx, later.Id, 0); err != nil || d.SnoozedUntil != nil {
		t.Fatalf("ending a snooze: %+v %v", d, err)
	}
	if r, _ = s.GetRounds(ctx); len(r.Stops) != 6 {
		t.Fatalf("after ending the snooze: %v", stopNames(r))
	}
	if _, err := s.SnoozeDecision(ctx, later.Id, -5); err == nil {
		t.Fatal("a negative snooze must be refused")
	}

	// Answering takes a question out of the round, and an answered one cannot be snoozed.
	if _, err := s.AnswerDecision(ctx, first.Id, gen.DecisionAnswer{Option: ptr("yes")}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SnoozeDecision(ctx, first.Id, 60); err == nil {
		t.Fatal("snoozing an answered question must fail")
	}
	// A project whose agent is asking something is not also listed as idle.
	hookIn(t, s, "s-app", "SessionStart", "/opt/app", nil)
	hookIn(t, s, "s-app", "Stop", "/opt/app", nil)
	ask(app, "And the cache?", true, nil)
	r, _ = s.GetRounds(ctx)
	for _, st := range r.Stops {
		if st.Kind == gen.Idle && st.ProjectName == "App" {
			t.Fatalf("a project with an open question is also listed as idle: %v", stopNames(r))
		}
	}
	// A finished plan leaves nothing to nudge.
	for _, item := range []string{"M1/P1", "M1/P2"} {
		report(t, s, docs.Handle, item, "done")
	}
	r, _ = s.GetRounds(ctx)
	for _, st := range r.Stops {
		if st.ProjectName == "Docs" {
			t.Fatalf("a project with its plan done is still in the round: %v", stopNames(r))
		}
	}
}

// An item the human's answer released is the human's doing, not news.
func TestCatchupLeavesOutWhatTheHumansAnswerSetInMotion(t *testing.T) {
	s, clock := newTestService(t)
	shop := mustProject(t, s, "/opt/shop")
	if _, err := s.CreatePlan(ctx, shop.Handle, samplePlan(), "claude:s1"); err != nil {
		t.Fatal(err)
	}
	report(t, s, shop.Handle, "M1/P1", "in_progress")
	dec, err := s.AskDecision(ctx, shop.Handle, gen.DecisionCreate{Question: "Keep the old table?", Item: ptr("M1/P1")}, "claude:s1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.MarkCaughtUp(ctx, nil); err != nil {
		t.Fatal(err)
	}
	clock.advance(20 * time.Minute)
	if _, err := s.AnswerDecision(ctx, dec.Id, gen.DecisionAnswer{Text: ptr("drop it")}); err != nil {
		t.Fatal(err)
	}
	if c := catchup(t, s); len(c.Projects) != 0 {
		t.Fatalf("the human's own answer is listed as news: %+v", c.Projects)
	}

	// The release still counts in the timeline: 20 minutes waited, then 10 worked.
	clock.advance(10 * time.Minute)
	if _, err := s.ReportProgress(ctx, shop.Handle, gen.ProgressReport{Item: "M1/P1", Note: ptr("going on")}, "claude:s1"); err != nil {
		t.Fatal(err)
	}
	c := catchup(t, s)
	if len(c.Projects) != 1 {
		t.Fatalf("the agent's report is news: %+v", c.Projects)
	}
	if p := c.Projects[0]; !near(p.WaitedSeconds, 20*time.Minute) || !near(p.WorkedSeconds, 10*time.Minute) {
		t.Fatalf("worked %ds (want 10 min), waited %ds (want 20 min)", p.WorkedSeconds, p.WaitedSeconds)
	}
}

// Work that was created already in progress counts from when it was created.
func TestCatchupCountsWorkFromWhenItWasCreated(t *testing.T) {
	s, clock := newTestService(t)
	shop := mustProject(t, s, "/opt/shop")
	if _, err := s.MarkCaughtUp(ctx, nil); err != nil {
		t.Fatal(err)
	}
	clock.advance(8 * time.Hour)
	plan := samplePlan()
	(*plan.Items)[1].Status = status("in_progress")
	if _, err := s.CreatePlan(ctx, shop.Handle, plan, "claude:s1"); err != nil {
		t.Fatal(err)
	}
	clock.advance(5 * time.Minute)
	c := catchup(t, s)
	if len(c.Projects) != 1 {
		t.Fatalf("the new plan is news: %+v", c.Projects)
	}
	if p := c.Projects[0]; !near(p.WorkedSeconds, 5*time.Minute) {
		t.Fatalf("worked %ds, want 5 min", p.WorkedSeconds)
	}
}

// A module finished, reopened and finished again is one module done.
func TestCatchupListsAModuleFinishedTwiceOnce(t *testing.T) {
	s, _ := newTestService(t)
	shop := mustProject(t, s, "/opt/shop")
	if _, err := s.CreatePlan(ctx, shop.Handle, samplePlan(), "claude:s1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MarkCaughtUp(ctx, nil); err != nil {
		t.Fatal(err)
	}
	for _, st := range []string{"done", "in_progress", "done"} {
		report(t, s, shop.Handle, "M2", st)
		report(t, s, shop.Handle, "M1/P1", st)
	}
	p := catchup(t, s).Projects[0]
	if len(p.ModulesDone) != 1 || p.ModulesDone[0].Path != "M2" || p.PhasesDone != 1 {
		t.Fatalf("modules done %+v, phases done %d; want M2 once and one phase", p.ModulesDone, p.PhasesDone)
	}
}

// "Still open" counts the questions asked since the marker, not every open one.
func TestCatchupCountsOpenQuestionsAmongThoseAsked(t *testing.T) {
	s, _ := newTestService(t)
	shop := mustProject(t, s, "/opt/shop")
	ask := func(q string) gen.Decision {
		d, err := s.AskDecision(ctx, shop.Handle, gen.DecisionCreate{Question: q}, "claude:s1")
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	ask("Asked before the marker?")
	if _, err := s.MarkCaughtUp(ctx, nil); err != nil {
		t.Fatal(err)
	}
	ask("Still open?")
	gone := ask("Withdrawn?")
	if _, err := s.WithdrawDecision(ctx, gone.Id, "claude:s1"); err != nil {
		t.Fatal(err)
	}
	p := catchup(t, s).Projects[0]
	if p.QuestionsAsked != 2 || p.QuestionsOpen != 1 {
		t.Fatalf("asked %d, open %d; want 2 asked, 1 of them open", p.QuestionsAsked, p.QuestionsOpen)
	}
}
