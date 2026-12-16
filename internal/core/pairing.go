package core

import (
	"cmp"
	"context"
	"crypto/rand"
	"math/big"
	"net/http"
	"net/netip"
	"sort"
	"sync"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// Pairing: somebody without credentials asks to be let in, and the human approves it in a
// browser that is signed in.
//
// A machine asks for an agent token of its own; a browser asks to be signed in, which makes
// it the human. The request shows a short code on both sides for the human to compare, and
// carries a long secret only the one who asked holds. The credential is made when that one
// collects it, never at approval, so an approved request nobody collects lets nobody in.
//
// Requests live ten minutes, in memory only. Nothing a stranger sends reaches the database
// or the event log that agents can read; a restart forgets open requests and the one who
// asked simply asks again. Every request stays in the map until its ten minutes are over,
// whatever became of it: the limits count requests made, so asking and cancelling in a loop
// ends, and the human's screen can tell how a request ended.

const (
	// PairingTTL is how long a request to be let in lasts.
	PairingTTL = 10 * time.Minute
	// PairingSecretPrefix starts the secret of every request, so one is easy to recognise
	// (the audit log masks it).
	PairingSecretPrefix = "aipm_ask_"

	maxCollectWait = 25 * time.Second

	// Limits for requests made within PairingTTL, and for those waiting for an answer.
	maxAskedPerAddress, maxAsked     = 20, 60
	maxWaitingPerAddress, maxWaiting = 5, 20

	// codeLetters has no vowels (no words) and no letters that look alike (RFC 8628).
	codeLetters = "BCDFGHJKLMNPQRSTVWXZ"
)

type pairing struct {
	id, name, address, code, hash string
	kind                          gen.PairingKind
	link                          bool // a one-time sign-in link: approved from the start, collected once
	state                         gen.PairingState
	created, expires              time.Time

	// The credential, once collected. Its value stays in memory until the request is over,
	// so that an answer lost on the way can be given again.
	credentialID, value string
	madeName            string

	woken  chan struct{} // closed when the state changes
	parked chan struct{} // closed to send the waiting collector away; nil when none waits
}

type pairings struct {
	// patience is how long the database may take to make a credential or look one up.
	patience time.Duration
	// mu guards every request and every change of state, also while a credential is written
	// to the database: two collectors, or a collector and a refusal, then come one after the
	// other. Nobody waits for an answer while holding it.
	mu     sync.Mutex
	byHash map[string]*pairing

	changedMu sync.Mutex
	changed   chan struct{}
}

func (p *pairings) init() {
	p.patience, p.byHash, p.changed = 5*time.Second, map[string]*pairing{}, make(chan struct{})
}

// PairingsChanged returns a channel that is closed the next time a request to be let in
// appears or changes. It is a nudge for the human's screen; nothing is stored.
func (s *Service) PairingsChanged() <-chan struct{} {
	s.pairings.changedMu.Lock()
	defer s.pairings.changedMu.Unlock()
	return s.pairings.changed
}

func (p *pairings) nudge() {
	p.changedMu.Lock()
	close(p.changed)
	p.changed = make(chan struct{})
	p.changedMu.Unlock()
}

// sweep forgets the requests whose time is over. The caller holds mu.
func (p *pairings) sweep(now time.Time) {
	for hash, r := range p.byHash {
		if !now.Before(r.expires) {
			delete(p.byHash, hash)
		}
	}
}

// set moves a request to a new state and wakes whoever waits for it. The caller holds mu.
func (p *pairings) set(r *pairing, state gen.PairingState) {
	r.state = state
	close(r.woken)
	r.woken = make(chan struct{})
	p.nudge()
}

func (r *pairing) secondsLeft(now time.Time) int {
	return int((r.expires.Sub(now) + time.Second - 1) / time.Second)
}

func (r *pairing) view(now time.Time) gen.Pairing {
	name := cmp.Or(r.madeName, r.name) // as it stands in the list of tokens, once it is there
	return gen.Pairing{Id: r.id, Kind: r.kind, Name: name, Address: r.address, Code: r.code, State: r.state,
		CreatedAt: r.created, ExpiresAt: r.expires, ExpiresIn: r.secondsLeft(now)}
}

// tailscale6 is where Tailscale and Headscale take the IPv6 addresses of their machines from.
var tailscale6 = netip.MustParsePrefix("fd7a:115c:a1e0::/48")

// addressKey is what the limits count by: one IPv4 address, or one IPv6 network, because
// whoever has one address of a /64 has all of them. On Tailscale that is not so: there a whole
// network of machines is in one /64, and each has the address it was given.
func addressKey(address string) string {
	ip, err := netip.ParseAddr(address)
	if err != nil {
		return address
	}
	ip = ip.Unmap().WithZone("")
	if ip.Is4() || tailscale6.Contains(ip) {
		return ip.String()
	}
	net, _ := ip.Prefix(64)
	return net.String()
}

func newCode() (string, error) {
	out := make([]byte, 0, 9)
	for i := 0; i < 8; i++ {
		if i == 4 {
			out = append(out, '-')
		}
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(codeLetters))))
		if err != nil {
			return "", err
		}
		out = append(out, codeLetters[n.Int64()])
	}
	return string(out), nil
}

// add puts a new request in the map and returns its secret. The caller holds mu.
func (p *pairings) add(r *pairing, now time.Time) (secret string, err error) {
	if secret, err = randomHex(32); err != nil {
		return "", err
	}
	secret = PairingSecretPrefix + secret
	for taken := true; taken; {
		if r.code, err = newCode(); err != nil {
			return "", err
		}
		taken = false
		for _, other := range p.byHash {
			taken = taken || other.code == r.code
		}
	}
	r.id, r.hash = newID("pair"), secretHash(secret)
	r.created, r.expires = now, now.Add(PairingTTL)
	r.woken = make(chan struct{})
	p.byHash[r.hash] = r
	return secret, nil
}

// AskPairing records that a machine or a browser wants to be let in. The name of a machine
// is what it calls itself; that of a browser is worked out by the server.
func (s *Service) AskPairing(kind gen.PairingKind, name, address string) (gen.PairingAsked, error) {
	if !kind.Valid() {
		return gen.PairingAsked{}, errBad("kind is %q or %q", gen.PairingAgent, gen.PairingBrowser)
	}
	name, err := credentialName(name)
	if err != nil {
		return gen.PairingAsked{}, err
	}
	p, now := &s.pairings, s.now()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sweep(now)

	key := addressKey(address)
	asked, waiting, askedHere, waitingHere := 0, 0, 0, 0
	for _, r := range p.byHash {
		if r.link {
			continue // made by the human
		}
		here, open := addressKey(r.address) == key, r.state == gen.PairingWaiting
		asked++
		if open {
			waiting++
		}
		if here {
			askedHere++
		}
		if here && open {
			waitingHere++
		}
	}
	if asked >= maxAsked || waiting >= maxWaiting || askedHere >= maxAskedPerAddress || waitingHere >= maxWaitingPerAddress {
		return gen.PairingAsked{}, &Error{http.StatusTooManyRequests, "too_many_requests",
			"too many requests to be let in within ten minutes: answer the ones that wait in AIPM, or try again in a few minutes"}
	}

	r := &pairing{kind: kind, name: name, address: address, state: gen.PairingWaiting}
	secret, err := p.add(r, now)
	if err != nil {
		return gen.PairingAsked{}, err
	}
	p.nudge()
	return gen.PairingAsked{Id: r.id, Kind: kind, Name: name, Code: r.code, Secret: secret, ExpiresAt: r.expires, ExpiresIn: r.secondsLeft(now)}, nil
}

// LoginSecret is what a one-time sign-in link carries.
type LoginSecret struct {
	Secret    string
	ExpiresAt time.Time
	ExpiresIn int
}

// NewLoginSecret makes the secret of a sign-in link: the request of a browser the human has
// approved beforehand. It is collected once.
func (s *Service) NewLoginSecret() (LoginSecret, error) {
	p, now := &s.pairings, s.now()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sweep(now)
	r := &pairing{kind: gen.PairingBrowser, link: true, state: gen.PairingApproved}
	secret, err := p.add(r, now)
	if err != nil {
		return LoginSecret{}, err
	}
	return LoginSecret{Secret: secret, ExpiresAt: r.expires, ExpiresIn: r.secondsLeft(now)}, nil
}

// ListPairings lists the requests of the last ten minutes, oldest first, for the human.
func (s *Service) ListPairings() []gen.Pairing {
	p, now := &s.pairings, s.now()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sweep(now)
	out := []gen.Pairing{}
	for _, r := range p.byHash {
		if !r.link {
			out = append(out, r.view(now))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].Id < out[j].Id
	})
	return out
}

func errPairingOver() *Error {
	return errNotFound("that request is over (it ran out, or whoever asked gave up); ask again")
}

// answerPairing finds a request the human answers and lets decide say what becomes of it.
func (s *Service) answerPairing(id string, decide func(r *pairing) error) (gen.Pairing, error) {
	p, now := &s.pairings, s.now()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sweep(now)
	for _, r := range p.byHash {
		if r.id == id && !r.link {
			err := decide(r)
			return r.view(now), err
		}
	}
	return gen.Pairing{}, errPairingOver()
}

// ApprovePairing lets the one who asked in: it can now collect its credential.
func (s *Service) ApprovePairing(id string) (gen.Pairing, error) {
	return s.answerPairing(id, func(r *pairing) error {
		switch r.state {
		case gen.PairingWaiting:
			s.pairings.set(r, gen.PairingApproved)
			return nil
		case gen.PairingApproved, gen.PairingCollected:
			return nil // approved in another browser, or pressed twice
		default:
			return errPairingOver()
		}
	})
}

// RefusePairing turns a request down, also one that was approved but not collected yet.
func (s *Service) RefusePairing(id string) (gen.Pairing, error) {
	return s.answerPairing(id, func(r *pairing) error {
		switch r.state {
		case gen.PairingWaiting, gen.PairingApproved:
			s.pairings.set(r, gen.PairingRefused)
			return nil
		case gen.PairingCollected:
			what := "revoke its token"
			if r.kind == gen.PairingBrowser {
				what = "sign that browser out"
			}
			return errConflict("%s already has its access; to take it away, %s on the Agent tokens page", cmp.Or(r.madeName, r.name), what)
		default:
			return nil
		}
	})
}

// CancelPairing is the one who asked giving up. A credential it already has stays valid.
// The request is returned for the audit log, if there was one.
func (s *Service) CancelPairing(secret string) (gen.Pairing, bool) {
	p, now := &s.pairings, s.now()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sweep(now)
	r := p.byHash[secretHash(secret)]
	if r == nil || r.link {
		return gen.Pairing{}, false
	}
	if r.state == gen.PairingWaiting || r.state == gen.PairingApproved {
		p.set(r, gen.PairingCancelled)
	}
	return r.view(now), true
}

// PairingHandover is what the one who asked is told, with its credential once approved.
type PairingHandover struct {
	gen.PairingOutcome
	// Request is the request this is about, for the audit log.
	Request gen.Pairing
	// Session is the cookie value for an approved browser.
	Session string
}

func clampWait(wait, left time.Duration) time.Duration {
	return max(0, min(wait, left, maxCollectWait))
}

// CollectPairing tells the one who asked where its request stands, and hands over the
// credential once the human approved. It waits up to wait for an answer. Only one collector
// waits per request: a newer one sends the older away, so a request cannot be used to hold
// any number of connections open.
//
// from is the browser that opens a sign-in link; other requests said who they are when they
// were made.
func (s *Service) CollectPairing(ctx context.Context, admin, secret string, wait time.Duration, from Browser) (PairingHandover, error) {
	p, hash := &s.pairings, secretHash(secret)
	var timeout <-chan time.Time
	var me chan struct{}
	for {
		p.mu.Lock()
		now := s.now()
		p.sweep(now)
		r := p.byHash[hash]
		if r == nil || r.state == gen.PairingCancelled {
			p.mu.Unlock()
			return PairingHandover{}, errPairingOver()
		}
		if r.state != gen.PairingWaiting || wait <= 0 {
			out, err := s.handOver(ctx, r, admin, from, now)
			p.mu.Unlock()
			return out, err
		}
		if me == nil {
			if r.parked != nil {
				close(r.parked)
			}
			me = make(chan struct{})
			r.parked = me
			timer := time.NewTimer(clampWait(wait, r.expires.Sub(now)))
			defer timer.Stop()
			timeout = timer.C
			defer func() {
				p.mu.Lock()
				if r.parked == me {
					r.parked = nil
				}
				p.mu.Unlock()
			}()
		}
		woken := r.woken
		p.mu.Unlock()

		select {
		case <-woken:
		case <-me:
			wait = 0
		case <-timeout:
			wait = 0
		case <-ctx.Done():
			return PairingHandover{}, ctx.Err()
		}
	}
}

// handOver answers the one who asked, making the credential the first time. The caller holds mu.
func (s *Service) handOver(ctx context.Context, r *pairing, admin string, from Browser, now time.Time) (PairingHandover, error) {
	out := PairingHandover{PairingOutcome: gen.PairingOutcome{State: r.state, ExpiresIn: r.secondsLeft(now)}, Request: r.view(now)}
	if r.state != gen.PairingApproved && r.state != gen.PairingCollected {
		return out, nil
	}
	// Whoever hangs up at this moment asks again, and must then find what was made.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.pairings.patience)
	defer cancel()
	if r.state == gen.PairingCollected {
		if r.link {
			return PairingHandover{}, errPairingOver()
		}
		if lives, err := s.credentialLives(ctx, r, admin); err != nil {
			return PairingHandover{}, err // not "over": the asker would give up for good
		} else if !lives {
			return PairingHandover{}, errPairingOver()
		}
	} else {
		if err := s.makeCredential(ctx, r, admin, from); err != nil {
			return PairingHandover{}, err // still approved: the next try makes it
		}
		s.pairings.set(r, gen.PairingCollected)
	}
	out.State, out.Name, out.Request = gen.PairingApproved, ptr(r.madeName), r.view(now)
	if r.kind == gen.PairingAgent {
		out.Token = ptr(r.value)
	} else {
		out.Session = r.value
	}
	return out, nil
}

func (s *Service) makeCredential(ctx context.Context, r *pairing, admin string, from Browser) error {
	if r.kind == gen.PairingAgent {
		token, err := s.createAgentToken(ctx, r.name, r.id, r.address)
		if err != nil {
			return err
		}
		r.credentialID, r.value, r.madeName = token.Id, *token.Token, token.Name
		return nil
	}
	if r.link {
		r.name, r.address = from.Name, from.Address // known only now
	}
	id, value, _, err := s.newHumanSession(ctx, admin, Browser{Name: r.name, Address: r.address}, r.id)
	if err != nil {
		return err
	}
	r.credentialID, r.value, r.madeName = id, value, r.name
	return nil
}

// credentialLives reports whether what was handed over is still valid: a token revoked or a
// browser signed out in the meantime must not come back.
func (s *Service) credentialLives(ctx context.Context, r *pairing, admin string) (bool, error) {
	if r.kind == gen.PairingBrowser {
		return s.humanSession(ctx, admin, r.value)
	}
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM agent_tokens WHERE id = ?`, r.credentialID).Scan(&n)
	return n == 1, err
}
