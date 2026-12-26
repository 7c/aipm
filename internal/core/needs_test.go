package core

import (
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// What `aipm line` shows is what Home counts under "Needs you".
func TestWhatNeedsTheHumanByProject(t *testing.T) {
	s, clock := newTestService(t)
	if n, err := s.Needs(ctx); err != nil || n.Total != 0 || n.Projects == nil || len(n.Projects) != 0 {
		t.Fatalf("nothing: %+v %v", n, err)
	}
	shop, blog := mustProject(t, s, "/opt/shop"), mustProject(t, s, "/opt/blog")
	mustProject(t, s, "/opt/quiet")
	ask := func(project, question string) gen.Decision {
		t.Helper()
		d, err := s.AskDecision(ctx, project, gen.DecisionCreate{Question: question}, "claude:s1")
		if err != nil {
			t.Fatal(err)
		}
		clock.advance(time.Minute)
		return d
	}
	first := ask(blog.Handle, "Which photo on top?")
	ask(shop.Handle, "Keep the old table?")
	ask(shop.Handle, "Ship on Friday?")
	hook(t, s, "claude", "SessionStart", "s9", "/opt/shop", nil, gen.Sync)
	hook(t, s, "claude", "Notification", "s9", "/opt/shop", map[string]any{"notification_type": "permission_prompt"}, gen.Sync)

	n, err := s.Needs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n.Total != 4 || len(n.Projects) != 2 {
		t.Fatalf("two questions and a terminal in one, a question in the other: %+v", n)
	}
	if p := n.Projects[0]; p.Handle != shop.Handle || p.Id != shop.Id || p.Name != shop.Name || p.Count != 3 {
		t.Errorf("the one with the most first: %+v", p)
	}
	if p := n.Projects[1]; p.Handle != blog.Handle || p.Count != 1 {
		t.Errorf("then the other: %+v", p)
	}
	if _, err := s.SnoozeDecision(ctx, first.Id, 60); err != nil {
		t.Fatal(err)
	}
	o, err := s.Overview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	n, _ = s.Needs(ctx)
	if want := len(o.Decisions) + len(o.Waiting) + 1; n.Total != want {
		t.Errorf("as many as Home says (%d): %d", want, n.Total)
	}
}
