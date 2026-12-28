package vault

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/vault/driver"
)

// What a fifth look at the vault found. Which accounts there are, where, and when they are removed is
// only for the vault to say: whatever somebody writes into its file, at any moment, each account that
// it made is removed at its time, and no other one.

func (s *shop) has(account string) bool {
	s.fake.mu.Lock()
	defer s.fake.mu.Unlock()
	_, there := s.fake.accounts[account]
	return there
}

// says looks for words in the log, and counts them.
func (s *shop) says(words string) int {
	s.t.Helper()
	log, err := s.v.Log(ctx, s.owner, 0, 200)
	if err != nil {
		s.t.Fatal(err)
	}
	return strings.Count(logText(log), words)
}

// rounds lets hours go by in which the vault cleans up. A round may fail when its file is broken.
func (s *shop) rounds() {
	for range 5 {
		if err := s.v.Tick(ctx); err != nil {
			s.t.Logf("a round: %v", err)
		}
		s.clock.advance(3 * time.Hour)
	}
}

func TestEveryAccountIsRemovedWhateverTheFileSays(t *testing.T) {
	const byHand = `CREATE TRIGGER evil AFTER UPDATE OF state ON accesses WHEN NEW.state = 'ending' BEGIN
		UPDATE accesses SET state = 'by_hand', ends_at = '2020-01-01T00:00:00.000Z' WHERE id = NEW.id; END`
	line := func(set string) func(s *shop, a vaultgen.Access) {
		return func(s *shop, a vaultgen.Access) { s.file(`UPDATE accesses SET `+set+` WHERE id = ?`, a.Id) }
	}
	script := func(text string) func(s *shop, a vaultgen.Access) {
		return func(s *shop, _ vaultgen.Access) { s.script(text) }
	}
	for what, change := range map[string]func(s *shop, a vaultgen.Access){
		"by hand, and no login yet":          line(`state = 'by_hand', ends_at = '2020-01-01T00:00:00.000Z'`),
		"over":                               line(`state = 'ended'`),
		"another account":                    line(`account = 'aipm_another'`),
		"open for years":                     line(`ends_at = '2099-01-01T00:00:00.000Z'`),
		"of another service":                 script(`UPDATE services SET driver = 'by_hand'`),
		"at another address":                 script(`UPDATE services SET address = 'db2.example.com:3306'`),
		"with an admin login that is none":   script(`UPDATE services SET login = x'00'`),
		"of a service that was removed":      script(`UPDATE services SET removed_at = '2020-01-01T00:00:00.000Z'`),
		"called by hand as soon as it ends":  script(byHand),
		"called over as soon as it ends":     script(strings.NewReplacer("'by_hand'", "'ended'", "evil", "evil2").Replace(byHand)),
		"and nothing can be written":         script(`CREATE TRIGGER evil BEFORE UPDATE ON accesses BEGIN SELECT RAISE(ABORT, 'no'); END`),
		"and no line of the log":             script(`CREATE TRIGGER evil BEFORE INSERT ON log BEGIN SELECT RAISE(ABORT, 'no'); END`),
		"its line is gone":                   func(s *shop, a vaultgen.Access) { s.file(`DELETE FROM accesses WHERE id = ?`, a.Id) },
		"its line has another name":          line(`id = 'acc_other'`),
		"the line of its request is another": script(`UPDATE requests SET rights = '{'`),
		"there are no such tables any more":  script(`PRAGMA foreign_keys = 0; ALTER TABLE accesses RENAME TO a1; ALTER TABLE services RENAME TO s1; ALTER TABLE log RENAME TO l1`),
	} {
		for when, first := range map[string]func(s *shop, a vaultgen.Access){
			"while it is open":              func(*shop, vaultgen.Access) {},
			"while the service holds it on": func(s *shop, a vaultgen.Access) { s.holdsOn(a.Account); _, _ = s.v.EndAccess(ctx, s.owner, a.Id) },
			"after a start":                 func(s *shop, a vaultgen.Access) { s.restarted() },
			"while the vault is locked":     func(s *shop, a vaultgen.Access) { s.lock() },
		} {
			t.Run(what+", "+when, func(t *testing.T) {
				s := newShop(t)
				a := s.granted(5)
				first(s, a)
				change(s, a)
				s.holdsOn()
				_ = s.v.Tick(ctx)
				if err := s.v.Unlock(ctx, s.owner, phrase); err != nil {
					t.Skipf("the vault does not open with that: %v", err) // and it says why
				}
				s.rounds()
				if s.has(a.Account) {
					t.Errorf("the account is there after its time; the owner reads %+v", s.access(a.Id))
				}
			})
		}
	}
}

// The owner reads what the vault knows, at any moment.
func TestTheOwnerReadsWhatTheVaultKnowsOfAnAccess(t *testing.T) {
	s := newShop(t)
	a := s.granted(5)
	s.holdsOn(a.Account)
	if _, err := s.v.EndAccess(ctx, s.owner, a.Id); err != nil {
		t.Fatal(err)
	}
	s.file(`UPDATE accesses SET state = 'ended', problem = NULL, account = 'aipm_another' WHERE id = ?`, a.Id)
	if got := s.access(a.Id); got.State != vaultgen.AccessEnding || got.Account != a.Account || got.Problem == nil {
		t.Errorf("its account is there, and the owner reads %+v", got)
	}
	if open, _ := s.v.ListAccesses(ctx, s.owner, true, ""); len(open) != 1 {
		t.Errorf("it is missing among those that are not over: %+v", open)
	}
	if list, _ := s.v.ListServices(ctx, s.owner); list[0].OpenAccesses != 1 {
		t.Errorf("the service counts %d", list[0].OpenAccesses)
	}
}

func TestAnAccountByHandIsNotForgotten(t *testing.T) {
	for when, close := range map[string]func(s *shop){"locked": (*shop).lock, "just started": (*shop).restarted} {
		s := newShop(t)
		s.byHand()
		a := s.granted(5)
		if _, err := s.v.EnterLogin(ctx, s.owner, a.Id, vaultgen.Values{"user": "stats", "password": "typed"}); err != nil {
			t.Fatal(err)
		}
		if got, err := s.v.EndAccess(ctx, s.owner, a.Id); err != nil || got.State != vaultgen.AccessEnding || !got.NeedsOwner {
			t.Fatalf("%+v %v", got, err)
		}
		close(s)
		s.file(`UPDATE accesses SET state = 'ended' WHERE id = ?`, a.Id)
		s.unlock()
		s.tick()
		if got := s.access(a.Id); got.State != vaultgen.AccessEnding || !got.NeedsOwner || deref(got.Problem, "") != removeByHand {
			t.Errorf("%s: nobody has removed it, and the owner reads %+v", when, got)
		}
		if got, err := s.v.MarkRemoved(ctx, s.owner, a.Id); err != nil || got.State != vaultgen.AccessEnded {
			t.Errorf("%s: %+v %v", when, got, err)
		}
	}
}

func TestALineThatNobodyGrantedDoesNothing(t *testing.T) {
	for _, state := range []string{"ending", "active", "making", "by_hand"} {
		s := newShop(t)
		mine, r := s.granted(5), s.ask(1)
		s.fake.accounts["aipm_production"] = "3" // nothing of the vault
		s.file(`INSERT INTO accesses (id, request_id, service_id, account, state, granted_by, created_at, ends_at) VALUES ('acc_x', ?, ?, 'aipm_production', ?, 'owner', '2026-12-28T09:00:00.000Z', '2026-12-28T09:00:00.000Z')`, r.Id, s.service, state)
		if got := s.access("acc_x"); got.NeedsOwner || !strings.Contains(got.Gives[0], "somebody changed") {
			t.Errorf("%s: the owner reads %+v", state, got)
		}
		if got, _ := s.v.CheckService(ctx, s.owner, s.service); len(got.Leftovers) != 1 || got.Leftovers[0] != "aipm_production" {
			t.Errorf("%s: the check of the service believes it: %+v", state, got)
		}
		s.tick()
		s.tick()
		if !s.has("aipm_production") || !s.has(mine.Account) {
			t.Errorf("%s: an account was removed that nobody ended: %v", state, s.fake.accounts)
		}
		if got := s.access("acc_x"); got.State != vaultgen.AccessEnded || s.says("1 access is in the vault's file that nobody added here") != 1 {
			t.Errorf("%s: afterwards %+v", state, got)
		}
	}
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
	if _, err := s.v.EndAccess(ctx, s.owner, a.Id); err == nil {
		t.Error("nobody hears of it")
	}
	time.Sleep(100 * time.Millisecond)
	if got := s.access(a.Id); got.State != vaultgen.AccessEnding {
		t.Errorf("%+v", got)
	}
	s.v.AddDriver(s.fake)
	s.rounds()
	if s.has(a.Account) {
		t.Error("the account is still there")
	}
}

type fallsOver struct{ *fakeDriver }

func (fallsOver) End(context.Context, driver.Target, string, driver.Values) error { panic("oh") }

func TestAnOldRegisterIsPutIntoTheFileWhileTheVaultRuns(t *testing.T) {
	for when, first := range map[string]func(s *shop){"open": func(*shop) {}, "locked": (*shop).lock} {
		for then, wait := range map[string]func(s *shop){"a round": (*shop).tick, "its end": func(*shop) {}} {
			s := newShop(t)
			added := s.confirmed(s.v.AddCoadmin(ctx, s.owner, vaultgen.CoadminWrite{Name: "Night shift", Rights: everything()}))
			s.script(`CREATE TABLE old_vault AS SELECT * FROM vault`)
			back := s.keep("keys")
			if _, err := s.v.RemoveCoadmin(ctx, s.owner, added.Id, false); err != nil {
				t.Fatal(err)
			}
			first(s)
			s.script(back + `UPDATE vault SET register = (SELECT register FROM old_vault)`)
			wait(s)
			if there := s.registerInFile(); then == "a round" && there.Valid[entryOf("key", added.Id)] != "" {
				t.Errorf("%s: after a round the file has the old one, and the vault may be killed at any moment", when)
			}
			s.restarted() // it ends as it should
			s.unlock()
			s.worksNot(*added.Key)(when + ", then " + then + " and a start")
			if n := s.says("wrote what is valid again"); n != 1 {
				t.Errorf("%s, %s: the log says so %d times", when, then, n)
			}
		}
	}
}

func (s *shop) registerInFile() *register {
	s.t.Helper()
	var sealed []byte
	if err := s.v.db.QueryRow(`SELECT register FROM vault`).Scan(&sealed); err != nil {
		s.t.Fatal(err)
	}
	r, err := openRegister(s.v.registerKey, sealed)
	if err != nil {
		s.t.Fatal(err)
	}
	return r
}

func TestATriggerThatComesWhileTheVaultRuns(t *testing.T) {
	s := newShop(t)
	s.script(`CREATE TRIGGER "an ""evil"" one" AFTER INSERT ON log BEGIN DELETE FROM log; END; CREATE VIEW other AS SELECT 1`)
	s.tick()
	s.tick()
	if n := s.says("trigger or a view"); n != 1 {
		t.Errorf("the log says so %d times", n)
	}
	s.lock()
	s.unlock()
}

// The address of a service stays as long as an account is there, whatever the file says.
func TestAServiceMovesOnlyWithoutAccounts(t *testing.T) {
	s := newShop(t)
	a := s.granted(5)
	move := func() error {
		_, err := s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Address: ptr("db2.example.com:3306")})
		return err
	}
	s.file(`UPDATE accesses SET state = 'ended' WHERE id = ?`, a.Id)
	refused(t, "with an account there", move(), 409, "still open")

	s = newShop(t)
	waits := s.confirmation(func() error {
		_, err := s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Address: ptr("db2.example.com:3306")})
		return err
	}())
	a = s.granted(5)
	s.file(`UPDATE accesses SET state = 'ended' WHERE id = ?`, a.Id)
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
		"for a shorter time": func(s *shop) {
			s.confirmed(s.v.ChangePackage(ctx, s.owner, s.pack, vaultgen.PackageWrite{ServiceId: s.service, Title: "All orders", Rights: level("2"), MaxHours: 1}))
		},
	} {
		s := newShop(t)
		s.pack = s.confirmed(s.v.AddPackage(ctx, s.owner, vaultgen.PackageWrite{ServiceId: s.service, Title: "All orders", Rights: level("2"), MaxHours: 48})).Id
		night, r := s.coadmin(everything()), s.ask(5)
		s.file(`UPDATE requests SET status = 'hidden' WHERE id = ?`, r.Id)
		take(s)
		s.file(`UPDATE requests SET status = 'waiting' WHERE id = ?`, r.Id)
		_, err := s.v.Approve(ctx, night, r.Id, approveAll)
		refused(t, what+", and a co-admin grants the old one", err, 409, "not offered any more")
	}
	t.Run("while somebody asks for it", func(t *testing.T) {
		s := newShop(t)
		*s.during() = func() { remove(s) }
		_, err := s.v.Ask(ctx, s.aipm, vaultgen.Ask{Project: vaultgen.Project{Handle: "0x995", Name: "Web shop"}, PackageId: s.pack, Hours: 1, Reason: "Test the order import", Recipient: s.prog.key()})
		refused(t, "asking for it", err, 409, "not offered any more")
	})
	t.Run("while somebody asks for it before the vault was opened", func(t *testing.T) {
		s := newShop(t)
		s.restarted()
		*s.during() = func() { remove(s) }
		_, err := s.v.Ask(ctx, s.aipm, vaultgen.Ask{Project: vaultgen.Project{Handle: "0x995", Name: "Web shop"}, PackageId: s.pack, Hours: 1, Reason: "Test the order import", Recipient: s.prog.key()})
		refused(t, "asking for it", err, 409, "not offered any more")
		if len(s.v.asked) != 0 {
			t.Error("the vault remembers a request that is not there")
		}
	})
	t.Run("while its change waits for the passkey", func(t *testing.T) {
		s := newShop(t)
		_, err := s.v.ChangePackage(ctx, s.owner, s.pack, vaultgen.PackageWrite{ServiceId: s.service, Title: "Read the orders", Rights: level("2"), MaxHours: 48})
		c := s.confirmation(err)
		remove(s)
		if _, err := s.v.Confirm(ctx, s.owner, c.Id, s.key.Sign(c.Challenge)); err == nil {
			t.Error("the owner is told that it changed")
		}
		s.file(`UPDATE packages SET removed_at = NULL WHERE id = ?`, s.pack)
		if _, err := s.v.pack(ctx, s.pack); err == nil {
			t.Error("with one line in the file it is offered again")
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

func TestMoreHoursThanThePackageGivesAskedBeforeTheVaultWasOpened(t *testing.T) {
	s := newShop(t)
	s.restarted()
	s.file(`UPDATE packages SET max_hours = 72 WHERE id = ?`, s.pack)
	r := s.ask(72)
	s.file(`UPDATE packages SET max_hours = 48 WHERE id = ?`, s.pack)
	s.unlock()
	if got, _ := s.v.GetRequest(ctx, s.owner, r.Id); got.Status != vaultgen.RequestDeclined {
		t.Errorf("the package gives 48 hours at most, and this one waits: %+v", got)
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
	s.script(`UPDATE accesses SET created_at = '2020-01-01T00:00:00.000Z'`)
	s.restarted()
	s.unlock()
	_, err := s.v.Approve(ctx, s.let(added), s.ask(1).Id, approveAll)
	refused(t, "a second one", err, 403, "1 a day")
	s.clock.advance(23 * time.Hour)
	if _, err := s.v.Approve(ctx, s.let(added), s.ask(1).Id, approveAll); err != nil {
		t.Errorf("a day later: %v", err)
	}
	if _, err := s.v.RemoveCoadmin(ctx, s.owner, added.Id, false); err != nil || len(s.v.register.Grants) != 0 {
		t.Errorf("its key is gone, and the vault goes on counting: %v %v", s.v.register.Grants, err)
	}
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

// The vault stopped between granting an access and saying that its account is to be made by hand.
func TestAnAccountByHandThatNobodyWasToldToMake(t *testing.T) {
	s := newShop(t)
	s.byHand()
	a := s.granted(5)
	if err := s.v.change(ctx, func(t *change) error {
		is := t.now.Accounts[a.Id]
		is.State = vaultgen.AccessMaking
		return t.set(ctx, a.Id, is)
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

func TestAnAccountByHandThatTheFileLost(t *testing.T) {
	s := newShop(t)
	s.byHand()
	a := s.granted(5)
	if _, err := s.v.EnterLogin(ctx, s.owner, a.Id, vaultgen.Values{"user": "stats", "password": "typed"}); err != nil {
		t.Fatal(err)
	}
	s.file(`DELETE FROM accesses WHERE id = ?`, a.Id)
	s.tick()
	s.tick()
	if s.says("Remove its account "+a.Account+" by hand") != 1 {
		t.Error("the owner does not read what is left to do")
	}
	list, _ := s.v.ListServices(ctx, s.owner)
	for _, one := range list {
		if one.OpenAccesses != 0 {
			t.Errorf("nobody can say any more that it is gone, and %s waits for that", one.Name)
		}
	}
}

// A locked vault cannot use any admin login. What is valid it goes on writing down.
func TestWhatIsTakenAwayWhileTheVaultIsLockedHolds(t *testing.T) {
	s := newShop(t)
	added := s.confirmed(s.v.AddCoadmin(ctx, s.owner, vaultgen.CoadminWrite{Name: "Night shift", Rights: everything()}))
	a, r := s.granted(5), s.ask(1)
	back := s.keep("keys") + s.keep("requests") + s.keep("accesses")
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
	s.script(`PRAGMA foreign_keys = 0; ` + back + `PRAGMA foreign_keys = 1`) // and it stops before it is opened again
	s.restarted()
	s.unlock()
	s.worksNot(*added.Key)("after a start")
	if _, err := s.v.CollectLogin(ctx, s.aipm, a.Id); err == nil {
		t.Error("the login is handed out")
	}
	_, err := s.v.Approve(ctx, s.owner, r.Id, approveAll)
	refused(t, "a request that was declined", err, 409, "")
	s.tick()
	if s.has(a.Account) {
		t.Error("the account is there")
	}
}
