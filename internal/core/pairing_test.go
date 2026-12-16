package core

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

const testAdmin = "the-admin-token-in-force"

func ask(t *testing.T, s *Service, kind gen.PairingKind, name, address string) gen.PairingAsked {
	t.Helper()
	asked, err := s.AskPairing(kind, name, address)
	if err != nil {
		t.Fatalf("ask: %v", err)
	}
	return asked
}

func collect(s *Service, secret string) (PairingHandover, error) {
	return s.CollectPairing(ctx, testAdmin, secret, 0, Browser{})
}

func errStatus(err error) int {
	var ce *Error
	if errors.As(err, &ce) {
		return ce.Status
	}
	return 0
}

func tokenCount(t *testing.T, s *Service) int {
	t.Helper()
	list, err := s.ListAgentTokens(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return len(list)
}

func pairingState(s *Service, id string) gen.PairingState {
	for _, p := range s.ListPairings() {
		if p.Id == id {
			return p.State
		}
	}
	return ""
}

// The whole way: a machine asks, the human approves, the machine collects its own token.
func TestPairingAMachine(t *testing.T) {
	s, clock := newTestService(t)
	asked := ask(t, s, gen.PairingAgent, "  mac \n book ", "100.64.0.7")
	if asked.Name != "mac book" || asked.ExpiresIn != 600 || clock.now().Add(10*time.Minute).Sub(asked.ExpiresAt).Abs() > time.Second {
		t.Fatalf("asked: %+v", asked)
	}
	if !regexp.MustCompile(`^[BCDFGHJKLMNPQRSTVWXZ]{4}-[BCDFGHJKLMNPQRSTVWXZ]{4}$`).MatchString(asked.Code) {
		t.Fatalf("code %q", asked.Code)
	}
	if !regexp.MustCompile(`^aipm_ask_[0-9a-f]{64}$`).MatchString(asked.Secret) {
		t.Fatalf("secret %q", asked.Secret)
	}

	// What the human sees: everything to compare, and not the secret.
	list := s.ListPairings()
	if len(list) != 1 || list[0].Id != asked.Id || list[0].Code != asked.Code || list[0].Address != "100.64.0.7" ||
		list[0].Name != "mac book" || list[0].State != gen.PairingWaiting || list[0].Kind != gen.PairingAgent {
		t.Fatalf("list: %+v", list)
	}

	// Asking gives nothing by itself.
	out, err := collect(s, asked.Secret)
	if err != nil || out.State != gen.PairingWaiting || out.Token != nil || out.Session != "" {
		t.Fatalf("before the answer: %+v %v", out, err)
	}
	if tokenCount(t, s) != 0 {
		t.Fatal("a token exists before anybody approved")
	}

	// Approving makes no credential either; collecting does.
	if _, err := s.ApprovePairing(asked.Id); err != nil {
		t.Fatal(err)
	}
	if tokenCount(t, s) != 0 {
		t.Fatal("a token exists before it was collected")
	}
	out, err = collect(s, asked.Secret)
	if err != nil || out.State != gen.PairingApproved || out.Token == nil || *out.Name != "mac book" || out.Session != "" {
		t.Fatalf("collect: %+v %v", out, err)
	}
	if name, ok := s.AgentTokenName(ctx, *out.Token); !ok || name != "mac book" {
		t.Fatalf("the collected token is not valid: %q %v", name, ok)
	}
	if got := pairingState(s, asked.Id); got != gen.PairingCollected {
		t.Fatalf("state after collecting: %s", got)
	}
	tokens, _ := s.ListAgentTokens(ctx)
	if len(tokens) != 1 || tokens[0].Address == nil || *tokens[0].Address != "100.64.0.7" {
		t.Fatalf("the token does not say where it was paired from: %+v", tokens)
	}

	// The record says who was let in, and no secret or code.
	events, _ := s.ListEvents(ctx, "", 0, 50)
	if len(events) != 1 || events[0].Type != "token.created" || events[0].Data["pairing_id"] != asked.Id || events[0].Data["address"] != "100.64.0.7" {
		t.Fatalf("events: %+v", events)
	}

	// Ten minutes after it was made the request is forgotten; the token lives on.
	clock.advance(10 * time.Minute)
	if _, err := collect(s, asked.Secret); errStatus(err) != 404 {
		t.Fatalf("collect after the request ran out: %v", err)
	}
	if len(s.ListPairings()) != 0 {
		t.Fatal("a request outlives its ten minutes")
	}
	if _, ok := s.AgentTokenName(ctx, *out.Token); !ok {
		t.Fatal("the token ended with the request")
	}
}

func TestPairingABrowser(t *testing.T) {
	s, _ := newTestService(t)
	asked := ask(t, s, gen.PairingBrowser, "Safari on iPhone", "100.64.0.9")
	if _, err := s.ApprovePairing(asked.Id); err != nil {
		t.Fatal(err)
	}
	out, err := collect(s, asked.Secret)
	if err != nil || out.State != gen.PairingApproved || out.Session == "" || out.Token != nil {
		t.Fatalf("collect: %+v %v", out, err)
	}
	if !s.HumanSessionValid(ctx, testAdmin, out.Session) {
		t.Fatal("the browser is not signed in")
	}
	// It belongs to the admin token like any sign-in.
	if s.HumanSessionValid(ctx, "a-new-admin-token", out.Session) {
		t.Fatal("a paired browser outlives the admin token")
	}
	if tokenCount(t, s) != 0 {
		t.Fatal("a browser was given an agent token")
	}
	browsers, err := s.ListBrowsers(ctx, testAdmin, out.Session)
	if err != nil || len(browsers) != 1 || browsers[0].Name != "Safari on iPhone" || *browsers[0].Address != "100.64.0.9" || !browsers[0].Current {
		t.Fatalf("browsers: %+v %v", browsers, err)
	}
}

// An answer can get lost, and two collectors can ask at once: there is one credential.
func TestCollectingAgainGivesTheSameCredential(t *testing.T) {
	s, _ := newTestService(t)
	for _, kind := range []gen.PairingKind{gen.PairingAgent, gen.PairingBrowser} {
		asked := ask(t, s, kind, "macbook", "100.64.0.7")
		var wg sync.WaitGroup
		results := make([]PairingHandover, 8)
		for i := range results {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for { // a newer collector sends an older one away with "waiting"
					out, err := s.CollectPairing(ctx, testAdmin, asked.Secret, 5*time.Second, Browser{})
					if err != nil {
						t.Errorf("collect: %v", err)
						return
					}
					if out.State != gen.PairingWaiting {
						results[i] = out
						return
					}
				}
			}()
		}
		time.Sleep(20 * time.Millisecond)
		if _, err := s.ApprovePairing(asked.Id); err != nil {
			t.Fatal(err)
		}
		wg.Wait()
		again, err := collect(s, asked.Secret)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range results {
			if r.Session != again.Session || deref(r.Token, "") != deref(again.Token, "") || (r.Session == "" && r.Token == nil) {
				t.Fatalf("%s: different credentials: %+v and %+v", kind, r, again)
			}
		}
	}
	browsers, _ := s.ListBrowsers(ctx, testAdmin, "")
	if n := tokenCount(t, s); n != 1 || len(browsers) != 1 {
		t.Fatalf("%d tokens and %d browsers from one request each", n, len(browsers))
	}
}

// A database that does not answer in time says nothing about the credential. The asker must
// hear of trouble, and ask again, not that its request is over.
func TestCollectingAgainFromABusyDatabase(t *testing.T) {
	for _, kind := range []gen.PairingKind{gen.PairingAgent, gen.PairingBrowser} {
		s, _ := newTestService(t)
		s.pairings.patience = 50 * time.Millisecond
		asked := ask(t, s, kind, "macbook", "100.64.0.7")
		s.ApprovePairing(asked.Id)
		first, err := collect(s, asked.Secret)
		if err != nil {
			t.Fatal(err)
		}
		busy, err := s.db.Begin() // takes the only connection
		if err != nil {
			t.Fatal(err)
		}
		if _, err := collect(s, asked.Secret); err == nil || errStatus(err) == 404 {
			t.Errorf("%s: collecting from a busy database: %v", kind, err)
		}
		busy.Rollback()
		again, err := collect(s, asked.Secret)
		if err != nil || again.Session != first.Session || deref(again.Token, "") != deref(first.Token, "") {
			t.Errorf("%s: afterwards: %+v %v", kind, again, err)
		}
	}
}

// What was revoked stays revoked: collecting again must not bring it back.
func TestARevokedCredentialIsNotHandedOutAgain(t *testing.T) {
	s, _ := newTestService(t)
	machine := ask(t, s, gen.PairingAgent, "macbook", "100.64.0.7")
	s.ApprovePairing(machine.Id)
	if _, err := collect(s, machine.Secret); err != nil {
		t.Fatal(err)
	}
	tokens, _ := s.ListAgentTokens(ctx)
	if err := s.RevokeAgentToken(ctx, tokens[0].Id); err != nil {
		t.Fatal(err)
	}
	if _, err := collect(s, machine.Secret); errStatus(err) != 404 || tokenCount(t, s) != 0 {
		t.Fatalf("collect after revoking: %v, %d tokens", err, tokenCount(t, s))
	}

	browser := ask(t, s, gen.PairingBrowser, "Safari on iPhone", "100.64.0.9")
	s.ApprovePairing(browser.Id)
	out, err := collect(s, browser.Secret)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EndHumanSession(ctx, testAdmin, out.Session); err != nil {
		t.Fatal(err)
	}
	if _, err := collect(s, browser.Secret); errStatus(err) != 404 {
		t.Fatalf("collect after signing out: %v", err)
	}
}

func TestPairingTransitions(t *testing.T) {
	cases := []struct {
		name  string
		steps string // a approve, r refuse, c collect, x cancel, . ten minutes pass
		codes []int  // status per step, 0 is success
		want  gen.PairingState
	}{
		{"approve twice", "aa", []int{0, 0}, gen.PairingApproved},
		{"approve after collecting", "aca", []int{0, 0, 0}, gen.PairingCollected},
		{"refuse", "rc", []int{0, 0}, gen.PairingRefused},
		{"refuse twice", "rr", []int{0, 0}, gen.PairingRefused},
		{"a late approve does not turn a refusal round", "ra", []int{0, 404}, gen.PairingRefused},
		{"refuse before it was collected", "arc", []int{0, 0, 0}, gen.PairingRefused},
		{"refuse after it was collected says so", "acr", []int{0, 0, 409}, gen.PairingCollected},
		{"cancel", "xc", []int{0, 404}, gen.PairingCancelled},
		{"approve after cancel", "xa", []int{0, 404}, gen.PairingCancelled},
		{"cancel after approve", "axc", []int{0, 0, 404}, gen.PairingCancelled},
		{"cancel after collecting keeps the credential", "acxc", []int{0, 0, 0, 0}, gen.PairingCollected},
		{"cancel after refuse", "rx", []int{0, 0}, gen.PairingRefused},
		{"approve too late", ".a", []int{0, 404}, ""},
		{"refuse too late", ".r", []int{0, 404}, ""},
		{"collect too late", "a.c", []int{0, 0, 404}, ""},
	}
	for _, c := range cases {
		s, clock := newTestService(t)
		asked := ask(t, s, gen.PairingAgent, "macbook", "100.64.0.7")
		for i, step := range c.steps {
			var err error
			switch step {
			case 'a':
				_, err = s.ApprovePairing(asked.Id)
			case 'r':
				_, err = s.RefusePairing(asked.Id)
			case 'c':
				_, err = collect(s, asked.Secret)
			case 'x':
				s.CancelPairing(asked.Secret)
			case '.':
				clock.advance(10 * time.Minute)
			}
			if errStatus(err) != c.codes[i] || (err != nil && c.codes[i] == 0) {
				t.Errorf("%s: step %d (%c): %v, want %d", c.name, i+1, step, err, c.codes[i])
			}
		}
		if got := pairingState(s, asked.Id); got != c.want {
			t.Errorf("%s: ends as %q, want %q", c.name, got, c.want)
		}
		if wantToken := c.want == gen.PairingCollected; (tokenCount(t, s) == 1) != wantToken {
			t.Errorf("%s: %d tokens", c.name, tokenCount(t, s))
		}
	}
	s, _ := newTestService(t)
	for _, f := range []func(string) (gen.Pairing, error){s.ApprovePairing, s.RefusePairing} {
		if _, err := f("pair_unknown"); errStatus(err) != 404 {
			t.Errorf("unknown request: %v", err)
		}
	}
	if _, err := collect(s, "aipm_ask_"+strings.Repeat("0", 64)); errStatus(err) != 404 {
		t.Errorf("unknown secret: %v", err)
	}
	s.CancelPairing("nothing") // no such request is fine
}

// A refusal and a pickup at the same moment: whoever comes second hears the truth.
func TestRefuseAgainstCollect(t *testing.T) {
	for i := 0; i < 20; i++ {
		s, _ := newTestService(t)
		asked := ask(t, s, gen.PairingAgent, "macbook", "100.64.0.7")
		s.ApprovePairing(asked.Id)
		var wg sync.WaitGroup
		var out PairingHandover
		var collectErr, refuseErr error
		wg.Add(2)
		go func() { defer wg.Done(); out, collectErr = collect(s, asked.Secret) }()
		go func() { defer wg.Done(); _, refuseErr = s.RefusePairing(asked.Id) }()
		wg.Wait()
		if collectErr != nil {
			t.Fatal(collectErr)
		}
		got := out.State == gen.PairingApproved
		if refused := refuseErr == nil; got == refused || (got && tokenCount(t, s) != 1) || (!got && tokenCount(t, s) != 0) {
			t.Fatalf("collected=%v refused=%v tokens=%d", got, refused, tokenCount(t, s))
		}
	}
}

func TestCollectWaitsForTheAnswer(t *testing.T) {
	s, _ := newTestService(t)
	answered := func(secret string, wait time.Duration) (chan PairingHandover, context.CancelFunc) {
		c, cancel := context.WithCancel(ctx)
		ch := make(chan PairingHandover, 1)
		go func() {
			out, err := s.CollectPairing(c, testAdmin, secret, wait, Browser{})
			if err == nil {
				ch <- out
			}
			close(ch)
		}()
		time.Sleep(30 * time.Millisecond) // parked now
		return ch, cancel
	}
	within := func(ch chan PairingHandover, what string) PairingHandover {
		t.Helper()
		select {
		case out := <-ch:
			return out
		case <-time.After(3 * time.Second):
			t.Fatalf("%s: the one who asked was not woken", what)
			return PairingHandover{}
		}
	}

	asked := ask(t, s, gen.PairingAgent, "one", "100.64.0.7")
	ch, _ := answered(asked.Secret, time.Minute)
	s.ApprovePairing(asked.Id)
	if out := within(ch, "approve"); out.State != gen.PairingApproved || out.Token == nil {
		t.Fatalf("woken with %+v", out)
	}

	asked = ask(t, s, gen.PairingAgent, "two", "100.64.0.7")
	ch, _ = answered(asked.Secret, time.Minute)
	s.RefusePairing(asked.Id)
	if out := within(ch, "refuse"); out.State != gen.PairingRefused || out.Token != nil {
		t.Fatalf("woken with %+v", out)
	}

	// One connection is held per request: a newer one sends the older away.
	asked = ask(t, s, gen.PairingAgent, "three", "100.64.0.7")
	older, _ := answered(asked.Secret, time.Minute)
	newer, _ := answered(asked.Secret, time.Minute)
	if out := within(older, "second collector"); out.State != gen.PairingWaiting {
		t.Fatalf("the older collector got %+v", out)
	}
	s.ApprovePairing(asked.Id)
	if out := within(newer, "approve after the second collector"); out.State != gen.PairingApproved {
		t.Fatalf("the newer collector got %+v", out)
	}

	// Nothing happens: the answer comes when the wait is over.
	asked = ask(t, s, gen.PairingAgent, "four", "100.64.0.7")
	ch, _ = answered(asked.Secret, 50*time.Millisecond)
	if out := within(ch, "end of the wait"); out.State != gen.PairingWaiting {
		t.Fatalf("after the wait: %+v", out)
	}

	// The one who asked hangs up: nothing is left parked, and nothing is lost.
	ch, hangUp := answered(asked.Secret, time.Minute)
	hangUp()
	if _, open := <-ch; open {
		t.Fatal("an answer after hanging up")
	}
	s.ApprovePairing(asked.Id)
	if out, err := collect(s, asked.Secret); err != nil || out.Token == nil {
		t.Fatalf("after hanging up: %+v %v", out, err)
	}
	if d := clampWait(time.Hour, time.Hour); d != 25*time.Second {
		t.Fatalf("a wait of an hour is held for %s", d)
	}
	if d := clampWait(20*time.Second, 5*time.Second); d != 5*time.Second {
		t.Fatalf("a wait beyond the end of the request is held for %s", d)
	}
	if d := clampWait(-time.Second, time.Minute); d != 0 {
		t.Fatalf("a negative wait is held for %s", d)
	}
}

// The one who hangs up while its token is being made finds it on the next try.
func TestHangingUpWhileCollectingLosesNothing(t *testing.T) {
	s, _ := newTestService(t)
	asked := ask(t, s, gen.PairingAgent, "macbook", "100.64.0.7")
	s.ApprovePairing(asked.Id)
	gone, cancel := context.WithCancel(ctx)
	cancel()
	first, firstErr := s.CollectPairing(gone, testAdmin, asked.Secret, 0, Browser{})
	second, err := collect(s, asked.Secret)
	if err != nil || second.Token == nil || tokenCount(t, s) != 1 {
		t.Fatalf("second try: %+v %v, %d tokens", second, err, tokenCount(t, s))
	}
	if firstErr == nil && *first.Token != *second.Token {
		t.Fatal("two tokens")
	}
}

func TestPairingLimits(t *testing.T) {
	s, clock := newTestService(t)
	// Five may wait from one address.
	var last gen.PairingAsked
	for i := 0; i < 5; i++ {
		last = ask(t, s, gen.PairingAgent, "macbook", "100.64.0.7")
	}
	if _, err := s.AskPairing(gen.PairingAgent, "macbook", "100.64.0.7"); errStatus(err) != 429 {
		t.Fatalf("a sixth waiting request: %v", err)
	}
	// Another address is not held up by that.
	ask(t, s, gen.PairingAgent, "other", "100.64.0.8")
	// Cancelling makes room to wait, and still counts: asking and cancelling in a loop ends.
	made := 5
	for s.CancelPairing(last.Secret); made < 100; made++ {
		next, err := s.AskPairing(gen.PairingAgent, "macbook", "100.64.0.7")
		if err != nil {
			if errStatus(err) != 429 {
				t.Fatal(err)
			}
			break
		}
		s.CancelPairing(next.Secret)
	}
	if made != 20 {
		t.Fatalf("one address made %d requests in ten minutes, want 20", made)
	}
	clock.advance(10 * time.Minute)
	ask(t, s, gen.PairingAgent, "macbook", "100.64.0.7")

	// Many addresses together have a limit too, and a block of IPv6 addresses is one address.
	s, _ = newTestService(t)
	for i := 0; i < 5; i++ {
		ask(t, s, gen.PairingAgent, "v6", "2001:db8:1:2::"+string(rune('a'+i)))
	}
	if _, err := s.AskPairing(gen.PairingAgent, "v6", "2001:db8:1:2:ffff::1"); errStatus(err) != 429 {
		t.Fatalf("a sixth request from one IPv6 network: %v", err)
	}
	// Not on Tailscale, where every machine of a network is in one /64 and cannot choose its address.
	for i := 0; i < 5; i++ {
		ask(t, s, gen.PairingAgent, "tail", "fd7a:115c:a1e0::1a")
	}
	if _, err := s.AskPairing(gen.PairingAgent, "tail", "fd7a:115c:a1e0::1a"); errStatus(err) != 429 {
		t.Fatalf("a sixth request from one machine on Tailscale: %v", err)
	}
	ask(t, s, gen.PairingAgent, "tail", "fd7a:115c:a1e0::7c01:2b09")
	waiting := 11
	for i := 0; i < 100; i++ {
		if _, err := s.AskPairing(gen.PairingAgent, "many", "10.0.0."+string(rune('0'+i%10))+string(rune('0'+i/10))); err != nil {
			break
		}
		waiting++
	}
	if waiting != 20 {
		t.Fatalf("%d requests wait at once, want at most 20", waiting)
	}
	// The human can always make a sign-in link, whatever strangers do.
	if _, err := s.NewLoginSecret(); err != nil {
		t.Fatalf("login link while strangers fill the list: %v", err)
	}
}

// A name the request is accepted with is a name the token can have.
func TestCredentialNames(t *testing.T) {
	long := strings.Repeat("Ж", 60)
	for _, c := range []struct{ in, want string }{
		{"macbook", "macbook"},
		{"  a \t b\n", "a b"},
		{long, long},
		{"mac‮koob​", "mackoob"}, // no text direction tricks, nothing invisible
		{"\x1b[31mred\a", "[31mred"},
		{"macbook\u3164", "macbook"}, // a letter by the book, drawn as nothing
		{"\u115f\u1160\uffa0\u2800a", "a"},
	} {
		s, _ := newTestService(t)
		asked := ask(t, s, gen.PairingAgent, c.in, "100.64.0.7")
		s.ApprovePairing(asked.Id)
		out, err := collect(s, asked.Secret)
		if err != nil || asked.Name != c.want || *out.Name != c.want {
			t.Errorf("%q: asked as %q, let in as %+v, %v", c.in, asked.Name, out, err)
		}
		if made, err := s.CreateAgentToken(ctx, c.in); err != nil || made.Name != c.want {
			t.Errorf("%q as a token made by hand: %q %v", c.in, made.Name, err)
		}
	}
	s, _ := newTestService(t)
	for _, bad := range []string{"", "  ", "\u3164", "\u2800", "​‮", long + "Ж"} {
		if _, err := s.AskPairing(gen.PairingAgent, bad, "100.64.0.7"); errStatus(err) != 400 {
			t.Errorf("name %q: %v", bad, err)
		}
	}
	if _, err := s.AskPairing("admin", "x", "100.64.0.7"); errStatus(err) != 400 {
		t.Errorf("an unknown kind: %v", err)
	}
}

// Two machines of one name stay apart in the list, so the human revokes the right one.
func TestATakenTokenNameGetsANumber(t *testing.T) {
	s, _ := newTestService(t)
	names := []string{}
	for _, name := range []string{"macbook", "macbook", "macbook", strings.Repeat("x", 60), strings.Repeat("x", 60)} {
		asked := ask(t, s, gen.PairingAgent, name, "100.64.0.7")
		s.ApprovePairing(asked.Id)
		out, err := collect(s, asked.Secret)
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, *out.Name)
	}
	want := []string{"macbook", "macbook (2)", "macbook (3)", strings.Repeat("x", 60), strings.Repeat("x", 56) + " (2)"}
	if strings.Join(names, "|") != strings.Join(want, "|") {
		t.Fatalf("names %q, want %q", names, want)
	}
	// The human sees the name that is in the list of tokens, not the one that was asked for.
	for i, p := range s.ListPairings() {
		if p.Name != want[i] {
			t.Errorf("request %d is shown as %q, want %q", i, p.Name, want[i])
		}
	}
}

// Strangers can ask as often as they are let: nothing of it is stored or shown to agents.
func TestAskingLeavesNothingInTheDatabase(t *testing.T) {
	s, _ := newTestService(t)
	a := ask(t, s, gen.PairingAgent, "one", "100.64.0.7")
	b := ask(t, s, gen.PairingBrowser, "two", "100.64.0.7")
	s.CancelPairing(a.Secret)
	s.RefusePairing(b.Id)
	if events, _ := s.ListEvents(ctx, "", 0, 50); len(events) != 0 {
		t.Fatalf("events: %+v", events)
	}
}

func TestPairingsChangedIsANudge(t *testing.T) {
	s, _ := newTestService(t)
	nudged := func(what string, f func()) {
		t.Helper()
		ch := s.PairingsChanged()
		select {
		case <-ch:
			t.Fatalf("%s: nudged before anything happened", what)
		default:
		}
		f()
		select {
		case <-ch:
		default:
			t.Errorf("%s: no nudge", what)
		}
	}
	var a, b gen.PairingAsked
	nudged("ask", func() { a = ask(t, s, gen.PairingAgent, "one", "100.64.0.7") })
	nudged("approve", func() { s.ApprovePairing(a.Id) })
	nudged("collect", func() { collect(s, a.Secret) })
	nudged("ask again", func() { b = ask(t, s, gen.PairingAgent, "two", "100.64.0.7") })
	nudged("cancel", func() { s.CancelPairing(b.Secret) })
}

func TestOneTimeLoginSecrets(t *testing.T) {
	s, clock := newTestService(t)
	link, err := s.NewLoginSecret()
	if err != nil {
		t.Fatal(err)
	}
	if len(s.ListPairings()) != 0 {
		t.Fatal("a sign-in link is shown as a request to approve")
	}
	out, err := s.CollectPairing(ctx, testAdmin, link.Secret, 0, Browser{Name: "Firefox on Linux", Address: "100.64.0.3"})
	if err != nil || out.State != gen.PairingApproved || !s.HumanSessionValid(ctx, testAdmin, out.Session) {
		t.Fatalf("link: %+v %v", out, err)
	}
	// It works once: whoever finds it later in a chat or a history gets nothing.
	if _, err := collect(s, link.Secret); errStatus(err) != 404 {
		t.Fatalf("the link worked twice: %v", err)
	}
	browsers, _ := s.ListBrowsers(ctx, testAdmin, "")
	if len(browsers) != 1 || browsers[0].Name != "Firefox on Linux" || *browsers[0].Address != "100.64.0.3" {
		t.Fatalf("browsers: %+v", browsers)
	}

	link, _ = s.NewLoginSecret()
	clock.advance(10 * time.Minute)
	if _, err := collect(s, link.Secret); errStatus(err) != 404 {
		t.Fatalf("an old link: %v", err)
	}
}

// The human sees which browsers are signed in, and can sign out one they lost or let in by mistake.
func TestSignedInBrowsers(t *testing.T) {
	s, clock := newTestService(t)
	mine, _, _ := s.NewHumanSession(ctx, testAdmin, Browser{Name: "Chrome on Mac", Address: "100.64.0.2"})
	clock.advance(time.Minute)
	phone, _, _ := s.NewHumanSession(ctx, testAdmin, Browser{Name: "Safari on iPhone", Address: "100.64.0.9"})
	s.NewHumanSession(ctx, "an-older-admin-token", Browser{Name: "Signed out with the old token"})

	list, err := s.ListBrowsers(ctx, testAdmin, mine)
	if err != nil || len(list) != 2 || !list[0].Current || list[1].Current || list[1].Name != "Safari on iPhone" {
		t.Fatalf("browsers: %+v %v", list, err)
	}
	changed := s.CredentialsChanged()
	if err := s.SignOutBrowser(ctx, testAdmin, list[1].Id); err != nil {
		t.Fatal(err)
	}
	select {
	case <-changed:
	default:
		t.Error("the open stream of that browser is not looked at again")
	}
	if s.HumanSessionValid(ctx, testAdmin, phone) || !s.HumanSessionValid(ctx, testAdmin, mine) {
		t.Fatal("the wrong browser was signed out")
	}
	if err := s.SignOutBrowser(ctx, testAdmin, list[1].Id); errStatus(err) != 404 {
		t.Fatalf("signing out twice: %v", err)
	}
	events, _ := s.ListEvents(ctx, "", 0, 50)
	if events[0].Type != "browser.signed_out" || events[len(events)-1].Type != "browser.signed_in" {
		t.Fatalf("events: %+v", events)
	}
}

// Browsers signed in before this version stay signed in and can be signed out one by one.
func TestBrowsersFromBeforeTheListAreKept(t *testing.T) {
	s, clock := newTestService(t)
	if _, err := s.db.Exec(`DELETE FROM human_sessions`); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"one", "two"} {
		if _, err := s.db.Exec(`INSERT INTO human_sessions (hash, created_at, expires_at) VALUES (?, ?, ?)`,
			sessionKey(testAdmin, v), ts(clock.now()), ts(clock.now().Add(time.Hour))); err != nil {
			t.Fatal(err)
		}
	}
	// As an older version leaves them that ran for a while after this one.
	dir := s.DataDir
	s.Close()
	s, err := Open(Options{DataDir: dir, Version: "test", Now: clock.now})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	list, err := s.ListBrowsers(ctx, testAdmin, "one")
	if err != nil || len(list) != 2 || list[0].Id == "" || list[0].Id == list[1].Id || list[0].Name == "" {
		t.Fatalf("browsers: %+v %v", list, err)
	}
	if !s.HumanSessionValid(ctx, testAdmin, "one") {
		t.Fatal("an earlier sign-in ended")
	}
}

// Signing one browser out ends that one, whatever the list says about the others.
func TestSigningOutEndsOneBrowser(t *testing.T) {
	s, clock := newTestService(t)
	for _, v := range []string{"one", "two"} {
		if _, err := s.db.Exec(`INSERT INTO human_sessions (hash, created_at, expires_at) VALUES (?, ?, ?)`,
			sessionKey(testAdmin, v), ts(clock.now()), ts(clock.now().Add(time.Hour))); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.EndHumanSession(ctx, testAdmin, "one"); err != nil {
		t.Fatal(err)
	}
	if s.HumanSessionValid(ctx, testAdmin, "one") || !s.HumanSessionValid(ctx, testAdmin, "two") {
		t.Fatal("signing out one browser should end that one and no other")
	}
}

// Too late to refuse: the human is told which token to revoke, by the name in the list.
func TestRefusingTooLateNamesTheToken(t *testing.T) {
	s, _ := newTestService(t)
	if _, err := s.CreateAgentToken(ctx, "macbook"); err != nil {
		t.Fatal(err)
	}
	asked := ask(t, s, gen.PairingAgent, "macbook", "100.64.0.7")
	s.ApprovePairing(asked.Id)
	if _, err := collect(s, asked.Secret); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RefusePairing(asked.Id); errStatus(err) != 409 || !strings.Contains(err.Error(), "macbook (2)") {
		t.Fatalf("refusing too late: %v", err)
	}
}
