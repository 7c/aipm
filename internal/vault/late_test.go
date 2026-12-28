package vault

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/vault/vaulttest"
)

/* ---- an account that a slow service makes after the vault has given up ---- */

var errLate = errors.New("it did not answer in time")

// failing has a grant fail, and names the account that the service may still make.
func (s *shop) failing() (id, account string) {
	s.t.Helper()
	s.fake.down = errLate
	_, err := s.v.Approve(ctx, s.owner, s.ask(5).Id, vaultgen.Approve{})
	c := s.confirmation(err)
	if _, err = s.v.Confirm(ctx, s.owner, c.Id, s.key.Sign(c.Challenge)); err == nil {
		s.t.Fatal("the grant did not fail")
	}
	s.fake.down = nil
	s.clock.advance(time.Minute)
	s.tick()
	all := s.v.state.accesses(nil)
	a := all[len(all)-1]
	if a.State != vaultgen.AccessFailed || a.Account == "" {
		s.t.Fatalf("it is %+v", a)
	}
	return a.ID, a.Account
}

func (s *shop) appears(account string) {
	s.fake.mu.Lock()
	defer s.fake.mu.Unlock()
	s.fake.accounts[account] = "1"
}

func (s *shop) looks(account string) int {
	s.fake.mu.Lock()
	defer s.fake.mu.Unlock()
	n := 0
	for _, call := range s.fake.calls {
		if call == "end "+account {
			n++
		}
	}
	return n
}

func TestAnAccountThatTurnsUpLaterIsRemoved(t *testing.T) {
	s := newShop(t)
	id, account := s.failing()
	if is := s.access(id); !strings.Contains(deref(is.Problem, ""), "The vault goes on looking") {
		t.Errorf("the owner reads %q", deref(is.Problem, ""))
	}
	if s.says("nothing is left of it") != 0 {
		t.Error("it says what it cannot know yet")
	}
	for i, wait := range []time.Duration{2 * time.Minute, time.Hour, 5 * time.Hour} {
		s.appears(account)
		s.clock.advance(wait)
		s.tick()
		if s.has(account) || s.access(id).State != vaultgen.AccessFailed {
			t.Errorf("after %v it is still there: %+v", wait, s.access(id))
		}
		if n := s.says("was there after all, and is removed"); n != i+1 {
			t.Errorf("the log says it %d times", n)
		}
		if i == 0 {
			s.restarted() // it is in the file that the vault looks for it
			s.unlock()
		}
	}
	// After a day it is certain.
	s.clock.advance(20 * time.Hour)
	s.tick()
	n := s.looks(account)
	for range 5 {
		s.clock.advance(2 * time.Hour)
		s.tick()
	}
	if s.looks(account) != n || strings.Contains(deref(s.access(id).Problem, ""), "goes on looking") {
		t.Errorf("it looks for ever: %d and %d times, %q", n, s.looks(account), deref(s.access(id).Problem, ""))
	}
}

func TestLookingForAnAccountGoesOnUntilTheServiceAnswers(t *testing.T) {
	s := newShop(t)
	id, account := s.failing()
	s.fake.down = errDown
	for range 40 {
		s.clock.advance(time.Hour)
		s.tick()
	}
	if s.access(id).State != vaultgen.AccessFailed {
		t.Errorf("nobody has seen the account: %+v", s.access(id))
	}
	s.appears(account)
	s.fake.down = nil
	s.clock.advance(time.Hour)
	s.tick()
	if s.has(account) {
		t.Error("it stayed, since the service did not answer for a day")
	}

	// One that turns up and holds on is an account like any other.
	id, account = s.failing()
	s.appears(account)
	s.holdsOn(account)
	s.clock.advance(10 * time.Minute)
	s.tick()
	if is := s.access(id); is.State != vaultgen.AccessEnding || !strings.Contains(deref(is.Problem, ""), "holds on") {
		t.Errorf("it is there, and the owner reads %+v", is)
	}
	s.holdsOn()
	s.clock.advance(10 * time.Minute)
	s.tick()
	if is := s.access(id); is.State != vaultgen.AccessEnded || s.has(account) {
		t.Errorf("then it is gone: %+v", is)
	}
}

func TestAnAccountThatWasBeingMadeWhenTheVaultStoppedLongAgo(t *testing.T) {
	s := newShop(t)
	a := s.v.state
	stopped := false
	s.fake.onCreate = func() {
		s.fake.onCreate = nil
		a, stopped = s.v.state, true // this is what the file says when the machine stops now
	}
	id := s.granted(48).Id
	if !stopped || a.Accesses[id].State != vaultgen.AccessMaking {
		t.Fatalf("it is %+v", a.Accesses[id])
	}
	s.v.state = a
	if err := s.v.save(a); err != nil {
		t.Fatal(err)
	}
	account := a.Accesses[id].Account
	delete(s.fake.accounts, account)
	s.clock.advance(30 * time.Hour)
	s.restarted()
	s.unlock()
	s.tick()
	if is := s.access(id); is.State != vaultgen.AccessFailed || !strings.Contains(deref(is.Problem, ""), "goes on looking") {
		t.Fatalf("it is %+v", is)
	}
	s.clock.advance(5 * time.Minute)
	s.tick()
	s.appears(account)
	s.clock.advance(45 * time.Minute)
	s.tick()
	if s.has(account) {
		t.Error("the vault has looked for it once, and not again")
	}
	s.clock.advance(20 * time.Minute)
	s.tick()
	n := s.looks(account)
	s.clock.advance(3 * time.Hour)
	s.tick()
	if s.looks(account) != n {
		t.Error("it looks for ever")
	}
}

func TestAServiceIsRemovedWhileTheVaultLooksForAnAccountThere(t *testing.T) {
	s := newShop(t)
	id, account := s.failing()
	_, err := s.v.RemoveService(ctx, s.owner, s.service, false)
	ask := s.confirmation(err)
	if !slices.ContainsFunc(ask.Details, func(d vaultgen.Detail) bool { return strings.Contains(d.Text, account) }) {
		t.Errorf("the owner is not told: %+v", ask)
	}
	s.confirmed(vaultgen.Done{}, err)
	n := s.looks(account)
	s.clock.advance(time.Hour)
	s.tick()
	if s.looks(account) != n {
		t.Error("it looks at a service that it does not know any more")
	}
	if is := deref(s.access(id).Problem, ""); !strings.Contains(is, "nobody looks any more") || strings.Contains(is, "goes on looking") {
		t.Errorf("the owner reads %q", is)
	}
}

func TestAServiceMovesWhileTheVaultLooksForAnAccountThere(t *testing.T) {
	s := newShop(t)
	_, account := s.failing()
	_, err := s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Name: ptr("Orders")})
	for _, d := range s.confirmation(err).Details {
		if strings.Contains(d.Text, account) {
			t.Errorf("another name changes nothing for it: %+v", d)
		}
	}
	_, err = s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Address: ptr("db2.example.com:3306"), Login: &vaultgen.Values{"user": "vault", "password": "admin-pass"}})
	if ask := s.confirmation(err); !slices.ContainsFunc(ask.Details, func(d vaultgen.Detail) bool { return strings.Contains(d.Text, account) }) {
		t.Errorf("the owner is not told: %+v", ask)
	}
}

func TestAnAccountThatIsLookedForIsNoLeftover(t *testing.T) {
	s := newShop(t)
	_, account := s.failing()
	s.appears(account)
	s.appears("aipm_somebody_else")
	is, err := s.v.CheckService(ctx, s.owner, s.service)
	if err != nil || !is.Ok || !slices.Equal(is.Leftovers, []string{"aipm_somebody_else"}) {
		t.Errorf("%+v %v", is, err)
	}
}

/* ---- clocks ---- */

// afterSleep is what Go gives after the machine was suspended: the time of day went on, the reading
// by which Go compares did not.
func afterSleep(slept time.Duration) time.Time {
	now := time.Now()
	in := (*struct {
		wall uint64
		ext  int64
		loc  *time.Location
	})(unsafe.Pointer(&now))
	if in.wall>>63 == 0 {
		panic("no monotonic reading")
	}
	in.wall += uint64(slept/time.Second) << 30
	return now
}

func (s *shop) restartedWith(now func() time.Time) {
	s.t.Helper()
	s.v.Close()
	v, err := Open(Options{Dir: s.dir, Origin: origin, Version: "test", Now: now, FastKDF: true})
	if err != nil {
		s.t.Fatal(err)
	}
	v.AddDriver(s.fake)
	s.t.Cleanup(func() { v.Close() })
	s.v = v
	c, err := v.StartSignIn(ctx)
	if err != nil {
		s.t.Fatal(err)
	}
	if s.token, err = v.SignIn(ctx, s.key.Sign(c)); err != nil {
		s.t.Fatal(err)
	}
	s.owner = v.Browser(s.token)
	s.unlock()
}

func TestAnAccessEndsAlthoughTheMachineSlept(t *testing.T) {
	s := newShop(t)
	var slept time.Duration
	s.restartedWith(func() time.Time { return afterSleep(slept) })
	a := s.granted(4)
	slept = 40 * time.Hour
	if _, err := s.v.CollectLogin(ctx, s.aipm, a.Id); err == nil {
		t.Error("its login is still handed out")
	}
	s.tick()
	if is := s.access(a.Id); is.State != vaultgen.AccessEnded || s.fake.count() != 0 {
		t.Errorf("an access of 4 hours after 40 hours: %+v", is)
	}
	if who := s.v.Browser(s.token); who.owner() {
		t.Error("and the browser is still signed in")
	}
}

func TestAnAccessEndsAlthoughTheClockWasPutBack(t *testing.T) {
	s := newShop(t)
	passed := time.Duration(0)
	s.v.steady = func() time.Time { return time.Now().Add(passed) }
	a := s.granted(4)
	s.clock.t = s.clock.t.Add(-300 * time.Hour) // before the vault has looked at it even once
	if who := s.v.Browser(s.token); who.owner() {
		t.Error("the browser stays signed in for as long as the clock went back")
	}
	passed = 3 * time.Hour
	s.tick()
	if is := s.access(a.Id); is.State != vaultgen.AccessActive {
		t.Errorf("its time is not up: %+v", is)
	}
	passed = 5 * time.Hour
	if _, err := s.v.CollectLogin(ctx, s.aipm, a.Id); err == nil {
		t.Error("its login is still handed out")
	}
	s.tick()
	if is := s.access(a.Id); is.State != vaultgen.AccessEnded {
		t.Errorf("an access of 4 hours after 5 hours: %+v", is)
	}
	s.tick()
	if len(s.v.until) != 0 {
		t.Errorf("the vault remembers for ever when it was to end: %v", s.v.until)
	}
}

func TestTheTimeThatHasPassedBeforeAStartCounts(t *testing.T) {
	s := newShop(t)
	a := s.granted(4)
	s.clock.advance(3 * time.Hour)
	s.restarted()
	passed := time.Duration(0)
	s.v.steady = func() time.Time { return time.Now().Add(passed) }
	s.unlock()
	s.tick()
	s.clock.advance(-2 * time.Hour)
	passed = 50 * time.Minute
	s.tick()
	if is := s.access(a.Id); is.State != vaultgen.AccessActive {
		t.Errorf("it has ten more minutes: %+v", is)
	}
	passed = 70 * time.Minute
	s.tick()
	if is := s.access(a.Id); is.State != vaultgen.AccessEnded {
		t.Errorf("an access of 4 hours after 4 hours and 10 minutes: %+v", is)
	}
}

func TestWhatWasGrantedWhileTheClockWasAhead(t *testing.T) {
	s := newShop(t)
	s.clock.advance(365 * 24 * time.Hour)
	a := s.granted(4)
	s.stands(s.lasting())
	s.clock.t = s.clock.t.Add(-365 * 24 * time.Hour)
	s.restarted()
	s.unlock()
	s.tick()
	if is := s.access(a.Id); is.State != vaultgen.AccessEnded || s.fake.count() != 0 {
		t.Errorf("nobody knows how long it has run, and it goes on for a year: %+v", is)
	}
	if s.says("the clock of the vault's machine was wrong") != 1 {
		t.Error("the log does not say why it ended")
	}
	r := s.asks(s.aipm, nil)
	s.waits("a standing approval from the future", r)
	if r, err := s.v.GetRequest(ctx, s.owner, r.Id); err != nil || !strings.Contains(deref(r.BeyondStanding, ""), "clock") {
		t.Errorf("the owner reads why it waits: %q %v", deref(r.BeyondStanding, ""), err)
	}
	if is := s.standing()[0]; !strings.Contains(deref(is.Problem, ""), "clock") {
		t.Errorf("the owner reads %+v", is)
	}
	s.clock.advance(-5 * time.Minute) // as clocks are put right all the time
	s.granted(4)
	s.clock.advance(-5 * time.Minute)
	s.restarted()
	s.unlock()
	s.tick()
	if s.fake.count() != 1 {
		t.Error("a few minutes end an access")
	}
}

const year = 365 * 24 * time.Hour

// "Try it again in a few minutes" is written down as a time. It must not lie a year ahead afterwards.
func TestWhatFailedWhileTheClockWasAheadIsTriedAgain(t *testing.T) {
	s := newShop(t)
	a := s.granted(4)
	s.holdsOn(a.Account)
	s.clock.advance(year)
	id, account := s.failing()
	if is := s.access(a.Id); is.State != vaultgen.AccessEnding || !s.has(a.Account) {
		t.Fatalf("it is %+v", is)
	}
	s.clock.advance(-year)
	s.holdsOn()
	s.appears(account)
	s.tick()
	if is := s.access(a.Id); is.State != vaultgen.AccessEnded || s.has(a.Account) {
		t.Errorf("its account stays for a year: %+v", is)
	}
	if s.has(account) {
		t.Error("nobody looks for what turns up late")
	}
	for range 9 {
		s.clock.advance(3 * time.Hour)
		s.tick()
	}
	n := s.looks(account)
	s.clock.advance(3 * time.Hour)
	s.tick()
	if s.looks(account) != n || strings.Contains(deref(s.access(id).Problem, ""), "goes on looking") {
		t.Error("the vault looks for it for a year")
	}
}

func TestAWrongPassphraseWhileTheClockWasAhead(t *testing.T) {
	s := newShop(t)
	s.lock()
	s.clock.advance(year)
	for range 3 {
		if err := s.v.Unlock(ctx, Caller{}, "something else"); err == nil {
			t.Fatal("it opens")
		}
		s.clock.advance(time.Minute)
	}
	s.clock.advance(-year)
	if err := s.v.Unlock(ctx, Caller{}, phrase); err != nil {
		t.Errorf("the vault stays shut for a year: %v", err)
	}
}

func TestWhatIsSaidOnceAnHourWhileTheClockWasAhead(t *testing.T) {
	s := newShop(t)
	s.clock.advance(year)
	if !s.v.rarely("it") || s.v.rarely("it") {
		t.Error("once an hour")
	}
	s.clock.advance(-year)
	if !s.v.rarely("it") || s.v.rarely("it") {
		t.Error("the log says nothing of it for a year")
	}
}

func TestTheLimitOfADayHoldsWhenTheClockJumps(t *testing.T) {
	s := newShop(t)
	s.stands(s.lasting()) // three a day
	n := 0
	ask := func() {
		r := s.asks(s.aipm, nil)
		if now, err := s.v.GetRequest(ctx, s.owner, r.Id); err != nil {
			t.Fatal(err)
		} else if now.Status == vaultgen.RequestApproved {
			n++
		} else {
			_, _ = s.v.Decline(ctx, s.aipm, r.Id, nil)
		}
	}
	for range 4 {
		ask()
	}
	s.clock.advance(25 * time.Hour)
	ask()
	s.clock.advance(-25 * time.Hour)
	for range 4 {
		ask()
	}
	if n != 4 { // three, and the one of the next day
		t.Errorf("%d were granted", n)
	}
	list := []time.Time{}
	for i := range 3000 {
		list = granting(list, s.clock.t.Add(time.Duration(i)*time.Second))
	}
	if len(list) != mostTimes || !list[mostTimes-1].Equal(s.clock.t.Add(2999*time.Second)) {
		t.Errorf("%d times are kept", len(list))
	}
}

/* ---- a passkey that is removed while it answers ---- */

func TestAPasskeyThatIsRemovedWhileItAnswers(t *testing.T) {
	s := newShop(t)
	c, _ := s.v.StartPasskey(s.owner)
	lost := s.confirmed(s.v.AddPasskey(ctx, s.owner, vaulttest.NewPasskey("vault.example.com", origin).Create("Lost", c))).Id
	mine := s.v.Browser(s.token)
	if token := s.v.newBrowser(lost); token == "" || !s.v.Browser(token).owner() {
		t.Fatal("it signs in")
	}
	s.confirmed(s.v.RemovePasskey(ctx, s.owner, lost))
	if token := s.v.newBrowser(lost); token != "" {
		t.Error("it is removed, and signs a browser in")
	}
	s.v.answered(mine.browser, lost)
	if s.v.Browser(s.token).owner() {
		t.Error("the browser in which it answered stays signed in")
	}
}

/* ---- what stays ---- */

func TestTheOwnerIsToldWhatStaysOfAnAccess(t *testing.T) {
	s := newShop(t)
	a := s.granted(5)
	s.fake.left = "A transaction that it has prepared goes on."
	s.clock.advance(6 * time.Hour)
	s.tick()
	is := s.access(a.Id)
	if is.State != vaultgen.AccessEnded || deref(is.Problem, "") != "A transaction that it has prepared goes on." || s.fake.count() != 0 {
		t.Errorf("it is %+v", is)
	}
	if s.says("What stays of the access of “Web shop”") != 1 {
		t.Error("the log does not say it")
	}
}

func TestAnAccountByHandWhoseLoginWasNeverEntered(t *testing.T) {
	s := newShop(t)
	s.byHand()
	a := s.granted(5)
	s.clock.advance(6 * time.Hour)
	s.tick()
	if is := s.access(a.Id); is.State != vaultgen.AccessEnded || !strings.Contains(deref(is.Problem, ""), "remove it there") {
		t.Errorf("it is %+v", is)
	}
	if s.says("it has to be removed by hand") != 1 {
		t.Error("the log does not say it")
	}
}

func TestNamesThatLookTheSameAreTheSame(t *testing.T) {
	s := newShop(t)
	for _, name := range []string{"Main database", "Main\u2060 database", "Main\u00ad database", "Main database\U000e0041", "Main database\u3164", "Main\u2800database", "Main data\ufe0fbase", "\u200dMain database"} {
		_, err := s.v.AddService(ctx, s.owner, vaultgen.ServiceAdd{Name: name, Driver: "fake", Address: "db2.example.com:3306", Login: vaultgen.Values{"user": "a", "password": "admin-pass"}})
		refused(t, name, err, 409, "there is a service called")
	}
}
