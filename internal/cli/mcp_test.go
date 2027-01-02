package cli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/core"
	"github.com/7c/aipm/internal/httpapi"
)

// connectMCP starts the MCP server for the fixture's project directory and returns a client session.
func connectMCP(t *testing.T, f *fixture, cwd string) *mcp.ClientSession {
	t.Helper()
	return connectMCPWith(t, cwd, map[string]string{"AIPM_URL": f.url, "CLAUDE_CODE_SESSION_ID": "abc", "USER": "tester", "HOME": f.home})
}

// connectMCPWith does the same with exactly the given environment.
func connectMCPWith(t *testing.T, cwd string, env map[string]string) *mcp.ClientSession {
	t.Helper()
	server := NewMCPServer(Env{Cwd: cwd, Getenv: func(k string) string { return env[k] }, Version: "test", LookPath: nowhere})
	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()
	if _, err := server.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func call(t *testing.T, cs *mcp.ClientSession, tool string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	var text []string
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			text = append(text, tc.Text)
		}
	}
	return strings.Join(text, "\n"), res.IsError
}

// Personal data and credentials do not belong on the board. Every agent is told so without
// anyone asking: in the opening (some agents keep nothing else), in the rules, and on every
// tool that takes words of its own, because a subagent may see only the tools.
func TestAgentsAreToldToKeepPrivateDataOut(t *testing.T) {
	f := newFixture(t)
	cs := connectMCP(t, f, f.dir)
	rule := regexp.MustCompile(`(?i)personal data.*credentials`)

	text := cs.InitializeResult().Instructions
	if !rule.MatchString(text[:400]) {
		t.Errorf("the opening does not say it: %q", text[:400])
	}
	_, rules, _ := strings.Cut(text, "Rules:\n")
	first, _, _ := strings.Cut(rules, "\n")
	for _, want := range []string{"names of people", "health", "passwords", "tokens", "where it is kept"} {
		if !strings.Contains(first, want) {
			t.Errorf("the first rule should mention %q: %q", want, first)
		}
	}

	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	// These only read, or carry nothing but ids and statuses.
	silent := map[string]bool{"version": true, "status": true, "inbox_check": true, "inbox_wait": true, "todo_list": true, "resolve": true, "plan_archive": true, "ground": true, "house_rules": true, "vault": true, "vault_end": true, "picture": true, "feedback_list": true}
	for _, tool := range tools.Tools {
		if said := rule.MatchString(tool.Description); said == silent[tool.Name] {
			t.Errorf("tool %s: says it: %v, should: %v", tool.Name, said, !silent[tool.Name])
		}
	}
}

// An agent reads "[not started]" and "[working]" in the status, so it may say the same words
// back in a plan or a report.
func TestAgentsMaySayAStatusAsTheyReadIt(t *testing.T) {
	f := newFixture(t)
	cs := connectMCP(t, f, f.dir)
	if text, isErr := call(t, cs, "plan_submit", map[string]any{"title": "Stripe migration", "goal": "Move billing", "document": "# Plan",
		"modules": []map[string]any{{"ref": "M1", "title": "Schema changes", "status": "not started"}, {"ref": "M2", "title": "Refund flow", "status": "working"}}}); isErr {
		t.Fatalf("plan_submit: %s", text)
	}
	text, _ := call(t, cs, "status", nil)
	if !strings.Contains(text, "[not started] Schema changes (M1)") || !strings.Contains(text, "[working] Refund flow (M2)") {
		t.Fatalf("status after plan_submit: %s", text)
	}
	if text, isErr := call(t, cs, "item_update", map[string]any{"item": "M2", "status": "not started"}); isErr || !strings.Contains(text, "is now not started") {
		t.Fatalf("item_update: %v %s", isErr, text)
	}
}

func TestMCPToolsCoverTheAgentWorkflow(t *testing.T) {
	f := newFixture(t)
	cs := connectMCP(t, f, f.dir)
	ctx := context.Background()

	init := cs.InitializeResult()
	if !strings.Contains(init.Instructions, "plan_submit") || !strings.Contains(init.Instructions, "title") || len(init.Instructions) > 4000 {
		t.Fatalf("server instructions should teach the protocol briefly: %q", init.Instructions)
	}
	if first := init.Instructions[:400]; !strings.Contains(first, "AIPM") || !strings.Contains(first, "human") {
		t.Fatalf("the opening of the instructions must stand on its own: %q", first)
	}
	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, tool := range tools.Tools {
		have[tool.Name] = true
		if len(tool.Description) < 30 {
			t.Errorf("tool %s needs a real description", tool.Name)
		}
	}
	for _, name := range []string{"project_open", "status", "plan_submit", "item_update", "decision_ask", "inbox_check", "inbox_wait", "inbox_ack", "activity", "resolve"} {
		if !have[name] {
			t.Errorf("missing tool %s", name)
		}
	}

	if text, isErr := call(t, cs, "status", nil); !isErr || !strings.Contains(text, "project_open") {
		t.Fatalf("status in an unregistered directory should point to project_open: %v %q", isErr, text)
	}
	text, isErr := call(t, cs, "project_open", map[string]any{"name": "Shop"})
	if isErr || !regexp.MustCompile(`Shop \(0x[0-9a-f]{3,4}\)`).MatchString(text) {
		t.Fatalf("project_open: %v %q", isErr, text)
	}
	handle := regexp.MustCompile(`0x[0-9a-f]{3,4}`).FindString(text)

	if text, isErr = call(t, cs, "plan_submit", map[string]any{"title": "Bad", "modules": []any{map[string]any{"ref": "M1", "title": "M1"}}}); !isErr || !strings.Contains(text, "human title") {
		t.Fatalf("a plan with a bare code title must come back as a tool error with the reason: %v %q", isErr, text)
	}
	text, isErr = call(t, cs, "plan_submit", map[string]any{
		"title": "Stripe migration", "goal": "Move billing", "document": "# Plan\n\nDetails.",
		"modules": []any{
			map[string]any{"ref": "M1", "title": "Schema changes", "summary": "New tables", "phases": []any{
				map[string]any{"ref": "P1", "title": "Add customer table"},
			}},
			map[string]any{"ref": "M2", "title": "Refund flow"},
		},
	})
	if isErr || !strings.Contains(text, "PL1") || !strings.Contains(text, "2 modules") {
		t.Fatalf("plan_submit: %v %q", isErr, text)
	}
	plans, _ := f.svc.ListPlans(ctx, handle)
	if len(plans) != 1 || plans[0].DocVersion != 1 || len(plans[0].Items[0].Children) != 1 || plans[0].Items[0].Summary != "New tables" {
		t.Fatalf("plan not stored as submitted: %+v", plans)
	}

	if text, isErr = call(t, cs, "item_update", map[string]any{"item": "M1/P1", "status": "in_progress", "note": "creating the table"}); isErr || !strings.Contains(text, "Add customer table (P1)") {
		t.Fatalf("item_update: %v %q", isErr, text)
	}
	if text, isErr = call(t, cs, "status", nil); isErr || !strings.Contains(text, "[working] Add customer table (M1/P1)") {
		t.Fatalf("status: %v %q", isErr, text)
	}
	if text, isErr = call(t, cs, "activity", map[string]any{"text": "writing the migration"}); isErr {
		t.Fatalf("activity: %q", text)
	}

	text, isErr = call(t, cs, "decision_ask", map[string]any{
		"question": "Keep v1 webhooks?", "item": "M2", "recommend": "drop",
		"options": []any{map[string]any{"key": "keep", "label": "Keep v1"}, map[string]any{"key": "drop", "label": "Drop v1", "description": "Nobody uses it"}},
	})
	if isErr || !strings.Contains(text, "D1") {
		t.Fatalf("decision_ask: %v %q", isErr, text)
	}
	decisions, _ := f.svc.ListDecisions(ctx, handle, "open")
	if len(decisions) != 1 || len(decisions[0].Options) != 2 || decisions[0].Options[1].Recommended == nil || decisions[0].AskedBy == nil || *decisions[0].AskedBy != "claude:abc" {
		t.Fatalf("decision not stored as asked: %+v", decisions)
	}

	if text, isErr = call(t, cs, "inbox_wait", map[string]any{"timeout_seconds": 1}); isErr || !strings.Contains(text, "No message") {
		t.Fatalf("inbox_wait should time out quietly: %v %q", isErr, text)
	}
	type result struct {
		text  string
		isErr bool
	}
	done := make(chan result, 1)
	go func() {
		text, isErr := call(t, cs, "inbox_wait", map[string]any{"timeout_seconds": 10})
		done <- result{text, isErr}
	}()
	deadline := time.Now().Add(3 * time.Second)
	for !f.svc.Listening("claude:abc") && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	f.svc.AnswerDecision(ctx, decisions[0].Id, gen.DecisionAnswer{Option: ptr("drop")})
	var msgID string
	select {
	case r := <-done:
		if r.isErr || !strings.Contains(r.text, "Drop v1") {
			t.Fatalf("inbox_wait should return the answer: %v %q", r.isErr, r.text)
		}
		msgID = regexp.MustCompile(`msg_[a-z0-9]+`).FindString(r.text)
	case <-time.After(5 * time.Second):
		t.Fatal("inbox_wait did not return")
	}
	if text, isErr = call(t, cs, "inbox_check", nil); isErr || !strings.Contains(text, "Drop v1") {
		t.Fatalf("inbox_check: %v %q", isErr, text)
	}
	if text, isErr = call(t, cs, "inbox_ack", map[string]any{"ids": []any{msgID}}); isErr || !strings.Contains(text, "Acknowledged") {
		t.Fatalf("inbox_ack: %v %q", isErr, text)
	}
	if text, isErr = call(t, cs, "resolve", map[string]any{"query": "P1 of M1"}); isErr || !strings.Contains(text, "Add customer table") {
		t.Fatalf("resolve: %v %q", isErr, text)
	}
	// What the human copies from a row of the roadmap and pastes into the chat.
	pasted := "Add customer table (P1) of Schema changes (M1), AIPM " + handle + "/PL1/M1/P1"
	if text, isErr = call(t, cs, "resolve", map[string]any{"query": pasted}); isErr || !strings.HasPrefix(strings.TrimSpace(text), handle+"/M1/P1  Add customer table") {
		t.Fatalf("resolve a pasted reference: %v %q", isErr, text)
	}

	// Revising a plan keeps its code and updates the tree.
	text, isErr = call(t, cs, "plan_submit", map[string]any{"revise": "PL1", "title": "Stripe migration",
		"modules": []any{map[string]any{"ref": "M1", "title": "Schema changes"}, map[string]any{"ref": "M2", "title": "Refund flow"}, map[string]any{"ref": "M3", "title": "Cutover"}}})
	if isErr || !strings.Contains(text, "revised") {
		t.Fatalf("revise: %v %q", isErr, text)
	}
	plans, _ = f.svc.ListPlans(ctx, handle)
	if len(plans) != 1 || len(plans[0].Items) != 3 {
		t.Fatalf("revision should add the new module to the same plan: %+v", plans)
	}
}

func TestMCPOverHTTPNeedsAnExplicitProject(t *testing.T) {
	svc, err := core.Open(core.Options{DataDir: t.TempDir(), Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	var root http.Handler
	root = httpapi.New(svc, nil, httpapi.Options{Loopback: true,
		Extra: func(mux *http.ServeMux) { MountMCP(mux, "test", func() http.Handler { return root }) }}).Handler()
	srv := httptest.NewServer(root)
	t.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
		svc.Close()
	})
	ctx := context.Background()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "remote", Version: "1"}, nil).
		Connect(ctx, &mcp.StreamableClientTransport{Endpoint: srv.URL + "/mcp"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	if text, isErr := call(t, cs, "status", nil); !isErr || !strings.Contains(text, "project") {
		t.Fatalf("without a working directory the project must be named: %v %q", isErr, text)
	}
	text, isErr := call(t, cs, "project_open", map[string]any{"location": "root@build1:/opt/remote", "name": "Remote"})
	if isErr || !strings.Contains(text, "root@build1:/opt/remote") {
		t.Fatalf("project_open with a location: %v %q", isErr, text)
	}
	handle := regexp.MustCompile(`0x[0-9a-f]{3,4}`).FindString(text)
	// From then on it is named in the address of the tools (home_test.go has the rule).
	named, err := mcp.NewClient(&mcp.Implementation{Name: "remote", Version: "1"}, nil).
		Connect(ctx, &mcp.StreamableClientTransport{Endpoint: srv.URL + "/mcp?project=" + handle}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer named.Close()
	if text, isErr = call(t, named, "status", map[string]any{"project": handle}); isErr || !strings.Contains(text, "Remote") {
		t.Fatalf("status with a handle: %v %q", isErr, text)
	}
}

// Codex gives an MCP server no session id. The tools then find their own session among the
// ones the hooks registered: same agent, same directory, started when the tools started.
func TestMCPToolsFindTheirSessionWhenTheAgentGivesNoId(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	start := func(agent, id, cwd string) {
		t.Helper()
		mode := gen.Sync
		if _, err := f.svc.HandleHook(ctx, agent, gen.HookRequest{
			Native: map[string]any{"hook_event_name": "SessionStart", "session_id": id, "cwd": cwd},
			Ctx:    gen.HookContext{Cwd: cwd, Root: &f.dir, Mode: &mode},
		}); err != nil {
			t.Fatal(err)
		}
	}
	start("codex", "elsewhere", t.TempDir()) // another project
	start("claude", "c1", f.dir)             // another agent in this project
	start("codex", "t1", f.dir)              // this one

	env := map[string]string{"AIPM_URL": f.url, "USER": "tester"}
	server := NewMCPServer(Env{Cwd: f.dir, Getenv: func(k string) string { return env[k] }, Version: "test", Agent: "codex"})
	st, ct := mcp.NewInMemoryTransports()
	if _, err := server.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	if text, isErr := call(t, cs, "project_open", map[string]any{"name": "Shop"}); isErr {
		t.Fatalf("project_open: %s", text)
	}
	if text, isErr := call(t, cs, "decision_ask", map[string]any{"question": "Which ranking?"}); isErr {
		t.Fatalf("decision_ask: %s", text)
	}
	projects, _ := f.svc.ListProjects(ctx, false)
	decisions, _ := f.svc.ListDecisions(ctx, projects[0].Handle, "open")
	if len(decisions) != 1 || decisions[0].AskedBy == nil || *decisions[0].AskedBy != "codex:t1" {
		t.Fatalf("the question should be attributed to the Codex session in this directory: %+v", decisions)
	}

	// Without a hint about which agent runs the tools, nothing is guessed.
	plain := NewMCPServer(Env{Cwd: f.dir, Getenv: func(k string) string { return env[k] }, Version: "test", LookPath: nowhere})
	st2, ct2 := mcp.NewInMemoryTransports()
	plain.Connect(ctx, st2, nil)
	cs2, _ := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, ct2, nil)
	defer cs2.Close()
	call(t, cs2, "decision_ask", map[string]any{"question": "Second question?"})
	decisions, _ = f.svc.ListDecisions(ctx, projects[0].Handle, "open")
	for _, d := range decisions {
		if d.Question == "Second question?" && d.AskedBy != nil {
			t.Fatalf("no session should be guessed without an agent hint: %v", *d.AskedBy)
		}
	}
}

func TestMCPProjectOpenTagsTheDominantStacks(t *testing.T) {
	f := newFixture(t)
	cs := connectMCP(t, f, f.dir)
	ctx := context.Background()

	if init := cs.InitializeResult(); !strings.Contains(init.Instructions, "stacks") || !strings.Contains(init.Instructions, "dominant") {
		t.Fatalf("the instructions should tell the agent to tag the dominant stacks: %q", init.Instructions)
	}
	tools, _ := cs.ListTools(ctx, nil)
	for _, tool := range tools.Tools {
		if tool.Name == "project_open" && !strings.Contains(tool.Description, "stack") {
			t.Fatalf("project_open should say it takes the stacks: %q", tool.Description)
		}
	}
	text, isErr := call(t, cs, "project_open", map[string]any{"name": "Shop", "stacks": []any{"Go", "React"}})
	if isErr || !strings.Contains(text, "go, react") {
		t.Fatalf("project_open with stacks: %v %q", isErr, text)
	}
	text, isErr = call(t, cs, "project_open", map[string]any{"stacks": []any{"go", "react", "shell", "docker", "yaml"}})
	if !isErr || !strings.Contains(text, "dominant") {
		t.Fatalf("too many stacks should come back as a tool error with the reason: %v %q", isErr, text)
	}
	projects, _ := f.svc.ListProjects(ctx, false)
	if strings.Join(projects[0].Stacks, ",") != "go,react" {
		t.Fatalf("stacks: %v", projects[0].Stacks)
	}
}

// Every agent is told where to ask the human what, and is told again when it files a question as a todo.
func TestMCPSaysWhereToAskTheHumanWhat(t *testing.T) {
	f := newFixture(t)
	cs := connectMCP(t, f, f.dir)
	for _, want := range []string{"decision_ask for what they choose or answer", "only they can do", "asks nothing itself", "revise it (decision_ask with revise and what_changed)"} {
		if text := cs.InitializeResult().Instructions; !strings.Contains(text, want) {
			t.Errorf("the instructions do not say %q:\n%s", want, text)
		}
	}
	if _, isErr := call(t, cs, "project_open", map[string]any{"name": "Shop"}); isErr {
		t.Fatal("project_open failed")
	}
	text, isErr := call(t, cs, "todo_add", map[string]any{"title": "Decide which statistics to store", "owner": "human", "why": testWhy})
	if isErr || !strings.Contains(text, "reads like a question for the human") || !strings.Contains(text, "ask it with decision_ask") ||
		!strings.Contains(text, "todo_update with action not_needed, todo T1") || strings.Contains(text, "aipm ") {
		t.Errorf("a question as a todo, in the words of the tools: %v %q", isErr, text)
	}
	if text, _ = call(t, cs, "todo_add", map[string]any{"title": "Put the staging key in .env", "owner": "human", "why": testWhy}); strings.Contains(text, "question") {
		t.Errorf("something to do: %q", text)
	}
}

func TestMCPTodoTools(t *testing.T) {
	f := newFixture(t)
	cs := connectMCP(t, f, f.dir)
	if _, isErr := call(t, cs, "project_open", map[string]any{"name": "Shop"}); isErr {
		t.Fatal("project_open failed")
	}

	text, isErr := call(t, cs, "todo_add", map[string]any{"title": "Update the dependencies", "every": "weekly",
		"metadata": map[string]any{"source": "TODO.md", "priority": "low"}})
	if isErr || !strings.Contains(text, "Update the dependencies (T1)") || !strings.Contains(text, "every week") {
		t.Fatalf("todo_add: %v %q", isErr, text)
	}
	if text, isErr = call(t, cs, "todo_add", map[string]any{"title": "Give me the staging key", "owner": "human", "why": testWhy}); isErr || !strings.Contains(text, "for human") {
		t.Fatalf("todo_add for the human: %v %q", isErr, text)
	}
	if text, isErr = call(t, cs, "todo_list", nil); isErr || !strings.Contains(text, "FOR THE HUMAN") || !strings.Contains(text, "priority=low") {
		t.Fatalf("todo_list: %v %q", isErr, text)
	}
	if text, isErr = call(t, cs, "todo_update", map[string]any{"todo": "T1", "action": "done"}); isErr || !strings.Contains(text, "comes back") {
		t.Fatalf("todo_update done: %v %q", isErr, text)
	}
	if text, isErr = call(t, cs, "todo_update", map[string]any{"todo": "T2", "action": "done"}); isErr || !strings.Contains(text, "Give me the staging key (T2) is done") {
		t.Fatalf("an agent ticks off the human's todo when it is done: %v %q", isErr, text)
	}
	if text, isErr = call(t, cs, "todo_update", map[string]any{"todo": "T2", "action": "edit", "owner": "ai"}); !isErr || !strings.Contains(text, "belongs to the human") {
		t.Fatalf("giving the human's todo away must be refused: %v %q", isErr, text)
	}
	if text, isErr = call(t, cs, "todo_update", map[string]any{"todo": "T1", "action": "edit", "title": "Update all dependencies", "once": true}); isErr || !strings.Contains(text, "Update all dependencies (T1)") {
		t.Fatalf("todo_update edit: %v %q", isErr, text)
	}
	if text, isErr = call(t, cs, "todo_update", map[string]any{"todo": "T1", "action": "explode"}); !isErr {
		t.Fatalf("an unknown action must fail: %q", text)
	}
	text, isErr = call(t, cs, "todo_sync", map[string]any{"prune": true, "todos": []any{
		map[string]any{"ref": "ci", "title": "Make CI faster"},
		map[string]any{"ref": "guide", "title": "Write the guide", "owner": "human", "notes": "Why: " + testWhy},
	}})
	if isErr || !strings.Contains(text, "mirrored") {
		t.Fatalf("todo_sync: %v %q", isErr, text)
	}
	if text, isErr = call(t, cs, "status", nil); isErr || !strings.Contains(text, "Make CI faster") {
		t.Fatalf("status should list the todos: %v %q", isErr, text)
	}
	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	names := ""
	for _, tool := range tools.Tools {
		names += tool.Name + " "
	}
	for _, want := range []string{"todo_list", "todo_add", "todo_update", "todo_sync"} {
		if !strings.Contains(names, want) {
			t.Errorf("tool %s is not offered: %s", want, names)
		}
	}
}

// Agents may tick off the human's todos (the human, 2026-12-22): what they read says so, with
// the limit that what the human ticked off only the human reopens, and nothing still forbids it.
func TestAgentsAreToldTheyMayTickOffTheHumansTodos(t *testing.T) {
	skill, err := os.ReadFile("../integrations/files/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	f := newTodoFile(t, "# TODO", "- [ ] Make CI faster")
	tools, err := connectMCP(t, f.fixture, f.dir).ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	update := ""
	for _, tool := range tools.Tools {
		if tool.Name == "todo_update" {
			update = tool.Description
		}
	}
	for where, text := range map[string]string{"the MCP instructions": Instructions, "the skill": string(skill), "todo_update": update} {
		for _, part := range []string{"for the human", "when it is done", "only they reopen"} {
			if !strings.Contains(text, part) {
				t.Errorf("%s do not say %q", where, part)
			}
		}
		for _, old := range []string{"theirs to tick off", "You cannot do it"} {
			if strings.Contains(text, old) {
				t.Errorf("%s still say %q", where, old)
			}
		}
	}
}

// Every agent is told by default that TODO.md is the main copy of the todo list, wherever it
// reads about todos, and nothing tells it to keep the list only in AIPM.
func TestAgentsAreToldToKeepTODOmd(t *testing.T) {
	skill, err := os.ReadFile("../integrations/files/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	for where, text := range map[string]string{"the MCP instructions": Instructions, "the skill": string(skill), "the session start": core.Protocol} {
		for _, part := range []string{"TODO.md", "main copy", "todo_sync"} {
			if !strings.Contains(text, part) {
				t.Errorf("%s do not mention %q", where, part)
			}
		}
		for _, old := range []string{"not in a TODO.md", "stop maintaining"} {
			if strings.Contains(text, old) {
				t.Errorf("%s still say %q", where, old)
			}
		}
	}
	f := newTodoFile(t, "# TODO", "- [ ] Make CI faster", "- [ ] Update the dependencies (weekly)")
	cs := connectMCP(t, f.fixture, f.dir)
	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if strings.HasPrefix(tool.Name, "todo_") && !strings.Contains(tool.Description, "TODO.md") {
			t.Errorf("%s does not say what it has to do with TODO.md: %s", tool.Name, tool.Description)
		}
	}

	// Without a list the tool mirrors the file, and speaks of tools, not of commands.
	text, isErr := call(t, cs, "todo_sync", nil)
	if isErr || !strings.Contains(text, "Make CI faster (T1)") || !strings.Contains(f.text(), "- [ ] Make CI faster (T1)\n") {
		t.Fatalf("todo_sync: %v %q\n%s", isErr, text, f.text())
	}
	f.write("# TODO", "- [x] Update the dependencies (T2, every week)")
	text, isErr = call(t, cs, "todo_sync", nil)
	if isErr || !strings.Contains(text, "todo_update") || strings.Contains(text, "aipm todo") {
		t.Fatalf("what is left, in terms of tools: %v %q", isErr, text)
	}
	if text, isErr = call(t, cs, "todo_list", nil); isErr || !strings.Contains(text, "Make CI faster (T1)") {
		t.Fatalf("todo_list: %v %q", isErr, text)
	}
	// Over HTTP the tools run on the server, which must not read a file of its own.
	env := map[string]string{"AIPM_URL": f.url, "AIPM_PROJECT": f.project.Handle} // from /mcp?project=
	server := NewMCPServer(Env{NoCwd: true, Version: "test", Getenv: func(k string) string { return env[k] }})
	st, ct := mcp.NewInMemoryTransports()
	if _, err := server.Connect(context.Background(), st, nil); err != nil {
		t.Fatal(err)
	}
	remote, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer remote.Close()
	if text, isErr = call(t, remote, "todo_sync", map[string]any{"project": f.project.Handle}); !isErr || !strings.Contains(text, "todos") {
		t.Fatalf("todo_sync on the server: %v %q", isErr, text)
	}
}

func TestMCPProjectOpenKeepsAIPMConfAndClaimsAMovedDirectory(t *testing.T) {
	f := newFixture(t)
	cs := connectMCP(t, f, f.dir)
	if init := cs.InitializeResult(); !strings.Contains(init.Instructions, ConfName) {
		t.Fatalf("the instructions should tell the agent about AIPM.conf: %q", init.Instructions)
	}
	text, isErr := call(t, cs, "project_open", map[string]any{"name": "Shop"})
	if isErr || !strings.Contains(text, ConfName) {
		t.Fatalf("project_open should write AIPM.conf: %v %q", isErr, text)
	}
	conf := readConf(t, f.dir)

	// The directory moves without its AIPM.conf (an older registration).
	os.Remove(filepath.Join(f.dir, ConfName))
	moved := filepath.Join(t.TempDir(), "shop")
	os.Rename(f.dir, moved)
	cs2 := connectMCP(t, f, moved)
	text, isErr = call(t, cs2, "status", map[string]any{})
	if isErr || !strings.Contains(text, "project_open with project") || strings.Contains(text, "aipm project") {
		t.Fatalf("status in an unknown directory should point at project_open with project, in tool words: %v %q", isErr, text)
	}
	text, isErr = call(t, cs2, "project_open", map[string]any{"project": conf.Handle})
	if isErr || !strings.Contains(text, "Moved here from") || readConf(t, moved).Project != conf.Project {
		t.Fatalf("project_open with project should claim the directory: %v %q", isErr, text)
	}
	if text, isErr = call(t, cs2, "project_open", map[string]any{"new": true, "project": conf.Handle}); !isErr || !strings.Contains(text, "not both") {
		t.Fatalf("new with project: %v %q", isErr, text)
	}
}

// An agent can ask a question that does not block its work; with a standing answer on, it is
// told what the rule did or will do, and status says the rule is there.
func TestMCPAskWithAStandingAnswer(t *testing.T) {
	f := newFixture(t)
	cs := connectMCP(t, f, f.dir)
	ctx := context.Background()
	if text, isErr := call(t, cs, "project_open", map[string]any{"name": "Shop"}); isErr {
		t.Fatalf("project_open: %s", text)
	}
	projects, _ := f.svc.ListProjects(ctx, false)
	handle := projects[0].Handle
	options := []any{map[string]any{"key": "keep", "label": "Keep it"}, map[string]any{"key": "rename", "label": "Rename it"}}

	if _, err := f.svc.PatchProject(ctx, handle, gen.ProjectPatch{StandingAnswer: &gen.StandingAnswerPatch{Enabled: true, AfterMinutes: ptr(10)}}); err != nil {
		t.Fatal(err)
	}
	text, isErr := call(t, cs, "decision_ask", map[string]any{"question": "Rename the field?", "non_blocking": true, "recommend": "keep", "options": options})
	if isErr || !strings.Contains(text, "standing answer takes your recommendation") {
		t.Fatalf("the agent learns the rule will answer unless the human does: %v %q", isErr, text)
	}
	open, _ := f.svc.ListDecisions(ctx, handle, "open")
	if len(open) != 1 || open[0].Blocking {
		t.Fatalf("non_blocking reaches the decision: %+v", open)
	}
	if text, _ := call(t, cs, "status", nil); !strings.Contains(text, "standing answer") || !strings.Contains(text, "after 10 minutes") {
		t.Fatalf("status names the rule: %q", text)
	}

	if _, err := f.svc.PatchProject(ctx, handle, gen.ProjectPatch{StandingAnswer: &gen.StandingAnswerPatch{Enabled: true, AfterMinutes: ptr(0)}}); err != nil {
		t.Fatal(err)
	}
	text, isErr = call(t, cs, "decision_ask", map[string]any{"question": "Keep the old name?", "non_blocking": true, "recommend": "keep", "options": options})
	if isErr || !strings.Contains(text, "answered at once by the human's standing answer: Keep it") {
		t.Fatalf("the agent learns the rule answered at once: %v %q", isErr, text)
	}
}

// An item set to wait on the human must say what they are to do: otherwise the board has nothing
// for them to act on. The agent is told so, in the command and in the tool.
func TestAWaitThatSaysNothingIsPointedOut(t *testing.T) {
	f := newFixture(t)
	cs := connectMCP(t, f, f.dir)
	if text, isErr := call(t, cs, "project_open", map[string]any{"name": "Shop"}); isErr {
		t.Fatal(text)
	}
	if text, isErr := call(t, cs, "plan_submit", map[string]any{"title": "Launch", "modules": []any{
		map[string]any{"ref": "M1", "title": "Your look through the site"}, map[string]any{"ref": "M2", "title": "Launch day"}}}); isErr {
		t.Fatal(text)
	}
	text, isErr := call(t, cs, "item_update", map[string]any{"item": "M1", "status": "waiting_decision", "note": "Waiting for you"})
	for _, want := range []string{"Nothing on the board says what the human should do for Your look through the site (M1)", "decision_ask with item M1", "(\"Waiting for your look at the site (T5)\")", "reply"} {
		if isErr || !strings.Contains(text, want) {
			t.Errorf("the tool should say %q: %v %q", want, isErr, text)
		}
	}
	if strings.Contains(text, "aipm ask") || strings.Contains(text, "-m \"") {
		t.Errorf("the tool speaks of tools, not commands: %q", text)
	}
	code, out, _ := f.run("", "item", "M2", "waiting_decision", "-m", "Pick the day")
	if code != 0 || !strings.Contains(out, "Nothing on the board says what the human should do for Launch day (M2)") ||
		!strings.Contains(out, "aipm ask \"…\" --item M2") || !strings.Contains(out, "-m \"Waiting for your look at the site (T5)\"") {
		t.Errorf("the command: %d %q", code, out)
	}
	// With a plan named, the way out names it too, and the tool can ask in that plan.
	if text, isErr = call(t, cs, "item_update", map[string]any{"item": "M2", "plan": "PL1", "status": "waiting_decision", "note": "Waiting"}); isErr || !strings.Contains(text, "decision_ask with item M2 and plan PL1") {
		t.Errorf("the tool with a plan: %v %q", isErr, text)
	}
	if code, out, _ = f.run("", "item", "M2", "waiting_decision", "--plan", "PL1"); code != 0 || !strings.Contains(out, "aipm ask \"…\" --item M2 --plan PL1`") {
		t.Errorf("the command with a plan: %d %q", code, out)
	}
	if text, isErr = call(t, cs, "decision_ask", map[string]any{"question": "Which day?", "item": "M2", "plan": "PL1"}); isErr || !strings.Contains(text, "D1") {
		t.Errorf("asking about an item of a named plan: %v %q", isErr, text)
	}
	// A todo of theirs named in the note says it.
	if code, out, _ = f.run("", "todo", "add", "Choose the launch day", "--for", "human", "--why", testWhy); code != 0 {
		t.Fatal(out)
	}
	if code, out, _ = f.run("", "item", "M2", "-m", "Waiting for you to choose the day (T1)"); code != 0 || strings.Contains(out, "Nothing on the board") {
		t.Errorf("T1 says what to do: %d %q", code, out)
	}
}

// The tools put what the command prints into their own terms: "run aipm ..." becomes the name of
// a tool. That is for what the program says itself. The words of the human and the texts that
// agents stored are given as they were written, also where they name a command.
func TestTheToolsLeaveStoredWordsAsTheyWereWritten(t *testing.T) {
	f := newFixture(t)
	cs := connectMCP(t, f, f.dir)
	if _, isErr := call(t, cs, "project_open", map[string]any{"name": "Shop"}); isErr {
		t.Fatal("project_open failed")
	}
	parts := []string{"(or run: aipm feedback show F9)", "`aipm project --new`", "(run `aipm project`)", "To remove todos on purpose: aipm todo rm <code>..."}
	body := "Run it like this " + parts[0] + " and then:\n\n    indented code\n\nUse " + parts[1] + " to see it. Also " + parts[2] + " fails.\n\n- " + parts[3] + " is what it prints."
	if text, isErr := call(t, cs, "feedback_add", map[string]any{"title": "The hints of the command name flags that it does not have", "kind": "bug", "about": "tool", "name": "aipm",
		"impact": "slowing", "benefit": itHelpsOthers, "body": body, "version": "0.17.0"}); isErr {
		t.Fatalf("handing in: %s", text)
	}
	shown, isErr := call(t, cs, "feedback_list", map[string]any{"feedback": "F1"})
	if isErr {
		t.Fatalf("reading it: %s", shown)
	}
	if !strings.Contains(shown, body) {
		t.Errorf("the body is not there as it was written, to be changed and sent back as a whole:\n%s", shown)
	}
	// What the program says itself is still in the terms of the tools.
	if strings.Contains(shown, "aipm feedback reply") || strings.Contains(shown, "aipm feedback edit") {
		t.Errorf("a hint of the program names the command:\n%s", shown)
	}

	asked := "Did you try the other way (or run: aipm feedback edit F1 --version 2) first, or `aipm project --new`?"
	if _, err := f.svc.SayFeedback(context.Background(), "F1", gen.FeedbackSay{Text: asked, Ask: ptrTo(true)}, theHuman); err != nil {
		t.Fatal(err)
	}
	listed, _ := call(t, cs, "feedback_list", nil)
	if !strings.Contains(listed, "(or run: aipm feedback edit F1 --version 2)") {
		t.Errorf("the list shows the human's question without a part of it:\n%s", listed)
	}
	note := "Before you go on: (run `aipm project`) printed nothing here. To remove todos on purpose: aipm todo rm <code>... is wrong too."
	if _, err := f.svc.CreateNote(context.Background(), feedbackList(t, f)[0].ProjectHandle, gen.NoteCreate{Body: note}); err != nil {
		t.Fatal(err)
	}
	inbox, _ := call(t, cs, "inbox_check", nil)
	for _, words := range []string{asked, note} {
		if !strings.Contains(inbox, words) {
			t.Errorf("the human's words are not in the inbox as they were written: %q\n%s", words, inbox)
		}
	}
	if strings.Contains(inbox, "aipm ack") {
		t.Errorf("the program's own hint still names the command:\n%s", inbox)
	}
	for name, text := range map[string]string{"one feedback": shown, "the list": listed, "the inbox": inbox} {
		if strings.ContainsAny(text, "\x02\x03") {
			t.Errorf("%s holds the marks that were put around stored words: %q", name, text)
		}
	}
}

// The human's words are kept where the server put them, and nowhere else: a note that is one
// short word ("ack") stands in the program's own hints too, which are still put into the terms
// of the tools.
func TestShortWordsOfTheHumanLeaveTheProgramsHintsAsTheToolsSayThem(t *testing.T) {
	f := newFixture(t)
	cs := connectMCP(t, f, f.dir)
	if _, isErr := call(t, cs, "project_open", map[string]any{"name": "Shop"}); isErr {
		t.Fatal("project_open failed")
	}
	if text, isErr := call(t, cs, "feedback_add", map[string]any{"title": "The hints of the command name flags that it does not have", "kind": "bug", "about": "tool", "name": "aipm",
		"impact": "slowing", "benefit": itHelpsOthers, "body": "## What happened\n\nThe hint names a flag that the command does not have, and so on and on.", "version": "0.17.0"}); isErr {
		t.Fatalf("handing in: %s", text)
	}
	handle := feedbackList(t, f)[0].ProjectHandle
	for _, note := range []string{"ack", "a", "run it", "aipm"} {
		if _, err := f.svc.CreateNote(context.Background(), handle, gen.NoteCreate{Body: note}); err != nil {
			t.Fatal(err)
		}
		inbox, _ := call(t, cs, "inbox_check", nil)
		if strings.Contains(inbox, "aipm ack") || !strings.Contains(inbox, "\n"+note) {
			t.Errorf("after the note %q, the inbox names the command or lacks the note:\n%s", note, inbox)
		}
	}
	if _, err := f.svc.SayFeedback(context.Background(), "F1", gen.FeedbackSay{Text: "feedback", Ask: ptrTo(true)}, theHuman); err != nil {
		t.Fatal(err)
	}
	inbox, _ := call(t, cs, "inbox_check", nil)
	if strings.Contains(inbox, "aipm feedback") || !strings.Contains(inbox, "\nfeedback\n") {
		t.Errorf("after the question \"feedback\", the inbox names the command or lacks the question:\n%s", inbox)
	}
	// An answer stands behind "Answer: ", and a comment on a chosen option behind "Comment: ".
	for _, c := range []struct{ text, body, want string }{
		{"[AIPM] The human answered decision D4 for project Shop (0x1).\nQuestion: Which way?\nAnswer: ack\nThis unblocks: Billing (M2)", "ack", "Answer: \x02ack\x03\nThis"},
		{"[AIPM] The human answered decision D4.\nQuestion: ack or not?\nAnswer: Yes (option \"yes\")\nComment: ack\n(or run: aipm ack msg_1)", " ack\n", "Comment: \x02ack\x03\n(or run: aipm ack msg_1)"},
		{"[AIPM] Note:\nfirst line\nsecond line", "first line\nsecond line", "\n\x02first line\nsecond line\x03"},
		{"[AIPM] Note from the human:\nbackup", "ack", "[AIPM] Note from the human:\nbackup"},
	} {
		if got := keptWhereItStands(c.text, c.body); !strings.Contains(got, c.want) || strings.Count(got, "\x02") > 1 {
			t.Errorf("the words %q are kept as %q, want %q in it", c.body, got, c.want)
		}
	}
}
