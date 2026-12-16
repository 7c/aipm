package core

import (
	"testing"

	"github.com/7c/aipm/internal/api/gen"
)

func TestTheBoardHoldsEveryProjectsCurrentPlanWithItsOpenDecisions(t *testing.T) {
	s, _ := newTestService(t)
	blog := mustProject(t, s, "/opt/blog")
	shop := mustProject(t, s, "/opt/shop")
	mustProject(t, s, "/opt/empty") // no plan: not on the board
	old := mustProject(t, s, "/opt/old")

	blogPlan := gen.PlanCreate{Title: "Comments", Items: &[]gen.ItemInput{{Ref: "M1", Title: "Comment form"}}}
	if _, err := s.CreatePlan(ctx, blog.Handle, blogPlan, "claude:b"); err != nil {
		t.Fatal(err)
	}
	shopPlan, err := s.CreatePlan(ctx, shop.Handle, samplePlan(), "claude:s")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreatePlan(ctx, old.Handle, samplePlan(), "claude:o"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PatchProject(ctx, old.Handle, gen.ProjectPatch{Archived: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	ask := func(question string) gen.Decision {
		t.Helper()
		d, err := s.AskDecision(ctx, shop.Handle, gen.DecisionCreate{Question: question, Item: ptr("M2"),
			Options: &[]gen.DecisionOption{{Key: "yes", Label: "Yes"}, {Key: "no", Label: "No"}}}, "claude:s")
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	answered := ask("Keep the v1 refunds?")
	if _, err := s.AnswerDecision(ctx, answered.Id, gen.DecisionAnswer{Option: ptr("no")}); err != nil {
		t.Fatal(err)
	}
	open := ask("Refund in full or in part?")

	board, err := s.Board(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var handles []string
	for _, bp := range board.Projects {
		handles = append(handles, bp.Project.Handle)
	}
	// What needs the human first, as on the home screen; no empty and no archived projects.
	if len(handles) != 2 || handles[0] != shop.Handle || handles[1] != blog.Handle {
		t.Fatalf("board projects = %v, want shop (%s) then blog (%s)", handles, shop.Handle, blog.Handle)
	}
	got := board.Projects[0]
	if got.Plan.Id != shopPlan.Id || len(got.Plan.Items) != 2 || len(got.Plan.Items[0].Children) != 2 {
		t.Fatalf("shop's plan should come with all its items: %+v", got.Plan)
	}
	if len(got.Decisions) != 1 || got.Decisions[0].Id != open.Id {
		t.Fatalf("only the open decision belongs on the board: %+v", got.Decisions)
	}
	if blogDecisions := board.Projects[1].Decisions; blogDecisions == nil || len(blogDecisions) != 0 {
		t.Fatalf("a project without questions has an empty list, not another project's: %#v", blogDecisions)
	}
}

func TestTheBoardIsEmptyWithoutPlans(t *testing.T) {
	s, _ := newTestService(t)
	mustProject(t, s, "/opt/shop")
	board, err := s.Board(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if board.Projects == nil || len(board.Projects) != 0 {
		t.Fatalf("board.Projects = %#v, want an empty list", board.Projects)
	}
}
