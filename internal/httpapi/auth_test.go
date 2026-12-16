package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func remoteEnv(t *testing.T) *testEnv {
	return newEnvWith(t, func(o *Options) { o.Auth, o.Loopback = true, false })
}

func bearer(token string) reqOpt {
	return func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+token) }
}

func cookie(c *http.Cookie) reqOpt { return func(r *http.Request) { r.AddCookie(c) } }

func header(name, value string) reqOpt { return func(r *http.Request) { r.Header.Set(name, value) } }

// send is like do but hands back the whole response, for looking at headers and cookies.
func (e *testEnv) send(method, path string, body any, opts ...reqOpt) (*http.Response, string) {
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
	for _, o := range opts {
		o(req)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return res, string(raw)
}

func cookieFrom(res *http.Response) *http.Cookie {
	for _, c := range res.Cookies() {
		if c.Name == SessionCookie {
			return c
		}
	}
	return nil
}

func TestRemoteModeRefusesCallersWithoutCredentials(t *testing.T) {
	e := remoteEnv(t)

	// What anyone may see: that the server is up, who they are, the app shell and the contract.
	var me obj
	if code := e.do("GET", "/api/v1/me", nil, &me); code != 200 || me["role"] != "none" || me["auth_required"] != true {
		t.Fatalf("me without credentials: %d %v", code, me)
	}
	for _, open := range []string{"/api/v1/health", "/", "/assets/app.js", "/p/0x123", "/api/openapi.yaml", "/api/docs"} {
		if res, _ := e.send("GET", open, nil); res.StatusCode != 200 {
			t.Errorf("%s must be reachable without credentials, got %d", open, res.StatusCode)
		}
	}

	// Everything else needs credentials, and looking like the web UI is not one.
	closed := []struct {
		method, path string
		opts         []reqOpt
	}{
		{"GET", "/api/v1/projects", nil},
		{"GET", "/api/v1/overview", []reqOpt{asHuman}},
		{"GET", "/api/v1/board", []reqOpt{asHuman}},
		{"GET", "/api/v1/sendoff", []reqOpt{asHuman}},
		{"POST", "/api/v1/projects/ensure", []reqOpt{session("claude:s1")}},
		{"PATCH", "/api/v1/settings", []reqOpt{asHuman}},
		{"GET", "/api/v1/events/stream", []reqOpt{asHuman}},
		{"POST", "/api/v1/hooks/claude", nil},
		{"POST", "/mcp", nil},
		{"GET", "/api/v1/tokens", []reqOpt{asHuman}},
		{"GET", "/api/v1/projects", []reqOpt{bearer("not-the-token")}},
		{"GET", "/api/v1/projects", []reqOpt{bearer("aipm_" + strings.Repeat("0", 48))}},
		{"GET", "/api/v1/projects", []reqOpt{cookie(&http.Cookie{Name: SessionCookie, Value: strings.Repeat("a", 64)})}},
	}
	for _, c := range closed {
		res, body := e.send(c.method, c.path, obj{}, c.opts...)
		if res.StatusCode != 401 || !strings.Contains(body, `"unauthorized"`) {
			t.Errorf("%s %s without credentials: %d %s", c.method, c.path, res.StatusCode, body)
		}
	}

	// With credentials the server answers on any name it is reached by.
	req, _ := http.NewRequest("GET", e.srv.URL+"/api/v1/projects", nil)
	req.Host = "aipm.example.com"
	req.Header.Set("Authorization", "Bearer "+e.token)
	res, err := http.DefaultClient.Do(req)
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("admin token on another host name: %v %v", res, err)
	}
	res.Body.Close()
}

// A browser sign-in belongs to the admin token it was made with. Replacing the token (and
// restarting) signs every browser out: that is how the human locks out a browser they lost
// or a token that leaked.
func TestReplacingTheAdminTokenSignsEveryBrowserOut(t *testing.T) {
	e := remoteEnv(t)
	res, _ := e.send("POST", "/api/v1/login", obj{"token": e.token})
	old := cookieFrom(res)
	var me obj
	if code := e.do("GET", "/api/v1/me", nil, &me, cookie(old)); code != 200 || me["role"] != "human" || old == nil {
		t.Fatalf("signed in: %d %v", code, me)
	}

	// The same data, served again with a new admin token.
	restarted := httptest.NewServer(New(e.svc, nil, Options{Auth: true, AdminToken: "a-brand-new-admin-token"}).Handler())
	defer restarted.Close()
	get := func(path string, c *http.Cookie) (int, obj) {
		req, _ := http.NewRequest("GET", restarted.URL+path, nil)
		req.AddCookie(c)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out obj
		json.NewDecoder(res.Body).Decode(&out)
		return res.StatusCode, out
	}
	if code, me := get("/api/v1/me", old); me["role"] == "human" {
		t.Fatalf("a browser signed in with the old admin token is still the human: %d %v", code, me)
	}
	if code, _ := get("/api/v1/projects", old); code != 401 {
		t.Fatalf("the old cookie still reads: %d", code)
	}

	// Signing in with the new token works as before.
	body, _ := json.Marshal(obj{"token": "a-brand-new-admin-token"})
	res, err := http.Post(restarted.URL+"/api/v1/login", "application/json", bytes.NewReader(body))
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("sign in with the new token: %v %v", res, err)
	}
	res.Body.Close()
	if code, me := get("/api/v1/me", cookieFrom(res)); code != 200 || me["role"] != "human" {
		t.Fatalf("signed in with the new token: %d %v", code, me)
	}
}

func TestRemoteModeHumanSignsInWithTheAdminToken(t *testing.T) {
	e := remoteEnv(t)

	for _, wrong := range []string{"", "nope", e.token + "x"} {
		res, body := e.send("POST", "/api/v1/login", obj{"token": wrong})
		if res.StatusCode != 401 || cookieFrom(res) != nil {
			t.Fatalf("wrong token %q: %d %s cookie=%v", wrong, res.StatusCode, body, cookieFrom(res))
		}
	}

	res, body := e.send("POST", "/api/v1/login", obj{"token": e.token})
	c := cookieFrom(res)
	if res.StatusCode != 200 || !strings.Contains(body, `"human"`) || c == nil {
		t.Fatalf("sign in: %d %s cookie=%v", res.StatusCode, body, c)
	}
	if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.MaxAge < 24*3600 || c.Secure || len(c.Value) < 32 {
		t.Fatalf("session cookie is not safe: %+v", c)
	}
	// Behind TLS (directly or through a proxy) the cookie is only sent over TLS.
	res, _ = e.send("POST", "/api/v1/login", obj{"token": e.token}, header("X-Forwarded-Proto", "https"))
	if tls := cookieFrom(res); tls == nil || !tls.Secure {
		t.Fatalf("cookie over https must be Secure: %+v", tls)
	}

	var me, settings obj
	if code := e.do("GET", "/api/v1/me", nil, &me, cookie(c)); code != 200 || me["role"] != "human" {
		t.Fatalf("me with the cookie: %d %v", code, me)
	}
	if code := e.do("GET", "/api/v1/projects", nil, nil, cookie(c)); code != 200 {
		t.Fatalf("reading with the cookie: %d", code)
	}
	if code := e.do("PATCH", "/api/v1/settings", obj{"theme": "ocean"}, &settings, cookie(c)); code != 200 || settings["theme"] != "ocean" {
		t.Fatalf("a human-only change with the cookie: %d %v", code, settings)
	}
	// The cookie does not help a page on another origin.
	if code := e.do("PATCH", "/api/v1/settings", obj{"theme": "berry"}, nil, cookie(c), header("Origin", "https://evil.example")); code != 403 {
		t.Fatalf("cross-origin request with the cookie: %d", code)
	}

	// The live stream opens with the cookie.
	req, _ := http.NewRequest("GET", e.srv.URL+"/api/v1/events/stream", nil)
	req.AddCookie(c)
	stream, err := http.DefaultClient.Do(req)
	if err != nil || stream.StatusCode != 200 || !strings.HasPrefix(stream.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("stream with the cookie: %v %v", stream, err)
	}
	stream.Body.Close()

	// Signing out ends the session on the server, not only in the browser.
	res, _ = e.send("POST", "/api/v1/logout", nil, cookie(c))
	if gone := cookieFrom(res); res.StatusCode != 204 || gone == nil || gone.MaxAge >= 0 {
		t.Fatalf("sign out: %d %+v", res.StatusCode, gone)
	}
	if code := e.do("GET", "/api/v1/projects", nil, nil, cookie(c)); code != 401 {
		t.Fatalf("the cookie still works after signing out: %d", code)
	}
	if code := e.do("GET", "/api/v1/me", nil, &me, cookie(c)); code != 200 || me["role"] != "none" {
		t.Fatalf("me after signing out: %d %v", code, me)
	}
}

func TestRemoteModeAgentTokens(t *testing.T) {
	e := remoteEnv(t)
	admin := bearer(e.token)

	var made obj
	if code := e.do("POST", "/api/v1/tokens", obj{"name": "build1 claude"}, &made, admin); code != 201 {
		t.Fatalf("create token: %d %v", code, made)
	}
	value, _ := made["token"].(string)
	id, _ := made["id"].(string)
	if !strings.HasPrefix(value, "aipm_") || id == "" || made["name"] != "build1 claude" {
		t.Fatalf("created token: %v", made)
	}
	if code := e.do("POST", "/api/v1/tokens", obj{"name": " "}, nil, admin); code != 400 {
		t.Fatalf("a token without a name: %d", code)
	}
	agent := bearer(value)

	var me, ens obj
	if code := e.do("GET", "/api/v1/me", nil, &me, agent); code != 200 || me["role"] != "agent" || me["name"] != "build1 claude" {
		t.Fatalf("me as agent: %d %v", code, me)
	}
	if code := e.do("POST", "/api/v1/projects/ensure", obj{"location": "dev@build1:/srv/shop"}, &ens, agent, session("claude:s1")); code != 200 {
		t.Fatalf("agent work with a token: %d %v", code, ens)
	}
	handle := ens["project"].(obj)["handle"].(string)

	// An agent token never makes its holder the human, whatever else the request claims.
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"PATCH", "/api/v1/settings", obj{"theme": "ocean"}},
		{"POST", "/api/v1/projects/" + handle + "/notes", obj{"text": "do it"}},
		{"DELETE", "/api/v1/projects/" + handle, nil},
		{"GET", "/api/v1/tokens", nil},
		{"POST", "/api/v1/tokens", obj{"name": "more"}},
		{"DELETE", "/api/v1/tokens/" + id, nil},
	} {
		if code := e.do(c.method, c.path, c.body, nil, agent, asHuman); code != 403 {
			t.Errorf("%s %s with an agent token: %d, want 403", c.method, c.path, code)
		}
	}

	var list []obj
	if code := e.do("GET", "/api/v1/tokens", nil, &list, admin); code != 200 || len(list) != 1 || list[0]["token"] != nil || list[0]["last_used_at"] == nil {
		t.Fatalf("list tokens: %d %v", code, list)
	}
	if code := e.do("DELETE", "/api/v1/tokens/tok_unknown", nil, nil, admin); code != 404 {
		t.Fatalf("revoking an unknown token: %d", code)
	}
	if code := e.do("DELETE", "/api/v1/tokens/"+id, nil, nil, admin); code != 204 {
		t.Fatalf("revoke: %d", code)
	}
	if code := e.do("GET", "/api/v1/projects", nil, nil, agent); code != 401 {
		t.Fatalf("a revoked token still works: %d", code)
	}

	// Sign in once more so a cookie value exists, then check that no secret reached the audit log.
	res, _ := e.send("POST", "/api/v1/login", obj{"token": e.token})
	c := cookieFrom(res)
	e.do("GET", "/api/v1/projects", nil, nil, cookie(c))
	var raw string
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		raw = ""
		files, _ := filepath.Glob(filepath.Join(e.logs, "audit-*.jsonl"))
		for _, f := range files {
			b, _ := os.ReadFile(f)
			raw += string(b)
		}
		if strings.Contains(raw, "token.revoked") && strings.Contains(raw, "/api/v1/login") {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	for name, secret := range map[string]string{"admin token": e.token, "agent token": value, "session cookie": c.Value} {
		if strings.Contains(raw, secret) {
			t.Errorf("the %s is written to the audit log", name)
		}
	}
	// The requests themselves are there, saying who made them.
	for _, want := range []string{`"path":"/api/v1/login"`, `"path":"/api/v1/tokens"`, `"token":"build1 claude"`, `"status":401`} {
		if !strings.Contains(raw, want) {
			t.Errorf("audit log is missing %s", want)
		}
	}
}

func TestLocalModeNeedsNoSignIn(t *testing.T) {
	e := newEnv(t)
	var me obj
	if code := e.do("GET", "/api/v1/me", nil, &me); code != 200 || me["role"] != "agent" || me["auth_required"] != false {
		t.Fatalf("me for a local agent: %d %v", code, me)
	}
	if code := e.do("GET", "/api/v1/me", nil, &me, asHuman); code != 200 || me["role"] != "human" {
		t.Fatalf("me for the local web UI: %d %v", code, me)
	}
	// Tokens can be prepared locally, by the human only.
	if code := e.do("POST", "/api/v1/tokens", obj{"name": "laptop"}, nil); code != 403 {
		t.Fatalf("an agent creating a token: %d", code)
	}
	var made obj
	if code := e.do("POST", "/api/v1/tokens", obj{"name": "laptop"}, &made, asHuman); code != 201 {
		t.Fatalf("the human creating a token: %d", code)
	}
	// Holding an agent token does not get in the way locally, and does not make one the human.
	agent := bearer(made["token"].(string))
	if code := e.do("GET", "/api/v1/projects", nil, nil, agent); code != 200 {
		t.Fatalf("local request with an agent token: %d", code)
	}
	if code := e.do("PATCH", "/api/v1/settings", obj{"theme": "ocean"}, nil, agent); code != 403 {
		t.Fatalf("local human-only request with an agent token: %d", code)
	}
}
