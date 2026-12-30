package httpapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/7c/aipm/internal/audit"
	"github.com/7c/aipm/internal/core"
)

type testEnv struct {
	t     *testing.T
	srv   *httptest.Server
	svc   *core.Service
	logs  string
	token string
}

func newEnv(t *testing.T) *testEnv { return newEnvWith(t, nil) }

// newEnvWith starts a server whose options the caller may change (for example to turn
// remote mode on).
func newEnvWith(t *testing.T, change func(*Options)) *testEnv { return newEnvAt(t, change, nil) }

// newEnvAt is newEnvWith with a clock the test moves (nil is the real time).
func newEnvAt(t *testing.T, change func(*Options), now func() time.Time) *testEnv {
	t.Helper()
	svc, err := core.Open(core.Options{DataDir: t.TempDir(), Version: "test", Now: now})
	if err != nil {
		t.Fatal(err)
	}
	logs := filepath.Join(t.TempDir(), "logs")
	lg, err := audit.New(logs, 7, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	ui := fstest.MapFS{
		"index.html":    {Data: []byte("<html><head><title>AIPM</title></head><body>AIPM UI</body></html>")},
		"assets/app.js": {Data: []byte("console.log('aipm')")},
		"vault.html":    {Data: []byte("<title>Vault</title>")},
	}
	opts := Options{Loopback: true, UI: ui, Spec: []byte("openapi: 3.0.3\n"), AdminToken: "secret-token"}
	if change != nil {
		change(&opts)
	}
	s := New(svc, lg, opts)
	ctx, cancel := context.WithCancel(context.Background())
	go s.AuditEvents(ctx)
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(func() {
		cancel()
		srv.CloseClientConnections()
		srv.Close()
		lg.Close()
		svc.Close()
	})
	return &testEnv{t: t, srv: srv, svc: svc, logs: logs, token: "secret-token"}
}

type reqOpt func(*http.Request)

func asHuman(r *http.Request)  { r.Header.Set("Sec-Fetch-Site", "same-origin") }
func session(id string) reqOpt { return func(r *http.Request) { r.Header.Set("X-AIPM-Session", id) } }

// do sends a JSON request and decodes the JSON response into out (if not nil).
func (e *testEnv) do(method, path string, body any, out any, opts ...reqOpt) int {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, e.srv.URL+path, rd)
	if err != nil {
		e.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	// Most tests are not about who works where: they call like an aipm command that does not say.
	req.Header.Set("X-AIPM-Via", "cli")
	for _, o := range opts {
		o(req)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			e.t.Fatalf("%s %s: response is not JSON: %q", method, path, raw)
		}
	}
	return res.StatusCode
}

type obj = map[string]any

func TestHealthSpecAndDocs(t *testing.T) {
	e := newEnv(t)
	var h obj
	if code := e.do("GET", "/api/v1/health", nil, &h); code != 200 || h["status"] != "ok" || h["version"] != "test" {
		t.Fatalf("health: %d %v", code, h)
	}
	res, _ := http.Get(e.srv.URL + "/api/openapi.yaml")
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 || !strings.HasPrefix(string(b), "openapi: 3.0.3") {
		t.Fatalf("spec: %d %q", res.StatusCode, b)
	}
	res, _ = http.Get(e.srv.URL + "/api/docs")
	b, _ = io.ReadAll(res.Body)
	if res.StatusCode != 200 || !strings.Contains(string(b), "/api/openapi.yaml") {
		t.Fatalf("docs page should link the spec: %d", res.StatusCode)
	}
}

func TestGuardRejectsForeignHostsAndOrigins(t *testing.T) {
	e := newEnv(t)
	get := func(mut func(*http.Request)) int {
		req, _ := http.NewRequest("GET", e.srv.URL+"/api/v1/health", nil)
		mut(req)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if code := get(func(r *http.Request) { r.Host = "evil.example.com" }); code != 403 {
		t.Fatalf("a foreign Host header (DNS rebinding) must be refused, got %d", code)
	}
	if code := get(func(r *http.Request) { r.Header.Set("Origin", "http://evil.example.com") }); code != 403 {
		t.Fatalf("a foreign Origin must be refused, got %d", code)
	}
	if code := get(func(r *http.Request) { r.Header.Set("Origin", e.srv.URL) }); code != 200 {
		t.Fatalf("the UI's own origin must be accepted, got %d", code)
	}
	if code := get(func(r *http.Request) { r.Host = "localhost:7717" }); code != 200 {
		t.Fatalf("localhost must be accepted, got %d", code)
	}

	// A DNS-rebinding page looks same-origin to the browser; it is still not the human.
	req, _ := http.NewRequest("POST", e.srv.URL+"/api/v1/projects/ensure", strings.NewReader(`{"location":"x@y:/z"}`))
	req.Host = "rebound.example.com:7717"
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 403 {
		t.Fatalf("a rebound POST must be refused: %v %v", res, err)
	}

	// Refused requests are audited like every other request: a page trying to drive the
	// server is exactly what the log is read for.
	for _, refused := range []struct{ method, path, code, says string }{
		{"GET", "/api/v1/health", "forbidden_host", "evil.example.com"},
		{"GET", "/api/v1/health", "forbidden_origin", "http://evil.example.com"},
		{"POST", "/api/v1/projects/ensure", "forbidden_host", "rebound.example.com"},
	} {
		recs := e.auditRecords(func(rec obj) bool {
			res, _ := rec["response"].(obj)
			errBody, _ := res["error"].(obj)
			msg, _ := errBody["message"].(string)
			return rec["kind"] == "http" && rec["method"] == refused.method && rec["path"] == refused.path &&
				rec["status"] == float64(403) && errBody["code"] == refused.code && strings.Contains(msg, refused.says)
		})
		for _, rec := range recs {
			if rec["status"] == float64(403) && rec["actor"] == "human" {
				t.Fatalf("a refused request was written down as the human: %v", rec)
			}
		}
	}
}

func TestAgentAndHumanFlowOverREST(t *testing.T) {
	e := newEnv(t)
	agent := session("claude:s1")

	var ens obj
	if code := e.do("POST", "/api/v1/projects/ensure", obj{"location": "root@/opt/shop", "name": "Shop"}, &ens, agent); code != 200 || ens["created"] != true {
		t.Fatalf("ensure: %d %v", code, ens)
	}
	handle := ens["project"].(obj)["handle"].(string)

	var bad obj
	if code := e.do("POST", "/api/v1/projects/"+handle+"/plans", obj{"title": "Plan", "items": []obj{{"ref": "M1", "title": "M1"}}}, &bad, agent); code != 400 ||
		bad["error"].(obj)["code"] != "bad_request" || !strings.Contains(bad["error"].(obj)["message"].(string), "human title") {
		t.Fatalf("a bare-code title must be a 400 with an explanation: %d %v", code, bad)
	}
	var plan obj
	code := e.do("POST", "/api/v1/projects/"+handle+"/plans", obj{"title": "Stripe migration", "document": "# Plan\n\nDo it.",
		"items": []obj{{"ref": "M1", "title": "Schema changes"}, {"ref": "M2", "title": "Refund flow"}}}, &plan, agent)
	if code != 201 || plan["code"] != "PL1" || plan["doc_version"] != float64(1) {
		t.Fatalf("create plan: %d %v", code, plan)
	}
	var item obj
	if code := e.do("POST", "/api/v1/projects/"+handle+"/progress", obj{"item": "M1", "status": "in_progress", "note": "started"}, &item, agent); code != 200 || item["status"] != "in_progress" {
		t.Fatalf("progress: %d %v", code, item)
	}
	var doc obj
	if code := e.do("GET", "/api/v1/plans/"+plan["id"].(string)+"/document", nil, &doc); code != 200 || !strings.Contains(doc["document"].(string), "Do it.") {
		t.Fatalf("document: %d %v", code, doc)
	}
	var brief obj
	if code := e.do("GET", "/api/v1/projects/"+handle+"/brief", nil, &brief); code != 200 || !strings.Contains(brief["text"].(string), "Schema changes (M1)") {
		t.Fatalf("brief: %d %v", code, brief)
	}

	var dec obj
	code = e.do("POST", "/api/v1/projects/"+handle+"/decisions", obj{"question": "Keep v1 webhooks?", "item": "M2",
		"options": []obj{{"key": "keep", "label": "Keep"}, {"key": "drop", "label": "Drop"}}}, &dec, agent)
	if code != 201 || dec["code"] != "D1" {
		t.Fatalf("ask: %d %v", code, dec)
	}
	answerPath := "/api/v1/decisions/" + dec["id"].(string) + "/answer"

	// Only the human may answer: an agent-style request is refused.
	var denied obj
	if code := e.do("POST", answerPath, obj{"option": "drop"}, &denied, agent); code != 403 || denied["error"].(obj)["code"] != "forbidden" {
		t.Fatalf("agents must not answer decisions: %d %v", code, denied)
	}
	var ans obj
	if code := e.do("POST", answerPath, obj{"option": "drop", "text": "no v1 customers"}, &ans, asHuman); code != 200 || ans["status"] != "answered" {
		t.Fatalf("human answer: %d %v", code, ans)
	}
	if code := e.do("POST", answerPath, obj{"option": "keep"}, nil, asHuman); code != 409 {
		t.Fatalf("second answer should conflict, got %d", code)
	}

	var inbox obj
	if code := e.do("GET", "/api/v1/projects/"+handle+"/inbox", nil, &inbox, agent); code != 200 || len(inbox["messages"].([]any)) != 1 ||
		!strings.Contains(inbox["text"].(string), "no v1 customers") {
		t.Fatalf("inbox: %d %v", code, inbox)
	}
	id := inbox["messages"].([]any)[0].(obj)["id"].(string)
	var left obj
	if code := e.do("POST", "/api/v1/projects/"+handle+"/inbox/ack", obj{"ids": []string{id}}, &left, agent); code != 200 || len(left["messages"].([]any)) != 0 {
		t.Fatalf("ack: %d %v", code, left)
	}

	// The note endpoint is human-only too, and the admin token also counts as the human.
	if code := e.do("POST", "/api/v1/projects/"+handle+"/notes", obj{"body": "hello"}, nil, agent); code != 403 {
		t.Fatalf("agents must not write human notes, got %d", code)
	}
	withToken := func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+e.token) }
	var note obj
	if code := e.do("POST", "/api/v1/projects/"+handle+"/notes", obj{"body": "Also update the changelog"}, &note, withToken); code != 201 || note["kind"] != "note" {
		t.Fatalf("note with admin token: %d %v", code, note)
	}

	var ov obj
	if code := e.do("GET", "/api/v1/overview", nil, &ov); code != 200 || len(ov["projects"].([]any)) != 1 {
		t.Fatalf("overview: %d %v", code, ov)
	}
	var res obj
	if code := e.do("GET", "/api/v1/resolve?q="+handle+"%2FM2", nil, &res); code != 200 || len(res["matches"].([]any)) != 1 {
		t.Fatalf("resolve: %d %v", code, res)
	}
	var missing obj
	if code := e.do("GET", "/api/v1/projects/0xfff", nil, &missing); code != 404 || missing["error"].(obj)["code"] != "not_found" {
		t.Fatalf("unknown project: %d %v", code, missing)
	}
	if code := e.do("GET", "/api/v1/nope", nil, &missing); code != 404 {
		t.Fatalf("unknown api path must be a JSON 404, got %d", code)
	}
	if code := e.do("DELETE", "/api/v1/projects/"+handle, nil, nil, agent); code != 403 {
		t.Fatalf("agents must not delete projects, got %d", code)
	}
	if code := e.do("DELETE", "/api/v1/projects/"+handle, nil, nil, asHuman); code != 204 {
		t.Fatalf("human delete: %d", code)
	}
}

func TestHookEndpointAnswersInHookFormat(t *testing.T) {
	e := newEnv(t)
	e.do("POST", "/api/v1/projects/ensure", obj{"location": "root@/opt/shop"}, nil)
	var res obj
	code := e.do("POST", "/api/v1/hooks/claude", obj{
		"native": obj{"hook_event_name": "SessionStart", "session_id": "abc", "cwd": "/opt/shop", "source": "startup"},
		"ctx":    obj{"cwd": "/opt/shop", "root": "/opt/shop", "user": "root"},
	}, &res)
	if code != 200 || res["exit_code"] != float64(0) || !strings.Contains(res["stdout"].(string), "additionalContext") {
		t.Fatalf("hook: %d %v", code, res)
	}
	if code := e.do("POST", "/api/v1/hooks/other", obj{"native": obj{}, "ctx": obj{"cwd": "/"}}, nil); code != 400 {
		t.Fatalf("unknown agent kind should be a 400, got %d", code)
	}
}

func TestInboxLongPollOverHTTP(t *testing.T) {
	e := newEnv(t)
	var ens obj
	e.do("POST", "/api/v1/projects/ensure", obj{"location": "/opt/shop"}, &ens)
	handle := ens["project"].(obj)["handle"].(string)
	done := make(chan obj, 1)
	go func() {
		var inbox obj
		e.do("GET", "/api/v1/projects/"+handle+"/inbox?wait=5&via=wait", nil, &inbox, session("claude:s1"))
		done <- inbox
	}()
	deadline := time.Now().Add(3 * time.Second)
	for !e.svc.Listening("claude:s1") && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	e.do("POST", "/api/v1/projects/"+handle+"/notes", obj{"body": "wake up"}, nil, asHuman)
	select {
	case inbox := <-done:
		if !strings.Contains(inbox["text"].(string), "wake up") {
			t.Fatalf("long poll returned %v", inbox)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("long poll did not return")
	}
}

// readEvent reads one server-sent event from the stream.
func readEvent(t *testing.T, r *bufio.Reader) (id, name, data string) {
	t.Helper()
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("stream ended: %v", err)
		}
		line = strings.TrimRight(line, "\n")
		switch {
		case strings.HasPrefix(line, "id: "):
			id = line[4:]
		case strings.HasPrefix(line, "event: "):
			name = line[7:]
		case strings.HasPrefix(line, "data: "):
			data = line[6:]
		case line == "" && data != "":
			return
		}
	}
}

func TestEventStreamIsLiveAndReplays(t *testing.T) {
	e := newEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", e.srv.URL+"/api/v1/events/stream", nil)
	asHuman(req)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if ct := res.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("content type %q", ct)
	}
	stream := bufio.NewReader(res.Body)
	time.Sleep(50 * time.Millisecond)
	e.do("POST", "/api/v1/projects/ensure", obj{"location": "/opt/shop"}, nil)
	id, name, data := readEvent(t, stream)
	var ev obj
	json.Unmarshal([]byte(data), &ev)
	if id != "1" || name != "aipm" || ev["type"] != "project.created" || ev["summary"] == "" {
		t.Fatalf("live event: id=%s name=%s data=%s", id, name, data)
	}
	e.do("POST", "/api/v1/projects/ensure", obj{"location": "/opt/other"}, nil)

	// A reconnecting client replays what it missed.
	req2, _ := http.NewRequestWithContext(ctx, "GET", e.srv.URL+"/api/v1/events/stream", nil)
	asHuman(req2)
	req2.Header.Set("Last-Event-ID", "1")
	res2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	defer res2.Body.Close()
	id, _, data = readEvent(t, bufio.NewReader(res2.Body))
	if id != "2" || !strings.Contains(data, "/opt/other") {
		t.Fatalf("replayed event: id=%s data=%s", id, data)
	}
}

func TestServesTheEmbeddedUIWithSPAFallback(t *testing.T) {
	e := newEnv(t)
	fetch := func(path string) (int, string, string) {
		res, err := http.Get(e.srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b), res.Header.Get("Content-Type")
	}
	for _, path := range []string{"/", "/p/0x995", "/p/0x995/decisions?d=D4", "/board", "/vault.html"} {
		if code, body, ct := fetch(path); code != 200 || !strings.Contains(body, "AIPM UI") || !strings.HasPrefix(ct, "text/html") {
			t.Fatalf("%s should serve the app shell: %d %q %s", path, code, body, ct)
		}
	}
	if code, body, ct := fetch("/assets/app.js"); code != 200 || !strings.Contains(body, "aipm") || !strings.Contains(ct, "javascript") {
		t.Fatalf("asset: %d %q %s", code, body, ct)
	}
	if code, _, _ := fetch("/assets/missing.js"); code != 404 {
		t.Fatalf("a missing asset must be a 404, not the app shell: %d", code)
	}
}

// Every page says which build of the web UI it belongs to and the server says which one it has,
// so a tab that stays open while the server is updated can tell. The version does not do: it is
// the same for many builds.
func TestPagesAndServerNameTheBuildOfTheUI(t *testing.T) {
	build := func(ui fs.FS) (string, *testEnv) {
		t.Helper()
		e := newEnvWith(t, func(o *Options) { o.UI = ui })
		var h obj
		if code := e.do("GET", "/api/v1/health", nil, &h); code != 200 {
			t.Fatalf("health: %d", code)
		}
		s, _ := h["ui_build"].(string)
		return s, e
	}
	files := func(index, theme string) fstest.MapFS {
		return fstest.MapFS{"index.html": {Data: []byte(index)}, "theme.js": {Data: []byte(theme)}}
	}
	const index = "<!doctype html><html><head><title>AIPM</title></head><body>AIPM UI</body></html>"

	one, e := build(files(index, "a"))
	if !regexp.MustCompile(`^[0-9a-f]{12}$`).MatchString(one) {
		t.Fatalf("ui_build: %q", one)
	}
	for _, path := range []string{"/", "/p/0x995", "/index.html"} {
		res, err := http.Get(e.srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if want := `<meta name="aipm-ui" content="` + one + `"></head>`; res.StatusCode != 200 || strings.Count(string(body), want) != 1 {
			t.Errorf("%s does not carry its build: %d %s", path, res.StatusCode, body)
		}
		// A page kept by the browser would still be the old one after a reload.
		if got := res.Header.Get("Cache-Control"); got != "no-cache" {
			t.Errorf("%s: Cache-Control %q", path, got)
		}
	}

	if again, _ := build(files(index, "a")); again != one {
		t.Errorf("the same files are another build: %s, %s", one, again)
	}
	if other, _ := build(files(index, "b")); other == one {
		t.Error("a changed file is the same build")
	}
	if none, _ := build(nil); none != "" {
		t.Errorf("a binary without the UI names a build: %q", none)
	}
}

func TestAuditLogRecordsRequestsEventsAndHumanAnswers(t *testing.T) {
	e := newEnv(t)
	var ens, dec obj
	e.do("POST", "/api/v1/projects/ensure", obj{"location": "/opt/shop"}, &ens, session("claude:s1"))
	handle := ens["project"].(obj)["handle"].(string)
	e.do("POST", "/api/v1/projects/"+handle+"/decisions", obj{"question": "Ship on Friday?"}, &dec, session("claude:s1"))
	e.do("POST", "/api/v1/decisions/"+dec["id"].(string)+"/answer", obj{"text": "yes, ship it"}, nil, asHuman)
	e.do("GET", "/api/v1/projects/0xfff", nil, nil)

	var records []obj
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		records = nil
		files, _ := filepath.Glob(filepath.Join(e.logs, "audit-*.jsonl"))
		if len(files) != 1 || !strings.Contains(filepath.Base(files[0]), time.Now().Format("20060102")) {
			time.Sleep(20 * time.Millisecond)
			continue
		}
		raw, _ := os.ReadFile(files[0])
		for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
			var r obj
			if json.Unmarshal([]byte(line), &r) == nil {
				records = append(records, r)
			}
		}
		if has(records, func(r obj) bool { return r["kind"] == "event" && r["type"] == "decision.answered" }) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	want := map[string]func(obj) bool{
		"agent request with session and body": func(r obj) bool {
			return r["kind"] == "http" && r["method"] == "POST" && strings.HasSuffix(r["path"].(string), "/decisions") &&
				r["actor"] == "claude:s1" && r["status"] == float64(201) && r["request"].(obj)["question"] == "Ship on Friday?"
		},
		"the human's answer": func(r obj) bool {
			return r["kind"] == "http" && r["actor"] == "human" && strings.HasSuffix(r["path"].(string), "/answer") &&
				r["request"].(obj)["text"] == "yes, ship it" && r["response"] != nil
		},
		"domain event": func(r obj) bool { return r["kind"] == "event" && r["type"] == "decision.answered" },
		"failed request with its error": func(r obj) bool {
			return r["kind"] == "http" && r["status"] == float64(404) && r["response"] != nil
		},
	}
	for name, match := range want {
		if !has(records, match) {
			t.Errorf("audit log is missing: %s\n%v", name, records)
		}
	}
}

func has(records []obj, match func(obj) bool) (found bool) {
	for _, r := range records {
		func() {
			defer func() { _ = recover() }() // tolerate records of another shape
			if match(r) {
				found = true
			}
		}()
	}
	return found
}

func TestThemesAndStacksOverREST(t *testing.T) {
	e := newEnv(t)
	agent := session("claude:s1")

	var settings obj
	if code := e.do("GET", "/api/v1/settings", nil, &settings); code != 200 || settings["theme"] != "sunny" || len(settings["themes"].([]any)) < 5 {
		t.Fatalf("settings: %d %v", code, settings)
	}
	// How the human's board looks is the human's to change.
	if code := e.do("PATCH", "/api/v1/settings", obj{"theme": "ocean"}, nil, agent); code != 403 {
		t.Fatalf("agents must not change the theme, got %d", code)
	}
	if code := e.do("PATCH", "/api/v1/settings", obj{"theme": "ocean"}, &settings, asHuman); code != 200 || settings["theme"] != "ocean" {
		t.Fatalf("human sets the theme: %d %v", code, settings)
	}
	if code := e.do("PATCH", "/api/v1/settings", obj{"theme": "neon"}, nil, asHuman); code != 400 {
		t.Fatalf("an unknown theme is a 400, got %d", code)
	}

	// An agent tags the project with its dominant stacks when it registers it.
	var ens obj
	if code := e.do("POST", "/api/v1/projects/ensure", obj{"location": "/opt/shop", "stacks": []string{"Go", "react"}}, &ens, agent); code != 200 {
		t.Fatalf("ensure with stacks: %d %v", code, ens)
	}
	project := ens["project"].(obj)
	handle := project["handle"].(string)
	if stacks := project["stacks"].([]any); len(stacks) != 2 || stacks[0] != "go" || stacks[1] != "react" {
		t.Fatalf("stacks: %v", project["stacks"])
	}
	var refused obj
	code := e.do("POST", "/api/v1/projects/ensure", obj{"location": "/opt/shop", "stacks": []string{"go", "react", "shell", "docker", "make"}}, &refused, agent)
	if code != 400 || !strings.Contains(refused["error"].(obj)["message"].(string), "dominant") {
		t.Fatalf("too many stacks should be a 400 that explains itself: %d %v", code, refused)
	}

	var patched obj
	if code := e.do("PATCH", "/api/v1/projects/"+handle, obj{"theme": "berry"}, &patched, asHuman); code != 200 || patched["theme"] != "berry" {
		t.Fatalf("project theme: %d %v", code, patched)
	}
	var ov obj
	e.do("GET", "/api/v1/overview", nil, &ov)
	if got := ov["projects"].([]any)[0].(obj); got["theme"] != "berry" || len(got["stacks"].([]any)) != 2 {
		t.Fatalf("the overview should carry theme and stacks: %v", got)
	}
}

func TestTheRoundOfTodosOverREST(t *testing.T) {
	e := newEnv(t)
	var ens, td, r obj
	e.do("POST", "/api/v1/projects/ensure", obj{"location": "/opt/shop"}, &ens, session("claude:s1"))
	handle := ens["project"].(obj)["handle"].(string)
	e.do("POST", "/api/v1/projects/"+handle+"/todos", obj{"title": "Renew the domain", "owner": "human", "why": "only you can do this, and the launch of the shop waits on it."}, &td, session("claude:s1"))
	id := td["id"].(string)

	for _, path := range []string{"/api/v1/rounds/todos", "/api/v1/rounds/todos?project=" + handle} {
		if code := e.do("GET", path, nil, &r); code != 200 || len(r["stops"].([]any)) != 1 || r["todos"] != float64(1) {
			t.Fatalf("%s: %d %v", path, code, r)
		}
	}
	stop := r["stops"].([]any)[0].(obj)
	if stop["kind"] != "todo" || stop["title"] != "Renew the domain" || stop["todos"].([]any)[0].(obj)["id"] != id {
		t.Fatalf("stop: %v", stop)
	}
	if code := e.do("GET", "/api/v1/rounds/todos?project=0xfff", nil, nil); code != 404 {
		t.Fatalf("a project that is not there: %d", code)
	}
	// Putting a todo off is the human's call.
	if code := e.do("PATCH", "/api/v1/todos/"+id, obj{"later_days": 7}, nil, session("claude:s1")); code != 403 {
		t.Fatalf("an agent putting a todo off: %d", code)
	}
	if code := e.do("PATCH", "/api/v1/todos/"+id, obj{"later_days": 7}, &td, asHuman); code != 200 || td["later_until"] == nil || td["state"] != "open" {
		t.Fatalf("put off: %d %v", code, td)
	}
	if code := e.do("GET", "/api/v1/rounds/todos", nil, &r); code != 200 || len(r["stops"].([]any)) != 0 || r["snoozed"] != float64(1) {
		t.Fatalf("after putting it off: %d %v", code, r)
	}
}

func TestReviewOverREST(t *testing.T) {
	e := newEnv(t)
	var ens, item obj
	e.do("POST", "/api/v1/projects/ensure", obj{"location": "/opt/shop"}, &ens, session("claude:s1"))
	handle := ens["project"].(obj)["handle"].(string)
	e.do("POST", "/api/v1/projects/"+handle+"/plans", obj{"title": "Shop", "items": []obj{{"ref": "M1", "title": "Checkout page"}}}, nil, session("claude:s1"))
	if code := e.do("POST", "/api/v1/projects/"+handle+"/progress", obj{"item": "M1", "status": "review"}, &item, session("claude:s1")); code != 200 {
		t.Fatalf("report: %d %v", code, item)
	}
	path := "/api/v1/items/" + item["id"].(string) + "/review"
	// An agent does not accept its own work.
	if code := e.do("POST", path, obj{"accept": true}, nil, session("claude:s1")); code != 403 {
		t.Fatalf("an agent accepting: %d", code)
	}
	if code := e.do("POST", path, obj{"accept": false}, nil, asHuman); code != 400 {
		t.Fatalf("sent back without a word: %d", code)
	}
	if code := e.do("POST", path, obj{"accept": false, "note": "The total is wrong"}, &item, asHuman); code != 200 || item["status"] != "todo" || item["sent_back"] != "The total is wrong" {
		t.Fatalf("sent back: %d %v", code, item)
	}
	if code := e.do("POST", path, obj{"accept": true}, nil, asHuman); code != 409 {
		t.Fatalf("not in review any more: %d", code)
	}
	if code := e.do("POST", "/api/v1/items/itm_none/review", obj{"accept": true}, nil, asHuman); code != 404 {
		t.Fatalf("no such item: %d", code)
	}
}

func TestUnheededOverREST(t *testing.T) {
	e := newEnv(t)
	var ens, note, m obj
	e.do("POST", "/api/v1/projects/ensure", obj{"location": "/opt/shop"}, &ens, session("claude:s1"))
	handle := ens["project"].(obj)["handle"].(string)
	if code := e.do("POST", "/api/v1/projects/"+handle+"/notes", obj{"body": "Mind the backups"}, &note, asHuman); code/100 != 2 {
		t.Fatalf("note: %d %v", code, note)
	}
	var list []any
	if code := e.do("GET", "/api/v1/unheeded", nil, &list); code != 200 || list == nil || len(list) != 0 {
		t.Fatalf("nothing is unheeded yet, and that is an empty list: %d %v", code, list)
	}
	path := "/api/v1/messages/" + note["id"].(string) + "/unheeded"
	if code := e.do("POST", path, obj{"action": "send_again"}, nil, asHuman); code != 409 {
		t.Fatalf("it is still on its way: %d", code)
	}
	e.do("GET", "/api/v1/projects/"+handle+"/inbox", nil, nil, session("claude:s1"))
	if code := e.do("POST", path, obj{"action": "send_again"}, nil, session("claude:s1")); code != 403 {
		t.Fatalf("an agent does not speak for the human: %d", code)
	}
	if code := e.do("POST", path, obj{"action": "send_again"}, &m, asHuman); code != 200 || m["status"] != "queued" {
		t.Fatalf("again: %d %v", code, m)
	}
}

func TestNeedsOverREST(t *testing.T) {
	e := newEnv(t)
	var n, ens obj
	if code := e.do("GET", "/api/v1/needs", nil, &n); code != 200 || n["total"] != float64(0) || n["projects"] == nil {
		t.Fatalf("nothing needs you, and that is an empty list: %d %v", code, n)
	}
	e.do("POST", "/api/v1/projects/ensure", obj{"location": "/opt/shop"}, &ens, session("claude:s1"))
	handle := ens["project"].(obj)["handle"].(string)
	e.do("POST", "/api/v1/projects/"+handle+"/decisions", obj{"question": "Ship on Friday?"}, nil, session("claude:s1"))
	e.do("GET", "/api/v1/needs", nil, &n)
	if list := n["projects"].([]any); n["total"] != float64(1) || len(list) != 1 || list[0].(obj)["handle"] != handle || list[0].(obj)["count"] != float64(1) {
		t.Fatalf("one question: %v", n)
	}
}

func TestCatchupAndRoundsOverREST(t *testing.T) {
	e := newEnv(t)
	var ens, dec, c, r obj
	e.do("POST", "/api/v1/projects/ensure", obj{"location": "/opt/shop"}, &ens, session("claude:s1"))
	handle := ens["project"].(obj)["handle"].(string)
	e.do("POST", "/api/v1/projects/"+handle+"/decisions", obj{"question": "Ship on Friday?"}, &dec, session("claude:s1"))
	id := dec["id"].(string)

	if code := e.do("GET", "/api/v1/catchup", nil, &c); code != 200 || len(c["projects"].([]any)) != 1 || c["since"] != nil {
		t.Fatalf("catch-up: %d %v", code, c)
	}
	first := c["projects"].([]any)[0].(obj)
	if first["handle"] != handle || first["questions_asked"] != float64(1) || first["questions_open"] != float64(1) {
		t.Fatalf("catch-up project: %v", first)
	}
	var n obj
	if code := e.do("GET", "/api/v1/projects/"+handle+"/news", nil, &n); code != 200 || len(n["questions"].([]any)) != 1 || n["seq"] != c["seq"] {
		t.Fatalf("news: %d %v", code, n)
	}
	if code := e.do("GET", "/api/v1/projects/0xfff/news", nil, nil); code != 404 {
		t.Fatalf("news of no project: %d", code)
	}
	// With one project alone, by the human alone.
	if code := e.do("POST", "/api/v1/catchup/mark", obj{"seq": n["seq"], "project": handle}, nil, session("claude:s1")); code != 403 {
		t.Fatalf("an agent marking a project as seen: %d", code)
	}
	if code := e.do("POST", "/api/v1/catchup/mark", obj{"project": "0xfff"}, nil, asHuman); code != 404 {
		t.Fatalf("no project: %d", code)
	}
	if code := e.do("POST", "/api/v1/catchup/mark", obj{"seq": float64(1), "project": handle}, &c, asHuman); code != 200 || len(c["projects"].([]any)) != 1 || c["since"] != nil {
		t.Fatalf("mark up to the first event of one project: %d %v", code, c)
	}
	// Only the human can say they are caught up.
	if code := e.do("POST", "/api/v1/catchup/mark", obj{"seq": c["seq"]}, nil, session("claude:s1")); code != 403 {
		t.Fatalf("an agent marking the human as caught up: %d", code)
	}
	if code := e.do("POST", "/api/v1/catchup/mark", obj{"seq": c["seq"]}, &c, asHuman); code != 200 || len(c["projects"].([]any)) != 0 || c["since"] == nil {
		t.Fatalf("mark: %d %v", code, c)
	}
	if code := e.do("POST", "/api/v1/catchup/mark", nil, &c, asHuman); code != 200 || c["quiet"] != float64(1) {
		t.Fatalf("mark without a body: %d %v", code, c)
	}

	if code := e.do("GET", "/api/v1/rounds", nil, &r); code != 200 || len(r["stops"].([]any)) != 1 || r["snoozed"] != float64(0) {
		t.Fatalf("rounds: %d %v", code, r)
	}
	stop := r["stops"].([]any)[0].(obj)
	if stop["kind"] != "question" || stop["title"] != "Ship on Friday?" || stop["decision"].(obj)["id"] != id || stop["project_handle"] != handle {
		t.Fatalf("stop: %v", stop)
	}
	// Snoozing is the human's call too.
	if code := e.do("POST", "/api/v1/decisions/"+id+"/snooze", obj{"minutes": 30}, nil, session("claude:s1")); code != 403 {
		t.Fatalf("an agent snoozing a question: %d", code)
	}
	if code := e.do("POST", "/api/v1/decisions/"+id+"/snooze", obj{"minutes": 30}, &dec, asHuman); code != 200 || dec["snoozed_until"] == nil || dec["status"] != "open" {
		t.Fatalf("snooze: %d %v", code, dec)
	}
	if code := e.do("GET", "/api/v1/rounds", nil, &r); code != 200 || len(r["stops"].([]any)) != 0 || r["snoozed"] != float64(1) {
		t.Fatalf("rounds after snoozing: %d %v", code, r)
	}
	// Without a body the snooze is one hour; too long is refused; zero ends it.
	if code := e.do("POST", "/api/v1/decisions/"+id+"/snooze", nil, &dec, asHuman); code != 200 || dec["snoozed_until"] == nil {
		t.Fatalf("default snooze: %d %v", code, dec)
	}
	if code := e.do("POST", "/api/v1/decisions/"+id+"/snooze", obj{"minutes": 999999}, nil, asHuman); code != 400 {
		t.Fatalf("an endless snooze: %d", code)
	}
	dec = obj{}
	if code := e.do("POST", "/api/v1/decisions/"+id+"/snooze", obj{"minutes": 0}, &dec, asHuman); code != 200 || dec["snoozed_until"] != nil {
		t.Fatalf("ending a snooze: %d %v", code, dec)
	}
	if code := e.do("POST", "/api/v1/decisions/dec_nope/snooze", nil, nil, asHuman); code != 404 {
		t.Fatalf("snoozing an unknown question: %d", code)
	}
}

func TestUpNextOverREST(t *testing.T) {
	e := newEnv(t)
	var ens, q obj
	e.do("POST", "/api/v1/projects/ensure", obj{"location": "root@build1:/opt/shop"}, &ens, session("claude:s1"))
	handle := ens["project"].(obj)["handle"].(string)
	base := "/api/v1/projects/" + handle + "/queue"

	// Only the human lines things up; an agent can look but not write.
	for _, c := range []struct {
		method, path string
		body         any
	}{{"POST", base, obj{"body": "do more"}}, {"PATCH", base, obj{"paused": true}}, {"PATCH", "/api/v1/queue/que_x", obj{"position": 1}}, {"DELETE", "/api/v1/queue/que_x", nil}} {
		if code := e.do(c.method, c.path, c.body, nil, session("claude:s1")); code != 403 {
			t.Errorf("%s %s as an agent: %d, want 403", c.method, c.path, code)
		}
	}
	if code := e.do("POST", base, obj{"body": "Write the tests"}, &q, asHuman); code != 201 || len(q["entries"].([]any)) != 1 {
		t.Fatalf("add: %d %v", code, q)
	}
	e.do("POST", base, obj{"body": "Update the docs"}, &q, asHuman)
	second := q["entries"].([]any)[1].(obj)["id"].(string)
	if code := e.do("GET", base, nil, &q, session("claude:s1")); code != 200 || len(q["entries"].([]any)) != 2 || q["paused"] != false {
		t.Fatalf("get: %d %v", code, q)
	}
	if code := e.do("PATCH", "/api/v1/queue/"+second, obj{"position": 1, "body": "Docs first"}, &q, asHuman); code != 200 ||
		q["entries"].([]any)[0].(obj)["body"] != "Docs first" {
		t.Fatalf("move and reword: %d %v", code, q)
	}
	if code := e.do("PATCH", base, obj{"paused": true}, &q, asHuman); code != 200 || q["paused"] != true || q["holding"] == nil {
		t.Fatalf("pause: %d %v", code, q)
	}
	if code := e.do("DELETE", "/api/v1/queue/"+second, nil, &q, asHuman); code != 200 || len(q["entries"].([]any)) != 1 {
		t.Fatalf("remove: %d %v", code, q)
	}
	if code := e.do("POST", base, obj{"body": "  "}, nil, asHuman); code != 400 {
		t.Fatalf("an empty instruction: %d", code)
	}
	if code := e.do("DELETE", "/api/v1/queue/"+second, nil, nil, asHuman); code != 404 {
		t.Fatalf("removing twice: %d", code)
	}
	var detail obj
	e.do("GET", "/api/v1/projects/"+handle, nil, &detail)
	if detail["project"].(obj)["up_next"] != float64(1) || len(detail["queue"].(obj)["entries"].([]any)) != 1 {
		t.Fatalf("the project detail does not carry the list: %v %v", detail["project"].(obj)["up_next"], detail["queue"])
	}

	// The hook endpoint hands the next instruction over when the agent's turn ends.
	e.do("PATCH", base, obj{"paused": false}, nil, asHuman)
	hook := func(event string) obj {
		var res obj
		e.do("POST", "/api/v1/hooks/claude", obj{
			"native": obj{"hook_event_name": event, "session_id": "s1", "cwd": "/opt/shop"},
			"ctx":    obj{"user": "root", "host": "build1", "cwd": "/opt/shop", "root": "/opt/shop"}}, &res)
		return res
	}
	hook("SessionStart")
	hook("UserPromptSubmit")
	if out := hook("Stop")["stdout"].(string); !strings.Contains(out, `"decision":"block"`) || !strings.Contains(out, "Write the tests") {
		t.Fatalf("the Stop hook did not hand over the next instruction: %q", out)
	}
}

func TestTodosOverREST(t *testing.T) {
	e := newEnv(t)
	agent := session("claude:s1")
	var ens, mine, theirs, weekly obj
	e.do("POST", "/api/v1/projects/ensure", obj{"location": "/opt/shop"}, &ens, agent)
	handle := ens["project"].(obj)["handle"].(string)
	base := "/api/v1/projects/" + handle + "/todos"

	if code := e.do("POST", base, obj{"title": "Rotate the API key"}, &mine, asHuman); code != 201 || mine["owner"] != "human" || mine["created_by"] != "human" || mine["code"] != "T1" {
		t.Fatalf("the human's todo: %d %v", code, mine)
	}
	if code := e.do("POST", base, obj{"title": "Write the tests", "metadata": obj{"file": "a_test.go"}}, &theirs, agent); code != 201 ||
		theirs["owner"] != "ai" || theirs["created_by"] != "claude:s1" || theirs["metadata"].(obj)["file"] != "a_test.go" {
		t.Fatalf("the agent's todo: %d %v", code, theirs)
	}
	if code := e.do("POST", base, obj{"title": "Update the dependencies", "recurrence": obj{"every": 1, "unit": "week"}}, &weekly, agent); code != 201 ||
		weekly["recurrence"].(obj)["unit"] != "week" || weekly["state"] != "open" {
		t.Fatalf("recurring todo: %d %v", code, weekly)
	}
	if code := e.do("POST", base, obj{"title": "  "}, nil, agent); code != 400 {
		t.Fatalf("a todo without a title: %d", code)
	}

	// An agent may tick off the human's todo, and take its own tick back; what the human
	// ticked off, and what the human wrote, stay theirs.
	mineURL, weeklyURL := "/api/v1/todos/"+mine["id"].(string), "/api/v1/todos/"+weekly["id"].(string)
	var out obj
	if code := e.do("PATCH", mineURL, obj{"done": true}, &out, agent); code != 200 || out["state"] != "done" || out["done_by"] != "claude:s1" {
		t.Fatalf("an agent ticking off the human's todo: %d %v", code, out)
	}
	if code := e.do("PATCH", mineURL, obj{"done": false}, &out, agent); code != 200 || out["state"] != "open" {
		t.Fatalf("an agent taking back its own tick: %d %v", code, out)
	}
	if code := e.do("DELETE", mineURL, nil, nil, agent); code != 403 {
		t.Fatalf("an agent deleting the human's todo: %d", code)
	}
	if code := e.do("PATCH", mineURL, obj{"done": true}, &out, asHuman); code != 200 || out["state"] != "done" || out["done_by"] != "human" {
		t.Fatalf("the human ticking off their todo: %d %v", code, out)
	}
	if code := e.do("PATCH", mineURL, obj{"done": false}, nil, agent); code != 403 {
		t.Fatalf("an agent reopening what the human ticked off: %d", code)
	}
	// A recurring todo rests after it is done.
	if code := e.do("PATCH", weeklyURL, obj{"done": true}, &out, agent); code != 200 || out["state"] != "resting" || out["done_count"] != float64(1) || out["due_at"] == nil {
		t.Fatalf("recurring todo done: %d %v", code, out)
	}

	var list []obj
	if code := e.do("GET", base+"?owner=ai&state=open", nil, &list); code != 200 || len(list) != 1 || list[0]["title"] != "Write the tests" {
		t.Fatalf("filtered list: %d %v", code, list)
	}
	if code := e.do("GET", base+"?state=nonsense", nil, nil); code != 400 {
		t.Fatalf("an unknown state: %d", code)
	}
	// Mirroring a list in one call.
	if code := e.do("PUT", base, obj{"todos": []obj{{"ref": "ci", "title": "Make CI faster"}, {"ref": "docs", "title": "Write the guide", "done": true}}}, &list, agent); code != 200 || len(list) != 5 {
		t.Fatalf("mirror: %d %d", code, len(list))
	}
	if code := e.do("DELETE", "/api/v1/todos/"+theirs["id"].(string), nil, nil, agent); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	var detail obj
	e.do("GET", "/api/v1/projects/"+handle, nil, &detail)
	if len(detail["todos"].([]any)) != 4 || detail["project"].(obj)["todos_open"] != float64(1) || detail["project"].(obj)["todos_human"] != float64(0) {
		t.Fatalf("project detail: %d todos, open %v, human %v", len(detail["todos"].([]any)), detail["project"].(obj)["todos_open"], detail["project"].(obj)["todos_human"])
	}
}

// The human answers a todo with more than a tick over REST, and the agent answers back on it.
// Whether words are the human's is what was authenticated, never a name the caller gives.
func TestTodoAnswersOverREST(t *testing.T) {
	e := newEnv(t)
	agent := session("claude:s1")
	var ens, td, out obj
	e.do("POST", "/api/v1/projects/ensure", obj{"location": "/opt/shop"}, &ens, agent)
	handle := ens["project"].(obj)["handle"].(string)
	e.do("POST", "/api/v1/projects/"+handle+"/todos", obj{"title": "Order a larger machine", "owner": "human", "why": "only you can do this, and the launch of the shop waits on it."}, &td, agent)
	if replies, ok := td["replies"].([]any); !ok || len(replies) != 0 || td["resolution"] != nil {
		t.Fatalf("a new todo has an empty exchange and no resolution: %v", td)
	}
	url := "/api/v1/todos/" + td["id"].(string)
	if code := e.do("PATCH", url, obj{"reply": "Which size?"}, &out, asHuman); code != 200 || out["state"] != "open" {
		t.Fatalf("the human's reply: %d %v", code, out)
	}
	if code := e.do("PATCH", url, obj{"reply": "The 64 GB one"}, nil, session("human")); code != 400 {
		t.Fatalf("an agent that names itself human is refused: %d", code)
	}
	if code := e.do("PATCH", url, obj{"reply": "The 64 GB one"}, &out, agent); code != 200 {
		t.Fatalf("an agent's reply: %d %v", code, out)
	}
	replies := out["replies"].([]any)
	first, second := replies[0].(obj), replies[1].(obj)
	if len(replies) != 2 || first["human"] != true || first["message_id"] == nil || second["human"] != false || second["by"] != "claude:s1" {
		t.Fatalf("the exchange: %v", replies)
	}
	var msgs []obj
	e.do("GET", "/api/v1/projects/"+handle+"/messages", nil, &msgs)
	if len(msgs) != 1 || msgs[0]["kind"] != "todo" || msgs[0]["body"] != "Which size?" {
		t.Fatalf("only the human's words go to the agents: %v", msgs)
	}
	if code := e.do("PATCH", url, obj{"not_needed": true, "reply": "We stay on the one we have"}, &out, asHuman); code != 200 ||
		out["state"] != "done" || out["resolution"] != "not_needed" {
		t.Fatalf("closed as not needed: %d %v", code, out)
	}
	if code := e.do("PATCH", url, obj{"reply": "   "}, nil, asHuman); code != 400 {
		t.Fatalf("a reply without words: %d", code)
	}
	if code := e.do("PATCH", url, obj{"done": false}, nil, agent); code != 403 {
		t.Fatalf("an agent reopening what the human closed: %d", code)
	}
}

// The human sends a question back, an agent revises it under its code, and an answer names its version.
func TestAQuestionIsRevisedOverREST(t *testing.T) {
	e := newEnv(t)
	agent := session("claude:s1")
	var ens, dec obj
	e.do("POST", "/api/v1/projects/ensure", obj{"location": "/opt/shop"}, &ens, agent)
	handle := ens["project"].(obj)["handle"].(string)
	if code := e.do("POST", "/api/v1/projects/"+handle+"/decisions", obj{"question": "Ship on Friday?", "options": []obj{{"key": "yes", "label": "Yes"}, {"key": "no", "label": "No"}}}, &dec, agent); code != 201 ||
		dec["version"] != float64(1) || dec["revision"] != nil || len(dec["earlier"].([]any)) != 0 {
		t.Fatalf("asked: %d %v", code, dec)
	}
	url := "/api/v1/decisions/" + dec["id"].(string)
	if code := e.do("POST", url+"/revision", obj{"text": "What is still open?"}, nil, agent); code != 403 {
		t.Fatalf("an agent asks for a revision of its own question in the human's name: %d", code)
	}
	if code := e.do("POST", url+"/revision", obj{"text": " "}, nil, asHuman); code != 400 {
		t.Fatalf("without words: %d", code)
	}
	var asked obj
	if code := e.do("POST", url+"/revision", obj{"text": "What is still open?"}, &asked, asHuman); code != 200 || asked["status"] != "open" ||
		asked["revision"].(obj)["text"] != "What is still open?" || asked["revision"].(obj)["answered_in"] != nil {
		t.Fatalf("a revision asked for: %d %v", code, asked)
	}
	var r obj
	if e.do("GET", "/api/v1/rounds", nil, &r); len(r["stops"].([]any)) != 0 {
		t.Fatalf("it waits on the agent, and the rounds have it: %v", r["stops"])
	}
	if code := e.do("POST", url+"/revise", obj{"question": "Ship on Friday, without the export?"}, nil, agent); code != 400 {
		t.Fatalf("a revision that does not say what changed: %d", code)
	}
	var revised obj
	if code := e.do("POST", url+"/revise", obj{"question": "Ship on Friday, without the export?", "what_changed": "Only the export is open; the question says so."}, &revised, agent); code != 200 ||
		revised["id"] != dec["id"] || revised["code"] != "D1" || revised["version"] != float64(2) || revised["what_changed"] != "Only the export is open; the question says so." ||
		revised["revision"].(obj)["answered_in"] != float64(2) || len(revised["earlier"].([]any)) != 1 || revised["earlier"].([]any)[0].(obj)["question"] != "Ship on Friday?" {
		t.Fatalf("revised: %d %v", code, revised)
	}
	if code := e.do("POST", url+"/answer", obj{"option": "yes", "version": 1}, nil, asHuman); code != 409 {
		t.Fatalf("an answer to the version before: %d", code)
	}
	var answered obj
	if code := e.do("POST", url+"/answer", obj{"option": "yes", "version": 2}, &answered, asHuman); code != 200 || answered["status"] != "answered" {
		t.Fatalf("answered: %d %v", code, answered)
	}
	if code := e.do("POST", url+"/revise", obj{"question": "Ship?", "what_changed": "shorter"}, nil, agent); code != 409 {
		t.Fatalf("an answered question revised: %d", code)
	}
}

// The human keeps a picture and sends it with an answer; the agents of the project read it, and nobody else.
func TestPicturesOverREST(t *testing.T) {
	e := newEnv(t)
	agent, stranger := session("claude:s1"), session("claude:s2")
	var ens, other, dec, pic obj
	e.do("POST", "/api/v1/projects/ensure", obj{"location": "/opt/shop"}, &ens, agent)
	e.do("POST", "/api/v1/projects/ensure", obj{"location": "/opt/blog"}, &other, stranger)
	handle := ens["project"].(obj)["handle"].(string)
	e.do("POST", "/api/v1/projects/"+handle+"/decisions", obj{"question": "Ship on Friday?", "options": []obj{{"key": "yes", "label": "Yes"}}}, &dec, agent)

	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89\x00\x00\x00\rIDATx\x9cc\xf8\xcf\xc0\xf0\x1f\x00\x05\x00\x01\xff\x89\x99=\x1d\x00\x00\x00\x00IEND\xaeB`\x82")
	raw := func(method, path string, body []byte, opts ...reqOpt) *http.Response {
		t.Helper()
		req, err := http.NewRequest(method, e.srv.URL+path, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/octet-stream")
		req.Header.Set("X-AIPM-Via", "cli")
		for _, o := range opts {
			o(req)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	if res := raw("POST", "/api/v1/projects/"+handle+"/pictures", png, agent); res.StatusCode != 403 {
		t.Fatalf("an agent keeps a picture as the human's: %d", res.StatusCode)
	}
	if res := raw("POST", "/api/v1/projects/"+handle+"/pictures", []byte("<svg xmlns='http://www.w3.org/2000/svg'/>"), asHuman); res.StatusCode != 400 {
		t.Fatalf("something that is no picture: %d", res.StatusCode)
	}
	res := raw("POST", "/api/v1/projects/"+handle+"/pictures", png, asHuman)
	if res.StatusCode != 201 {
		t.Fatalf("kept: %d", res.StatusCode)
	}
	if err := json.NewDecoder(res.Body).Decode(&pic); err != nil || pic["type"] != "image/png" || pic["width"] != float64(1) {
		t.Fatalf("what it is: %v %v", err, pic)
	}
	id := pic["id"].(string)

	var answered obj
	if code := e.do("POST", "/api/v1/decisions/"+dec["id"].(string)+"/answer", obj{"option": "yes", "pictures": []string{id}}, &answered, asHuman); code != 200 ||
		answered["answer_pictures"].([]any)[0].(obj)["id"] != id {
		t.Fatalf("sent with an answer: %d %v", code, answered)
	}
	var inbox obj
	if e.do("GET", "/api/v1/projects/"+handle+"/inbox", nil, &inbox, agent); !strings.Contains(inbox["text"].(string), id) {
		t.Fatalf("the agent's message names it: %v", inbox["text"])
	}

	got := raw("GET", "/api/v1/pictures/"+id, nil, agent)
	data, _ := io.ReadAll(got.Body)
	if got.StatusCode != 200 || !bytes.Equal(data, png) || got.Header.Get("Content-Type") != "image/png" || got.Header.Get("X-Content-Type-Options") != "nosniff" ||
		!strings.Contains(got.Header.Get("Content-Security-Policy"), "default-src 'none'") || !strings.Contains(got.Header.Get("Cache-Control"), "private") {
		t.Fatalf("an agent of the project reads it as it came, and a browser only shows it: %d %v", got.StatusCode, got.Header)
	}
	if res := raw("GET", "/api/v1/pictures/"+id, nil, stranger); res.StatusCode != 403 {
		t.Fatalf("an agent of another project reads it: %d", res.StatusCode)
	}
	if res := raw("GET", "/api/v1/pictures/"+id, nil, asHuman); res.StatusCode != 200 {
		t.Fatalf("the human reads it: %d", res.StatusCode)
	}
	if res := raw("GET", "/api/v1/pictures/pic_nothere", nil, asHuman); res.StatusCode != 404 {
		t.Fatalf("one that is not there: %d", res.StatusCode)
	}
	// The log has that a picture came, and none of it.
	var log strings.Builder
	files, _ := filepath.Glob(filepath.Join(e.logs, "audit-*.jsonl"))
	for _, f := range files {
		text, _ := os.ReadFile(f)
		log.Write(text)
	}
	if strings.Contains(log.String(), "IHDR") || !strings.Contains(log.String(), `"request":"a picture"`) {
		t.Errorf("the audit log holds the picture, or does not say that one came")
	}
}

// A tick is taken back over REST by who made it, once.
func TestATickIsTakenBackOverREST(t *testing.T) {
	e := newEnv(t)
	agent := session("claude:s1")
	var ens, td, out obj
	e.do("POST", "/api/v1/projects/ensure", obj{"location": "/opt/shop"}, &ens, agent)
	handle := ens["project"].(obj)["handle"].(string)
	e.do("POST", "/api/v1/projects/"+handle+"/todos", obj{"title": "Order a larger machine", "owner": "human", "why": "only you can do this, and the launch of the shop waits on it."}, &td, agent)
	if td["undo_until"] != nil {
		t.Fatalf("a new todo has nothing to take back: %v", td)
	}
	url := "/api/v1/todos/" + td["id"].(string)
	if code := e.do("POST", url+"/undo", nil, nil, asHuman); code != 409 {
		t.Fatalf("nothing was ticked: %d", code)
	}
	if code := e.do("PATCH", url, obj{"done": true}, &out, asHuman); code != 200 || out["state"] != "done" || out["undo_until"] == nil {
		t.Fatalf("ticked off, and it says until when that can be taken back: %d %v", code, out)
	}
	if code := e.do("POST", url+"/undo", nil, nil, agent); code != 403 {
		t.Fatalf("an agent takes back the human's tick: %d", code)
	}
	var back obj
	if code := e.do("POST", url+"/undo", nil, &back, asHuman); code != 200 || back["state"] != "open" || back["undo_until"] != nil || back["done_at"] != nil {
		t.Fatalf("taken back: %d %v", code, back)
	}
	if code := e.do("POST", url+"/undo", nil, nil, asHuman); code != 409 {
		t.Fatalf("taken back twice: %d", code)
	}
	if code := e.do("POST", "/api/v1/todos/tod_none/undo", nil, nil, asHuman); code != 404 {
		t.Fatalf("a todo that is not there: %d", code)
	}
}

// An agent's todo or question that is not in the format is a bad request with its own code and
// every point in the message; the human's is taken.
func TestTheFormatIsEnforcedOverREST(t *testing.T) {
	e := newEnv(t)
	agent := session("claude:s1")
	var ens obj
	e.do("POST", "/api/v1/projects/ensure", obj{"location": "/opt/shop"}, &ens, agent)
	handle := ens["project"].(obj)["handle"].(string)
	wall := strings.Repeat("the release waits for the numbers ", 60)
	refused := func(out obj, parts ...string) bool {
		problem, _ := out["error"].(obj)
		message, _ := problem["message"].(string)
		for _, part := range parts {
			if !strings.Contains(message, part) {
				return false
			}
		}
		return problem["code"] == "not_in_format"
	}

	var out obj
	if code := e.do("POST", "/api/v1/projects/"+handle+"/todos", obj{"title": "A1 A2 A3 A4 moved", "notes": wall}, &out, agent); code != 400 ||
		!refused(out, "the title names 4 codes", "the notes have 2,039 characters (at most 1,200)", "a paragraph of the notes has") {
		t.Fatalf("an agent's wall of text: %d %v", code, out)
	}
	var mine, td obj
	if code := e.do("POST", "/api/v1/projects/"+handle+"/todos", obj{"title": "A1 A2 A3 A4 moved", "notes": wall}, &mine, asHuman); code != 201 || mine["not_in_format"] != nil {
		t.Fatalf("the human writes as they like, and is not told about a format: %d %v", code, mine)
	}
	if code := e.do("POST", "/api/v1/projects/"+handle+"/todos", obj{"title": "Shorten the report", "notes": "Why: nobody reads 40 pages."}, &td, agent); code != 201 || td["not_in_format"] != nil {
		t.Fatalf("a todo that fits: %d %v", code, td)
	}
	out = obj{}
	if code := e.do("PATCH", "/api/v1/todos/"+td["id"].(string), obj{"notes": wall}, &out, agent); code != 400 || !refused(out, "a paragraph of the notes has") {
		t.Fatalf("changed into a wall: %d %v", code, out)
	}
	out = obj{}
	if code := e.do("PUT", "/api/v1/projects/"+handle+"/todos", obj{"todos": []obj{{"ref": "a", "title": "Make CI faster"}, {"ref": "b", "title": "Shorten it", "notes": wall}}}, &out, agent); code != 400 ||
		!refused(out, "1 todo of the list is not in the format for todos", `"Shorten it"`) {
		t.Fatalf("a list with a line that does not fit: %d %v", code, out)
	}
	out = obj{}
	if code := e.do("POST", "/api/v1/projects/"+handle+"/decisions", obj{"question": "Keep it?", "context": wall}, &out, agent); code != 400 ||
		!refused(out, "not in the format for questions", "the background has 2,040 characters (at most 2,000)") {
		t.Fatalf("a question with a wall behind it: %d %v", code, out)
	}
	var d obj
	if code := e.do("POST", "/api/v1/projects/"+handle+"/decisions", obj{"question": "Keep it?", "context": "Two partners still use it."}, &d, agent); code != 201 || d["not_in_format"] != nil {
		t.Fatalf("a question that fits: %d %v", code, d)
	}
}

// A finished plan is archived and restored over REST; who did it is what was authenticated, not
// a name the caller gives.
func TestPlansAreArchivedOverREST(t *testing.T) {
	e := newEnv(t)
	agent := session("claude:s1")
	var ens, plan, out obj
	e.do("POST", "/api/v1/projects/ensure", obj{"location": "/opt/shop"}, &ens, agent)
	handle := ens["project"].(obj)["handle"].(string)
	if code := e.do("POST", "/api/v1/projects/"+handle+"/plans", obj{"title": "Stripe migration", "items": []obj{{"ref": "M1", "title": "Schema changes"}}}, &plan, agent); code != 201 {
		t.Fatalf("plan: %d %v", code, plan)
	}
	if plan["finished_at"] != nil || plan["archived_at"] != nil || plan["review_due"] != false {
		t.Fatalf("a new plan: %v", plan)
	}
	url := "/api/v1/plans/" + plan["id"].(string)
	if code := e.do("PATCH", url, obj{"archived": true}, &out, agent); code != 400 || !strings.Contains(out["error"].(obj)["message"].(string), "only a done or abandoned plan") {
		t.Fatalf("archiving an open plan: %d %v", code, out)
	}
	if code := e.do("PATCH", url, obj{"status": "done"}, &out, agent); code != 200 || out["finished_at"] == nil {
		t.Fatalf("done: %d %v", code, out)
	}
	if code := e.do("PATCH", url, obj{"archived": true}, &out, agent); code != 200 || out["archived_by"] != "claude:s1" {
		t.Fatalf("archived by the agent: %d %v", code, out)
	}
	e.do("PATCH", url, obj{"archived": false}, nil, agent)
	if code := e.do("PATCH", url, obj{"archived": true}, nil, session("human")); code != 400 {
		t.Fatalf("an agent that names itself human is refused: %d", code)
	}
	if code := e.do("PATCH", url, obj{"archived": false}, &out, asHuman); code != 200 || out["archived_at"] != nil {
		t.Fatalf("restored by the human: %d %v", code, out)
	}
	if code := e.do("PATCH", url, obj{"archived": true}, &out, asHuman); code != 200 || out["archived_by"] != "human" {
		t.Fatalf("archived by the human: %d %v", code, out)
	}
	var detail obj
	e.do("GET", "/api/v1/projects/"+handle, nil, &detail)
	if detail["project"].(obj)["active_plan"] != nil || len(detail["plans"].([]any)) != 1 {
		t.Fatalf("an archived plan is listed but not current: %v", detail["project"].(obj)["active_plan"])
	}
}

// A todo for the human says why, and the human sends one back for a revised version, over REST as
// the board does it.
func TestATodoSaysWhyAndIsSentBackOverREST(t *testing.T) {
	e := newEnv(t)
	shop, _, _ := twoProjects(e)
	agent := func(r *http.Request) { session("claude:a1")(r); home(shop)(r) }
	var refused obj
	if code := e.do("POST", "/api/v1/projects/"+shop+"/todos", obj{"title": "Point the domain to the new server", "owner": "human"}, &refused, agent); code != 400 ||
		refused["error"].(obj)["code"] != "not_in_format" || !strings.Contains(refused["error"].(obj)["message"].(string), "the notes do not say why") {
		t.Fatalf("an agent's todo for the human without a why: %d %v", code, refused)
	}
	var td obj
	if code := e.do("POST", "/api/v1/projects/"+shop+"/todos", obj{"title": "Point the domain to the new server", "owner": "human",
		"why": "only you have the login of the registrar, and the launch waits on it.", "notes": "At the registrar."}, &td, agent); code != 201 ||
		td["why"] != "only you have the login of the registrar, and the launch waits on it." || td["how"] != "At the registrar." {
		t.Fatalf("with a why: %d %v", code, td)
	}
	id := td["id"].(string)
	var out obj
	if code := e.do("PATCH", "/api/v1/todos/"+id, obj{"revise": true, "reply": "Which registrar?"}, &out, agent); code != 403 {
		t.Errorf("an agent sends a todo back: %d %v", code, out)
	}
	if code := e.do("PATCH", "/api/v1/todos/"+id, obj{"revise": true, "reply": "Which registrar?"}, &out, asHuman); code != 200 || out["revision_asked_at"] == nil {
		t.Fatalf("the human sends it back: %d %v", code, out)
	}
	replies := out["replies"].([]any)
	if last := replies[len(replies)-1].(obj); last["kind"] != "revise" || last["text"] != "Which registrar?" || last["human"] != true {
		t.Errorf("the request in the exchange: %v", last)
	}
	var reworded obj // a new one: what an answer leaves out would stay in one that was filled before
	if code := e.do("PATCH", "/api/v1/todos/"+id, obj{"notes": "Why: only you have the login of registrar.example, and the launch waits on it.\n\nUnder DNS."}, &reworded, agent); code != 200 ||
		reworded["revision_asked_at"] != nil {
		t.Fatalf("the agent rewords it: %d %v", code, reworded)
	}
	replies = reworded["replies"].([]any)
	if last := replies[len(replies)-1].(obj); last["kind"] != "revised" || !strings.Contains(last["before_notes"].(string), "At the registrar.") {
		t.Errorf("what it said before: %v", last)
	}
}
