package core

import (
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// hookSays is a hook call of a command that says which versions it and its files are; "" for a
// command from before that.
func hookSays(t *testing.T, s *Service, agent, event, session, tools, plugin string) string {
	t.Helper()
	hc := gen.HookContext{Cwd: "/opt/shop", Root: ptr("/opt/shop"), Host: ptr("testhost"), User: ptr("root")}
	if tools != "" {
		hc.Tools = &tools
	}
	if plugin != "" {
		hc.Plugin = &plugin
	}
	res, err := s.HandleHook(ctx, agent, gen.HookRequest{Native: map[string]any{"hook_event_name": event, "session_id": session, "cwd": "/opt/shop"}, Ctx: hc})
	if err != nil {
		t.Fatal(err)
	}
	if res.Stdout == "" {
		return ""
	}
	return additionalContext(t, res, event)
}

// A session whose command is older than the server lacks tools and rules. It is told so at its
// start and then at most once a day, and the human sees it on the session.
func TestASessionIsToldThatItsCommandIsBehind(t *testing.T) {
	s, clock := newTestService(t)
	s.Version = "0.13.0"
	mustProject(t, s, "/opt/shop")

	start := hookSays(t, s, "claude", "SessionStart", "old-1", "0.11.0", "0.11.0")
	for _, want := range []string{"The AIPM on this machine is behind the server", "the aipm command here is 0.11.0", "the server is 0.13.0", "Tell the human",
		"go install github.com/7c/aipm/cmd/aipm@v0.13.0", "aipm install available", "aipm version"} {
		if !strings.Contains(start, want) {
			t.Errorf("the start of a session that is behind does not say %q:\n%s", want, start)
		}
	}
	if sess := sessionOf(t, s, "claude:old-1"); deref(sess.Tools, "") != "0.11.0" || deref(sess.Plugin, "") != "0.11.0" ||
		!strings.Contains(deref(sess.Behind, ""), "aipm 0.11.0") || !strings.Contains(deref(sess.Behind, ""), "older than the server (0.13.0)") {
		t.Fatalf("what the human sees of it: %+v", sess)
	}

	// A session starts again when it is compacted, resumed or cleared: that is no new session.
	res, err := s.HandleHook(ctx, "claude", gen.HookRequest{Native: map[string]any{"hook_event_name": "SessionStart", "session_id": "old-1", "cwd": "/opt/shop", "source": "compact"},
		Ctx: gen.HookContext{Cwd: "/opt/shop", Root: ptr("/opt/shop"), Host: ptr("testhost"), User: ptr("root"), Tools: ptr("0.11.0"), Plugin: ptr("0.11.0")}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(res.Stdout, "behind the server") {
		t.Fatalf("it is told again when the session is compacted:\n%s", res.Stdout)
	}
	// Not at every prompt: again after a day.
	if again := hookSays(t, s, "claude", "UserPromptSubmit", "old-1", "0.11.0", "0.11.0"); strings.Contains(again, "behind the server") {
		t.Fatalf("it is told again at the next prompt:\n%s", again)
	}
	clock.advance(23 * time.Hour)
	if again := hookSays(t, s, "claude", "UserPromptSubmit", "old-1", "0.11.0", "0.11.0"); strings.Contains(again, "behind the server") {
		t.Fatalf("it is told again within a day:\n%s", again)
	}
	clock.advance(2 * time.Hour)
	if again := hookSays(t, s, "claude", "UserPromptSubmit", "old-1", "0.11.0", "0.11.0"); !strings.Contains(again, "The AIPM on this machine is behind the server") {
		t.Fatalf("it is not told again after a day:\n%s", again)
	}
	if again := hookSays(t, s, "claude", "UserPromptSubmit", "old-1", "0.11.0", "0.11.0"); strings.Contains(again, "behind the server") {
		t.Fatalf("and then at once again:\n%s", again)
	}

	// Once it is updated, nothing is said any more and the session shows nothing.
	clock.advance(25 * time.Hour)
	if now := hookSays(t, s, "claude", "UserPromptSubmit", "old-1", "0.13.0", "0.13.0"); strings.Contains(now, "behind") {
		t.Fatalf("an updated command is still told:\n%s", now)
	}
	if sess := sessionOf(t, s, "claude:old-1"); sess.Behind != nil || deref(sess.Tools, "") != "0.13.0" {
		t.Fatalf("after the update: %+v", sess)
	}
}

// Who is behind, and who is not, by what the versions say for certain.
func TestWhoIsBehind(t *testing.T) {
	for _, c := range []struct {
		name, server, agent, tools, plugin string
		want                               []string // parts of what the agent is told; none: nothing
	}{
		{"the same version", "0.13.0", "claude", "0.13.0", "0.13.0", nil},
		{"a newer command", "0.13.0", "claude", "0.14.0", "0.14.0", nil},
		{"an older command", "0.13.0", "codex", "0.12.1", "0.12.1", []string{"the aipm command here is 0.12.1", "@v0.13.0", "aipm install available"}},
		{"a command that says no version", "0.13.0", "claude", "", "", []string{"the aipm command here does not say its version, so it is older than 0.12", "@v0.13.0"}},
		{"a server between two versions", "0.13.0-dev+1a2b3c4", "claude", "0.12.0", "0.12.0",
			[]string{"the server is 0.13.0-dev+1a2b3c4", "is not published", "ask the human how this machine gets it"}},
		{"another build on the way to the same version", "0.13.0-dev+1a2b3c4", "claude", "0.13.0-dev+5d6e7f8", "0.13.0-dev+5d6e7f8", nil},
		{"a server without a number", "test", "claude", "0.11.0", "0.11.0", nil},
		{"a server without a number, a command without a word", "test", "claude", "", "", nil},
		{"files older than the command", "0.13.0", "claude", "0.13.0", "0.10.0",
			[]string{"The files that AIPM installed into Claude Code here are from 0.10.0", "the aipm command is 0.13.0", "aipm install available"}},
		{"files of Codex older than the command", "0.13.0", "codex", "0.13.0", "0.10.0", []string{"installed into Codex here are from 0.10.0", "aipm install available"}},
		{"both", "0.13.0", "claude", "0.12.0", "0.10.0", []string{"the aipm command here is 0.12.0", "@v0.13.0", "aipm install available"}},
		{"files of which nothing is known", "0.13.0", "claude", "0.13.0", "", nil},
	} {
		told, shown := behindWords(c.server, c.agent, c.tools, c.plugin, true)
		if len(c.want) == 0 {
			if told != "" || shown != "" {
				t.Errorf("%s: nothing is to be said, got %q and %q", c.name, told, shown)
			}
			continue
		}
		if shown == "" {
			t.Errorf("%s: the human is shown nothing", c.name)
		}
		for _, part := range c.want {
			if !strings.Contains(told, part) {
				t.Errorf("%s: the agent is not told %q:\n%s", c.name, part, told)
			}
		}
	}
	// A session that no hook ever spoke for has no command that could say a version.
	if told, shown := behindWords("0.13.0", "claude", "", "", false); told != "" || shown != "" {
		t.Errorf("a session without hooks is called behind: %q %q", told, shown)
	}
}

// A session that is known from the tools alone has no hook that could say a version: it is not
// told that it is behind for that.
func TestASessionWithoutHooksIsNotCalledBehind(t *testing.T) {
	s, _ := newTestService(t)
	s.Version = "0.13.0"
	shop := mustProject(t, s, "/opt/shop")
	if _, err := s.AskDecision(ctx, shop.Handle, gen.DecisionCreate{Question: "Keep the old address?"}, "claude:tools-only"); err != nil {
		t.Fatal(err)
	}
	if sess := sessionOf(t, s, "claude:tools-only"); sess.Behind != nil || sess.Tools != nil {
		t.Fatalf("a session that no hook spoke for: %+v", sess)
	}
}
