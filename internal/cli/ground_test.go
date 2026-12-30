package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/7c/aipm/internal/api/gen"
)

// sharedServer has two projects whose agents were both on db1, one of them with open work there.
func sharedServer(t *testing.T) (f *fixture, blog string) {
	t.Helper()
	f = newFixture(t)
	blog = filepath.Join(t.TempDir(), "blog")
	if err := os.MkdirAll(filepath.Join(blog, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.run("", "project", "--name", "Shop")
	ofTheBlog := map[string]string{"AIPM_URL": f.url, "CLAUDE_CODE_SESSION_ID": "b1", "USER": "tester", "HOME": f.home}
	f.runEnv(blog, ofTheBlog, "project", "--name", "Blog")
	f.runEnv(blog, ofTheBlog, "todo", "add", "Move the database on db1.example.com to the new disk", "--for", "human", "--why", testWhy)
	command := func(dir, session, command string) string {
		raw, _ := json.Marshal(map[string]any{"hook_event_name": "PreToolUse", "session_id": session, "cwd": dir, "tool_name": "Bash",
			"tool_input": map[string]any{"command": command}})
		_, out, errOut := f.runIn(dir, string(raw), "hook", "claude")
		if errOut != "" {
			t.Fatal(errOut)
		}
		return out
	}
	if out := command(blog, "b1", "ssh root@db1.example.com uptime"); out != "" {
		t.Fatalf("nobody else is there: %q", out)
	}
	if out := command(f.dir, "abc", "ssh root@db1.example.com 'systemctl restart postgres'"); !strings.Contains(out, `The project \"Blog\" (0x`) ||
		!strings.Contains(out, "aipm ground db1.example.com") {
		t.Fatalf("the second project is warned: %q", out)
	}
	return f, blog
}

func TestGroundSaysWhoIsOnAServer(t *testing.T) {
	f, _ := sharedServer(t)
	// Who was there is for every project to know, what they work on is not.
	if code, out, _ := f.run("", "ground", "db1.example.com"); code != 0 || !strings.Contains(out, "Blog (0x") || strings.Contains(out, "Move the database") ||
		!strings.Contains(out, "as far as this project may see") {
		t.Fatalf("of another project: %d\n%s", code, out)
	}
	f.acrossProjects()
	code, out, errOut := f.run("", "ground", "db1.example.com")
	if code != 0 || errOut != "" {
		t.Fatalf("ground: %d %q", code, errOut)
	}
	for _, want := range []string{"SERVER", "db1.example.com", "WHO WAS THERE", "Shop (0x", "Blog (0x", "claude", "OPEN WORK THAT NAMES IT",
		"Move the database on db1.example.com to the new disk (T1)", "for information"} {
		if !strings.Contains(out, want) {
			t.Errorf("%q is missing in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "postgres") {
		t.Errorf("no command is known: %s", out)
	}
	// Without a name: every server of the last days, one line each.
	if code, out, _ = f.run("", "ground"); code != 0 || !strings.Contains(out, "SERVERS") || strings.Count(out, "db1.example.com") != 1 ||
		!strings.Contains(out, "Shop") || !strings.Contains(out, "Blog") {
		t.Fatalf("all servers: %d\n%s", code, out)
	}
	if code, out, _ = f.run("", "ground", "web9.example.com"); code != 0 || !strings.Contains(out, "No agent was there in the last 7 days") {
		t.Fatalf("a server nobody was on: %d\n%s", code, out)
	}
	if code, _, errOut = f.run("", "ground", "two words"); code != 1 || !strings.Contains(errOut, "not the name of a server") {
		t.Fatalf("no server: %d %q", code, errOut)
	}
	if code, _, errOut = f.run("", "ground", "db1", "db2"); code != 2 || !strings.Contains(errOut, "aipm ground [server]") {
		t.Fatalf("one server at a time: %d %q", code, errOut)
	}
	var list []gen.ServerGround
	if code, out, _ = f.run("", "ground", "db1.example.com", "--json"); code != 0 || json.Unmarshal([]byte(out), &list) != nil || len(list) != 1 ||
		len(list[0].Uses) != 2 || len(list[0].Mentions) != 1 {
		t.Fatalf("for machines: %d %s", code, out)
	}
}

func TestGroundBeforeAnyServerWasReached(t *testing.T) {
	f := newFixture(t)
	if code, out, _ := f.run("", "ground"); code != 0 || !strings.Contains(out, "No agent reached another server in the last 7 days") {
		t.Fatalf("%d %s", code, out)
	}
}

// The name in the ssh configuration of this machine stands for the server it leads to.
func TestGroundKnowsTheNamesOfTheSSHConfiguration(t *testing.T) {
	f, _ := sharedServer(t)
	home := sshHome(t, map[string]string{"config": "Host store\n  HostName db1.example.com\nHost gone\n  HostName web9.example.com\n"})
	code, out, _ := f.runWith(map[string]string{"HOME": home}, "ground", "root@store")
	if code != 0 || !strings.Contains(out, "db1.example.com") || !strings.Contains(out, "Blog (0x") {
		t.Fatalf("%d %s", code, out)
	}
	if code, out, _ = f.runWith(map[string]string{"HOME": home}, "ground", "gone"); code != 0 || !strings.Contains(out, "web9.example.com") {
		t.Fatalf("%d %s", code, out)
	}
}

func TestTheGroundTool(t *testing.T) {
	f, _ := sharedServer(t)
	f.acrossProjects()
	cs := connectMCP(t, f, f.dir)
	text, isErr := call(t, cs, "ground", map[string]any{"server": "db1.example.com"})
	if isErr || !strings.Contains(text, "Blog (0x") || !strings.Contains(text, "(T1)") {
		t.Fatalf("%v %s", isErr, text)
	}
	if text, isErr = call(t, cs, "ground", nil); isErr || !strings.Contains(text, "db1.example.com") {
		t.Fatalf("%v %s", isErr, text)
	}
	tools, err := cs.ListTools(context.Background(), &mcp.ListToolsParams{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if tool.Name == "ground" && strings.Contains(tool.Description, "before") {
			return
		}
	}
	t.Fatal("the tool says when to use it")
}

// An older server does not know the question: the answer says what to do.
func TestGroundWithAnOlderServer(t *testing.T) {
	f := newFixture(t)
	old := httptest.NewServer(http.NotFoundHandler())
	defer old.Close()
	f.url = old.URL
	if code, _, errOut := f.run("", "ground"); code != 1 || !strings.Contains(errOut, "0.9.0") {
		t.Fatalf("%d %q", code, errOut)
	}
}
