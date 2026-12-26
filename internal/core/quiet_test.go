package core

import (
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// said is what the hook adds to the agent's context at an event, "" for nothing.
func said(t *testing.T, s *Service, event, session, cwd string) string {
	t.Helper()
	mode := gen.Sync
	res, err := s.HandleHook(ctx, "claude", gen.HookRequest{Native: map[string]any{"hook_event_name": event, "session_id": session, "cwd": cwd},
		Ctx: gen.HookContext{Cwd: cwd, Root: &cwd, Host: ptr("testhost"), User: ptr("root"), Mode: &mode}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Stdout == "" {
		return ""
	}
	return additionalContext(t, res, event)
}

func TestASessionThatGoesQuietOnTheBoardIsRemindedOnce(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	if _, err := s.CreatePlan(ctx, p.Handle, samplePlan(), "claude:s1"); err != nil {
		t.Fatal(err)
	}
	reportAs(t, s, p.Handle, "M2", "in_progress", "claude:s1")
	turn := func(session string) string {
		t.Helper()
		out := said(t, s, "UserPromptSubmit", session, "/opt/shop")
		clock.advance(time.Minute)
		hook(t, s, "claude", "Stop", session, "/opt/shop", nil, gen.Sync)
		return out
	}
	turns := func(n int, session string) {
		t.Helper()
		for i := 1; i <= n; i++ {
			if out := turn(session); out != "" {
				t.Fatalf("turn %d of %d says something: %s", i, n, out)
			}
		}
	}

	turns(8, "s1")
	out := turn("s1")
	mustSay(t, out, "[AIPM] No board update from this session for 8 turns.", "In progress on the board: Refund flow (M2)", "item_update")
	if strings.Contains(out, "\n") {
		t.Errorf("one line is enough: %q", out)
	}
	// Once, however long it stays quiet.
	turns(20, "s1")

	// What it reports starts the count anew; what another session or the human does, does not.
	reportAs(t, s, p.Handle, "M1/P1", "done", "claude:s1")
	turns(8, "s1")
	reportAs(t, s, p.Handle, "M1/P2", "done", "claude:s2")
	addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Look at the refunds"}, asHuman)
	if out := turn("s1"); !strings.Contains(out, "for 8 turns") {
		t.Errorf("others reported, this session did not: %q", out)
	}
	// A todo and a question are updates too.
	addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Write the release notes"}, Caller{Session: "claude:s1"})
	turns(8, "s1")
	mustSay(t, turn("s1"), "for 8 turns")
}

func TestALongTurnIsRemindedInTheMiddle(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	if _, err := s.CreatePlan(ctx, p.Handle, samplePlan(), "claude:s1"); err != nil {
		t.Fatal(err)
	}
	step := func(after time.Duration) string {
		t.Helper()
		clock.advance(after)
		return said(t, s, "PostToolBatch", "s1", "/opt/shop")
	}
	// The night before a turn does not count.
	said(t, s, "UserPromptSubmit", "s1", "/opt/shop")
	hook(t, s, "claude", "Stop", "s1", "/opt/shop", nil, gen.Sync)
	clock.advance(10 * time.Hour)
	if out := said(t, s, "UserPromptSubmit", "s1", "/opt/shop"); out != "" {
		t.Fatalf("the second turn: %q", out)
	}
	if out := step(29 * time.Minute); out != "" {
		t.Fatalf("not yet: %q", out)
	}
	mustSay(t, step(2*time.Minute), "No board update from this session for 31 minutes of work", `Nothing of the plan "Stripe migration" (PL1) is in progress`, "item_update")
	if out := step(3 * time.Hour); out != "" {
		t.Errorf("once: %q", out)
	}
	// An update in the turn starts the half hour anew.
	reportAs(t, s, p.Handle, "M2", "in_progress", "claude:s1")
	if out := step(20 * time.Minute); out != "" {
		t.Errorf("20 minutes after an update: %q", out)
	}
	mustSay(t, step(15*time.Minute), "for 35 minutes of work", "Refund flow (M2)")

	// The human stops a turn: no agent says so, and the pause that follows is no work.
	reportAs(t, s, p.Handle, "M2", "review", "claude:s1")
	clock.advance(12 * time.Hour)
	said(t, s, "UserPromptSubmit", "s1", "/opt/shop")
	if out := step(time.Minute); out != "" {
		t.Errorf("a minute into the turn: %q", out)
	}
}

func TestTheReminderFitsWhatTheBoardHas(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/blog")
	for i := 0; i < 8; i++ {
		said(t, s, "UserPromptSubmit", "s1", "/opt/blog")
	}
	out := said(t, s, "UserPromptSubmit", "s1", "/opt/blog")
	mustSay(t, out, "for 8 turns", "no plan in progress", "plan_submit")

	// It comes after what the human says, never instead of it.
	for i := 0; i < 8; i++ {
		said(t, s, "UserPromptSubmit", "s2", "/opt/blog")
	}
	if _, err := s.CreateNote(ctx, p.Handle, gen.NoteCreate{Body: "Use the blue one"}); err != nil {
		t.Fatal(err)
	}
	out = said(t, s, "UserPromptSubmit", "s2", "/opt/blog")
	if i, j := strings.Index(out, "Use the blue one"), strings.Index(out, "No board update"); i < 0 || j < i {
		t.Errorf("the note, then the reminder: %q", out)
	}
}

func TestWorkInAFolderThatIsNoProjectIsPointedOutOnce(t *testing.T) {
	s, _ := newTestService(t)
	quiet := func(n int, session, cwd string) {
		t.Helper()
		for i := 1; i <= n; i++ {
			if out := said(t, s, "UserPromptSubmit", session, cwd); out != "" {
				t.Fatalf("%s, turn %d: %s", cwd, i, out)
			}
		}
	}
	quiet(5, "s1", "/opt/tools")
	out := said(t, s, "UserPromptSubmit", "s1", "/opt/tools")
	mustSay(t, out, "[AIPM] This folder is not a project on the human's board", "project_open", "said once")
	quiet(30, "s1", "/opt/tools")
	// A scratch folder is no project, and nobody has to be told.
	quiet(30, "s2", "/tmp/try")
	quiet(30, "s3", "/private/tmp/try")

	// Registered, it counts like any project.
	if _, err := s.EnsureProject(ctx, gen.ProjectEnsure{Location: ptr("/opt/tools")}, "claude:s1"); err != nil {
		t.Fatal(err)
	}
	quiet(8, "s1", "/opt/tools")
	mustSay(t, said(t, s, "UserPromptSubmit", "s1", "/opt/tools"), "for 8 turns")
}

// A helper that the agent started reports nothing to the board: that is the agent's own job. Its
// hooks come under the session of the agent and must not use up its reminder.
func TestAHelperIsNotReminded(t *testing.T) {
	s, clock := newTestService(t)
	mustProject(t, s, "/opt/shop")
	helper := map[string]any{"agent_id": "a1b2c3", "agent_type": "general-purpose"}
	said(t, s, "UserPromptSubmit", "s1", "/opt/shop")
	clock.advance(31 * time.Minute)
	if res := hook(t, s, "claude", "PostToolBatch", "s1", "/opt/shop", helper, gen.Sync); res.Stdout != "" {
		t.Errorf("the helper is told: %s", res.Stdout)
	}
	mustSay(t, said(t, s, "PostToolBatch", "s1", "/opt/shop"), "for 31 minutes of work")

	// The turn is over; what a helper still does in the background is no turn of the agent's, also
	// when the hook of an older aipm does not say that it is a helper.
	said(t, s, "UserPromptSubmit", "s2", "/opt/shop")
	hook(t, s, "claude", "Stop", "s2", "/opt/shop", nil, gen.Sync)
	clock.advance(time.Hour)
	if out := said(t, s, "PostToolBatch", "s2", "/opt/shop"); out != "" {
		t.Errorf("after the turn: %q", out)
	}
	if slim, _ := SlimHook(helper); slim["agent_id"] != "a1b2c3" {
		t.Errorf("the hook has to say who calls: %v", slim)
	}
}

func TestWaitingForTheHumanIsNoWork(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	said(t, s, "UserPromptSubmit", "s1", "/opt/shop")
	hook(t, s, "claude", "Notification", "s1", "/opt/shop", map[string]any{"notification_type": "permission_prompt", "message": "May I?"}, gen.Sync)
	clock.advance(45 * time.Minute)
	if out := said(t, s, "PostToolBatch", "s1", "/opt/shop"); out != "" {
		t.Errorf("the human took 45 minutes to allow it: %q", out)
	}
	clock.advance(20 * time.Minute)
	if _, err := s.GetInbox(ctx, p.Handle, "claude:s1", time.Millisecond, "wait"); err != nil {
		t.Fatal(err)
	}
	clock.advance(20 * time.Minute)
	if out := said(t, s, "PostToolBatch", "s1", "/opt/shop"); out != "" {
		t.Errorf("20 minutes after it waited for an answer: %q", out)
	}
	clock.advance(11 * time.Minute)
	mustSay(t, said(t, s, "PostToolBatch", "s1", "/opt/shop"), "for 31 minutes of work")
}

// What the human says is for the agent they talk to. A helper would take it along to its own work,
// and the agent would never hear of it.
func TestAHelperTakesNoMessages(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	said(t, s, "UserPromptSubmit", "s1", "/opt/shop")
	if _, err := s.CreateNote(ctx, p.Handle, gen.NoteCreate{Body: "Use the blue one"}); err != nil {
		t.Fatal(err)
	}
	if res := hook(t, s, "claude", "PostToolBatch", "s1", "/opt/shop", map[string]any{"agent_id": "a1b2c3"}, gen.Sync); res.Stdout != "" {
		t.Errorf("the helper took the note: %s", res.Stdout)
	}
	mustSay(t, said(t, s, "PostToolBatch", "s1", "/opt/shop"), "Use the blue one")
}

// A message of the human wakes an idle session without a prompt: that is a turn like any other.
func TestATurnThatStartsWithAMessageIsRemindedToo(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	said(t, s, "UserPromptSubmit", "s1", "/opt/shop")
	hook(t, s, "claude", "Stop", "s1", "/opt/shop", nil, gen.Sync)
	woken := park(t, s, "s1")
	clock.advance(3 * time.Hour) // nobody worked
	if _, err := s.CreateNote(ctx, p.Handle, gen.NoteCreate{Body: "Go on with the refunds"}); err != nil {
		t.Fatal(err)
	}
	if res := <-woken; res.ExitCode != 2 {
		t.Fatalf("the note wakes it: %+v", res)
	}
	clock.advance(20 * time.Minute)
	// That it did not acknowledge the note is another matter.
	if out := said(t, s, "PostToolBatch", "s1", "/opt/shop"); strings.Contains(out, "No board update") {
		t.Errorf("after 20 minutes: %q", out)
	}
	clock.advance(20 * time.Minute)
	mustSay(t, said(t, s, "PostToolBatch", "s1", "/opt/shop"), "for 40 minutes of work")
}

// The waiter of the last pause is still parked while the agent works. What it hands over then
// starts no new turn.
func TestAMessageInTheMiddleOfATurnDoesNotStartTheTimeAnew(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	said(t, s, "UserPromptSubmit", "s1", "/opt/shop")
	hook(t, s, "claude", "Stop", "s1", "/opt/shop", nil, gen.Sync)
	woken := park(t, s, "s1")
	said(t, s, "UserPromptSubmit", "s1", "/opt/shop")
	clock.advance(25 * time.Minute)
	if _, err := s.CreateNote(ctx, p.Handle, gen.NoteCreate{Body: "Leave the refunds for later"}); err != nil {
		t.Fatal(err)
	}
	if res := <-woken; res.ExitCode != 2 {
		t.Fatalf("the waiter hands the note over: %+v", res)
	}
	clock.advance(15 * time.Minute)
	mustSay(t, said(t, s, "PostToolBatch", "s1", "/opt/shop"), "for 40 minutes of work")
}

func TestATurnThatStartsThroughTheCodexQueueIsRemindedToo(t *testing.T) {
	s, clock := newTestService(t)
	recordPushes(s, true)
	p := mustProject(t, s, "/opt/shop")
	codex := func(event string) string {
		t.Helper()
		return hook(t, s, "codex", event, "0199-aa", "/opt/shop", nil, gen.Sync).Stdout
	}
	codex("SessionStart")
	codex("UserPromptSubmit")
	codex("Stop")
	if _, err := s.CreateNote(ctx, p.Handle, gen.NoteCreate{Body: "Go on with the refunds"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		msgs, _ := s.ListMessages(ctx, p.Handle)
		return deref(msgs[0].DeliveredVia, "") == "codex-queue" && sessionState(t, s, "codex:0199-aa") == gen.SessionWorking
	})
	clock.advance(31 * time.Minute)
	mustSay(t, codex("PostToolUse"), "for 31 minutes of work")
}
