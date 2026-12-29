package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/core"
	"github.com/7c/aipm/internal/httpapi"
)

type fixture struct {
	t   *testing.T
	svc *core.Service
	url string
	dir string // a project directory with a .git marker
	// home is where the agents of the tests keep their files, never those of this machine.
	home string
	// data is where the server of the test keeps its data.
	data string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	return newFixtureWith(t, nil)
}

// newFixtureWith runs the server on the given clock (nil: the real one).
func newFixtureWith(t *testing.T, now func() time.Time) *fixture {
	t.Helper()
	data := t.TempDir()
	svc, err := core.Open(core.Options{DataDir: data, Version: "test", Now: now})
	if err != nil {
		t.Fatal(err)
	}
	svc.HookWait = 200 * time.Millisecond
	srv := httptest.NewServer(httpapi.New(svc, nil, httpapi.Options{Loopback: true}).Handler())
	t.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
		svc.Close()
	})
	dir := filepath.Join(t.TempDir(), "shop")
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "api", "v2"), 0o755); err != nil {
		t.Fatal(err)
	}
	return &fixture{t: t, svc: svc, url: srv.URL, dir: dir, home: t.TempDir(), data: data}
}

// run executes the CLI in the fixture's project directory (or cwd when given).
func (f *fixture) run(stdin string, args ...string) (int, string, string) {
	return f.runIn(f.dir, stdin, args...)
}

func (f *fixture) runIn(cwd, stdin string, args ...string) (int, string, string) {
	f.t.Helper()
	return f.runAs(cwd, stdin, nil, args...)
}

// runEnv is run in cwd with exactly the given environment; nil is that of an agent's session.
func (f *fixture) runEnv(cwd string, env map[string]string, args ...string) (int, string, string) {
	f.t.Helper()
	return f.runAs(cwd, "", env, args...)
}

func (f *fixture) runAs(cwd, stdin string, env map[string]string, args ...string) (int, string, string) {
	f.t.Helper()
	var out, errb bytes.Buffer
	if env == nil {
		env = map[string]string{"AIPM_URL": f.url, "CLAUDE_CODE_SESSION_ID": "abc", "USER": "tester", "HOME": f.home}
	}
	code := Run(Env{Args: args, Stdin: strings.NewReader(stdin), Stdout: &out, Stderr: &errb, Cwd: cwd,
		Getenv: func(k string) string { return env[k] }, Version: "test", LookPath: nowhere})
	return code, out.String(), errb.String()
}

func TestFindRootWalksUpToTheRepository(t *testing.T) {
	base := t.TempDir()
	repo := filepath.Join(base, "repo")
	deep := filepath.Join(repo, "a", "b")
	os.MkdirAll(deep, 0o755)
	os.MkdirAll(filepath.Join(repo, ".git"), 0o755)
	if got := FindRoot(deep); got != repo {
		t.Fatalf("FindRoot(%s) = %s, want %s", deep, got, repo)
	}
	plain := filepath.Join(base, "plain", "x")
	os.MkdirAll(plain, 0o755)
	if got := FindRoot(plain); got != plain {
		t.Fatalf("without a repository the directory itself is the root, got %s", got)
	}
	worktree := filepath.Join(base, "wt")
	os.MkdirAll(filepath.Join(worktree, "src"), 0o755)
	os.WriteFile(filepath.Join(worktree, ".git"), []byte("gitdir: /elsewhere"), 0o644)
	if got := FindRoot(filepath.Join(worktree, "src")); got != worktree {
		t.Fatalf("a .git file marks a worktree root, got %s", got)
	}
}

func TestSessionFromEnv(t *testing.T) {
	cases := []struct {
		env  map[string]string
		want string
	}{
		{map[string]string{"CLAUDE_CODE_SESSION_ID": "abc"}, "claude:abc"},
		{map[string]string{"CODEX_THREAD_ID": "t1"}, "codex:t1"},
		{map[string]string{"ANTIGRAVITY_CONVERSATION_ID": "01f5c5de"}, "antigravity:01f5c5de"},
		{map[string]string{"AIPM_SESSION": "claude:override", "CLAUDE_CODE_SESSION_ID": "abc"}, "claude:override"},
		{map[string]string{}, ""},
	}
	for _, c := range cases {
		if got := SessionFromEnv(func(k string) string { return c.env[k] }); got != c.want {
			t.Errorf("%v: got %q want %q", c.env, got, c.want)
		}
	}
}

func TestAgentWorkflowThroughTheCLI(t *testing.T) {
	f := newFixture(t)

	if code, _, errOut := f.run("", "status"); code != 1 || !strings.Contains(errOut, "aipm project") {
		t.Fatalf("an unregistered directory should explain how to register: %d %q", code, errOut)
	}
	code, out, errOut := f.run("", "project", "--name", "Shop", "--description", "Web shop")
	if code != 0 || !regexp.MustCompile(`Shop \(0x[0-9a-f]{3,4}\)`).MatchString(out) || !strings.Contains(out, "/p/0x") {
		t.Fatalf("project: %d %q %q", code, out, errOut)
	}
	handle := regexp.MustCompile(`0x[0-9a-f]{3,4}`).FindString(out)

	// A subdirectory of the repository resolves to the same project.
	plan := `{"title":"Stripe migration","goal":"Move billing","document":"# Plan","items":[
		{"ref":"M1","title":"Schema changes","children":[{"ref":"P1","title":"Add customer table"}]},
		{"ref":"M2","title":"Refund flow"}]}`
	code, out, errOut = f.runIn(filepath.Join(f.dir, "api", "v2"), plan, "plan", "-f", "-")
	if code != 0 || !strings.Contains(out, "Stripe migration") || !strings.Contains(out, "PL1") {
		t.Fatalf("plan: %d %q %q", code, out, errOut)
	}
	if code, _, errOut = f.run(`{"title":"Bad","items":[{"ref":"M1","title":"M1"}]}`, "plan", "-f", "-"); code != 1 || !strings.Contains(errOut, "human title") {
		t.Fatalf("a rejected plan should print the server's reason: %d %q", code, errOut)
	}

	code, out, _ = f.run("", "item", "M1/P1", "in_progress", "-m", "creating the table")
	if code != 0 || !strings.Contains(out, "Add customer table (P1)") || !strings.Contains(out, "working") {
		t.Fatalf("item: %d %q", code, out)
	}
	code, out, _ = f.run("", "status")
	if code != 0 || !strings.Contains(out, "[working] Add customer table (M1/P1) — creating the table") {
		t.Fatalf("status: %d %q", code, out)
	}
	if code, out, _ = f.run("", "say", "writing migrations"); code != 0 {
		t.Fatalf("say: %d %q", code, out)
	}

	code, out, _ = f.run("", "ask", "Keep v1 webhooks?", "--item", "M2", "--context", "v1 has 3 users",
		"--option", "keep=Keep v1", "--option", "drop=Drop v1", "--recommend", "drop")
	if code != 0 || !strings.Contains(out, "D1") || !strings.Contains(out, "aipm wait") {
		t.Fatalf("ask: %d %q", code, out)
	}
	decisions, _ := f.svc.ListDecisions(context.Background(), handle, "open")
	if len(decisions) != 1 || len(decisions[0].Options) != 2 || decisions[0].Options[1].Recommended == nil ||
		!*decisions[0].Options[1].Recommended || decisions[0].AskedBy == nil || *decisions[0].AskedBy != "claude:abc" {
		t.Fatalf("decision not stored as asked: %+v", decisions)
	}

	if code, out, _ = f.run("", "wait", "--timeout", "1"); code != 3 || !strings.Contains(out, "No message") {
		t.Fatalf("wait without an answer should time out with exit code 3: %d %q", code, out)
	}
	if code, out, _ = f.run("", "inbox"); code != 0 || !strings.Contains(out, "No messages") {
		t.Fatalf("empty inbox: %d %q", code, out)
	}

	type result struct {
		code int
		out  string
	}
	done := make(chan result, 1)
	go func() {
		code, out, _ := f.run("", "wait", "--timeout", "10")
		done <- result{code, out}
	}()
	deadline := time.Now().Add(3 * time.Second)
	for !f.svc.Listening("claude:abc") && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := f.svc.AnswerDecision(context.Background(), decisions[0].Id, gen.DecisionAnswer{Option: ptr("drop"), Text: ptr("nobody uses v1")}); err != nil {
		t.Fatal(err)
	}
	var msgID string
	select {
	case r := <-done:
		if r.code != 0 || !strings.Contains(r.out, "Drop v1") || !strings.Contains(r.out, "nobody uses v1") {
			t.Fatalf("wait should print the answer: %d %q", r.code, r.out)
		}
		msgID = regexp.MustCompile(`msg_[a-z0-9]+`).FindString(r.out)
	case <-time.After(5 * time.Second):
		t.Fatal("wait did not return after the answer")
	}

	if code, out, _ = f.run("", "inbox"); code != 0 || !strings.Contains(out, "nobody uses v1") {
		t.Fatalf("inbox should still show the unacknowledged answer: %d %q", code, out)
	}
	if code, out, _ = f.run("", "ack", msgID, "-m", "v1 is gone"); code != 0 || !strings.Contains(out, "Acknowledged") {
		t.Fatalf("ack: %d %q", code, out)
	}
	if msgs, err := f.svc.ListMessages(context.Background(), handle); err != nil || len(msgs) != 1 || msgs[0].Reply == nil || *msgs[0].Reply != "v1 is gone" {
		t.Fatalf("the human reads what became of it: %+v %v", msgs, err)
	}
	if code, out, _ = f.run("", "inbox"); !strings.Contains(out, "No messages") {
		t.Fatalf("inbox after ack: %d %q", code, out)
	}
	if code, out, _ = f.run("", "resolve", "P1 of M1"); code != 0 || !strings.Contains(out, "Add customer table") || !strings.Contains(out, handle+"/M1/P1") {
		t.Fatalf("resolve: %d %q", code, out)
	}
	if code, out, _ = f.runIn(t.TempDir(), "", "status"); code != 0 || !strings.Contains(out, "Shop ("+handle+")") {
		t.Fatalf("status outside a project lists all projects: %d %q", code, out)
	}
}

func TestHookPipe(t *testing.T) {
	f := newFixture(t)
	f.run("", "project", "--name", "Shop")
	start := `{"hook_event_name":"SessionStart","session_id":"abc","cwd":"` + f.dir + `","source":"startup"}`

	code, out, errOut := f.run(start, "hook", "claude")
	if code != 0 || !strings.Contains(out, `"hookEventName":"SessionStart"`) || !strings.Contains(out, "Shop") || errOut != "" {
		t.Fatalf("hook should print the server's reply: %d %q %q", code, out, errOut)
	}
	if code, out, errOut = f.run("not json", "hook", "claude"); code != 0 || out != "" || errOut != "" {
		t.Fatalf("bad input must never break the agent: %d %q %q", code, out, errOut)
	}

	// The idle waiter keeps polling and exits with code 2 and the message on stderr.
	stop := `{"hook_event_name":"Stop","session_id":"abc","cwd":"` + f.dir + `"}`
	type result struct {
		code     int
		out, err string
	}
	done := make(chan result, 1)
	go func() {
		c, o, e := f.run(stop, "hook", "claude", "--wait")
		done <- result{c, o, e}
	}()
	time.Sleep(500 * time.Millisecond) // spans more than one poll
	handle := regexp.MustCompile(`0x[0-9a-f]{3,4}`).FindString(out + start)
	projects, _ := f.svc.ListProjects(context.Background(), false)
	handle = projects[0].Handle
	if _, err := f.svc.CreateNote(context.Background(), handle, gen.NoteCreate{Body: "run the tests please"}); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-done:
		if r.code != 2 || !strings.Contains(r.err, "run the tests please") || r.out != "" {
			t.Fatalf("waiter: %d out=%q err=%q", r.code, r.out, r.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("waiter did not wake")
	}
}

func TestHookIsSilentWhenTheServerIsDown(t *testing.T) {
	var out, errb bytes.Buffer
	env := map[string]string{"AIPM_URL": "http://127.0.0.1:1"}
	code := Run(Env{Args: []string{"hook", "claude"}, Stdin: strings.NewReader(`{"hook_event_name":"Stop","session_id":"abc","cwd":"/tmp"}`),
		Stdout: &out, Stderr: &errb, Cwd: t.TempDir(), Getenv: func(k string) string { return env[k] }})
	if code != 0 || out.Len() != 0 || errb.Len() != 0 {
		t.Fatalf("hook with no server must exit 0 silently: %d %q %q", code, out.String(), errb.String())
	}
	out.Reset()
	code = Run(Env{Args: []string{"hook", "claude", "--wait"}, Stdin: strings.NewReader(`{"hook_event_name":"Stop","session_id":"abc","cwd":"/tmp"}`),
		Stdout: &out, Stderr: &errb, Cwd: t.TempDir(), Getenv: func(k string) string { return env[k] }, WaitRetry: 10 * time.Millisecond, WaitGiveUp: 50 * time.Millisecond})
	if code != 0 || errb.Len() != 0 {
		t.Fatalf("waiter with no server must give up quietly: %d %q", code, errb.String())
	}
}

func TestHelpVersionAndUnknownCommands(t *testing.T) {
	f := newFixture(t)
	if code, out, _ := f.run("", "version"); code != 0 || !strings.Contains(out, "test") {
		t.Fatalf("version: %d %q", code, out)
	}
	if code, out, _ := f.run("", "help"); code != 0 || !strings.Contains(out, "aipm serve") || !strings.Contains(out, "aipm wait") ||
		!strings.Contains(out, "personal data and credentials") {
		t.Fatalf("help: %d %q", code, out)
	}
	for _, args := range [][]string{{"login", "--help"}, {"connect", "-h"}, {"token", "--help"}, {"serve", "--help"}, {"mcp", "--help"}, {"hook", "--help"}, {"hook", "-h"},
		{"token", "list", "-h"}, {"vault", "run", "V1", "--help", "--", "true"}, {"vault", "serve", "--help"}, {"service", "install", "--help"}} {
		if code, out, _ := f.run("", args...); code != 0 || !strings.Contains(out, "aipm connect <address>") {
			t.Errorf("%v should print the help and do nothing: %d %q", args, code, out)
		}
	}
	if code, _, errOut := f.run("", "frobnicate"); code != 2 || !strings.Contains(errOut, "unknown command") {
		t.Fatalf("unknown command: %d %q", code, errOut)
	}
	if code, _, errOut := f.run("", "item"); code != 2 || !strings.Contains(errOut, "usage") {
		t.Fatalf("missing arguments should print usage: %d %q", code, errOut)
	}
}

func TestHookReportsWhetherTheSessionIsAttended(t *testing.T) {
	f := newFixture(t)
	f.run("", "project", "--name", "Shop")
	for native, value := range map[string]string{"headless": "0", "interactive": "1", "unknown": ""} {
		var out, errb bytes.Buffer
		env := map[string]string{"AIPM_URL": f.url, "CLAUDE_CODE_SESSION_ATTENDED": value}
		payload := `{"hook_event_name":"SessionStart","session_id":"` + native + `","cwd":"` + f.dir + `"}`
		if code := Run(Env{Args: []string{"hook", "claude"}, Stdin: strings.NewReader(payload), Stdout: &out, Stderr: &errb,
			Cwd: f.dir, Getenv: func(k string) string { return env[k] }}); code != 0 {
			t.Fatalf("hook: %d %s", code, errb.String())
		}
	}
	sessions, err := f.svc.ListSessions(context.Background(), "", true)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, s := range sessions {
		switch {
		case s.Attended == nil:
			got[s.NativeId] = "unknown"
		case *s.Attended:
			got[s.NativeId] = "interactive"
		default:
			got[s.NativeId] = "headless"
		}
	}
	for _, name := range []string{"headless", "interactive", "unknown"} {
		if got[name] != name {
			t.Errorf("session %q recorded as %q", name, got[name])
		}
	}
}

func TestWaitSurvivesAServerOutage(t *testing.T) {
	f := newFixture(t)
	f.run("", "project", "--name", "Shop")
	projects, _ := f.svc.ListProjects(context.Background(), false)
	handle := projects[0].Handle

	// A front door that can be shut, standing in for a server that is being restarted.
	target, _ := url.Parse(f.url)
	backend := httputil.NewSingleHostReverseProxy(target)
	var down atomic.Bool
	door := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down.Load() && strings.Contains(r.URL.Path, "/inbox") {
			conn, _, _ := w.(http.Hijacker).Hijack()
			conn.Close()
			return
		}
		backend.ServeHTTP(w, r)
	}))
	defer door.Close()

	run := func(giveUp time.Duration, args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		env := map[string]string{"AIPM_URL": door.URL, "CLAUDE_CODE_SESSION_ID": "abc"}
		code := Run(Env{Args: args, Stdout: &out, Stderr: &errb, Cwd: f.dir, Getenv: func(k string) string { return env[k] },
			WaitRetry: 20 * time.Millisecond, WaitGiveUp: giveUp})
		return code, out.String(), errb.String()
	}

	down.Store(true)
	type result struct {
		code int
		out  string
	}
	done := make(chan result, 1)
	go func() {
		code, out, _ := run(5*time.Second, "wait", "--timeout", "20")
		done <- result{code, out}
	}()
	time.Sleep(200 * time.Millisecond) // several failed attempts
	select {
	case r := <-done:
		t.Fatalf("wait must keep trying while the server is away, but it returned %d %q", r.code, r.out)
	default:
	}
	down.Store(false)
	deadline := time.Now().Add(3 * time.Second)
	for !f.svc.Listening("claude:abc") && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	f.svc.CreateNote(context.Background(), handle, gen.NoteCreate{Body: "the server is back"})
	select {
	case r := <-done:
		if r.code != 0 || !strings.Contains(r.out, "the server is back") {
			t.Fatalf("wait should pick up where it left off: %d %q", r.code, r.out)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("wait did not recover after the outage")
	}

	// It does not wait for ever on a server that stays away.
	down.Store(true)
	if code, _, errOut := run(100*time.Millisecond, "wait", "--timeout", "20"); code != 1 || !strings.Contains(errOut, "not reachable") {
		t.Fatalf("wait should give up with an explanation when the server stays away: %d %q", code, errOut)
	}
}

func TestProjectStacksFromTheCLI(t *testing.T) {
	f := newFixture(t)
	code, out, errOut := f.run("", "project", "--name", "Shop", "--stack", "Go", "--stack", "react")
	if code != 0 || !strings.Contains(out, "go, react") {
		t.Fatalf("project --stack: %d %q %q", code, out, errOut)
	}
	projects, _ := f.svc.ListProjects(context.Background(), false)
	if strings.Join(projects[0].Stacks, ",") != "go,react" {
		t.Fatalf("stacks not stored: %v", projects[0].Stacks)
	}
	if code, out, _ = f.run("", "status"); code != 0 || !strings.Contains(out, "go, react") {
		t.Fatalf("status should show the stacks: %q", out)
	}
	// A comma-separated list works too, and too many is refused with the reason.
	if code, _, errOut = f.run("", "project", "--stacks", "go,react,shell,docker,make"); code != 1 || !strings.Contains(errOut, "dominant") {
		t.Fatalf("too many stacks: %d %q", code, errOut)
	}
	if code, out, _ = f.run("", "project", "--stacks", "rust, wasm"); code != 0 || !strings.Contains(out, "rust, wasm") {
		t.Fatalf("project --stacks: %d %q", code, out)
	}
	// Registering again without stacks keeps them.
	f.run("", "project")
	projects, _ = f.svc.ListProjects(context.Background(), false)
	if strings.Join(projects[0].Stacks, ",") != "rust,wasm" {
		t.Fatalf("stacks should be kept when not mentioned: %v", projects[0].Stacks)
	}
}

// Somebody who types the command by hand would wait for ever: the event comes from the agent.
func TestHookTypedByHandExplainsItself(t *testing.T) {
	for _, agent := range []string{"claude", "codex"} {
		var out, errb bytes.Buffer
		stdin := strings.NewReader("")
		code := Run(Env{Args: []string{"hook", agent}, Stdin: stdin, Stdout: &out, Stderr: &errb, Cwd: t.TempDir(),
			Getenv: func(string) string { return "" }, IsTerminal: func(s any) bool { return s == any(stdin) }})
		if code != 1 || out.String() != "" || !strings.Contains(errb.String(), "aipm install "+agent) {
			t.Errorf("%s: %d %q %q", agent, code, out.String(), errb.String())
		}
	}
}

// The hook pipe sends what the server needs to know about the session, and not what was said in it.
func TestTheHookPipeSendsNoPromptsAndNoOutput(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		got = string(raw)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"exit_code":0,"stdout":"","stderr":"","retry":false}`)
	}))
	defer srv.Close()
	dir := t.TempDir()
	in := `{"hook_event_name":"PostToolBatch","session_id":"abc","cwd":"` + dir + `","model":"m1","prompt":"private words","last_assistant_message":"private words","tool_calls":[{"output":"private words"}]}`
	env := map[string]string{"AIPM_URL": srv.URL, "USER": "tester"}
	code := Run(Env{Args: []string{"hook", "claude"}, Stdin: strings.NewReader(in), Stdout: io.Discard, Stderr: io.Discard, Cwd: dir,
		Getenv: func(k string) string { return env[k] }, Version: "test", LookPath: nowhere})
	if code != 0 || !strings.Contains(got, `"session_id":"abc"`) || !strings.Contains(got, `"model":"m1"`) || !strings.Contains(got, `"cwd":"`+dir) {
		t.Fatalf("the server should hear of the session: %d %s", code, got)
	}
	if strings.Contains(got, "private words") {
		t.Errorf("what was said in the session was sent: %s", got)
	}
}

func TestAnAgentThatAsksAgainHearsWhatTheHumanSaid(t *testing.T) {
	f := newFixture(t)
	f.run("", "project", "--name", "Shop")
	ask := func() string {
		code, out, errOut := f.run("", "ask", "Drop the old orders table?", "--option", "yes=Drop it", "--option", "no=Keep it")
		if code != 0 {
			t.Fatalf("ask: %d %q", code, errOut)
		}
		return out
	}
	if out := ask(); strings.Contains(out, "before") {
		t.Fatalf("the first time: %q", out)
	}
	open, err := f.svc.ListDecisions(context.Background(), "", "open")
	if err != nil || len(open) != 1 {
		t.Fatal(open, err)
	}
	if _, err := f.svc.AnswerDecision(context.Background(), open[0].Id, gen.DecisionAnswer{Option: ptr("yes")}); err != nil {
		t.Fatal(err)
	}
	out := ask()
	for _, want := range []string{"D2", "before", "D1", "Drop it", "aipm close <code> --not-needed", "another case"} {
		if !strings.Contains(out, want) {
			t.Errorf("should say %q: %q", want, out)
		}
	}
	cs := connectMCP(t, f, f.dir)
	if text, isErr := call(t, cs, "decision_ask", map[string]any{"question": "Drop the old orders table?"}); isErr || !strings.Contains(text, "decision_close") || strings.Contains(text, "aipm close") {
		t.Errorf("in the words of the tools: %v %q", isErr, text)
	}
}
