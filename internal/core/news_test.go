package core

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

func news(t *testing.T, s *Service, project string) gen.ProjectNews {
	t.Helper()
	n, err := s.GetProjectNews(ctx, project)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// newsLines says the news as lines: the address, "+" when it was added, and what became of it.
func newsLines(n gen.ProjectNews) []string {
	out := []string{}
	for _, it := range n.Items {
		line := it.PlanCode + "/" + it.Path
		if it.Added {
			line += " +"
		}
		if it.From != nil {
			line += fmt.Sprintf(" %s>%s", *it.From, it.Status)
		}
		if it.Note != nil {
			line += " note:" + *it.Note
		}
		if len(it.Questions) > 0 {
			line += " asked:" + strings.Join(it.Questions, ",")
		}
		out = append(out, line)
	}
	return out
}

func wantNews(t *testing.T, n gen.ProjectNews, want ...string) {
	t.Helper()
	if got := newsLines(n); !slices.Equal(got, want) {
		t.Fatalf("news:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

func TestNewsNameEveryModuleAndPhaseThatAgentsChanged(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	plan, err := s.CreatePlan(ctx, p.Handle, samplePlan(), "claude:s1")
	if err != nil {
		t.Fatal(err)
	}
	wantNews(t, news(t, s, p.Handle), "PL1/M1 +", "PL1/M1/P1 +", "PL1/M1/P2 +", "PL1/M2 +")

	if _, err := s.MarkCaughtUp(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if n := news(t, s, p.Handle); len(n.Items) != 0 || len(n.Questions) != 0 || n.Since == nil {
		t.Fatalf("nothing is news right after: %+v", n)
	}

	clock.advance(time.Hour)
	report(t, s, p.Handle, "M1/P1", "in_progress")
	report(t, s, p.Handle, "M1/P1", "done")
	// There and back again is no news, a note is.
	report(t, s, p.Handle, "M1/P2", "in_progress")
	report(t, s, p.Handle, "M1/P2", "todo")
	if _, err := s.ReportProgress(ctx, p.Handle, gen.ProgressReport{Item: "M2", Note: ptr("The sandbox is ready")}, "claude:s1"); err != nil {
		t.Fatal(err)
	}
	more := samplePlan()
	*more.Items = append(*more.Items, gen.ItemInput{Ref: "M3", Title: "Cut over"})
	if _, err := s.SyncItems(ctx, plan.Id, gen.ItemsSync{Items: *more.Items}, "claude:s1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AskDecision(ctx, p.Handle, gen.DecisionCreate{Question: "Refund to the card only?", Item: ptr("M2")}, "claude:s1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AskDecision(ctx, p.Handle, gen.DecisionCreate{Question: "Which sandbox account?", Blocking: ptr(false)}, "claude:s1"); err != nil {
		t.Fatal(err)
	}

	n := news(t, s, p.Handle)
	wantNews(t, n,
		"PL1/M1 todo>in_progress",
		"PL1/M1/P1 todo>done",
		"PL1/M2 todo>waiting_decision note:The sandbox is ready asked:D1",
		"PL1/M3 +")
	if len(n.Questions) != 2 || n.Questions[0].Code != "D1" || deref(n.Questions[0].ItemPath, "") != "M2" || n.Questions[1].Code != "D2" || n.Questions[1].ItemPath != nil {
		t.Fatalf("questions asked: %+v", n.Questions)
	}
	for _, it := range n.Items {
		if it.Seq <= n.SinceSeq || it.Seq > n.Seq || it.Title == "" || it.PlanTitle != "Stripe migration" {
			t.Fatalf("an item says what it is and by which event it changed last: %+v (seen %d, latest %d)", it, n.SinceSeq, n.Seq)
		}
	}
}

func TestWhatTheHumanDidIsNoNews(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	if _, err := s.CreatePlan(ctx, p.Handle, samplePlan(), "claude:s1"); err != nil {
		t.Fatal(err)
	}
	report(t, s, p.Handle, "M2", "in_progress")
	d, err := s.AskDecision(ctx, p.Handle, gen.DecisionCreate{Question: "Refund to the card only?", Item: ptr("M2")}, "claude:s1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.MarkCaughtUp(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AnswerDecision(ctx, d.Id, gen.DecisionAnswer{Text: ptr("Yes")}); err != nil {
		t.Fatal(err)
	}
	wantNews(t, news(t, s, p.Handle)) // the answer released the work: the human did that
	report(t, s, p.Handle, "M2", "done")
	// Where it stood when they looked, not where their own answer brought it.
	wantNews(t, news(t, s, p.Handle), "PL1/M2 waiting_decision>done")
}

// Accepting the last open phase finishes its module, and the last module its plan: that is the
// human's doing as well.
func TestWhatFollowsFromAnAcceptIsNoNews(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	plan, err := s.CreatePlan(ctx, p.Handle, gen.PlanCreate{Title: "Refunds", Items: &[]gen.ItemInput{
		{Ref: "M1", Title: "Checkout page", Children: &[]gen.ItemInput{{Ref: "P1", Title: "Retry logic"}, {Ref: "P2", Title: "Total"}}}}}, "claude:s1")
	if err != nil {
		t.Fatal(err)
	}
	report(t, s, p.Handle, "M1/P1", "done")
	report(t, s, p.Handle, "M1/P2", "review")
	if _, err := s.MarkCaughtUp(ctx, nil); err != nil {
		t.Fatal(err)
	}
	plan, _ = s.GetPlan(ctx, plan.Id)
	phase := plan.Items[0].Children[1]
	if _, err := s.ReviewItem(ctx, phase.Id, true, ""); err != nil {
		t.Fatal(err)
	}
	plan, _ = s.GetPlan(ctx, plan.Id)
	if plan.Items[0].Status != "done" || plan.Status != "done" {
		t.Fatalf("the module and the plan are done: %s, %s", plan.Items[0].Status, plan.Status)
	}
	wantNews(t, news(t, s, p.Handle))
	if c := catchup(t, s); len(c.Projects) != 0 {
		t.Fatalf("nor for the catch-up: %+v", c.Projects)
	}
	// An agent opens it again: that is news. The module stands where it stood when they looked.
	report(t, s, p.Handle, "M1/P1", "in_progress")
	wantNews(t, news(t, s, p.Handle), "PL1/M1/P1 done>in_progress")
}

func TestNewsOfOtherPlansComeAfterThoseOfTheCurrentOne(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	if _, err := s.CreatePlan(ctx, p.Handle, samplePlan(), "claude:s1"); err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{"M1/P1", "M1/P2"} {
		report(t, s, p.Handle, m, "done")
	}
	if _, err := s.MarkCaughtUp(ctx, nil); err != nil {
		t.Fatal(err)
	}
	report(t, s, p.Handle, "M2", "done")
	next := gen.PlanCreate{Title: "Faster search", Items: &[]gen.ItemInput{{Ref: "M1", Title: "Index the names"}}}
	if _, err := s.CreatePlan(ctx, p.Handle, next, "claude:s1"); err != nil {
		t.Fatal(err)
	}
	wantNews(t, news(t, s, p.Handle), "PL2/M1 +", "PL1/M2 todo>done")
}

func TestTheHumanCanBeCaughtUpWithOneProjectAlone(t *testing.T) {
	s, clock := newTestService(t)
	shop, docs := mustProject(t, s, "/opt/shop"), mustProject(t, s, "/opt/docs")
	for _, p := range []gen.Project{shop, docs} {
		if _, err := s.CreatePlan(ctx, p.Handle, samplePlan(), "claude:s1"); err != nil {
			t.Fatal(err)
		}
	}
	seen := news(t, s, shop.Handle).Seq
	report(t, s, shop.Handle, "M2", "done")

	c, err := s.MarkProjectCaughtUp(ctx, shop.Handle, &seen)
	if err != nil {
		t.Fatal(err)
	}
	// What came after the human looked is still news, and the other project is as it was.
	if len(c.Projects) != 2 || c.Since != nil || c.SinceSeq != 0 {
		t.Fatalf("catch-up: %+v", c)
	}
	wantNews(t, news(t, s, shop.Handle), "PL1/M2 todo>done")
	if n := news(t, s, docs.Handle); len(n.Items) != 4 {
		t.Fatalf("the other project keeps its news: %+v", n.Items)
	}

	clock.advance(time.Hour)
	if c, err = s.MarkProjectCaughtUp(ctx, shop.Handle, nil); err != nil || len(c.Projects) != 1 || c.Projects[0].Handle != docs.Handle || c.Quiet != 1 {
		t.Fatalf("catch-up: %+v %v", c, err)
	}
	// The marker never moves back, and work is counted from when the project was looked at.
	if c, err = s.MarkProjectCaughtUp(ctx, shop.Handle, &seen); err != nil || len(c.Projects) != 1 {
		t.Fatalf("catch-up: %+v %v", c, err)
	}
	report(t, s, shop.Handle, "M1/P1", "in_progress")
	clock.advance(10 * time.Minute)
	for _, cp := range catchup(t, s).Projects {
		if cp.Handle == shop.Handle && (!near(cp.WorkedSeconds, 10*time.Minute) || len(cp.ModulesDone) != 0) {
			t.Fatalf("only what came since: %+v", cp)
		}
	}
	// Being caught up with everything holds for every project.
	if c, err = s.MarkCaughtUp(ctx, nil); err != nil || len(c.Projects) != 0 {
		t.Fatalf("catch-up: %+v %v", c, err)
	}
	wantNews(t, news(t, s, shop.Handle))
	if _, err := s.MarkProjectCaughtUp(ctx, "0xfff", nil); !isNotFound(err) {
		t.Fatalf("a project that is not there: %v", err)
	}
}
