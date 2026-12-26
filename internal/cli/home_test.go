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

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/core"
	"github.com/7c/aipm/internal/httpapi"
)

// secondProject makes another folder beside the fixture's and registers it, as a session of its own.
func (f *fixture) secondProject(name string) (dir string, p gen.Project) {
	f.t.Helper()
	dir = filepath.Join(filepath.Dir(f.dir), name)
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		f.t.Fatal(err)
	}
	host, _ := os.Hostname()
	res, err := f.svc.EnsureProject(context.Background(), gen.ProjectEnsure{Path: &dir, User: ptr("tester"), Host: &host}, "")
	if err != nil {
		f.t.Fatal(err)
	}
	if err := WriteConf(dir, Conf{Project: res.Project.Id, Handle: res.Project.Handle, Name: res.Project.Name}); err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.svc.HandleHook(context.Background(), "claude", gen.HookRequest{Native: map[string]any{"hook_event_name": "SessionStart", "session_id": "in-" + name, "cwd": dir},
		Ctx: gen.HookContext{Cwd: dir, Root: &dir, Host: &host}}); err != nil {
		f.t.Fatal(err)
	}
	return dir, *res.Project
}

// acrossProjects lets agents work across projects, as the human can.
func (f *fixture) acrossProjects() {
	f.t.Helper()
	on := true
	if _, err := f.svc.PatchSettings(context.Background(), gen.SettingsPatch{CrossProject: &on}); err != nil {
		f.t.Fatal(err)
	}
}

func TestACommandReachesOnlyTheProjectItRunsIn(t *testing.T) {
	f := newFixture(t)
	if code, _, errs := f.run("", "project"); code != 0 {
		t.Fatal(errs)
	}
	blogDir, blog := f.secondProject("blog")
	plain := map[string]string{"AIPM_URL": f.url, "USER": "tester", "HOME": f.home} // no session: a terminal, or tools

	for _, args := range [][]string{{"status", "--project", blog.Handle}, {"todo", "add", "Not mine", "--project", blog.Handle}, {"project", "--project", blog.Handle}} {
		for name, env := range map[string]map[string]string{"in a session": nil, "without one": plain} {
			code, out, errs := f.runEnv(f.dir, env, args...)
			if code == 0 || !strings.Contains(errs, "another project") || !strings.Contains(errs, "the human") {
				t.Errorf("%s %v: %d %q %q", name, args, code, out, errs)
			}
		}
	}
	// A session takes its project along; a terminal is where its folder is.
	if code, _, errs := f.runEnv(blogDir, nil, "status"); code == 0 || !strings.Contains(errs, "another project") {
		t.Errorf("cd in a session: %d %q", code, errs)
	}
	if code, out, errs := f.runEnv(blogDir, plain, "status"); code != 0 || !strings.Contains(out, "blog") {
		t.Errorf("a terminal in the blog: %d %q %q", code, out, errs)
	}
	if todos, _ := f.svc.ListTodos(context.Background(), blog.Handle, "", ""); len(todos) != 0 {
		t.Errorf("the blog has %+v", todos)
	}

	f.acrossProjects()
	if code, out, errs := f.run("", "status", "--project", blog.Handle); code != 0 || !strings.Contains(out, "blog") {
		t.Errorf("once the human allowed it: %d %q %q", code, out, errs)
	}
}

func TestAFolderThatIsNoProjectShowsNoOther(t *testing.T) {
	f := newFixture(t)
	_, blog := f.secondProject("blog")
	for _, args := range [][]string{{"status"}, {"status", "--project", blog.Handle}} {
		code, out, errs := f.run("", args...)
		if code == 0 || !strings.Contains(errs, "aipm project") || strings.Contains(out, "PROJECTS") {
			t.Errorf("%v: %d %q %q", args, code, out, errs)
		}
	}
	// A folder with a name that no header could carry as it is.
	odd := filepath.Join(filepath.Dir(f.dir), "Büro\t100% ü")
	if err := os.MkdirAll(filepath.Join(odd, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	host, _ := os.Hostname()
	if _, err := f.svc.EnsureProject(context.Background(), gen.ProjectEnsure{Path: &odd, User: ptr("tester"), Host: &host}, ""); err != nil {
		t.Fatal(err)
	}
	if code, out, errs := f.runEnv(odd, map[string]string{"AIPM_URL": f.url, "USER": "tester", "HOME": f.home}, "status"); code != 0 {
		t.Errorf("%d %q %q", code, out, errs)
	}
}

func TestToolsReachOnlyTheirProject(t *testing.T) {
	f := newFixture(t)
	if code, _, errs := f.run("", "project"); code != 0 {
		t.Fatal(errs)
	}
	_, blog := f.secondProject("blog")
	cs := connectMCPWith(t, f.dir, map[string]string{"AIPM_URL": f.url, "USER": "tester", "HOME": f.home})
	if text, isErr := call(t, cs, "status", nil); isErr {
		t.Fatalf("its own: %q", text)
	}
	for tool, args := range map[string]map[string]any{
		"status": {}, "todo_add": {"title": "Not mine"}, "decision_ask": {"question": "May I?"}, "inbox_check": {}, "project_open": {}, "resolve": {"query": "M1"},
	} {
		args["project"] = blog.Handle
		if text, isErr := call(t, cs, tool, args); !isErr || !strings.Contains(text, "another project") {
			t.Errorf("%s: %v %q", tool, isErr, text)
		}
	}
	loose := connectMCPWith(t, t.TempDir(), map[string]string{"AIPM_URL": f.url, "USER": "tester", "HOME": f.home})
	if text, isErr := call(t, loose, "status", map[string]any{"project": blog.Handle}); !isErr || !strings.Contains(text, "project_open") || strings.Contains(text, "`aipm") {
		t.Errorf("in the words of the tools: %v %q", isErr, text)
	}
}

func TestToolsOverHTTPSayTheirProjectInTheAddress(t *testing.T) {
	svc, err := core.Open(core.Options{DataDir: t.TempDir(), Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	var root http.Handler
	root = httpapi.New(svc, nil, httpapi.Options{Loopback: true,
		Extra: func(mux *http.ServeMux) { MountMCP(mux, "test", func() http.Handler { return root }) }}).Handler()
	srv := httptest.NewServer(root)
	t.Cleanup(func() { srv.CloseClientConnections(); srv.Close(); svc.Close() })
	connect := func(query string) *mcp.ClientSession {
		cs, err := mcp.NewClient(&mcp.Implementation{Name: "remote", Version: "1"}, nil).
			Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: srv.URL + "/mcp" + query}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cs.Close() })
		return cs
	}
	handleRe := regexp.MustCompile(`0x[0-9a-f]{3,4}`)
	open := connect("")
	text, _ := call(t, open, "project_open", map[string]any{"location": "root@build1:/opt/shop"})
	shop := handleRe.FindString(text)
	text, _ = call(t, open, "project_open", map[string]any{"location": "root@build1:/opt/blog"})
	blog := handleRe.FindString(text)
	if shop == "" || blog == "" || shop == blog {
		t.Fatalf("two projects: %q %q", shop, blog)
	}
	if text, isErr := call(t, open, "status", map[string]any{"project": shop}); !isErr || !strings.Contains(text, "/mcp?project=") {
		t.Errorf("without a project in the address it says how: %v %q", isErr, text)
	}
	mine := connect("?project=" + shop)
	if text, isErr := call(t, mine, "status", nil); isErr || !strings.Contains(text, "shop") {
		t.Errorf("then its project need not be named: %v %q", isErr, text)
	}
	if text, isErr := call(t, mine, "status", map[string]any{"project": blog}); !isErr || !strings.Contains(text, "another project") {
		t.Errorf("another one: %v %q", isErr, text)
	}
}

func TestToolsStartedAboveAProjectWorkInTheOneTheyOpen(t *testing.T) {
	f := newFixture(t)
	_, blog := f.secondProject("blog")
	above := t.TempDir()
	shop := filepath.Join(above, "shop")
	if err := os.MkdirAll(filepath.Join(shop, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	host, _ := os.Hostname()
	env := map[string]string{"AIPM_URL": f.url, "USER": "tester", "HOME": f.home}
	at := "tester@" + host + ":" + shop
	cs := connectMCPWith(t, above, env)
	text, isErr := call(t, cs, "project_open", map[string]any{"location": at, "name": "Shop"})
	handle := regexp.MustCompile(`0x[0-9a-f]+`).FindString(text)
	if isErr || handle == "" {
		t.Fatal(text)
	}
	for _, args := range []map[string]any{{"project": handle, "title": "Paint it"}, {"title": "Dry it"}} {
		if text, isErr := call(t, cs, "todo_add", args); isErr {
			t.Errorf("%v: %s", args, text)
		}
	}
	for tool, args := range map[string]map[string]any{"status": {"project": blog.Handle}, "project_open": {"project": blog.Handle}} {
		if text, isErr := call(t, cs, tool, args); !isErr || !strings.Contains(text, "another project") {
			t.Errorf("%s of a second project: %s", tool, text)
		}
	}

	// Started again, the tools know nothing of it: they hear how to go on, and what they do then
	// does not move the project into the folder above.
	cs = connectMCPWith(t, above, env)
	text, isErr = call(t, cs, "status", map[string]any{"project": handle})
	if !isErr || !strings.Contains(text, "project_open") || !strings.Contains(text, at) || strings.Contains(text, "`aipm") {
		t.Errorf("the refusal: %s", text)
	}
	if text, isErr = call(t, cs, "project_open", map[string]any{"location": at}); isErr {
		t.Errorf("opening it: %s", text)
	}
	if text, isErr = call(t, cs, "status", nil); isErr || !strings.Contains(text, "Shop") {
		t.Errorf("after that: %s", text)
	}
	if _, err := os.Stat(filepath.Join(above, ConfName)); err == nil {
		t.Error("the folder above became the project")
	}
}

func TestAWorktreeBesideTheRepositoryIsItsProject(t *testing.T) {
	f := newFixture(t)
	if code, _, errs := f.run("", "project", "--name", "Shop"); code != 0 {
		t.Fatal(errs)
	}
	tree := filepath.Join(filepath.Dir(f.dir), "shop-old-branch") // from before AIPM.conf was committed
	inGit := filepath.Join(f.dir, ".git", "worktrees", "shop-old-branch")
	for _, dir := range []string{filepath.Join(tree, "web"), inGit} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(tree, ".git"), []byte("gitdir: "+inGit+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	plain := map[string]string{"AIPM_URL": f.url, "USER": "tester", "HOME": f.home}
	for _, dir := range []string{tree, filepath.Join(tree, "web")} {
		if code, out, errs := f.runEnv(dir, plain, "status"); code != 0 || !strings.Contains(out, "Shop") {
			t.Errorf("%s: %d %q %q", dir, code, out, errs)
		}
	}
	// A session that starts there is at home in it.
	hook := `{"hook_event_name":"SessionStart","session_id":"in-tree","cwd":"` + tree + `"}`
	if code, _, errs := f.runIn(tree, hook, "hook", "claude"); code != 0 {
		t.Fatal(errs)
	}
	sessions, err := f.svc.ListSessions(context.Background(), "", false)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, s := range sessions {
		if s.Id == "claude:in-tree" {
			found = s.ProjectId != nil
		}
	}
	if !found {
		t.Errorf("the session has no project: %+v", sessions)
	}
	// A module of a repository is a repository of its own.
	module := filepath.Join(t.TempDir(), "module")
	if err := os.MkdirAll(module, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(module, ".git"), []byte("gitdir: "+filepath.Join(f.dir, ".git", "modules", "x")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := f.runEnv(module, plain, "status"); code == 0 {
		t.Errorf("a submodule: %s", out)
	}
}

func TestAConversationWithoutHooksHasOneProject(t *testing.T) {
	f := newFixture(t)
	if code, _, errs := f.run("", "project", "--name", "Shop"); code != 0 {
		t.Fatal(errs)
	}
	_, blog := f.secondProject("blog")
	list, err := f.svc.ListProjects(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	shop := list[0]
	for _, p := range list {
		if p.Name == "Shop" {
			shop = p
		}
	}
	env := map[string]string{"AIPM_URL": f.url, "USER": "tester", "HOME": f.home}
	server := NewMCPServer(Env{Cwd: t.TempDir(), Getenv: func(k string) string { return env[k] }, Version: "test", Agent: "antigravity", LookPath: nowhere})
	st, ct := mcp.NewInMemoryTransports()
	if _, err := server.Connect(context.Background(), st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	status := func(meta mcp.Meta, project string) (string, bool) {
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "status", Arguments: map[string]any{"project": project}, Meta: meta})
		if err != nil {
			t.Fatal(err)
		}
		return res.Content[0].(*mcp.TextContent).Text, res.IsError
	}
	conversation := mcp.Meta{agConversation: "unknown-1"}
	if text, isErr := status(conversation, shop.Handle); isErr {
		t.Errorf("its first project: %s", text)
	}
	if text, isErr := status(conversation, blog.Handle); !isErr || !strings.Contains(text, "another project") {
		t.Errorf("a second one: %s", text)
	}
	if text, isErr := status(nil, blog.Handle); !isErr || !strings.Contains(text, "AIPM_PROJECT") {
		t.Errorf("without a conversation: %s", text)
	}
}

// Opening the project from a worktree is no move: its place stays the repository, whether the branch
// has the AIPM.conf or not. Only who says so makes the worktree the place, or a project of its own.
func TestOpeningAProjectInItsWorktreeDoesNotMoveIt(t *testing.T) {
	f := newFixture(t)
	if code, _, errs := f.run("", "project", "--name", "Shop"); code != 0 {
		t.Fatal(errs)
	}
	handle := ""
	place := func() (string, int) {
		t.Helper()
		all, err := f.svc.ListProjects(context.Background(), false)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range all {
			if p.Name == "Shop" {
				handle = p.Handle
				return p.Path, len(all)
			}
		}
		return "", len(all)
	}
	home, count := place()
	conf, err := os.ReadFile(filepath.Join(f.dir, ConfName))
	if err != nil {
		t.Fatal(err)
	}
	worktree := func(name string, withConf bool) string {
		t.Helper()
		tree, inGit := filepath.Join(filepath.Dir(f.dir), name), filepath.Join(f.dir, ".git", "worktrees", name)
		for _, dir := range []string{tree, inGit} {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		files := map[string]string{".git": "gitdir: " + inGit + "\n"}
		if withConf {
			files[ConfName] = string(conf)
		}
		for file, text := range files {
			if err := os.WriteFile(filepath.Join(tree, file), []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return tree
	}
	plain := map[string]string{"AIPM_URL": f.url, "USER": "tester", "HOME": f.home}
	for name, withConf := range map[string]bool{"shop-with": true, "shop-without": false} {
		code, out, errs := f.runEnv(worktree(name, withConf), plain, "project")
		if now, n := place(); code != 0 || !strings.Contains(out, "Shop") || now != home || n != count {
			t.Errorf("%s: %d %q %q, now %d projects, Shop at %s and not %s", name, code, out, errs, n, now, home)
		}
	}
	// One that was made a project of its own stays that.
	own := worktree("shop-own", true)
	for _, args := range [][]string{{"project", "--new", "--name", "Shop next"}, {"project"}, {"status"}} {
		code, out, errs := f.runEnv(own, plain, args...)
		if now, n := place(); code != 0 || !strings.Contains(out, "Shop next") || now != home || n != count+1 {
			t.Errorf("%v in a worktree of its own: %d %q %q, now %d projects, Shop at %s", args, code, out, errs, n, now)
		}
	}
	count++
	// A repository without the file: its worktree is no project of its own either.
	if err := os.Remove(filepath.Join(f.dir, ConfName)); err != nil {
		t.Fatal(err)
	}
	code, out, errs := f.runEnv(worktree("shop-bare", false), plain, "project")
	if now, n := place(); code != 0 || now != home || n != count {
		t.Errorf("without the file: %d %q %q, now %d projects, Shop at %s and not %s", code, out, errs, n, now, home)
	}
	// Said in so many words, the worktree becomes the place.
	tree := worktree("shop-with", true)
	if code, out, errs := f.runEnv(tree, plain, "project", "--project", handle); code != 0 {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	if now, _ := place(); now != tree {
		t.Errorf("claimed for the worktree, Shop is at %s and not %s", now, tree)
	}
}
