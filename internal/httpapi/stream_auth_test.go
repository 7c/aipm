package httpapi

import (
	"bufio"
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// openStream opens the live event stream and collects everything it delivers until it ends.
type openStream struct {
	t    *testing.T
	done chan struct{}
	mu   sync.Mutex
	got  strings.Builder
}

func (e *testEnv) openStream(opts ...reqOpt) *openStream {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	e.t.Cleanup(cancel)
	req, _ := http.NewRequestWithContext(ctx, "GET", e.srv.URL+"/api/v1/events/stream", nil)
	req.Header.Set("X-AIPM-Via", "cli") // like do
	for _, o := range opts {
		o(req)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	if res.StatusCode != 200 {
		res.Body.Close()
		e.t.Fatalf("the stream did not open: %d", res.StatusCode)
	}
	s := &openStream{t: e.t, done: make(chan struct{})}
	go func() {
		defer close(s.done)
		defer res.Body.Close()
		r := bufio.NewReader(res.Body)
		for {
			line, err := r.ReadString('\n')
			s.mu.Lock()
			s.got.WriteString(line)
			s.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	s.waitFor(": connected")
	return s
}

func (s *openStream) text() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.got.String()
}

// waitFor waits until the stream delivered text.
func (s *openStream) waitFor(text string) {
	s.t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !strings.Contains(s.text(), text) {
		if time.Now().After(deadline) {
			s.t.Fatalf("the stream never delivered %q; it delivered:\n%s", text, s.text())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// ended reports whether the server ended the stream within d.
func (s *openStream) ended(d time.Duration) bool {
	select {
	case <-s.done:
		return true
	case <-time.After(d):
		return false
	}
}

func TestAnOpenStreamEndsWhenItsAgentTokenIsRevoked(t *testing.T) {
	e := remoteEnv(t)
	admin := bearer(e.token)
	var made, ens obj
	if code := e.do("POST", "/api/v1/tokens", obj{"name": "leaked laptop"}, &made, admin); code != 201 {
		t.Fatalf("create token: %d", code)
	}
	agent := bearer(made["token"].(string))
	e.do("POST", "/api/v1/projects/ensure", obj{"location": "dev@studio:/srv/shop"}, &ens, admin)
	handle := ens["project"].(obj)["handle"].(string)

	stream := e.openStream(agent)
	// While the token is good the stream is live.
	e.do("POST", "/api/v1/projects/"+handle+"/notes", obj{"body": "First note, fine to read"}, nil, admin)
	stream.waitFor("First note, fine to read")

	if code := e.do("DELETE", "/api/v1/tokens/"+made["id"].(string), nil, nil, admin); code != 204 {
		t.Fatalf("revoke: %d", code)
	}
	if !stream.ended(2 * time.Second) {
		t.Fatal("the stream of a revoked token is still open two seconds after the token was revoked")
	}
	e.do("POST", "/api/v1/projects/"+handle+"/notes", obj{"body": "The prod password is hunter2, rotate it"}, nil, admin)
	time.Sleep(100 * time.Millisecond)
	got := stream.text()
	if strings.Contains(got, "hunter2") {
		t.Fatalf("the revoked token was sent what the human wrote afterwards:\n%s", got)
	}
	if strings.Contains(got, "token.revoked") {
		t.Fatalf("the revoked token was still sent the news of its own revocation:\n%s", got)
	}
	// Opening it again is refused like any other request.
	if res, _ := e.send("GET", "/api/v1/events/stream", nil, agent); res.StatusCode != 401 {
		t.Fatalf("reopening the stream with the revoked token: %d", res.StatusCode)
	}
	// The audit log says why the stream ended.
	recs := e.auditRecords(func(rec obj) bool { return rec["stream"] == "close" && rec["token"] == "leaked laptop" })
	said := false
	for _, rec := range recs {
		if rec["stream"] == "close" && rec["token"] == "leaked laptop" {
			reason, _ := rec["reason"].(string)
			said = said || strings.Contains(reason, "credentials")
		}
	}
	if !said {
		t.Error("the audit record of the closed stream should say that the credentials stopped being valid")
	}
}

func TestAnOpenStreamEndsWhenItsBrowserSignsOut(t *testing.T) {
	e := remoteEnv(t)
	admin := bearer(e.token)
	var ens obj
	e.do("POST", "/api/v1/projects/ensure", obj{"location": "dev@studio:/srv/shop"}, &ens, admin)
	handle := ens["project"].(obj)["handle"].(string)

	res, _ := e.send("POST", "/api/v1/login", obj{"token": e.token})
	c := cookieFrom(res)
	if c == nil {
		t.Fatal("no session cookie")
	}
	// A second browser stays signed in: signing one out must not end the other's stream.
	res, _ = e.send("POST", "/api/v1/login", obj{"token": e.token})
	other := cookieFrom(res)

	stream, kept := e.openStream(cookie(c)), e.openStream(cookie(other))
	e.do("POST", "/api/v1/projects/"+handle+"/todos", obj{"title": "Seen while signed in"}, nil, admin)
	stream.waitFor("Seen while signed in")
	kept.waitFor("Seen while signed in")

	if res, _ := e.send("POST", "/api/v1/logout", nil, cookie(c)); res.StatusCode != 204 {
		t.Fatalf("sign out: %d", res.StatusCode)
	}
	// Nothing else happens on the server: the stream must end because of the sign-out itself.
	if !stream.ended(2 * time.Second) {
		t.Fatal("the stream of a signed-out browser is still open two seconds after signing out")
	}
	e.do("POST", "/api/v1/projects/"+handle+"/todos", obj{"title": "Written after signing out"}, nil, admin)
	kept.waitFor("Written after signing out")
	if strings.Contains(stream.text(), "Written after signing out") {
		t.Fatal("the signed-out browser was sent what happened afterwards")
	}
	if kept.ended(50 * time.Millisecond) {
		t.Fatal("signing one browser out ended the stream of another")
	}
}

// A session that runs out while its stream is open: nothing signals that, so the stream
// looks again before every event and at every ping.
func TestAnOpenStreamEndsWhenItsSessionExpires(t *testing.T) {
	for _, how := range []string{"at the next event", "at the next ping"} {
		t.Run(how, func(t *testing.T) {
			var mu sync.Mutex
			offset := time.Duration(0)
			now := func() time.Time {
				mu.Lock()
				defer mu.Unlock()
				return time.Now().UTC().Add(offset)
			}
			e := newEnvAt(t, func(o *Options) {
				o.Auth, o.Loopback = true, false
				if how == "at the next ping" {
					o.StreamPing = 40 * time.Millisecond
				}
			}, now)
			admin := bearer(e.token)
			var ens obj
			e.do("POST", "/api/v1/projects/ensure", obj{"location": "dev@studio:/srv/shop"}, &ens, admin)
			handle := ens["project"].(obj)["handle"].(string)
			res, _ := e.send("POST", "/api/v1/login", obj{"token": e.token})
			stream := e.openStream(cookie(cookieFrom(res)))
			if stream.ended(150 * time.Millisecond) {
				t.Fatal("a stream with a valid session was ended")
			}

			mu.Lock()
			offset = 31 * 24 * time.Hour
			mu.Unlock()
			if how == "at the next event" {
				e.do("POST", "/api/v1/projects/"+handle+"/todos", obj{"title": "Written after the session ran out"}, nil, admin)
			}
			if !stream.ended(2 * time.Second) {
				t.Fatal("the stream of an expired session is still open")
			}
			if strings.Contains(stream.text(), "Written after the session ran out") {
				t.Fatal("an expired session was sent what happened afterwards")
			}
		})
	}
}

// Without remote mode nobody has credentials to lose: streams stay open.
func TestWithoutRemoteModeStreamsAreNotReChecked(t *testing.T) {
	e := newEnvWith(t, func(o *Options) { o.StreamPing = 30 * time.Millisecond })
	stream := e.openStream()
	e.do("POST", "/api/v1/projects/ensure", obj{"location": "/opt/shop"}, nil)
	stream.waitFor("project.created")
	stream.waitFor(": ping")
	if stream.ended(100 * time.Millisecond) {
		t.Fatal("a local stream was ended")
	}
}
