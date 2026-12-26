package core

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(time.Millisecond) // keep timestamps strictly increasing
	return c.t
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func newTestService(t *testing.T) (*Service, *fakeClock) {
	t.Helper()
	clock := &fakeClock{t: time.Date(2026, 11, 19, 9, 0, 0, 0, time.UTC)}
	s, err := Open(Options{DataDir: t.TempDir(), Version: "test", Now: clock.now})
	if err != nil {
		t.Fatal(err)
	}
	s.Host = "testhost"
	s.HookWait = 2 * time.Second
	s.Linger = 10 * time.Millisecond
	t.Cleanup(func() { s.Close() })
	return s, clock
}

var ctx = context.Background()

func mustProject(t *testing.T, s *Service, loc string) gen.Project {
	t.Helper()
	res, err := s.EnsureProject(ctx, gen.ProjectEnsure{Location: &loc}, "")
	if err != nil {
		t.Fatal(err)
	}
	return *res.Project
}

func status(v string) *gen.ItemStatus { st := gen.ItemStatus(v); return &st }

func samplePlan() gen.PlanCreate {
	return gen.PlanCreate{
		Title: "Stripe migration",
		Goal:  ptr("Move billing to the new Stripe API"),
		Items: &[]gen.ItemInput{
			{Ref: "M1", Title: "Schema changes", Children: &[]gen.ItemInput{
				{Ref: "P1", Title: "Add customer table"},
				{Ref: "P2", Title: "Backfill customers"},
			}},
			{Ref: "M2", Title: "Refund flow", Summary: ptr("Refunds go through the new API")},
		},
	}
}

func TestParseLocation(t *testing.T) {
	cases := []struct{ in, want string }{
		{"root@/opt/something", "root@testhost:/opt/something"},
		{"root@1.2.3.4@/opt/remote", "root@1.2.3.4:/opt/remote"},
		{"root@1.2.3.4:/opt/remote/", "root@1.2.3.4:/opt/remote"},
		{"/Users/a/proj", "me@testhost:/Users/a/proj"},
		{"build1:/srv/x", "me@build1:/srv/x"},
		{"dev@MacBook.local:/w/../w/app", "dev@macbook:/w/app"},
	}
	for _, c := range cases {
		got, err := ParseLocation(c.in, "me", "testhost")
		if err != nil {
			t.Errorf("%q: %v", c.in, err)
			continue
		}
		if got.String() != c.want {
			t.Errorf("%q: got %q want %q", c.in, got.String(), c.want)
		}
	}
	for _, bad := range []string{"", "root@host", "relative/path"} {
		if _, err := ParseLocation(bad, "me", "h"); err == nil {
			t.Errorf("%q: expected an error", bad)
		}
	}
}

func TestEnsureProjectIsIdempotentAndCoversSubdirectories(t *testing.T) {
	s, _ := newTestService(t)
	a := mustProject(t, s, "root@/opt/shop")
	if !regexp.MustCompile(`^0x[0-9a-f]{3,4}$`).MatchString(a.Handle) {
		t.Fatalf("handle %q is not like 0x995", a.Handle)
	}
	if a.Name != "shop" || a.Location != "root@testhost:/opt/shop" {
		t.Fatalf("unexpected project %+v", a)
	}
	again, err := s.EnsureProject(ctx, gen.ProjectEnsure{Location: ptr("root@/opt/shop")}, "")
	if err != nil || again.Created || again.Project.Handle != a.Handle {
		t.Fatalf("second ensure should return the same project: %+v %v", again, err)
	}
	sub, err := s.EnsureProject(ctx, gen.ProjectEnsure{Path: ptr("/opt/shop/api/v2")}, "")
	if err != nil || sub.Created || sub.Project.Handle != a.Handle {
		t.Fatalf("a subdirectory belongs to the containing project: %+v %v", sub, err)
	}
	lookup, err := s.EnsureProject(ctx, gen.ProjectEnsure{Path: ptr("/opt/other"), Create: ptr(false)}, "")
	if err != nil || lookup.Created || lookup.Project != nil {
		t.Fatalf("lookup without create must not create: %+v %v", lookup, err)
	}
	if a.Attention != gen.AttentionEmpty {
		t.Fatalf("new project attention = %s", a.Attention)
	}
}

func TestPlanRejectsItemsWithoutHumanTitles(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	for _, title := range []string{"", "M3", "m3", "P8", "Phase 3", "M-20", "3.1"} {
		_, err := s.CreatePlan(ctx, p.Handle, gen.PlanCreate{Title: "Plan", Items: &[]gen.ItemInput{{Ref: "M3", Title: title}}}, "")
		if err == nil {
			t.Errorf("title %q should be rejected", title)
		}
	}
	dup := gen.PlanCreate{Title: "Plan", Items: &[]gen.ItemInput{{Ref: "M1", Title: "Schema"}, {Ref: "m1", Title: "Other"}}}
	if _, err := s.CreatePlan(ctx, p.Handle, dup, ""); err == nil {
		t.Error("duplicate sibling refs should be rejected")
	}
	if _, err := s.CreatePlan(ctx, p.Handle, gen.PlanCreate{Title: " "}, ""); err == nil {
		t.Error("a plan needs a title")
	}
}

func TestProgressTimingAndRollups(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	plan, err := s.CreatePlan(ctx, p.Handle, samplePlan(), "claude:s1")
	if err != nil {
		t.Fatal(err)
	}
	if plan.Code != "PL1" || plan.Status != gen.Planned || plan.Progress.Total != 2 || len(plan.Items) != 2 || len(plan.Items[0].Children) != 2 {
		t.Fatalf("unexpected plan %+v", plan)
	}
	if plan.Items[0].Children[1].Path != "M1/P2" || plan.Items[0].Children[1].Depth != 2 {
		t.Fatalf("unexpected child %+v", plan.Items[0].Children[1])
	}

	if _, err := s.ReportProgress(ctx, p.Handle, gen.ProgressReport{Item: "M1/P1", Status: status("in_progress")}, "claude:s1"); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetPlan(ctx, plan.Id)
	if got.Status != gen.Active || got.Items[0].Status != gen.ItemStatusInProgress {
		t.Fatalf("starting a phase should start its module and the plan: plan=%s module=%s", got.Status, got.Items[0].Status)
	}
	proj, _ := s.GetProject(ctx, p.Handle)
	if proj.Project.Now == nil || *proj.Project.Now != "Schema changes (M1) › Add customer table (P1)" {
		t.Fatalf("now line = %v", proj.Project.Now)
	}

	clock.advance(90 * time.Second)
	item, err := s.ReportProgress(ctx, p.Handle, gen.ProgressReport{Item: "p1", Status: status("done"), Note: ptr("table created")}, "claude:s1")
	if err != nil {
		t.Fatal(err)
	}
	if item.ActiveSeconds != 90 || item.FinishedAt == nil || item.Note == nil || *item.Note != "table created" {
		t.Fatalf("timing or note wrong: %+v", item)
	}
	if _, err := s.ReportProgress(ctx, p.Handle, gen.ProgressReport{Item: "M1.P2", Status: status("done")}, "claude:s1"); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetPlan(ctx, plan.Id)
	if got.Items[0].Status != gen.ItemStatusDone || got.Progress.Done != 1 {
		t.Fatalf("module should finish when all phases are done: %+v", got.Items[0])
	}
	if _, err := s.ReportProgress(ctx, p.Handle, gen.ProgressReport{Item: "M2", Status: status("done")}, "claude:s1"); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetPlan(ctx, plan.Id)
	if got.Status != gen.Done || got.Progress.Done != 2 {
		t.Fatalf("plan should be done: %s %+v", got.Status, got.Progress)
	}
	if _, err := s.ReportProgress(ctx, p.Handle, gen.ProgressReport{Item: "M9", Status: status("done")}, ""); err == nil {
		t.Fatal("unknown item should fail")
	}
	if _, err := s.ReportProgress(ctx, p.Handle, gen.ProgressReport{Item: "M2", Status: status("finished")}, ""); err == nil {
		t.Fatal("unknown status should fail")
	}
}

// A module that nobody has begun is "not started" in every text. "todo" stays what is stored
// and sent; as a word it would be taken for an entry on the todo list.
func TestNothingCallsAnItemTodo(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	if _, err := s.CreatePlan(ctx, p.Handle, samplePlan(), "claude:s1"); err != nil {
		t.Fatal(err)
	}
	for _, st := range []string{"in_progress", "todo"} {
		if _, err := s.ReportProgress(ctx, p.Handle, gen.ProgressReport{Item: "M2", Status: status(st)}, "claude:s1"); err != nil {
			t.Fatal(err)
		}
	}
	events, err := s.ListEvents(ctx, p.Handle, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	said := false
	for _, e := range events {
		said = said || strings.HasSuffix(e.Summary, "(M2) is now not started")
		if strings.Contains(e.Summary, "is now todo") {
			t.Errorf("the activity says %q", e.Summary)
		}
	}
	if !said {
		t.Error("the activity should say that the module is now not started")
	}
	text, err := s.StatusText(ctx, p.Handle)
	if err != nil || !strings.Contains(text, "- [not started] ") || strings.Contains(text, "[todo]") {
		t.Errorf("status for agents: %v\n%s", err, text)
	}
}

func TestSyncItemsUpsertsAndPrunes(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	plan, _ := s.CreatePlan(ctx, p.Handle, samplePlan(), "")
	got, err := s.SyncItems(ctx, plan.Id, gen.ItemsSync{Prune: ptr(true), Items: []gen.ItemInput{
		{Ref: "M1", Title: "Schema changes, revised"},
		{Ref: "M3", Title: "Cutover"},
	}}, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Items) != 2 || got.Items[0].Title != "Schema changes, revised" || got.Items[1].Ref != "M3" || len(got.Items[0].Children) != 0 {
		t.Fatalf("unexpected items after sync: %+v", got.Items)
	}
}

func TestDecisionLifecycle(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	plan, _ := s.CreatePlan(ctx, p.Handle, samplePlan(), "claude:s1")
	s.ReportProgress(ctx, p.Handle, gen.ProgressReport{Item: "M2", Status: status("in_progress")}, "claude:s1")

	d, err := s.AskDecision(ctx, p.Handle, gen.DecisionCreate{
		Question: "Keep Stripe v1 webhooks?",
		Item:     ptr("M2"),
		Options:  &[]gen.DecisionOption{{Key: "keep", Label: "Keep v1"}, {Key: "drop", Label: "Drop v1", Recommended: ptr(true)}},
	}, "claude:s1")
	if err != nil {
		t.Fatal(err)
	}
	if d.Code != "D1" || d.Status != gen.Open || d.ItemPath == nil || *d.ItemPath != "M2" || d.AskedBy == nil || *d.AskedBy != "claude:s1" {
		t.Fatalf("unexpected decision %+v", d)
	}
	got, _ := s.GetPlan(ctx, plan.Id)
	if got.Items[1].Status != gen.ItemStatusWaitingDecision || len(got.Items[1].OpenDecisions) != 1 || got.Items[1].OpenDecisions[0] != "D1" {
		t.Fatalf("blocked item should wait on the decision: %+v", got.Items[1])
	}
	ov, _ := s.Overview(ctx)
	if len(ov.Decisions) != 1 || ov.Projects[0].Attention != gen.AttentionNeedsYou || ov.Projects[0].OpenDecisions != 1 {
		t.Fatalf("overview should show the open decision: %+v", ov)
	}

	if _, err := s.AnswerDecision(ctx, d.Id, gen.DecisionAnswer{}); err == nil {
		t.Fatal("empty answer should fail")
	}
	if _, err := s.AnswerDecision(ctx, d.Id, gen.DecisionAnswer{Option: ptr("nope")}); err == nil {
		t.Fatal("unknown option should fail")
	}
	clock.advance(5 * time.Minute)
	ans, err := s.AnswerDecision(ctx, d.Id, gen.DecisionAnswer{Option: ptr("drop"), Text: ptr("no v1 customers left")})
	if err != nil {
		t.Fatal(err)
	}
	if ans.Status != gen.Answered || ans.Delivery == nil || ans.Delivery.Status != gen.Queued {
		t.Fatalf("answer should queue a message: %+v", ans)
	}
	if _, err := s.AnswerDecision(ctx, d.Id, gen.DecisionAnswer{Option: ptr("keep")}); err == nil {
		t.Fatal("answering twice should conflict")
	}
	got, _ = s.GetPlan(ctx, plan.Id)
	if got.Items[1].Status != gen.ItemStatusInProgress || got.Items[1].WaitingSeconds != 300 {
		t.Fatalf("item should return to its previous status with waiting time recorded: %+v", got.Items[1])
	}

	inbox, err := s.GetInbox(ctx, p.Handle, "claude:s1", 0, "pull")
	if err != nil {
		t.Fatal(err)
	}
	if len(inbox.Messages) != 1 || !strings.Contains(inbox.Text, "Drop v1") || !strings.Contains(inbox.Text, "no v1 customers left") ||
		!strings.Contains(inbox.Text, "Refund flow (M2)") || !strings.Contains(inbox.Text, "D1") {
		t.Fatalf("inbox text should carry the answer in full: %q", inbox.Text)
	}
	after, _ := s.GetDecision(ctx, d.Id)
	if after.Delivery.Status != gen.Delivered || *after.Delivery.Via != "pull" || *after.Delivery.Session != "claude:s1" {
		t.Fatalf("delivery trail wrong: %+v", after.Delivery)
	}
	left, err := s.AckInbox(ctx, p.Handle, []string{inbox.Messages[0].Id}, "", "claude:s1")
	if err != nil || len(left.Messages) != 0 {
		t.Fatalf("ack should empty the inbox: %+v %v", left, err)
	}
	after, _ = s.GetDecision(ctx, d.Id)
	if after.Delivery.Status != gen.Acked {
		t.Fatalf("decision should show acknowledged: %+v", after.Delivery)
	}
	msgs, _ := s.ListMessages(ctx, p.Handle)
	if len(msgs) != 1 || len(msgs[0].Attempts) != 1 || msgs[0].Attempts[0].Mechanism != "pull" {
		t.Fatalf("message should keep its delivery attempts: %+v", msgs)
	}
}

func TestWithdrawDecisionReleasesItem(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	plan, _ := s.CreatePlan(ctx, p.Handle, samplePlan(), "")
	d, _ := s.AskDecision(ctx, p.Handle, gen.DecisionCreate{Question: "Which region?", Item: ptr("M2")}, "")
	w, err := s.WithdrawDecision(ctx, p.Handle+"/"+d.Code, "")
	if err != nil || w.Status != gen.Withdrawn {
		t.Fatalf("withdraw failed: %+v %v", w, err)
	}
	got, _ := s.GetPlan(ctx, plan.Id)
	if got.Items[1].Status != gen.ItemStatusTodo {
		t.Fatalf("item should be released: %s", got.Items[1].Status)
	}
}

func TestInboxWaitReturnsWhenTheHumanAnswers(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	d, _ := s.AskDecision(ctx, p.Handle, gen.DecisionCreate{Question: "Ship on Friday?"}, "claude:s1")

	type result struct {
		inbox gen.Inbox
		err   error
	}
	done := make(chan result, 1)
	go func() {
		in, err := s.GetInbox(ctx, p.Handle, "claude:s1", 5*time.Second, "wait")
		done <- result{in, err}
	}()
	waitFor(t, func() bool { return s.Listening("claude:s1") })
	if _, err := s.AnswerDecision(ctx, d.Id, gen.DecisionAnswer{Text: ptr("yes, ship it")}); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-done:
		if r.err != nil || len(r.inbox.Messages) != 1 || !strings.Contains(r.inbox.Text, "yes, ship it") {
			t.Fatalf("wait should return the answer: %+v %v", r.inbox, r.err)
		}
		if r.inbox.Messages[0].DeliveredVia == nil || *r.inbox.Messages[0].DeliveredVia != "wait" {
			t.Fatalf("delivery should be recorded as wait: %+v", r.inbox.Messages[0])
		}
	case <-time.After(3 * time.Second):
		t.Fatal("wait did not return after the answer")
	}

	start := time.Now()
	empty, err := s.GetInbox(ctx, p.Handle, "claude:s1", 150*time.Millisecond, "wait")
	if err != nil || len(empty.Messages) != 0 || time.Since(start) < 100*time.Millisecond {
		t.Fatalf("wait with nothing new should time out empty: %+v %v", empty, err)
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not reached in time")
}

func hook(t *testing.T, s *Service, agent, event, session, cwd string, extra map[string]any, mode gen.HookContextMode) gen.HookResponse {
	t.Helper()
	native := map[string]any{"hook_event_name": event, "session_id": session, "cwd": cwd}
	for k, v := range extra {
		native[k] = v
	}
	res, err := s.HandleHook(ctx, agent, gen.HookRequest{Native: native,
		Ctx: gen.HookContext{Cwd: cwd, Root: ptr("/opt/shop"), Host: ptr("testhost"), User: ptr("root"), Mode: &mode}})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func hookOutput(t *testing.T, res gen.HookResponse) map[string]any {
	t.Helper()
	out := map[string]any{}
	if strings.TrimSpace(res.Stdout) == "" {
		return out
	}
	if err := json.Unmarshal([]byte(res.Stdout), &out); err != nil {
		t.Fatalf("hook stdout is not JSON: %q", res.Stdout)
	}
	return out
}

func additionalContext(t *testing.T, res gen.HookResponse, event string) string {
	t.Helper()
	out := hookOutput(t, res)
	hs, _ := out["hookSpecificOutput"].(map[string]any)
	if hs == nil {
		return ""
	}
	if hs["hookEventName"] != event {
		t.Fatalf("hookEventName = %v, want %s", hs["hookEventName"], event)
	}
	text, _ := hs["additionalContext"].(string)
	return text
}

func TestClaudeHookLifecycleAndDeliveryLadder(t *testing.T) {
	s, _ := newTestService(t)

	// A session in an unregistered directory is recorded but gets no injected context.
	res := hook(t, s, "claude", "SessionStart", "s1", "/opt/shop", map[string]any{"source": "startup"}, gen.Sync)
	if res.ExitCode != 0 || strings.TrimSpace(res.Stdout) != "" {
		t.Fatalf("untracked session should get no output: %+v", res)
	}
	ov, _ := s.Overview(ctx)
	if len(ov.UntrackedSessions) != 1 || ov.UntrackedSessions[0].Id != "claude:s1" {
		t.Fatalf("untracked session should be listed: %+v", ov.UntrackedSessions)
	}

	// Registering the project adopts the running session.
	p := mustProject(t, s, "root@/opt/shop")
	s.CreatePlan(ctx, p.Handle, samplePlan(), "claude:s1")
	s.ReportProgress(ctx, p.Handle, gen.ProgressReport{Item: "M2", Status: status("in_progress")}, "claude:s1")
	sessions, _ := s.ListSessions(ctx, p.Handle, false)
	if len(sessions) != 1 || sessions[0].ProjectHandle == nil || *sessions[0].ProjectHandle != p.Handle {
		t.Fatalf("session should be adopted by the project: %+v", sessions)
	}

	// Session start in a tracked project injects where things stand.
	res = hook(t, s, "claude", "SessionStart", "s1", "/opt/shop/api", map[string]any{"source": "resume"}, gen.Sync)
	text := additionalContext(t, res, "SessionStart")
	if !strings.Contains(text, "personal data") || !strings.Contains(text, "credentials") {
		t.Errorf("a session that starts is not told to keep private data out: %s", text)
	}
	for _, want := range []string{p.Handle, "shop", "Stripe migration", "Refund flow (M2)"} {
		if !strings.Contains(text, want) {
			t.Fatalf("session start context should mention %q:\n%s", want, text)
		}
	}

	res = hook(t, s, "claude", "UserPromptSubmit", "s1", "/opt/shop", map[string]any{"prompt": "go on"}, gen.Sync)
	if strings.TrimSpace(res.Stdout) != "" {
		t.Fatalf("nothing pending, nothing to inject: %q", res.Stdout)
	}
	if st := sessionState(t, s, "claude:s1"); st != gen.SessionWorking {
		t.Fatalf("state after prompt = %s", st)
	}

	// Rung 1: a pending answer blocks the stop and becomes the reason to continue.
	d, _ := s.AskDecision(ctx, p.Handle, gen.DecisionCreate{Question: "Keep v1 webhooks?", Item: ptr("M2")}, "claude:s1")
	s.AnswerDecision(ctx, d.Id, gen.DecisionAnswer{Text: ptr("drop them")})
	res = hook(t, s, "claude", "Stop", "s1", "/opt/shop", map[string]any{"stop_hook_active": false}, gen.Sync)
	out := hookOutput(t, res)
	if out["decision"] != "block" || !strings.Contains(out["reason"].(string), "drop them") {
		t.Fatalf("stop should be blocked with the answer: %q", res.Stdout)
	}
	// The agent was about to stop; the reason must read as the human's next request, not as a
	// remark from a hook (a real Codex session ignored the bare note and stopped anyway).
	if !strings.HasPrefix(out["reason"].(string), StopGateLead) {
		t.Fatalf("the gate should introduce the message as the human's next request: %q", out["reason"])
	}
	got, _ := s.GetDecision(ctx, d.Id)
	if got.Delivery.Status != gen.Delivered || *got.Delivery.Via != "stop-gate" {
		t.Fatalf("delivery should be recorded as stop-gate: %+v", got.Delivery)
	}

	// The same message is not delivered again at later checkpoints.
	res = hook(t, s, "claude", "Stop", "s1", "/opt/shop", map[string]any{"stop_hook_active": true}, gen.Sync)
	if strings.TrimSpace(res.Stdout) != "" {
		t.Fatalf("second stop should pass: %q", res.Stdout)
	}
	if st := sessionState(t, s, "claude:s1"); st != gen.SessionIdle {
		t.Fatalf("state after stop = %s", st)
	}

	// Reporting progress on the unblocked item acknowledges the answer.
	s.ReportProgress(ctx, p.Handle, gen.ProgressReport{Item: "M2", Status: status("done")}, "claude:s1")
	got, _ = s.GetDecision(ctx, d.Id)
	if got.Delivery.Status != gen.Acked {
		t.Fatalf("acting on the item should acknowledge the answer: %+v", got.Delivery)
	}

	// Rung 2: a note is injected mid-turn after a tool batch.
	note, err := s.CreateNote(ctx, p.Handle, gen.NoteCreate{Body: "Please also update the changelog", Item: ptr("M1")})
	if err != nil {
		t.Fatal(err)
	}
	res = hook(t, s, "claude", "PostToolBatch", "s1", "/opt/shop", nil, gen.Sync)
	text = additionalContext(t, res, "PostToolBatch")
	if !strings.Contains(text, "update the changelog") || !strings.Contains(text, "Schema changes (M1)") || !strings.Contains(text, note.Id) {
		t.Fatalf("note should be injected with its item and id:\n%s", text)
	}

	// After compaction the unacknowledged note is repeated so it is not lost.
	res = hook(t, s, "claude", "SessionStart", "s1", "/opt/shop", map[string]any{"source": "compact"}, gen.Sync)
	if text = additionalContext(t, res, "SessionStart"); !strings.Contains(text, "update the changelog") {
		t.Fatalf("unacknowledged note should be repeated after compaction:\n%s", text)
	}

	res = hook(t, s, "claude", "Notification", "s1", "/opt/shop", map[string]any{"notification_type": "permission_prompt", "message": "Claude needs your permission to use Bash"}, gen.Sync)
	if st := sessionState(t, s, "claude:s1"); st != gen.SessionAttention {
		t.Fatalf("permission prompt should flag attention, got %s", st)
	}
	hook(t, s, "claude", "SessionEnd", "s1", "/opt/shop", map[string]any{"reason": "exit"}, gen.Sync)
	if st := sessionState(t, s, "claude:s1"); st != gen.SessionEnded {
		t.Fatalf("state after end = %s", st)
	}
}

func sessionState(t *testing.T, s *Service, id string) gen.SessionState {
	t.Helper()
	all, err := s.ListSessions(ctx, "", true)
	if err != nil {
		t.Fatal(err)
	}
	for _, sess := range all {
		if sess.Id == id {
			return sess.State
		}
	}
	t.Fatalf("session %s not found", id)
	return ""
}

func TestIdleWakeHookWaiter(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "root@/opt/shop")
	hook(t, s, "claude", "SessionStart", "s1", "/opt/shop", nil, gen.Sync)

	// Rung 3: the waiter armed at turn end wakes the idle session when a note arrives.
	done := make(chan gen.HookResponse, 1)
	go func() { done <- hook(t, s, "claude", "Stop", "s1", "/opt/shop", nil, gen.Wait) }()
	waitFor(t, func() bool { return s.Listening("claude:s1") })
	sessions, _ := s.ListSessions(ctx, p.Handle, false)
	if !sessions[0].Listening {
		t.Fatal("session should be shown as listening")
	}
	note, _ := s.CreateNote(ctx, p.Handle, gen.NoteCreate{Body: "Stop and run the tests"})
	select {
	case res := <-done:
		if res.ExitCode != 2 || !strings.Contains(res.Stderr, "Stop and run the tests") || res.Retry {
			t.Fatalf("waiter should wake with exit code 2 and the note on stderr: %+v", res)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("waiter did not wake")
	}
	msgs, _ := s.ListMessages(ctx, p.Handle)
	if msgs[0].Id != note.Id || msgs[0].DeliveredVia == nil || *msgs[0].DeliveredVia != "idle-wake" {
		t.Fatalf("delivery should be recorded as idle-wake: %+v", msgs[0])
	}

	// A newer waiter for the same session replaces the old one, which exits quietly.
	first := make(chan gen.HookResponse, 1)
	go func() { first <- hook(t, s, "claude", "Stop", "s1", "/opt/shop", nil, gen.Wait) }()
	waitFor(t, func() bool { return s.Listening("claude:s1") })
	time.Sleep(20 * time.Millisecond)
	second := make(chan gen.HookResponse, 1)
	go func() { second <- hook(t, s, "claude", "Stop", "s1", "/opt/shop", nil, gen.Wait) }()
	select {
	case res := <-first:
		if res.ExitCode != 0 || res.Retry {
			t.Fatalf("replaced waiter should exit quietly: %+v", res)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("old waiter was not replaced")
	}
	// With nothing to deliver the waiter asks to be called again.
	select {
	case res := <-second:
		if res.ExitCode != 0 || !res.Retry {
			t.Fatalf("idle waiter should ask to retry: %+v", res)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("waiter did not time out")
	}
	waitFor(t, func() bool { return !s.Listening("claude:s1") })
}

func TestAnswerGoesToAnotherSessionWhenTheAskerHasEnded(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "root@/opt/shop")
	hook(t, s, "claude", "SessionStart", "old", "/opt/shop", nil, gen.Sync)
	d, _ := s.AskDecision(ctx, p.Handle, gen.DecisionCreate{Question: "Which database?"}, "claude:old")

	// While the asker is alive, a different session does not take its answer.
	hook(t, s, "codex", "SessionStart", "other", "/opt/shop", nil, gen.Sync)
	s.AnswerDecision(ctx, d.Id, gen.DecisionAnswer{Text: ptr("Postgres 17")})
	res := hook(t, s, "codex", "UserPromptSubmit", "other", "/opt/shop", nil, gen.Sync)
	if strings.Contains(res.Stdout, "Postgres 17") {
		t.Fatalf("answer should wait for the session that asked: %q", res.Stdout)
	}

	hook(t, s, "claude", "SessionEnd", "old", "/opt/shop", nil, gen.Sync)
	clock.advance(time.Hour)
	res = hook(t, s, "claude", "SessionStart", "new", "/opt/shop", map[string]any{"source": "startup"}, gen.Sync)
	if text := additionalContext(t, res, "SessionStart"); !strings.Contains(text, "Postgres 17") {
		t.Fatalf("a new session should receive the answer once the asker has ended:\n%s", text)
	}
}

func TestCodexStopHookContinuesWithTheMessage(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "root@/opt/shop")
	hook(t, s, "codex", "SessionStart", "t1", "/opt/shop", nil, gen.Sync)
	s.CreateNote(ctx, p.Handle, gen.NoteCreate{Body: "Use the staging database"})
	res := hook(t, s, "codex", "Stop", "t1", "/opt/shop", map[string]any{"stop_hook_active": false}, gen.Sync)
	out := hookOutput(t, res)
	if out["decision"] != "block" || !strings.Contains(out["reason"].(string), "staging database") {
		t.Fatalf("codex stop should continue with the note: %q", res.Stdout)
	}
	sessions, _ := s.ListSessions(ctx, p.Handle, false)
	if len(sessions) != 1 || sessions[0].Agent != gen.Codex || sessions[0].Id != "codex:t1" {
		t.Fatalf("unexpected sessions: %+v", sessions)
	}
}

func TestResolveAgentShorthand(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	plan := gen.PlanCreate{Title: "Stripe migration", Items: &[]gen.ItemInput{
		{Ref: "M20", Title: "Billing webhooks", Children: &[]gen.ItemInput{
			{Ref: "P8", Title: "Retry logic"}, {Ref: "P9", Title: "Dead letter queue"},
		}},
		{Ref: "M21", Title: "Cutover"},
	}}
	if _, err := s.CreatePlan(ctx, p.Handle, plan, ""); err != nil {
		t.Fatal(err)
	}
	s.AskDecision(ctx, p.Handle, gen.DecisionCreate{Question: "Keep v1 webhooks?"}, "")

	titles := func(q, project string) []string {
		res, err := s.Resolve(ctx, q, project)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, m := range res.Matches {
			out = append(out, string(m.Kind)+":"+m.Title+"@"+m.Address)
		}
		return out
	}
	expect := func(q, project string, want ...string) {
		t.Helper()
		got := strings.Join(titles(q, project), " | ")
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("resolve(%q) = %s; missing %s", q, got, w)
			}
		}
	}
	h := p.Handle
	expect("P8-9 of M20", "", "item:Retry logic@"+h+"/M20/P8", "item:Dead letter queue@"+h+"/M20/P9")
	expect(h+"/M20/P8", "", "item:Retry logic@"+h+"/M20/P8")
	expect("P8-9 of "+h+"/M20", "", "item:Retry logic@"+h+"/M20/P8", "item:Dead letter queue@"+h+"/M20/P9")
	expect(h+"/M20 P9", "", "item:Dead letter queue@"+h+"/M20/P9")
	expect("m20 p9", "", "item:Dead letter queue@"+h+"/M20/P9")
	expect("M20", h, "item:Billing webhooks@"+h+"/M20")
	expect(h, "", "project:shop@"+h)
	expect(h+" D1", "", "decision:Keep v1 webhooks?@"+h+"/D1")
	expect("PL1", "", "plan:Stripe migration@"+h+"/PL1")
	expect("dead letter", "", "item:Dead letter queue@"+h+"/M20/P9")

	res, _ := s.Resolve(ctx, h+"/M20/P8", "")
	if len(res.Matches) == 0 || res.Matches[0].Url != "/p/"+h+"?plan=PL1&item=M20%2FP8" {
		t.Fatalf("item url = %+v", res.Matches)
	}
	if got := titles("zzz-nothing", ""); len(got) != 0 {
		t.Fatalf("nonsense should resolve to nothing: %v", got)
	}
}

// The roadmap copies a reference to a module or phase for the human to paste into the chat, such
// as "Retry logic (P8) of Billing webhooks (M20), AIPM 0x995/PL1/M20/P8". An agent that looks it
// up, the address alone or the whole line, finds that item first, also in a plan that is not the
// current one and when another plan has an item with the same ref.
func TestAReferenceCopiedFromTheRoadmapFindsItsItem(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	h := p.Handle
	plan := gen.PlanCreate{Title: "Stripe migration", Items: &[]gen.ItemInput{
		{Ref: "M20", Title: "Billing webhooks", Children: &[]gen.ItemInput{
			{Ref: "P8", Title: "Retry logic"}, {Ref: "P9", Title: "Dead letter queue"},
		}},
	}}
	if _, err := s.CreatePlan(ctx, h, plan, ""); err != nil {
		t.Fatal(err)
	}
	later := gen.PlanCreate{Title: "Shop launch", Items: &[]gen.ItemInput{
		{Ref: "M20", Title: "Payments", Children: &[]gen.ItemInput{{Ref: "P8", Title: "Card form"}}},
		{Ref: "Setup", Title: "Accounts and keys", Children: &[]gen.ItemInput{{Ref: "S2b", Title: "Staging key"}}},
	}}
	if _, err := s.CreatePlan(ctx, h, later, ""); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ ref, url string }{
		{"Retry logic (P8) of Billing webhooks (M20), AIPM " + h + "/PL1/M20/P8", "plan=PL1&item=M20%2FP8"},
		{h + "/PL1/M20/P8", "plan=PL1&item=M20%2FP8"},
		{"Billing webhooks (M20), AIPM " + h + "/PL1/M20", "plan=PL1&item=M20"},
		{"Card form (P8) of Payments (M20), AIPM " + h + "/PL2/M20/P8", "plan=PL2&item=M20%2FP8"},
		{"Payments (M20), AIPM " + h + "/PL2/M20", "plan=PL2&item=M20"},
		// A ref is any short word without spaces or slashes.
		{"Staging key (S2b) of Accounts and keys (Setup), AIPM " + h + "/PL2/Setup/S2b", "plan=PL2&item=Setup%2FS2b"},
		{"Accounts and keys (Setup), AIPM " + h + "/PL2/Setup.", "plan=PL2&item=Setup"},
	} {
		res, err := s.Resolve(ctx, c.ref, "")
		if err != nil || len(res.Matches) == 0 {
			t.Errorf("resolve(%q): nothing (%v)", c.ref, err)
			continue
		}
		if first := res.Matches[0]; first.Kind != gen.ResolveMatchKindItem || !strings.HasSuffix(first.Url, "?"+c.url) {
			t.Errorf("resolve(%q) finds first %s %q at %s, want the item at %s", c.ref, first.Kind, first.Title, first.Url, c.url)
		}
	}
}

// The address in a copied reference is read letter for letter: the project by its handle, the
// plan by its code, the item by its path. Refs may be numbers, repeat along a path, look like a
// decision code or a stopword, or hold dots and dashes; the human may type punctuation right
// after the reference, paste two, or ask about a project the agent did not name.
func TestACopiedReferenceIsReadLetterForLetter(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	h := p.Handle
	s.AskDecision(ctx, h, gen.DecisionCreate{Question: "Which queue should we use?"}, "")
	first := gen.PlanCreate{Title: "Stripe migration", Items: &[]gen.ItemInput{
		{Ref: "M20", Title: "Billing webhooks", Children: &[]gen.ItemInput{{Ref: "P8", Title: "Retry logic"}, {Ref: "P9", Title: "Dead letter queue"}}},
	}}
	numbers := gen.PlanCreate{Title: "Odd refs", Items: &[]gen.ItemInput{
		{Ref: "1", Title: "Foundations", Children: &[]gen.ItemInput{{Ref: "1", Title: "Set up repo"}, {Ref: "2", Title: "Add CI"}}},
		{Ref: "2", Title: "Features", Children: &[]gen.ItemInput{{Ref: "1", Title: "Login page"}, {Ref: "2", Title: "Profile page"}}},
		{Ref: "M1", Title: "Mod one", Children: &[]gen.ItemInput{{Ref: "P1", Title: "Phase one", Children: &[]gen.ItemInput{{Ref: "P1", Title: "Sub phase one"}}}}},
		{Ref: "D1", Title: "Design pass", Children: &[]gen.ItemInput{{Ref: "P8", Title: "Design retry"}}},
		{Ref: "plan", Title: "Planning work"},
		{Ref: "M9", Title: "Odd names", Children: &[]gen.ItemInput{{Ref: "1.1", Title: "First dotted"}, {Ref: "own-key", Title: "Hyphen word"}, {Ref: "P1-2", Title: "Hyphen range ref"}, {Ref: "P1", Title: "Plain P1"}, {Ref: "P2", Title: "Plain P2"}}},
		{Ref: "M3", Title: "Port AIPM " + h + "/M3 to the new host", Children: &[]gen.ItemInput{{Ref: "P3", Title: "Copy the data"}}},
	}}
	for _, plan := range []gen.PlanCreate{first, numbers} {
		if _, err := s.CreatePlan(ctx, h, plan, ""); err != nil {
			t.Fatal(err)
		}
	}
	other := mustProject(t, s, "/opt/blog")
	if _, err := s.CreatePlan(ctx, other.Handle, gen.PlanCreate{Title: "Comments", Items: &[]gen.ItemInput{
		{Ref: "M20", Title: "Comment form", Children: &[]gen.ItemInput{{Ref: "P8", Title: "Spam check"}}},
	}}, ""); err != nil {
		t.Fatal(err)
	}

	urls := func(q, project string) []string {
		t.Helper()
		res, err := s.Resolve(ctx, q, project)
		if err != nil {
			t.Fatalf("resolve(%q): %v", q, err)
		}
		var out []string
		for _, m := range res.Matches {
			out = append(out, m.Url)
		}
		return out
	}
	item := func(handle, plan, path string) string {
		return "/p/" + handle + "?plan=" + plan + "&item=" + url.QueryEscape(path)
	}
	for _, c := range []struct{ q, project, want string }{
		{"Add CI (2) of Foundations (1), AIPM " + h + "/PL2/1/2", "", item(h, "PL2", "1/2")},
		{"Foundations (1), AIPM " + h + "/PL2/1", "", item(h, "PL2", "1")},
		{"Set up repo (1) of Foundations (1), AIPM " + h + "/PL2/1/1", "", item(h, "PL2", "1/1")},
		{"Profile page (2) of Features (2), AIPM " + h + "/PL2/2/2", "", item(h, "PL2", "2/2")},
		{"Sub phase one (P1) of Phase one (P1) of Mod one (M1), AIPM " + h + "/PL2/M1/P1/P1", "", item(h, "PL2", "M1/P1/P1")},
		{"Design retry (P8) of Design pass (D1), AIPM " + h + "/PL2/D1/P8", "", item(h, "PL2", "D1/P8")},
		{"Planning work (plan), AIPM " + h + "/PL2/plan", "", item(h, "PL2", "plan")},
		{"First dotted (1.1) of Odd names (M9), AIPM " + h + "/PL2/M9/1.1", "", item(h, "PL2", "M9/1.1")},
		{"Hyphen word (own-key) of Odd names (M9), AIPM " + h + "/PL2/M9/own-key", "", item(h, "PL2", "M9/own-key")},
		{"Hyphen range ref (P1-2) of Odd names (M9), AIPM " + h + "/PL2/M9/P1-2", "", item(h, "PL2", "M9/P1-2")},
		{"Copy the data (P3) of Port AIPM " + h + "/M3 to the new host (M3), AIPM " + h + "/PL2/M3/P3", "", item(h, "PL2", "M3/P3")},
		// Written around by the human.
		{"Is Retry logic (P8) of Billing webhooks (M20), AIPM " + h + "/PL1/M20/P8?", "", item(h, "PL1", "M20/P8")},
		{"Retry logic (P8) of Billing webhooks (M20), AIPM " + h + "/PL1/M20/P8!", "", item(h, "PL1", "M20/P8")},
		{"`Retry logic (P8) of Billing webhooks (M20), AIPM " + h + "/PL1/M20/P8`", "", item(h, "PL1", "M20/P8")},
		{"“Retry logic (P8) of Billing webhooks (M20), AIPM " + h + "/PL1/M20/P8”", "", item(h, "PL1", "M20/P8")},
		{"(see Retry logic (P8) of Billing webhooks (M20), AIPM " + h + "/PL1/M20/P8).", "", item(h, "PL1", "M20/P8")},
		{"aipm " + h + "/pl1/m20/p8", "", item(h, "PL1", "M20/P8")},
		// The bare address with its plan, as the docs list it.
		{h + "/PL2/1/2", "", item(h, "PL2", "1/2")},
		// The reference names its project; an agent that looks it up in its own finds the right one.
		{"Retry logic (P8) of Billing webhooks (M20), AIPM " + h + "/PL1/M20/P8", other.Handle, item(h, "PL1", "M20/P8")},
	} {
		got := urls(c.q, c.project)
		if len(got) == 0 || got[0] != c.want {
			t.Errorf("resolve(%q, %q) = %v, want %s first", c.q, c.project, got, c.want)
		}
	}

	// Two references in one message: both, and nothing else.
	two := "Retry logic (P8) of Billing webhooks (M20), AIPM " + h + "/PL1/M20/P8 and Dead letter queue (P9) of Billing webhooks (M20), AIPM " + h + "/PL1/M20/P9"
	if got := urls(two, ""); len(got) != 2 || !slices.Contains(got, item(h, "PL1", "M20/P8")) || !slices.Contains(got, item(h, "PL1", "M20/P9")) {
		t.Errorf("two references: %v", got)
	}
	// The same one twice is one.
	twice := "Retry logic (P8) of Billing webhooks (M20), AIPM " + h + "/PL1/M20/P8, AIPM " + h + "/PL1/M20/P8"
	if got := urls(twice, ""); len(got) != 1 || got[0] != item(h, "PL1", "M20/P8") {
		t.Errorf("one reference twice: %v", got)
	}
	// A decision keeps its address, also when an item has the same ref.
	if got := urls(h+"/D1", ""); len(got) == 0 || got[0] != "/p/"+h+"/decisions?d=D1" {
		t.Errorf("decision address: %v", got)
	}
	// An address that names nothing is read as shorthand: written by hand without its plan, it
	// still finds the item of the plan that is not the current one.
	if got := urls("Retry logic (P8) of Billing webhooks (M20), AIPM "+h+"/M20/P8", ""); len(got) == 0 || got[0] != item(h, "PL1", "M20/P8") {
		t.Errorf("a hand-written address without its plan: %v", got)
	}
}

// A match says where its item is, so the palette can act on it without reading addresses: the
// code of its plan (also when the address leaves it out), its path, and the modules and phases
// it sits in, nearest first.
func TestResolveGivesThePlanPathAndParentsOfAnItem(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	h := p.Handle
	if _, err := s.CreatePlan(ctx, h, gen.PlanCreate{Title: "Stripe migration", Items: &[]gen.ItemInput{
		{Ref: "M20", Title: "Billing webhooks", Children: &[]gen.ItemInput{{Ref: "P8", Title: "Retry logic"}}},
		{Ref: "M6", Title: "Webhook handlers", Children: &[]gen.ItemInput{
			{Ref: "P2", Title: "Retry the handlers", Children: &[]gen.ItemInput{{Ref: "S1", Title: "Write the test"}}},
		}},
	}}, ""); err != nil {
		t.Fatal(err)
	}
	first := func(q string) gen.ResolveMatch {
		t.Helper()
		res, err := s.Resolve(ctx, q, "")
		if err != nil || len(res.Matches) == 0 {
			t.Fatalf("resolve(%q): %+v %v", q, res, err)
		}
		return res.Matches[0]
	}
	names := func(m gen.ResolveMatch) string {
		if m.Parents == nil {
			return "<none>"
		}
		var out []string
		for _, n := range *m.Parents {
			out = append(out, n.Title+" ("+n.Ref+")")
		}
		return strings.Join(out, " < ")
	}
	m := first("M20 P8")
	if deref(m.PlanCode, "") != "PL1" || deref(m.ItemPath, "") != "M20/P8" || names(m) != "Billing webhooks (M20)" {
		t.Errorf("a phase: %s %s %s", deref(m.PlanCode, ""), deref(m.ItemPath, ""), names(m))
	}
	if m = first(h + "/M20"); deref(m.ItemPath, "") != "M20" || m.Parents == nil || len(*m.Parents) != 0 {
		t.Errorf("a module sits in nothing: %s %s", deref(m.ItemPath, ""), names(m))
	}
	if m = first(h + "/M6/P2/S1"); names(m) != "Retry the handlers (P2) < Webhook handlers (M6)" {
		t.Errorf("a step, nearest parent first: %s", names(m))
	}
	if m = first("PL1"); m.Kind != gen.ResolveMatchKindPlan || deref(m.PlanCode, "") != "PL1" || m.ItemPath != nil {
		t.Errorf("a plan: %+v", m)
	}
	// Another plan becomes the current one: a reference to the first still says which plan.
	if _, err := s.CreatePlan(ctx, h, gen.PlanCreate{Title: "Shop launch", Items: &[]gen.ItemInput{{Ref: "M20", Title: "Payments", Status: ptr(gen.ItemStatus("in_progress"))}}}, ""); err != nil {
		t.Fatal(err)
	}
	if m = first("Retry logic (P8) of Billing webhooks (M20), AIPM " + h + "/PL1/M20/P8"); deref(m.PlanCode, "") != "PL1" || deref(m.ItemPath, "") != "M20/P8" {
		t.Errorf("a reference to a plan that is not the current one: %+v", m)
	}
	// So that the human is told which plan it is in, by its title: the address alone says only PL1.
	if deref(m.PlanTitle, "") != "Stripe migration" || deref(m.PlanCurrent, true) {
		t.Errorf("an item of a plan that is not the current one names that plan: %q current=%v", deref(m.PlanTitle, ""), deref(m.PlanCurrent, true))
	}
	if m = first("M20"); deref(m.PlanCode, "") != "PL2" || m.Address != h+"/M20" {
		t.Errorf("the current plan's item has its plan too, though the address leaves it out: %+v", m)
	}
	if deref(m.PlanTitle, "") != "Shop launch" || !deref(m.PlanCurrent, false) {
		t.Errorf("an item of the current plan says so: %q current=%v", deref(m.PlanTitle, ""), deref(m.PlanCurrent, false))
	}
	if m = first(h + "/PL1"); m.Kind != gen.ResolveMatchKindPlan || deref(m.PlanTitle, "") != "Stripe migration" || deref(m.PlanCurrent, true) {
		t.Errorf("a plan that is not the current one: %+v", m)
	}
}

func TestEventsAreLoggedAndPublished(t *testing.T) {
	s, _ := newTestService(t)
	ch, cancel := s.Bus().Subscribe()
	defer cancel()
	p := mustProject(t, s, "/opt/shop")
	s.CreatePlan(ctx, p.Handle, samplePlan(), "claude:s1")

	var types []string
	timeout := time.After(time.Second)
collect:
	for len(types) < 2 {
		select {
		case ev := <-ch:
			types = append(types, ev.Type)
		case <-timeout:
			break collect
		}
	}
	if strings.Join(types, ",") != "project.created,plan.created" {
		t.Fatalf("published events = %v", types)
	}
	log, err := s.ListEvents(ctx, p.Handle, 0, 10)
	if err != nil || len(log) < 2 || log[0].Seq <= log[len(log)-1].Seq {
		t.Fatalf("log should be newest first: %+v %v", log, err)
	}
	replay, _ := s.EventsAfter(ctx, 1, "", 100)
	if len(replay) == 0 || replay[0].Seq != 2 {
		t.Fatalf("replay should start after the given sequence: %+v", replay)
	}
	if !strings.Contains(log[len(log)-1].Summary, "shop") {
		t.Fatalf("event summaries should be readable: %q", log[len(log)-1].Summary)
	}
}

func TestStaleSessionsAreReaped(t *testing.T) {
	s, clock := newTestService(t)
	mustProject(t, s, "root@/opt/shop")
	hook(t, s, "claude", "SessionStart", "s1", "/opt/shop", nil, gen.Sync)
	hook(t, s, "claude", "UserPromptSubmit", "s1", "/opt/shop", nil, gen.Sync)
	clock.advance(20 * time.Minute)
	if err := s.Reap(ctx); err != nil {
		t.Fatal(err)
	}
	if st := sessionState(t, s, "claude:s1"); st != gen.SessionIdle {
		t.Fatalf("a silent working session should fall back to idle, got %s", st)
	}
	clock.advance(48 * time.Hour)
	s.Reap(ctx)
	if st := sessionState(t, s, "claude:s1"); st != gen.SessionEnded {
		t.Fatalf("a session silent for two days should be ended, got %s", st)
	}
}

func hookAs(t *testing.T, s *Service, session, event string, attended *bool, mode gen.HookContextMode) gen.HookResponse {
	t.Helper()
	res, err := s.HandleHook(ctx, "claude", gen.HookRequest{
		Native: map[string]any{"hook_event_name": event, "session_id": session, "cwd": "/opt/shop"},
		Ctx:    gen.HookContext{Cwd: "/opt/shop", Root: ptr("/opt/shop"), Host: ptr("testhost"), User: ptr("root"), Mode: &mode, Attended: attended},
	})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestHeadlessSessionOnlyParksWhileItsDecisionIsOpen(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "root@/opt/shop")
	headless := ptr(false)
	hookAs(t, s, "h1", "SessionStart", headless, gen.Sync)
	sessions, _ := s.ListSessions(ctx, p.Handle, false)
	if len(sessions) != 1 || sessions[0].Attended == nil || *sessions[0].Attended {
		t.Fatalf("the session should be recorded as headless: %+v", sessions)
	}

	// Nothing asked: a headless run must be free to finish, so the waiter returns at once.
	start := time.Now()
	res := hookAs(t, s, "h1", "Stop", headless, gen.Wait)
	if res.Retry || res.ExitCode != 0 || time.Since(start) > time.Second {
		t.Fatalf("a headless session with no open decision must not be parked: %+v after %s", res, time.Since(start))
	}

	// With its own decision open, it stays parked and wakes on the answer.
	d, _ := s.AskDecision(ctx, p.Handle, gen.DecisionCreate{Question: "Ship it?"}, "claude:h1")
	done := make(chan gen.HookResponse, 1)
	go func() { done <- hookAs(t, s, "h1", "Stop", headless, gen.Wait) }()
	waitFor(t, func() bool { return s.Listening("claude:h1") })
	s.AnswerDecision(ctx, d.Id, gen.DecisionAnswer{Text: ptr("yes")})
	select {
	case res := <-done:
		if res.ExitCode != 2 || !strings.Contains(res.Stderr, "yes") {
			t.Fatalf("the parked headless session should wake with the answer: %+v", res)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("headless waiter did not wake")
	}
	if res := hookAs(t, s, "h1", "Stop", headless, gen.Wait); res.Retry {
		t.Fatalf("once answered, the headless session is released: %+v", res)
	}

	// Another session's open decision does not hold this one.
	s.AskDecision(ctx, p.Handle, gen.DecisionCreate{Question: "Other question?"}, "claude:other")
	if res := hookAs(t, s, "h1", "Stop", headless, gen.Wait); res.Retry {
		t.Fatalf("someone else's decision must not park a headless session: %+v", res)
	}

	// An interactive session, or one of unknown kind, is always parked.
	for name, attended := range map[string]*bool{"i1": ptr(true), "u1": nil} {
		hookAs(t, s, name, "SessionStart", attended, gen.Sync)
		if res := hookAs(t, s, name, "Stop", attended, gen.Wait); !res.Retry {
			t.Fatalf("session %s should stay parked: %+v", name, res)
		}
	}
}

func TestOlderDatabaseIsMigratedInPlace(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "aipm.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{migrations[0],
		`INSERT INTO sessions (id, agent, native_id, state, state_since, last_seen, started_at)
		 VALUES ('claude:old', 'claude', 'old', 'idle', '2026-11-19T09:00:00Z', '2026-11-19T09:00:00Z', '2026-11-19T09:00:00Z')`,
		`PRAGMA user_version = 1`} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()

	for round := 0; round < 2; round++ { // the second open must be a no-op
		s, err := Open(Options{DataDir: dir})
		if err != nil {
			t.Fatalf("open round %d: %v", round, err)
		}
		sessions, err := s.ListSessions(ctx, "", true)
		if err != nil || len(sessions) != 1 || sessions[0].Id != "claude:old" || sessions[0].Attended != nil {
			t.Fatalf("existing rows must survive the migration: %+v %v", sessions, err)
		}
		var version int
		if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil || version != len(migrations) {
			t.Fatalf("schema version = %d, want %d (%v)", version, len(migrations), err)
		}
		s.Close()
	}
}

// A database that exists has run the shipped entries already: what is added to one of them, the
// first schema included, reaches new installations only. (0.9.0 shipped this many.)
func TestShippedMigrationsStayAsTheyAre(t *testing.T) {
	const shipped, want = 18, "fe1c4b534b44ce33eebc295dc865df1501c5eb4844ef4fc7508b16fef1db2932"
	if got := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(migrations[:shipped], "\x00")))); got != want {
		t.Fatalf("one of the first %d entries of migrations, or schema.sql, was changed: add a new entry instead (%s)", shipped, got)
	}
}

func TestAgentActivityOverTheAPIShowsTheSessionAsWorking(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	s.CreatePlan(ctx, p.Handle, samplePlan(), "claude:s1")
	clock.advance(20 * time.Minute)
	s.Reap(ctx)
	if st := sessionState(t, s, "claude:s1"); st != gen.SessionIdle {
		t.Fatalf("precondition: silent session should be idle, got %s", st)
	}
	// Reporting is work: a session without hooks must not stay "idle" while it reports.
	s.ReportProgress(ctx, p.Handle, gen.ProgressReport{Item: "M2", Status: status("in_progress")}, "claude:s1")
	if st := sessionState(t, s, "claude:s1"); st != gen.SessionWorking {
		t.Fatalf("reporting progress should show the session as working, got %s", st)
	}
	// Checking or waiting on the inbox is not work.
	clock.advance(20 * time.Minute)
	s.Reap(ctx)
	s.GetInbox(ctx, p.Handle, "claude:s1", 0, "pull")
	s.GetInbox(ctx, p.Handle, "claude:s1", 20*time.Millisecond, "wait")
	if st := sessionState(t, s, "claude:s1"); st != gen.SessionIdle {
		t.Fatalf("polling the inbox must not mark the session as working, got %s", st)
	}
}

func TestMessagesCarryTheTitleOfTheirItem(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	s.CreatePlan(ctx, p.Handle, samplePlan(), "")
	note, err := s.CreateNote(ctx, p.Handle, gen.NoteCreate{Body: "Check the indexes", Item: ptr("M1/P2")})
	if err != nil {
		t.Fatal(err)
	}
	if note.ItemPath == nil || *note.ItemPath != "M1/P2" || note.ItemTitle == nil || *note.ItemTitle != "Backfill customers" {
		t.Fatalf("a message about an item should carry its path and title: %+v", note)
	}
}

type launched struct {
	dir, log, name string
	args           []string
}

// fakeTools makes the service believe the agent CLIs are installed and records what it starts.
func fakeTools(s *Service) *[]launched {
	var runs []launched
	s.LookPath = func(name string) (string, error) { return "/usr/local/bin/" + name, nil }
	s.Exec = func(dir, logPath, name string, args ...string) error {
		runs = append(runs, launched{dir, logPath, name, args})
		return nil
	}
	return &runs
}

func TestWakeResumesAnEndedSessionHeadlessly(t *testing.T) {
	s, _ := newTestService(t)
	runs := fakeTools(s)
	p := mustProject(t, s, "root@/opt/shop")
	hook(t, s, "claude", "SessionStart", "s1", "/opt/shop/api", nil, gen.Sync)

	// A session that is still open must not be resumed: two writers would corrupt its transcript.
	if _, err := s.WakeSession(ctx, "claude:s1"); err == nil || !strings.Contains(err.Error(), "still open") {
		t.Fatalf("waking an open session should be refused: %v", err)
	}
	if _, err := s.WakeSession(ctx, "claude:nope"); err == nil {
		t.Fatal("waking an unknown session should fail")
	}

	hook(t, s, "claude", "SessionEnd", "s1", "/opt/shop/api", nil, gen.Sync)
	sessions, _ := s.ListSessions(ctx, p.Handle, true)
	if len(sessions) != 1 || !sessions[0].Resumable {
		t.Fatalf("an ended session on this machine should be offered for waking: %+v", sessions)
	}
	res, err := s.WakeSession(ctx, "claude:s1")
	if err != nil || !res.Started || !strings.HasPrefix(res.Command, "claude -p --resume s1") {
		t.Fatalf("wake: %+v %v", res, err)
	}
	if len(*runs) != 1 {
		t.Fatalf("expected one process to be started, got %+v", *runs)
	}
	run := (*runs)[0]
	if run.name != "/usr/local/bin/claude" || run.dir != "/opt/shop/api" || !strings.Contains(run.log, "wake-") {
		t.Fatalf("the agent should be resumed in the session's directory with its output kept: %+v", run)
	}
	args := strings.Join(run.args, "|")
	// The prompt comes right after the session id: --allowedTools takes every value that
	// follows it, so a prompt placed after it would be read as a tool name.
	if args != "-p|--resume|s1|"+WakePrompt+"|--allowedTools|mcp__plugin_aipm_aipm" {
		t.Fatalf("resume arguments: %q", run.args)
	}
	log, _ := s.ListEvents(ctx, p.Handle, 0, 5)
	if log[0].Type != "session.wake" || log[0].Actor != "human" {
		t.Fatalf("waking should be logged as the human's action: %+v", log[0])
	}
}

func TestWakeUsesEachAgentsOwnResumeCommand(t *testing.T) {
	s, _ := newTestService(t)
	runs := fakeTools(s)
	mustProject(t, s, "root@/opt/shop")
	hook(t, s, "codex", "SessionStart", "t1", "/opt/shop", nil, gen.Sync)
	hook(t, s, "codex", "SessionEnd", "t1", "/opt/shop", nil, gen.Sync)
	if _, err := s.WakeSession(ctx, "codex:t1"); err != nil {
		t.Fatal(err)
	}
	run := (*runs)[0]
	if run.name != "/usr/local/bin/codex" || strings.Join(run.args, "|") != "exec|resume|--skip-git-repo-check|t1|"+WakePrompt {
		t.Fatalf("codex resume: %+v", run)
	}
}

// Claude Code and Codex may be there only as extensions of an editor.
func TestWakeFindsAnAgentInsideAnEditor(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", t.TempDir())
	claude := filepath.Join(home, ".vscode/extensions/anthropic.claude-code-2.1.348-linux-x64/resources/native-binary/claude")
	if err := os.MkdirAll(filepath.Dir(claude), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(claude, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	s, err := Open(Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got, err := s.LookPath("claude"); err != nil || got != claude {
		t.Errorf("found %q (%v), want %s", got, err, claude)
	}
	if got, err := s.LookPath("codex"); err == nil {
		t.Errorf("found a codex that is not there: %s", got)
	}
}

func TestWakeIsRefusedWhenItCannotWork(t *testing.T) {
	s, _ := newTestService(t)
	mustProject(t, s, "root@/opt/shop")

	// The agent CLI is not installed here.
	s.LookPath = func(name string) (string, error) { return "", errors.New("not found") }
	hook(t, s, "claude", "SessionStart", "s1", "/opt/shop", nil, gen.Sync)
	hook(t, s, "claude", "SessionEnd", "s1", "/opt/shop", nil, gen.Sync)
	if _, err := s.WakeSession(ctx, "claude:s1"); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Fatalf("a missing agent CLI should be explained: %v", err)
	}

	// The session ran on another machine.
	fakeTools(s)
	other := gen.Sync
	s.HandleHook(ctx, "claude", gen.HookRequest{
		Native: map[string]any{"hook_event_name": "SessionEnd", "session_id": "far", "cwd": "/opt/shop"},
		Ctx:    gen.HookContext{Cwd: "/opt/shop", Host: ptr("build1"), Mode: &other},
	})
	if _, err := s.WakeSession(ctx, "claude:far"); err == nil || !strings.Contains(err.Error(), "build1") {
		t.Fatalf("a session from another machine cannot be resumed here: %v", err)
	}

	// The process could not be started.
	s.Exec = func(string, string, string, ...string) error { return errors.New("fork failed") }
	if _, err := s.WakeSession(ctx, "claude:s1"); err == nil || !strings.Contains(err.Error(), "fork failed") {
		t.Fatalf("a failed start should be reported: %v", err)
	}
}

func TestMachineNamesAreComparedWithoutCaseOrLocalSuffix(t *testing.T) {
	for in, want := range map[string]string{"Studio-MacBook-Pro.local": "studio-macbook-pro", "BUILD1": "build1", "  ": "localhost"} {
		if got := normalizeHost(in); got != want {
			t.Errorf("normalizeHost(%q) = %q, want %q", in, got, want)
		}
	}
	s, _ := newTestService(t)
	fakeTools(s)
	// The server knows its own machine by the name the system reports; hooks report the same
	// machine with whatever capitalisation the system uses.
	s.Host = normalizeHost("Studio-MacBook-Pro.local")
	p := mustProject(t, s, "/opt/shop")
	if p.Host != "studio-macbook-pro" {
		t.Fatalf("project host = %q", p.Host)
	}
	mode := gen.Sync
	for _, event := range []string{"SessionStart", "SessionEnd"} {
		if _, err := s.HandleHook(ctx, "claude", gen.HookRequest{
			Native: map[string]any{"hook_event_name": event, "session_id": "s1", "cwd": "/opt/shop"},
			Ctx:    gen.HookContext{Cwd: "/opt/shop", Host: ptr("Studio-MacBook-Pro"), Mode: &mode},
		}); err != nil {
			t.Fatal(err)
		}
	}
	sessions, _ := s.ListSessions(ctx, p.Handle, true)
	if len(sessions) != 1 || !sessions[0].Resumable {
		t.Fatalf("a session that ran on this machine must be resumable whatever the capitalisation: %+v", sessions)
	}
	if _, err := s.WakeSession(ctx, "claude:s1"); err != nil {
		t.Fatalf("wake on the same machine: %v", err)
	}
}

func TestStartingAProcessReportsAnImmediateFailure(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "run.log")
	// A command that dies at once (wrong flag, untrusted directory) must not look like a start.
	err := execDetached(dir, log, "/bin/sh", "-c", "echo 'Not inside a trusted directory' >&2; exit 3")
	if err == nil || !strings.Contains(err.Error(), "Not inside a trusted directory") {
		t.Fatalf("an immediate failure should be reported with what the command said: %v", err)
	}
	// One that keeps running is a successful start, and the caller is not kept waiting for it.
	begin := time.Now()
	if err := execDetached(dir, log, "/bin/sh", "-c", "sleep 5"); err != nil {
		t.Fatalf("a running command is a successful start: %v", err)
	}
	if time.Since(begin) > 3*time.Second {
		t.Fatalf("starting should return after the grace period, took %s", time.Since(begin))
	}
	// One that finishes quickly and cleanly is fine too.
	if err := execDetached(dir, log, "/bin/sh", "-c", "exit 0"); err != nil {
		t.Fatalf("a quick clean exit is not a failure: %v", err)
	}
}

func TestStacksKeepOnlyTheDominantOnes(t *testing.T) {
	s, _ := newTestService(t)
	res, err := s.EnsureProject(ctx, gen.ProjectEnsure{Location: ptr("/opt/shop"), Stacks: &[]string{"Golang", " TypeScript ", "go"}}, "claude:s1")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(res.Project.Stacks, ","); got != "go,typescript" {
		t.Fatalf("stacks should be tidied (names, case, duplicates): %q", got)
	}
	handle := res.Project.Handle

	// A project is tagged with what it is built with, not with every file type in it.
	_, err = s.EnsureProject(ctx, gen.ProjectEnsure{Location: ptr("/opt/shop"), Stacks: &[]string{"go", "typescript", "react", "shell", "docker"}}, "")
	if err == nil || !strings.Contains(err.Error(), "dominant") || !strings.Contains(err.Error(), "at most 3") {
		t.Fatalf("more than three stacks should be refused with the reason: %v", err)
	}
	for _, bad := range []string{"", "a stack name that goes on and on and on", "go;rm -rf", "<b>"} {
		if _, err := s.EnsureProject(ctx, gen.ProjectEnsure{Location: ptr("/opt/shop"), Stacks: &[]string{bad}}, ""); err == nil {
			t.Errorf("stack %q should be refused", bad)
		}
	}
	detail, _ := s.GetProject(ctx, handle)
	if got := strings.Join(detail.Project.Stacks, ","); got != "go,typescript" {
		t.Fatalf("a refused update must leave the tags alone: %q", got)
	}

	// Not mentioning stacks leaves them; mentioning them replaces them and is logged.
	s.EnsureProject(ctx, gen.ProjectEnsure{Location: ptr("/opt/shop")}, "")
	res, _ = s.EnsureProject(ctx, gen.ProjectEnsure{Location: ptr("/opt/shop"), Stacks: &[]string{"go", "react"}}, "claude:s1")
	if got := strings.Join(res.Project.Stacks, ","); got != "go,react" {
		t.Fatalf("stacks should be replaced: %q", got)
	}
	log, _ := s.ListEvents(ctx, handle, 0, 1)
	if log[0].Type != "project.updated" || !strings.Contains(log[0].Summary, "go, react") || log[0].Actor != "claude:s1" {
		t.Fatalf("a change of stacks should be logged with who made it: %+v", log[0])
	}
	// Sending the same tags again is not a change.
	before, _ := s.LastSeq(ctx)
	s.EnsureProject(ctx, gen.ProjectEnsure{Location: ptr("/opt/shop"), Stacks: &[]string{"react", "go"}}, "claude:s1")
	if after, _ := s.LastSeq(ctx); after != before {
		t.Fatal("the same stacks in another order should not produce an event")
	}

	// The human can correct them, and clear them.
	p, err := s.PatchProject(ctx, handle, gen.ProjectPatch{Stacks: &[]string{"Rust"}})
	if err != nil || strings.Join(p.Stacks, ",") != "rust" {
		t.Fatalf("human patch: %+v %v", p.Stacks, err)
	}
	if p, _ = s.PatchProject(ctx, handle, gen.ProjectPatch{Stacks: &[]string{}}); len(p.Stacks) != 0 {
		t.Fatalf("an empty list clears the tags: %v", p.Stacks)
	}
	fresh := mustProject(t, s, "/opt/other")
	if fresh.Stacks == nil || len(fresh.Stacks) != 0 {
		t.Fatalf("a project without tags has an empty list, not null: %#v", fresh.Stacks)
	}
}

func TestAnAgentIsAskedForStacksUntilTheProjectHasThem(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "root@/opt/shop")
	text := additionalContext(t, hook(t, s, "claude", "SessionStart", "s1", "/opt/shop", nil, gen.Sync), "SessionStart")
	if !strings.Contains(text, "stack") || !strings.Contains(text, "dominant") {
		t.Fatalf("an untagged project should ask its agent for the dominant stacks:\n%s", text)
	}
	s.PatchProject(ctx, p.Handle, gen.ProjectPatch{Stacks: &[]string{"go"}})
	text = additionalContext(t, hook(t, s, "claude", "SessionStart", "s2", "/opt/shop", nil, gen.Sync), "SessionStart")
	if strings.Contains(text, "dominant") {
		t.Fatalf("a tagged project should not ask again:\n%s", text)
	}
}

// The look of the pages: everybody starts with the clear one, and the human can go back to the
// classic one at any time, for all their browsers.
func TestTheLookOfThePages(t *testing.T) {
	s, _ := newTestService(t)
	if got, err := s.GetSettings(ctx); err != nil || got.Look != gen.Clear || got.Theme != "sunny" {
		t.Fatalf("at first: %+v %v", got, err)
	}
	ch, stop := s.Bus().Subscribe()
	defer stop()
	got, err := s.PatchSettings(ctx, gen.SettingsPatch{Look: ptr(gen.Classic)})
	if err != nil || got.Look != gen.Classic || got.Theme != "sunny" {
		t.Fatalf("back to the classic look: %+v %v", got, err)
	}
	select {
	case ev := <-ch:
		if ev.Type != "settings.updated" || ev.Summary != "The look is now classic" || ev.Data["look"] != "classic" {
			t.Errorf("open pages are told: %+v", ev)
		}
	case <-time.After(time.Second):
		t.Error("no event")
	}
	// Both in one change; what is not named stays.
	if got, err = s.PatchSettings(ctx, gen.SettingsPatch{Look: ptr(gen.Clear), Theme: ptr(gen.ThemeName("ocean"))}); err != nil || got.Look != gen.Clear || got.Theme != "ocean" {
		t.Errorf("both: %+v %v", got, err)
	}
	if _, err := s.PatchSettings(ctx, gen.SettingsPatch{Look: ptr(gen.LookName("neon")), Theme: ptr(gen.ThemeName("berry"))}); err == nil {
		t.Error("there is no such look")
	}
	if again, _ := s.GetSettings(ctx); again.Look != gen.Clear || again.Theme != "ocean" {
		t.Errorf("a refused change changes nothing: %+v", again)
	}
}

func TestGlobalAndProjectThemes(t *testing.T) {
	s, _ := newTestService(t)
	settings, err := s.GetSettings(ctx)
	if err != nil || settings.Theme != "sunny" || len(settings.Themes) < 5 {
		t.Fatalf("there should be at least five themes and a default: %+v %v", settings, err)
	}
	ch, cancel := s.Bus().Subscribe()
	defer cancel()
	settings, err = s.PatchSettings(ctx, gen.SettingsPatch{Theme: ptr(gen.ThemeName("ocean"))})
	if err != nil || settings.Theme != "ocean" {
		t.Fatalf("set the global theme: %+v %v", settings, err)
	}
	select {
	case ev := <-ch:
		if ev.Type != "settings.updated" || ev.Actor != "human" {
			t.Fatalf("changing the theme should tell open pages: %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("no event for the theme change")
	}
	if again, _ := s.GetSettings(ctx); again.Theme != "ocean" {
		t.Fatalf("the global theme should be stored: %+v", again)
	}
	if _, err := s.PatchSettings(ctx, gen.SettingsPatch{Theme: ptr(gen.ThemeName("neon"))}); err == nil {
		t.Fatal("an unknown theme should be refused")
	}

	// A project may have its own theme, different from the global one, or follow it.
	p := mustProject(t, s, "/opt/shop")
	if p.Theme != nil {
		t.Fatalf("a new project follows the global theme: %v", *p.Theme)
	}
	got, err := s.PatchProject(ctx, p.Handle, gen.ProjectPatch{Theme: ptr("berry")})
	if err != nil || got.Theme == nil || *got.Theme != "berry" {
		t.Fatalf("set the project theme: %+v %v", got.Theme, err)
	}
	if _, err := s.PatchProject(ctx, p.Handle, gen.ProjectPatch{Theme: ptr("neon")}); err == nil {
		t.Fatal("an unknown project theme should be refused")
	}
	if got, _ = s.PatchProject(ctx, p.Handle, gen.ProjectPatch{Theme: ptr("")}); got.Theme != nil {
		t.Fatalf("an empty theme makes the project follow the global one again: %v", *got.Theme)
	}
}

// A module is under way as soon as one of its phases has moved, whichever way it moved:
// agents often finish or park a phase without ever calling it "in progress".
func TestAModuleStartsAsSoonAsOneOfItsPhasesMoves(t *testing.T) {
	cases := []struct {
		phase      string
		wantModule gen.ItemStatus
		wantPlan   gen.PlanStatus
	}{
		{"in_progress", gen.ItemStatusInProgress, gen.Active},
		{"done", gen.ItemStatusInProgress, gen.Active},
		{"waiting_decision", gen.ItemStatusInProgress, gen.Active},
		{"blocked", gen.ItemStatusInProgress, gen.Active},
		{"review", gen.ItemStatusInProgress, gen.Active},
		{"skipped", gen.ItemStatusTodo, gen.Planned}, // leaving a phase out starts nothing
	}
	for _, c := range cases {
		s, _ := newTestService(t)
		p := mustProject(t, s, "/opt/shop")
		plan, err := s.CreatePlan(ctx, p.Handle, samplePlan(), "claude:s1")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.ReportProgress(ctx, p.Handle, gen.ProgressReport{Item: "M1/P1", Status: status(c.phase)}, "claude:s1"); err != nil {
			t.Fatal(err)
		}
		got, _ := s.GetPlan(ctx, plan.Id)
		if got.Items[0].Status != c.wantModule || got.Status != c.wantPlan {
			t.Errorf("phase %s: module is %s (want %s), plan is %s (want %s)", c.phase, got.Items[0].Status, c.wantModule, got.Status, c.wantPlan)
		}
	}

	// A question about a phase starts its module too.
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	plan, _ := s.CreatePlan(ctx, p.Handle, samplePlan(), "claude:s1")
	if _, err := s.AskDecision(ctx, p.Handle, gen.DecisionCreate{Question: "Keep the old table?", Item: ptr("M1/P2")}, "claude:s1"); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetPlan(ctx, plan.Id)
	if got.Items[0].Status != gen.ItemStatusInProgress {
		t.Errorf("a phase waiting on the human leaves its module %s", got.Items[0].Status)
	}
	// Finishing the last open phase still finishes the module.
	for _, phase := range []string{"M1/P1", "M1/P2"} {
		if _, err := s.ReportProgress(ctx, p.Handle, gen.ProgressReport{Item: phase, Status: status("done")}, "claude:s1"); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ = s.GetPlan(ctx, plan.Id); got.Items[0].Status != gen.ItemStatusDone {
		t.Errorf("all phases done leaves the module %s", got.Items[0].Status)
	}
}
