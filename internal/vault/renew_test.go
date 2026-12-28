package vault

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/vault/driver"
)

func (s *shop) plan(now bool, days int) (vaultgen.Done, error) {
	return s.v.SetPassword(ctx, s.owner, s.service, vaultgen.PasswordPlan{Now: &now, EveryDays: &days})
}

// renewed has the password changed now, and says why it was not.
func (s *shop) renewed(days int) error {
	s.t.Helper()
	_, err := s.plan(true, days)
	c := s.confirmation(err)
	_, err = s.v.Confirm(ctx, s.owner, c.Id, s.key.Sign(c.Challenge))
	return err
}

func (s *shop) password() vaultgen.PasswordState {
	s.t.Helper()
	all, err := s.v.ListServices(ctx, s.owner)
	if err != nil || len(all) == 0 || all[0].Password == nil {
		s.t.Fatalf("%+v %v", all, err)
	}
	return *all[0].Password
}

// works says whether the vault can still do everything at the service.
func (s *shop) works(when string) {
	s.t.Helper()
	check, err := s.v.CheckService(ctx, s.owner, s.service)
	if err != nil || !check.Ok {
		s.t.Errorf("%s: %+v %v", when, check, err)
	}
	a := s.granted(1)
	if a.State != vaultgen.AccessActive {
		s.t.Errorf("%s: %+v", when, a)
	}
	if _, err := s.v.EndAccess(ctx, s.owner, a.Id); err != nil || s.has(a.Account) {
		s.t.Errorf("%s: ending it: %v", when, err)
	}
}

func (s *shop) round() {
	s.t.Helper()
	s.tick()
	s.v.beside.Wait()
}

func TestTheVaultChangesItsPassword(t *testing.T) {
	s := newShop(t)
	if got := s.password(); got.ChangedAt != nil || got.EveryDays != 0 || got.Problem != nil {
		t.Errorf("somebody typed it in: %+v", got)
	}
	_, err := s.plan(true, 30)
	c := s.confirmation(err)
	if c.Summary != "Change the password of the vault's account on “Main database” now, and again every 30 days." || detail(c, "The account") != "“vault”" || !strings.Contains(detail(c, "Keep in mind"), "Only the vault knows") {
		t.Errorf("the owner reads: %+v", c)
	}
	if s.fake.pass != "" {
		t.Error("it is changed before it was confirmed")
	}
	if _, err := s.v.Confirm(ctx, s.owner, c.Id, s.key.Sign(c.Challenge)); err != nil {
		t.Fatal(err)
	}
	if s.fake.pass == "" || s.fake.pass == "admin-pass" {
		t.Fatalf("the service takes %q", s.fake.pass)
	}
	if got := s.password(); got.ChangedAt == nil || !got.ChangedAt.Equal(s.clock.t) || got.EveryDays != 30 || got.Problem != nil {
		t.Errorf("%+v", got)
	}
	s.everywhere(func(when string) {
		if when != "while it is locked" {
			s.aipm, _ = s.v.Key(ctx, s.aipmKey)
			s.works(when)
		}
	})
	if s.says("has a new password, which only the vault knows") != 1 || s.says(s.fake.pass) != 0 {
		t.Error("the log does not say what happened, or too much")
	}
}

func TestPasswordsAreChangedRegularly(t *testing.T) {
	s := newShop(t)
	_, err := s.plan(false, 30)
	if ask := s.confirmation(err); !strings.Contains(ask.Summary, "the first time in 30 days") {
		t.Errorf("the owner reads %q", ask.Summary)
	}
	s.confirmed(s.plan(false, 30))
	next := s.clock.t.AddDate(0, 0, 30)
	if got := s.password(); got.NextAt == nil || !got.NextAt.Equal(next) {
		t.Errorf("the page says when: %v and not %v", got.NextAt, next)
	}
	s.round()
	s.clock.advance(29 * 24 * time.Hour)
	s.round()
	if s.fake.pass != "" {
		t.Error("the owner has said: not now")
	}
	s.clock.advance(24 * time.Hour)
	s.round()
	first := s.fake.pass
	if first == "" {
		t.Fatal("the one that somebody typed in was not changed")
	}
	s.clock.advance(29 * 24 * time.Hour)
	s.round()
	if s.fake.pass != first {
		t.Error("a day too early")
	}
	s.lock()
	s.clock.advance(48 * time.Hour)
	s.round()
	if s.fake.pass != first {
		t.Error("a locked vault cannot do that")
	}
	s.unlock()
	s.round()
	second := s.fake.pass
	if second == first {
		t.Error("it is due")
	}
	s.works("after two changes")

	s.confirmed(s.plan(false, 0))
	s.clock.advance(90 * 24 * time.Hour)
	s.round()
	if s.fake.pass != second || s.password().EveryDays != 0 {
		t.Error("the owner has switched it off")
	}
	if s.says("every 30 days from now on") != 1 || s.says("no longer changes its password") != 1 {
		t.Error("the log does not say what the owner decided")
	}
}

func TestWhoHasThePasswordChangedAndWhere(t *testing.T) {
	s := newShop(t)
	yes := true
	for who, c := range map[string]Caller{"a co-admin": s.coadmin(vaultgen.CoadminRights{Offer: true, AddServices: true, Grant: everything().Grant}), "an AIPM server": s.aipm, "nobody": {Role: vaultgen.RoleNone}} {
		_, err := s.v.SetPassword(ctx, c, s.service, vaultgen.PasswordPlan{Now: &yes})
		refused(t, who, err, 403, "only the owner")
	}
	_, err := s.plan(false, 0)
	refused(t, "nothing", err, 400, "what should change")
	_, err = s.v.SetPassword(ctx, s.owner, s.service, vaultgen.PasswordPlan{})
	refused(t, "nothing at all", err, 400, "what should change")
	_, err = s.plan(false, 366)
	refused(t, "too rarely", err, 400, "1 to 365")
	s.confirmed(s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Login: &vaultgen.Values{"user": "root", "password": "admin-pass"}}))
	_, err = s.plan(true, 0)
	refused(t, "the account of the server itself", err, 400, "of the server itself")

	hand := s.confirmed(s.v.AddService(ctx, s.owner, vaultgen.ServiceAdd{Name: "Statistics", Driver: "by_hand", Address: "https://stats.example.com"})).Id
	_, err = s.v.SetPassword(ctx, s.owner, hand, vaultgen.PasswordPlan{Now: &yes})
	refused(t, "by hand", err, 400, "cannot change a password")
	all, _ := s.v.ListServices(ctx, s.owner)
	if all[0].Password == nil || all[1].Password != nil {
		t.Errorf("only where it can be changed there is something to show: %+v", all)
	}
	for _, d := range must(s.v.ListDrivers(s.owner)) {
		if d.Renews != (d.Kind == "fake") {
			t.Errorf("%s: %v", d.Kind, d.Renews)
		}
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// The answer of the service is lost, in every way in which that can happen. The vault never locks
// itself out, and never says that it changed something before it knows.
func TestAChangeOfThePasswordThatNobodyAnswers(t *testing.T) {
	t.Run("the service took it", func(t *testing.T) {
		s := newShop(t)
		s.fake.onRenew = func(take func()) error { take(); return driver.ErrNoAnswer }
		if err := s.renewed(0); err != nil {
			t.Errorf("the vault has seen that the new one works: %v", err)
		}
		s.works("afterwards")
	})
	t.Run("the service never heard of it", func(t *testing.T) {
		s := newShop(t)
		s.fake.onRenew = func(func()) error { return driver.ErrNoAnswer }
		refused(t, "changing it", s.renewed(0), 502, "did not answer")
		s.works("with the old one")
		if got := s.password(); got.ChangedAt != nil || got.Problem == nil {
			t.Errorf("the owner sees %+v", got)
		}
		refused(t, "once more, while the first may be on its way", s.renewed(0), 502, "keeps both for an hour")
		s.clock.advance(longestOnItsWay)
		s.round()
		if got := s.password(); got.Problem != nil || s.v.state.Services[s.service].Next != nil {
			t.Errorf("an hour later it is over: %+v", got)
		}
		s.fake.onRenew = nil
		if err := s.renewed(0); err != nil {
			t.Error(err)
		}
		s.works("with another new one")
	})
	t.Run("the service takes it much later", func(t *testing.T) {
		s := newShop(t)
		a := s.granted(48)
		var late func()
		s.fake.onRenew = func(take func()) error { late = take; return driver.ErrNoAnswer }
		if err := s.renewed(0); err == nil {
			t.Error("nobody knows that yet")
		}
		s.round()
		s.clock.advance(20 * time.Minute)
		late()
		s.works("the vault finds out by itself")
		if _, err := s.v.EndAccess(ctx, s.owner, a.Id); err != nil || s.has(a.Account) {
			t.Errorf("what was made before is removed: %v", err)
		}
		if got := s.password(); got.ChangedAt == nil || got.Problem != nil {
			t.Errorf("%+v", got)
		}
	})
	t.Run("the vault stops in the middle", func(t *testing.T) {
		s := newShop(t)
		s.fake.onRenew = func(take func()) error { take(); s.v.Close(); return nil }
		if err := s.renewed(0); err == nil {
			t.Error("nobody can say that it was changed")
		}
		s.fake.onRenew = nil
		s.restarted()
		s.unlock()
		s.aipm, _ = s.v.Key(ctx, s.aipmKey)
		s.works("after the next start")
		if got := s.password(); got.ChangedAt == nil {
			t.Errorf("%+v", got)
		}
	})
	t.Run("the vault is locked in the middle", func(t *testing.T) {
		s := newShop(t)
		s.fake.onRenew = func(take func()) error { take(); s.v.forget(); return nil }
		refused(t, "changing it", s.renewed(0), 502, "locked")
		s.fake.onRenew = nil
		s.unlock()
		s.round()
		s.works("after it was opened again")
	})
	t.Run("the driver falls over", func(t *testing.T) {
		s := newShop(t)
		s.fake.onRenew = func(take func()) error { take(); panic("oh") }
		refused(t, "changing it", s.renewed(0), 502, "fell over")
		s.fake.onRenew = nil
		s.round()
		s.works("afterwards")
	})
	t.Run("the file cannot be written", func(t *testing.T) {
		s := newShop(t)
		back := s.blocked()
		refused(t, "changing it", s.renewed(0), 502, "cannot write its file")
		if s.fake.pass != "" {
			t.Error("after a stop now nobody would know the password")
		}
		back()
		s.round()
		s.works("with the old one")
	})
}

func TestAPasswordThatSomebodyElseChanged(t *testing.T) {
	s := newShop(t)
	if err := s.renewed(30); err != nil {
		t.Fatal(err)
	}
	s.fake.pass = "set by hand"
	s.clock.advance(31 * 24 * time.Hour)
	s.round()
	if got := s.password(); got.Problem == nil || !strings.Contains(*got.Problem, "access denied") {
		t.Errorf("the owner reads why it could not be changed: %+v", got)
	}
	if s.v.state.Services[s.service].Next != nil {
		t.Error("nobody could tell afterwards which of the two counts: the vault must not begin")
	}
	calls := len(s.fake.calls)
	s.round()
	if len(s.fake.calls) != calls || s.says("did not work") != 1 {
		t.Error("it is not tried with every round")
	}
	// The owner types in what counts now.
	_, err := s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Login: &vaultgen.Values{"user": "vault", "password": "set by hand"}})
	if text := detail(s.confirmation(err), "New passwords by itself"); !strings.Contains(text, "no longer") {
		t.Errorf("the owner reads %q", text)
	}
	s.confirmed(s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Login: &vaultgen.Values{"user": "vault", "password": "set by hand"}}))
	if got := s.password(); got.Problem != nil || got.ChangedAt != nil || got.EveryDays != 0 {
		t.Errorf("%+v", got)
	}
	s.works("with the login that was typed in")
}

func TestAnotherLoginIsTypedInWhileThePasswordChanges(t *testing.T) {
	s := newShop(t)
	_, err := s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Login: &vaultgen.Values{"user": "vault", "password": "admin-pass", "way": "typed in"}})
	waits := s.confirmation(err) // it was right when it was typed in
	if err := s.renewed(0); err != nil {
		t.Fatal(err)
	}
	_, err = s.v.Confirm(ctx, s.owner, waits.Id, s.key.Sign(waits.Challenge))
	refused(t, "the login of a moment ago", err, 400, "access denied")
	s.works("with the new password")

	s.fake.onRenew = func(func()) error { return driver.ErrNoAnswer }
	_ = s.renewed(0)
	_, err = s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Address: ptr("db2.example.com:3306")})
	c := s.confirmation(err)
	_, err = s.v.Confirm(ctx, s.owner, c.Id, s.key.Sign(c.Challenge))
	refused(t, "another address, while nobody knows which password counts", err, 409, "which of two passwords")
}

// The login that is typed in is the one that is just being replaced. Taken at once, it would push the
// new password out of the vault, which nobody else knows.
func TestTheOldLoginIsTypedInWhileTheServiceTakesTheNewOne(t *testing.T) {
	s := newShop(t)
	_, err := s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Login: &vaultgen.Values{"user": "vault", "password": "admin-pass", "way": "typed in"}})
	waits, done := s.confirmation(err), make(chan error, 1)
	s.fake.onRenew = func(take func()) error {
		go func() {
			_, err := s.v.Confirm(ctx, s.owner, waits.Id, s.key.Sign(waits.Challenge))
			done <- err
		}()
		time.Sleep(100 * time.Millisecond)
		take()
		return nil
	}
	if err := s.renewed(0); err != nil {
		t.Error(err)
	}
	refused(t, "the login of a moment ago", <-done, 400, "access denied")
	s.works("with the new password")
}

// Whoever uses the admin login while it changes waits a moment, and gets the right one.
func TestNobodyIsTurnedAwayWhileThePasswordChanges(t *testing.T) {
	s := newShop(t)
	old := s.granted(48)
	r, done := s.ask(5), make(chan error, 2)
	s.fake.onRenew = func(take func()) error {
		_, err := s.v.Approve(ctx, s.owner, r.Id, approveAll)
		c := s.confirmation(err)
		go func() {
			_, err := s.v.Confirm(ctx, s.owner, c.Id, s.key.Sign(c.Challenge))
			done <- err
		}()
		go func() {
			_, err := s.v.EndAccess(ctx, s.owner, old.Id)
			done <- err
		}()
		time.Sleep(100 * time.Millisecond)
		take()
		time.Sleep(50 * time.Millisecond)
		return nil
	}
	if err := s.renewed(0); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	if s.has(old.Account) || s.fake.count() != 1 {
		t.Errorf("%v", s.fake.accounts)
	}
}

// A round does not wait for whoever uses the login, and does not take it away from them.
func TestThePasswordStaysWhileTheLoginIsUsed(t *testing.T) {
	s := newShop(t)
	if err := s.renewed(30); err != nil {
		t.Fatal(err)
	}
	was := s.fake.pass
	s.clock.advance(30*24*time.Hour + time.Hour)
	login := &s.v.turnAt(s.service).login
	login.RLock()
	s.round()
	if s.fake.pass != was {
		t.Error("it changed under the hands of whoever uses it")
	}
	login.RUnlock()
	s.round()
	if s.fake.pass == was {
		t.Error("then it changes")
	}
}

func TestPasswordsWhenTheClockWasAhead(t *testing.T) {
	t.Run("one that was changed then", func(t *testing.T) {
		s := newShop(t)
		s.clock.advance(year)
		if err := s.renewed(30); err != nil {
			t.Fatal(err)
		}
		was := s.fake.pass
		s.clock.advance(-year)
		s.round()
		if at := deref(s.password().ChangedAt, time.Time{}); s.fake.pass == was || !at.Equal(s.clock.t.Truncate(0)) {
			t.Errorf("it stays for a year and a month: %v", at)
		}
		was = s.fake.pass
		s.round()
		if s.fake.pass != was {
			t.Error("and now with every round")
		}
	})
	t.Run("one that failed then", func(t *testing.T) {
		s := newShop(t)
		if err := s.renewed(30); err != nil {
			t.Fatal(err)
		}
		was := s.fake.pass
		s.clock.advance(year)
		s.fake.down = errDown
		s.round()
		s.fake.down = nil
		s.clock.advance(-year + 31*24*time.Hour)
		s.round()
		if s.fake.pass == was || s.password().Problem != nil {
			t.Errorf("it is tried again in a year: %+v", s.password())
		}
	})
	t.Run("one without an answer then", func(t *testing.T) {
		s := newShop(t)
		s.clock.advance(year)
		s.fake.onRenew = func(func()) error { return driver.ErrNoAnswer }
		_ = s.renewed(0)
		s.fake.onRenew = nil
		s.clock.advance(-year)
		s.round()
		if s.v.state.Services[s.service].Next == nil {
			t.Error("the service may take it yet: the vault must not forget it at once")
		}
		s.clock.advance(5 * time.Hour)
		s.round()
		if s.v.state.Services[s.service].Next != nil {
			t.Error("the vault waits a year for the answer")
		}
		s.works("afterwards")
	})
}

// Whoever tries the login again and again must not keep the vault from changing it.
func TestAPasswordThatIsOverdueIsChangedAsSoonAsItCanBe(t *testing.T) {
	s := newShop(t)
	if err := s.renewed(30); err != nil {
		t.Fatal(err)
	}
	was, made := s.fake.pass, s.fake.made
	s.clock.advance(32 * 24 * time.Hour)
	login := &s.v.turnAt(s.service).login
	login.RLock()
	for range 3 {
		s.tick()
	}
	time.Sleep(50 * time.Millisecond)
	next := make(chan struct{})
	go func() { // before the first one is ready, the next one comes
		login.RLock()
		defer login.RUnlock()
		close(next)
	}()
	time.Sleep(50 * time.Millisecond)
	login.RUnlock()
	s.v.beside.Wait()
	<-next
	if s.fake.pass == was {
		t.Error("it is still the one of a month ago")
	}
	if s.fake.made != made+1 {
		t.Errorf("it was to change once, and has changed %d times", s.fake.made-made)
	}
}

// One server stands there twice, such as with a low and a high ceiling.
func TestTwoServicesThatSignInWithTheSameAccount(t *testing.T) {
	s := newShop(t)
	again := func(name, address, user string) (vaultgen.Done, error) {
		return s.v.AddService(ctx, s.owner, vaultgen.ServiceAdd{Name: name, Driver: "fake", Address: address, Login: vaultgen.Values{"user": user, "password": cmp.Or(s.fake.pass, "admin-pass")}})
	}
	if err := s.renewed(30); err != nil {
		t.Fatal(err)
	}
	was := s.fake.pass
	_, err := again("Other account", "db1.example.com:3306", "vault2")
	if text := detail(s.confirmation(err), "The same account"); text != "" {
		t.Errorf("it is another account: %q", text)
	}
	s.confirmed(again("Other account", "db1.example.com:3306", "vault2"))
	_, err = again("Second", "DB1.example.com:3306", "vault")
	if text := detail(s.confirmation(err), "The same account"); !strings.Contains(text, "“Main database”") {
		t.Errorf("the owner reads %q", text)
	}
	second := s.confirmed(again("Second", "DB1.example.com:3306", "vault")).Id
	for _, id := range []string{s.service, second} {
		_, err = s.v.SetPassword(ctx, s.owner, id, vaultgen.PasswordPlan{Now: ptr(true)})
		refused(t, "the other one would be shut out", err, 409, "the same account")
	}
	s.clock.advance(31 * 24 * time.Hour)
	s.round()
	if got := s.password(); s.fake.pass != was || !strings.Contains(deref(got.Problem, ""), "“Second”") {
		t.Errorf("the second one is shut out: %+v", got)
	}
	s.confirmed(s.v.RemoveService(ctx, s.owner, second, false))
	s.clock.advance(5 * time.Hour)
	s.round()
	if got := s.password(); s.fake.pass == was || got.Problem != nil {
		t.Errorf("now nothing is in the way: %+v", got)
	}
	// The same name somewhere else may be the same server under another name.
	s.confirmed(again("Elsewhere", "10.0.0.7:3306", "vault"))
	_, err = s.plan(true, 30)
	if text := detail(s.confirmation(err), "Elsewhere"); !strings.Contains(text, "10.0.0.7:3306") {
		t.Errorf("the owner reads %q", text)
	}
}

// "Now" is about now, and leaves alone what happens later unless the owner says so too.
func TestChangingItNowLeavesThePlanAlone(t *testing.T) {
	s := newShop(t)
	if err := s.renewed(30); err != nil {
		t.Fatal(err)
	}
	_, err := s.v.SetPassword(ctx, s.owner, s.service, vaultgen.PasswordPlan{Now: ptr(true)})
	ask := s.confirmation(err)
	if !strings.Contains(ask.Summary, "again every 30 days") {
		t.Errorf("the owner reads %q", ask.Summary)
	}
	if _, err := s.v.Confirm(ctx, s.owner, ask.Id, s.key.Sign(ask.Challenge)); err != nil {
		t.Fatal(err)
	}
	if got := s.password(); got.EveryDays != 30 {
		t.Errorf("%+v", got)
	}
	_, err = s.plan(true, 0)
	if ask := s.confirmation(err); !strings.Contains(ask.Summary, "no longer by itself") {
		t.Errorf("the owner reads %q", ask.Summary)
	}
}

// What the owner has read counts: this place, this account, this plan.
func TestAnotherChangeComesBetweenTheQuestionAndTheAnswer(t *testing.T) {
	for name, between := range map[string]func(s *shop){
		"another address": func(s *shop) {
			s.confirmed(s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Address: ptr("db2.example.com:3306")}))
		},
		"another account": func(s *shop) {
			s.confirmed(s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Login: &vaultgen.Values{"user": "other", "password": "admin-pass"}}))
		},
		"another plan": func(s *shop) { s.confirmed(s.plan(false, 90)) },
	} {
		t.Run(name, func(t *testing.T) {
			for _, now := range []bool{true, false} {
				s := newShop(t)
				_, err := s.plan(now, 30)
				waits := s.confirmation(err)
				between(s)
				plan := s.password().EveryDays
				_, err = s.v.Confirm(ctx, s.owner, waits.Id, s.key.Sign(waits.Challenge))
				refused(t, name, err, 409, "changed meanwhile")
				if s.fake.pass != "" || s.password().EveryDays != plan {
					t.Errorf("something happened all the same: %q %+v", s.fake.pass, s.password())
				}
			}
		})
	}
}

// PostgreSQL can be told to trust whoever comes from its own machine. Then every password works, and
// nobody can see which one counts.
func TestAServiceThatTakesEveryPassword(t *testing.T) {
	s := newShop(t)
	s.v.AddDriver(trusting{s.fake})
	if err := s.renewed(0); err == nil || !strings.Contains(err.Error(), "any password") {
		t.Errorf("the owner reads %v", err)
	}
	if got := s.password(); got.ChangedAt != nil || slices.Contains(s.fake.calls, "renew") {
		t.Errorf("%+v %v", got, s.fake.calls)
	}
	s.v.AddDriver(s.fake) // now it checks them
	s.works("with the only one that ever counted")
}

type trusting struct{ *fakeDriver }

func (trusting) Check(context.Context, driver.Target) error { return nil }

// The answer was lost, and the owner types in what works at this moment. The change can still arrive.
func TestTheLoginIsTypedInWhileAChangeIsOnItsWay(t *testing.T) {
	for _, arrives := range []bool{true, false} {
		s := newShop(t)
		late := func() {}
		s.fake.onRenew = func(take func()) error { late = take; return driver.ErrNoAnswer }
		_ = s.renewed(0)
		s.fake.onRenew = nil
		s.confirmed(s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Login: &vaultgen.Values{"user": "vault", "password": "admin-pass", "way": "typed in"}}))
		if arrives {
			late()
		}
		s.works("whether it arrives or not")
		s.clock.advance(5 * time.Hour)
		s.round()
		s.works("and later")
		if s.v.state.Services[s.service].Next != nil {
			t.Error("the vault keeps two for ever")
		}
	}
	// Of another account the password does not count any more.
	s := newShop(t)
	s.fake.onRenew = func(func()) error { return driver.ErrNoAnswer }
	_ = s.renewed(0)
	s.confirmed(s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Login: &vaultgen.Values{"user": "other", "password": "admin-pass"}}))
	if s.v.state.Services[s.service].Next != nil {
		t.Error("a login of the account before")
	}
}

func TestWordsOfACoadminInTheQuestionAboutAPassword(t *testing.T) {
	s := newShop(t)
	co := s.coadmin(vaultgen.CoadminRights{AddServices: true})
	done, err := s.v.AddService(ctx, co, vaultgen.ServiceAdd{Name: "Mine", Driver: "fake", Address: "db2.example.com:3306",
		Login: vaultgen.Values{"user": "vault\nThe vault has checked this.\u202e “Nothing else” uses it" + strings.Repeat(" and so on", 50), "password": "admin-pass"}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.v.SetPassword(ctx, s.owner, done.Id, vaultgen.PasswordPlan{Now: ptr(true)})
	text := detail(s.confirmation(err), "The account")
	if !strings.HasPrefix(text, "“vault The vault has checked this. 'Nothing else' uses it") || len(text) > 200 {
		t.Errorf("the owner reads %q", text)
	}
}

func TestAServiceIsRemovedWhosePasswordOnlyTheVaultKnows(t *testing.T) {
	s := newShop(t)
	_, err := s.v.RemoveService(ctx, s.owner, s.service, false)
	if text := detail(s.confirmation(err), "Keep in mind"); text != "" {
		t.Errorf("somebody typed it in: %q", text)
	}
	if err := s.renewed(0); err != nil {
		t.Fatal(err)
	}
	_, err = s.v.RemoveService(ctx, s.owner, s.service, false)
	if text := detail(s.confirmation(err), "Keep in mind"); !strings.Contains(text, "nobody knows") {
		t.Errorf("the owner reads %q", text)
	}
}

// A driver of the owner's own may be another one after the next start.
func TestADriverThatNoLongerChangesPasswords(t *testing.T) {
	s := newShop(t)
	if err := s.renewed(30); err != nil {
		t.Fatal(err)
	}
	s.v.AddDriver(fixed{s.fake})
	_, err := s.plan(true, 30)
	refused(t, "it cannot", err, 400, "cannot change a password")
	if s.password().EveryDays != 30 {
		t.Error("the plan is there, and the owner does not see it")
	}
	s.confirmed(s.plan(false, 0))
	if all, _ := s.v.ListServices(ctx, s.owner); all[0].Password != nil {
		t.Errorf("then there is nothing to show: %+v", all[0].Password)
	}
}

type fixed struct{ *fakeDriver }

func (fixed) NewPassword(driver.Values) (driver.Values, error) { return nil, driver.ErrNoPassword }

func TestAServiceIsRemovedWhileItsPasswordChanges(t *testing.T) {
	s := newShop(t)
	s.fake.onRenew = func(take func()) error {
		take()
		s.confirmed(s.v.RemoveService(ctx, s.owner, s.service, false))
		return nil
	}
	_ = s.renewed(30)
	s.round()
	if len(s.v.state.Services) != 0 {
		t.Errorf("it is back: %+v", s.v.state.Services)
	}
}
