package core

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// agHook sends a hook event the way Antigravity names it: camelCase, with the conversation id.
func agHook(t *testing.T, s *Service, event, conversation, cwd string, extra map[string]any) gen.HookResponse {
	t.Helper()
	native := map[string]any{"hookEventName": event, "conversationId": conversation, "cwd": cwd}
	for k, v := range extra {
		native[k] = v
	}
	sync := gen.Sync
	res, err := s.HandleHook(ctx, "antigravity", gen.HookRequest{Native: native,
		Ctx: gen.HookContext{Cwd: cwd, Root: ptr("/opt/shop"), Host: ptr("testhost"), User: ptr("root"), Mode: &sync}})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// agOutput reads what an Antigravity hook prints. Antigravity parses it strictly: anything but
// JSON with the keys of that event makes the whole output invalid, and nothing reaches the agent.
func agOutput(t *testing.T, res gen.HookResponse, allowed ...string) map[string]any {
	t.Helper()
	out := map[string]any{}
	if err := json.Unmarshal([]byte(res.Stdout), &out); err != nil {
		t.Fatalf("an Antigravity hook must always print JSON, got %q", res.Stdout)
	}
	for k := range out {
		ok := false
		for _, a := range allowed {
			ok = ok || k == a
		}
		if !ok {
			t.Fatalf("Antigravity would reject the key %q: %s", k, res.Stdout)
		}
	}
	return out
}

// injected is the text of the system messages an Antigravity hook injects.
func injected(t *testing.T, res gen.HookResponse) string {
	t.Helper()
	out := agOutput(t, res, "injectSteps")
	steps, _ := out["injectSteps"].([]any)
	var texts []string
	for _, step := range steps {
		m, _ := step.(map[string]any)
		if len(m) != 1 || m["systemMessage"] == nil {
			t.Fatalf("each step must be one systemMessage: %s", res.Stdout)
		}
		inner, _ := m["systemMessage"].(map[string]any)
		text, _ := inner["systemMessage"].(string)
		texts = append(texts, text)
	}
	return strings.Join(texts, "\n")
}

func TestAntigravityHookLifecycle(t *testing.T) {
	s, _ := newTestService(t)
	const conv = "01f5c5de-f6f9-4d1d-91bf-8c10c3d4786c"
	const sid = "antigravity:" + conv

	// Outside a project the session is listed, and the hook says nothing, in valid JSON.
	res := agHook(t, s, "SessionStart", conv, "/opt/shop", nil)
	if text := injected(t, res); text != "" || res.ExitCode != 0 {
		t.Fatalf("an untracked session gets nothing: %+v", res)
	}
	ov, _ := s.Overview(ctx)
	if len(ov.UntrackedSessions) != 1 || ov.UntrackedSessions[0].Id != sid || ov.UntrackedSessions[0].Agent != gen.Antigravity {
		t.Fatalf("the untracked Antigravity session: %+v", ov.UntrackedSessions)
	}

	p := mustProject(t, s, "root@/opt/shop")
	if _, err := s.CreatePlan(ctx, p.Handle, samplePlan(), sid); err != nil {
		t.Fatal(err)
	}
	const other = "9fa045f1-32cb-4d86-99c3-586bdc69d6d7"
	text := injected(t, agHook(t, s, "SessionStart", other, "/opt/shop", nil))
	for _, want := range []string{p.Handle, "Stripe migration", "personal data"} {
		if !strings.Contains(text, want) {
			t.Fatalf("a new conversation is told where the project stands (%q):\n%s", want, text)
		}
	}
	if st := sessionState(t, s, "antigravity:"+other); st != gen.SessionIdle {
		t.Fatalf("after its start the session is idle, not %s", st)
	}

	// The start of a turn is a prompt; later model calls of the same turn are mid-turn.
	if text := injected(t, agHook(t, s, "PreInvocation", conv, "/opt/shop", map[string]any{"invocationNum": float64(0)})); text != "" {
		t.Fatalf("nothing pending, nothing to inject: %q", text)
	}
	if st := sessionState(t, s, sid); st != gen.SessionWorking {
		t.Fatalf("a turn started: working, not %s", st)
	}
	note, err := s.CreateNote(ctx, p.Handle, gen.NoteCreate{Body: "Please also update the changelog", Item: ptr("M1")})
	if err != nil {
		t.Fatal(err)
	}
	text = injected(t, agHook(t, s, "PreInvocation", conv, "/opt/shop", map[string]any{"invocationNum": float64(2)}))
	if !strings.Contains(text, "update the changelog") || !strings.Contains(text, note.Id) {
		t.Fatalf("a note reaches the agent before its next model call:\n%s", text)
	}
	msgs, err := s.ListMessages(ctx, p.Handle)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range msgs {
		if m.Id == note.Id && (m.DeliveredVia == nil || *m.DeliveredVia != "mid-turn") {
			t.Fatalf("delivered mid-turn: %+v", m.DeliveredVia)
		}
	}

	// An answer that arrives while the agent works keeps it going when it would stop.
	d, err := s.AskDecision(ctx, p.Handle, gen.DecisionCreate{Question: "Keep v1 webhooks?", Item: ptr("M2")}, sid)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AnswerDecision(ctx, d.Id, gen.DecisionAnswer{Text: ptr("drop them")}); err != nil {
		t.Fatal(err)
	}
	stop := map[string]any{"terminationReason": "NO_TOOL_CALL", "continuationActive": false, "fullyIdle": true}
	out := agOutput(t, agHook(t, s, "Stop", conv, "/opt/shop", stop), "decision", "reason")
	if out["decision"] != "continue" || !strings.HasPrefix(out["reason"].(string), StopGateLead) || !strings.Contains(out["reason"].(string), "drop them") {
		t.Fatalf("the stop continues with the answer: %+v", out)
	}
	if st := sessionState(t, s, sid); st != gen.SessionWorking {
		t.Fatalf("kept going: working, not %s", st)
	}
	if got, _ := s.GetDecision(ctx, d.Id); got.Delivery.Via == nil || *got.Delivery.Via != "stop-gate" {
		t.Fatalf("delivered at the stop: %+v", got.Delivery)
	}
	stop["continuationActive"] = true
	if out := agOutput(t, agHook(t, s, "Stop", conv, "/opt/shop", stop), "decision", "reason"); len(out) != 0 {
		t.Fatalf("nothing more: the agent may stop: %+v", out)
	}
	if st := sessionState(t, s, sid); st != gen.SessionIdle {
		t.Fatalf("stopped: idle, not %s", st)
	}

	// When the human cancelled the turn, the stop is theirs: a note waits for the next turn.
	if _, err := s.CreateNote(ctx, p.Handle, gen.NoteCreate{Body: "Use the staging database"}); err != nil {
		t.Fatal(err)
	}
	stop = map[string]any{"terminationReason": "USER_CANCELED", "continuationActive": false}
	if out := agOutput(t, agHook(t, s, "Stop", conv, "/opt/shop", stop), "decision", "reason"); len(out) != 0 {
		t.Fatalf("a cancelled turn is not continued: %+v", out)
	}
	if text := injected(t, agHook(t, s, "PreInvocation", conv, "/opt/shop", map[string]any{"invocationNum": float64(0)})); !strings.Contains(text, "staging database") {
		t.Fatalf("the note comes with the next prompt:\n%s", text)
	}

	// Events AIPM does not use still get valid JSON, and change nothing.
	for event, want := range map[string]string{"PostInvocation": "{}", "PostToolUse": "{}", "PreToolUse": `{"decision":"allow"}`} {
		if res := agHook(t, s, event, conv, "/opt/shop", nil); strings.TrimSpace(res.Stdout) != want {
			t.Fatalf("%s prints %s: %q", event, want, res.Stdout)
		}
	}
}

// What AIPM keeps of Antigravity's hook input: never the human's words or the tool's arguments.
func TestAntigravityHookInputIsSlimmed(t *testing.T) {
	slim, left := SlimHook(map[string]any{
		"hookEventName": "Stop", "conversationId": "c1", "cwd": "/opt/shop", "modelName": "auto",
		"transcriptPath": "/root/.gemini/antigravity/brain/c1/t.jsonl", "invocationNum": float64(3),
		"terminationReason": "NO_TOOL_CALL", "continuationActive": true,
		"lastUserInput": "the human's prompt", "toolCall": map[string]any{"name": "run_command"}, "workspacePaths": []any{"/opt/shop"},
	})
	keys := make([]string, 0, len(slim))
	for k := range slim {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if got := strings.Join(keys, ","); got != "continuationActive,conversationId,cwd,hookEventName,invocationNum,modelName,terminationReason,transcriptPath" {
		t.Fatalf("kept: %s", got)
	}
	if got := strings.Join(left, ","); got != "lastUserInput,toolCall,workspacePaths" {
		t.Fatalf("left out: %s", got)
	}
	// A field of another type than expected is left out, not passed on.
	if slim, _ := SlimHook(map[string]any{"invocationNum": "zero", "continuationActive": "yes"}); len(slim) != 0 {
		t.Fatalf("wrong types pass: %+v", slim)
	}
}

// endedAntigravity is a conversation that went silent long ago; where it is kept tells the agy
// command and the app apart.
func endedAntigravity(t *testing.T, s *Service, clock *fakeClock, transcript string) gen.Session {
	t.Helper()
	mustProject(t, s, "root@/opt/shop")
	agHook(t, s, "SessionStart", "c1", "/opt/shop/api", map[string]any{"transcriptPath": transcript})
	clock.advance(48 * time.Hour)
	if err := s.Reap(ctx); err != nil {
		t.Fatal(err)
	}
	all, err := s.ListSessions(ctx, "", true)
	if err != nil || len(all) != 1 || all[0].State != gen.SessionEnded {
		t.Fatalf("one ended conversation: %+v %v", all, err)
	}
	return all[0]
}

func TestWakeResumesAConversationOfTheAgyCommand(t *testing.T) {
	const mine = `{"permissions":{"allow":["mcp(aipm_aipm/*)"]}}`
	for _, c := range []struct{ name, settings, want string }{
		{"no settings of the human", "", mine},
		// agy replaces the list a session setting names, and keeps the others: the human's list goes along.
		{"with what the human allows", `{"model": "m", "permissions": {"allow": ["command(git)"], "deny": ["command(rm)"]}}`,
			`{"permissions":{"allow":["command(git)","mcp(aipm_aipm/*)"]}}`},
		{"already allowed", `{"permissions": {"allow": ["mcp(aipm_aipm/*)", "command(git)"]}}`,
			`{"permissions":{"allow":["mcp(aipm_aipm/*)","command(git)"]}}`},
		{"settings agy cannot read either", `{ // mine`, mine},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, clock := newTestService(t)
			runs := fakeTools(s)
			home := t.TempDir()
			t.Setenv("HOME", home)
			if c.settings != "" {
				dir := filepath.Join(home, ".gemini", "antigravity-cli")
				if err := errors.Join(os.MkdirAll(dir, 0o755), os.WriteFile(filepath.Join(dir, "settings.json"), []byte(c.settings), 0o600)); err != nil {
					t.Fatal(err)
				}
			}
			if got := endedAntigravity(t, s, clock, "/root/.gemini/antigravity-cli/brain/c1/logs/t.jsonl"); !got.Resumable {
				t.Fatalf("a conversation of agy is offered for waking: %+v", got)
			}
			res, err := s.WakeSession(ctx, "antigravity:c1")
			if err != nil || !res.Started || !strings.HasPrefix(res.Command, "agy --conversation c1 ") || strings.Contains(res.Command, WakePrompt) {
				t.Fatalf("wake: %+v %v", res, err)
			}
			if len(*runs) != 1 {
				t.Fatalf("one process: %+v", *runs)
			}
			run := (*runs)[0]
			if run.name != "/usr/local/bin/agy" || run.dir != "/opt/shop/api" {
				t.Fatalf("agy finds a conversation only in the directory it ran in: %+v", run)
			}
			if got := strings.Join(run.args, "|"); got != "--conversation|c1|--settings|"+c.want+"|-p|"+WakePrompt {
				t.Fatalf("arguments: %s", got)
			}
		})
	}
}

// agyList is what "agy conversations list --limit 0" prints (agy 1.6.4), for these conversations.
func agyList(rows ...string) string {
	return "Saved conversations: 9 (total 21.0 MB)\n\nID                                    SIZE      MODIFIED          STATUS  TITLE\n" + strings.Join(rows, "\n") + "\n"
}

const (
	agyClosed = "11111111-7157-4b39-9afd-695891d65b77"
	agyOpen   = "22222222-7157-4b39-9afd-695891d65b77"
	rowClosed = agyClosed + "  544.0 KB  2026-12-28 00:39  idle    Why is the active list empty"
	rowOpen   = agyOpen + "  16.9 MB   2026-12-27 16:27  active  Move the idle workers"
)

// Antigravity does not tell a hook that a conversation was closed, but agy's own list says it.
func TestAClosedConversationOfAgyEndsWithoutWaitingForDays(t *testing.T) {
	s, clock := newTestService(t)
	fakeTools(s)
	var asked []string
	list, fails := agyList(rowClosed, rowOpen), error(nil)
	s.Output = func(_ context.Context, name string, args ...string) (string, error) {
		asked = append(asked, name+" "+strings.Join(args, " "))
		return list, fails
	}
	mustProject(t, s, "root@/opt/shop")
	cli, app := "/root/.gemini/antigravity-cli/brain/c/t.jsonl", "/root/.gemini/antigravity/brain/c/t.jsonl"
	for id, transcript := range map[string]string{agyClosed: cli, agyOpen: cli, "not-in-the-list": cli, "of-the-app": app} {
		agHook(t, s, "SessionStart", id, "/opt/shop", map[string]any{"transcriptPath": transcript})
	}
	state := func(id string) gen.SessionState {
		t.Helper()
		all, err := s.ListSessions(ctx, "", true)
		for _, one := range all {
			if one.NativeId == id {
				return one.State
			}
		}
		t.Fatalf("no session %s: %v", id, err)
		return ""
	}
	reap := func(wait time.Duration) {
		t.Helper()
		clock.advance(wait)
		if err := s.Reap(ctx); err != nil {
			t.Fatal(err)
		}
	}

	reap(time.Minute)
	if len(asked) != 0 {
		t.Fatalf("while they are busy nobody has to ask agy: %v", asked)
	}
	list, fails = "", errors.New("agy is broken")
	reap(20 * time.Minute)
	if state(agyClosed) == gen.SessionEnded || len(asked) != 1 || asked[0] != "/usr/local/bin/agy conversations list --limit 0" {
		t.Fatalf("no answer ends nothing: %s %v", state(agyClosed), asked)
	}
	list, fails = agyList(rowClosed, rowOpen), nil
	reap(time.Minute)
	if len(asked) != 1 {
		t.Fatalf("agy is not started every minute: %v", asked)
	}
	reap(15 * time.Minute)
	for id, ended := range map[string]bool{agyClosed: true, agyOpen: false, "not-in-the-list": false, "of-the-app": false} {
		if got := state(id); (got == gen.SessionEnded) != ended {
			t.Errorf("%s is %s", id, got)
		}
	}
	// A message in it opens it again.
	agHook(t, s, "PreInvocation", agyClosed, "/opt/shop", map[string]any{"invocationNum": float64(0), "transcriptPath": cli})
	if got := state(agyClosed); got != gen.SessionWorking {
		t.Errorf("it goes on: %s", got)
	}
}

// After days without a sign a conversation counts as ended, but its terminal may still be open.
func TestWakeLeavesAConversationAloneThatIsOpenInATerminal(t *testing.T) {
	s, clock := newTestService(t)
	runs := fakeTools(s)
	s.Output = func(context.Context, string, ...string) (string, error) { return agyList(rowOpen), nil }
	mustProject(t, s, "root@/opt/shop")
	agHook(t, s, "SessionStart", agyOpen, "/opt/shop", map[string]any{"transcriptPath": "/root/.gemini/antigravity-cli/brain/c/t.jsonl"})
	clock.advance(48 * time.Hour)
	if err := s.Reap(ctx); err != nil {
		t.Fatal(err)
	}
	_, err := s.WakeSession(ctx, "antigravity:"+agyOpen)
	refused(t, "a second writer", err, 409, "open in a terminal")
	if len(*runs) != 0 {
		t.Errorf("started %+v", *runs)
	}
}

// A conversation of the app belongs to the running app: AIPM does not write into it from outside.
func TestAConversationOfAntigravitysAppIsNotOfferedForResuming(t *testing.T) {
	for _, transcript := range []string{
		"/root/.gemini/antigravity/brain/c1/logs/t.jsonl", "/root/.gemini/antigravity-ide/brain/c1/logs/t.jsonl",
		`C:\Users\ann\.gemini\antigravity\brain\c1\logs\t.jsonl`, "",
	} {
		s, clock := newTestService(t)
		runs := fakeTools(s)
		if got := endedAntigravity(t, s, clock, transcript); got.Resumable {
			t.Errorf("%q: offered for waking: %+v", transcript, got)
		}
		_, err := s.WakeSession(ctx, "antigravity:c1")
		refused(t, "waking it", err, 409, "Antigravity")
		if len(*runs) != 0 {
			t.Errorf("%q: started %+v", transcript, *runs)
		}
	}
	s, clock := newTestService(t)
	if got := endedAntigravity(t, s, clock, `C:\Users\ann\.gemini\antigravity-cli\brain\c1\logs\t.jsonl`); !got.Resumable {
		t.Errorf("a conversation of agy on Windows: %+v", got)
	}
}

func TestAnAntigravityTurnThatFailedDoesNotUseUpUpNext(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	agHook(t, s, "PreInvocation", "c1", "/opt/shop", map[string]any{"invocationNum": float64(0)})
	if _, err := s.AddToQueue(ctx, p.Handle, gen.QueueAdd{Body: "Write the changelog"}); err != nil {
		t.Fatal(err)
	}
	for _, reason := range []string{"ERROR", "MAX_INVOCATIONS", "MAX_TOKEN_BUDGET_EXCEEDED", "USER_CANCELED"} {
		if res := agHook(t, s, "Stop", "c1", "/opt/shop", map[string]any{"terminationReason": reason}); res.Stdout != "{}" {
			t.Errorf("%s: the turn did not end well, so nothing goes on by itself: %s", reason, res.Stdout)
		}
		agHook(t, s, "PreInvocation", "c1", "/opt/shop", map[string]any{"invocationNum": float64(0)})
	}
	if res := agHook(t, s, "Stop", "c1", "/opt/shop", map[string]any{"terminationReason": "NO_TOOL_CALL"}); !strings.Contains(res.Stdout, "Write the changelog") {
		t.Errorf("it finished its turn: %s", res.Stdout)
	}
}

func TestAnAntigravityHelperTakesNothingFromItsConversation(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	agHook(t, s, "SessionStart", "c1", "/opt/shop", nil)
	agHook(t, s, "PreInvocation", "c1", "/opt/shop", map[string]any{"invocationNum": float64(0), "modelName": "big"})
	child := func(event string, num float64) string {
		t.Helper()
		return agHook(t, s, event, "c2", "/opt/shop", map[string]any{"rootConversationId": "c1", "invocationNum": num, "modelName": "small"}).Stdout
	}
	if got := child("SessionStart", 0); got != "{}" {
		t.Errorf("a helper starts: %s", got)
	}
	if _, err := s.CreateNote(ctx, p.Handle, gen.NoteCreate{Body: "Use the blue one"}); err != nil {
		t.Fatal(err)
	}
	if got := child("PreInvocation", 1); got != "{}" {
		t.Errorf("the helper took the human's note: %s", got)
	}
	if got := child("Stop", 0); got != "{}" {
		t.Errorf("the helper was kept going: %s", got)
	}
	if text := injected(t, agHook(t, s, "PreInvocation", "c1", "/opt/shop", map[string]any{"rootConversationId": "c1", "invocationNum": float64(1)})); !strings.Contains(text, "Use the blue one") {
		t.Errorf("the conversation the human opened gets it: %q", text)
	}
	list, err := s.ListSessions(ctx, p.Handle, true)
	if err != nil || len(list) != 1 || list[0].NativeId != "c1" || deref(list[0].Model, "") != "big" {
		t.Errorf("a helper is no session of its own: %+v %v", list, err)
	}
}
