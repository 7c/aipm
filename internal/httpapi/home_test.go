package httpapi

import (
	"bufio"
	"encoding/json"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// operation is one operation of the contract.
type operation struct{ method, path, id string }

// contract lists every operation of the API contract.
func contract(t *testing.T) []operation {
	t.Helper()
	raw, err := os.ReadFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	pathRe, methodRe, idRe := regexp.MustCompile(`^  (/\S+):$`), regexp.MustCompile(`^    (get|post|put|patch|delete):$`), regexp.MustCompile(`^      operationId: (\w+)$`)
	var out []operation
	var path, method string
	for _, line := range strings.Split(string(raw), "\n") {
		if m := pathRe.FindStringSubmatch(line); m != nil {
			path = m[1]
		} else if m := methodRe.FindStringSubmatch(line); m != nil {
			method = strings.ToUpper(m[1])
		} else if m := idRe.FindStringSubmatch(line); m != nil {
			out = append(out, operation{method, path, strings.ToUpper(m[1][:1]) + m[1][1:]})
		}
	}
	if len(out) < 60 {
		t.Fatalf("read only %d operations", len(out))
	}
	return out
}

func home(ref string) reqOpt { return func(r *http.Request) { r.Header.Set("X-AIPM-Home", ref) } }

// raw is a caller that is no aipm command.
func raw(r *http.Request) { r.Header.Del("X-AIPM-Via") }

// twoProjects registers a shop and a blog that has something of everything.
func twoProjects(e *testEnv) (shop, blog string, ids map[string]string) {
	e.t.Helper()
	var s, b struct{ Project struct{ Id, Handle string } }
	e.do("POST", "/api/v1/projects/ensure", obj{"location": "root@box:/opt/shop"}, &s)
	e.do("POST", "/api/v1/projects/ensure", obj{"location": "root@box:/opt/blog"}, &b)
	var plan struct {
		Id    string
		Items []struct{ Id string }
	}
	var d, todo struct{ Id string }
	at := "/api/v1/projects/" + b.Project.Handle
	e.do("POST", at+"/plans", obj{"title": "New look", "items": []obj{{"ref": "M1", "title": "Logo"}}}, &plan)
	e.do("POST", at+"/decisions", obj{"question": "Which logo?"}, &d)
	e.do("POST", at+"/todos", obj{"title": "Renew the domain"}, &todo)
	if len(plan.Items) != 1 || d.Id == "" || todo.Id == "" {
		e.t.Fatalf("setting up the blog: %+v %+v %+v", plan, d, todo)
	}
	return s.Project.Handle, b.Project.Handle, map[string]string{"project": b.Project.Handle, "plan": plan.Id, "item": plan.Items[0].Id,
		"decision": d.Id, "todo": todo.Id}
}

func TestEveryOperationSaysHowFarItReaches(t *testing.T) {
	known := map[string]bool{}
	for _, o := range contract(t) {
		known[o.id] = true
		_, says := reaches[o.id]
		switch {
		case humanOnly[o.id] == says:
			t.Errorf("%s (%s %s) must be for the human alone or say how far an agent reaches with it, one of the two", o.id, o.method, o.path)
		case reaches[o.id] == inProject && !regexp.MustCompile(`\{(project|plan|item|decision|todo)\}`).MatchString(o.path):
			t.Errorf("%s: %s names nothing in a project", o.id, o.path)
		}
	}
	for id := range reaches {
		if !known[id] {
			t.Errorf("%s is not in the contract", id)
		}
	}
}

// blogAsSeen is everything the human sees of the blog, without what only tells the time.
func blogAsSeen(e *testEnv, blog string) string {
	var out []string
	for _, path := range []string{"", "/todos", "/decisions", "/messages", "/plans", "/rules"} {
		var v any
		if code := e.do("GET", "/api/v1/projects/"+blog+path, nil, &v, asHuman); code != 200 {
			e.t.Fatalf("%s: %d", path, code)
		}
		b, _ := json.Marshal(v)
		out = append(out, string(b))
	}
	return regexp.MustCompile(`"at":"[^"]*"`).ReplaceAllString(strings.Join(out, "\n"), "")
}

func TestNoOperationReachesIntoAnotherProject(t *testing.T) {
	e := newEnv(t)
	shop, blog, ids := twoProjects(e)
	before := blogAsSeen(e, blog)
	tried := 0
	for _, o := range contract(t) {
		if reaches[o.id] != inProject && reaches[o.id] != wholeBoard {
			continue
		}
		path := regexp.MustCompile(`\{(\w+)\}`).ReplaceAllStringFunc(o.path, func(m string) string { return ids[strings.Trim(m, "{}")] })
		var body any
		if o.method != "GET" && o.method != "DELETE" {
			body = obj{}
		}
		var out gen.Error
		if code := e.do(o.method, path, body, &out, home(shop), raw); code != 403 || out.Error.Code != "other_project" {
			t.Errorf("%s (%s %s): %d %+v", o.id, o.method, path, code, out.Error)
		}
		if code := e.do(o.method, path, body, &out, raw); code != 403 || out.Error.Code != "home_unknown" {
			t.Errorf("%s without a word of where it works: %d %+v", o.id, code, out.Error)
		}
		tried++
	}
	if tried < 30 {
		t.Errorf("only %d operations were tried", tried)
	}
	if after := blogAsSeen(e, blog); after != before {
		t.Errorf("something reached the blog:\n%s\nwas\n%s", after, before)
	}
}

func TestAnAgentWorksInItsOwnProjectAsBefore(t *testing.T) {
	e := newEnv(t)
	_, blog, ids := twoProjects(e)
	for _, path := range []string{"/api/v1/projects/" + blog, "/api/v1/plans/" + ids["plan"], "/api/v1/decisions/" + ids["decision"], "/api/v1/projects/" + blog + "/inbox"} {
		if code := e.do("GET", path, nil, nil, home(blog), raw); code != 200 {
			t.Errorf("%s: %d", path, code)
		}
	}
	if code := e.do("PATCH", "/api/v1/todos/"+ids["todo"], obj{"done": true}, nil, home(blog), raw); code != 200 {
		t.Errorf("its todo: %d", code)
	}
	// The human, in the browser or with the admin token, sees every project.
	for name, who := range map[string]reqOpt{"browser": asHuman, "token": func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+e.token) }} {
		if code := e.do("GET", "/api/v1/overview", nil, nil, who, raw); code != 200 {
			t.Errorf("the human by %s: %d", name, code)
		}
	}
}

func TestListsOverHTTPHoldTheOwnProject(t *testing.T) {
	e := newEnv(t)
	shop, blog, _ := twoProjects(e)
	text := func(path string, who ...reqOpt) (string, int) {
		var v any
		code := e.do("GET", path, nil, &v, append(who, raw)...)
		b, _ := json.Marshal(v)
		return string(b), code
	}
	for _, path := range []string{"/api/v1/projects", "/api/v1/sessions", "/api/v1/decisions", "/api/v1/events", "/api/v1/resolve?q=M1", "/api/v1/servers"} {
		if got, code := text(path, home(shop)); code != 200 || strings.Contains(got, blog) || strings.Contains(got, "logo") {
			t.Errorf("%s tells the shop of the blog: %d %s", path, code, got)
		}
		if got, code := text(path, asHuman); code != 200 || (path != "/api/v1/sessions" && path != "/api/v1/servers" && !strings.Contains(got, blog)) {
			t.Errorf("%s for the human: %d %s", path, code, got)
		}
	}
	for _, path := range []string{"/api/v1/sessions?project=" + blog, "/api/v1/events?project=" + blog, "/api/v1/resolve?q=M1&project=" + blog, "/api/v1/events/stream?project=" + blog} {
		if got, code := text(path, home(shop)); code != 403 || !strings.Contains(got, "other_project") {
			t.Errorf("%s: %d %s", path, code, got)
		}
	}
}

func TestTheStreamOfAnAgentIsItsProject(t *testing.T) {
	e := newEnv(t)
	shop, blog, _ := twoProjects(e)
	req, _ := http.NewRequest("GET", e.srv.URL+"/api/v1/events/stream", nil)
	req.Header.Set("X-AIPM-Home", shop)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	time.AfterFunc(5*time.Second, func() { res.Body.Close() })
	lines := bufio.NewScanner(res.Body)
	lines.Scan() // it is connected
	e.do("POST", "/api/v1/projects/"+blog+"/todos", obj{"title": "Of the blog"}, nil)
	e.do("POST", "/api/v1/projects/"+shop+"/todos", obj{"title": "Of the shop"}, nil)
	for lines.Scan() {
		if strings.Contains(lines.Text(), "Of the blog") {
			t.Fatal("the shop heard of the blog")
		}
		if strings.Contains(lines.Text(), "Of the shop") {
			return
		}
	}
	t.Error("the shop did not hear of itself")
}

func TestTheSettingOpensProjectsToEachOther(t *testing.T) {
	e := newEnv(t)
	shop, blog, _ := twoProjects(e)
	at := "/api/v1/projects/" + blog
	var out gen.Error
	if code := e.do("PATCH", "/api/v1/settings", obj{"cross_project": true}, &out, home(shop), raw); code != 403 || out.Error.Code != "forbidden" {
		t.Fatalf("an agent does not free itself: %d %+v", code, out)
	}
	var s gen.Settings
	if code := e.do("PATCH", "/api/v1/settings", obj{"cross_project": true}, &s, asHuman); code != 200 || !s.CrossProject || s.Theme == "" {
		t.Fatalf("the human allows it: %d %+v", code, s)
	}
	if code := e.do("GET", at, nil, nil, home(shop), raw); code != 200 {
		t.Errorf("allowed now: %d", code)
	}
	if code := e.do("PATCH", "/api/v1/settings", obj{"cross_project": false}, &s, asHuman); code != 200 || s.CrossProject {
		t.Fatalf("and takes it back: %d %+v", code, s)
	}
	if code := e.do("GET", at, nil, nil, home(shop), raw); code != 403 {
		t.Errorf("refused again: %d", code)
	}
}

func TestCommandsFromBeforeTheRuleGoOnWorking(t *testing.T) {
	e := newEnv(t)
	shop, blog, _ := twoProjects(e)
	// They say that they are the aipm command, and not where they work.
	old := func(via string) reqOpt { return func(r *http.Request) { r.Header.Set("X-AIPM-Via", via) } }
	for _, via := range []string{"cli", "mcp"} {
		if code := e.do("GET", "/api/v1/projects/"+blog, nil, nil, old(via)); code != 200 {
			t.Errorf("%s: %d", via, code)
		}
	}
	if code := e.do("GET", "/api/v1/projects/"+blog, nil, nil, old("mcp-http")); code != 403 {
		t.Errorf("the tools over HTTP are this server's own and never old: %d", code)
	}
	// With a session that the server knows they are held to its project like any other.
	in := session("claude:a1")
	if code := e.do("POST", "/api/v1/projects/"+shop+"/todos", obj{"title": "Sweep"}, nil, old("cli"), in); code != 201 {
		t.Fatalf("the shop's: %d", code)
	}
	if code := e.do("GET", "/api/v1/projects/"+blog, nil, nil, old("cli"), in); code != 403 {
		t.Errorf("a known session: %d", code)
	}
	var unsaid, refused int
	e.auditRecords(func(r obj) bool {
		if r["kind"] == "event" {
			return false
		}
		if r["home"] == "not said" && r["method"] == "GET" {
			unsaid++
		}
		res, _ := json.Marshal(r["response"])
		if strings.Contains(string(res), "other_project") && r["session"] == "claude:a1" {
			refused++
		}
		return refused > 0
	})
	if unsaid < 2 || refused != 1 {
		t.Errorf("the audit log says who did not say where it works (%d) and what was refused (%d)", unsaid, refused)
	}
}
