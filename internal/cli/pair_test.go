package cli

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/httpapi"
)

func TestTheAddressToConnectTo(t *testing.T) {
	for raw, want := range map[string]string{
		"aipm.example.com":                        "https://aipm.example.com",
		"aipm.example.com:7717":                   "https://aipm.example.com:7717",
		"AIPM.Example.com/":                       "https://aipm.example.com",
		"  aipm.example.com\n":                    "https://aipm.example.com",
		"macmini":                                 "https://macmini",
		"localhost:7717":                          "https://localhost:7717",
		"100.64.0.7":                              "https://100.64.0.7",
		"100.64.0.7:7717":                         "https://100.64.0.7:7717",
		"[::1]:7717":                              "https://[::1]:7717",
		"[fd7a::1]":                               "https://[fd7a::1]",
		"fd7a::1":                                 "https://[fd7a::1]",
		"https://aipm.example.com":                "https://aipm.example.com",
		"HTTPS://aipm.example.com:8443":           "https://aipm.example.com:8443",
		"https://aipm.example.com:443":            "https://aipm.example.com",
		"http://aipm.example.com:80/":             "http://aipm.example.com",
		"http://100.64.0.7:7717":                  "http://100.64.0.7:7717",
		"http://[::1]:7717/":                      "http://[::1]:7717",
		"https://aipm.example.com/p/0x995?plan=1": "https://aipm.example.com",
		"https://aipm.example.com/#login=x":       "https://aipm.example.com",
		"aipm.example.com/tokens?next=http://x":   "https://aipm.example.com",
		"https://me:secret@aipm.example.com/":     "https://aipm.example.com",
	} {
		if got, err := connectAddress(raw); err != nil || got != want {
			t.Errorf("connectAddress(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	for _, raw := range []string{"", "   ", "https://", "ftp://aipm.example.com", "not an address", "http:/aipm.example.com", "host:port", "/p/0x995"} {
		if got, err := connectAddress(raw); err == nil {
			t.Errorf("connectAddress(%q) = %q, want an error", raw, got)
		}
	}
}

func TestWhatThisMachineCallsItself(t *testing.T) {
	for host, want := range map[string]string{
		"macbook": "macbook", "macbook.local": "macbook", "build1.example.com": "build1", "192.168.1.5": "192.168.1.5",
		"": "unnamed machine", ".local": "unnamed machine",
		strings.Repeat("é", 70) + ".local": strings.Repeat("é", 60),
	} {
		if got := machineName(host); got != want {
			t.Errorf("machineName(%q) = %q, want %q", host, got, want)
		}
	}
}

// ---- a machine that connects while the test looks on ----

// screen is output that is read while the command still writes.
type screen struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *screen) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *screen) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

// machine is a command running on the other machine.
type machine struct {
	t        *testing.T
	env      map[string]string
	e        Env
	out, err *screen
	signals  chan os.Signal
	runner   *fakeRunner
	exit     chan int
}

// machine prepares the other machine: its own home directory, no agents installed, nothing
// on stdin, and little patience. A test changes what it is about and starts the command.
func (f *remoteFixture) machine(args ...string) *machine {
	m := &machine{t: f.t, out: &screen{}, err: &screen{}, signals: make(chan os.Signal, 1), runner: &fakeRunner{}, exit: make(chan int, 1)}
	m.env = map[string]string{"AIPM_HOME": f.home, "HOME": f.home, "USER": "tester"}
	m.e = Env{Args: args, Stdout: m.out, Stderr: m.err, Cwd: f.dir, Version: "test", Getenv: func(k string) string { return m.env[k] },
		Executable: "/opt/aipm/bin/aipm", RunCommand: m.runner.run, Signals: m.signals,
		Hostname:  func() (string, error) { return "macbook.local", nil },
		LookPath:  func(string) (string, error) { return "", errors.New("not found") },
		PairRetry: 20 * time.Millisecond, StdinWait: 50 * time.Millisecond}
	return m
}

func (m *machine) start() *machine {
	go func() { m.exit <- Run(m.e) }()
	return m
}

// ends waits for the command to end with this exit code.
func (m *machine) ends(want int) {
	m.t.Helper()
	select {
	case code := <-m.exit:
		if code != want {
			m.t.Fatalf("exit %d, want %d\nstdout: %s\nstderr: %s", code, want, m.out, m.err)
		}
	case <-time.After(10 * time.Second):
		m.t.Fatalf("the command did not end\nstdout: %s\nstderr: %s", m.out, m.err)
	}
}

// says checks what was printed, on either stream, whatever the case.
func (m *machine) says(wants ...string) {
	m.t.Helper()
	all := strings.ToLower(m.out.String() + m.err.String())
	for _, want := range wants {
		if !strings.Contains(all, strings.ToLower(want)) {
			m.t.Errorf("the output should say %q:\n%s%s", want, m.out, m.err)
		}
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("waited in vain: %s", what)
		}
	}
}

// saysTenMinutesFromNow looks for the time at which what was made just now runs out. That is
// often in the next hour, and a minute may have passed since it was printed.
func saysTenMinutesFromNow(out string) bool {
	end := time.Now().Add(10 * time.Minute)
	return strings.Contains(out, "until "+end.Format("15:04")) || strings.Contains(out, "until "+end.Add(-time.Minute).Format("15:04"))
}

// request waits until somebody asks to be let in.
func (f *remoteFixture) request() gen.Pairing {
	f.t.Helper()
	var found gen.Pairing
	eventually(f.t, "a request to be let in", func() bool {
		for _, p := range f.svc.ListPairings() {
			if p.State == gen.PairingWaiting {
				found = p
				return true
			}
		}
		return false
	})
	return found
}

func (f *remoteFixture) approve() gen.Pairing {
	f.t.Helper()
	p := f.request()
	if _, err := f.svc.ApprovePairing(p.Id); err != nil {
		f.t.Fatal(err)
	}
	return p
}

func (f *remoteFixture) tokens() []gen.AgentToken {
	f.t.Helper()
	list, err := f.svc.ListAgentTokens(context.Background())
	if err != nil {
		f.t.Fatal(err)
	}
	return list
}

func (f *remoteFixture) saved() (remoteConfig, bool) { return loadRemote(f.home) }

// behind puts something between the machine and the server. first may answer a request
// itself, and then returns true.
func (f *remoteFixture) behind(first func(w http.ResponseWriter, r *http.Request, server http.Handler) bool) *httptest.Server {
	target, _ := url.Parse(f.url)
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.ErrorLog = log.New(io.Discard, "", 0)
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !first(w, r, proxy) {
			proxy.ServeHTTP(w, r)
		}
	}))
	f.t.Cleanup(func() { hs.CloseClientConnections(); hs.Close() })
	return hs
}

func htmlError(w http.ResponseWriter, status int) {
	w.Header().Set("Content-Type", "text/html")
	w.WriteHeader(status)
	fmt.Fprintf(w, "<html><body><h1>%d %s</h1><hr>nginx</body></html>", status, http.StatusText(status))
}

func jsonError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code, "message": message}})
}

const collectPath = "/api/v1/pairings/collect"

// ---- pairing ----

func TestAMachineConnectsByAskingToBeLetIn(t *testing.T) {
	f := newRemoteFixture(t)
	m := f.machine("connect", f.url+"/p/0x995").start()
	p := f.request()

	// The code is there to compare while the machine waits, alone on its line.
	eventually(t, "the code on the screen", func() bool { return strings.Contains(m.out.String(), "aipm login") })
	if !regexp.MustCompile(`(?m)^\s*` + p.Code + `\s*$`).MatchString(m.out.String()) {
		t.Fatalf("the code %s should stand alone on a line:\n%s", p.Code, m.out)
	}
	m.says(f.url, "Approve only the card that shows this code", "Ctrl-C", "No browser signed in yet? On the server run: aipm login")
	if !saysTenMinutesFromNow(m.out.String()) {
		t.Errorf("until when the code is good:\n%s", m.out)
	}
	if p.Name != "macbook" || p.Kind != gen.PairingAgent {
		t.Fatalf("what the human sees: %+v", p)
	}
	if _, ok := f.saved(); ok {
		t.Fatal("something was saved before anybody approved")
	}

	if _, err := f.svc.ApprovePairing(p.Id); err != nil {
		t.Fatal(err)
	}
	m.ends(0)
	rc, _ := f.saved()
	info, err := os.Stat(remotePath(f.home))
	if err != nil || info.Mode().Perm() != 0o600 || rc.URL != f.url || !strings.HasPrefix(rc.Token, "aipm_") {
		t.Fatalf("saved connection: %+v %v %v", rc, info, err)
	}
	m.says("Connected to "+f.url, "as agent token macbook")
	if out := m.out.String() + m.err.String(); strings.Contains(out, rc.Token) || strings.Contains(out, "aipm_ask_") {
		t.Fatalf("a secret was printed:\n%s", out)
	}
	if left, _ := filepath.Glob(filepath.Join(f.home, "*")); len(left) != 1 {
		t.Fatalf("files left behind: %v", left)
	}
	if list := f.tokens(); len(list) != 1 || list[0].Name != "macbook" {
		t.Fatalf("tokens: %+v", list)
	}
	// Every later command is let in.
	if code, _, errOut := f.run(map[string]string{"AIPM_HOME": f.home}, "", "project", "--name", "Shop"); code != 0 {
		t.Fatalf("project after pairing: %d %q", code, errOut)
	}
}

func TestAMachineCanBeNamed(t *testing.T) {
	f := newRemoteFixture(t)
	m := f.machine("connect", f.url, "--name", "build server claude").start()
	if p := f.approve(); p.Name != "build server claude" {
		t.Fatalf("name: %q", p.Name)
	}
	m.ends(0)
	m.says("build server claude")

	// A name the server refuses is explained in its words.
	f.home = t.TempDir()
	m = f.machine("connect", f.url, "--name", strings.Repeat("x", 61)).start()
	m.ends(1)
	m.says("at most 60 characters")
}

// A proxy in front answers for a server that is away for a moment; waiting goes on meanwhile.
func TestWaitingSurvivesABadGateway(t *testing.T) {
	f := newRemoteFixture(t)
	var asked atomic.Int32
	between := f.behind(func(w http.ResponseWriter, r *http.Request, _ http.Handler) bool {
		if r.URL.Path != collectPath {
			return false
		}
		switch asked.Add(1) {
		case 1, 2:
			htmlError(w, http.StatusBadGateway)
		case 3:
			htmlError(w, http.StatusNotFound) // not AIPM's own "not found"
		case 4:
			jsonError(w, http.StatusTooManyRequests, "too_many_requests", "slow down")
		case 5:
			panic(http.ErrAbortHandler)
		default:
			return false
		}
		return true
	})
	m := f.machine("connect", between.URL).start()
	f.approve()
	m.ends(0)
	if rc, ok := f.saved(); !ok || rc.URL != between.URL || rc.Token == "" {
		t.Fatalf("saved: %+v", rc)
	}
	if n := strings.Count(m.err.String(), "still trying"); n != 1 {
		t.Errorf("an outage is worth one line, not %d:\n%s", n, m.err)
	}
}

// The answer with the token is lost on the way. Asking again gives the same token.
func TestALostAnswerLeavesExactlyOneToken(t *testing.T) {
	f := newRemoteFixture(t)
	var lost atomic.Bool
	between := f.behind(func(w http.ResponseWriter, r *http.Request, server http.Handler) bool {
		if r.URL.Path != collectPath {
			return false
		}
		rec := httptest.NewRecorder()
		server.ServeHTTP(rec, r)
		if strings.Contains(rec.Body.String(), `"token"`) && !lost.Swap(true) {
			panic(http.ErrAbortHandler)
		}
		w.WriteHeader(rec.Code)
		w.Write(rec.Body.Bytes())
		return true
	})
	m := f.machine("connect", between.URL).start()
	f.approve()
	m.ends(0)
	rc, _ := f.saved()
	if list := f.tokens(); !lost.Load() || len(list) != 1 {
		t.Fatalf("lost=%v tokens=%+v", lost.Load(), list)
	}
	if name, ok := f.svc.AgentTokenName(context.Background(), rc.Token); !ok || name != "macbook" {
		t.Fatalf("the saved token is not the one that was made: %q %v", name, ok)
	}
}

// The token is saved before it is checked: what the server gave once must not get lost
// because the next answer does.
func TestTheTokenIsKeptWhenTheCheckFails(t *testing.T) {
	f := newRemoteFixture(t)
	var collected atomic.Bool
	between := f.behind(func(w http.ResponseWriter, r *http.Request, server http.Handler) bool {
		if collected.Load() {
			htmlError(w, http.StatusBadGateway)
			return true
		}
		if r.URL.Path == collectPath {
			server.ServeHTTP(w, r)
			collected.Store(len(f.tokens()) == 1)
			return true
		}
		return false
	})
	m := f.machine("connect", between.URL).start()
	f.approve()
	m.ends(0)
	m.says("saved", "did not answer")
	if rc, ok := f.saved(); !ok || rc.Token == "" {
		t.Fatalf("saved: %+v", rc)
	}
}

func TestARequestThatEndsWithoutAToken(t *testing.T) {
	t.Run("refused", func(t *testing.T) {
		f := newRemoteFixture(t)
		// A refusal changes nothing here: a connection to another server stays.
		before := remoteConfig{URL: "https://elsewhere.example.com", Token: "aipm_elsewhere"}
		if err := saveRemote(f.home, before); err != nil {
			t.Fatal(err)
		}
		m := f.machine("connect", f.url).start()
		f.svc.RefusePairing(f.request().Id)
		m.ends(1)
		m.says("refused", "nothing was saved")
		if rc, _ := f.saved(); rc != before || strings.Contains(m.err.String(), "not connected") {
			t.Fatalf("saved %+v\n%s", rc, m.err)
		}
	})
	t.Run("the server was restarted", func(t *testing.T) {
		f := newRemoteFixture(t)
		var asked atomic.Int32
		between := f.behind(func(w http.ResponseWriter, r *http.Request, _ http.Handler) bool {
			switch {
			case r.URL.Path != collectPath:
				return false
			case asked.Add(1) == 1:
				htmlError(w, http.StatusBadGateway)
			default:
				jsonError(w, 404, "not_found", "that request is over")
			}
			return true
		})
		m := f.machine("connect", between.URL).start()
		m.ends(1)
		m.says("still trying", "The server no longer knows this request (the code ran out, or the server was restarted)")
		// A restart ends the request, so while the server is away nothing is promised.
		if strings.Contains(m.err.String(), "stays good") {
			t.Errorf("a promise that was not kept:\n%s", m.err)
		}
	})
	t.Run("the server stays away until the code runs out", func(t *testing.T) {
		f := newRemoteFixture(t)
		between := f.behind(func(w http.ResponseWriter, r *http.Request, _ http.Handler) bool {
			switch r.URL.Path {
			case "/api/v1/pairings":
				w.WriteHeader(201)
				json.NewEncoder(w).Encode(gen.PairingAsked{Id: "pair_1", Kind: gen.PairingAgent, Code: "BCDF-GHJK", Secret: "aipm_ask_x", ExpiresIn: 1})
			case collectPath:
				htmlError(w, http.StatusBadGateway)
			default:
				return false
			}
			return true
		})
		m := f.machine("connect", between.URL).start()
		m.ends(1)
		m.says("stopped answering", "run out")
	})
	t.Run("the code runs out", func(t *testing.T) {
		f := newRemoteFixture(t)
		var asked atomic.Int32
		between := f.behind(func(w http.ResponseWriter, r *http.Request, _ http.Handler) bool {
			switch r.URL.Path {
			case "/api/v1/pairings":
				w.WriteHeader(201)
				json.NewEncoder(w).Encode(gen.PairingAsked{Id: "pair_1", Kind: gen.PairingAgent, Code: "BCDF-GHJK", Secret: "aipm_ask_x",
					ExpiresIn: 1, ExpiresAt: time.Now().Add(-time.Hour)}) // the server's clock is wrong; only expires_in counts
			case collectPath:
				asked.Add(1)
				json.NewEncoder(w).Encode(gen.PairingOutcome{State: gen.PairingWaiting}) // at once, without waiting
			default:
				return false
			}
			return true
		})
		m := f.machine("connect", between.URL)
		m.e.PairRetry = 400 * time.Millisecond
		m.start().ends(1)
		m.says("BCDF-GHJK", "run out")
		// A server that does not hold the request open is not hammered: once every PairRetry/2.
		if n := asked.Load(); n < 2 || n > 7 {
			t.Errorf("asked %d times in a second", n)
		}
	})
	t.Run("the server says no", func(t *testing.T) {
		f := newRemoteFixture(t)
		between := f.behind(func(w http.ResponseWriter, r *http.Request, _ http.Handler) bool {
			if r.URL.Path == collectPath {
				jsonError(w, 403, "forbidden", "not from here")
				return true
			}
			return false
		})
		m := f.machine("connect", between.URL).start()
		m.ends(1)
		m.says("not from here")
	})
	t.Run("too many requests", func(t *testing.T) {
		f := newRemoteFixture(t)
		for i := 0; i < 5; i++ {
			f.svc.AskPairing(gen.PairingAgent, "someone", "127.0.0.1")
		}
		m := f.machine("connect", f.url).start()
		m.ends(1)
		m.says("too many requests")
	})
}

func TestStoppingWithdrawsTheRequest(t *testing.T) {
	for sig, want := range map[os.Signal]int{os.Interrupt: 130, syscall.SIGTERM: 143, syscall.SIGHUP: 129} {
		f := newRemoteFixture(t)
		m := f.machine("connect", f.url).start()
		p := f.request()
		m.signals <- sig
		m.ends(want)
		m.says("withdrawn")
		if list := f.svc.ListPairings(); len(list) != 1 || list[0].Id != p.Id || list[0].State != gen.PairingCancelled {
			t.Errorf("%v: the request should be cancelled: %+v", sig, list)
		}
		if _, ok := f.saved(); ok {
			t.Errorf("%v: something was saved", sig)
		}
	}
}

// Stopped while the server has the request already and its answer is still on the way: that one is
// withdrawn as well, or it would stay on the human's screen until its time is up.
func TestStoppingWhileTheAnswerIsOnItsWay(t *testing.T) {
	f := newRemoteFixture(t)
	asked := make(chan struct{})
	between := f.behind(func(w http.ResponseWriter, r *http.Request, server http.Handler) bool {
		if r.URL.Path != "/api/v1/pairings" {
			return false
		}
		rec := httptest.NewRecorder()
		server.ServeHTTP(rec, r)
		close(asked)
		select {
		case <-r.Context().Done():
			panic(http.ErrAbortHandler)
		case <-time.After(150 * time.Millisecond):
		}
		w.WriteHeader(rec.Code)
		w.Write(rec.Body.Bytes())
		return true
	})
	m := f.machine("connect", between.URL).start()
	<-asked
	m.signals <- os.Interrupt
	m.ends(130)
	m.says("withdrawn")
	if list := f.svc.ListPairings(); len(list) != 1 || list[0].State != gen.PairingCancelled {
		t.Errorf("the request should be cancelled: %+v", list)
	}
	if strings.Contains(m.out.String(), "APPROVE IT") {
		t.Errorf("whoever stopped it is not asked for anything any more: %s", m.out)
	}
}

// The human may approve in the very moment this machine gives up. Then a token was made that
// nobody uses, and whoever stopped the command hears of it.
func TestStoppingJustAfterTheApproval(t *testing.T) {
	f := newRemoteFixture(t)
	handed := make(chan struct{})
	var once sync.Once
	between := f.behind(func(w http.ResponseWriter, r *http.Request, server http.Handler) bool {
		if r.URL.Path != collectPath {
			return false
		}
		rec := httptest.NewRecorder()
		server.ServeHTTP(rec, r)
		first := false
		if strings.Contains(rec.Body.String(), `"token"`) {
			once.Do(func() { first = true })
		}
		if first { // the answer never arrives
			close(handed)
			<-r.Context().Done()
			panic(http.ErrAbortHandler)
		}
		w.WriteHeader(rec.Code)
		w.Write(rec.Body.Bytes())
		return true
	})
	m := f.machine("connect", between.URL).start()
	f.approve()
	<-handed
	m.signals <- os.Interrupt
	m.ends(130)
	m.says("approved at the same moment", "macbook", "revoke")
	if strings.Contains(m.out.String(), "is withdrawn") {
		t.Errorf("the request was not withdrawn:\n%s", m.out)
	}
	if _, ok := f.saved(); ok || len(f.tokens()) != 1 {
		t.Errorf("saved=%v tokens=%+v", ok, f.tokens())
	}
}

// When the server cannot be told, the human must hear it: the request is still on the screen.
func TestStoppingWhileTheServerIsAway(t *testing.T) {
	f := newRemoteFixture(t)
	between := f.behind(func(w http.ResponseWriter, r *http.Request, _ http.Handler) bool {
		if strings.HasPrefix(r.URL.Path, "/api/v1/pairings/") {
			htmlError(w, http.StatusBadGateway)
			return true
		}
		return false
	})
	m := f.machine("connect", between.URL).start()
	f.request()
	eventually(t, "the outage on the screen", func() bool { return strings.Contains(m.err.String(), "still trying") })
	m.signals <- os.Interrupt
	m.ends(130)
	m.says("could not be told", "do not approve")
	if strings.Contains(m.out.String(), "is withdrawn") || !saysTenMinutesFromNow(strings.ReplaceAll(m.out.String(), "itself at ", "until ")) {
		t.Errorf("what became of the request:\n%s", m.out)
	}
}

// The human approved, but the token has no place any more: which one to revoke is said.
func TestATokenThatCannotBeSaved(t *testing.T) {
	f := newRemoteFixture(t)
	m := f.machine("connect", f.url)
	home := filepath.Join(t.TempDir(), "aipm")
	m.env["AIPM_HOME"] = home
	m.start()
	f.request()
	if err := os.RemoveAll(home); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(home, nil, 0o600)
	f.approve()
	m.ends(1)
	m.says("cannot be saved", `Revoke "macbook"`)
}

// The token is revoked before this machine could try it.
func TestATokenRevokedAtOnce(t *testing.T) {
	f := newRemoteFixture(t)
	between := f.behind(func(w http.ResponseWriter, r *http.Request, server http.Handler) bool {
		if r.URL.Path != collectPath {
			return false
		}
		rec := httptest.NewRecorder()
		server.ServeHTTP(rec, r)
		for _, tok := range f.tokens() {
			f.svc.RevokeAgentToken(context.Background(), tok.Id)
		}
		w.WriteHeader(rec.Code)
		w.Write(rec.Body.Bytes())
		return true
	})
	m := f.machine("connect", between.URL).start()
	f.approve()
	m.ends(1)
	m.says("does not accept it", "aipm connect "+between.URL)
	if strings.Contains(m.out.String(), "Connected to") {
		t.Errorf("it is not connected:\n%s", m.out)
	}
}

func TestNothingIsAskedWhenTheAnswerCouldNotBeKept(t *testing.T) {
	f := newRemoteFixture(t)
	file := filepath.Join(t.TempDir(), "file")
	os.WriteFile(file, nil, 0o600)
	m := f.machine("connect", f.url)
	m.env["AIPM_HOME"] = filepath.Join(file, "aipm") // not a directory, and never one
	m.start().ends(1)
	m.says("cannot write", file)
	if list := f.svc.ListPairings(); len(list) != 0 {
		t.Fatalf("the human was bothered: %+v", list)
	}
}

// ---- what answers at the address ----

func TestARedirectToHTTPSOnTheSameHostIsTaken(t *testing.T) {
	f := newRemoteFixtureTLS(t)
	var leaked atomic.Bool
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.Header.Get("Authorization") != "" {
			leaked.Store(true)
		}
		http.Redirect(w, r, f.url+r.URL.RequestURI(), http.StatusMovedPermanently)
	}))
	defer plain.Close()
	m := f.machine("connect", plain.URL, "--ca", f.ca).start()
	f.approve()
	m.ends(0)
	m.says(plain.URL, f.url)
	if rc, _ := f.saved(); rc.URL != f.url || rc.CA != f.ca {
		t.Fatalf("the https address should be saved: %+v", rc)
	}

	// The same with a token, which must not travel in clear text first.
	made, _ := f.svc.CreateAgentToken(context.Background(), "laptop")
	f.home = t.TempDir()
	m = f.machine("connect", plain.URL, "--ca", f.ca, "--token", *made.Token).start()
	m.ends(0)
	if rc, _ := f.saved(); rc.URL != f.url || rc.Token != *made.Token {
		t.Fatalf("saved: %+v", rc)
	}
	if leaked.Load() {
		t.Fatal("more than the first look went over plain HTTP")
	}
}

func TestAnAddressThatIsNoAIPMServer(t *testing.T) {
	f := newRemoteFixture(t)
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close()
	answer := func(h http.HandlerFunc) string {
		hs := httptest.NewServer(h)
		t.Cleanup(hs.Close)
		return hs.URL
	}
	loop := answer(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/sign-in", http.StatusFound) })
	cases := []struct {
		name, address string
		says          []string
	}{
		{"a redirect elsewhere", answer(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://elsewhere.example.com/hello", http.StatusFound)
		}), []string{"https://elsewhere.example.com/hello"}},
		{"a redirect to a page of its own", loop, []string{loop + "/sign-in"}},
		{"a web site", answer(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "<html>hello") }), []string{"not an AIPM server"}},
		{"another server with a health page", answer(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"status":"ok"}`) }),
			[]string{"not an AIPM server"}},
		{"nothing there", answer(http.NotFound), []string{"not an AIPM server"}},
		{"a proxy without its server", answer(func(w http.ResponseWriter, r *http.Request) { htmlError(w, 502) }), []string{"502", "AIPM"}},
		{"nobody listens", dead.URL, []string{"Cannot reach " + dead.URL + " from this machine. Is it on the same network or VPN?"}},
		{"https to a plain HTTP server", strings.TrimPrefix(f.url, "http://"), []string{"aipm connect " + f.url, "plain HTTP"}},
		{"a certificate nobody vouches for", newRemoteFixtureTLS(t).url, []string{"certificate", "--ca"}},
		{"no address at all", "not an address", []string{"not a server address"}},
	}
	for _, c := range cases {
		for _, token := range []string{"", "aipm_" + strings.Repeat("0", 48)} {
			t.Run(strings.TrimSpace(c.name+" "+token), func(t *testing.T) {
				args := []string{"connect", c.address}
				if token != "" {
					args = append(args, "--token", token)
				}
				m := f.machine(args...)
				m.t = t
				m.start().ends(1)
				m.says(c.says...)
				if _, ok := f.saved(); ok {
					t.Fatal("something was saved")
				}
			})
		}
	}
	if list := f.svc.ListPairings(); len(list) != 0 {
		t.Fatalf("requests were made: %+v", list)
	}
}

// A token that was given goes to an AIPM server only, not to whoever else answers.
func TestATokenIsNotSentToAnotherKindOfServer(t *testing.T) {
	f := newRemoteFixture(t)
	var got atomic.Value
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if auth := r.Header.Get("Authorization"); auth != "" {
			got.Store(auth)
		}
		http.NotFound(w, r)
	}))
	defer other.Close()
	f.machine("connect", other.URL, "--token", "aipm_"+strings.Repeat("0", 48)).start().ends(1)
	if got.Load() != nil {
		t.Fatalf("the token was sent: %v", got.Load())
	}
}

func TestAnOlderServerCannotBeAsked(t *testing.T) {
	for _, status := range []int{401, 404} {
		f := newRemoteFixture(t)
		older := f.behind(func(w http.ResponseWriter, r *http.Request, _ http.Handler) bool {
			if strings.HasPrefix(r.URL.Path, "/api/v1/pairings") {
				jsonError(w, status, "unauthorized", "this AIPM server asks for credentials")
				return true
			}
			return false
		})
		m := f.machine("connect", older.URL).start()
		m.ends(1)
		m.says("older", "aipm token add", "aipm connect "+older.URL+" --token")
	}
}

// ---- a token on stdin ----

func TestWhatIsOnStdin(t *testing.T) {
	makeToken := func(f *remoteFixture) string {
		made, err := f.svc.CreateAgentToken(context.Background(), "handed over")
		if err != nil {
			t.Fatal(err)
		}
		return *made.Token
	}
	pipe := func(t *testing.T) (*os.File, *os.File) {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { r.Close(); w.Close() })
		return r, w
	}

	t.Run("a token at once", func(t *testing.T) {
		f := newRemoteFixture(t)
		r, w := pipe(t)
		token := makeToken(f)
		fmt.Fprintln(w, token) // and the pipe stays open
		m := f.machine("connect", f.url)
		m.e.Stdin, m.e.StdinWait = r, 5*time.Second
		m.start().ends(0)
		if rc, _ := f.saved(); rc.Token != token || len(f.svc.ListPairings()) != 0 {
			t.Fatalf("saved %+v, requests %+v", rc, f.svc.ListPairings())
		}
	})
	t.Run("a file without a last newline", func(t *testing.T) {
		f := newRemoteFixture(t)
		token := makeToken(f)
		m := f.machine("connect", f.url)
		m.e.Stdin = strings.NewReader(token)
		m.start().ends(0)
		if rc, _ := f.saved(); rc.Token != token {
			t.Fatalf("saved %+v", rc)
		}
	})
	t.Run("an open pipe nobody writes to", func(t *testing.T) {
		f := newRemoteFixture(t)
		r, _ := pipe(t)
		m := f.machine("connect", f.url)
		m.e.Stdin = r
		m.start()
		f.approve()
		m.ends(0)
		m.says("as agent token macbook")
	})
	t.Run("a token that comes late", func(t *testing.T) {
		f := newRemoteFixture(t)
		r, w := pipe(t)
		m := f.machine("connect", f.url)
		m.e.Stdin = r
		m.start()
		p := f.request()
		token := makeToken(f)
		fmt.Fprintln(w, token)
		m.ends(0)
		m.says("as agent token handed over")
		if rc, _ := f.saved(); rc.Token != token {
			t.Fatalf("saved %+v", rc)
		}
		if list := f.svc.ListPairings(); len(list) != 1 || list[0].Id != p.Id || list[0].State != gen.PairingCancelled {
			t.Fatalf("the request should be withdrawn: %+v", list)
		}
	})
	// A terminal is a person, and what they type next is for the questions at the end.
	t.Run("a terminal", func(t *testing.T) {
		f := newRemoteFixture(t)
		m := f.machine("connect", f.url)
		typed := strings.NewReader("aipm_" + strings.Repeat("0", 48) + "\n")
		m.e.Stdin, m.e.IsTerminal = typed, func(s any) bool { return s == any(typed) }
		m.start()
		f.approve()
		m.ends(0)
		if typed.Len() == 0 {
			t.Fatal("the terminal was read")
		}
	})
	// /dev/null has the file mode of a terminal and is none: no token, no questions.
	t.Run("/dev/null", func(t *testing.T) {
		f := newRemoteFixture(t)
		null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer null.Close()
		if (&app{}).isTerminal(null) {
			t.Error("/dev/null passes for a terminal")
		}
		m := f.machine("connect", f.url)
		m.e.Stdin, m.e.Stdout, m.e.StdinWait = null, null, 10*time.Second
		m.e.LookPath = func(string) (string, error) { return "/bin/agent", nil }
		m.start()
		f.approve()
		m.ends(0)
		if rc, ok := f.saved(); !ok || rc.Token == "" || len(m.runner.calls) != 0 {
			t.Fatalf("saved %+v, commands run %v", rc, m.runner.calls)
		}
	})
	// The rest of a script fed to a shell is no token, and nothing to send to a server.
	t.Run("something else", func(t *testing.T) {
		f := newRemoteFixture(t)
		var sent atomic.Bool
		between := f.behind(func(w http.ResponseWriter, r *http.Request, _ http.Handler) bool {
			if r.URL.Path == "/api/v1/me" && r.Header.Get("Authorization") != "" && len(f.tokens()) == 0 {
				sent.Store(true)
			}
			return false
		})
		for _, text := range []string{"aipm install claude\n", "./install-everything.sh\n", "y\n", "\n"} {
			f.home = t.TempDir()
			m := f.machine("connect", between.URL)
			m.e.Stdin, m.e.StdinWait = strings.NewReader(text), 5*time.Second
			m.start()
			f.approve()
			m.ends(0)
			if warned := strings.Contains(m.err.String(), "not a token"); warned != (text != "\n") {
				t.Errorf("%q: what became of the line:\n%s", text, m.err)
			}
			for _, tok := range f.tokens() {
				f.svc.RevokeAgentToken(context.Background(), tok.Id)
			}
		}
		if sent.Load() {
			t.Error("something that is no token was sent as one")
		}
	})
	// The shell reads its script from the same stdin: one line is all that may be missing, and
	// whoever reads the output learns of it.
	t.Run("a script from a pipe", func(t *testing.T) {
		f := newRemoteFixture(t)
		r, w := pipe(t)
		fmt.Fprint(w, "aipm install claude\necho the rest\n")
		m := f.machine("connect", f.url)
		m.e.Stdin, m.e.StdinWait = r, 5*time.Second
		m.start()
		f.approve()
		m.ends(0)
		m.says("not a token", "used up", "aipm connect ... </dev/null")
		w.Close()
		if rest, _ := io.ReadAll(r); string(rest) != "echo the rest\n" {
			t.Fatalf("left for the shell: %q", rest)
		}
	})
	// However long that line is: what is left of one would run as a command of its own.
	t.Run("a very long line from a pipe", func(t *testing.T) {
		f := newRemoteFixture(t)
		r, w := pipe(t)
		fmt.Fprint(w, "echo "+strings.Repeat("x", 3*maxPipedLine)+"\necho the rest\n")
		m := f.machine("connect", f.url)
		m.e.Stdin, m.e.StdinWait = r, 5*time.Second
		m.start()
		f.approve()
		m.ends(0)
		m.says("not a token", "used up")
		w.Close()
		if rest, _ := io.ReadAll(r); string(rest) != "echo the rest\n" {
			t.Fatalf("left for the shell: %d bytes, %.40q", len(rest), rest)
		}
	})
	t.Run("a script from a slow pipe", func(t *testing.T) {
		f := newRemoteFixture(t)
		r, w := pipe(t)
		m := f.machine("connect", f.url)
		m.e.Stdin = r
		m.start()
		p := f.request()
		fmt.Fprint(w, "aipm install claude\n")
		eventually(t, "a word about the line", func() bool { return strings.Contains(m.err.String(), "used up") })
		f.svc.ApprovePairing(p.Id)
		m.ends(0)
		m.says("as agent token macbook", "aipm connect ... </dev/null")
	})
	// In a file the line can be given back, so nothing of the script is missing.
	t.Run("a script from a file", func(t *testing.T) {
		f := newRemoteFixture(t)
		path := filepath.Join(t.TempDir(), "setup.sh")
		os.WriteFile(path, []byte("aipm connect somewhere\naipm install claude\necho the rest\n"), 0o600)
		script, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer script.Close()
		script.Seek(int64(len("aipm connect somewhere\n")), io.SeekStart) // where the shell is by now
		m := f.machine("connect", f.url)
		m.e.Stdin, m.e.StdinWait = script, 5*time.Second
		m.start()
		f.approve()
		m.ends(0)
		if rest, _ := io.ReadAll(script); string(rest) != "aipm install claude\necho the rest\n" {
			t.Fatalf("left for the shell: %q", rest)
		}
		m.says("not a token")
		if strings.Contains(m.err.String(), "used up") {
			t.Errorf("nothing was used up:\n%s", m.err)
		}
	})
}

func TestWhatLooksLikeAToken(t *testing.T) {
	for line, want := range map[string]bool{
		"aipm_" + strings.Repeat("0a", 24): true, strings.Repeat("0a", 24): true, "my-own_Token-2026": true,
		"": false, "y": false, "aipm_tooshort": false, "aipm install claude": false, "./install-everything.sh": false,
		"install-everything.sh": false, "TOKEN=0123456789abcdef": false, "\"0123456789abcdef\"": false, "éééééééééééééééé": false,
	} {
		if got := looksLikeToken(line); got != want {
			t.Errorf("looksLikeToken(%q) = %v", line, got)
		}
	}
}

// ---- connected before ----

func TestConnectingAgain(t *testing.T) {
	f := newRemoteFixture(t)
	m := f.machine("connect", f.url).start()
	f.approve()
	m.ends(0)
	before, _ := f.saved()

	// Still connected: nobody is asked, and the same token stays.
	m = f.machine("connect", f.url).start()
	m.ends(0)
	m.says("Already connected to "+f.url, "macbook")
	if rc, _ := f.saved(); rc != before || len(f.svc.ListPairings()) != 1 {
		t.Fatalf("saved %+v, requests %+v", rc, f.svc.ListPairings())
	}

	// Revoked: it asks again, and the new token replaces the old one.
	if err := f.svc.RevokeAgentToken(context.Background(), f.tokens()[0].Id); err != nil {
		t.Fatal(err)
	}
	code, out, _ := f.run(map[string]string{"AIPM_HOME": f.home}, "", "connect")
	if code != 0 || !strings.Contains(out, "not accepted") || !strings.Contains(out, "aipm connect "+f.url) {
		t.Fatalf("connect without arguments after the token was revoked: %d %q", code, out)
	}
	m = f.machine("connect", f.url).start()
	f.approve()
	m.ends(0)
	m.says("no longer accepted")
	after, _ := f.saved()
	if after.Token == before.Token || after.Token == "" {
		t.Fatalf("saved %+v", after)
	}
	if _, ok := f.svc.AgentTokenName(context.Background(), after.Token); !ok {
		t.Fatal("the new token does not work")
	}

	// Another server: the saved token does not go there.
	other := newRemoteFixture(t)
	var sent atomic.Bool
	between := other.behind(func(w http.ResponseWriter, r *http.Request, _ http.Handler) bool {
		if strings.Contains(r.Header.Get("Authorization"), after.Token) {
			sent.Store(true)
		}
		return false
	})
	m = f.machine("connect", between.URL).start()
	other.approve()
	m.ends(0)
	if rc, _ := f.saved(); rc.URL != between.URL || sent.Load() {
		t.Fatalf("saved %+v, token sent elsewhere: %v", rc, sent.Load())
	}
}

// The admin token works, but it is the human's: the machine asks for one of its own.
func TestAMachineLinkedWithTheAdminTokenAsksForItsOwn(t *testing.T) {
	f := newRemoteFixture(t)
	m := f.machine("connect", f.url, "--token", f.admin).start()
	m.ends(0)
	m.says("admin token", "aipm connect "+f.url)
	m = f.machine("connect", f.url).start()
	f.approve()
	m.ends(0)
	if rc, _ := f.saved(); rc.Token == f.admin {
		t.Fatal("the admin token is still saved")
	}
}

// The certificate this machine trusted for the server is gone. Nobody asked for it this time,
// and the server may not need it any more, so it is no reason to stop.
func TestTheSavedCertificateIsGone(t *testing.T) {
	gone := filepath.Join(t.TempDir(), "gone.pem")
	f := newRemoteFixture(t)
	made, _ := f.svc.CreateAgentToken(context.Background(), "laptop")
	old := remoteConfig{URL: f.url, Token: *made.Token, CA: gone}
	for _, args := range [][]string{{"connect", f.url}, {"connect", f.url, "--token", *made.Token}} {
		if err := saveRemote(f.home, old); err != nil {
			t.Fatal(err)
		}
		m := f.machine(args...).start()
		m.ends(0)
		m.says("connected to "+f.url, "laptop", "going on without it")
		if n := strings.Count(m.err.String(), "certificate file "+gone); n != 1 {
			t.Errorf("the file should be named once, not %d times:\n%s", n, m.err)
		}
		if rc, _ := f.saved(); rc != (remoteConfig{URL: f.url, Token: *made.Token}) {
			t.Errorf("saved %+v", rc)
		}
	}

	// A file that was named on purpose must be there.
	f.home = t.TempDir()
	f.machine("connect", f.url, "--ca", gone).start().ends(1)
	m := f.machine("connect", f.url)
	m.env["AIPM_CA"] = gone
	m.start().ends(1)
	m.says("cannot use the certificate file", gone)

	// A server that still has a certificate of its own: how to go on is said, and nothing changes.
	own := newRemoteFixtureTLS(t)
	old = remoteConfig{URL: own.url, Token: "aipm_old", CA: gone}
	if err := saveRemote(own.home, old); err != nil {
		t.Fatal(err)
	}
	m = own.machine("connect", own.url).start()
	m.ends(1)
	m.says("going on without it", "does not trust the certificate", "--ca CERT.pem")
	if rc, _ := own.saved(); rc != old {
		t.Errorf("saved %+v", rc)
	}
}

func TestAServerThatAsksForNoCredentials(t *testing.T) {
	f := startRemoteFixture(t, false, httpapi.Options{Loopback: true})
	for _, want := range []string{"Connected to " + f.url, "Already connected to " + f.url} {
		m := f.machine("connect", f.url).start()
		m.ends(0)
		m.says(want, "no credentials")
		if rc, ok := f.saved(); !ok || rc.URL != f.url || rc.Token != "" {
			t.Fatalf("saved: %+v", rc)
		}
	}
	if code, _, errOut := f.run(map[string]string{"AIPM_HOME": f.home}, "", "project", "--name", "Shop"); code != 0 {
		t.Fatalf("project: %d %q", code, errOut)
	}
}

// AIPM_URL wins over what is saved, so setting up agents now would point them elsewhere.
func TestAIPMURLNamingAnotherServer(t *testing.T) {
	f := newRemoteFixture(t)
	m := f.machine("connect", f.url)
	m.env["AIPM_URL"] = "http://127.0.0.1:1"
	m.e.Stdin, m.e.IsTerminal = strings.NewReader("\n\n"), func(any) bool { return true }
	m.e.LookPath = func(string) (string, error) { return "/bin/agent", nil }
	m.start()
	f.approve()
	m.ends(0)
	m.says("AIPM_URL", "http://127.0.0.1:1")
	if strings.Contains(m.out.String(), "SET UP YOUR AGENTS") || len(m.runner.calls) != 0 {
		t.Fatalf("agents were set up for another server: %v\n%s", m.runner.calls, m.out)
	}
	if _, ok := f.saved(); !ok {
		t.Fatal("the connection was not saved")
	}
}

// ---- setting up the agents ----

func TestSettingUpTheAgents(t *testing.T) {
	const claude, codex = "claude plugin install", "hooks.json"
	both := []string{"claude", "codex"}
	cases := []struct {
		name          string
		found         []string
		typed         string
		in, out       bool // which of them is a terminal
		claude, codex bool
		says          []string
	}{
		{name: "two empty lines", found: both, typed: "\n\n", in: true, out: true, claude: true, codex: true, says: []string{"[Y/n]"}},
		{name: "no and yes", found: both, typed: "n\nYes\n", in: true, out: true, codex: true, says: []string{"aipm install claude"}},
		{name: "yes and no", found: both, typed: "y\nno\n", in: true, out: true, claude: true, says: []string{"aipm install codex"}},
		{name: "something else is no", found: []string{"claude"}, typed: "later\n", in: true, out: true, says: []string{"aipm install claude"}},
		{name: "end of file is no", found: both, typed: "", in: true, out: true, says: []string{"aipm install claude", "aipm install codex"}},
		{name: "an empty line, then end of file", found: both, typed: "\n", in: true, out: true, claude: true, says: []string{"aipm install codex"}},
		{name: "only what is there is asked about", found: []string{"codex"}, typed: "\n\n", in: true, out: true, codex: true},
		{name: "nobody at the keyboard", found: both, typed: "\n\n", out: true, says: []string{"aipm install claude", "aipm install codex"}},
		{name: "nobody at the screen", found: both, typed: "\n\n", in: true, says: []string{"aipm install claude", "aipm install codex"}},
		{name: "nothing installed", typed: "\n\n", in: true, out: true,
			says: []string{"None of Claude Code, Codex and Antigravity", "aipm install claude", "aipm install codex", "aipm install antigravity"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newRemoteFixture(t)
			m := f.machine("connect", f.url)
			stdin := strings.NewReader(c.typed)
			m.e.Stdin = stdin
			m.e.IsTerminal = func(s any) bool { return (s == any(stdin) && c.in) || (s == any(m.out) && c.out) }
			m.e.LookPath = func(name string) (string, error) {
				for _, p := range c.found {
					if p == name {
						return "/usr/bin/" + name, nil
					}
				}
				return "", errors.New("not found")
			}
			m.start()
			f.approve()
			m.ends(0)
			m.says(append(c.says, "SET UP YOUR AGENTS")...)
			_, err := os.Stat(filepath.Join(f.home, ".codex", codex))
			if ranClaude := strings.Contains(strings.Join(m.runner.calls, "\n"), claude); ranClaude != c.claude || (err == nil) != c.codex {
				t.Errorf("claude=%v codex=%v, want claude=%v codex=%v\n%s", ranClaude, err == nil, c.claude, c.codex, m.out)
			}
			if asked := strings.Count(m.out.String(), "[Y/n]"); !(c.in && c.out) && asked != 0 {
				t.Errorf("questions nobody can answer:\n%s", m.out)
			}
		})
	}
}

// On a machine where Claude Code is only the extension of an editor, it is offered all the same.
func TestConnectOffersAnAgentInsideAnEditor(t *testing.T) {
	f := newRemoteFixture(t)
	claude := filepath.Join(f.home, ".cursor-server/extensions/anthropic.claude-code-2.1.258-linux-x64/resources/native-binary/claude")
	if err := os.MkdirAll(filepath.Dir(claude), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(claude, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	m := f.machine("connect", f.url)
	stdin := strings.NewReader("\n")
	m.e.Stdin, m.e.IsTerminal = stdin, func(any) bool { return true }
	m.e.ForgetTyped = func(any) {}
	m.e.LookPath = func(string) (string, error) { return "", errors.New("not found") }
	m.start()
	f.approve()
	m.ends(0)
	m.says("Set up Claude Code to report here?")
	if calls := strings.Join(m.runner.calls, "\n"); !strings.Contains(calls, claude+" plugin install ") {
		t.Errorf("ran: %s\n%s", calls, m.out)
	}
}

// A key pressed while the machine waited for the human is no answer to a question that was not
// on the screen yet.
func TestWhatWasTypedWhileWaitingIsNoAnswer(t *testing.T) {
	f := newRemoteFixture(t)
	m := f.machine("connect", f.url)
	stdin := strings.NewReader("\n\n")
	m.e.Stdin, m.e.IsTerminal = stdin, func(any) bool { return true }
	m.e.LookPath = func(name string) (string, error) { return "/usr/bin/" + name, nil }
	m.e.ForgetTyped = func(stream any) {
		if stream != any(stdin) || strings.Contains(m.out.String(), "[Y/n]") {
			t.Error("what was typed before must be forgotten before the first question")
		}
		stdin.Seek(0, io.SeekEnd)
	}
	m.start()
	f.approve()
	m.ends(0)
	if len(m.runner.calls) != 0 {
		t.Errorf("an agent was set up although nobody answered: %v", m.runner.calls)
	}
	m.says("aipm install claude", "aipm install codex")
}

// Connected is connected: an agent that cannot be set up is said, with the command to repeat.
func TestAFailingSetUpDoesNotUndoTheConnection(t *testing.T) {
	f := newRemoteFixture(t)
	m := f.machine("connect", f.url)
	m.e.Stdin, m.e.IsTerminal = strings.NewReader("\n\n"), func(any) bool { return true }
	m.e.LookPath = func(string) (string, error) { return "/bin/agent", nil }
	m.runner.fail = map[string]string{"claude plugin marketplace add": "disk full"}
	m.start()
	f.approve()
	m.ends(0)
	m.says("disk full", "aipm install claude")
	if _, err := os.Stat(filepath.Join(f.home, ".codex", "hooks.json")); err != nil {
		t.Error("the next agent was not set up")
	}
	if _, ok := f.saved(); !ok {
		t.Error("the connection is gone")
	}
}

// With a token the command may run in a script: it says how to go on and asks nothing.
func TestConnectingWithATokenAsksNoQuestions(t *testing.T) {
	f := newRemoteFixture(t)
	made, _ := f.svc.CreateAgentToken(context.Background(), "laptop")
	m := f.machine("connect", f.url, "--token", *made.Token)
	m.e.Stdin, m.e.IsTerminal = strings.NewReader("\n\n"), func(any) bool { return true }
	m.e.LookPath = func(string) (string, error) { return "/bin/agent", nil }
	m.start().ends(0)
	m.says("laptop", "aipm install claude")
	if len(m.runner.calls) != 0 || strings.Contains(m.out.String(), "[Y/n]") {
		t.Fatalf("asked or ran something: %v\n%s", m.runner.calls, m.out)
	}

	// AIPM_TOKEN counts like --token: nobody is asked to let this machine in.
	f.home = t.TempDir()
	m = f.machine("connect", f.url)
	m.env["AIPM_TOKEN"] = *made.Token
	m.start().ends(0)
	if rc, _ := f.saved(); rc.Token != *made.Token || len(f.svc.ListPairings()) != 0 {
		t.Fatalf("with AIPM_TOKEN: saved %+v, requests %+v", rc, f.svc.ListPairings())
	}
}

// Nobody typed the token that AIPM_TOKEN holds, so whoever it stops must hear where it is from.
func TestTheTokenInTheEnvironment(t *testing.T) {
	f := newRemoteFixture(t)
	ctx := context.Background()
	good, _ := f.svc.CreateAgentToken(ctx, "laptop")
	wrong := "aipm_" + strings.Repeat("0", 48)

	// Refused, on a new machine and on one that is connected already.
	for _, before := range []remoteConfig{{}, {URL: f.url, Token: *good.Token}} {
		if before.URL != "" {
			if err := saveRemote(f.home, before); err != nil {
				t.Fatal(err)
			}
		}
		m := f.machine("connect", f.url)
		m.env["AIPM_TOKEN"] = wrong
		m.start().ends(1)
		m.says("does not accept the token in AIPM_TOKEN", "unset AIPM_TOKEN", "aipm connect "+f.url)
		if rc, _ := f.saved(); rc != before {
			t.Errorf("saved %+v, want %+v", rc, before)
		}
	}

	// The admin token is saved, as with --token; the same command alone would only save it again.
	f.home = t.TempDir()
	m := f.machine("connect", f.url)
	m.env["AIPM_TOKEN"] = f.admin
	m.start().ends(0)
	m.says("admin token", "unset AIPM_TOKEN", "aipm connect "+f.url)
	if rc, _ := f.saved(); rc.Token != f.admin {
		t.Errorf("saved %+v", rc)
	}

	// A token given by hand is saved, but AIPM_TOKEN wins over it in every later command.
	f.home = t.TempDir()
	m = f.machine("connect", f.url, "--token", *good.Token)
	m.env["AIPM_TOKEN"] = wrong
	m.start().ends(0)
	m.says("AIPM_TOKEN is set here and wins over the saved token", "aipm install claude")
	if strings.Contains(m.out.String(), "now reports there") || strings.Contains(m.out.String(), "SET UP YOUR AGENTS") {
		t.Errorf("that is not so while AIPM_TOKEN is set:\n%s", m.out)
	}
	if rc, _ := f.saved(); rc.Token != *good.Token {
		t.Errorf("saved %+v", rc)
	}

	// The same token in both places is no trouble.
	m = f.machine("connect", f.url, "--token", *good.Token)
	m.env["AIPM_TOKEN"] = *good.Token
	m.start().ends(0)
	m.says("now reports there")
	if strings.Contains(m.out.String(), "AIPM_TOKEN") {
		t.Errorf("nothing to warn of:\n%s", m.out)
	}
}

// AIPM_TOKEN belongs to the server AIPM_URL names, and no other gets to see it.
func TestTheTokenInTheEnvironmentGoesToItsServerOnly(t *testing.T) {
	f := newRemoteFixture(t)
	made, _ := f.svc.CreateAgentToken(context.Background(), "laptop")
	var sent atomic.Bool
	between := f.behind(func(w http.ResponseWriter, r *http.Request, _ http.Handler) bool {
		if strings.Contains(r.Header.Get("Authorization"), *made.Token) {
			sent.Store(true)
		}
		return false
	})
	m := f.machine("connect", between.URL)
	m.env["AIPM_URL"], m.env["AIPM_TOKEN"] = "https://elsewhere.example.com", *made.Token
	m.start()
	f.approve()
	m.ends(0)
	m.says("AIPM_TOKEN is ignored", "https://elsewhere.example.com", "unset both")
	if rc, _ := f.saved(); sent.Load() || rc.Token == *made.Token {
		t.Fatalf("sent: %v, saved %+v", sent.Load(), rc)
	}

	// However the address of the same server is written.
	_, port, _ := strings.Cut(strings.TrimPrefix(f.url, "http://"), ":")
	for _, same := range []string{f.url, f.url + "/", "HTTP://127.0.0.1:" + port} {
		f.home = t.TempDir()
		m = f.machine("connect", f.url)
		m.env["AIPM_URL"], m.env["AIPM_TOKEN"] = same, *made.Token
		m.start().ends(0)
		if rc, _ := f.saved(); rc.Token != *made.Token {
			t.Errorf("AIPM_URL=%s: saved %+v", same, rc)
		}
	}
	for _, c := range []struct {
		env, to string
		want    bool
	}{
		{"", "https://aipm.example.com", true},
		{"https://aipm.example.com:443", "https://aipm.example.com", true},
		{"http://aipm.example.com:80/", "http://aipm.example.com", true},
		{"http://aipm.example.com", "https://aipm.example.com", false},
		{"https://aipm.example.com:8443", "https://aipm.example.com", false},
		{"nonsense", "https://aipm.example.com", false},
	} {
		l := &linking{app: &app{Env: Env{Getenv: func(string) string { return c.env }}}, to: remoteConfig{URL: c.to}}
		if got := l.envIsForThisServer(); got != c.want {
			t.Errorf("AIPM_URL=%q, connecting to %s: %v", c.env, c.to, got)
		}
	}
}

// --token "$TOKEN" in a script where TOKEN is not set: nobody is there to approve a code.
func TestAnEmptyTokenIsNotARequestToBeLetIn(t *testing.T) {
	f := newRemoteFixture(t)
	for _, args := range [][]string{{"--token", ""}, {"--token="}, {"--token", " "}, {"--token"}} {
		m := f.machine(append([]string{"connect", f.url}, args...)...).start()
		m.ends(2)
		m.says("--token is empty", "aipm connect <address>")
	}
	if list := f.svc.ListPairings(); len(list) != 0 {
		t.Fatalf("the human was bothered: %+v", list)
	}
}

func TestConnectSaysHowItIsUsed(t *testing.T) {
	f := newRemoteFixture(t)
	code, out, _ := f.run(map[string]string{"AIPM_HOME": f.home}, "", "connect")
	if code != 0 || !strings.Contains(out, "aipm connect <address>") {
		t.Fatalf("connect without arguments: %d %q", code, out)
	}
	if code, _, errOut := f.run(map[string]string{"AIPM_HOME": f.home}, "", "connect", "a.example.com", "b.example.com"); code != 2 || !strings.Contains(errOut, "aipm connect <address>") {
		t.Fatalf("two addresses: %d %q", code, errOut)
	}
}

// Who gave --ca has done what the other message asks for.
func TestACertificateForAnotherAddressIsCalledThat(t *testing.T) {
	failed := func(why error) string {
		return unreachable("https://10.9.9.1:7717", &url.Error{Op: "Get", URL: "https://10.9.9.1:7717", Err: &tls.CertificateVerificationError{Err: why}}).Error()
	}
	old := failed(x509.HostnameError{Certificate: &x509.Certificate{Subject: pkix.Name{CommonName: "10.9.9.1"}}, Host: "10.9.9.1"})
	if !strings.Contains(old, "does not name this address") || !strings.Contains(old, "subjectAltName") || strings.Contains(old, "add --ca") {
		t.Errorf("a certificate without the address: %s", old)
	}
	if unknown := failed(x509.UnknownAuthorityError{}); !strings.Contains(unknown, "add --ca CERT.pem") {
		t.Errorf("a certificate nobody vouches for: %s", unknown)
	}
}
