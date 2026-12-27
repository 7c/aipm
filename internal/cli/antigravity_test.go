package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/7c/aipm/internal/api/gen"
)

// Antigravity runs a hook in the plugin's own folder and names the agent's directory in the
// payload; it reads what the hook prints strictly, so the pipe always prints JSON.
func TestTheAntigravityHookPipe(t *testing.T) {
	f := newFixture(t)
	f.run("", "project", "--name", "Shop")
	payload := func(event string, extra string) string {
		return `{"hookEventName":"` + event + `","conversationId":"01f5c5de-f6f9-4d1d-91bf-8c10c3d4786c","workspacePaths":["` + f.dir + `"],` +
			`"lastUserInput":"the human's words"` + extra + `}`
	}
	// The pipe runs elsewhere, as in the plugin's folder, with no cwd in the payload: the workspace decides.
	code, out, errOut := f.runIn(t.TempDir(), payload("SessionStart", ""), "hook", "antigravity")
	var got struct {
		InjectSteps []struct {
			SystemMessage struct{ SystemMessage string } `json:"systemMessage"`
		} `json:"injectSteps"`
	}
	if code != 0 || errOut != "" || json.Unmarshal([]byte(out), &got) != nil || len(got.InjectSteps) != 1 ||
		!strings.Contains(got.InjectSteps[0].SystemMessage.SystemMessage, "Shop") {
		t.Fatalf("session start: %d %q %q", code, out, errOut)
	}
	if code, out, _ = f.runIn(t.TempDir(), payload("PostInvocation", `,"invocationNum":0`), "hook", "antigravity"); code != 0 || strings.TrimSpace(out) != "{}" {
		t.Fatalf("nothing to say is {}: %d %q", code, out)
	}
	if code, out, _ = f.runIn(t.TempDir(), "not json", "hook", "antigravity"); code != 0 || strings.TrimSpace(out) != "{}" {
		t.Fatalf("bad input is {}: %d %q", code, out)
	}
	sessions, err := f.svc.ListSessions(context.Background(), "", true)
	if err != nil {
		t.Fatal(err)
	}
	var s *gen.Session
	for i := range sessions {
		if sessions[i].Id == "antigravity:01f5c5de-f6f9-4d1d-91bf-8c10c3d4786c" {
			s = &sessions[i]
		}
	}
	if s == nil || s.Agent != gen.Antigravity || s.Cwd != f.dir || s.ProjectId == nil {
		t.Fatalf("the session is the workspace's, in Shop: %+v", s)
	}
}

func TestTheAntigravityHookPrintsJSONWhenTheServerIsDown(t *testing.T) {
	var out, errb bytes.Buffer
	env := map[string]string{"AIPM_URL": "http://127.0.0.1:1"}
	code := Run(Env{Args: []string{"hook", "antigravity"}, Stdin: strings.NewReader(`{"hookEventName":"Stop","conversationId":"c1","cwd":"/tmp"}`),
		Stdout: &out, Stderr: &errb, Cwd: t.TempDir(), Getenv: func(k string) string { return env[k] }})
	if code != 0 || strings.TrimSpace(out.String()) != "{}" || errb.Len() != 0 {
		t.Fatalf("no server: exit 0 with {}: %d %q %q", code, out.String(), errb.String())
	}
}

// Antigravity starts one MCP process for all its conversations, in the plugin's folder, and
// names the conversation in each tool call's _meta. A call counts for that conversation, in
// the folder it works in; failing that in the client's first root; never in the plugin's folder.
func TestTheAntigravityToolsServeTheConversationThatCalls(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	garden := filepath.Join(t.TempDir(), "garden")
	os.MkdirAll(filepath.Join(garden, ".git"), 0o755)
	f.run("", "project", "--name", "Shop")
	f.runEnv(garden, map[string]string{"AIPM_URL": f.url, "USER": "tester"}, "project", "--name", "Garden")
	start := func(id, cwd string) {
		t.Helper()
		if _, err := f.svc.HandleHook(ctx, "antigravity", gen.HookRequest{
			Native: map[string]any{"hookEventName": "SessionStart", "conversationId": id, "cwd": cwd},
			Ctx:    gen.HookContext{Cwd: cwd, Root: &cwd},
		}); err != nil {
			t.Fatal(err)
		}
	}
	start("conv-shop", f.dir)
	start("conv-garden", garden)

	connect := func(roots ...string) *mcp.ClientSession {
		t.Helper()
		plugin := t.TempDir() // where Antigravity starts the server
		env := map[string]string{"AIPM_URL": f.url, "USER": "tester"}
		server := NewMCPServer(Env{Cwd: plugin, Getenv: func(k string) string { return env[k] }, Version: "test", Agent: "antigravity", LookPath: nowhere})
		st, ct := mcp.NewInMemoryTransports()
		if _, err := server.Connect(ctx, st, nil); err != nil {
			t.Fatal(err)
		}
		client := mcp.NewClient(&mcp.Implementation{Name: "antigravity-client", Version: "1"}, nil)
		for _, r := range roots {
			client.AddRoots(&mcp.Root{URI: "file://" + r})
		}
		cs, err := client.Connect(ctx, ct, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cs.Close() })
		return cs
	}
	ask := func(cs *mcp.ClientSession, conversation, question string) (string, bool) {
		t.Helper()
		params := &mcp.CallToolParams{Name: "decision_ask", Arguments: map[string]any{"question": question}}
		if conversation != "" {
			params.Meta = mcp.Meta{"antigravity.google/conversation_id": conversation, "antigravity.google/root_conversation_id": conversation}
		}
		res, err := cs.CallTool(ctx, params)
		if err != nil {
			t.Fatal(err)
		}
		text := ""
		for _, c := range res.Content {
			if tc, ok := c.(*mcp.TextContent); ok {
				text += tc.Text
			}
		}
		return text, res.IsError
	}
	askedBy := func(project, question string) string {
		t.Helper()
		projects, _ := f.svc.ListProjects(ctx, false)
		for _, p := range projects {
			if p.Name != project {
				continue
			}
			decisions, _ := f.svc.ListDecisions(ctx, p.Handle, "open")
			for _, d := range decisions {
				if d.Question == question {
					if d.AskedBy == nil {
						return "nobody"
					}
					return *d.AskedBy
				}
			}
		}
		return "not asked in " + project
	}

	cs := connect(garden) // its root is Garden's, but the server knows where each conversation works
	if text, isErr := ask(cs, "conv-shop", "Which ranking?"); isErr {
		t.Fatalf("decision_ask: %s", text)
	}
	if got := askedBy("Shop", "Which ranking?"); got != "antigravity:conv-shop" {
		t.Fatalf("asked in Shop by its conversation: %s", got)
	}
	if text, isErr := ask(cs, "conv-garden", "Which roses?"); isErr {
		t.Fatalf("decision_ask: %s", text)
	}
	if got := askedBy("Garden", "Which roses?"); got != "antigravity:conv-garden" {
		t.Fatalf("asked in Garden by its conversation: %s", got)
	}
	// A conversation the server has not heard of works in the first root.
	if text, isErr := ask(cs, "conv-new", "Which soil?"); isErr {
		t.Fatalf("decision_ask: %s", text)
	}
	if got := askedBy("Garden", "Which soil?"); got != "antigravity:conv-new" {
		t.Fatalf("asked in the root's project: %s", got)
	}
	// Without roots and a known conversation there is no folder: the project must be named.
	if text, isErr := ask(connect(), "", "Which fence?"); !isErr || !strings.Contains(text, "project") {
		t.Fatalf("no folder, no project: %v %s", isErr, text)
	}
}

// Antigravity cuts a tool call off after 3 minutes: a wait ends before that.
func TestAnAntigravityWaitEndsBeforeItIsCutOff(t *testing.T) {
	for _, c := range []struct {
		agent      string
		asked, got int
	}{
		{"claude", 0, 240}, {"claude", 900, 540}, {"codex", 60, 60},
		{"antigravity", 0, 150}, {"antigravity", 100, 100}, {"antigravity", 900, 170},
	} {
		if got := waitSeconds(c.agent, c.asked); got != c.got {
			t.Fatalf("%s asking for %d s waits %d s, want %d", c.agent, c.asked, got, c.got)
		}
	}
}

func runAntigravity(t *testing.T, home string, r *fakeRunner, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	env := map[string]string{"HOME": home, "AIPM_HOME": filepath.Join(home, ".aipm")}
	code := Run(Env{Args: args, Stdout: &out, Stderr: &errb, Cwd: t.TempDir(), Version: "9.9.9",
		Getenv: func(k string) string { return env[k] }, Executable: "/opt/aipm/bin/aipm", RunCommand: r.run,
		LookPath: nowhere, Transport: noServer{}})
	return code, out.String(), errb.String()
}

// Antigravity finds a plugin in its folder of plugins by itself: installing writes the folder,
// uninstalling removes it, and nothing else of Antigravity's is touched.
func TestInstallAntigravity(t *testing.T) {
	home := t.TempDir()
	agy := filepath.Join(home, ".gemini", "bin", "agy")
	os.MkdirAll(filepath.Dir(agy), 0o755)
	os.WriteFile(agy, []byte("#!/bin/sh\n"), 0o755)
	plugins := filepath.Join(home, ".gemini", "config", "plugins")
	other := filepath.Join(plugins, "someone-else", "plugin.json")
	os.MkdirAll(filepath.Dir(other), 0o755)
	os.WriteFile(other, []byte(`{"name":"someone-else"}`), 0o644)
	dir := filepath.Join(plugins, "aipm")
	r := &fakeRunner{}

	// --print changes nothing.
	code, out, errOut := runAntigravity(t, home, r, "install", "antigravity", "--print")
	if _, err := os.Stat(dir); code != 0 || err == nil || !strings.Contains(out, "'/opt/aipm/bin/aipm' hook antigravity") ||
		!strings.Contains(out, `"antigravity"`) || !strings.Contains(out, dir) {
		t.Fatalf("install antigravity --print: %d %q %q", code, out, errOut)
	}

	code, out, errOut = runAntigravity(t, home, r, "install", "antigravity")
	if code != 0 || !strings.Contains(out, "AIPM is installed in Antigravity") || !strings.Contains(out, "aipm uninstall antigravity") ||
		!strings.Contains(out, "new here") {
		t.Fatalf("install antigravity: %d %q %q", code, out, errOut)
	}
	for _, name := range []string{"plugin.json", "hooks.json", "mcp_config.json", "skills/aipm/SKILL.md", "assets/logo.svg"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("%s is not written: %v", name, err)
		}
	}
	hooks, _ := os.ReadFile(filepath.Join(dir, "hooks.json"))
	if !strings.Contains(string(hooks), "'/opt/aipm/bin/aipm' hook antigravity") {
		t.Fatalf("hooks.json:\n%s", hooks)
	}
	if len(r.calls) != 0 {
		t.Fatalf("installing runs nothing that changes Antigravity: %v", r.calls)
	}

	// Again, while Antigravity says the plugin is switched off: the file of an older install goes,
	// and the human is told how to switch it on.
	os.WriteFile(filepath.Join(dir, "stale.json"), []byte("{}"), 0o644)
	r.says = map[string]string{agy + " plugin list --json": `[{"name":"aipm","enabled":false,"version":"9.9.9","path":"` + dir + `"}]`}
	code, out, errOut = runAntigravity(t, home, r, "install", "antigravity")
	if _, err := os.Stat(filepath.Join(dir, "stale.json")); code != 0 || err == nil || !strings.Contains(out, "as before") ||
		!strings.Contains(out, "agy plugin enable aipm") {
		t.Fatalf("a second install: %d %q %q", code, out, errOut)
	}

	code, out, errOut = runAntigravity(t, home, r, "uninstall", "antigravity")
	if _, err := os.Stat(dir); code != 0 || err == nil || !strings.Contains(out, "AIPM 9.9.9 removed from Antigravity") {
		t.Fatalf("uninstall antigravity: %d %q %q", code, out, errOut)
	}
	if code, out, _ = runAntigravity(t, home, r, "uninstall", "antigravity"); code != 0 || !strings.Contains(out, "nothing to remove") {
		t.Fatalf("uninstalling twice: %d %q", code, out)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatalf("another plugin is gone: %v", err)
	}
}

func TestInstallAntigravityWhereThereIsNone(t *testing.T) {
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, ".gemini"), 0o755) // the Gemini CLI's, which is not Antigravity
	code, _, errOut := runAntigravity(t, home, &fakeRunner{}, "install", "antigravity")
	if code != 1 || !strings.Contains(errOut, "Antigravity was not found") {
		t.Fatalf("no Antigravity: %d %q", code, errOut)
	}
	if _, err := os.Stat(filepath.Join(home, ".gemini", "config")); err == nil {
		t.Fatal("nothing is written where there is no Antigravity")
	}
	// The IDE without agy on this machine is Antigravity all the same.
	os.MkdirAll(filepath.Join(home, ".gemini", "antigravity"), 0o755)
	if code, out, errOut := runAntigravity(t, home, &fakeRunner{}, "install", "antigravity"); code != 0 || !strings.Contains(out, "AIPM is installed in Antigravity") {
		t.Fatalf("Antigravity without agy: %d %q %q", code, out, errOut)
	} else if strings.Contains(out, "not found on this machine") || !strings.Contains(out, "its app, without the agy command") {
		t.Errorf("it is there, and said not to be: %q", out)
	}
	if code, out, errOut := runAntigravity(t, home, &fakeRunner{}, "version"); code != 0 || !strings.Contains(out, "its app, without the agy command") || !strings.Contains(out, "AIPM plugin") {
		t.Errorf("aipm version: %d %q %q", code, out, errOut)
	}
}

// aipm version shows Antigravity with what Antigravity says of the plugin.
func TestVersionShowsAntigravity(t *testing.T) {
	m := aMachine(t, aServer(t, "0.2.0"), "version")
	m.runner.says["/usr/bin/agy --version"] = "1.6.3"
	m.run().says("Antigravity  1.6.3\n", "AIPM is not set up: aipm install antigravity\n")
	m.e.Args = []string{"install", "antigravity"}
	m.run()
	m.runner.says["/usr/bin/agy plugin list --json"] = `[{"name":"other","enabled":true},{"name":"aipm","enabled":true,"version":"0.2.0","path":"/x"}]`
	m.e.Args = []string{"version"}
	m.run().says("AIPM plugin 0.2.0, the same as this command\n")
	m.runner.says["/usr/bin/agy plugin list --json"] = `[{"name":"aipm","enabled":false,"version":"0.2.0","path":"/x"}]`
	m.run().says("AIPM plugin 0.2.0, switched off\n", "agy plugin enable aipm")
	// When agy says nothing, the plugin's folder does.
	delete(m.runner.says, "/usr/bin/agy plugin list --json")
	m.run().says("AIPM plugin 0.2.0, the same as this command\n")
}

func TestInstallingOnWindows(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".gemini", "antigravity"), 0o755); err != nil {
		t.Fatal(err)
	}
	install := func(exe string, short func(string) string) (int, string, string) {
		var out, errb bytes.Buffer
		env := map[string]string{"HOME": home, "USERPROFILE": home, "AIPM_URL": "http://100.64.0.7:7717"}
		code := Run(Env{Args: []string{"install", "antigravity", "--print"}, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errb, Cwd: home, GOOS: "windows",
			Executable: exe, ShortPath: short, Getenv: func(k string) string { return env[k] }, Version: "test", LookPath: nowhere})
		return code, out.String(), errb.String()
	}
	same := func(p string) string { return p }
	if code, out, errs := install(`C:\Tools\aipm.exe`, same); code != 0 || !strings.Contains(out, `"C:/Tools/aipm.exe hook antigravity --url http://100.64.0.7:7717"`) {
		t.Errorf("%d %s %s", code, out, errs)
	}
	// A space cannot be written for every shell. Windows has a second name without it, on most disks.
	short := func(string) string { return `C:\Users\ANNLEE~1\aipm.exe` }
	if code, out, errs := install(`C:\Users\Ann Lee\aipm.exe`, short); code != 0 || !strings.Contains(out, `"C:/Users/ANNLEE~1/aipm.exe hook antigravity`) {
		t.Errorf("%d %s %s", code, out, errs)
	}
	if code, _, errs := install(`C:\Users\Ann Lee\aipm.exe`, same); code == 0 || !strings.Contains(errs, "a folder without a space") {
		t.Errorf("without a second name: %d %s", code, errs)
	}
}

// On Windows the address cannot stand in front of the command, so the command takes it itself.
func TestAHookIsToldTheAddress(t *testing.T) {
	f := newFixture(t)
	if code, _, errs := f.run("", "project", "--name", "Shop"); code != 0 {
		t.Fatal(errs)
	}
	hook := `{"hook_event_name":"SessionStart","session_id":"told","cwd":` + strconv.Quote(f.dir) + `}`
	env := map[string]string{"AIPM_URL": "http://127.0.0.1:1", "USER": "tester", "HOME": f.home}
	if code, out, errs := f.runAs(f.dir, hook, env, "hook", "claude", "--url", f.url); code != 0 || !strings.Contains(out, "Shop") {
		t.Errorf("%d %q %q", code, out, errs)
	}
}

// The folder of an agent on Windows, however it was said: as a path, or out of a file address.
func TestFoldersAsWindowsSaysThem(t *testing.T) {
	win, unix := &app{Env: Env{GOOS: "windows"}}, &app{Env: Env{GOOS: "linux"}}
	for said, want := range map[string]string{
		`C:\Users\ann\shop`:            `C:\Users\ann\shop`,
		`/C:/Users/ann/shop`:           `C:/Users/ann/shop`,
		`/c:/Users/ann/shop`:           `c:/Users/ann/shop`,
		"file:///C:/Users/ann/shop":    "C:/Users/ann/shop",
		"file:///c%3A/Users/ann/a%20b": "c:/Users/ann/a b",
	} {
		if got := win.folderSaid(said); got != want {
			t.Errorf("%s: %q", said, got)
		}
	}
	for said, want := range map[string]string{"file:///srv/a%20b": "/srv/a b", "/srv/shop": "/srv/shop", "/C:/odd": "/C:/odd", "https://aipm.example.com/x": "", "": ""} {
		if got := unix.folderSaid(said); got != want {
			t.Errorf("%s: %q", said, got)
		}
	}
}

// PowerShell puts a mark of three bytes before what it writes. Nobody sees it, and it is not JSON.
func TestFilesWithTheMarkOfPowerShell(t *testing.T) {
	const mark = "\ufeff"
	f := newFixture(t)
	if code, _, errs := f.run("", "project", "--name", "Shop"); code != 0 {
		t.Fatal(errs)
	}
	plan := `{"title":"Open the shop","items":[{"ref":"M1","title":"Counter and shelves"}]}`
	if code, out, errs := f.run(mark+plan, "plan", "-f", "-"); code != 0 || !strings.Contains(out, "Open the shop") {
		t.Errorf("a plan: %d %q %q", code, out, errs)
	}
	for file, args := range map[string][]string{ConfName: {"status"}, "TODO.md": {"todo", "sync"}} {
		path := filepath.Join(f.dir, file)
		text, err := os.ReadFile(path)
		if err != nil {
			text = []byte("- [ ] Order the shelves\r\n")
		}
		if err := os.WriteFile(path, append([]byte(mark), text...), 0o644); err != nil {
			t.Fatal(err)
		}
		if code, out, errs := f.run("", args...); code != 0 {
			t.Errorf("%s: %d %q %q", file, code, out, errs)
		}
	}
	if code, out, _ := f.run("", "todo"); code != 0 || !strings.Contains(out, "Order the shelves (T1)") {
		t.Errorf("the todo in its first line: %q", out)
	}
}
