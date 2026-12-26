package core

import (
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// Which projects have an agent at work and which are silent is the server's word: every
// screen, and every reader of the API, groups them the same way.
func TestAProjectIsInProgressWhileAnAgentThereGivesSigns(t *testing.T) {
	const quiet = 16 * time.Minute
	cases := []struct {
		name string
		do   func(t *testing.T, s *Service, clock *fakeClock, p gen.Project)
		want gen.Presence
	}{
		{"nobody was ever there", func(*testing.T, *Service, *fakeClock, gen.Project) {}, gen.Silent},
		{"an agent works", func(t *testing.T, s *Service, _ *fakeClock, _ gen.Project) {
			hook(t, s, "claude", "UserPromptSubmit", "s1", "/opt/shop", nil, gen.Sync)
		}, gen.InProgress},
		{"an agent finished its turn a moment ago", func(t *testing.T, s *Service, clock *fakeClock, _ gen.Project) {
			hook(t, s, "codex", "SessionStart", "s1", "/opt/shop", nil, gen.Sync)
			clock.advance(5 * time.Minute)
		}, gen.InProgress},
		{"no sign for a quarter of an hour, though it never said goodbye", func(t *testing.T, s *Service, clock *fakeClock, _ gen.Project) {
			hook(t, s, "claude", "UserPromptSubmit", "s1", "/opt/shop", nil, gen.Sync)
			clock.advance(quiet)
		}, gen.Silent},
		{"it said goodbye", func(t *testing.T, s *Service, _ *fakeClock, _ gen.Project) {
			hook(t, s, "claude", "UserPromptSubmit", "s1", "/opt/shop", nil, gen.Sync)
			hook(t, s, "claude", "SessionEnd", "s1", "/opt/shop", map[string]any{"reason": "exit"}, gen.Sync)
		}, gen.Silent},
		{"it waits at its terminal for the human, however long", func(t *testing.T, s *Service, clock *fakeClock, _ gen.Project) {
			hook(t, s, "claude", "SessionStart", "s1", "/opt/shop", nil, gen.Sync)
			hook(t, s, "claude", "Notification", "s1", "/opt/shop", map[string]any{"notification_type": "permission_prompt", "message": "May I?"}, gen.Sync)
			clock.advance(3 * time.Hour)
		}, gen.InProgress},
		{"one of two is still there", func(t *testing.T, s *Service, clock *fakeClock, _ gen.Project) {
			hook(t, s, "claude", "SessionStart", "s1", "/opt/shop", nil, gen.Sync)
			clock.advance(quiet)
			hook(t, s, "codex", "SessionStart", "s2", "/opt/shop", nil, gen.Sync)
		}, gen.InProgress},
		{"an agent without a session reports", func(t *testing.T, s *Service, clock *fakeClock, p gen.Project) {
			if _, err := s.CreatePlan(ctx, p.Handle, samplePlan(), ""); err != nil {
				t.Fatal(err)
			}
			clock.advance(5 * time.Minute)
		}, gen.InProgress},
		{"one without a session reports, and another says goodbye after it", func(t *testing.T, s *Service, clock *fakeClock, p gen.Project) {
			if _, err := s.CreatePlan(ctx, p.Handle, samplePlan(), ""); err != nil {
				t.Fatal(err)
			}
			clock.advance(5 * time.Minute)
			hook(t, s, "claude", "SessionStart", "s1", "/opt/shop", nil, gen.Sync)
			hook(t, s, "claude", "SessionEnd", "s1", "/opt/shop", map[string]any{"reason": "exit"}, gen.Sync)
		}, gen.InProgress},
		{"an agent at home in another project reports here", func(t *testing.T, s *Service, clock *fakeClock, p gen.Project) {
			for _, project := range []string{mustProject(t, s, "root@/opt/blog").Handle, p.Handle} {
				if _, err := s.CreatePlan(ctx, project, samplePlan(), "claude:s9"); err != nil {
					t.Fatal(err)
				}
			}
			if sess, err := s.sessionByID(ctx, s.db, "claude:s9"); err != nil || sess.ProjectID == p.Id {
				t.Fatalf("its home stays the other project: %+v %v", sess, err)
			}
			clock.advance(5 * time.Minute)
		}, gen.InProgress},
		{"only the human did something", func(t *testing.T, s *Service, _ *fakeClock, p gen.Project) {
			if _, err := s.CreateNote(ctx, p.Handle, gen.NoteCreate{Body: "Are you there?"}); err != nil {
				t.Fatal(err)
			}
		}, gen.Silent},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, clock := newTestService(t)
			p := mustProject(t, s, "root@/opt/shop")
			clock.advance(24 * time.Hour) // registering it was a sign too
			c.do(t, s, clock, p)
			ps, err := s.ListProjects(ctx, false)
			if err != nil {
				t.Fatal(err)
			}
			for _, got := range ps {
				if got.Id == p.Id && got.Presence != c.want {
					t.Fatalf("presence = %s, want %s (sessions %+v)", got.Presence, c.want, got.Sessions)
				}
			}
		})
	}
}

func TestAnAgentThatKeepsALineOpenIsThereHoweverQuiet(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "root@/opt/shop")
	hook(t, s, "claude", "SessionStart", "s1", "/opt/shop", nil, gen.Sync)
	project, err := s.projectByRef(ctx, s.db, p.Handle)
	if err != nil {
		t.Fatal(err)
	}
	defer s.removeWaiter(project.ID, s.addWaiter(project.ID, "claude:s1", true))
	clock.advance(3 * time.Hour)
	got, err := s.GetProject(ctx, p.Handle)
	if err != nil {
		t.Fatal(err)
	}
	if got.Project.Presence != gen.InProgress {
		t.Fatalf("an agent on the line is not offline: %s", got.Project.Presence)
	}
}

func TestAProjectSaysWhenItLastHeardFromAnAgent(t *testing.T) {
	s, clock := newTestService(t)
	mustProject(t, s, "root@/opt/shop")
	clock.advance(time.Hour)
	hook(t, s, "claude", "UserPromptSubmit", "s1", "/opt/shop", nil, gen.Sync)
	before := clock.now()
	hook(t, s, "claude", "SessionEnd", "s1", "/opt/shop", map[string]any{"reason": "exit"}, gen.Sync)
	clock.advance(5 * time.Hour)
	ps, err := s.ListProjects(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	sign := ps[0].LastSignAt
	if sign == nil || sign.Before(before.Add(-time.Minute)) || sign.After(before.Add(time.Minute)) {
		t.Fatalf("last sign at %v, want about %v", sign, before)
	}
}
