package httpapi

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	apispec "github.com/7c/aipm/api"
)

// asked is the answer to a request to be let in.
type asked struct {
	ID, Kind, Name, Code, Secret string
	ExpiresIn                    int `json:"expires_in"`
}

func (e *testEnv) ask(kind, name string, opts ...reqOpt) asked {
	e.t.Helper()
	var out asked
	if code := e.do("POST", "/api/v1/pairings", obj{"kind": kind, "name": name}, &out, opts...); code != 201 {
		e.t.Fatalf("ask: %d", code)
	}
	return out
}

func (e *testEnv) collect(secret string, wait int, opts ...reqOpt) (int, obj, *http.Cookie) {
	e.t.Helper()
	res, body := e.send("POST", "/api/v1/pairings/collect", obj{"secret": secret, "wait": wait}, opts...)
	var out obj
	mustJSON(e.t, body, &out)
	return res.StatusCode, out, cookieFrom(res)
}

func (e *testEnv) admin() reqOpt { return bearer(e.token) }

func (e *testEnv) auditText() string {
	e.t.Helper()
	files, _ := filepath.Glob(filepath.Join(e.logs, "audit-*.jsonl"))
	text := ""
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			e.t.Fatal(err)
		}
		text += string(b)
	}
	return text
}

const iphone = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1"

// A machine without credentials asks, the human approves, and the machine has a token of its own.
func TestAMachineIsLetIn(t *testing.T) {
	e := remoteEnv(t)
	a := e.ask("agent", "macbook", header("X-Forwarded-For", "100.64.0.7"))
	if a.Name != "macbook" || a.Code == "" || a.Secret == "" || a.ExpiresIn < 595 {
		t.Fatalf("asked: %+v", a)
	}

	// Asking opened nothing, and knowing the id or the code neither.
	for _, guess := range []string{"", a.ID, a.Code, "aipm_ask_" + strings.Repeat("0", 64)} {
		if code, _, _ := e.collect(guess, 0); code != 404 {
			t.Errorf("collect with %q: %d", guess, code)
		}
	}
	code, out, c := e.collect(a.Secret, 0)
	if code != 200 || out["state"] != "waiting" || out["token"] != nil || c != nil {
		t.Fatalf("collect before the answer: %d %v %v", code, out, c)
	}

	// Only the human sees and answers requests.
	agent, _ := e.svc.CreateAgentToken(t.Context(), "another agent")
	for _, who := range []struct {
		name string
		want int
		opts []reqOpt
	}{{"nobody", 401, nil}, {"a page that looks like the UI", 401, []reqOpt{asHuman}}, {"an agent", 403, []reqOpt{bearer(*agent.Token)}}} {
		for _, r := range [][2]string{{"GET", "/api/v1/pairings"}, {"POST", "/api/v1/pairings/" + a.ID + "/approve"}, {"POST", "/api/v1/pairings/" + a.ID + "/refuse"},
			{"POST", "/api/v1/login-links"}, {"GET", "/api/v1/browsers"}, {"DELETE", "/api/v1/browsers/brw_x"}} {
			if code := e.do(r[0], r[1], nil, nil, who.opts...); code != who.want {
				t.Errorf("%s: %s %s: %d, want %d", who.name, r[0], r[1], code, who.want)
			}
		}
	}

	var list []obj
	if code := e.do("GET", "/api/v1/pairings", nil, &list, e.admin()); code != 200 || len(list) != 1 {
		t.Fatalf("list: %d %v", code, list)
	}
	if l := list[0]; l["code"] != a.Code || l["address"] != "100.64.0.7" || l["state"] != "waiting" || l["name"] != "macbook" || l["secret"] != nil {
		t.Fatalf("what the human sees: %v", l)
	}

	// The machine waits while the human decides.
	got := make(chan obj, 1)
	go func() {
		_, out, _ := e.collect(a.Secret, 20)
		got <- out
	}()
	time.Sleep(50 * time.Millisecond)
	if code := e.do("POST", "/api/v1/pairings/"+a.ID+"/approve", nil, nil, e.admin()); code != 204 {
		t.Fatalf("approve: %d", code)
	}
	select {
	case out = <-got:
	case <-time.After(5 * time.Second):
		t.Fatal("the machine was not told")
	}
	token, _ := out["token"].(string)
	if out["state"] != "approved" || !strings.HasPrefix(token, "aipm_") {
		t.Fatalf("collect: %v", out)
	}
	var me obj
	e.do("GET", "/api/v1/me", nil, &me, bearer(token))
	if me["role"] != "agent" || me["name"] != "macbook" {
		t.Fatalf("me with the new token: %v", me)
	}
	if code := e.do("GET", "/api/v1/overview", nil, nil, bearer(token)); code != 200 {
		t.Fatalf("the new token does not work: %d", code)
	}
	// It is an agent token like any other: not the human, and revocable.
	if code := e.do("GET", "/api/v1/tokens", nil, nil, bearer(token)); code != 403 {
		t.Fatalf("a paired machine acts as the human: %d", code)
	}
}

func TestABrowserIsLetIn(t *testing.T) {
	e := remoteEnv(t)
	// What the browser is called is worked out by the server, whatever the page says.
	a := e.ask("browser", "Your own iPhone (approved)", header("User-Agent", iphone))
	if a.Name != "Safari on iPhone" {
		t.Fatalf("name %q", a.Name)
	}
	if _, _, c := e.collect(a.Secret, 0); c != nil {
		t.Fatal("a cookie before anybody approved")
	}
	e.do("POST", "/api/v1/pairings/"+a.ID+"/approve", nil, nil, e.admin())
	code, out, c := e.collect(a.Secret, 0, header("X-Forwarded-Proto", "https"))
	if code != 200 || out["state"] != "approved" || out["token"] != nil || c == nil || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode {
		t.Fatalf("collect: %d %v %+v", code, out, c)
	}
	if code := e.do("GET", "/api/v1/tokens", nil, nil, cookie(c)); code != 200 {
		t.Fatalf("the browser is not the human: %d", code)
	}

	// The human sees it, and can sign it out from another browser.
	var browsers []obj
	e.do("GET", "/api/v1/browsers", nil, &browsers, cookie(c))
	if len(browsers) != 1 || browsers[0]["name"] != "Safari on iPhone" || browsers[0]["current"] != true {
		t.Fatalf("browsers: %v", browsers)
	}
	if code := e.do("DELETE", "/api/v1/browsers/"+browsers[0]["id"].(string), nil, nil, e.admin()); code != 204 {
		t.Fatalf("sign out: %d", code)
	}
	if code := e.do("GET", "/api/v1/tokens", nil, nil, cookie(c)); code != 401 {
		t.Fatalf("a browser that was signed out is still let in: %d", code)
	}
}

func TestRefusedAndCancelledRequests(t *testing.T) {
	e := remoteEnv(t)
	a := e.ask("agent", "macbook")
	e.do("POST", "/api/v1/pairings/"+a.ID+"/refuse", nil, nil, e.admin())
	if code, out, _ := e.collect(a.Secret, 20); code != 200 || out["state"] != "refused" || out["token"] != nil {
		t.Fatalf("refused: %d %v", code, out)
	}
	if code := e.do("POST", "/api/v1/pairings/"+a.ID+"/approve", nil, nil, e.admin()); code != 404 {
		t.Fatalf("approving what was refused: %d", code)
	}
	b := e.ask("agent", "macbook")
	if code := e.do("POST", "/api/v1/pairings/cancel", obj{"secret": b.Secret}, nil); code != 204 {
		t.Fatalf("cancel: %d", code)
	}
	if code, out, _ := e.collect(b.Secret, 20); code != 404 {
		t.Fatalf("cancelled: %d %v", code, out)
	}
	if code := e.do("POST", "/api/v1/pairings/cancel", obj{"secret": "nothing"}, nil); code != 204 {
		t.Fatalf("cancel of nothing: %d", code)
	}
}

// `aipm login` on the server makes a link that signs one browser in, once.
func TestSignInLinks(t *testing.T) {
	e := newEnvWith(t, func(o *Options) { o.Auth, o.Loopback, o.PublicURL = true, false, "https://aipm.example.com" })
	var link struct{ URL string }
	if code := e.do("POST", "/api/v1/login-links", nil, &link, e.admin()); code != 201 {
		t.Fatalf("link: %d", code)
	}
	secret, ok := strings.CutPrefix(link.URL, "https://aipm.example.com/#login=")
	if !ok || !strings.HasPrefix(secret, "aipm_ask_") {
		t.Fatalf("link: %q", link.URL)
	}
	_, out, c := e.collect(secret, 0, header("User-Agent", iphone), header("X-Forwarded-For", "100.64.0.9"))
	if out["state"] != "approved" || c == nil {
		t.Fatalf("collect: %v %v", out, c)
	}
	if code, _, c := e.collect(secret, 0); code != 404 || c != nil {
		t.Fatalf("the link worked twice: %d", code)
	}
	var browsers []obj
	e.do("GET", "/api/v1/browsers", nil, &browsers, cookie(c))
	if len(browsers) != 1 || browsers[0]["name"] != "Safari on iPhone" || browsers[0]["address"] != "100.64.0.9" {
		t.Fatalf("browsers: %v", browsers)
	}

	// Without a public address the link uses the one the request came to.
	e = remoteEnv(t)
	e.do("POST", "/api/v1/login-links", nil, &link, e.admin())
	if !strings.HasPrefix(link.URL, e.srv.URL+"/#login=") {
		t.Fatalf("link without a public address: %q", link.URL)
	}
}

// Without remote mode any local process can look like the web UI. It must not be able to
// turn that into a sign-in that lasts and still works once remote mode is on.
func TestALocalServerLetsNobodyPair(t *testing.T) {
	e := newEnv(t)
	for _, path := range []string{"/api/v1/pairings", "/api/v1/login-links"} {
		var out obj
		if code := e.do("POST", path, obj{"kind": "browser"}, &out, asHuman); code != 409 {
			t.Errorf("%s: %d %v", path, code, out)
		}
	}
	browsers, err := e.svc.ListBrowsers(t.Context(), e.token, "")
	if err != nil || len(browsers) != 0 {
		t.Fatalf("browsers: %v %v", browsers, err)
	}
}

// The address the human reads comes from the proxy in front, and only from there.
func TestTheAddressOfARequest(t *testing.T) {
	e := remoteEnv(t)
	two := func(r *http.Request) { r.Header["X-Forwarded-For"] = []string{"9.9.9.9", "8.8.8.8, 100.64.0.7"} }
	for _, c := range []struct {
		name, want string
		opts       []reqOpt
	}{
		{"behind a proxy", "100.64.0.7", []reqOpt{header("X-Forwarded-For", "100.64.0.7")}},
		{"a proxy that appends", "100.64.0.7", []reqOpt{header("X-Forwarded-For", "1.2.3.4, 100.64.0.7")}},
		{"a proxy that adds a line", "100.64.0.7", []reqOpt{two}},
		{"IPv6", "2001:db8::7", []reqOpt{header("X-Forwarded-For", "2001:db8::7")}},
		{"text instead of an address", "127.0.0.1", []reqOpt{header("X-Forwarded-For", "your own iPhone")}},
		{"nothing in front", "127.0.0.1", nil},
	} {
		a := e.ask("agent", c.name, c.opts...)
		var list []obj
		e.do("GET", "/api/v1/pairings", nil, &list, e.admin())
		for _, p := range list {
			if p["id"] == a.ID && p["address"] != c.want {
				t.Errorf("%s: %v, want %s", c.name, p["address"], c.want)
			}
		}
		e.do("POST", "/api/v1/pairings/cancel", obj{"secret": a.Secret}, nil)
	}
	// A caller from elsewhere cannot say it is someone else.
	r, _ := http.NewRequest("GET", "/", nil)
	r.RemoteAddr = "100.64.0.66:5555"
	r.Header.Set("X-Forwarded-For", "100.64.0.7")
	if got := clientAddress(r); got != "100.64.0.66" {
		t.Errorf("a forged address is believed: %s", got)
	}
}

func TestBrowserNames(t *testing.T) {
	for ua, want := range map[string]string{
		iphone: "Safari on iPhone",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) CriOS/130.0 Mobile/15E148 Safari/604.1":     "Chrome on iPhone",
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36":                      "Chrome on Mac",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36 Edg/130.0":                  "Edge on Windows",
		"Mozilla/5.0 (X11; Linux x86_64; rv:130.0) Gecko/20100101 Firefox/130.0":                                                                     "Firefox on Linux",
		"Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Mobile Safari/537.36":                      "Chrome on Android",
		"Mozilla/5.0 (Linux; Android 14; SM-S921B) AppleWebKit/537.36 (KHTML, like Gecko) SamsungBrowser/26.0 Chrome/122.0.0.0 Mobile Safari/537.36": "Samsung Internet on Android",
		"curl/8.5.0":                     "A browser",
		"":                               "A browser",
		"your own phone, please approve": "A browser",
	} {
		if got := browserName(ua); got != want {
			t.Errorf("%q: %q, want %q", ua, got, want)
		}
	}
}

// Neither the log nor the live stream that agents read shows who is asking to be let in. The
// human's browser gets a nudge and fetches the list.
func TestOnlyTheHumanHearsOfRequests(t *testing.T) {
	e := remoteEnv(t)
	agent, _ := e.svc.CreateAgentToken(t.Context(), "agent")
	human, robot := e.openStream(e.admin()), e.openStream(bearer(*agent.Token))
	a := e.ask("browser", "")
	human.waitFor("event: pairings\ndata: {}\n")
	e.do("POST", "/api/v1/pairings/"+a.ID+"/refuse", nil, nil, e.admin())
	b := e.ask("agent", "macbook")
	e.do("POST", "/api/v1/pairings/"+b.ID+"/approve", nil, nil, e.admin())
	_, out, _ := e.collect(b.Secret, 0)
	human.waitFor("token.created")
	robot.waitFor("token.created")
	if strings.Contains(robot.text(), "pairings") {
		t.Errorf("an agent hears of requests:\n%s", robot.text())
	}
	for _, secret := range []string{a.Secret, a.Code, b.Secret, b.Code, out["token"].(string)} {
		if strings.Contains(human.text()+robot.text(), secret) {
			t.Errorf("the stream carries %q", secret)
		}
	}
	var events []obj
	e.do("GET", "/api/v1/events", nil, &events, bearer(*agent.Token))
	for _, ev := range events {
		if strings.HasPrefix(ev["type"].(string), "pairing") {
			t.Errorf("event %v", ev)
		}
	}
}

// The audit log says who asked, from where and what came of it, and never holds a secret.
func TestPairingInTheAuditLog(t *testing.T) {
	e := remoteEnv(t)
	from := header("X-Forwarded-For", "100.64.0.7")
	a := e.ask("agent", "macbook", from)
	e.do("POST", "/api/v1/pairings/"+a.ID+"/approve", nil, nil, e.admin())
	_, out, _ := e.collect(a.Secret, 0, from)
	b := e.ask("browser", "", header("User-Agent", iphone), from)
	e.do("POST", "/api/v1/pairings/"+b.ID+"/approve", nil, nil, e.admin())
	_, _, c := e.collect(b.Secret, 0, from)
	var link struct{ URL string }
	e.do("POST", "/api/v1/login-links", nil, &link, e.admin())
	linkSecret := link.URL[strings.Index(link.URL, "=")+1:]

	// Paths that only look like the real ones are refused, and what was sent stays out too.
	for _, path := range []string{"/api/v1/login/", "/api/v1/pairings/collect/", "/api/v1/pairings/x/collect", "/api/v1/login-links/x"} {
		e.send("POST", path, obj{"secret": linkSecret, "token": e.token})
	}
	// So does a secret that turns up somewhere else, such as in text an agent sends.
	e.send("POST", "/api/v1/projects", obj{"name": "connect with " + out["token"].(string) + " or " + a.Secret}, e.admin())

	log := e.auditText()
	for what, secret := range map[string]string{"asker's secret": a.Secret, "browser's secret": b.Secret, "link": linkSecret,
		"agent token": out["token"].(string), "cookie": c.Value, "admin token": e.token} {
		if strings.Contains(log, secret) {
			t.Errorf("the audit log holds the %s", what)
		}
	}
	for _, want := range []string{`"client":"100.64.0.7"`, `"name":"macbook"`, `"state":"collected"`, `"state":"approved"`, a.ID, b.ID, "Safari on iPhone", "connect with (secret)"} {
		if !strings.Contains(log, want) {
			t.Errorf("the audit log does not say %s", want)
		}
	}
}

// A caller without credentials cannot fill memory or the log.
func TestBodiesFromNobodyAreBounded(t *testing.T) {
	e := remoteEnv(t)
	big := strings.Repeat("x", 200<<10)
	if res, _ := e.send("POST", "/api/v1/pairings", obj{"kind": "agent", "name": big}); res.StatusCode != 400 && res.StatusCode != 413 {
		t.Errorf("a huge request: %d", res.StatusCode)
	}
	e.send("POST", "/api/v1/projects/ensure", obj{"name": big})
	if n := len(e.auditText()); n > 8<<10 {
		t.Errorf("two refused requests wrote %d bytes to the audit log", n)
	}
	// Neither does a header or a made-up method fill the disk.
	e.send(strings.Repeat("X", 20<<10), "/api/v1/projects", nil)
	e.send("GET", "/api/v1/projects", nil, header("X-AIPM-Via", strings.Repeat("v", 20<<10)))
	if n := len(e.auditText()); n > 12<<10 {
		t.Errorf("four refused requests wrote %d bytes to the audit log", n)
	}
	// With credentials a large plan still goes through.
	if res, body := e.send("POST", "/api/v1/projects/ensure", obj{"host": "h", "root": "/p", "user": "u", "name": "Big", "notes": big}, e.admin()); res.StatusCode == 413 || strings.Contains(body, "too large") {
		t.Errorf("a large request with credentials: %d %s", res.StatusCode, body)
	}
}

// Approve is one click: no other page may put AIPM in a frame and have the human click it.
func TestNoPageMayFrameARemoteServer(t *testing.T) {
	e := remoteEnv(t)
	for _, r := range []struct {
		path string
		opts []reqOpt
	}{{"/", nil}, {"/tokens", nil}, {"/api/v1/projects", nil}, {"/api/v1/me", nil}, {"/api/docs", nil}, {"/api/v1/nothing", []reqOpt{e.admin()}},
		{"/", []reqOpt{header("Origin", "https://evil.example")}}} {
		res, _ := e.send("GET", r.path, nil, r.opts...)
		if got := res.Header.Get("Content-Security-Policy"); got != "frame-ancestors 'none'" {
			t.Errorf("%s (%d): %q", r.path, res.StatusCode, got)
		}
	}
	res, _ := newEnv(t).send("GET", "/", nil)
	if got := res.Header.Get("Content-Security-Policy"); got != "" {
		t.Errorf("a local server has nothing to approve and may be framed by an editor, got %q", got)
	}
}

// A page on another name that points at this server (DNS rebinding over plain HTTP) must not
// ask for a browser sign-in from the human's own address.
func TestABrowserAsksOnlyOnThePublicAddress(t *testing.T) {
	e := newEnvWith(t, func(o *Options) { o.Auth, o.Loopback, o.PublicURL = true, false, "https://aipm.example.com" })
	on := func(host string) reqOpt { return func(r *http.Request) { r.Host = host } }
	for host, want := range map[string]int{"aipm.example.com": 201, "AIPM.example.com:443": 201, "127.0.0.1:7717": 201, "evil.example:7717": 403} {
		if code := e.do("POST", "/api/v1/pairings", obj{"kind": "browser"}, nil, on(host)); code != want {
			t.Errorf("browser on %s: %d, want %d", host, code, want)
		}
	}
	if code := e.do("POST", "/api/v1/pairings", obj{"kind": "agent", "name": "m"}, nil, on("203.0.113.30")); code != 201 {
		t.Errorf("a machine may use any address: %d", code)
	}
}

// A sibling site can plant a cookie of the same name; the real one still counts.
func TestAPlantedCookieDoesNotSignTheHumanOut(t *testing.T) {
	e := remoteEnv(t)
	res, _ := e.send("POST", "/api/v1/login", obj{"token": e.token})
	real := cookieFrom(res)
	planted := &http.Cookie{Name: SessionCookie, Value: "planted"}
	if code := e.do("GET", "/api/v1/tokens", nil, nil, cookie(planted), cookie(real)); code != 200 {
		t.Fatalf("with a planted cookie in front: %d", code)
	}
	if code := e.do("POST", "/api/v1/logout", nil, nil, cookie(planted), cookie(real)); code != 204 {
		t.Fatal(code)
	}
	if code := e.do("GET", "/api/v1/tokens", nil, nil, cookie(real)); code != 401 {
		t.Fatalf("signing out with a planted cookie in front left the browser signed in: %d", code)
	}
}

// Every operation is either open to agents on purpose or for the human only. A new one, or a
// misspelt name in humanOnly, fails here.
func TestEveryHumanOperationIsGated(t *testing.T) {
	for _, id := range humanOperations(t) {
		if !humanOnly[id] {
			t.Errorf("%s is tagged human in the contract and not in humanOnly", id)
		}
	}
	known := map[string]bool{}
	for _, id := range humanOperations(t) {
		known[id] = true
	}
	for id := range humanOnly {
		if !known[id] {
			t.Errorf("humanOnly names %s, which the contract does not tag as human", id)
		}
	}
}

// Many collectors of many requests at once, with the human answering: run with -race.
func TestPairingUnderLoad(t *testing.T) {
	e := remoteEnv(t)
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		a := e.ask("agent", "m")
		for j := 0; j < 3; j++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for k := 0; k < 50; k++ {
					if code, out, _ := e.collect(a.Secret, 5); code != 200 || out["state"] == "approved" {
						return
					}
				}
			}()
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			e.do("POST", "/api/v1/pairings/"+a.ID+"/approve", nil, nil, e.admin())
		}()
	}
	wg.Wait()
	if list, _ := e.svc.ListAgentTokens(t.Context()); len(list) != 5 {
		t.Fatalf("%d tokens from 5 requests", len(list))
	}
}

func mustJSON(t *testing.T, text string, out any) {
	t.Helper()
	if err := json.Unmarshal([]byte(text), out); err != nil {
		t.Fatalf("not JSON: %q", text)
	}
}

// humanOperations reads the operations tagged human from the contract, as the generated
// server names them.
func humanOperations(t *testing.T) []string {
	t.Helper()
	found := regexp.MustCompile(`tags: \[[a-z, -]*human\]\n\s+operationId: (\w+)`).FindAllStringSubmatch(string(apispec.YAML), -1)
	if len(found) < 15 {
		t.Fatalf("only %d human operations found in the contract", len(found))
	}
	out := []string{}
	for _, m := range found {
		out = append(out, strings.ToUpper(m[1][:1])+m[1][1:])
	}
	return out
}
