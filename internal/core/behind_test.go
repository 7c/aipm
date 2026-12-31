package core

import (
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/ver"
)

// exactly is what a machine is held against when only the version to have itself is enough.
func exactly(have string) wanted { return wanted{have: have, enough: have} }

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

// A session whose command is older than the newest version lacks tools and rules. It is told so at its
// start and then at most once a day, and the human sees it on the session.
func TestASessionIsToldThatItsCommandIsBehind(t *testing.T) {
	s, clock := newTestService(t)
	s.Version = "0.13.0"
	mustProject(t, s, "/opt/shop")

	start := hookSays(t, s, "claude", "SessionStart", "old-1", "0.11.0", "0.11.0")
	for _, want := range []string{"The AIPM on this machine is behind: ", "the aipm command here is 0.11.0", "version 0.13.0 is out", "Tell the human so in your next reply",
		"`go install github.com/7c/aipm/cmd/aipm@v0.13.0`", "`aipm install available`", "Updating is the human's job", "aipm version"} {
		if !strings.Contains(start, want) {
			t.Errorf("the start of a session that is behind does not say %q:\n%s", want, start)
		}
	}
	if sess := sessionOf(t, s, "claude:old-1"); deref(sess.Tools, "") != "0.11.0" || deref(sess.Plugin, "") != "0.11.0" ||
		!strings.Contains(deref(sess.Behind, ""), "aipm 0.11.0") || !strings.Contains(deref(sess.Behind, ""), "older than the newest version (0.13.0)") {
		t.Fatalf("what the human sees of it: %+v", sess)
	}

	// A session starts again when it is compacted, resumed or cleared: that is no new session.
	res, err := s.HandleHook(ctx, "claude", gen.HookRequest{Native: map[string]any{"hook_event_name": "SessionStart", "session_id": "old-1", "cwd": "/opt/shop", "source": "compact"},
		Ctx: gen.HookContext{Cwd: "/opt/shop", Root: ptr("/opt/shop"), Host: ptr("testhost"), User: ptr("root"), Tools: ptr("0.11.0"), Plugin: ptr("0.11.0")}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(res.Stdout, "machine is behind") {
		t.Fatalf("it is told again when the session is compacted:\n%s", res.Stdout)
	}
	// Not at every prompt: again after a day.
	if again := hookSays(t, s, "claude", "UserPromptSubmit", "old-1", "0.11.0", "0.11.0"); strings.Contains(again, "machine is behind") {
		t.Fatalf("it is told again at the next prompt:\n%s", again)
	}
	clock.advance(23 * time.Hour)
	if again := hookSays(t, s, "claude", "UserPromptSubmit", "old-1", "0.11.0", "0.11.0"); strings.Contains(again, "machine is behind") {
		t.Fatalf("it is told again within a day:\n%s", again)
	}
	clock.advance(2 * time.Hour)
	if again := hookSays(t, s, "claude", "UserPromptSubmit", "old-1", "0.11.0", "0.11.0"); !strings.Contains(again, "The AIPM on this machine is behind: ") {
		t.Fatalf("it is not told again after a day:\n%s", again)
	}
	if again := hookSays(t, s, "claude", "UserPromptSubmit", "old-1", "0.11.0", "0.11.0"); strings.Contains(again, "machine is behind") {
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
		// A server on the way to its next version: what is out is the one before, and who has that
		// has all there is to install.
		{"the newest version, with a server on the way to the next", "0.13.0-dev+1a2b3c4", "claude", "0.12.0", "0.12.0", nil},
		{"an older one, with a server on the way to the next", "0.13.0-dev+1a2b3c4", "claude", "0.11.0", "0.11.0",
			[]string{"the aipm command here is 0.11.0", "version 0.12.0 is out", "@v0.12.0`"}},
		{"no version said, with a server on the way to the next", "0.13.0-dev+1a2b3c4", "codex", "", "",
			[]string{"does not say its version, so it is older than 0.12", "version 0.12.0 is out", "@v0.12.0`"}},
		{"the checkout's own build, with a server on the way to the next", "0.13.0-dev+1a2b3c4", "claude", "0.13.0-dev+1a2b3c4", "0.13.0-dev+1a2b3c4", nil},
		{"a try of the next version", "0.13.0-rc.1", "claude", "0.12.0", "0.12.0", []string{"version 0.13.0-rc.1 is out", "@v0.13.0-rc.1`"}},
		{"another build on the way to the same version", "0.13.0-dev+1a2b3c4", "claude", "0.13.0-dev+5d6e7f8", "0.13.0-dev+5d6e7f8", nil},
		{"a server without a number", "test", "claude", "0.11.0", "0.11.0", nil},
		{"a server without a number, a command without a word", "test", "claude", "", "", nil},
		{"files older than the command", "0.13.0", "claude", "0.13.0", "0.10.0",
			[]string{"The files that AIPM installed into Claude Code here are from 0.10.0", "the aipm command is 0.13.0", "aipm install available"}},
		{"files of Codex older than the command", "0.13.0", "codex", "0.13.0", "0.10.0", []string{"installed into Codex here are from 0.10.0", "aipm install available"}},
		{"both", "0.13.0", "claude", "0.12.0", "0.10.0", []string{"the aipm command here is 0.12.0", "@v0.13.0", "aipm install available"}},
		{"files of which nothing is known", "0.13.0", "claude", "0.13.0", "", nil},
	} {
		// The version before the server's is 0.12.0 in all of these.
		told, shown := behindWords(exactly(ver.ToHave(c.server, "0.12.0")), c.agent, c.tools, c.plugin, true)
		if strings.Contains(told, "not published") || strings.Contains(told, "ask the human how") {
			t.Errorf("%s: it is told of something that nobody can install:\n%s", c.name, told)
		}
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
	if told, shown := behindWords(exactly("0.13.0"), "claude", "", "", false); told != "" || shown != "" {
		t.Errorf("a session without hooks is called behind: %q %q", told, shown)
	}
}

// Updating the AIPM of a machine is the human's job (the human, 2026-12-30). The notice says what is
// behind and what the human runs, for the agent to pass on: it is never told to update, nor asked to
// get the human's word for it, which is an offer to do it.
func TestUpdatingIsTheHumansJob(t *testing.T) {
	for name, c := range map[string]struct{ tools, plugin string }{
		"an older command":               {"0.11.0", "0.11.0"},
		"a command that says no version": {"", ""},
		"files older than the command":   {"0.12.0", "0.10.0"},
	} {
		told, _ := behindWords(exactly("0.12.0"), "claude", c.tools, c.plugin, true)
		for _, want := range []string{"Tell the human so in your next reply, with what they run to update", "`aipm install available`",
			"Updating is the human's job: never do it by yourself, and do not offer to do it."} {
			if !strings.Contains(told, want) {
				t.Errorf("%s: the agent is not told %q:\n%s", name, want, told)
			}
		}
		for _, never := range []string{"without their word", "To update", "Then: "} {
			if strings.Contains(told, never) {
				t.Errorf("%s: %q reads as something for the agent to do:\n%s", name, never, told)
			}
		}
	}
}

// A board that runs a build on the way to its next version does not call a machine behind that has
// the newest version there is to install. It did, in 0.12.0, with nothing to install.
func TestAServerOnTheWayAsksForWhatIsOut(t *testing.T) {
	s, _ := newTestService(t)
	s.Version, s.Published = "0.13.0-dev+1a2b3c4", "0.12.0"
	mustProject(t, s, "/opt/shop")
	if start := hookSays(t, s, "claude", "SessionStart", "newest-1", "0.12.0", "0.12.0"); strings.Contains(start, "is behind") {
		t.Fatalf("a session with the newest version is told that it is behind:\n%s", start)
	}
	if sess := sessionOf(t, s, "claude:newest-1"); sess.Behind != nil {
		t.Fatalf("and shows it: %+v", sess.Behind)
	}
	start := hookSays(t, s, "claude", "SessionStart", "older-1", "0.11.0", "0.11.0")
	for _, want := range []string{"The AIPM on this machine is behind: the aipm command here is 0.11.0, and version 0.12.0 is out.", "`go install github.com/7c/aipm/cmd/aipm@v0.12.0`", "`aipm install available`"} {
		if !strings.Contains(start, want) {
			t.Errorf("an older session is not told %q:\n%s", want, start)
		}
	}
	if sess := sessionOf(t, s, "claude:older-1"); deref(sess.Behind, "") != "aipm 0.11.0, older than the newest version (0.12.0)" {
		t.Fatalf("what the human sees of it: %q", deref(sess.Behind, ""))
	}
	// A server that knows of no version before its own says nothing rather than something vague.
	s.Published = ""
	if start := hookSays(t, s, "claude", "SessionStart", "older-2", "0.11.0", "0.11.0"); strings.Contains(start, "is behind") {
		t.Fatalf("a server that cannot name a version to install calls a session behind:\n%s", start)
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

// The human, asked whether a machine should count as behind when a new version changes nothing
// on the agents' side (2026-12-31): "i agree" that it should not. They had just updated every
// machine, and the next version, which changed only the board, called all of them behind again.
func TestAMachineIsBehindOnlyWhenTheAgentsSideChanged(t *testing.T) {
	s, _ := newTestService(t)
	// A board on the way to 0.16.0. Before it 0.15.0 was out, which gave agents nothing that
	// 0.14.0 had not.
	s.Version, s.Published, s.AgentsSince, s.PublishedAgentsSince = "0.16.0-dev+1a2b3c4", "0.15.0", "0.16.0", "0.14.0"
	mustProject(t, s, "/opt/shop")
	if got := s.Enough(); got != "0.14.0" {
		t.Fatalf("what is enough: %q", got)
	}

	// On the version since which the agents' side is the same, a machine misses nothing.
	for session, version := range map[string]string{"same-1": "0.14.0", "same-2": "0.15.0"} {
		if start := hookSays(t, s, "claude", "SessionStart", session, version, version); strings.Contains(start, "behind") || strings.Contains(start, "go install") {
			t.Errorf("a machine on %s is told that it is behind:\n%s", version, start)
		}
		if sess := sessionOf(t, s, "claude:"+session); sess.Behind != nil {
			t.Errorf("a machine on %s is shown as behind: %q", version, *sess.Behind)
		}
	}
	// One version before that it lacks something: it is told, with the newest version to install.
	start := hookSays(t, s, "claude", "SessionStart", "older-1", "0.13.0", "0.13.0")
	for _, want := range []string{"The AIPM on this machine is behind: ", "the aipm command here is 0.13.0", "version 0.15.0 is out", "`go install github.com/7c/aipm/cmd/aipm@v0.15.0`"} {
		if !strings.Contains(start, want) {
			t.Errorf("a machine on 0.13.0 is not told %q:\n%s", want, start)
		}
	}

	want := s.wanted()
	for _, c := range []struct {
		tools, plugin string
		level         gen.VersionLevel
	}{
		{"0.14.0", "0.14.0", gen.VersionUpToDate},
		{"0.15.0", "0.15.0", gen.VersionUpToDate},
		// The files of 0.14.0 are the files of 0.15.0.
		{"0.15.0", "0.14.0", gen.VersionUpToDate},
		{"0.13.0", "0.13.0", gen.VersionOlder},
		{"0.13.0", "", gen.VersionOlder},
		// Files from before the agents' side changed lack something.
		{"0.14.0", "0.13.0", gen.VersionFilesOlder},
		{"0.15.0", "0.12.0", gen.VersionFilesOlder},
		{"", "", gen.VersionNotSaid},
		// A command newer than anything the server knows: only it can tell what its files lack.
		{"0.16.0-dev+9z8y7x6", "0.15.0", gen.VersionFilesOlder},
		{"0.16.0-dev+9z8y7x6", "0.16.0-dev+9z8y7x6", gen.VersionUpToDate},
	} {
		if got := versionLevel(want, c.tools, c.plugin); got != c.level {
			t.Errorf("a command %q with files %q stands at %d, want %d", c.tools, c.plugin, got, c.level)
		}
	}

	// The map of versions says what machines are compared with, beside what is the newest.
	m, err := s.VersionMap(ctx, time.Time{}, 7)
	if err != nil || deref(m.Newest, "") != "0.15.0" || deref(m.Enough, "") != "0.14.0" {
		t.Fatalf("the map of versions: newest %q, enough %q, %v", deref(m.Newest, ""), deref(m.Enough, ""), err)
	}
	// One machine, by what it said last: 0.13.0, which lacks something.
	if len(m.Machines) != 1 || m.Machines[0].Tools != "0.13.0" || m.Machines[0].Level != gen.VersionOlder || !strings.Contains(deref(m.Machines[0].Behind, ""), "aipm 0.13.0") {
		t.Errorf("the machine on the map: %+v", m.Machines)
	}
	// Updated to the version that is enough, it is up to date, though a newer one is out.
	hookSays(t, s, "claude", "SessionStart", "same-3", "0.14.0", "0.14.0")
	if m, err = s.VersionMap(ctx, time.Time{}, 7); err != nil || len(m.Machines) != 1 || m.Machines[0].Tools != "0.14.0" || m.Machines[0].Level != gen.VersionUpToDate || m.Machines[0].Behind != nil {
		t.Errorf("the machine after its update to 0.14.0: %+v %v", m.Machines, err)
	}

	// The version that goes out next changed the agents' side: then every machine before it is behind.
	s.Version = "0.16.0"
	if got := s.Enough(); got != "0.16.0" {
		t.Fatalf("what is enough once 0.16.0 is out: %q", got)
	}
	start = hookSays(t, s, "claude", "SessionStart", "next-1", "0.15.0", "0.15.0")
	if !strings.Contains(start, "the aipm command here is 0.15.0") || !strings.Contains(start, "version 0.16.0 is out") {
		t.Errorf("a machine on 0.15.0 when 0.16.0 changed the agents' side:\n%s", start)
	}
	// And one that did not change it leaves them alone.
	s.AgentsSince = "0.14.0"
	if start := hookSays(t, s, "claude", "SessionStart", "next-2", "0.15.0", "0.15.0"); strings.Contains(start, "behind") {
		t.Errorf("a machine on 0.15.0 when 0.16.0 changed nothing for agents:\n%s", start)
	}
	// What the server tells a command that asks is about the server's own build. One on the way
	// whose agents' side changed gives agents something that no published version has: then it
	// says nothing, and the command is not told that it lacks nothing.
	s.Version, s.AgentsSince, s.PublishedAgentsSince = "0.16.0-dev+1a2b3c4", "0.16.0", "0.14.0"
	if got := s.EnoughForCommands(); got != "" || s.Enough() != "0.14.0" {
		t.Errorf("a build on the way that changed the agents' side tells a command that %q is enough; machines are held against %q", got, s.Enough())
	}
	s.Version = "0.15.1-0.20261230120000-abcdef012345"
	if got := s.EnoughForCommands(); got != "" {
		t.Errorf("a commit after a version that changed the agents' side tells a command that %q is enough", got)
	}
	// One that did not change it says which version is enough, and so does a published one.
	s.Version, s.AgentsSince = "0.16.0-dev+1a2b3c4", "0.14.0"
	if got := s.EnoughForCommands(); got != "0.14.0" {
		t.Errorf("a build on the way that changed nothing for agents: %q", got)
	}
	s.Version, s.AgentsSince = "0.16.0", "0.16.0"
	if got := s.EnoughForCommands(); got != "0.16.0" {
		t.Errorf("a published version that changed the agents' side: %q", got)
	}
	// A command of the server's own build on the way has its files held against what that build
	// says of itself: files of 0.15.0 are its files when nothing changed for agents since 0.14.0.
	s.Version, s.AgentsSince, s.PublishedAgentsSince = "0.16.0-dev+1a2b3c4", "0.14.0", "0.14.0"
	if got := versionLevel(s.wanted(), "0.16.0-dev+1a2b3c4", "0.15.0"); got != gen.VersionUpToDate {
		t.Errorf("the server's own build with files of 0.15.0, when nothing changed since 0.14.0: level %d", got)
	}
	s.AgentsSince = "0.16.0"
	if got := versionLevel(s.wanted(), "0.16.0-dev+1a2b3c4", "0.15.0"); got != gen.VersionFilesOlder {
		t.Errorf("the server's own build with files of 0.15.0, when its agents' side changed: level %d", got)
	}
	// Where the server cannot say since when, a machine needs the newest version itself, as before.
	s.Version, s.PublishedAgentsSince = "0.16.0-dev+1a2b3c4", ""
	if got := s.Enough(); got != "0.15.0" {
		t.Errorf("what is enough when nothing is known: %q", got)
	}
}
