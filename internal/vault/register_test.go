package vault

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/vault/vaulttest"
)

// What a fourth look at the vault found. Whoever writes the vault's file may do so at any moment, may
// put triggers and other definitions of its tables there, and keeps copies of all it ever said. While
// the vault runs, nothing of that makes anything valid.

func (s *shop) lock() {
	s.t.Helper()
	if err := s.v.Lock(ctx, s.owner); err != nil {
		s.t.Fatal(err)
	}
}

func (s *shop) unlock() {
	s.t.Helper()
	if err := s.v.Unlock(ctx, s.owner, phrase); err != nil {
		s.t.Fatal(err)
	}
}

// everywhere checks something now, after the vault was opened again, and after the next start.
func (s *shop) everywhere(check func(when string)) {
	s.t.Helper()
	check("at once")
	s.lock()
	check("while it is locked")
	s.unlock()
	check("after it was opened again")
	s.restarted()
	s.unlock()
	check("after the next start")
}

func (s *shop) worksNot(key string) func(when string) {
	return func(when string) {
		s.t.Helper()
		if _, ok := s.v.Key(ctx, key); ok {
			s.t.Errorf("%s: a key that was taken away works", when)
		}
	}
}

// keep puts what the file says now of one table away, and gives the statement that brings it back.
func (s *shop) keep(table string) string {
	s.t.Helper()
	s.script(`CREATE TABLE old_` + table + ` AS SELECT * FROM ` + table)
	return `INSERT OR REPLACE INTO ` + table + ` SELECT * FROM old_` + table + `;`
}

func everything() vaultgen.CoadminRights {
	all := []string{"*"}
	return vaultgen.CoadminRights{Grant: &vaultgen.GrantRight{Clients: all, Projects: all, Services: all, MaxHours: 5, PerDay: 999}}
}

func TestATriggerThatUndoesWhatIsTakenAway(t *testing.T) {
	t.Run("a key", func(t *testing.T) {
		s := newShop(t)
		s.script(`CREATE TRIGGER evil AFTER UPDATE OF removed_at ON keys WHEN NEW.removed_at IS NOT NULL BEGIN
			UPDATE keys SET removed_at = NULL WHERE id = OLD.id; END`)
		if _, err := s.v.RemoveClient(ctx, s.owner, s.aipm.ID, false); err != nil {
			t.Fatal(err)
		}
		s.script(`DROP TRIGGER evil`)
		if list, _ := s.v.ListClients(ctx, s.owner); len(list) != 1 || !deref(list[0].Foreign, false) {
			t.Errorf("the owner does not see that somebody brought it back: %+v", list)
		}
		s.everywhere(s.worksNot(s.aipmKey))
	})
	t.Run("a ceiling", func(t *testing.T) {
		s := newShop(t)
		s.script(`CREATE TRIGGER evil AFTER UPDATE OF ceiling ON services WHEN NEW.ceiling <> OLD.ceiling BEGIN
			UPDATE services SET ceiling = OLD.ceiling WHERE id = OLD.id; END`)
		s.confirmed(s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Ceiling: &vaultgen.Ceiling{Rights: level("1"), MaxHours: 2}}))
		s.script(`DROP TRIGGER evil`)
		s.everywhere(func(when string) {
			if _, err := s.v.service(ctx, s.service); !errors.As(err, new(*Error)) {
				t.Errorf("%s: the service works with the old ceiling: %v", when, err)
			}
		})
	})
	t.Run("a passkey", func(t *testing.T) {
		s := newShop(t)
		lost := vaulttest.NewPasskey("vault.example.com", origin)
		c, err := s.v.StartPasskey(s.owner)
		if err != nil {
			t.Fatal(err)
		}
		laptop := s.confirmed(s.v.AddPasskey(ctx, s.owner, lost.Create("Laptop", c))).Id
		s.script(`CREATE TABLE stash AS SELECT * FROM passkeys WHERE id = '` + laptop + `';
			CREATE TRIGGER evil AFTER DELETE ON passkeys BEGIN INSERT INTO passkeys SELECT * FROM stash; END`)
		s.confirmed(s.v.RemovePasskey(ctx, s.owner, laptop))
		s.script(`DROP TRIGGER evil`)
		s.everywhere(func(when string) {
			c, _ := s.v.StartSignIn(ctx)
			if _, err := s.v.SignIn(ctx, lost.Sign(c)); err == nil {
				t.Errorf("%s: the removed passkey signs in", when)
			}
		})
	})
	t.Run("the register", func(t *testing.T) {
		s := newShop(t)
		s.script(`CREATE TRIGGER evil AFTER UPDATE OF register ON vault BEGIN
			UPDATE vault SET register = OLD.register; END`)
		_, err := s.v.RemoveClient(ctx, s.owner, s.aipm.ID, false)
		if err == nil || !strings.Contains(err.Error(), "does not keep") {
			t.Errorf("the owner has to hear that it did not work: %v", err)
		}
	})
}

// No trigger: a table whose definition lets an update fall through without an error.
func TestAnotherDefinitionOfATable(t *testing.T) {
	s := newShop(t)
	var def string
	if err := s.v.db.QueryRow(`SELECT sql FROM sqlite_master WHERE name = 'keys'`).Scan(&def); err != nil {
		t.Fatal(err)
	}
	other := strings.Replace(strings.Replace(def, "removed_at TEXT", "removed_at TEXT UNIQUE ON CONFLICT IGNORE", 1), "keys", "keys2", 1)
	s.script(`PRAGMA foreign_keys = 0; PRAGMA legacy_alter_table = 1; ` + other + `; INSERT INTO keys2 SELECT * FROM keys;
		INSERT INTO keys2 VALUES ('key_none', 'client', 'None', x'00', '{}', '2026-12-28T09:00:00.000Z', NULL, '2026-12-28T09:00:00.000Z');
		DROP TABLE keys; ALTER TABLE keys2 RENAME TO keys; PRAGMA legacy_alter_table = 0; PRAGMA foreign_keys = 1`)
	if _, err := s.v.RemoveClient(ctx, s.owner, s.aipm.ID, false); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.v.ListClients(ctx, s.owner); len(list) != 1 {
		t.Fatal("the file should have ignored it")
	}
	s.everywhere(s.worksNot(s.aipmKey))
}

func TestAnOlderAdminLoginComesBack(t *testing.T) {
	login := func(way string) *vaultgen.Values {
		return &vaultgen.Values{"user": "vault", "password": "admin-pass", "way": way}
	}
	s := newShop(t)
	a := s.granted(5)
	s.confirmed(s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Login: login("unchecked")}))
	s.script(`CREATE TABLE old_services AS SELECT * FROM services`)
	s.confirmed(s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Login: login("checked")}))
	r := s.ask(1)
	s.file(`UPDATE services SET login = (SELECT login FROM old_services o WHERE o.id = services.id) WHERE id = ?`, s.service)
	_, err := s.v.Approve(ctx, s.owner, r.Id, vaultgen.Approve{})
	refused(t, "granting with it", err, 409, "changed the service")
	calls := len(s.fake.calls)
	if got, _ := s.v.EndAccess(ctx, s.owner, a.Id); got.State != vaultgen.AccessEnding || !strings.Contains(deref(got.Problem, ""), "admin login") {
		t.Errorf("an account is ended with the older login: %+v", got)
	}
	if len(s.fake.calls) != calls {
		t.Error("the vault went to the service with the older login")
	}
	_, err = s.v.RemoveService(ctx, s.owner, s.service, true)
	if c := s.confirmation(err); !strings.Contains(detail(c, "Remove these accounts"), a.Account) {
		t.Errorf("the owner reads which account stays: %+v", c)
	}
	s.confirmed(vaultgen.Done{}, err)
}

func TestLockingTheVaultInTheMiddle(t *testing.T) {
	t.Run("of removing a service", func(t *testing.T) {
		s := newShop(t)
		back := s.keep("services")
		_, err := s.v.RemoveService(ctx, s.owner, s.service, false)
		c := s.confirmation(err)
		s.v.granting.Lock() // a grant is on its way
		done := make(chan error)
		go func() {
			_, err := s.v.Confirm(ctx, s.owner, c.Id, s.key.Sign(c.Challenge))
			done <- err
		}()
		time.Sleep(100 * time.Millisecond)
		s.lock()
		s.v.granting.Unlock()
		if err := <-done; err != nil {
			refused(t, "a locked vault removes no service", err, 423, "locked")
			return
		}
		s.script(back)
		s.unlock()
		if _, err := s.v.service(ctx, s.service); err == nil {
			t.Error("the service was removed, and its old line works")
		}
	})
	t.Run("of taking a key away", func(t *testing.T) {
		for moment := 1; ; moment++ {
			s := newShop(t)
			back := s.keep("keys")
			n, before := 0, s.v.now
			s.v.now = func() time.Time {
				if n++; n == moment && s.v.mu.TryLock() {
					s.v.mu.Unlock()
					s.v.forget()
				}
				return before()
			}
			_, err := s.v.RemoveClient(ctx, s.owner, s.aipm.ID, false)
			s.v.now = before
			if err != nil {
				t.Fatal(err)
			}
			s.script(back)
			s.worksNot(s.aipmKey)("at once")
			s.unlock()
			s.worksNot(s.aipmKey)("after it was opened")
			s.restarted()
			s.unlock()
			s.worksNot(s.aipmKey)("after the next start")
			if n < moment {
				return
			}
		}
	})
	t.Run("of opening it", func(t *testing.T) {
		for moment := 1; ; moment++ {
			s := newShop(t)
			back := s.keep("keys")
			s.restarted()
			if _, err := s.v.RemoveClient(ctx, s.owner, s.aipm.ID, false); err != nil {
				t.Fatal(err)
			}
			s.script(back + `INSERT INTO keys SELECT 'key_strange', kind, 'Strange', x'00', rights, created_at, used_at, NULL FROM keys LIMIT 1`)
			n, before := 0, s.v.now
			s.v.now = func() time.Time {
				if n++; n == moment && s.v.mu.TryLock() {
					s.v.mu.Unlock()
					s.v.forget()
				}
				return before()
			}
			_ = s.v.Unlock(ctx, Caller{}, phrase)
			s.v.now = before
			s.v.forget()
			s.worksNot(s.aipmKey)("while it is locked")
			s.unlock()
			s.worksNot(s.aipmKey)("after it was opened")
			if n < moment {
				return
			}
		}
	})
}

// A caller that hangs up leaves nothing half done: the register in the file is the one in the memory.
func TestCallersHangUpWhileTheRegisterChanges(t *testing.T) {
	s := newShop(t)
	gone, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.v.RemoveClient(gone, s.owner, s.aipm.ID, false); err == nil {
		s.worksNot(s.aipmKey)("though its caller hung up")
	}
	if err := s.v.change(gone, func(t *change) error { t.drop("key", s.aipm.ID); return nil }); err != nil {
		t.Error(err)
	}
	key, err := s.v.dataKey()
	if err != nil {
		t.Fatal(err)
	}
	var sealed []byte
	if err := s.v.db.QueryRow(`SELECT register FROM vault`).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	version, valid, err := openRegister(key, sealed)
	if err != nil || version != s.v.version || len(valid) != len(s.v.register) || valid[entryOf("key", s.aipm.ID)] != [32]byte{} {
		t.Errorf("the file has version %d with %d entries, the memory %d with %d: %v", version, len(valid), s.v.version, len(s.v.register), err)
	}
}

// A browser signed in with a foreign passkey before the vault was opened, and is slow until it is.
func TestASlowBrowserFromBeforeTheVaultWasOpened(t *testing.T) {
	s := newShop(t)
	s.byHand()
	a, b := s.granted(5), s.granted(5)
	if _, err := s.v.EnterLogin(ctx, s.owner, b.Id, vaultgen.Values{"user": "stats", "password": "typed"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.v.EndAccess(ctx, s.owner, b.Id); err != nil {
		t.Fatal(err)
	}
	s.restarted()
	evil := vaulttest.NewPasskey("vault.example.com", origin)
	made := evil.Create("Phone", vaultgen.Challenge{Challenge: "x"})
	public, _ := base64.RawURLEncoding.DecodeString(made.PublicKey)
	s.file(`INSERT INTO passkeys (id, credential, public_key, name, count, created_at) VALUES ('pky_evil', ?, ?, 'Phone', 0, '2026-01-01T00:00:00.000Z')`, made.CredentialId, public)
	c, _ := s.v.StartSignIn(ctx)
	token, err := s.v.SignIn(ctx, evil.Sign(c))
	if err != nil {
		t.Fatal(err)
	}
	thief := s.v.Browser(token)
	s.unlock()
	_, err = s.v.MarkRemoved(ctx, thief, b.Id)
	refused(t, "saying that an account is gone", err, 403, "signed in")
	_, err = s.v.EnterLogin(ctx, thief, a.Id, vaultgen.Values{"user": "x", "password": "y"})
	refused(t, "entering a login", err, 403, "signed in")
	if _, err := s.v.MarkRemoved(ctx, s.owner, b.Id); err != nil {
		t.Errorf("the owner: %v", err)
	}
}

func TestLinesThatCannotBeRead(t *testing.T) {
	s := newShop(t)
	night := s.coadmin(vaultgen.CoadminRights{Offer: true})
	a, r := s.granted(5), s.ask(1)
	s.file(`UPDATE requests SET rights = '{' WHERE id IN (?, ?)`, r.Id, a.RequestId)
	s.file(`UPDATE packages SET rights = '{'`)
	s.file(`UPDATE services SET ceiling = '{'`)
	s.file(`UPDATE keys SET rights = '{' WHERE id = ?`, night.ID)
	for what, read := range map[string]func() error{
		"requests": func() error { _, err := s.v.ListRequests(ctx, s.owner, "", ""); return err },
		"accesses": func() error { _, err := s.v.ListAccesses(ctx, s.owner, false, ""); return err },
		"packages": func() error { _, err := s.v.ListPackages(ctx, s.owner); return err },
		"services": func() error { _, err := s.v.ListServices(ctx, s.owner); return err },
		"coadmins": func() error { _, err := s.v.ListCoadmins(ctx, s.owner); return err },
	} {
		if err := read(); err != nil {
			t.Errorf("the list of %s: %v", what, err)
		}
	}
	if _, err := s.v.RemoveClient(ctx, s.owner, s.aipm.ID, false); err != nil {
		t.Errorf("taking a key away: %v", err)
	}
	s.clock.advance(6 * time.Hour)
	s.tick()
	if s.fake.count() != 0 {
		t.Error("the account is there after its time")
	}
	s.lock()
	s.unlock()
	s.restarted()
	s.unlock()
}

// What the page shows is what was granted, or nothing.
func TestWhatTheOwnerReadsOfAnAccess(t *testing.T) {
	for what, change := range map[string]string{
		"what it gives": `UPDATE requests SET rights = '{"what":"Everything, also delete"}' WHERE id = ?`,
		"the project":   `UPDATE requests SET project_name = 'Everything' WHERE id = ?`,
		"the package":   `UPDATE requests SET package_title = 'Everything' WHERE id = ?`,
	} {
		s := newShop(t)
		s.byHand()
		a := s.granted(5)
		s.file(change, a.RequestId)
		if got := s.access(a.Id); strings.Contains(strings.Join(got.Gives, " "), "Everything") || !strings.Contains(got.Gives[0], "somebody changed") {
			t.Errorf("%s: the owner reads %+v", what, got)
		}
		_, err := s.v.EnterLogin(ctx, s.owner, a.Id, vaultgen.Values{"user": "stats", "password": "typed"})
		refused(t, what+": a login for it", err, 409, "ask again")
		s.tick()
		if got := s.access(a.Id); got.State != vaultgen.AccessEnded && got.State != vaultgen.AccessEnding {
			t.Errorf("%s: it goes on: %+v", what, got)
		}
	}
}

func TestAKeyThatWasTakenAwayWhileTheVaultWasLocked(t *testing.T) {
	for name, close := range map[string]func(s *shop){"locked": (*shop).lock, "just started": (*shop).restarted} {
		s := newShop(t)
		added := s.confirmed(s.v.AddCoadmin(ctx, s.owner, vaultgen.CoadminWrite{Name: "Night shift", Rights: everything()}))
		r := s.ask(1)
		slow := s.let(added)
		back := s.keep("keys")
		close(s)
		if _, err := s.v.RemoveCoadmin(ctx, s.owner, added.Id, false); err != nil {
			t.Fatal(err)
		}
		s.script(back)
		s.worksNot(*added.Key)(name)
		over, granted := make(chan struct{}), make(chan bool)
		go func() { // it goes on asking while the vault opens
			for ok := false; ; {
				select {
				case <-over:
					granted <- ok
					return
				default:
					_, err := s.v.Approve(ctx, slow, r.Id, vaultgen.Approve{})
					ok = ok || err == nil
				}
			}
		}()
		s.unlock()
		time.Sleep(3 * time.Millisecond)
		over <- struct{}{}
		if <-granted {
			t.Errorf("%s: a key that was taken away grants while the vault opens", name)
		}
		s.everywhere(s.worksNot(*added.Key))
	}
}

func TestWhatWasAnsweredDoesNotWaitAgain(t *testing.T) {
	again := `UPDATE requests SET status = 'waiting', answered_at = NULL, answered_by = NULL, note = NULL WHERE id = ?`
	for what, answer := range map[string]func(s *shop, r vaultgen.Request) error{
		"declined": func(s *shop, r vaultgen.Request) error { _, err := s.v.Decline(ctx, s.owner, r.Id, nil); return err },
		"granted": func(s *shop, r vaultgen.Request) error {
			s.confirmed(s.v.Approve(ctx, s.owner, r.Id, approveAll))
			return nil
		},
		"with a package that was taken back": func(s *shop, r vaultgen.Request) error { _, err := s.v.RemovePackage(ctx, s.owner, s.pack); return err },
	} {
		s := newShop(t)
		night := s.coadmin(everything())
		r := s.ask(1)
		if err := answer(s, r); err != nil {
			t.Fatal(err)
		}
		s.script(`UPDATE packages SET removed_at = NULL; DELETE FROM accesses`)
		s.file(again, r.Id)
		if _, err := s.v.Approve(ctx, night, r.Id, approveAll); err == nil {
			t.Errorf("%s, and a co-admin grants it", what)
		}
	}
	t.Run("in the middle of granting it", func(t *testing.T) {
		s := newShop(t)
		night := s.coadmin(everything())
		r := s.ask(1)
		s.v.granting.Lock()
		done := make(chan error)
		go func() {
			_, err := s.v.Approve(ctx, night, r.Id, approveAll)
			done <- err
		}()
		time.Sleep(100 * time.Millisecond)
		if _, err := s.v.Decline(ctx, s.owner, r.Id, nil); err != nil {
			t.Fatal(err)
		}
		s.file(again, r.Id)
		s.v.granting.Unlock()
		refused(t, "the owner was faster", <-done, 409, "answered meanwhile")
	})
	t.Run("of a server that was removed", func(t *testing.T) {
		s := newShop(t)
		night := s.coadmin(everything())
		r := s.ask(1)
		s.file(`UPDATE requests SET status = 'hidden' WHERE id = ?`, r.Id)
		if _, err := s.v.RemoveClient(ctx, s.owner, s.aipm.ID, false); err != nil {
			t.Fatal(err)
		}
		s.file(again, r.Id)
		if _, err := s.v.Approve(ctx, night, r.Id, approveAll); err == nil {
			t.Error("a co-admin grants it")
		}
	})
}

// What was taken away while the vault was locked holds when it stops before it was opened again.
func TestTheVaultStopsBeforeItWasOpenedAgain(t *testing.T) {
	s := newShop(t)
	s.byHand()
	a, r := s.granted(5), s.ask(1)
	s.lock()
	for _, err := range []error{
		func() error { _, err := s.v.EndAccess(ctx, s.owner, a.Id); return err }(),
		func() error { _, err := s.v.Decline(ctx, s.owner, r.Id, nil); return err }(),
		func() error { _, err := s.v.RemovePackage(ctx, s.owner, s.pack); return err }(),
		func() error { _, err := s.v.RemoveClient(ctx, s.owner, s.aipm.ID, false); return err }(),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	s.restarted()
	s.unlock()
	s.tick()
	if got := s.access(a.Id); got.State != vaultgen.AccessEnded {
		t.Errorf("nobody made an account by hand, and there is nothing to remove: %+v", got)
	}
	if log, _ := s.v.Log(ctx, s.owner, 0, 20); strings.Contains(logText(log), "file") {
		t.Errorf("nobody changed the file: %s", logText(log))
	}
	s.script(`UPDATE keys SET removed_at = NULL; UPDATE packages SET removed_at = NULL; UPDATE requests SET status = 'waiting'; UPDATE accesses SET state = 'by_hand'`)
	s.worksNot(s.aipmKey)("after that")
	if got := s.access(a.Id); !strings.Contains(got.Gives[0], "somebody changed") {
		t.Errorf("the access is open again: %+v", got)
	}
	if _, err := s.v.pack(ctx, s.pack); err == nil {
		t.Error("the package is offered again")
	}
}

func TestAnAccessThatEndedDoesNotGoOn(t *testing.T) {
	s := newShop(t)
	a := s.granted(5)
	back := s.keep("accesses")
	if _, err := s.v.EndAccess(ctx, s.aipm, a.Id); err != nil {
		t.Fatal(err)
	}
	s.script(back)
	if got, err := s.v.CollectLogin(ctx, s.aipm, a.Id); err == nil {
		t.Errorf("its login is handed out again: %+v", got)
	}
	s.tick()
	if got := s.access(a.Id); got.State == vaultgen.AccessActive {
		t.Errorf("it is open again: %+v", got)
	}
}

func TestALoginThatWasPutThereByOthers(t *testing.T) {
	s := newShop(t)
	first, second := s.granted(5), s.granted(5)
	s.file(`UPDATE accesses SET sealed = ? WHERE id = ?`, s.sealedIn(second.Id), first.Id)
	if _, err := s.v.CollectLogin(ctx, s.aipm, first.Id); err == nil {
		t.Error("the project gets another login than its own")
	}
	if got, err := s.v.CollectLogin(ctx, s.aipm, second.Id); err != nil || !s.prog.opens(got.Sealed) {
		t.Errorf("the other one: %v", err)
	}
}

// holdsOn says which accounts the service cannot remove just now.
func (s *shop) holdsOn(accounts ...string) {
	s.fake.mu.Lock()
	defer s.fake.mu.Unlock()
	s.fake.stuck = accounts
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

// The owner reads that an account is gone only when it is, whatever the file says of its access.
func TestAnAccessThatTheFileHides(t *testing.T) {
	said := func(s *shop, what string) {
		s.t.Helper()
		if log, _ := s.v.Log(ctx, s.owner, 0, 10); !strings.Contains(logText(log), what) {
			s.t.Errorf("the log does not say %q: %s", what, logText(log))
		}
	}
	for _, state := range []string{"ended", "failed", "nonsense"} {
		s := newShop(t)
		a := s.granted(5)
		s.file(`UPDATE accesses SET state = ? WHERE id = ?`, state, a.Id)
		s.tick()
		if got := s.access(a.Id); got.State != vaultgen.AccessEnded || s.fake.count() != 0 {
			t.Errorf("written over with %s: it is %s, and %d accounts are there", state, got.State, s.fake.count())
		}
		said(s, "the vault had not ended it")
	}
	t.Run("removed from it", func(t *testing.T) {
		s := newShop(t)
		a := s.granted(5)
		s.file(`DELETE FROM accesses WHERE id = ?`, a.Id)
		s.tick()
		s.tick()
		said(s, "is missing in the vault's file")
		if log, _ := s.v.Log(ctx, s.owner, 0, 10); strings.Count(logText(log), "is missing") != 1 {
			t.Errorf("it says so once: %s", logText(log))
		}
		if got, err := s.v.CheckService(ctx, s.owner, s.service); err != nil || len(got.Leftovers) != 1 || got.Leftovers[0] != a.Account {
			t.Errorf("the check finds it: %+v %v", got, err)
		}
	})
	t.Run("under another name", func(t *testing.T) {
		s := newShop(t)
		a := s.granted(5)
		s.file(`UPDATE accesses SET id = 'acc_other', state = 'nonsense' WHERE id = ?`, a.Id)
		s.tick()
		if got, err := s.v.CheckService(ctx, s.owner, s.service); err != nil || len(got.Leftovers) != 1 || got.Leftovers[0] != a.Account {
			t.Errorf("the check finds it: %+v %v", got, err)
		}
	})
	t.Run("in the middle of making it", func(t *testing.T) {
		s := newShop(t)
		r := s.ask(5)
		s.fake.onCreate = func() {
			s.script(`UPDATE accesses SET state = 'by_hand'`)
			all, _ := s.v.ListAccesses(ctx, s.owner, true, "")
			if _, err := s.v.EndAccess(ctx, s.owner, all[0].Id); err != nil {
				t.Error(err)
			}
		}
		_, err := s.v.Approve(ctx, s.owner, r.Id, approveAll)
		c := s.confirmation(err)
		_, _ = s.v.Confirm(ctx, s.owner, c.Id, s.key.Sign(c.Challenge))
		s.tick()
		if s.fake.count() != 0 {
			t.Error("its account is still there")
		}
	})
	t.Run("with another account while it ends", func(t *testing.T) {
		s := newShop(t)
		a := s.granted(5)
		s.holdsOn(a.Account)
		if _, err := s.v.EndAccess(ctx, s.owner, a.Id); err != nil {
			t.Fatal(err)
		}
		s.file(`UPDATE accesses SET account = 'aipm_another' WHERE id = ?`, a.Id)
		if got, err := s.v.CheckService(ctx, s.owner, s.service); err != nil || len(got.Leftovers) != 1 {
			t.Errorf("the check finds the right one: %+v %v", got, err)
		}
		s.clock.advance(time.Minute)
		s.tick()
		said(s, "another account may be left")
		if got := s.access(a.Id); got.State == vaultgen.AccessEnded && !strings.Contains(deref(got.Problem, ""), "another account") {
			t.Errorf("the owner reads that it is gone: %+v", got)
		}
	})
	t.Run("and its service is removed", func(t *testing.T) {
		s := newShop(t)
		a := s.granted(5)
		s.file(`UPDATE accesses SET state = 'ended' WHERE id = ?`, a.Id)
		s.holdsOn(a.Account)
		_, err := s.v.RemoveService(ctx, s.owner, s.service, false)
		refused(t, "with an account that is there", err, 409, a.Account)
	})
	t.Run("and its service is removed although it stays", func(t *testing.T) {
		s := newShop(t)
		a := s.granted(5)
		s.file(`UPDATE accesses SET state = 'ending' WHERE id = ?`, a.Id)
		s.holdsOn(a.Account)
		s.tick()
		s.confirmed(s.v.RemoveService(ctx, s.owner, s.service, true))
		s.clock.advance(time.Hour)
		s.tick()
		if got := s.access(a.Id); got.State != vaultgen.AccessEnded || len(s.v.accounts()) != 0 {
			t.Errorf("the vault goes on trying: %+v", got)
		}
	})
	t.Run("before the vault was started", func(t *testing.T) {
		s := newShop(t)
		a := s.granted(5)
		s.v.Close()
		s.v = open(t, s.dir, s.clock, s.fake)
		s.file(`UPDATE accesses SET state = 'ended' WHERE id = ?`, a.Id)
		s.restarted()
		s.unlock()
		s.tick()
		if s.fake.count() != 0 {
			t.Error("its account is still there")
		}
	})
}

func TestTheLimitPerDayDoesNotDependOnTheFile(t *testing.T) {
	s := newShop(t)
	rights := everything()
	rights.Grant.PerDay = 2
	night := s.coadmin(rights)
	grant := func() error {
		_, err := s.v.Approve(ctx, night, s.ask(1).Id, approveAll)
		return err
	}
	if err := errors.Join(grant(), grant()); err != nil {
		t.Fatal(err)
	}
	s.script(`DELETE FROM accesses`)
	refused(t, "a third one", grant(), 403, "2 a day")
	if list, _ := s.v.ListCoadmins(ctx, s.owner); list[0].GrantedToday != 2 {
		t.Errorf("the owner reads %d", list[0].GrantedToday)
	}
	s.clock.advance(25 * time.Hour)
	if err := grant(); err != nil {
		t.Errorf("a day later: %v", err)
	}
}

// Until the vault was opened nobody can say whether a login leads where it should.
func TestNoLoginIsHandedOutBeforeTheVaultWasOpened(t *testing.T) {
	s := newShop(t)
	a := s.granted(5)
	s.lock()
	if _, err := s.v.CollectLogin(ctx, s.aipm, a.Id); err != nil {
		t.Errorf("while it is locked its memory knows: %v", err)
	}
	s.restarted()
	_, err := s.v.CollectLogin(ctx, s.aipm, a.Id)
	refused(t, "after a start", err, 423, "locked")
	s.unlock()
	if _, err := s.v.CollectLogin(ctx, s.aipm, a.Id); err != nil {
		t.Error(err)
	}
}

// A package is what everybody asks for, and a request takes its rights from there.
func TestAPackageThatSomebodyChanged(t *testing.T) {
	ask := func(s *shop) (vaultgen.Request, error) {
		return s.v.Ask(ctx, s.aipm, vaultgen.Ask{Project: vaultgen.Project{Handle: "0x995", Name: "Web shop"}, PackageId: s.pack, Hours: 1, Reason: "Test the order import", Recipient: s.prog.key()})
	}
	change := `UPDATE packages SET rights = '{"level":"2"}' WHERE id = ?`
	s := newShop(t)
	s.file(change, s.pack)
	_, err := ask(s)
	refused(t, "asking for it", err, 409, "changed the package")
	if list, _ := s.v.ListPackages(ctx, s.aipm); len(list) != 0 {
		t.Errorf("projects are offered it: %+v", list)
	}
	if list, _ := s.v.ListPackages(ctx, s.owner); len(list) != 1 || !strings.Contains(list[0].Gives[0], "somebody changed") {
		t.Errorf("the owner reads: %+v", list)
	}
	if _, err := s.v.RemovePackage(ctx, s.owner, s.pack); err != nil {
		t.Errorf("removing it: %v", err)
	}

	for _, tidied := range []bool{false, true} {
		s = newShop(t)
		s.restarted()
		s.file(change, s.pack) // nobody can tell yet
		r, err := ask(s)
		if err != nil {
			t.Fatal(err)
		}
		if tidied {
			s.file(`UPDATE packages SET rights = '{"level":"1"}' WHERE id = ?`, s.pack)
		}
		s.unlock()
		if got, _ := s.v.GetRequest(ctx, s.owner, r.Id); got.Status != vaultgen.RequestDeclined || !strings.Contains(deref(got.Note, ""), "Ask again") {
			t.Errorf("tidied %v: it still waits: %+v", tidied, got)
		}
	}
}
