package vaultapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	apispec "github.com/7c/aipm/api"
	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/audit"
	"github.com/7c/aipm/internal/vault"
	"github.com/7c/aipm/internal/vault/vaulttest"
	"golang.org/x/crypto/nacl/box"
)

const (
	origin = "https://vault.example.com"
	phrase = "correct horse battery staple"
)

// site is a vault behind its real HTTP server, as a browser and programs see it.
type site struct {
	t      *testing.T
	v      *vault.Vault
	srv    *httptest.Server
	stop   func()
	dir    string
	logs   string
	cookie *http.Cookie
	phone  *vaulttest.Passkey
	key    string // sent instead of the cookie when it is set
	header http.Header
	host   string
	server *Server
}

func newSite(t *testing.T) *site {
	t.Helper()
	s := &site{t: t, dir: t.TempDir(), logs: t.TempDir(), phone: vaulttest.NewPasskey("vault.example.com", origin), host: "vault.example.com"}
	s.start()
	t.Cleanup(func() { s.stop() })
	return s
}

func (s *site) start() {
	s.t.Helper()
	v, err := vault.Open(vault.Options{Dir: s.dir, Origin: origin, Version: "test", FastKDF: true})
	if err != nil {
		s.t.Fatal(err)
	}
	lg, err := audit.New(s.logs, 7, nil)
	if err != nil {
		s.t.Fatal(err)
	}
	ui := fstest.MapFS{"vault.html": {Data: []byte("<!doctype html><title>Vault</title>")}, "index.html": {Data: []byte("AIPM")}, "assets/vault-abc.js": {Data: []byte("1")}}
	server := New(v, lg, Options{UI: ui, Spec: apispec.VaultYAML, Every: 20 * time.Millisecond})
	s.server = server
	srv := httptest.NewServer(server.Handler())
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { server.Run(ctx); close(done) }()
	s.v, s.srv, s.stop = v, srv, func() { srv.Close(); stop(); <-done; lg.Close(); v.Close() }
}

func (s *site) restart() { s.t.Helper(); s.stop(); s.start() }

type answer struct {
	*http.Response
	body string
}

func (a answer) into(t *testing.T, out any) {
	t.Helper()
	if err := json.Unmarshal([]byte(a.body), out); err != nil {
		t.Fatalf("%s %s: %v in %s", a.Request.Method, a.Request.URL.Path, err, a.body)
	}
}

func (s *site) send(method, path string, body any) answer {
	s.t.Helper()
	var in io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		in = bytes.NewReader(raw)
	}
	r, err := http.NewRequest(method, s.srv.URL+path, in)
	if err != nil {
		s.t.Fatal(err)
	}
	r.Host = s.host
	r.Header.Set("Content-Type", "application/json")
	if s.key != "" {
		r.Header.Set("Authorization", "Bearer "+s.key)
	} else if s.cookie != nil {
		r.AddCookie(s.cookie)
		if method != "GET" {
			r.Header.Set("Origin", origin)
		}
	}
	for name, values := range s.header {
		r.Header.Del(name)
		if values[0] != "" {
			r.Header[name] = values
		}
	}
	res, err := http.DefaultTransport.RoundTrip(r)
	if err != nil {
		s.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return answer{res, string(raw)}
}

func (s *site) want(status int, method, path string, body any) answer {
	s.t.Helper()
	a := s.send(method, path, body)
	if a.StatusCode != status {
		s.t.Fatalf("%s %s: %d, want %d: %s", method, path, a.StatusCode, status, a.body)
	}
	return a
}

// as is the same site for a program with a key.
func (s *site) as(key string) *site {
	out := *s
	out.key, out.cookie, out.host = key, nil, "10.0.0.5:7718"
	return &out
}

func (s *site) setUp() {
	s.t.Helper()
	a := s.want(204, "POST", "/api/v1/setup", vaultgen.Setup{Code: s.v.SetupCode(), Passphrase: phrase})
	for _, c := range a.Cookies() {
		s.cookie = c
	}
	var c vaultgen.Challenge
	s.want(200, "POST", "/api/v1/passkeys/challenge", nil).into(s.t, &c)
	s.want(201, "POST", "/api/v1/passkeys", s.phone.Create("Phone", c))
}

// confirmed sends an operation as the owner and confirms it with the passkey.
func (s *site) confirmed(method, path string, body any) vaultgen.Confirmed {
	s.t.Helper()
	var c vaultgen.Confirmation
	s.want(428, method, path, body).into(s.t, &c)
	var done vaultgen.Confirmed
	s.want(200, "POST", "/api/v1/confirmations/"+c.Id, s.phone.Sign(c.Challenge)).into(s.t, &done)
	return done
}

func TestTheWholeWayOverHTTP(t *testing.T) {
	s := newSite(t)
	var state vaultgen.State
	s.want(200, "GET", "/api/v1/state", nil).into(t, &state)
	if state.State != vaultgen.StateNew {
		t.Fatalf("a new vault: %+v", state)
	}
	s.setUp()
	if c := s.cookie; c == nil || c.Name != "__Host-aipm_vault" || !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.Domain != "" {
		t.Fatalf("the cookie of a signed-in browser: %+v", c)
	}
	service := s.confirmed("POST", "/api/v1/services", vaultgen.ServiceAdd{Name: "Statistics", Driver: "by_hand", Address: "https://stats.example.com",
		Login: vaultgen.Values{}, Ceiling: &vaultgen.Ceiling{Rights: vaultgen.Values{}, MaxHours: 24}})
	pack := s.confirmed("POST", "/api/v1/packages", vaultgen.PackageWrite{ServiceId: service.Id, Title: "Look at the numbers", Rights: vaultgen.Values{"what": "Read access"}, MaxHours: 24})
	client := s.confirmed("POST", "/api/v1/clients", vaultgen.ClientAdd{Name: "AIPM"})
	if client.Key == nil {
		t.Fatal("the key of the AIPM server is shown once")
	}
	aipm := s.as(*client.Key)
	var me vaultgen.Me
	aipm.want(200, "GET", "/api/v1/me", nil).into(t, &me)
	if me.Role != vaultgen.RoleClient || deref(me.Name) != "AIPM" {
		t.Fatalf("who the key is: %+v", me)
	}
	public, private, _ := box.GenerateKey(rand.Reader)
	var asked vaultgen.Request
	aipm.want(201, "POST", "/api/v1/requests", vaultgen.Ask{Project: vaultgen.Project{Handle: "0x995", Name: "Web shop"}, PackageId: pack.Id, Hours: 2,
		Reason: "Compare the numbers", Recipient: base64.RawURLEncoding.EncodeToString(public[:])}).into(t, &asked)
	if a := aipm.send("POST", "/api/v1/requests/"+asked.Id+"/approve", vaultgen.Approve{}); a.StatusCode != 403 {
		t.Errorf("an AIPM server approves: %d %s", a.StatusCode, a.body)
	}
	access := s.confirmed("POST", "/api/v1/requests/"+asked.Id+"/approve", vaultgen.Approve{})
	s.want(200, "PUT", "/api/v1/accesses/"+access.Id+"/login", vaultgen.LoginByHand{Login: vaultgen.Values{"user": "guest", "password": "made-by-hand-1"}})
	var sealed vaultgen.SealedLogin
	got := aipm.want(200, "GET", "/api/v1/accesses/"+access.Id+"/login", nil)
	got.into(t, &sealed)
	raw, _ := base64.RawURLEncoding.DecodeString(sealed.Sealed)
	if plain, ok := box.OpenAnonymous(nil, raw, public, private); !ok || !strings.Contains(string(plain), "made-by-hand-1") {
		t.Error("the program that asked opens its login")
	}
	if got.Header.Get("Cache-Control") != "no-store" {
		t.Error("answers of the API are kept by nobody on the way")
	}
	var all []vaultgen.Access
	s.want(200, "GET", "/api/v1/accesses?open=true&project=0x995", nil).into(t, &all)
	if len(all) != 1 || all[0].State != vaultgen.AccessActive {
		t.Errorf("the open accesses: %+v", all)
	}
	s.want(204, "POST", "/api/v1/lock", nil)
	s.want(423, "POST", "/api/v1/services/"+service.Id+"/check", nil)
	s.want(204, "DELETE", "/api/v1/signin", nil)
	s.want(403, "GET", "/api/v1/services", nil)

	// Signing in again and opening it.
	s.cookie = nil
	var c vaultgen.Challenge
	s.want(200, "POST", "/api/v1/signin/challenge", nil).into(t, &c)
	s.cookie = s.want(204, "POST", "/api/v1/signin", s.phone.Sign(c)).Cookies()[0]
	s.want(204, "POST", "/api/v1/unlock", vaultgen.Unlock{Passphrase: phrase})
	s.want(200, "POST", "/api/v1/services/"+service.Id+"/check", nil)
	var lines []vaultgen.LogEntry
	s.want(200, "GET", "/api/v1/log?limit=200", nil).into(t, &lines)
	if len(lines) < 8 {
		t.Errorf("the log: %+v", lines)
	}

	// Everything is written down, and no secret with it.
	time.Sleep(100 * time.Millisecond)
	files, _ := filepath.Glob(filepath.Join(s.logs, "*.jsonl"))
	var written string
	for _, f := range files {
		b, _ := os.ReadFile(f)
		written += string(b)
	}
	for _, must := range []string{`"path":"/api/v1/services"`, `"by":"owner"`, `"by":"AIPM"`, `"status":428`, `access.grant`, "“Web shop” got"} {
		if !strings.Contains(written, must) {
			t.Errorf("the audit log has no %s", must)
		}
	}
	for what, secret := range map[string]string{"the passphrase": phrase, "a login": "made-by-hand-1", "a key": *client.Key, "a sealed login": sealed.Sealed,
		"the cookie": s.cookie.Value, "what an agent said": "Compare the numbers"} {
		if strings.Contains(written, secret) {
			t.Errorf("%s stands in the audit log", what)
		}
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// operations are all operations of the contract, as method and path.
func operations(t *testing.T) []string {
	t.Helper()
	var out []string
	path := ""
	for _, line := range strings.Split(string(apispec.VaultYAML), "\n") {
		if m := regexp.MustCompile(`^  (/api/\S+):$`).FindStringSubmatch(line); m != nil {
			path = m[1]
		} else if m := regexp.MustCompile(`^    (get|post|put|patch|delete):$`).FindStringSubmatch(line); m != nil {
			out = append(out, strings.ToUpper(m[1])+" "+path)
		} else if line == "components:" {
			break
		}
	}
	if len(out) < 40 {
		t.Fatalf("found only %d operations", len(out))
	}
	return out
}

// who may reach what, as far as it is the same for all things of a kind. What is not here is for
// the owner alone. A new operation without a line here has to refuse everybody else.
var reaches = map[string][]string{
	"GET /api/v1/state":                          {"nobody", "client", "coadmin"},
	"GET /api/v1/me":                             {"nobody", "client", "coadmin"},
	"POST /api/v1/setup":                         {"nobody", "client", "coadmin"},
	"POST /api/v1/unlock":                        {"nobody", "client", "coadmin"},
	"POST /api/v1/signin":                        {"nobody", "client", "coadmin"},
	"DELETE /api/v1/signin":                      {"nobody", "client", "coadmin"},
	"POST /api/v1/signin/challenge":              {"nobody", "client", "coadmin"},
	"GET /api/v1/packages":                       {"client", "coadmin"},
	"GET /api/v1/requests":                       {"client", "coadmin"},
	"POST /api/v1/requests":                      {"client"},
	"GET /api/v1/requests/{request_id}":          {"client", "coadmin"},
	"POST /api/v1/requests/{request_id}/decline": {"client", "coadmin"},
	"POST /api/v1/requests/{request_id}/approve": {"coadmin"},
	"GET /api/v1/accesses":                       {"client", "coadmin"},
	"POST /api/v1/accesses/end":                  {"coadmin"},
	"POST /api/v1/accesses/{access}/end":         {"client", "coadmin"},
	"GET /api/v1/accesses/{access}/login":        {"client"},
	"GET /api/v1/drivers":                        {"coadmin"},
	"GET /api/v1/drivers/{driver}/key":           {"coadmin"},
	"GET /api/v1/services":                       {"coadmin"},
	"POST /api/v1/services":                      {"coadmin"},
	"POST /api/v1/services/{service}/check":      {"coadmin"},
	"POST /api/v1/packages":                      {"coadmin"},
	"PUT /api/v1/packages/{package}":             {"coadmin"},
	"DELETE /api/v1/packages/{package}":          {"coadmin"},
	"GET /api/v1/log":                            {"coadmin"},
	"GET /api/v1/standing":                       {"coadmin"},
}

// body is one that gets past the check of its form.
func body(op string) any {
	switch {
	case strings.HasSuffix(op, "/coadmins") || strings.HasSuffix(op, "{coadmin}"):
		return vaultgen.CoadminWrite{Name: "x"}
	case strings.HasPrefix(op, "GET ") || strings.HasPrefix(op, "DELETE "):
		return nil
	}
	return map[string]any{}
}

func TestWhoReachesWhat(t *testing.T) {
	s := newSite(t)
	s.setUp()
	client := s.confirmed("POST", "/api/v1/clients", vaultgen.ClientAdd{Name: "AIPM"})
	all := vaultgen.CoadminRights{Offer: true, AddServices: true, Grant: &vaultgen.GrantRight{Clients: []string{"*"}, Projects: []string{"*"}, Services: []string{"*"}, MaxHours: 100, PerDay: 100}}
	coadmin := s.confirmed("POST", "/api/v1/coadmins", vaultgen.CoadminWrite{Name: "Helper", Rights: all})
	nobody := *s
	nobody.cookie = nil
	callers := map[string]*site{"nobody": &nobody, "client": s.as(*client.Key), "coadmin": s.as(*coadmin.Key)}
	known := operations(t)
	for op := range reaches {
		if !slices.Contains(known, op) {
			t.Errorf("%s is not in the contract", op)
		}
	}
	for _, op := range known {
		method, path, _ := strings.Cut(op, " ")
		path = regexp.MustCompile(`\{[^}]+\}`).ReplaceAllString(path, "not_there")
		if strings.HasSuffix(path, "/key") {
			path += "?address=x"
		}
		for who, c := range callers {
			a := c.send(method, path, body(op))
			may := slices.Contains(reaches[op], who)
			if refused := a.StatusCode == 403 && strings.Contains(a.body, `"forbidden"`); !may && !refused {
				t.Errorf("%s: %s gets %d %s", op, who, a.StatusCode, strings.TrimSpace(a.body))
			} else if may && refused && op != "POST /api/v1/setup" && op != "POST /api/v1/unlock" && op != "POST /api/v1/signin" {
				t.Errorf("%s: %s should get further than %s", op, who, strings.TrimSpace(a.body))
			}
			if a.StatusCode >= 500 {
				t.Errorf("%s: %s: %d %s", op, who, a.StatusCode, a.body)
			}
			if strings.Contains(a.body, `"challenge"`) && who != "nobody" && op != "POST /api/v1/signin/challenge" {
				t.Errorf("%s: %s is asked to confirm, which only the owner is", op, who)
			}
		}
	}
}

func TestOtherSitesReachNothing(t *testing.T) {
	s := newSite(t)
	s.setUp()
	for name, h := range map[string]http.Header{
		"another site":            {"Origin": {"https://evil.example.com"}},
		"a sibling":               {"Origin": {"https://other.example.com"}},
		"the same host unsafe":    {"Origin": {"http://vault.example.com"}},
		"no origin at all":        {"Origin": {""}},
		"a page without one":      {"Origin": {"null"}},
		"a form of another place": {"Origin": {"https://evil.example.com"}, "Content-Type": {"text/plain"}},
	} {
		one := *s
		one.header = h
		if a := one.send("POST", "/api/v1/lock", nil); a.StatusCode != 403 {
			t.Errorf("%s: %d", name, a.StatusCode)
		}
	}
	one := *s
	one.header = http.Header{"Origin": {"https://evil.example.com"}}
	if a := one.send("GET", "/api/v1/services", nil); a.StatusCode != 403 {
		t.Errorf("reading from another site: %d", a.StatusCode)
	}
	one = *s
	one.host = "evil.example.com"
	for _, path := range []string{"/api/v1/services", "/api/v1/state", "/"} {
		if a := one.send("GET", path, nil); a.StatusCode != 403 {
			t.Errorf("under another name: %s %d", path, a.StatusCode)
		}
	}
	s.want(200, "GET", "/api/v1/services", nil)

	// A wrong key is refused, and the cookie beside it does not count instead.
	one = *s
	one.header = http.Header{"Authorization": {"Bearer aipm_vault_wrong"}}
	if a := one.send("GET", "/api/v1/services", nil); a.StatusCode != 401 {
		t.Errorf("a wrong key: %d", a.StatusCode)
	}
}

func TestThePageAndItsHeaders(t *testing.T) {
	s := newSite(t)
	a := s.want(200, "GET", "/", nil)
	if !strings.Contains(a.body, "<title>Vault</title>") {
		t.Errorf("the vault shows its own page: %s", a.body)
	}
	csp := a.Header.Get("Content-Security-Policy")
	for _, must := range []string{"default-src 'none'", "script-src 'self';", "connect-src 'self'", "frame-ancestors 'none'", "form-action 'none'", "base-uri 'none'"} {
		if !strings.Contains(csp+";", must) {
			t.Errorf("the policy has no %q: %s", must, csp)
		}
	}
	for name, want := range map[string]string{"X-Content-Type-Options": "nosniff", "Referrer-Policy": "no-referrer", "Cache-Control": "no-store",
		"Strict-Transport-Security": "max-age=31536000", "Cross-Origin-Opener-Policy": "same-origin", "Cross-Origin-Resource-Policy": "same-origin"} {
		if got := a.Header.Get(name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	if a := s.want(200, "GET", "/requests", nil); !strings.Contains(a.body, "<title>Vault</title>") {
		t.Error("a link into the page works")
	}
	if a := s.want(200, "GET", "/assets/vault-abc.js", nil); !strings.Contains(a.Header.Get("Cache-Control"), "immutable") || !strings.Contains(a.Header.Get("Content-Type"), "javascript") {
		t.Errorf("a file of the page: %v", a.Header)
	}
	s.want(404, "GET", "/assets/none.js", nil)
	if a := s.want(200, "GET", "/index.html", nil); strings.Contains(a.body, "AIPM") {
		t.Error("the page of AIPM is not served here")
	}
	if a := s.want(200, "GET", "/api/vault.yaml", nil); !strings.Contains(a.body, "AIPM Vault API") {
		t.Error("the contract")
	}
	s.want(404, "GET", "/api/v1/nothing", nil)
}

func TestWhatCannotBeRead(t *testing.T) {
	s := newSite(t)
	s.setUp()
	big := vaultgen.Unlock{Passphrase: strings.Repeat("x", 300_000)}
	if a := s.send("POST", "/api/v1/unlock", big); a.StatusCode != 400 && a.StatusCode != 413 {
		t.Errorf("a very long body: %d", a.StatusCode)
	}
	r, _ := http.NewRequest("POST", s.srv.URL+"/api/v1/unlock", strings.NewReader("{no json"))
	r.Host = s.host
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if res.StatusCode != 400 || strings.Contains(string(raw), "no json") {
		t.Errorf("what is no JSON: %d %s", res.StatusCode, raw)
	}
}

// The clean-up runs by itself while the server does.
func TestTheServerEndsWhatHasRunOut(t *testing.T) {
	now := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	ticks := 0
	v, err := vault.Open(vault.Options{Dir: t.TempDir(), Origin: origin, FastKDF: true, Now: func() time.Time { ticks++; return now }})
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	srv := New(v, nil, Options{Every: 5 * time.Millisecond})
	ctx, stop := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer stop()
	srv.Run(ctx)
	if ticks < 3 {
		t.Errorf("it looked %d times", ticks)
	}
}

// Between a start and its first opening the vault knows nobody. It says so, and refuses no key.
func TestBeforeTheVaultIsOpenedAgain(t *testing.T) {
	s := newSite(t)
	s.setUp()
	client := s.confirmed("POST", "/api/v1/clients", vaultgen.ClientAdd{Name: "AIPM"})
	s.restart()
	aipm := s.as(*client.Key)
	for _, path := range []string{"/api/v1/me", "/api/v1/packages", "/api/v1/requests"} {
		if a := aipm.send("GET", path, nil); a.StatusCode != 423 || !strings.Contains(a.body, "not opened since it was started") {
			t.Errorf("%s: %d %s", path, a.StatusCode, a.body)
		}
	}
	s.cookie = nil
	var c vaultgen.Challenge
	s.want(200, "POST", "/api/v1/signin/challenge", nil).into(t, &c)
	for _, one := range s.want(204, "POST", "/api/v1/signin", s.phone.Sign(c)).Cookies() {
		s.cookie = one
	}
	var me vaultgen.Me
	s.want(200, "GET", "/api/v1/me", nil).into(t, &me)
	if me.Role != vaultgen.RoleOwner || me.SavedAt == nil || time.Since(*me.SavedAt) > time.Minute {
		t.Errorf("the owner reads when it was last written: %+v", me)
	}
	s.want(423, "GET", "/api/v1/services", nil)
	s.want(423, "GET", "/api/v1/log", nil)
	s.want(204, "POST", "/api/v1/unlock", vaultgen.Unlock{Passphrase: phrase})
	s.want(200, "GET", "/api/v1/services", nil)
	aipm.want(200, "GET", "/api/v1/me", nil)
	s.as("aipm_vault_other").want(401, "GET", "/api/v1/me", nil)

	// The audit log has each line of the vault's log once, also over a start.
	time.Sleep(100 * time.Millisecond)
	files, _ := filepath.Glob(filepath.Join(s.logs, "*.jsonl"))
	raw, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, words := range []string{"The vault was set up", "AIPM server “AIPM” let in", "The vault was opened with its passphrase"} {
		if n := strings.Count(string(raw), words); n != 1 {
			t.Errorf("%q stands there %d times", words, n)
		}
	}
}

// Whoever reaches the vault can send requests without end. That must not fill the disk.
func TestStrangersDoNotFillTheAuditLog(t *testing.T) {
	s := newSite(t)
	s.setUp()
	client := s.confirmed("POST", "/api/v1/clients", vaultgen.ClientAdd{Name: "AIPM"})
	lines := func(words string) (n int) {
		raw, err := os.ReadFile(filepath.Join(s.logs, "audit-"+time.Now().Format("20060102")+".jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		return strings.Count(string(raw), words)
	}
	h := s.srv.Config.Handler
	for range mostStrangers + 500 {
		r := httptest.NewRequest("GET", "/api/v1/services", nil)
		r.Host = s.host
		r.Header.Set("X-Forwarded-For", strings.Repeat("x", 300))
		h.ServeHTTP(httptest.NewRecorder(), r)
	}
	if n := lines("/api/v1/services"); n > mostStrangers || n < mostStrangers/2 {
		t.Errorf("%d lines about strangers", n)
	}
	if n := lines("left_out"); n != 1 {
		t.Errorf("%d lines say that some are left out", n)
	}
	s.as(*client.Key).want(200, "GET", "/api/v1/packages", nil)
	if lines("/api/v1/packages") != 1 {
		t.Error("what somebody known does is not written down any more")
	}
	some := crowd{most: mostStrangers}
	at := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	total, counted := 0, 0
	for range 3 * mostStrangers {
		at = at.Add(2 * time.Second)
		line, left := some.writes(at)
		if line {
			total++
		}
		counted += left
	}
	if at.Day() != 28 || total != mostStrangers || counted == 0 || total+counted+some.left != 3*mostStrangers {
		t.Errorf("%d have their line, %d are counted, %d will be", total, counted, some.left)
	}
	if line, _ := some.writes(at.AddDate(0, 0, 1)); !line {
		t.Error("the next day")
	}
}

// A key that was taken away from a co-admin's machine must not fill the disk either.
func TestAKeyDoesNotFillTheAuditLog(t *testing.T) {
	s := newSite(t)
	s.setUp()
	first, second := s.confirmed("POST", "/api/v1/clients", vaultgen.ClientAdd{Name: "AIPM"}), s.confirmed("POST", "/api/v1/clients", vaultgen.ClientAdd{Name: "Other"})
	lines := func(words string) int {
		raw, err := os.ReadFile(filepath.Join(s.logs, "audit-"+time.Now().Format("20060102")+".jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		return strings.Count(string(raw), words)
	}
	s.as(*first.Key).want(200, "GET", "/api/v1/packages", nil)
	s.server.mu.Lock()
	of := s.server.crowds[first.Id]
	if of == nil || of.most != mostOfOne || of.written != 1 {
		t.Fatalf("%+v", of)
	}
	of.written = mostOfOne - 1
	s.server.mu.Unlock()
	for range 5 {
		s.as(*first.Key).want(200, "GET", "/api/v1/packages", nil)
	}
	if n := lines("/api/v1/packages"); n != 2 {
		t.Errorf("%d lines", n)
	}
	if lines(`"event":"too_many"`) != 1 || lines("came from AIPM") != 1 {
		t.Error("the log does not say that some are left out, and whose")
	}
	s.as(*second.Key).want(200, "GET", "/api/v1/packages", nil)
	if n := lines("/api/v1/packages"); n != 3 {
		t.Error("the others have their lines")
	}
}
