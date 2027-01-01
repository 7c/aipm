package httpapi

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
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
	// A picture of the blog's: the smallest PNG there is.
	picture, err := e.svc.AddPicture(context.Background(), b.Project.Handle, strings.NewReader("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89\x00\x00\x00\rIDATx\x9cc\xf8\xcf\xc0\xf0\x1f\x00\x05\x00\x01\xff\x89\x99=\x1d\x00\x00\x00\x00IEND\xaeB`\x82"))
	if len(plan.Items) != 1 || d.Id == "" || todo.Id == "" || err != nil {
		e.t.Fatalf("setting up the blog: %+v %+v %+v %v", plan, d, todo, err)
	}
	// And something the blog found in a thing of a third party.
	var finding struct{ Code string }
	if code := e.do("POST", at+"/security", aReport(), &finding, home(b.Project.Handle)); code != 201 || finding.Code != "S1" {
		e.t.Fatalf("setting up the blog's finding: %d %+v", code, finding)
	}
	// And feedback of the blog's about a tool it uses.
	var feedback struct{ Code string }
	if code := e.do("POST", at+"/feedback", someFeedback(), &feedback, home(b.Project.Handle)); code != 201 || feedback.Code != "F1" {
		e.t.Fatalf("setting up the blog's feedback: %d %+v", code, feedback)
	}
	return s.Project.Handle, b.Project.Handle, map[string]string{"project": b.Project.Handle, "plan": plan.Id, "item": plan.Items[0].Id,
		"decision": d.Id, "todo": todo.Id, "ask": "V1", "picture": picture.Id, "finding": finding.Code, "feedback": feedback.Code}
}

func TestEveryOperationSaysHowFarItReaches(t *testing.T) {
	known := map[string]bool{}
	for _, o := range contract(t) {
		known[o.id] = true
		_, says := reaches[o.id]
		switch {
		case humanOnly[o.id] == says:
			t.Errorf("%s (%s %s) must be for the human alone or say how far an agent reaches with it, one of the two", o.id, o.method, o.path)
		case reaches[o.id] == inProject && !regexp.MustCompile(`\{(project|plan|item|decision|todo|picture)\}`).MatchString(o.path):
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
		// Encoded once more than needed, an id is not to pass for one that nobody knows.
		twice := regexp.MustCompile(`\{(\w+)\}`).ReplaceAllStringFunc(o.path, func(m string) string {
			return url.PathEscape(strings.NewReplacer("_", "%5F", "0x", "%30x").Replace(ids[strings.Trim(m, "{}")]))
		})
		if code := e.do(o.method, twice, body, &out, home(shop), raw); code < 400 {
			t.Errorf("%s with an id encoded twice (%s %s): %d", o.id, o.method, twice, code)
		}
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

func TestAnIDEncodedTwiceIsTheSameID(t *testing.T) {
	e := newEnv(t)
	shop, _, ids := twoProjects(e)
	for part, path := range map[string]string{"plan": "/api/v1/plans/", "decision": "/api/v1/decisions/"} {
		var out gen.Error
		id := url.PathEscape(strings.Replace(ids[part], "_", "%5F", 1))
		if code := e.do("GET", path+id, nil, &out, home(shop), raw); code != 403 || out.Error.Code != "other_project" {
			t.Errorf("%s %s: %d %+v", part, id, code, out.Error)
		}
	}
}

func TestOpeningAnotherProjectNeedsAPlaceOfItsOwn(t *testing.T) {
	e := newEnv(t)
	_, blog, _ := twoProjects(e)
	before := blogAsSeen(e, blog)
	for name, who := range map[string][]reqOpt{"no word of where it works": {raw}, "a folder that is no project": {home("root@box:/srv/loose"), raw}} {
		for what, in := range map[string]obj{
			"by its handle, only looking": {"project": blog, "create": false, "stacks": []string{"cobol"}},
			"by its handle":               {"project": blog, "stacks": []string{"cobol"}},
			"by its place":                {"location": "root@box:/opt/blog", "stacks": []string{"cobol"}},
			"moving it somewhere":         {"project": blog, "location": "root@box:/opt/elsewhere"},
		} {
			var out gen.Error
			if code := e.do("POST", "/api/v1/projects/ensure", in, &out, who...); code != 403 {
				t.Errorf("%s, %s: %d %+v", name, what, code, out)
			}
		}
	}
	if after := blogAsSeen(e, blog); after != before {
		t.Errorf("the blog is now\n%s\nwas\n%s", after, before)
	}
	// Whoever only looks changes nothing, not even in their own project.
	if code := e.do("POST", "/api/v1/projects/ensure", obj{"project": blog, "create": false, "stacks": []string{"cobol"}}, nil, home(blog), raw); code != 200 {
		t.Errorf("looking at its own: %d", code)
	}
	if after := blogAsSeen(e, blog); after != before {
		t.Error("looking changed the stacks")
	}
	// A new project is nobody else's.
	if code := e.do("POST", "/api/v1/projects/ensure", obj{"location": "root@box:/srv/new"}, nil, raw); code != 201 && code != 200 {
		t.Errorf("a new one: %d", code)
	}
}

func TestACopyIsNotRegisteredInsideAnotherProject(t *testing.T) {
	e := newEnv(t)
	shop, blog, _ := twoProjects(e)
	e.do("POST", "/api/v1/hooks/claude", obj{"native": obj{"hook_event_name": "SessionStart", "session_id": "writer", "cwd": "/opt/blog/api"},
		"ctx": obj{"cwd": "/opt/blog/api", "root": "/opt/blog/api", "host": "box"}}, nil)
	var empty struct{ Project struct{ Handle string } }
	e.do("POST", "/api/v1/projects/ensure", obj{"location": "root@box:/opt/empty"}, &empty, asHuman)
	at := func(path string) int {
		return e.do("POST", "/api/v1/projects/ensure", obj{"path": path, "host": "box", "user": "root", "new": true}, nil, home(shop), raw)
	}
	for _, path := range []string{"/opt/blog/api", "/opt/blog", "/opt/empty", "/opt"} {
		if code := at(path); code != 403 {
			t.Errorf("%s: %d", path, code)
		}
	}
	if code := e.do("GET", "/api/v1/projects/"+empty.Project.Handle, nil, nil, asHuman); code != 200 {
		t.Errorf("the empty project is gone: %d", code)
	}
	var sessions []gen.Session
	e.do("GET", "/api/v1/sessions?project="+blog, nil, &sessions, asHuman)
	if len(sessions) != 1 {
		t.Errorf("the blog lost its session: %+v", sessions)
	}
	if code := at("/opt/shop-copy"); code != 200 && code != 201 {
		t.Errorf("a copy beside the shop: %d", code)
	}
}

func TestTakingTheSettingBackHoldsForOpenStreams(t *testing.T) {
	e := newEnv(t)
	shop, blog, _ := twoProjects(e)
	allow := func(on bool) { e.do("PATCH", "/api/v1/settings", obj{"cross_project": on}, nil, asHuman) }
	allow(true)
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
	todo := func(project, title string) {
		e.do("POST", "/api/v1/projects/"+project+"/todos", obj{"title": title}, nil, asHuman)
	}
	todo(blog, "Seen by all")
	heard := func(until string) string {
		var all []string
		for lines.Scan() {
			all = append(all, lines.Text())
			if strings.Contains(lines.Text(), until) {
				break
			}
		}
		return strings.Join(all, "\n")
	}
	if got := heard("Seen by all"); !strings.Contains(got, "Seen by all") {
		t.Fatalf("while it is allowed: %s", got)
	}
	allow(false)
	todo(blog, "Of the blog alone")
	todo(shop, "Of the shop")
	if got := heard("Of the shop"); strings.Contains(got, "Of the blog alone") || !strings.Contains(got, "Of the shop") {
		t.Errorf("after it was taken back: %s", got)
	}
}
