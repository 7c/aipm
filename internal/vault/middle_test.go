package vault

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/vault/driver"
)

// What reviews of the vault found about things that happen in the middle of others: something is
// taken away while it is used, the vault is locked or stops, and a service gives no answer.

// lost makes the account, and its answer never comes back.
type lostAnswer struct{ *fakeDriver }

func (l lostAnswer) Create(c context.Context, t driver.Target, account string, r driver.Values, until time.Time) (driver.Values, error) {
	_, _ = l.fakeDriver.Create(c, t, account, r, until)
	return nil, driver.ErrNoAnswer
}

func TestAnAccessThatEndsWhileItsAccountIsMade(t *testing.T) {
	s := newShop(t)
	r := s.ask(5)
	s.fake.onCreate = func() { // the project ends it before the account is there
		all, _ := s.v.ListAccesses(ctx, s.aipm, true, "")
		if _, err := s.v.EndAccess(ctx, s.aipm, all[0].Id); err != nil {
			t.Error(err)
		}
		if a := s.access(all[0].Id); a.State != vaultgen.AccessEnding {
			t.Errorf("nobody knows yet whether there is an account, and the access is %s", a.State)
		}
	}
	s.v.AddDriver(lostAnswer{s.fake})
	_, err := s.v.Approve(ctx, s.owner, r.Id, vaultgen.Approve{})
	c := s.confirmation(err)
	_, _ = s.v.Confirm(ctx, s.owner, c.Id, s.key.Sign(c.Challenge))
	s.clock.advance(time.Hour)
	s.tick()
	all, _ := s.v.ListAccesses(ctx, s.owner, false, "")
	if s.fake.count() != 0 || all[0].State != vaultgen.AccessFailed {
		t.Errorf("the access is %q, and these accounts are there: %v", all[0].State, s.fake.accounts)
	}
}

func TestACoadminThatMayOnlyOfferDeclinesNothing(t *testing.T) {
	s := newShop(t)
	offers := s.coadmin(vaultgen.CoadminRights{Offer: true})
	change := vaultgen.PackageWrite{ServiceId: s.service, Title: "Read the orders", Rights: level("1"), MaxHours: 48}
	r := s.ask(5)
	_, err := s.v.ChangePackage(ctx, offers, s.pack, change)
	refused(t, "changing it", err, 409, "waits for this package")
	_, err = s.v.RemovePackage(ctx, offers, s.pack)
	refused(t, "removing it", err, 409, "waits for this package")
	if got, _ := s.v.GetRequest(ctx, s.owner, r.Id); got.Status != vaultgen.RequestWaiting {
		t.Errorf("the request is %s by %s", got.Status, deref(got.AnsweredBy, ""))
	}
	if _, err := s.v.RemoveCoadmin(ctx, s.owner, offers.ID, false); err != nil {
		t.Fatal(err)
	}
	answers := s.coadmin(vaultgen.CoadminRights{Offer: true, Grant: &vaultgen.GrantRight{Clients: []string{"*"}, Projects: []string{"0x995"}, Services: []string{"*"}, MaxHours: 5, PerDay: 9}})
	if _, err := s.v.ChangePackage(ctx, answers, s.pack, change); err != nil {
		t.Errorf("one that may answer it: %v", err)
	}
	if got, _ := s.v.GetRequest(ctx, s.owner, r.Id); got.Status != vaultgen.RequestDeclined {
		t.Errorf("the request is %s", got.Status)
	}
}

func TestTheServiceChangesAfterTheQuestion(t *testing.T) {
	s := newShop(t)
	r := s.ask(1)
	_, err := s.v.Approve(ctx, s.owner, r.Id, vaultgen.Approve{})
	shown := s.confirmation(err)
	s.confirmed(s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Address: ptr("db9.example.com:3306")}))
	_, err = s.v.Confirm(ctx, s.owner, shown.Id, s.key.Sign(shown.Challenge))
	refused(t, "another address than was shown", err, 409, "changed")
	if s.fake.count() != 0 {
		t.Error("an account was made")
	}
	if raw, _ := json.Marshal(s.fake.seen); strings.Count(string(raw), "db9") == 0 {
		t.Error("the change itself was not tried")
	}
}

// The address of a service stays as long as an account is there.
func TestAServiceMovesOnlyWithoutAccounts(t *testing.T) {
	s := newShop(t)
	s.granted(5)
	move := func() error {
		_, err := s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Address: ptr("db2.example.com:3306")})
		return err
	}
	refused(t, "with an account there", move(), 409, "still open")

	s = newShop(t)
	waits := s.confirmation(func() error {
		_, err := s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Address: ptr("db2.example.com:3306")})
		return err
	}())
	s.granted(5)
	_, err := s.v.Confirm(ctx, s.owner, waits.Id, s.key.Sign(waits.Challenge))
	refused(t, "with one that came after the question", err, 409, "changed meanwhile")
}

// slow does something in the middle of an operation, when the vault compares rights with a ceiling.
type slow struct {
	*fakeDriver
	during *func()
}

func (d slow) Within(r, c driver.Values) error {
	if f := *d.during; f != nil {
		*d.during = nil
		f()
	}
	return d.fakeDriver.Within(r, c)
}

func (s *shop) during() *func() {
	during := new(func())
	s.v.AddDriver(slow{s.fake, during})
	return during
}

func TestAPackageThatWasTakenBack(t *testing.T) {
	remove := func(s *shop) {
		if _, err := s.v.RemovePackage(ctx, s.owner, s.pack); err != nil {
			s.t.Error(err)
		}
	}
	for what, take := range map[string]func(s *shop){
		"removed": remove,
		"changed": func(s *shop) {
			s.confirmed(s.v.ChangePackage(ctx, s.owner, s.pack, vaultgen.PackageWrite{ServiceId: s.service, Title: "All orders", Rights: level("1"), MaxHours: 48}))
		},
	} {
		s := newShop(t)
		night, r := s.coadmin(everything()), s.ask(5)
		*s.during() = func() { take(s) }
		_, err := s.v.Approve(ctx, night, r.Id, approveAll)
		refused(t, what+" while a co-admin grants it", err, 409, "declined already")
		if s.fake.count() != 0 {
			t.Errorf("%s: an account was made", what)
		}
	}
	t.Run("while its change waits for the passkey", func(t *testing.T) {
		s := newShop(t)
		_, err := s.v.ChangePackage(ctx, s.owner, s.pack, vaultgen.PackageWrite{ServiceId: s.service, Title: "Read the orders", Rights: level("2"), MaxHours: 48})
		c := s.confirmation(err)
		remove(s)
		if _, err := s.v.Confirm(ctx, s.owner, c.Id, s.key.Sign(c.Challenge)); err == nil {
			t.Error("the owner is told that it changed")
		}
		if packs, _ := s.v.ListPackages(ctx, s.owner); len(packs) != 0 {
			t.Errorf("it is offered again: %+v", packs)
		}
	})
	t.Run("while another one is offered there and the service goes", func(t *testing.T) {
		s := newShop(t)
		_, err := s.v.AddPackage(ctx, s.owner, vaultgen.PackageWrite{ServiceId: s.service, Title: "All orders", Rights: level("2"), MaxHours: 48})
		c := s.confirmation(err)
		s.confirmed(s.v.RemoveService(ctx, s.owner, s.service, false))
		if _, err := s.v.Confirm(ctx, s.owner, c.Id, s.key.Sign(c.Challenge)); err == nil {
			t.Error("something is offered at a service that is not there")
		}
	})
}

// A service is not removed while an account is being made there: nobody could say afterwards whether
// one is left.
func TestRemovingAServiceWhileAnAccountIsMade(t *testing.T) {
	s := newShop(t)
	r := s.ask(5)
	var err error
	s.fake.onCreate = func() { _, err = s.v.RemoveService(ctx, s.owner, s.service, true) }
	s.confirmed(s.v.Approve(ctx, s.owner, r.Id, approveAll))
	refused(t, "in the middle", err, 409, "still open")

	s = newShop(t)
	r = s.ask(5)
	s.fake.onCreate = func() {
		all, _ := s.v.ListAccesses(ctx, s.owner, true, "")
		if _, err := s.v.EndAccess(ctx, s.owner, all[0].Id); err != nil {
			t.Error(err)
		}
		_, err = s.v.RemoveService(ctx, s.owner, s.service, true)
	}
	_, failed := s.v.Approve(ctx, s.owner, r.Id, approveAll)
	c := s.confirmation(failed)
	_, _ = s.v.Confirm(ctx, s.owner, c.Id, s.key.Sign(c.Challenge))
	refused(t, "and it was ended", err, 409, "being made")
	s.tick()
	if s.fake.count() != 0 {
		t.Error("its account is still there")
	}
}

func TestOtherAccountsStayThanWereNamed(t *testing.T) {
	s := newShop(t)
	end := func(a vaultgen.Access) {
		if _, err := s.v.EndAccess(ctx, s.owner, a.Id); err != nil {
			t.Fatal(err)
		}
	}
	first := s.granted(5)
	s.holdsOn(first.Account)
	end(first)
	_, err := s.v.RemoveService(ctx, s.owner, s.service, true)
	c := s.confirmation(err)
	second := s.granted(5)
	s.holdsOn(second.Account)
	end(second)
	s.clock.advance(time.Minute)
	s.tick()
	if a, b := s.access(first.Id), s.access(second.Id); a.State != vaultgen.AccessEnded || b.State != vaultgen.AccessEnding {
		t.Fatalf("the first is gone, the second not yet: %s, %s", a.State, b.State)
	}
	_, err = s.v.Confirm(ctx, s.owner, c.Id, s.key.Sign(c.Challenge))
	refused(t, "as many, but others", err, 409, "look at it again")
}

// Nothing that happens at one service ends the whole vault.
func TestADriverThatFallsOver(t *testing.T) {
	if os.Getenv("AIPM_TEST_CHILD") == "" {
		c := exec.Command(os.Args[0], "-test.run=^TestADriverThatFallsOver$")
		c.Env = append(os.Environ(), "AIPM_TEST_CHILD=1")
		if out, err := c.CombinedOutput(); err != nil {
			t.Errorf("%v\n%s", err, out)
		}
		return
	}
	s := newShop(t)
	a := s.granted(5)
	s.v.AddDriver(fallsOver{s.fake})
	if got, err := s.v.EndAccess(ctx, s.owner, a.Id); err != nil || got.State != vaultgen.AccessEnding || !strings.Contains(deref(got.Problem, ""), "fell over") {
		t.Errorf("%+v %v", got, err)
	}
	s.v.AddDriver(s.fake)
	s.rounds()
	if s.has(a.Account) {
		t.Error("the account is still there")
	}
}

type fallsOver struct{ *fakeDriver }

func (fallsOver) End(context.Context, driver.Target, string, driver.Values) error { panic("oh") }

// The vault stopped between granting an access and saying that its account is to be made by hand.
func TestAnAccountByHandThatNobodyWasToldToMake(t *testing.T) {
	s := newShop(t)
	s.byHand()
	a := s.granted(5)
	if err := s.v.change(func(t *change) error {
		is := t.Accesses[a.Id]
		is.State = vaultgen.AccessMaking
		t.Accesses[a.Id] = is
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	s.restarted()
	s.unlock()
	s.tick()
	if got := s.access(a.Id); got.State != vaultgen.AccessEnded || got.NeedsOwner {
		t.Errorf("there is nothing to remove, and the owner reads %+v", got)
	}
}

func TestTheLimitPerDayHoldsAfterAStart(t *testing.T) {
	s := newShop(t)
	rights := everything()
	rights.Grant.PerDay = 1
	added := s.confirmed(s.v.AddCoadmin(ctx, s.owner, vaultgen.CoadminWrite{Name: "Night shift", Rights: rights}))
	if _, err := s.v.Approve(ctx, s.let(added), s.ask(1).Id, approveAll); err != nil {
		t.Fatal(err)
	}
	s.clock.advance(2 * time.Hour)
	s.tick()
	s.restarted()
	s.unlock()
	_, err := s.v.Approve(ctx, s.let(added), s.ask(1).Id, approveAll)
	refused(t, "a second one", err, 403, "1 a day")
	if list, _ := s.v.ListCoadmins(ctx, s.owner); list[0].GrantedToday != 1 {
		t.Errorf("the owner reads %d", list[0].GrantedToday)
	}
	s.clock.advance(23 * time.Hour)
	if _, err := s.v.Approve(ctx, s.let(added), s.ask(1).Id, approveAll); err != nil {
		t.Errorf("a day later: %v", err)
	}
	if _, err := s.v.RemoveCoadmin(ctx, s.owner, added.Id, false); err != nil || len(s.v.state.Grants) != 0 {
		t.Errorf("its key is gone, and the vault goes on counting: %v %v", s.v.state.Grants, err)
	}
}

// A locked vault cannot use any admin login. What is taken away it goes on writing down.
func TestWhatIsTakenAwayWhileTheVaultIsLockedHolds(t *testing.T) {
	s := newShop(t)
	added := s.confirmed(s.v.AddCoadmin(ctx, s.owner, vaultgen.CoadminWrite{Name: "Night shift", Rights: everything()}))
	a, r := s.granted(5), s.ask(1)
	s.lock()
	if _, err := s.v.RemoveCoadmin(ctx, s.owner, added.Id, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.v.Decline(ctx, s.owner, r.Id, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.v.EndAccess(ctx, s.owner, a.Id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.v.RemovePackage(ctx, s.owner, s.pack); err != nil {
		t.Fatal(err)
	}
	s.restarted() // it stops before it is opened again
	s.unlock()
	s.worksNot(*added.Key)("after a start")
	if _, err := s.v.CollectLogin(ctx, s.aipm, a.Id); err == nil {
		t.Error("the login is handed out")
	}
	_, err := s.v.Approve(ctx, s.owner, r.Id, approveAll)
	refused(t, "a request that was declined", err, 409, "")
	if packs, _ := s.v.ListPackages(ctx, s.owner); len(packs) != 0 {
		t.Errorf("the package is offered: %+v", packs)
	}
	s.tick()
	if s.has(a.Account) {
		t.Error("the account is there")
	}
}

func TestNoLoginIsHandedOutBeforeTheVaultWasOpened(t *testing.T) {
	s := newShop(t)
	a := s.granted(5)
	s.lock()
	if _, err := s.v.CollectLogin(ctx, s.aipm, a.Id); err != nil {
		t.Errorf("while it is locked its memory knows: %v", err)
	}
	s.restarted()
	_, err := s.v.CollectLogin(ctx, s.aipm, a.Id)
	refused(t, "after a start", err, 423, "not opened")
	s.unlock()
	if _, err := s.v.CollectLogin(ctx, s.aipm, a.Id); err != nil {
		t.Error(err)
	}
}

// Whoever locks the vault stops what is about to become valid, and nothing that is taken away.
func TestLockingTheVaultInTheMiddle(t *testing.T) {
	t.Run("of what was confirmed", func(t *testing.T) {
		s := newShop(t)
		_, err := s.v.AddClient(ctx, s.owner, vaultgen.ClientAdd{Name: "Another one"})
		c := s.confirmation(err)
		s.v.changing.Lock() // something else is on its way
		done := make(chan error)
		go func() {
			_, err := s.v.Confirm(ctx, s.owner, c.Id, s.key.Sign(c.Challenge))
			done <- err
		}()
		time.Sleep(100 * time.Millisecond)
		s.v.forget()
		s.v.changing.Unlock()
		refused(t, "a locked vault lets nobody in", <-done, 423, "locked")
		s.unlock()
		if all, _ := s.v.ListClients(ctx, s.owner); len(all) != 1 {
			t.Errorf("it was let in all the same: %+v", all)
		}
	})
	for what, during := range map[string]func(s *shop){
		"of taking a key away": func(s *shop) {
			if _, err := s.v.RemoveClient(ctx, s.owner, s.aipm.ID, false); err != nil {
				s.t.Fatal(err)
			}
		},
		"of opening it": func(s *shop) {
			if _, err := s.v.RemoveClient(ctx, s.owner, s.aipm.ID, false); err != nil {
				s.t.Fatal(err)
			}
			s.lock()
			_ = s.v.Unlock(ctx, Caller{}, phrase)
		},
	} {
		t.Run(what, func(t *testing.T) {
			for moment := 1; ; moment++ {
				s := newShop(t)
				n, before := 0, s.v.now
				s.v.now = func() time.Time {
					if n++; n == moment && s.v.mu.TryLock() {
						s.v.mu.Unlock()
						s.v.forget()
					}
					return before()
				}
				during(s)
				s.v.now = before
				s.v.forget()
				s.everywhere(s.worksNot(s.aipmKey))
				if n < moment {
					return
				}
			}
		})
	}
}

// While something is taken away, everything else goes on.
func TestNobodyIsTurnedAwayWhileSomethingChanges(t *testing.T) {
	s := newShop(t)
	offers := s.coadmin(vaultgen.CoadminRights{Offer: true})
	over := make(chan struct{})
	var all sync.WaitGroup
	for range 4 {
		all.Add(1)
		go func() {
			defer all.Done()
			for {
				select {
				case <-over:
					return
				default:
				}
				if _, ok := s.v.Key(ctx, s.aipmKey); !ok {
					t.Error("the server's key does not work for a moment")
					return
				}
				if list, err := s.v.ListPackages(ctx, s.aipm); err != nil || len(list) != 1 {
					t.Errorf("a package that is just being changed: %+v %v", list, err)
					return
				}
				if _, err := s.v.Log(ctx, s.owner, 0, 200); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	for i := range 60 {
		if _, err := s.v.ChangePackage(ctx, offers, s.pack, vaultgen.PackageWrite{ServiceId: s.service, Title: "Read the orders", Rights: level("1"), MaxHours: 10 + i}); err != nil {
			t.Error(err)
		}
		s.tick()
	}
	close(over)
	all.Wait()
}

// A caller that hangs up leaves nothing half done. The service is asked on, or it would stop in the middle.
func TestACallerHangsUp(t *testing.T) {
	s := newShop(t)
	r := s.ask(5)
	_, err := s.v.Approve(ctx, s.owner, r.Id, approveAll)
	c := s.confirmation(err)
	hung, cancel := context.WithCancel(ctx)
	s.fake.onCreate = cancel
	done, err := s.v.Confirm(hung, s.owner, c.Id, s.key.Sign(c.Challenge))
	if err != nil {
		t.Fatal(err)
	}
	if a := s.access(done.Id); a.State != vaultgen.AccessActive || !s.has(a.Account) {
		t.Errorf("the account is not there: %+v", a)
	}
	if _, err := s.v.RemoveClient(hung, s.owner, s.aipm.ID, true); err != nil {
		t.Error(err)
	}
	s.everywhere(s.worksNot(s.aipmKey))
	if s.fake.count() != 0 {
		t.Error("its account is still there")
	}
}
