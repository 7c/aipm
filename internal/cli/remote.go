package cli

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/client"
	"github.com/7c/aipm/internal/core"
)

// Remote mode, seen from the command line.
//
// A server that other machines can reach asks every caller for credentials. The human signs
// in in the web UI with the admin token. Agents send an agent token:
//
//   - on another machine, `aipm connect <address>` asks the human for a token (pair.go), or
//     takes one made by hand, and saves it with the server's address in <home>/remote.json;
//     every later command, hook and MCP tool on that machine uses it;
//   - on the server's own machine nothing is needed: `aipm serve` keeps a token for local
//     agents in <data>/agent-token, and commands talking to a loopback address pick it up.
//
// A saved token only ever goes to the server it was saved for.

// serveConfig is what the address and flags of `aipm serve` amount to.
type serveConfig struct {
	Addr string
	// Auth is remote mode: every request needs credentials.
	Auth bool
	// Cert and Key turn on TLS when set.
	Cert, Key string
	// PublicURL is the address people reach the server by, when that is not Addr.
	PublicURL string
	Warnings  []string
}

func isLoopbackHost(host string) bool {
	host = strings.Trim(host, "[]")
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// planServe decides how the server may run. Reachable from other machines means credentials
// are asked for, and TLS unless plain HTTP is asked for on purpose.
func planServe(addr string, flags map[string][]string) (serveConfig, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return serveConfig{}, fmt.Errorf("--addr must be host:port: %w", err)
	}
	cfg := serveConfig{Addr: addr, Cert: first(flags, "tls-cert"), Key: first(flags, "tls-key")}
	if cfg.Cert != "" && cfg.Key == "" {
		return cfg, errors.New("--tls-cert needs --tls-key (the private key that belongs to the certificate)")
	}
	if cfg.Key != "" && cfg.Cert == "" {
		return cfg, errors.New("--tls-key needs --tls-cert (the certificate that belongs to the key)")
	}
	auth, err := onOff(flags, "auth")
	if err != nil {
		return cfg, err
	}
	plain, err := onOff(flags, "plain-http")
	if err != nil {
		return cfg, err
	}
	if public := first(flags, "public-url"); public != "" {
		if cfg.PublicURL, err = cleanURL(public); err != nil {
			return cfg, fmt.Errorf("--public-url (or AIPM_PUBLIC_URL): %w", err)
		}
		if u, err := url.Parse(cfg.PublicURL); err != nil || u.Path != "" {
			return cfg, fmt.Errorf("--public-url (or AIPM_PUBLIC_URL): %q has a path, but AIPM only works at the root of an address, "+
				"such as https://aipm.example.com", public)
		}
	}
	// A public address is one others use, through a proxy on this machine when Addr is local.
	local := isLoopbackHost(host)
	cfg.Auth = !local || cfg.Cert != "" || cfg.PublicURL != "" || auth
	if !local && cfg.Cert == "" {
		if !plain {
			return cfg, fmt.Errorf("%s can be reached from other machines, so tokens must not travel in clear text: "+
				"give a certificate with --tls-cert and --tls-key, or pass --plain-http if TLS is added in front "+
				"(a reverse proxy) or the network is private (a VPN, an SSH tunnel)", addr)
		}
		cfg.Warnings = append(cfg.Warnings, "plain HTTP on an address other machines can reach: tokens and everything else travel in clear text. "+
			"Only do this behind a TLS proxy or on a private network.")
	}
	return cfg, nil
}

// publicURLFromEnv lets AIPM_PUBLIC_URL stand in for --public-url.
func (a *app) publicURLFromEnv(flags map[string][]string) {
	if v := a.Getenv("AIPM_PUBLIC_URL"); v != "" && first(flags, "public-url") == "" {
		flags["public-url"] = []string{v}
	}
}

// selfURL is how the server's own machine reaches it.
func (c serveConfig) selfURL() string {
	host, port, _ := net.SplitHostPort(c.Addr)
	if ip := net.ParseIP(strings.Trim(host, "[]")); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}
	scheme := "http"
	if c.Cert != "" {
		scheme = "https"
	}
	return scheme + "://" + net.JoinHostPort(host, port)
}

// homeFromEnv is the AIPM directory as far as the environment says, or "" when it does not
// say (then no saved connection is looked for).
func homeFromEnv(getenv func(string) string) string {
	if v := getenv("AIPM_HOME"); v != "" {
		return v
	}
	for _, key := range []string{"HOME", "USERPROFILE"} {
		if v := getenv(key); v != "" {
			return filepath.Join(v, ".aipm")
		}
	}
	return ""
}

// remoteConfig is a saved connection to a server on another machine.
type remoteConfig struct {
	URL   string `json:"url"`
	Token string `json:"token"`
	// CA is a certificate file to trust for this server (for a self-signed certificate).
	CA string `json:"ca,omitempty"`
}

func remotePath(home string) string { return filepath.Join(home, "remote.json") }

func loadRemote(home string) (remoteConfig, bool) {
	var rc remoteConfig
	raw, err := os.ReadFile(remotePath(home))
	if err != nil || json.Unmarshal(raw, &rc) != nil || rc.URL == "" {
		return remoteConfig{}, false
	}
	return rc, true
}

// saveRemote replaces the saved connection in one step, so that a hook that reads it at the
// same moment, or a full disk, never finds half a file.
func saveRemote(home string, rc remoteConfig) error {
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	raw, _ := json.MarshalIndent(rc, "", "  ")
	f, err := os.CreateTemp(home, "remote-*.tmp") // readable by the owner only
	if err != nil {
		return err
	}
	_, err = f.Write(append(raw, '\n'))
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(f.Name(), remotePath(home))
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

// cleanURL is the one form server addresses are saved and compared in.
func cleanURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return "", fmt.Errorf("%q is not a server address such as https://aipm.example.com:7717", raw)
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host) + strings.TrimRight(u.Path, "/"), nil
}

func sameServer(a, b string) bool {
	x, errA := cleanURL(a)
	y, errB := cleanURL(b)
	return errA == nil && errB == nil && x == y
}

func localAgentTokenPath(dataDir string) string { return filepath.Join(dataDir, "agent-token") }

// localAgentToken is the token `aipm serve` keeps for agents on its own machine. It is only
// offered to a loopback address.
func localAgentToken(home, base string) string {
	u, err := url.Parse(base)
	if err != nil || !isLoopbackHost(u.Hostname()) {
		return ""
	}
	raw, err := os.ReadFile(localAgentTokenPath(home))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

// EnsureLocalAgentToken makes sure the data directory holds a working token for the agents
// of the server's own machine, so that turning remote mode on does not lock them out.
func EnsureLocalAgentToken(ctx context.Context, svc *core.Service, dataDir string) (string, error) {
	path := localAgentTokenPath(dataDir)
	if raw, err := os.ReadFile(path); err == nil {
		if value := strings.TrimSpace(string(raw)); value != "" {
			if _, ok := svc.AgentTokenName(ctx, value); ok {
				return value, nil
			}
		}
	}
	// The whole name must not be longer than the name of a token may be.
	host := []rune(svc.Host)
	host = host[:min(len(host), maxMachineName-len("agents on this machine ()"))]
	made, err := svc.CreateAgentToken(ctx, "agents on this machine ("+string(host)+")")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(*made.Token+"\n"), 0o600); err != nil {
		return "", err
	}
	return *made.Token, os.Chmod(path, 0o600)
}

// caTransport trusts one more certificate file, for servers with a self-signed certificate.
func caTransport(path string) (http.RoundTripper, error) {
	pem, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if !pool.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("%s holds no PEM certificate", path)
	}
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	return t, nil
}

// connection is where the commands find the server and what they present there.
type connection struct {
	base, token string
	transport   http.RoundTripper
	warning     string
}

// resolveConnection works out the server address and the credentials from the environment
// and the files in the AIPM directory.
func resolveConnection(e Env) connection {
	conn := connection{base: e.Getenv("AIPM_URL"), token: e.Getenv("AIPM_TOKEN"), transport: e.Transport}
	ca := e.Getenv("AIPM_CA")
	home := homeFromEnv(e.Getenv)
	if home != "" {
		if rc, ok := loadRemote(home); ok {
			if conn.base == "" {
				conn.base = rc.URL
			}
			if sameServer(conn.base, rc.URL) {
				if conn.token == "" {
					conn.token = rc.Token
				}
				if ca == "" {
					ca = rc.CA
				}
			}
		}
	}
	if conn.base == "" {
		conn.base = DefaultURL
	}
	if conn.token == "" && home != "" {
		conn.token = localAgentToken(home, conn.base)
	}
	if ca != "" && conn.transport == nil {
		t, err := caTransport(ca)
		if err != nil {
			conn.warning = fmt.Sprintf("cannot use the certificate file %s: %v", ca, err)
		} else {
			conn.transport = t
		}
	}
	return conn
}

// httpc is an HTTP client for the server with the given patience.
func (a *app) httpc(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: a.transport}
}

// inProcess answers API calls by calling the server's own handler, without going through
// the network. The MCP endpoint of the server uses it for its tools.
type inProcess struct{ handler func() http.Handler }

type memoryResponse struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (m *memoryResponse) Header() http.Header         { return m.header }
func (m *memoryResponse) WriteHeader(code int)        { m.status = code }
func (m *memoryResponse) Write(b []byte) (int, error) { return m.body.Write(b) }

func (t inProcess) RoundTrip(req *http.Request) (*http.Response, error) {
	r := req.Clone(req.Context())
	r.RequestURI = req.URL.RequestURI()
	r.RemoteAddr = "in-process"
	if r.Body == nil {
		r.Body = http.NoBody
	}
	rec := &memoryResponse{header: http.Header{}, status: http.StatusOK}
	t.handler().ServeHTTP(rec, r)
	if err := req.Context().Err(); err != nil {
		return nil, err
	}
	return &http.Response{
		StatusCode: rec.status, Status: fmt.Sprintf("%d %s", rec.status, http.StatusText(rec.status)),
		Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header: rec.header, Body: io.NopCloser(bytes.NewReader(rec.body.Bytes())), ContentLength: int64(rec.body.Len()), Request: req,
	}, nil
}

// ---- aipm connect / disconnect ----

// cmdConnect links this machine to a server (pair.go), or shows the link there is.
func (a *app) cmdConnect(args []string) error {
	flags, pos := parse(args, "token", "ca", "name")
	home := homeFromEnv(a.Getenv)
	if home == "" {
		return errors.New("cannot tell where to keep the connection: set AIPM_HOME")
	}
	switch len(pos) {
	case 0:
		a.showConnection(home)
		return nil
	case 1:
		return a.connectTo(pos[0], home, flags)
	}
	return usageError(connectUsage)
}

func (a *app) showConnection(home string) {
	rc, ok := loadRemote(home)
	st, started := a.look(), false
	if !ok {
		fmt.Fprintf(a.Stdout, "This machine is not connected to a server elsewhere; commands use %s.\n"+
			"Connect with: %s   (the one you open AIPM at; it shows a code and you approve it there)\n", st.ref(a.c.Base), st.command("aipm connect <address>"))
		return
	}
	st.section(a.Stdout, "CONNECTION", &started)
	fmt.Fprintf(a.Stdout, "  server   %s\n  saved    %s\n", st.ref(rc.URL), remotePath(home))
	c := client.Client{Base: rc.URL, Token: rc.Token, Via: "cli", HTTP: a.httpc(10 * time.Second)}
	var me gen.Me
	if err := c.Do(context.Background(), "GET", "/api/v1/me", nil, &me); err != nil {
		fmt.Fprintf(a.Stdout, "  state    %s\n", st.bad("not reachable: "+err.Error()))
		return
	}
	fmt.Fprintf(a.Stdout, "  state    %s\n", describeMe(st, me, rc.URL))
	var health gen.Health
	if err := c.Do(context.Background(), "GET", "/api/v1/health", nil, &health); err == nil && health.Version != "" {
		fmt.Fprintf(a.Stdout, "  version  %s, %s (%s)\n", st.bold(health.Version), a.compared(health.Version), a.Version)
	}
}

// describeMe says who this machine is to the server at base.
func describeMe(st style, me gen.Me, base string) string {
	switch {
	case me.Role == gen.MeRoleAgent && me.Name != nil:
		return "as agent token " + st.bold(*me.Name)
	case me.Role == gen.MeRoleAgent:
		return "as an agent (the server asks for no credentials)"
	case me.Role == gen.MeRoleHuman:
		return st.warn("with the admin token, which is yours alone; let this machine ask for its own: aipm connect " + base)
	}
	return st.bad("token not accepted") + st.prose("; ask for a new one: aipm connect "+base)
}

func (a *app) cmdDisconnect(args []string) error {
	home := homeFromEnv(a.Getenv)
	rc, ok := loadRemote(home)
	if home == "" || !ok {
		fmt.Fprintln(a.Stdout, a.look().dim("This machine is not connected to a server elsewhere."))
		return nil
	}
	if err := os.Remove(remotePath(home)); err != nil {
		return err
	}
	fmt.Fprintf(a.Stdout, "Disconnected from %s. The token saved on this machine is gone; revoke it on the server if it should stop working.\n", a.look().ref(rc.URL))
	return nil
}

// ---- aipm token ----

// humanClient is the API client acting as the human, with the admin token. The token in the
// data directory is only ever offered to a loopback address, and never to the server saved
// by `aipm connect`, which is elsewhere even when it is reached through a loopback address
// (an SSH tunnel). For a server elsewhere the admin token must be given on purpose, in
// AIPM_TOKEN.
func (a *app) humanClient(flags map[string][]string) (*client.Client, error) {
	c := *a.c
	if explicit := a.Getenv("AIPM_TOKEN"); explicit != "" && !strings.HasPrefix(explicit, core.AgentTokenPrefix) {
		c.Token = explicit
		return &c, nil
	}
	u, err := url.Parse(c.Base)
	if err != nil || !isLoopbackHost(u.Hostname()) {
		return &c, nil
	}
	if _, yes := savedElsewhere(homeFromEnv(a.Getenv), c.Base); yes {
		return &c, nil
	}
	if admin := adminTokenIn(a.home(flags)); admin != "" {
		c.Token = admin
	}
	return &c, nil
}

func (a *app) cmdToken(args []string) error {
	flags, pos := parse(args, "data")
	st := a.look()
	ctx := context.Background()
	if len(pos) == 0 {
		dir := a.home(flags)
		if _, err := adminToken(dir); err != nil {
			return err
		}
		fmt.Fprintf(a.Stdout, "The admin token is stored in %s\n"+
			"Whoever has it is the human: it can be typed on the sign-in page, or sent as `%s`.\n"+
			"To sign a browser in without it: %s   (here on the server; prints a link that works once)\n"+
			"Machines elsewhere ask for a token of their own: %s   (there; you approve it in AIPM)\n"+
			"Tokens by hand: %s, %s, %s\n", st.bold(filepath.Join(dir, "token")), st.ref("Authorization: Bearer <token>"), st.command("aipm login"),
			st.command("aipm connect <address>"), st.command("aipm token add <name>"), st.command("list"), st.command("revoke <id>"))
		return nil
	}
	c, err := a.humanClient(flags)
	if err != nil {
		return err
	}
	switch pos[0] {
	case "add":
		name := strings.Join(pos[1:], " ")
		if strings.TrimSpace(name) == "" {
			return usageError("aipm token add <name>   (what the token is for, for example: aipm token add build server claude)")
		}
		var made gen.AgentToken
		if err := c.Do(ctx, "POST", "/api/v1/tokens", gen.TokenCreate{Name: name}, &made); err != nil {
			return err
		}
		if first(flags, "json") != "" {
			return json.NewEncoder(a.Stdout).Encode(made)
		}
		started := false
		fmt.Fprintf(a.Stdout, "%s Agent token created: %s %s\n", st.ok("✔"), st.bold(made.Name), st.dim("("+made.Id+")"))
		st.section(a.Stdout, "TOKEN (shown only now)", &started)
		fmt.Fprintf(a.Stdout, "  %s\n", st.paint(deref(made.Token), cBold, cYellow))
		st.section(a.Stdout, "ON THE AGENT'S MACHINE", &started)
		fmt.Fprintf(a.Stdout, "  %s\n", st.command("aipm connect "+a.c.Base+" --token "+deref(made.Token)))
		fmt.Fprintf(a.Stdout, "  %s\n", st.dim("(use the address that machine reaches this server by; without --token it shows a code for you to approve)"))
		return nil
	case "list":
		var list []gen.AgentToken
		if err := c.Do(ctx, "GET", "/api/v1/tokens", nil, &list); err != nil {
			return err
		}
		if first(flags, "json") != "" {
			return json.NewEncoder(a.Stdout).Encode(list)
		}
		started := false
		st.section(a.Stdout, "AGENT TOKENS", &started)
		if len(list) == 0 {
			fmt.Fprintf(a.Stdout, "  none yet. A machine asks for one with: %s   (or make one: %s)\n", st.command("aipm connect <address>"), st.command("aipm token add <name>"))
		}
		for _, tok := range list {
			used := st.dim("never used")
			if tok.LastUsedAt != nil {
				used = "last used " + ago(*tok.LastUsedAt)
			}
			fmt.Fprintf(a.Stdout, "  %s  %s  %s\n", st.bold(tok.Name), st.dim(tok.Id+" · made "+ago(tok.CreatedAt)), used)
		}
		return nil
	case "revoke":
		if len(pos) != 2 {
			return usageError("aipm token revoke <id>   (ids are shown by: aipm token list)")
		}
		var list []gen.AgentToken
		if err := c.Do(ctx, "GET", "/api/v1/tokens", nil, &list); err != nil {
			return err
		}
		name := pos[1]
		for _, tok := range list {
			if tok.Id == pos[1] {
				name = tok.Name
			}
		}
		if err := c.Do(ctx, "DELETE", "/api/v1/tokens/"+url.PathEscape(pos[1]), nil, nil); err != nil {
			return err
		}
		fmt.Fprintf(a.Stdout, "%s Agent token revoked: %s. Whoever holds it is refused from now on.\n", st.ok("✔"), st.bold(name))
		return nil
	}
	return usageError("aipm token [add <name> | list | revoke <id>]")
}
