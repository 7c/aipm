package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// agentHook reports a hook event of the project's session and returns what the hook answers.
func agentHook(t *testing.T, s *Service, session, event, root string) (blocked bool, reason string) {
	t.Helper()
	mode := gen.Sync
	res, err := s.HandleHook(ctx, "claude", gen.HookRequest{
		Native: map[string]any{"hook_event_name": event, "session_id": session, "cwd": root},
		Ctx:    gen.HookContext{Cwd: root, Root: &root, Host: ptr("testhost"), User: ptr("root"), Mode: &mode}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Stdout == "" {
		return false, ""
	}
	var out struct {
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
	}
	_ = json.Unmarshal([]byte(res.Stdout), &out)
	return out.Decision == "block", out.Reason + res.Stdout
}

func queueProject(t *testing.T, s *Service, path, name string) gen.Project {
	t.Helper()
	loc := "root@testhost:" + path
	res, err := s.EnsureProject(ctx, gen.ProjectEnsure{Location: &loc, Name: &name}, "")
	if err != nil {
		t.Fatal(err)
	}
	return *res.Project
}

func lineUp(t *testing.T, s *Service, project, body string) gen.Queue {
	t.Helper()
	q, err := s.AddToQueue(ctx, project, gen.QueueAdd{Body: body})
	if err != nil {
		t.Fatal(err)
	}
	return q
}

func bodies(q gen.Queue) string {
	out := []string{}
	for _, e := range q.Entries {
		out = append(out, fmt.Sprintf("%d:%s", e.Position, e.Body))
	}
	return strings.Join(out, " ")
}

func TestUpNextHandsOverTheNextInstructionWhenTheAgentFinishesItsTurn(t *testing.T) {
	s, _ := newTestService(t)
	p := queueProject(t, s, "/opt/shop", "Shop")
	agentHook(t, s, "s1", "SessionStart", "/opt/shop")
	agentHook(t, s, "s1", "UserPromptSubmit", "/opt/shop")

	// Lined up while the agent works: nothing is sent yet.
	lineUp(t, s, p.Handle, "Write the tests")
	q := lineUp(t, s, p.Handle, "  Update the docs  ")
	if bodies(q) != "1:Write the tests 2:Update the docs" || q.Paused || q.Holding != nil || q.ProjectHandle != p.Handle {
		t.Fatalf("queue: %q %+v", bodies(q), q)
	}
	if msgs, _ := s.ListMessages(ctx, p.Handle); len(msgs) != 0 {
		t.Fatalf("an instruction went out while the agent was working: %+v", msgs)
	}
	detail, _ := s.GetProject(ctx, p.Handle)
	if detail.Project.UpNext == nil || *detail.Project.UpNext != 2 || detail.Queue == nil || len(detail.Queue.Entries) != 2 {
		t.Fatalf("the project does not show what is lined up: %+v %+v", detail.Project.UpNext, detail.Queue)
	}

	// The agent finishes its turn: instead of stopping it gets the first instruction, and only that one.
	blocked, reason := agentHook(t, s, "s1", "Stop", "/opt/shop")
	if !blocked || !strings.Contains(reason, "Write the tests") || strings.Contains(reason, "Update the docs") ||
		!strings.Contains(reason, "Next instruction from the human") {
		t.Fatalf("first stop: blocked=%v %q", blocked, reason)
	}
	q, _ = s.GetQueue(ctx, p.Handle)
	msgs, _ := s.ListMessages(ctx, p.Handle)
	if bodies(q) != "1:Update the docs" || len(msgs) != 1 || msgs[0].Body != "Write the tests" || msgs[0].Status != gen.Delivered ||
		msgs[0].DeliveredVia == nil || *msgs[0].DeliveredVia != "stop-gate" {
		t.Fatalf("after the first hand-over: %q %+v", bodies(q), msgs)
	}
	sessions, _ := s.ListSessions(ctx, p.Handle, false)
	if len(sessions) != 1 || sessions[0].State != gen.SessionWorking {
		t.Fatalf("the agent should keep working: %+v", sessions)
	}

	// Next stop, next instruction; then the list is empty and the agent may stop.
	if blocked, reason = agentHook(t, s, "s1", "Stop", "/opt/shop"); !blocked || !strings.Contains(reason, "Update the docs") {
		t.Fatalf("second stop: blocked=%v %q", blocked, reason)
	}
	if blocked, _ = agentHook(t, s, "s1", "Stop", "/opt/shop"); blocked {
		t.Fatal("with nothing lined up the agent must be allowed to stop")
	}
	sessions, _ = s.ListSessions(ctx, p.Handle, false)
	if q, _ = s.GetQueue(ctx, p.Handle); len(q.Entries) != 0 || sessions[0].State != gen.SessionIdle {
		t.Fatalf("at the end: %q, session %s", bodies(q), sessions[0].State)
	}
	events, _ := s.ListEvents(ctx, p.Handle, 0, 100)
	kinds := ""
	for _, ev := range events {
		kinds += ev.Type + " "
	}
	if strings.Count(kinds, "queue.added") != 2 || strings.Count(kinds, "queue.sent") != 2 {
		t.Fatalf("events: %s", kinds)
	}
}

func TestUpNextGoesToAnIdleAgentAtOnceAndOneAtATime(t *testing.T) {
	s, _ := newTestService(t)
	p := queueProject(t, s, "/opt/shop", "Shop")
	agentHook(t, s, "s1", "SessionStart", "/opt/shop")
	agentHook(t, s, "s1", "Stop", "/opt/shop")

	// The agent is idle and its waiter is parked: the instruction wakes it at once.
	waiter := park(t, s, "s1")
	q := lineUp(t, s, p.Handle, "Start with the importer")
	if res := woken(t, waiter); len(q.Entries) != 0 || res.ExitCode != 2 || !strings.Contains(res.Stderr, "Start with the importer") {
		t.Fatalf("idle agent: %q %+v", bodies(q), res)
	}
	msgs, _ := s.ListMessages(ctx, p.Handle)
	if len(msgs) != 1 || msgs[0].Status != gen.Delivered || msgs[0].DeliveredVia == nil || *msgs[0].DeliveredVia != "idle-wake" {
		t.Fatalf("the instruction should be delivered by the idle wake: %+v", msgs)
	}
	// One thing at a time: the next one waits for the end of the turn the first one started.
	q = lineUp(t, s, p.Handle, "Then the exporter")
	if bodies(q) != "1:Then the exporter" || q.Holding != nil {
		t.Fatalf("second instruction while the agent works on the first: %q %v", bodies(q), q.Holding)
	}
	if blocked, reason := agentHook(t, s, "s1", "Stop", "/opt/shop"); !blocked || !strings.Contains(reason, "Then the exporter") {
		t.Fatalf("the held instruction did not follow: %v %q", blocked, reason)
	}

	// A note from the human that has not reached the agent yet goes first.
	agentHook(t, s, "s1", "Stop", "/opt/shop")
	if _, err := s.CreateNote(ctx, p.Handle, gen.NoteCreate{Body: "Use the staging database"}); err != nil {
		t.Fatal(err)
	}
	if q = lineUp(t, s, p.Handle, "Then the reports"); bodies(q) != "1:Then the reports" || q.Holding == nil || !strings.Contains(*q.Holding, "on its way") {
		t.Fatalf("an instruction behind a message that is still on its way: %q %v", bodies(q), q.Holding)
	}
}

func TestUpNextIsHeldBack(t *testing.T) {
	s, _ := newTestService(t)

	// Nobody there: nothing is started behind the human's back.
	lonely := queueProject(t, s, "/opt/lonely", "Lonely")
	q := lineUp(t, s, lonely.Handle, "Anyone?")
	if msgs, _ := s.ListMessages(ctx, lonely.Handle); len(q.Entries) != 1 || len(msgs) != 0 || q.Holding == nil || !strings.Contains(*q.Holding, "No agent session") {
		t.Fatalf("no session: %q %v", bodies(q), q.Holding)
	}

	p := queueProject(t, s, "/opt/shop", "Shop")
	if _, err := s.CreatePlan(ctx, p.Handle, samplePlan(), "claude:s1"); err != nil {
		t.Fatal(err)
	}
	agentHook(t, s, "s1", "SessionStart", "/opt/shop")
	agentHook(t, s, "s1", "UserPromptSubmit", "/opt/shop")

	// A blocking question: the agent waits for the answer, not for the next instruction.
	lineUp(t, s, p.Handle, "Deploy to staging")
	dec, err := s.AskDecision(ctx, p.Handle, gen.DecisionCreate{Question: "Which region?"}, "claude:s1")
	if err != nil {
		t.Fatal(err)
	}
	if blocked, reason := agentHook(t, s, "s1", "Stop", "/opt/shop"); blocked {
		t.Fatalf("an instruction went out past an open blocking question: %q", reason)
	}
	if q, _ = s.GetQueue(ctx, p.Handle); len(q.Entries) != 1 || q.Holding == nil || !strings.Contains(*q.Holding, "question") {
		t.Fatalf("open question: %q %v", bodies(q), q.Holding)
	}
	// The answer goes first; the instruction follows at the end of that turn.
	if _, err := s.AnswerDecision(ctx, dec.Id, gen.DecisionAnswer{Text: ptr("eu-west")}); err != nil {
		t.Fatal(err)
	}
	if q, _ = s.GetQueue(ctx, p.Handle); len(q.Entries) != 1 {
		t.Fatalf("the instruction overtook the answer: %q", bodies(q))
	}
	agentHook(t, s, "s1", "UserPromptSubmit", "/opt/shop")
	if blocked, reason := agentHook(t, s, "s1", "Stop", "/opt/shop"); !blocked || !strings.Contains(reason, "Deploy to staging") {
		t.Fatalf("after the answer: %v %q", blocked, reason)
	}
	// A question that does not block holds nothing back.
	nb := false
	s.AskDecision(ctx, p.Handle, gen.DecisionCreate{Question: "Nice to know?", Blocking: &nb}, "claude:s1")
	lineUp(t, s, p.Handle, "Write the changelog")
	if blocked, reason := agentHook(t, s, "s1", "Stop", "/opt/shop"); !blocked || !strings.Contains(reason, "Write the changelog") {
		t.Fatalf("a non-blocking question held the list back: %v %q", blocked, reason)
	}

	// Paused: nothing goes out until the human resumes; then an idle, parked agent gets it at once.
	if q, err = s.PatchQueue(ctx, p.Handle, gen.QueuePatch{Paused: ptr(true)}); err != nil || !q.Paused {
		t.Fatalf("pause: %+v %v", q, err)
	}
	q = lineUp(t, s, p.Handle, "Tag the release")
	if q.Holding == nil || !strings.Contains(*q.Holding, "Paused") {
		t.Fatalf("paused queue: %v", q.Holding)
	}
	if blocked, _ := agentHook(t, s, "s1", "Stop", "/opt/shop"); blocked {
		t.Fatal("a paused list handed an instruction over")
	}
	waiter := park(t, s, "s1")
	before, _ := s.ListMessages(ctx, p.Handle)
	if q, err = s.PatchQueue(ctx, p.Handle, gen.QueuePatch{Paused: ptr(false)}); err != nil || q.Paused || len(q.Entries) != 0 {
		t.Fatalf("resume: %q %v", bodies(q), err)
	}
	if after, _ := s.ListMessages(ctx, p.Handle); len(after) != len(before)+1 {
		t.Fatal("resuming with an idle agent should hand the instruction over at once")
	}
	if res := woken(t, waiter); res.ExitCode != 2 || !strings.Contains(res.Stderr, "Tag the release") {
		t.Fatalf("the parked agent should wake with it: %+v", res)
	}
}

func TestUpNextCanBeReorderedRewordedAndTrimmed(t *testing.T) {
	s, _ := newTestService(t)
	p := queueProject(t, s, "/opt/shop", "Shop")
	if _, err := s.CreatePlan(ctx, p.Handle, samplePlan(), "claude:s1"); err != nil {
		t.Fatal(err)
	}
	agentHook(t, s, "s1", "SessionStart", "/opt/shop")
	agentHook(t, s, "s1", "UserPromptSubmit", "/opt/shop")

	lineUp(t, s, p.Handle, "A")
	lineUp(t, s, p.Handle, "B")
	q, err := s.AddToQueue(ctx, p.Handle, gen.QueueAdd{Body: "C", Item: ptr("M2")})
	if err != nil || q.Entries[2].ItemPath == nil || *q.Entries[2].ItemPath != "M2" || q.Entries[2].ItemTitle == nil || *q.Entries[2].ItemTitle != "Refund flow" {
		t.Fatalf("an instruction about an item: %+v %v", q.Entries, err)
	}
	a, b, c := q.Entries[0].Id, q.Entries[1].Id, q.Entries[2].Id

	if q, err = s.PatchQueueEntry(ctx, c, gen.QueueEntryPatch{Position: ptr(1)}); err != nil || bodies(q) != "1:C 2:A 3:B" {
		t.Fatalf("move to the front: %q %v", bodies(q), err)
	}
	if q, err = s.PatchQueueEntry(ctx, c, gen.QueueEntryPatch{Position: ptr(99)}); err != nil || bodies(q) != "1:A 2:B 3:C" {
		t.Fatalf("move past the end: %q %v", bodies(q), err)
	}
	if q, err = s.PatchQueueEntry(ctx, a, gen.QueueEntryPatch{Body: ptr(" A, but carefully ")}); err != nil || bodies(q) != "1:A, but carefully 2:B 3:C" {
		t.Fatalf("reword: %q %v", bodies(q), err)
	}
	if _, err = s.PatchQueueEntry(ctx, a, gen.QueueEntryPatch{Body: ptr("   ")}); err == nil {
		t.Fatal("an empty instruction must be refused")
	}
	if q, err = s.RemoveQueueEntry(ctx, b); err != nil || bodies(q) != "1:A, but carefully 2:C" {
		t.Fatalf("remove: %q %v", bodies(q), err)
	}
	if _, err = s.RemoveQueueEntry(ctx, b); err == nil {
		t.Fatal("removing an unknown entry must fail")
	}
	if _, err = s.AddToQueue(ctx, p.Handle, gen.QueueAdd{Body: " "}); err == nil {
		t.Fatal("an empty instruction must be refused")
	}
	if _, err = s.AddToQueue(ctx, p.Handle, gen.QueueAdd{Body: "x", Item: ptr("M99")}); err == nil {
		t.Fatal("an instruction about an unknown item must be refused")
	}

	// What is handed over names the item it is about, and the list has a limit.
	if blocked, reason := agentHook(t, s, "s1", "Stop", "/opt/shop"); !blocked || !strings.Contains(reason, "A, but carefully") {
		t.Fatalf("hand-over after edits: %v %q", blocked, reason)
	}
	if blocked, reason := agentHook(t, s, "s1", "Stop", "/opt/shop"); !blocked || !strings.Contains(reason, "Refund flow (M2)") {
		t.Fatalf("the item is not named: %v %q", blocked, reason)
	}
	for i := 0; i < MaxQueueEntries; i++ {
		lineUp(t, s, p.Handle, fmt.Sprintf("step %d", i))
	}
	if _, err = s.AddToQueue(ctx, p.Handle, gen.QueueAdd{Body: "one too many"}); err == nil {
		t.Fatal("the list must have a limit")
	}
}

// pushRecorder makes the service believe the agent CLIs are installed, or not, and records
// what it starts. activePush starts commands from its own goroutine, so both are guarded.
type pushRecorder struct {
	installed atomic.Bool
	mu        sync.Mutex
	runs      []launched
}

func recordPushes(s *Service, installed bool) *pushRecorder {
	r := &pushRecorder{}
	r.installed.Store(installed)
	s.LookPath = func(name string) (string, error) {
		if !r.installed.Load() {
			return "", errors.New("not found")
		}
		return "/usr/local/bin/" + name, nil
	}
	s.Exec = func(dir, logPath, name string, args ...string) error {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.runs = append(r.runs, launched{dir, logPath, name, args})
		return nil
	}
	return r
}

func (r *pushRecorder) pushed() []launched {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]launched(nil), r.runs...)
}

// park arms a session's idle waiter (the Stop hook in wait mode, as Claude Code runs it at
// the end of every turn) and returns what the waiter answers. The waiter is released when
// the test ends.
func park(t *testing.T, s *Service, session string) <-chan gen.HookResponse {
	t.Helper()
	return parkAt(t, s, session, "/opt/shop")
}

// parkAt is park for a session working in the directory root.
func parkAt(t *testing.T, s *Service, session, root string) <-chan gen.HookResponse {
	t.Helper()
	sid := "claude:" + session
	done, finished := make(chan gen.HookResponse, 1), make(chan struct{})
	go func() {
		defer close(finished)
		mode := gen.Wait
		res, err := s.HandleHook(ctx, "claude", gen.HookRequest{
			Native: map[string]any{"hook_event_name": "Stop", "session_id": session, "cwd": root},
			Ctx:    gen.HookContext{Cwd: root, Root: &root, Host: ptr("testhost"), User: ptr("root"), Mode: &mode}})
		if err != nil {
			t.Error(err)
		}
		done <- res
	}()
	waitFor(t, func() bool {
		if len(done) > 0 {
			return true // it parked and was woken at once
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.listenCount[sid] > 0
	})
	t.Cleanup(func() {
		s.cancelWaiters(sid)
		<-finished
	})
	return done
}

func woken(t *testing.T, waiter <-chan gen.HookResponse) gen.HookResponse {
	t.Helper()
	select {
	case res := <-waiter:
		return res
	case <-time.After(3 * time.Second):
		t.Fatal("the parked session was not woken")
	}
	return gen.HookResponse{}
}

func TestUpNextWaitsWhileTheAgentWorksOnWhatAnIdleWakeHandedIt(t *testing.T) {
	s, _ := newTestService(t)
	p := queueProject(t, s, "/opt/shop", "Shop")
	agentHook(t, s, "s1", "SessionStart", "/opt/shop")
	agentHook(t, s, "s1", "UserPromptSubmit", "/opt/shop")
	agentHook(t, s, "s1", "Stop", "/opt/shop")

	// The agent is idle and parked: the first instruction wakes it at once.
	waiter := park(t, s, "s1")
	lineUp(t, s, p.Handle, "Write the tests")
	if res := woken(t, waiter); res.ExitCode != 2 || !strings.Contains(res.Stderr, "Write the tests") {
		t.Fatalf("the parked agent should wake with the instruction: %+v", res)
	}

	// It is on that one now: the next one waits for the end of its turn, not for its next tool call.
	q := lineUp(t, s, p.Handle, "Update the docs")
	if _, out := agentHook(t, s, "s1", "PostToolBatch", "/opt/shop"); strings.Contains(out, "Update the docs") {
		t.Fatalf("the next instruction was slipped in mid-turn: %q", out)
	}
	if bodies(q) != "1:Update the docs" {
		t.Fatalf("the next instruction went out while the agent was still on the previous one: %q", bodies(q))
	}
	if st := sessionState(t, s, "claude:s1"); st != gen.SessionWorking {
		t.Fatalf("a woken agent is working, got %s", st)
	}
	if blocked, reason := agentHook(t, s, "s1", "Stop", "/opt/shop"); !blocked || !strings.Contains(reason, "Update the docs") {
		t.Fatalf("at the end of the turn the next instruction follows: %v %q", blocked, reason)
	}
}

func TestUpNextWakesOnlyOneOfTwoParkedSessions(t *testing.T) {
	s, _ := newTestService(t)
	p := queueProject(t, s, "/opt/shop", "Shop")
	for _, id := range []string{"s1", "s2"} {
		agentHook(t, s, id, "SessionStart", "/opt/shop")
		agentHook(t, s, id, "Stop", "/opt/shop")
	}
	w1, w2 := park(t, s, "s1"), park(t, s, "s2")

	lineUp(t, s, p.Handle, "Write the tests")
	var first gen.HookResponse
	select {
	case first = <-w1:
	case first = <-w2:
	case <-time.After(3 * time.Second):
		t.Fatal("no parked session was woken")
	}
	if first.ExitCode != 2 || !strings.Contains(first.Stderr, "Write the tests") {
		t.Fatalf("one parked session should wake with the instruction: %+v", first)
	}
	q := lineUp(t, s, p.Handle, "Update the docs")
	if msgs, _ := s.ListMessages(ctx, p.Handle); bodies(q) != "1:Update the docs" || len(msgs) != 1 {
		t.Fatalf("the second instruction went to the other session while the first is being worked on: %q, %d messages", bodies(q), len(msgs))
	}
}

func TestUpNextPushedIntoAnIdleCodexSessionWaitsForTheEndOfThatTurn(t *testing.T) {
	s, _ := newTestService(t)
	tools := recordPushes(s, true)
	p := queueProject(t, s, "/opt/shop", "Shop")
	hook(t, s, "codex", "SessionStart", "t1", "/opt/shop", nil, gen.Sync)

	lineUp(t, s, p.Handle, "Write the tests")
	waitFor(t, func() bool {
		msgs, _ := s.ListMessages(ctx, p.Handle)
		return len(msgs) == 1 && msgs[0].Status == gen.Delivered
	})
	if runs := tools.pushed(); len(runs) != 1 || runs[0].args[0] != "queue" || !strings.Contains(strings.Join(runs[0].args, " "), "Write the tests") {
		t.Fatalf("the instruction should be pushed with codex queue: %+v", runs)
	}
	if q := lineUp(t, s, p.Handle, "Then update the docs"); bodies(q) != "1:Then update the docs" {
		t.Fatalf("the next instruction went out while the agent was still on the previous one: %q", bodies(q))
	}
	if st := sessionState(t, s, "codex:t1"); st != gen.SessionWorking {
		t.Fatalf("a session that was pushed work is working, got %s", st)
	}
	out := hookOutput(t, hook(t, s, "codex", "Stop", "t1", "/opt/shop", nil, gen.Sync))
	if out["decision"] != "block" || !strings.Contains(fmt.Sprint(out["reason"]), "Then update the docs") {
		t.Fatalf("at the end of that turn the next one follows: %+v", out)
	}
}

func TestUpNextIsNotHandedToASecondSessionWhileTheFirstWorksOnTheEarlierOne(t *testing.T) {
	s, _ := newTestService(t)
	p := queueProject(t, s, "/opt/shop", "Shop")
	for _, id := range []string{"s1", "s2"} {
		agentHook(t, s, id, "SessionStart", "/opt/shop")
	}
	agentHook(t, s, "s1", "UserPromptSubmit", "/opt/shop")
	lineUp(t, s, p.Handle, "Write the tests")
	lineUp(t, s, p.Handle, "Then update the docs")

	if blocked, reason := agentHook(t, s, "s1", "Stop", "/opt/shop"); !blocked || !strings.Contains(reason, "Write the tests") {
		t.Fatalf("the session that finishes gets the first instruction: %v %q", blocked, reason)
	}
	// The other session takes a turn and finishes while the first one is still on it:
	// one at a time, in the human's order.
	agentHook(t, s, "s2", "UserPromptSubmit", "/opt/shop")
	if blocked, reason := agentHook(t, s, "s2", "Stop", "/opt/shop"); blocked {
		t.Fatalf("the second instruction went to another session while the first is being worked on: %q", reason)
	}
	if q, _ := s.GetQueue(ctx, p.Handle); bodies(q) != "1:Then update the docs" {
		t.Fatalf("the second instruction should still be lined up: %q", bodies(q))
	}
	if blocked, reason := agentHook(t, s, "s1", "Stop", "/opt/shop"); !blocked || !strings.Contains(reason, "Then update the docs") {
		t.Fatalf("when the first instruction is done the next one follows: %v %q", blocked, reason)
	}

	// Nothing goes out while another session is in the middle of a turn: it goes to the
	// session that ends its turn when nobody else is busy.
	lineUp(t, s, p.Handle, "Then open a draft pull request")
	agentHook(t, s, "s2", "UserPromptSubmit", "/opt/shop")
	if blocked, reason := agentHook(t, s, "s1", "Stop", "/opt/shop"); blocked {
		t.Fatalf("an instruction went out while another session is mid-turn: %q", reason)
	}
	if blocked, reason := agentHook(t, s, "s2", "Stop", "/opt/shop"); !blocked || !strings.Contains(reason, "Then open a draft pull request") {
		t.Fatalf("the last session to finish gets it: %v %q", blocked, reason)
	}
}

func TestUpNextStaysOnTheListWhenTheIdleAgentCannotBeWoken(t *testing.T) {
	s, clock := newTestService(t)
	p := queueProject(t, s, "/opt/shop", "Shop")
	agentHook(t, s, "s1", "SessionStart", "/opt/shop")
	agentHook(t, s, "s1", "UserPromptSubmit", "/opt/shop")
	agentHook(t, s, "s1", "Stop", "/opt/shop")
	clock.advance(2 * time.Hour) // idle, and no waiter parked

	q := lineUp(t, s, p.Handle, "Write the tests")
	msgs, _ := s.ListMessages(ctx, p.Handle)
	if bodies(q) != "1:Write the tests" || len(msgs) != 0 {
		t.Fatalf("an instruction went to an idle agent nobody can wake: %q %+v", bodies(q), msgs)
	}
	if q.Holding == nil || !strings.Contains(*q.Holding, "cannot be woken") {
		t.Fatalf("the list should say why it is not moving: %v", q.Holding)
	}
	if q = lineUp(t, s, p.Handle, "Then update the docs"); bodies(q) != "1:Write the tests 2:Then update the docs" {
		t.Fatalf("the list should keep its order: %q", bodies(q))
	}
}

func TestUpNextReachesAnIdleCodexSessionOnlyWhenItCanBePushed(t *testing.T) {
	s, clock := newTestService(t)
	tools := recordPushes(s, false)
	p := queueProject(t, s, "/opt/shop", "Shop")
	hook(t, s, "codex", "SessionStart", "t1", "/opt/shop", nil, gen.Sync)

	// Codex is not installed here, so nothing can reach the idle session.
	if q := lineUp(t, s, p.Handle, "Write the tests"); bodies(q) != "1:Write the tests" {
		t.Fatalf("an instruction went to a Codex session that cannot be pushed: %q", bodies(q))
	}
	// Installed, but the session has been silent too long to trust a push.
	tools.installed.Store(true)
	clock.advance(2 * time.Hour)
	if q := lineUp(t, s, p.Handle, "Then update the docs"); bodies(q) != "1:Write the tests 2:Then update the docs" {
		t.Fatalf("an instruction went to a stale Codex session: %q", bodies(q))
	}
	if msgs, _ := s.ListMessages(ctx, p.Handle); len(msgs) != 0 {
		t.Fatalf("nothing should be on its way: %+v", msgs)
	}
}

func TestUpNextContinuesWhenASessionOpensOrParks(t *testing.T) {
	s, _ := newTestService(t)
	tools := recordPushes(s, false)
	p := queueProject(t, s, "/opt/shop", "Shop")
	if q := lineUp(t, s, p.Handle, "Write the tests"); q.Holding == nil || !strings.Contains(*q.Holding, "No agent session") {
		t.Fatalf("no session: %v", q.Holding)
	}

	// A Claude session opens. It cannot be woken until its first turn ends, and the list says so.
	agentHook(t, s, "s1", "SessionStart", "/opt/shop")
	if q, _ := s.GetQueue(ctx, p.Handle); bodies(q) != "1:Write the tests" || q.Holding == nil || !strings.Contains(*q.Holding, "cannot be woken") {
		t.Fatalf("an open session that cannot be woken: %q %v", bodies(q), q.Holding)
	}
	agentHook(t, s, "s1", "UserPromptSubmit", "/opt/shop")
	if blocked, reason := agentHook(t, s, "s1", "Stop", "/opt/shop"); !blocked || !strings.Contains(reason, "Write the tests") {
		t.Fatalf("at the end of its first turn it gets the instruction: %v %q", blocked, reason)
	}

	// Lined up after the turn ended but before the waiter parked: the waiter takes it at once.
	agentHook(t, s, "s1", "Stop", "/opt/shop")
	lineUp(t, s, p.Handle, "Then update the docs")
	if res := woken(t, park(t, s, "s1")); res.ExitCode != 2 || !strings.Contains(res.Stderr, "Then update the docs") {
		t.Fatalf("the waiter should wake the agent with what is lined up: %+v", res)
	}
	msgs, _ := s.ListMessages(ctx, p.Handle)
	ids := []string{}
	for _, m := range msgs {
		ids = append(ids, m.Id)
	}
	if _, err := s.AckInbox(ctx, p.Handle, ids, "", "claude:s1"); err != nil {
		t.Fatal(err)
	}
	agentHook(t, s, "s1", "SessionEnd", "/opt/shop")

	// A Codex session opens and can be pushed: the list continues at once.
	tools.installed.Store(true)
	lineUp(t, s, p.Handle, "Then open a draft pull request")
	hook(t, s, "codex", "SessionStart", "t1", "/opt/shop", nil, gen.Sync)
	waitFor(t, func() bool {
		q, _ := s.GetQueue(ctx, p.Handle)
		return len(q.Entries) == 0 && len(tools.pushed()) == 1
	})
	if runs := tools.pushed(); !strings.Contains(strings.Join(runs[0].args, " "), "Then open a draft pull request") {
		t.Fatalf("the instruction should be pushed into the new session: %+v", runs)
	}
}
