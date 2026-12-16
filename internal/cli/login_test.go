package cli

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/7c/aipm/internal/httpapi"
)

// On the server's own machine the CLI finds the admin token in the data directory.
func (f *remoteFixture) onServer() map[string]string {
	return map[string]string{"AIPM_URL": f.url, "AIPM_HOME": f.data}
}

func TestLoginPrintsALinkThatSignsOneBrowserIn(t *testing.T) {
	f := newRemoteFixture(t)
	code, out, errOut := f.run(f.onServer(), "", "login")
	link := regexp.MustCompile(`(?m)^\s*(http://\S+/#login=aipm_ask_[0-9a-f]{64})\s*$`).FindStringSubmatch(out)
	if code != 0 || link == nil || !strings.HasPrefix(link[1], f.url+"/#login=") {
		t.Fatalf("login should print the link alone on a line: %d %q %q", code, out, errOut)
	}
	// The link is for this machine only, so it also says how to use it from elsewhere.
	for _, want := range []string{"once", "10 minutes", "--public-url"} {
		if !strings.Contains(out, want) {
			t.Errorf("login should say %q:\n%s", want, out)
		}
	}
	if !saysTenMinutesFromNow(out) {
		t.Errorf("until when the link works:\n%s", out)
	}
	if strings.Contains(out, f.admin) {
		t.Fatal("login prints the admin token")
	}

	_, secret, _ := strings.Cut(link[1], "#login=")
	collect := func() *http.Response {
		res, err := http.Post(f.url+collectPath, "application/json", strings.NewReader(`{"secret":"`+secret+`"}`))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res
	}
	if res := collect(); res.StatusCode != 200 || len(res.Cookies()) != 1 {
		t.Fatalf("the link does not sign in: %d", res.StatusCode)
	}
	if res := collect(); res.StatusCode != 404 {
		t.Fatalf("the link works twice: %d", res.StatusCode)
	}
}

func TestLoginWithAPublicAddressAndForMachines(t *testing.T) {
	f := startRemoteFixture(t, false, httpapi.Options{Auth: true, PublicURL: "https://aipm.example.com"})
	code, out, errOut := f.run(f.onServer(), "", "login")
	if code != 0 || !strings.Contains(out, "https://aipm.example.com/#login=") || strings.Contains(out, "--public-url") {
		t.Fatalf("login: %d %q %q", code, out, errOut)
	}
	code, out, _ = f.run(f.onServer(), "", "login", "--json")
	var link struct {
		URL       string `json:"url"`
		ExpiresIn int    `json:"expires_in"`
	}
	if code != 0 || json.Unmarshal([]byte(out), &link) != nil || !strings.HasPrefix(link.URL, "https://aipm.example.com/#login=") || link.ExpiresIn < 590 {
		t.Fatalf("login --json: %d %q", code, out)
	}
}

func TestLoginWhereThereIsNobodyToSignIn(t *testing.T) {
	// The server asks for no credentials.
	f := startRemoteFixture(t, false, httpapi.Options{Loopback: true})
	if code, _, errOut := f.run(f.onServer(), "", "login"); code != 1 || !strings.Contains(errOut, "nobody needs to sign in") || !strings.Contains(errOut, f.url) {
		t.Fatalf("local mode: %d %q", code, errOut)
	}

	remote := newRemoteFixture(t)
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close()
	// Another machine: no admin token there, or no server.
	for name, env := range map[string]map[string]string{
		"no admin token":   {"AIPM_URL": remote.url, "AIPM_HOME": t.TempDir()},
		"no server at all": {"AIPM_URL": dead.URL, "AIPM_HOME": remote.data},
	} {
		code, _, errOut := remote.run(env, "", "login")
		if code != 1 || !strings.Contains(errOut, "runs on the server") || !strings.Contains(errOut, "aipm connect <address>") {
			t.Errorf("%s: %d %q", name, code, errOut)
		}
		if _, err := os.Stat(filepath.Join(env["AIPM_HOME"], "token")); name == "no admin token" && err == nil {
			t.Error("login made an admin token where there is no server")
		}
	}

	// The admin token of another data directory.
	other := t.TempDir()
	adminToken(other)
	if code, _, errOut := remote.run(map[string]string{"AIPM_URL": remote.url, "AIPM_HOME": other}, "", "login"); code != 1 || !strings.Contains(errOut, "--data") {
		t.Errorf("wrong admin token: %d %q", code, errOut)
	}
	if code, _, errOut := remote.run(map[string]string{"AIPM_URL": remote.url, "AIPM_HOME": other}, "", "login", "--data", remote.data); code != 0 {
		t.Errorf("login --data: %d %q", code, errOut)
	}
	// It is there but cannot be read, as for another user than the one AIPM runs as.
	closed := t.TempDir()
	os.Mkdir(filepath.Join(closed, "token"), 0o700)
	if code, _, errOut := remote.run(map[string]string{"AIPM_URL": remote.url, "AIPM_HOME": closed}, "", "login"); code != 1 ||
		!strings.Contains(errOut, "No admin token can be read in "+closed) || !strings.Contains(errOut, "as the user AIPM runs as") {
		t.Errorf("an admin token that cannot be read: %d %q", code, errOut)
	}
	older := remote.behind(func(w http.ResponseWriter, r *http.Request, _ http.Handler) bool {
		if r.URL.Path == "/api/v1/login-links" {
			jsonError(w, 404, "not_found", "no such API endpoint")
			return true
		}
		return false
	})
	if code, _, errOut := remote.run(map[string]string{"AIPM_URL": older.URL, "AIPM_HOME": remote.data}, "", "login"); code != 1 || !strings.Contains(errOut, "older") {
		t.Errorf("login at an older server: %d %q", code, errOut)
	}
	if code, _, errOut := remote.run(remote.onServer(), "", "login", "aipm.example.com"); code != 2 || !strings.Contains(errOut, "aipm connect aipm.example.com") {
		t.Errorf("login with an address: %d %q", code, errOut)
	}
}

// The admin token of this machine goes to this machine's server only: not to the
// server saved by `aipm connect`, also when a tunnel gives that a loopback address, and not
// to a server elsewhere that AIPM_URL names.
func TestLoginNeverSendsTheAdminTokenElsewhere(t *testing.T) {
	f := newRemoteFixture(t)
	localAdmin, err := adminToken(f.home)
	if err != nil {
		t.Fatal(err)
	}
	target, _ := url.Parse(f.url)
	proxy := httputil.NewSingleHostReverseProxy(target)
	var leaked atomic.Bool
	tunnel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.Header.Get("Authorization"), localAdmin) {
			leaked.Store(true)
		}
		proxy.ServeHTTP(w, r)
	}))
	defer tunnel.Close()
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(tunnel.URL, "http://"))
	for _, saved := range []string{tunnel.URL, "http://localhost:" + port, "https://[::1]:" + port} {
		if err := saveRemote(f.home, remoteConfig{URL: saved}); err != nil {
			t.Fatal(err)
		}
		code, _, errOut := f.run(map[string]string{"AIPM_HOME": f.home, "AIPM_URL": tunnel.URL}, "", "login")
		if code != 1 || !strings.Contains(errOut, "runs on the server") || !strings.Contains(errOut, saved) {
			t.Errorf("saved as %s: %d %q", saved, code, errOut)
		}
		f.run(map[string]string{"AIPM_HOME": f.home, "AIPM_URL": tunnel.URL}, "", "token", "list")
	}
	if leaked.Load() {
		t.Fatal("the admin token of this machine went to the server saved by aipm connect")
	}

	for env, want := range map[string]string{
		"": DefaultURL, "https://aipm.example.com": DefaultURL, "http://100.64.0.7:7717": DefaultURL, "nonsense": DefaultURL,
		"http://127.0.0.1:9000": "http://127.0.0.1:9000", "http://localhost:9000/": "http://localhost:9000", "https://[::1]:9000": "https://[::1]:9000",
	} {
		if got := loginBase(env); got != want {
			t.Errorf("AIPM_URL=%q: login talks to %s, want %s", env, got, want)
		}
	}
}

func TestTheLoginCommandForThisServer(t *testing.T) {
	// Who reads the line may have another home than the server, so its directory is always named.
	t.Setenv("HOME", "/home/me")
	env := map[string]string{}
	onPath := func(string) (string, error) { return "/usr/local/bin/aipm", nil }
	a := &app{Env: Env{Cwd: "/work", Executable: "/opt/my apps/aipm", LookPath: onPath, Getenv: func(k string) string { return env[k] }}}
	for _, c := range []struct{ addr, data, want string }{
		{"127.0.0.1:7717", "/home/me/.aipm", "aipm login --data /home/me/.aipm"},
		{"0.0.0.0:7717", "/home/me/.aipm", "aipm login --data /home/me/.aipm"},
		{"100.64.0.7:7717", "/srv/aipm", "aipm login --data /srv/aipm"},
		{"100.64.0.7:9000", "/home/me/.aipm", "AIPM_URL=http://127.0.0.1:9000 aipm login --data /home/me/.aipm"},
		{"[::1]:9000", "/home/me/.aipm", "AIPM_URL=http://[::1]:9000 aipm login --data /home/me/.aipm"},
		// It is typed in another shell, perhaps in another directory.
		{"127.0.0.1:7717", "data", "aipm login --data /work/data"},
		{"127.0.0.1:7717", "/Volumes/My Disk/aipm", "aipm login --data '/Volumes/My Disk/aipm'"},
		{"127.0.0.1:7717", "/srv/it's here", `aipm login --data '/srv/it'\''s here'`},
	} {
		if got := a.loginCommand(c.addr, c.data); got != c.want {
			t.Errorf("%s with %s: %q, want %q", c.addr, c.data, got, c.want)
		}
	}
	// A server told by its own environment where its data is: the human's shell does not know.
	env["AIPM_HOME"] = "/srv/aipm"
	if got := a.loginCommand("127.0.0.1:7717", a.home(nil)); got != "aipm login --data /srv/aipm" {
		t.Errorf("with AIPM_HOME: %q", got)
	}
	// Run from a checkout, say: "aipm" alone would not be found, so the line says where it is.
	a.LookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	if got, want := a.loginCommand("127.0.0.1:9000", "/srv/aipm"), "AIPM_URL=http://127.0.0.1:9000 '/opt/my apps/aipm' login --data /srv/aipm"; got != want {
		t.Errorf("with no aipm on the PATH: %q, want %q", got, want)
	}
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

// --public-url goes all the way from the command line into the links the server makes.
func TestServeKnowsItsPublicAddress(t *testing.T) {
	for _, way := range []string{"flag", "environment"} {
		f := newRemoteFixture(t) // only for its directories
		addr, data := freeAddr(t), t.TempDir()
		m := f.machine("serve", "--addr", addr, "--data", data, "--logs", t.TempDir(), "--auth")
		if way == "flag" {
			m.e.Args = append(m.e.Args, "--public-url", "https://AIPM.example.com/")
		} else {
			m.env["AIPM_PUBLIC_URL"] = "https://aipm.example.com"
		}
		m.start()
		eventually(t, "the server's banner", func() bool { return strings.Contains(m.out.String(), "ACTIVITY") })
		// The commands in the banner work as they stand: this server is not at the usual place.
		m.says("REMOTE MODE", "public address   https://aipm.example.com", "aipm connect https://aipm.example.com",
			"AIPM_URL=http://"+addr+" /opt/aipm/bin/aipm login --data "+data)

		var code int
		var out, errOut string
		eventually(t, "a sign-in link", func() bool {
			code, out, errOut = f.run(map[string]string{"AIPM_URL": "http://" + addr, "AIPM_HOME": data}, "", "login")
			return code == 0
		})
		if !strings.Contains(out, "https://aipm.example.com/#login=") {
			t.Fatalf("login: %d %q %q", code, out, errOut)
		}
		m.signals <- os.Interrupt
		m.ends(0)
	}

	f := newRemoteFixture(t)
	m := f.machine("serve", "--addr", freeAddr(t), "--data", t.TempDir(), "--logs", t.TempDir(), "--public-url", "aipm.example.com").start()
	m.ends(1)
	m.says("--public-url", "https://")
	m = f.machine("serve", "--addr", freeAddr(t), "--data", t.TempDir(), "--logs", t.TempDir())
	m.env["AIPM_PUBLIC_URL"] = "aipm.example.com"
	m.start().ends(1)
	m.says("AIPM_PUBLIC_URL", "https://")
}
