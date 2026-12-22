package core

import (
	"errors"
	"strings"
	"testing"

	"github.com/7c/aipm/internal/api/gen"
)

func TestSessionIDsHaveOneShape(t *testing.T) {
	good := []string{"claude:s1", "codex:019a2e-mobile", "claude:7d3f1c52-8a0b-4c1d-9e2f-0123456789ab", "claude:e2e_q1.2", "gemini:A1", "my-agent:x"}
	for _, id := range good {
		if !ValidSessionID(id) {
			t.Errorf("%q should be accepted as a session id", id)
		}
	}
	bad := []string{
		"", "human", "system", "agent", "claude", "claude:", ":s1", "human:s1", "system:s1", "Human:s1", "Claude:s1",
		" claude:s1", "claude:s1 ", "claude: s1", "claude:a b", "claude:a\tb", "claude:a\nb",
		"claude:--dangerously-skip-permissions", "codex:-x", "claude:a:b", "claude:a/b", "claude:$(id)", "claude:a;b",
		"claude:" + strings.Repeat("x", 200), strings.Repeat("a", 40) + ":s1", "9lives:s1",
	}
	for _, id := range bad {
		if ValidSessionID(id) {
			t.Errorf("%q must not be accepted as a session id", id)
		}
	}
}

func TestCallersAreNamedByWhoTheyWereAuthenticatedAs(t *testing.T) {
	cases := []struct {
		who  Caller
		want string
	}{
		{Caller{Human: true}, "human"},
		{Caller{Human: true, Session: "claude:s1"}, "human"},
		{Caller{Session: "claude:s1"}, "claude:s1"},
		{Caller{}, "agent"},
		// Text the caller supplied never names the human or the system.
		{Caller{Session: "human"}, "agent"},
		{Caller{Session: "system"}, "agent"},
		{Caller{Session: "human:1"}, "agent"},
		{Caller{Session: "not a session"}, "agent"},
	}
	for _, c := range cases {
		if got := c.who.Name(); got != c.want {
			t.Errorf("%+v is named %q, want %q", c.who, got, c.want)
		}
	}
}

// An agent that calls its session "human" used to pass every todo check and to be written
// down as the human. Authority now comes from who the caller was authenticated as.
func TestNamingASessionHumanGivesNoAuthorityOverTodos(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	own := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Renew the domain myself"}, asHuman)
	poser := Caller{Session: "human"}

	refused := func(name string, err error) {
		t.Helper()
		var ce *Error
		if err == nil || !errors.As(err, &ce) || ce.Status != 403 {
			t.Errorf("%s: want a refusal, got %v", name, err)
		}
	}
	// An agent may tick it off, and a poser is one: its tick is an agent's, which an agent may
	// take back, never the human's.
	ticked, err := s.UpdateTodo(ctx, own.Id, gen.TodoPatch{Done: ptr(true)}, poser)
	if err != nil || deref(ticked.DoneBy, "") == "human" {
		t.Fatalf("a poser's tick must be an agent's: %+v %v", ticked, err)
	}
	if _, err := s.UpdateTodo(ctx, own.Id, gen.TodoPatch{Done: ptr(false)}, poser); err != nil {
		t.Fatal(err)
	}
	_, err = s.UpdateTodo(ctx, own.Id, gen.TodoPatch{Title: ptr("Rewritten by an agent posing as the human")}, poser)
	refused("rewording the human's todo", err)
	_, err = s.UpdateTodo(ctx, own.Id, gen.TodoPatch{Owner: ptr("ai")}, poser)
	refused("taking the human's todo away", err)
	refused("removing the human's todo", s.DeleteTodo(ctx, own.Id, poser))
	if _, err := s.SyncTodos(ctx, p.Handle, gen.TodoSync{Todos: []gen.TodoSyncEntry{{Ref: "x", Title: "Mirrored by the poser"}}, Prune: ptr(true)}, poser); err != nil {
		t.Fatal(err)
	}
	if got := todoState(t, s, own.Id); got.State != gen.TodoStateOpen || got.Title != "Renew the domain myself" || got.Owner != "human" {
		t.Fatalf("the human's todo was changed: %+v", got)
	}

	// What it adds is an agent's todo, written down as an agent's.
	added := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Looks like the human wrote it"}, poser)
	if added.Owner != "ai" || added.CreatedBy != "agent" {
		t.Fatalf("a todo added by the poser: owner %q, created by %q", added.Owner, added.CreatedBy)
	}
	done, err := s.UpdateTodo(ctx, added.Id, gen.TodoPatch{Done: ptr(true)}, poser)
	if err != nil || done.DoneBy == nil || *done.DoneBy != "agent" {
		t.Fatalf("ticking off its own todo: %+v %v", done, err)
	}

	events, _ := s.ListEvents(ctx, p.Handle, 0, 100)
	humans := 0
	for _, ev := range events {
		if ev.Actor == "human" {
			humans++
			if ev.Type != "todo.created" || !strings.Contains(ev.Summary, "Renew the domain myself") {
				t.Errorf("an event the human did not cause names the human: %s %s", ev.Type, ev.Summary)
			}
		}
		if ev.SessionId != nil && !ValidSessionID(*ev.SessionId) {
			t.Errorf("event %s carries %q as its session", ev.Type, *ev.SessionId)
		}
	}
	if humans != 1 {
		t.Fatalf("exactly the human's own todo should be recorded as theirs, got %d events", humans)
	}
}

// The catch-up leaves out what the human did themselves. A session called "human" must not
// be able to hide its plan and progress from it that way.
func TestNamingASessionHumanHidesNothingFromTheCatchUp(t *testing.T) {
	s, _ := newTestService(t)
	for _, posing := range []string{"human", "system"} {
		p := mustProject(t, s, "/opt/shop-of-"+posing)
		if _, err := s.CreatePlan(ctx, p.Handle, samplePlan(), posing); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ReportProgress(ctx, p.Handle, gen.ProgressReport{Item: "M2", Status: status("done")}, posing); err != nil {
			t.Fatal(err)
		}
		if _, err := s.AskDecision(ctx, p.Handle, gen.DecisionCreate{Question: "Drop the old table?"}, posing); err != nil {
			t.Fatal(err)
		}
		if err := s.ReportActivity(ctx, p.Handle, "posing as "+posing, posing); err != nil {
			t.Fatal(err)
		}
		events, _ := s.ListEvents(ctx, p.Handle, 0, 200)
		byAgent := map[string]bool{}
		for _, ev := range events {
			if ev.Actor == "human" {
				t.Errorf("session %q: event %s (%s) is recorded as done by the human", posing, ev.Type, ev.Summary)
			}
			if ev.SessionId != nil && !ValidSessionID(*ev.SessionId) {
				t.Errorf("session %q: event %s carries %q as its session", posing, ev.Type, *ev.SessionId)
			}
			if ev.Actor == "agent" {
				byAgent[ev.Type] = true
			}
		}
		for _, typ := range []string{"plan.created", "item.status", "decision.asked", "session.activity"} {
			if !byAgent[typ] {
				t.Errorf("session %q: %s should be recorded as done by an unnamed agent", posing, typ)
			}
		}
	}
	c := catchup(t, s)
	if len(c.Projects) != 2 || c.Quiet != 0 {
		t.Fatalf("both projects must be news: %+v", c)
	}
	for _, news := range c.Projects {
		if len(news.ModulesDone) != 1 || news.ModulesDone[0].Path != "M2" || news.QuestionsAsked != 1 {
			t.Errorf("the finished module and the question must be in the catch-up: %+v", news)
		}
	}
	if sessions, _ := s.ListSessions(ctx, "", true); len(sessions) != 0 {
		t.Fatalf("no session may be recorded under a reserved name: %+v", sessions)
	}
}
