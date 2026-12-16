package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/7c/aipm/internal/core"
	"github.com/7c/aipm/internal/httpapi"
)

func TestServeAddressRules(t *testing.T) {
	cases := []struct {
		name     string
		addr     string
		flags    map[string][]string
		wantErr  string
		wantAuth bool
		wantTLS  bool
		wantWarn string

		wantPublic string
	}{
		{name: "local default", addr: "127.0.0.1:7717"},
		{name: "localhost", addr: "localhost:7717"},
		{name: "local with credentials asked for", addr: "127.0.0.1:7717", flags: map[string][]string{"auth": {"true"}}, wantAuth: true},
		{name: "another machine may reach it, no TLS", addr: "0.0.0.0:7717", wantErr: "--tls-cert"},
		{name: "the refusal also names the way out", addr: "192.168.1.5:7717", wantErr: "--plain-http"},
		{name: "plain HTTP on purpose", addr: "0.0.0.0:7717", flags: map[string][]string{"plain-http": {"true"}}, wantAuth: true, wantWarn: "clear text"},
		{name: "TLS", addr: "0.0.0.0:7717", flags: map[string][]string{"tls-cert": {"c.pem"}, "tls-key": {"k.pem"}}, wantAuth: true, wantTLS: true},
		{name: "local TLS still asks for credentials", addr: "127.0.0.1:7717", flags: map[string][]string{"tls-cert": {"c.pem"}, "tls-key": {"k.pem"}}, wantAuth: true, wantTLS: true},
		{name: "certificate without key", addr: "0.0.0.0:7717", flags: map[string][]string{"tls-cert": {"c.pem"}}, wantErr: "--tls-key"},
		{name: "key without certificate", addr: "127.0.0.1:7717", flags: map[string][]string{"tls-key": {"k.pem"}}, wantErr: "--tls-cert"},
		{name: "not an address", addr: "7717", wantErr: "host:port"},
		// An on/off flag that is turned off is off: --plain-http=false must not start plain HTTP.
		{name: "plain HTTP turned off", addr: "0.0.0.0:7717", flags: map[string][]string{"plain-http": {"false"}}, wantErr: "--tls-cert"},
		{name: "plain HTTP turned off with 0", addr: "0.0.0.0:7717", flags: map[string][]string{"plain-http": {"0"}}, wantErr: "--tls-cert"},
		{name: "plain HTTP turned on in so many words", addr: "0.0.0.0:7717", flags: map[string][]string{"plain-http": {"true"}}, wantAuth: true, wantWarn: "clear text"},
		{name: "the last one counts", addr: "0.0.0.0:7717", flags: map[string][]string{"plain-http": {"true", "false"}}, wantErr: "--tls-cert"},
		{name: "plain HTTP neither on nor off", addr: "0.0.0.0:7717", flags: map[string][]string{"plain-http": {"maybe"}}, wantErr: "--plain-http"},
		{name: "credentials turned off locally", addr: "127.0.0.1:7717", flags: map[string][]string{"auth": {"false"}}},
		{name: "credentials cannot be turned off for other machines", addr: "0.0.0.0:7717",
			flags: map[string][]string{"auth": {"false"}, "plain-http": {"true"}}, wantAuth: true, wantWarn: "clear text"},
		// A public address means others reach it through something in front, so it asks for credentials.
		{name: "a public address", addr: "127.0.0.1:7717", flags: map[string][]string{"public-url": {"https://AIPM.example.com/"}},
			wantAuth: true, wantPublic: "https://aipm.example.com"},
		{name: "a public address that is none", addr: "127.0.0.1:7717", flags: map[string][]string{"public-url": {"aipm.example.com"}}, wantErr: "--public-url"},
		// As a start script writes it whose $HOST is not set.
		{name: "a public address without a host", addr: "127.0.0.1:7717", flags: map[string][]string{"public-url": {"https://:8443"}}, wantErr: "not a server address"},
		// AIPM answers at the root of an address only: its pages load /assets/... from there.
		{name: "a public address with a path", addr: "127.0.0.1:7717", flags: map[string][]string{"public-url": {"https://example.com/aipm"}}, wantErr: "path"},
	}
	for _, c := range cases {
		cfg, err := planServe(c.addr, c.flags)
		if c.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Errorf("%s: want an error naming %q, got %v", c.name, c.wantErr, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if cfg.Auth != c.wantAuth || (cfg.Cert != "") != c.wantTLS {
			t.Errorf("%s: auth=%v tls=%v, want auth=%v tls=%v", c.name, cfg.Auth, cfg.Cert != "", c.wantAuth, c.wantTLS)
		}
		if cfg.PublicURL != c.wantPublic {
			t.Errorf("%s: public address %q, want %q", c.name, cfg.PublicURL, c.wantPublic)
		}
		if warned := strings.Join(cfg.Warnings, " "); (c.wantWarn == "") != (warned == "") || !strings.Contains(warned, c.wantWarn) {
			t.Errorf("%s: warnings %q, want %q", c.name, warned, c.wantWarn)
		}
	}
}

// `aipm serve` with an on/off flag turned off, in either spelling, must not start plain HTTP
// on an address other machines reach. The data directory is a file, so a server that
// wrongly gets past the address rules fails before it listens.
func TestServeRefusesPlainHTTPThatWasTurnedOff(t *testing.T) {
	notADir := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(notADir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		args []string
		code int
		want string
	}{
		{[]string{"--plain-http=false"}, 1, "--tls-cert"},
		{[]string{"--plain-http", "false"}, 2, `"false"`},
		{[]string{"--plain-http=nope"}, 1, "--plain-http"},
	}
	for _, c := range cases {
		var out, errb bytes.Buffer
		args := append([]string{"serve", "--addr", "0.0.0.0:0", "--data", notADir, "--logs", t.TempDir()}, c.args...)
		code := Run(Env{Args: args, Stdout: &out, Stderr: &errb, Cwd: t.TempDir(), Version: "test",
			Getenv: func(string) string { return "" }})
		if code != c.code || !strings.Contains(errb.String(), c.want) {
			t.Errorf("serve %v: exit %d %q, want exit %d naming %s", c.args, code, errb.String(), c.code, c.want)
		}
	}
}

// remoteFixture is a server in remote mode with its data directory, as `aipm serve --auth` runs it.
type remoteFixture struct {
	t     *testing.T
	svc   *core.Service
	url   string
	data  string // the server's data directory (holds the admin token)
	admin string
	dir   string // a project directory on the "other machine"
	home  string // AIPM_HOME on the "other machine"
	ca    string // with TLS: the server's certificate as a PEM file
}

func newRemoteFixture(t *testing.T) *remoteFixture {
	return startRemoteFixture(t, false, httpapi.Options{Auth: true})
}

// newRemoteFixtureTLS is the same server over TLS with a certificate clients do not know.
func newRemoteFixtureTLS(t *testing.T) *remoteFixture {
	return startRemoteFixture(t, true, httpapi.Options{Auth: true})
}

func startRemoteFixture(t *testing.T, withTLS bool, opts httpapi.Options) *remoteFixture {
	t.Helper()
	data := t.TempDir()
	svc, err := core.Open(core.Options{DataDir: data, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	admin, err := adminToken(data)
	if err != nil {
		t.Fatal(err)
	}
	var root http.Handler
	opts.AdminToken = admin
	opts.Extra = func(mux *http.ServeMux) { MountMCP(mux, "test", func() http.Handler { return root }) }
	root = httpapi.New(svc, nil, opts).Handler()
	hs := httptest.NewUnstartedServer(root)
	ca := ""
	if withTLS {
		hs.StartTLS()
		ca = filepath.Join(t.TempDir(), "server-cert.pem")
		if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: hs.Certificate().Raw}), 0o600); err != nil {
			t.Fatal(err)
		}
	} else {
		hs.Start()
	}
	t.Cleanup(func() {
		hs.CloseClientConnections()
		hs.Close()
		svc.Close()
	})
	dir := filepath.Join(t.TempDir(), "shop")
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	return &remoteFixture{t: t, svc: svc, url: hs.URL, data: data, admin: admin, dir: dir, home: t.TempDir(), ca: ca}
}

// A server reached through an SSH tunnel has a loopback address, yet it is not this
// machine's server: the admin token of this machine must not go there.
func TestTheLocalAdminTokenNeverGoesToTheSavedServer(t *testing.T) {
	f := newRemoteFixture(t)
	made, _ := f.svc.CreateAgentToken(context.Background(), "tunnelled laptop")
	// This machine runs a server of its own too, so its AIPM directory holds an admin token.
	localAdmin, err := adminToken(f.home)
	if err != nil {
		t.Fatal(err)
	}
	target, _ := url.Parse(f.url)
	proxy := httputil.NewSingleHostReverseProxy(target)
	var mu sync.Mutex
	var sent []string
	tunnel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		sent = append(sent, r.Header.Get("Authorization"))
		mu.Unlock()
		r.Host = target.Host
		proxy.ServeHTTP(w, r)
	}))
	defer tunnel.Close()

	away := map[string]string{"AIPM_HOME": f.home}
	if code, _, errOut := f.run(away, "", "connect", tunnel.URL, "--token", *made.Token); code != 0 {
		t.Fatalf("connect through the tunnel: %d %q", code, errOut)
	}
	f.run(away, "", "token", "list")
	f.run(away, "", "token", "add", "another one")
	mu.Lock()
	seen := append([]string(nil), sent...)
	mu.Unlock()
	if len(seen) < 3 {
		t.Fatalf("the tunnel was not used: %v", seen)
	}
	for _, auth := range seen {
		if strings.Contains(auth, localAdmin) {
			t.Fatal("the admin token of this machine was sent to the server saved with aipm connect")
		}
	}
	// The admin token of that server, given on purpose, still works there.
	if code, _, errOut := f.run(map[string]string{"AIPM_HOME": f.home, "AIPM_TOKEN": f.admin}, "", "token", "list"); code != 0 {
		t.Fatalf("token list with that server's admin token: %d %q", code, errOut)
	}
}

// Connecting again with a new token, without --ca, must leave a connection that works: the
// check and every later command use the same certificate.
func TestConnectingAgainKeepsTheCertificateToTrust(t *testing.T) {
	f := newRemoteFixtureTLS(t)
	ctx := context.Background()
	one, _ := f.svc.CreateAgentToken(ctx, "laptop one")
	two, _ := f.svc.CreateAgentToken(ctx, "laptop two")
	away := map[string]string{"AIPM_HOME": f.home}

	if code, _, _ := f.run(away, "", "connect", f.url, "--token", *one.Token); code != 1 {
		t.Fatalf("a certificate nobody said to trust must be refused: %d", code)
	}
	if code, _, errOut := f.run(away, "", "connect", f.url, "--token", *one.Token, "--ca", f.ca); code != 0 {
		t.Fatalf("connect with the certificate: %d %q", code, errOut)
	}

	// The token is replaced; the certificate is the same as before.
	code, out, errOut := f.run(away, "", "connect", f.url, "--token", *two.Token)
	if code != 0 || !strings.Contains(out, "laptop two") {
		t.Fatalf("connect again without --ca: %d %q %q", code, out, errOut)
	}
	if code, _, errOut := f.run(away, "", "project", "--name", "Shop"); code != 0 {
		t.Fatalf("connect said %q, yet the next command fails: %q", out, errOut)
	}
	var saved remoteConfig
	raw, _ := os.ReadFile(filepath.Join(f.home, "remote.json"))
	if json.Unmarshal(raw, &saved) != nil || saved.CA != f.ca || saved.Token != *two.Token {
		t.Fatalf("saved connection: %s", raw)
	}

	// AIPM_CA counts like --ca (as AIPM_TOKEN counts like --token), and is saved.
	home := t.TempDir()
	if code, _, errOut := f.run(map[string]string{"AIPM_HOME": home, "AIPM_CA": f.ca}, "", "connect", f.url, "--token", *one.Token); code != 0 {
		t.Fatalf("connect with AIPM_CA: %d %q", code, errOut)
	}
	if code, _, errOut := f.run(map[string]string{"AIPM_HOME": home}, "", "status"); code != 0 {
		t.Fatalf("after connecting with AIPM_CA, without it: %d %q", code, errOut)
	}
}

// run executes the CLI with exactly the given environment.
func (f *remoteFixture) run(env map[string]string, stdin string, args ...string) (int, string, string) {
	f.t.Helper()
	var out, errb bytes.Buffer
	full := map[string]string{"CLAUDE_CODE_SESSION_ID": "abc", "USER": "tester"}
	for k, v := range env {
		full[k] = v
	}
	code := Run(Env{Args: args, Stdin: strings.NewReader(stdin), Stdout: &out, Stderr: &errb, Cwd: f.dir,
		Getenv: func(k string) string { return full[k] }, Version: "test", LookPath: nowhere})
	return code, out.String(), errb.String()
}

func TestAnAgentOnAnotherMachineConnectsWithAToken(t *testing.T) {
	f := newRemoteFixture(t)
	made, err := f.svc.CreateAgentToken(context.Background(), "build1 claude")
	if err != nil {
		t.Fatal(err)
	}
	token := *made.Token
	away := map[string]string{"AIPM_HOME": f.home}

	// Without credentials the refusal says what to do.
	code, _, errOut := f.run(map[string]string{"AIPM_URL": f.url, "AIPM_HOME": f.home}, "", "project", "--name", "Shop")
	if code != 1 || !strings.Contains(errOut, "aipm connect") {
		t.Fatalf("no token: %d %q", code, errOut)
	}

	// A wrong token is refused and nothing is saved.
	code, _, errOut = f.run(away, "", "connect", f.url, "--token", "aipm_"+strings.Repeat("0", 48))
	if code != 1 || !strings.Contains(errOut, "token") {
		t.Fatalf("connect with a wrong token: %d %q", code, errOut)
	}
	saved := filepath.Join(f.home, "remote.json")
	if _, err := os.Stat(saved); err == nil {
		t.Fatal("a refused connection was saved")
	}
	// So is an address nothing answers on.
	if code, _, _ = f.run(away, "", "connect", "http://127.0.0.1:1", "--token", token); code != 1 {
		t.Fatalf("connect to a dead address: %d", code)
	}

	// The right token is checked against the server, then saved for this machine.
	code, out, errOut := f.run(away, "", "connect", f.url+"/", "--token", token)
	if code != 0 || !strings.Contains(out, "build1 claude") || !strings.Contains(out, f.url) {
		t.Fatalf("connect: %d %q %q", code, out, errOut)
	}
	if strings.Contains(out, token) {
		t.Fatal("connect prints the token")
	}
	info, err := os.Stat(saved)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the connection must be saved readable by the owner only: %v %v", info, err)
	}
	var cfg map[string]string
	raw, _ := os.ReadFile(saved)
	if json.Unmarshal(raw, &cfg) != nil || cfg["url"] != f.url || cfg["token"] != token {
		t.Fatalf("saved connection: %s", raw)
	}

	// From now on every command on this machine finds the server and is let in.
	code, out, errOut = f.run(away, "", "project", "--name", "Shop")
	handle := regexp.MustCompile(`0x[0-9a-f]{3,4}`).FindString(out)
	if code != 0 || handle == "" || !strings.Contains(out, f.url+"/p/"+handle) {
		t.Fatalf("project through the saved connection: %d %q %q", code, out, errOut)
	}
	if code, out, _ = f.run(away, "", "connect"); code != 0 || !strings.Contains(out, f.url) || !strings.Contains(out, "build1 claude") || strings.Contains(out, token) {
		t.Fatalf("connect without arguments shows the connection: %d %q", code, out)
	}
	// The hook pipe uses it too.
	payload := `{"hook_event_name":"SessionStart","session_id":"abc","cwd":"` + f.dir + `"}`
	if code, out, _ = f.run(away, payload, "hook", "claude"); code != 0 || !strings.Contains(out, handle) {
		t.Fatalf("hook through the saved connection: %d %q", code, out)
	}
	// The token can also come from the token piped in, and from the environment.
	if code, _, errOut = f.run(map[string]string{"AIPM_HOME": t.TempDir()}, token+"\n", "connect", f.url); code != 0 {
		t.Fatalf("connect with the token on stdin: %d %q", code, errOut)
	}
	if code, _, errOut = f.run(map[string]string{"AIPM_URL": f.url, "AIPM_TOKEN": token, "AIPM_HOME": t.TempDir()}, "", "status"); code != 0 {
		t.Fatalf("AIPM_URL with AIPM_TOKEN: %d %q", code, errOut)
	}

	// The saved token only ever goes to the server it was saved for.
	var got []string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Header.Get("Authorization"))
		http.Error(w, `{"error":{"code":"not_found","message":"nothing here"}}`, 404)
	}))
	defer other.Close()
	f.run(map[string]string{"AIPM_URL": other.URL, "AIPM_HOME": f.home}, "", "status")
	if len(got) == 0 {
		t.Fatal("the other server was never asked")
	}
	for _, auth := range got {
		if auth != "" {
			t.Fatalf("the saved token was sent to another server: %q", auth)
		}
	}

	// An agent token does not make the CLI the human.
	if code, _, errOut = f.run(away, "", "token", "list"); code != 1 || !strings.Contains(errOut, "human") {
		t.Fatalf("token list as an agent: %d %q", code, errOut)
	}

	if code, out, _ = f.run(away, "", "disconnect"); code != 0 || !strings.Contains(out, f.url) {
		t.Fatalf("disconnect: %d %q", code, out)
	}
	if _, err := os.Stat(saved); err == nil {
		t.Fatal("disconnect left the saved connection behind")
	}
	if code, out, _ = f.run(away, "", "connect"); code != 0 || !strings.Contains(out, "not connected") {
		t.Fatalf("connect without arguments when not connected: %d %q", code, out)
	}
}

func TestTheHumanManagesAgentTokensFromTheServerMachine(t *testing.T) {
	f := newRemoteFixture(t)
	// On the server machine the CLI finds the admin token in the data directory.
	server := map[string]string{"AIPM_URL": f.url, "AIPM_HOME": f.data}

	code, out, errOut := f.run(server, "", "token", "add", "build1", "claude")
	token := regexp.MustCompile(`aipm_[0-9a-f]{40,}`).FindString(out)
	if code != 0 || token == "" || !strings.Contains(out, "build1 claude") || !strings.Contains(out, "aipm connect "+f.url) {
		t.Fatalf("token add: %d %q %q", code, out, errOut)
	}
	if strings.Contains(out, f.admin) {
		t.Fatal("token add prints the admin token")
	}
	if code, _, _ = f.run(server, "", "token", "add"); code != 2 {
		t.Fatalf("token add without a name is a usage error, got %d", code)
	}

	code, out, _ = f.run(server, "", "token", "list")
	id := regexp.MustCompile(`tok_[a-z0-9]+`).FindString(out)
	if code != 0 || id == "" || !strings.Contains(out, "build1 claude") || !strings.Contains(out, "never used") || strings.Contains(out, token) {
		t.Fatalf("token list: %d %q", code, out)
	}
	var list []map[string]any
	if code, out, _ = f.run(server, "", "token", "list", "--json"); code != 0 || json.Unmarshal([]byte(out), &list) != nil || len(list) != 1 || list[0]["id"] != id {
		t.Fatalf("token list --json: %d %q", code, out)
	}

	// The new token works for an agent elsewhere.
	if code, _, errOut = f.run(map[string]string{"AIPM_URL": f.url, "AIPM_TOKEN": token, "AIPM_HOME": f.home}, "", "project", "--name", "Shop"); code != 0 {
		t.Fatalf("the new token is refused: %d %q", code, errOut)
	}
	if code, out, _ = f.run(server, "", "token", "list"); code != 0 || strings.Contains(out, "never used") {
		t.Fatalf("token list after use: %d %q", code, out)
	}

	if code, out, _ = f.run(server, "", "token", "revoke", id); code != 0 || !strings.Contains(out, "build1 claude") {
		t.Fatalf("token revoke: %d %q", code, out)
	}
	if code, _, _ = f.run(map[string]string{"AIPM_URL": f.url, "AIPM_TOKEN": token, "AIPM_HOME": f.home}, "", "status"); code != 1 {
		t.Fatalf("a revoked token still works: %d", code)
	}
	if code, _, _ = f.run(server, "", "token", "revoke", id); code != 1 {
		t.Fatalf("revoking twice: %d", code)
	}

	// Without arguments the command still says where the admin token is, never what it is.
	if code, out, _ = f.run(server, "", "token"); code != 0 || !strings.Contains(out, filepath.Join(f.data, "token")) || strings.Contains(out, f.admin) {
		t.Fatalf("token: %d %q", code, out)
	}
	// It also says how people and machines get in without copying a token.
	if !strings.Contains(out, "aipm login") || !strings.Contains(out, "aipm connect <address>") {
		t.Fatalf("token: %q", out)
	}
}

func TestAgentsOnTheServerMachineNeedNoSetup(t *testing.T) {
	f := newRemoteFixture(t)
	ctx := context.Background()

	// `aipm serve` in remote mode prepares one token for the agents of this machine.
	first, err := EnsureLocalAgentToken(ctx, f.svc, f.data)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(f.data, "agent-token")
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("local agent token file: %v %v", info, err)
	}
	if again, _ := EnsureLocalAgentToken(ctx, f.svc, f.data); again != first {
		t.Fatal("a restart must keep the local agent token")
	}
	if list, _ := f.svc.ListAgentTokens(ctx); len(list) != 1 {
		t.Fatalf("restarts must not pile up tokens: %d", len(list))
	}

	// The CLI on the same machine (same data directory, loopback address) uses it by itself.
	local := map[string]string{"AIPM_URL": f.url, "AIPM_HOME": f.data}
	if code, _, errOut := f.run(local, "", "project", "--name", "Shop"); code != 0 {
		t.Fatalf("local agent in remote mode: %d %q", code, errOut)
	}
	// It is never offered to a server somewhere else.
	if tok := localAgentToken(f.data, f.url); tok != first {
		t.Fatalf("the local agent token is not found for a loopback address: %q", tok)
	}
	for _, elsewhere := range []string{"http://aipm.example.test:7717", "https://10.0.0.8:7717", "not a url"} {
		if tok := localAgentToken(f.data, elsewhere); tok != "" {
			t.Fatalf("the local agent token is offered to %s", elsewhere)
		}
	}

	// A host name longer than a token's name may be, as machines in a cloud have it.
	cloud := newRemoteFixture(t)
	cloud.svc.Host = "ip-172-31-44-123.eu-central-1.compute.internal"
	if _, err := EnsureLocalAgentToken(ctx, cloud.svc, cloud.data); err != nil {
		t.Fatalf("a long host name: %v", err)
	}
	if list := cloud.tokens(); len(list) != 1 || !strings.HasPrefix(list[0].Name, "agents on this machine (ip-172-31-44-123.eu-central-1.") {
		t.Fatalf("the token of a machine with a long host name: %+v", list)
	}

	// If the human revokes it, the next start makes a new one.
	list, _ := f.svc.ListAgentTokens(ctx)
	if err := f.svc.RevokeAgentToken(ctx, list[0].Id); err != nil {
		t.Fatal(err)
	}
	renewed, err := EnsureLocalAgentToken(ctx, f.svc, f.data)
	if err != nil || renewed == first {
		t.Fatalf("a revoked local token must be replaced: %v", err)
	}
}

func TestMCPOverHTTPInRemoteModeForwardsTheCallersToken(t *testing.T) {
	f := newRemoteFixture(t)
	ctx := context.Background()
	made, _ := f.svc.CreateAgentToken(ctx, "build1 codex")

	connect := func(token string) (*mcp.ClientSession, error) {
		hc := &http.Client{Timeout: 10 * time.Second, Transport: headerTransport{"Authorization": "Bearer " + token}}
		return mcp.NewClient(&mcp.Implementation{Name: "remote", Version: "1"}, nil).
			Connect(ctx, &mcp.StreamableClientTransport{Endpoint: f.url + "/mcp", HTTPClient: hc}, nil)
	}
	if cs, err := connect("aipm_" + strings.Repeat("0", 48)); err == nil {
		cs.Close()
		t.Fatal("the MCP endpoint let a caller in without a valid token")
	}
	cs, err := connect(*made.Token)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	text, isErr := call(t, cs, "project_open", map[string]any{"location": "root@build1:/opt/remote", "name": "Remote"})
	if isErr || !strings.Contains(text, "root@build1:/opt/remote") {
		t.Fatalf("project_open with a token: %v %q", isErr, text)
	}
	// Links for the human point at the address the agent reached the server by.
	if !strings.Contains(text, f.url+"/p/0x") {
		t.Fatalf("the link for the human should use the server's address: %q", text)
	}
}

// A proxy on the server's own machine passes on the name people use: the connection comes from
// loopback, the Host does not. Credentials decide then, and in local mode nobody gets in so.
func TestMCPOverHTTPBehindAProxy(t *testing.T) {
	const initialize = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"remote","version":"1"}}}`
	ask := func(f *remoteFixture, token string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest("POST", f.url+"/mcp", strings.NewReader(initialize))
		req.Host = "aipm.example.com"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(body)
	}

	f := newRemoteFixture(t)
	made, _ := f.svc.CreateAgentToken(context.Background(), "build1 codex")
	if code, body := ask(f, *made.Token); code != 200 || !strings.Contains(body, "serverInfo") {
		t.Errorf("with a token: %d %s", code, body)
	}
	if code, body := ask(f, ""); code != 401 {
		t.Errorf("without a token: %d %s", code, body)
	}

	local := startRemoteFixture(t, false, httpapi.Options{Loopback: true})
	for _, token := range []string{"", local.admin} {
		if code, body := ask(local, token); code != 403 || !strings.Contains(body, "forbidden_host") {
			t.Errorf("a foreign Host in local mode: %d %s", code, body)
		}
	}
}

type headerTransport map[string]string

func (h headerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	for k, v := range h {
		r.Header.Set(k, v)
	}
	return http.DefaultTransport.RoundTrip(r)
}
