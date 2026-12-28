package vault

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/vault/driver"
)

// sharing is a service where accounts may pass on what they may do.
type sharing struct {
	*fakeDriver
	others []driver.Right    // who may do what there
	more   map[string]string // what accounts have beyond their rights
	given  map[string]driver.Values
	broken error
	holds  error // why nothing can be taken back
	middle func()
}

func (s *sharing) Others(context.Context, driver.Target, driver.Values) ([]driver.Right, error) {
	if s.middle != nil {
		s.middle()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, "others")
	return slices.Clone(s.others), s.broken
}

func (s *sharing) Restore(_ context.Context, _ driver.Target, given map[string]driver.Values) (map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls, s.given = append(s.calls, "restore"), given
	out := map[string]string{}
	for account := range given {
		if what := s.more[account]; what != "" {
			out[account] = what
			delete(s.more, account)
		}
	}
	return out, errors.Join(s.broken, s.holds)
}

func newSharing(t *testing.T) (*shop, *sharing) {
	s := newShop(t)
	d := &sharing{fakeDriver: s.fake, more: map[string]string{}}
	s.v.drivers["fake"] = keyed{d, s.v}
	return s, d
}

func (s *shop) logged(t *testing.T, action string) (out []string) {
	t.Helper()
	now, err := s.v.knows()
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range now.Log {
		if e.Action == action {
			out = append(out, e.Summary)
		}
	}
	return out
}

func accountOf(t *testing.T, s *shop, id string) string {
	t.Helper()
	now, err := s.v.knows()
	if err != nil {
		t.Fatal(err)
	}
	return now.Accesses[id].Account
}

func TestWhatAnAccountPassedOnIsTakenBack(t *testing.T) {
	s, d := newSharing(t)
	d.others = []driver.Right{{Account: "app", May: "SELECT on shop.*"}, {Account: "old", May: "SELECT on shop.*"}}
	a, b := s.granted(1), s.granted(5)
	other := accountOf(t, s, b.Id)
	d.others = append(d.others, driver.Right{Account: other, May: "SELECT on shop.*"}, driver.Right{Account: accountOf(t, s, a.Id), May: "SELECT on shop.*"})
	d.more[other] = "DELETE on shop.*"
	s.clock.advance(2 * time.Hour)
	s.tick()
	if got := s.access(a.Id); got.State != vaultgen.AccessEnded || got.Problem != nil {
		t.Fatalf("nobody else got anything: %+v", got)
	}
	s.restarted() // it is still known then who could do what
	s.unlock()
	s.v.drivers["fake"] = keyed{d, s.v}
	if len(d.given) != 1 || d.given[other]["level"] != "1" {
		t.Errorf("the vault says what its other accounts there are to have: %v", d.given)
	}
	if log := s.logged(t, "access.restored"); len(log) != 1 || !strings.Contains(log[0], other) || !strings.Contains(log[0], "DELETE on shop.*") {
		t.Errorf("the owner sees what was taken back: %q", log)
	}

	// Of an account that is not the vault's, it only knows that it may do something else now.
	d.others = []driver.Right{{Account: "app", May: "SELECT, INSERT on shop.*"}, {Account: "old", May: "SELECT on shop.*"}}
	s.clock.advance(5 * time.Hour)
	s.tick()
	got := s.access(b.Id)
	if got.State != vaultgen.AccessEnded {
		t.Fatalf("it ended all the same: %+v", got)
	}
	for _, says := range []string{"New: app: SELECT, INSERT on shop.*", "No longer: app: SELECT on shop.*"} {
		if !strings.Contains(deref(got.Problem, ""), says) {
			t.Errorf("%q does not say %q", deref(got.Problem, ""), says)
		}
	}
	if strings.Contains(deref(got.Problem, ""), "old") {
		t.Errorf("nothing changed for this one: %q", *got.Problem)
	}
	if log := s.logged(t, "access.left"); len(log) != 1 {
		t.Errorf("%q", log)
	}
}

// It is over only when it was looked at: else what was passed on would stay, and nobody would know.
func TestAnAccessIsNotOverBeforeItWasLookedWhatItPassedOn(t *testing.T) {
	s, d := newSharing(t)
	d.others = []driver.Right{}
	a := s.granted(1)
	s.granted(5)
	d.broken = errors.New("too many connections")
	s.clock.advance(2 * time.Hour)
	s.tick()
	if got := s.access(a.Id); got.State != vaultgen.AccessEnding || !strings.Contains(deref(got.Problem, ""), "too many connections") {
		t.Fatalf("%+v", got)
	}
	d.broken, d.holds = nil, errors.New("may not revoke")
	s.clock.advance(time.Minute)
	s.tick()
	if got := s.access(a.Id); got.State != vaultgen.AccessEnding || !strings.Contains(deref(got.Problem, ""), "may not revoke") {
		t.Fatalf("%+v", got)
	}
	d.holds, d.left = nil, "a lock"
	d.others = []driver.Right{{Account: "app", May: "SELECT on shop.*"}}
	s.clock.advance(time.Minute)
	s.tick()
	got := s.access(a.Id)
	if got.State != vaultgen.AccessEnded || !strings.HasPrefix(deref(got.Problem, ""), "a lock") || !strings.Contains(deref(got.Problem, ""), "New: app: SELECT") {
		t.Fatalf("%+v %q", got, deref(got.Problem, ""))
	}
}

// Without knowing who may do what before, nobody could tell afterwards what an account has changed.
func TestNoAccountIsMadeUnlessItIsKnownWhoMayDoWhat(t *testing.T) {
	s, d := newSharing(t)
	d.broken = errors.New("SELECT command denied")
	r := s.ask(1)
	c := s.confirmation(func() error { _, err := s.v.Approve(ctx, s.owner, r.Id, vaultgen.Approve{}); return err }())
	_, err := s.v.Confirm(ctx, s.owner, c.Id, s.key.Sign(c.Challenge))
	refused(t, "who may do what cannot be read", err, 502, "SELECT command denied")
	if slices.ContainsFunc(d.calls, func(c string) bool { return strings.HasPrefix(c, "create") }) {
		t.Errorf("%v", d.calls)
	}
}

// One that is made or goes while the vault looks is its own all the same.
func TestTheVaultKnowsItsOwnAccountsAtEveryMoment(t *testing.T) {
	s, d := newSharing(t)
	d.others = []driver.Right{}
	a := s.granted(1)
	s.clock.advance(2 * time.Hour)
	d.middle = func() {
		d.middle = nil
		b := s.granted(5)
		d.mu.Lock()
		defer d.mu.Unlock()
		d.others = []driver.Right{{Account: accountOf(t, s, b.Id), May: "SELECT on shop.*"}}
	}
	s.tick()
	if got := s.access(a.Id); got.State != vaultgen.AccessEnded || got.Problem != nil {
		t.Fatalf("%+v %q", got, deref(got.Problem, ""))
	}
}

// Where hundreds have rights, the vault keeps a mark of them instead, and says only that something changed.
func TestManyOthersAreNotKeptOneByOne(t *testing.T) {
	s, d := newSharing(t)
	for range 2000 {
		d.others = append(d.others, driver.Right{Account: strings.Repeat("x", 30), May: "SELECT on shop.*"})
	}
	a, b := s.granted(1), s.granted(5)
	now, _ := s.v.knows()
	if n := len(strings.Join(now.Accesses[a.Id].Others, "")); n > 200 {
		t.Errorf("%d bytes for each access", n)
	}
	s.clock.advance(2 * time.Hour)
	s.tick()
	if got := s.access(a.Id); got.State != vaultgen.AccessEnded || got.Problem != nil {
		t.Fatalf("nothing changed: %+v", got)
	}
	d.others[7].May = "ALL on shop.*"
	s.clock.advance(5 * time.Hour)
	s.tick()
	if got := s.access(b.Id); got.State != vaultgen.AccessEnded || !strings.Contains(deref(got.Problem, ""), "too many to name") {
		t.Fatalf("%+v %q", got, deref(got.Problem, ""))
	}
}
