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
