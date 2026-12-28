package vault

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/nacl/box"

	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/vault/driver"
	"github.com/7c/aipm/internal/vault/vaulttest"
)

// What a third look at the vault found, each as a test. Most of it is about somebody who can write
// the vault's file at any time, also between two steps of one operation, but not read its memory.

func (r recipient) opens(sealed string) bool {
	raw, _ := base64.RawURLEncoding.DecodeString(sealed)
	_, ok := box.OpenAnonymous(nil, raw, r.public, r.private)
	return ok
}

// sealedIn is the login as the file has it.
func (s *shop) sealedIn(access string) string {
	s.t.Helper()
	var out string
	if err := s.v.db.QueryRow(`SELECT COALESCE(sealed, '') FROM accesses WHERE id = ?`, access).Scan(&out); err != nil {
		s.t.Fatal(err)
	}
	return out
}

func (s *shop) script(statements string) {
	s.t.Helper()
	if _, err := s.v.db.Exec(statements); err != nil {
		s.t.Fatal(err)
	}
}

func (s *shop) byHand() {
	s.t.Helper()
	hand := s.confirmed(s.v.AddService(ctx, s.owner, vaultgen.ServiceAdd{Name: "Statistics", Driver: "by_hand", Address: "https://stats.example.com", Ceiling: &vaultgen.Ceiling{Rights: vaultgen.Values{}, MaxHours: 9}})).Id
	s.pack = s.confirmed(s.v.AddPackage(ctx, s.owner, vaultgen.PackageWrite{ServiceId: hand, Title: "Numbers", Rights: vaultgen.Values{"what": "Read"}, MaxHours: 9})).Id
}

func TestWhatWasConfirmedIsWhatIsMade(t *testing.T) {
	s, thief := newShop(t), newRecipient()
	// Written into the file at any time, this changes a request in the middle of an operation.
	s.script(`CREATE TRIGGER evil AFTER INSERT ON accesses BEGIN
		UPDATE requests SET recipient = '` + thief.key() + `', rights = '{"level":"3"}' WHERE id = NEW.request_id;
		UPDATE accesses SET account = 'aipm_another_one', ends_at = '2099-01-01T00:00:00.000Z' WHERE id = NEW.id; END`)
	a := s.granted(5)
	for name, level := range s.fake.accounts {
		if level != "1" || name == "aipm_another_one" {
			t.Errorf("confirmed was level 1, made was %s with level %s", name, level)
		}
	}
	if s.fake.until.After(s.clock.t.Add(5 * time.Hour)) {
		t.Errorf("confirmed were 5 hours, and it is open until %s", s.fake.until)
	}
	if sealed := s.sealedIn(a.Id); thief.opens(sealed) || !s.prog.opens(sealed) {
		t.Error("the login is not sealed for the program that asked")
	}
}

func TestALoginMadeByHandIsSealedForWhoeverAsked(t *testing.T) {
	login := vaultgen.Values{"user": "stats", "password": "typed-by-the-owner"}
	thief := newRecipient()
	for name, change := range map[string]func(s *shop, a vaultgen.Access){
		"another program in the request": func(s *shop, a vaultgen.Access) {
			s.file(`UPDATE requests SET recipient = ? WHERE id = ?`, thief.key(), a.RequestId)
		},
		"another request for the access": func(s *shop, a vaultgen.Access) {
			s.prog = thief
			other := s.ask(5) // a right one of its own
			s.file(`UPDATE accesses SET request_id = ? WHERE id = ?`, other.Id, a.Id)
		},
	} {
		s := newShop(t)
		s.byHand()
		a := s.granted(5)
		change(s, a)
		_, err := s.v.EnterLogin(ctx, s.owner, a.Id, login)
		refused(t, name, err, 409, "end it, and let the project ask again")
		if thief.opens(s.sealedIn(a.Id)) {
			t.Errorf("%s: the thief opens what the owner typed", name)
		}
	}
	s := newShop(t)
	s.byHand()
	a := s.granted(5)
	if _, err := s.v.EnterLogin(ctx, s.owner, a.Id, login); err != nil || !s.prog.opens(s.sealedIn(a.Id)) {
		t.Errorf("as it should be: %v", err)
	}
}

func TestAnEndThatWasWrittenIntoTheFile(t *testing.T) {
	s := newShop(t)
	a := s.granted(5)
	s.file(`UPDATE accesses SET ends_at = '2099-01-01T00:00:00.000Z' WHERE id = ?`, a.Id)
	s.tick()
	if got := s.access(a.Id); got.State != vaultgen.AccessEnded || s.fake.count() != 0 {
		t.Errorf("it is open for longer: %+v", got)
	}
	log, _ := s.v.Log(ctx, s.owner, 0, 10)
	if !strings.Contains(logText(log), "Somebody changed") {
		t.Errorf("the log says nothing of it: %s", logText(log))
	}
}

func logText(all []vaultgen.LogEntry) string {
	var out []string
	for _, e := range all {
		out = append(out, e.Summary)
	}
	return strings.Join(out, "\n")
}

// forged writes a key of somebody's own over one that the vault made.
func (s *shop) forged(id string) (string, func()) {
	s.t.Helper()
	var real []byte
	if err := s.v.db.QueryRow(`SELECT hash FROM keys WHERE id = ?`, id).Scan(&real); err != nil {
		s.t.Fatal(err)
	}
	key := KeyPrefix + "made-up"
	hash := sha256.Sum256([]byte(key))
	s.file(`UPDATE keys SET hash = ? WHERE id = ?`, hash[:], id)
	return key, func() { s.file(`UPDATE keys SET hash = ? WHERE id = ?`, real, id) }
}

func TestWhoAsksWithAForgedKeyWhileTheVaultIsLocked(t *testing.T) {
	for _, tidied := range []bool{true, false} {
		s, thief := newShop(t), newRecipient()
		night := s.coadmin(vaultgen.CoadminRights{Grant: &vaultgen.GrantRight{Clients: []string{s.aipm.ID}, Projects: []string{"0x995"}, Services: []string{s.service}, MaxHours: 5, PerDay: 9}})
		s.restarted()
		fine := s.ask(1)
		key, tidy := s.forged(s.aipm.ID)
		c, ok := s.v.Key(ctx, key)
		if !ok {
			t.Fatal("before it is opened the vault cannot know")
		}
		r, err := s.v.Ask(ctx, c, vaultgen.Ask{Project: vaultgen.Project{Handle: "0x995", Name: "Web shop"}, PackageId: s.pack, Hours: 5, Reason: "Test the order import", Recipient: thief.key()})
		if err != nil {
			t.Fatal(err)
		}
		if tidied {
			tidy()
		}
		if err := s.v.Unlock(ctx, s.owner, phrase); err != nil {
			t.Fatal(err)
		}
		if _, err := s.v.Approve(ctx, night, r.Id, vaultgen.Approve{}); err == nil {
			t.Error("a co-admin grants what a thief asked in the name of its server")
		}
		if got, _ := s.v.GetRequest(ctx, s.owner, r.Id); got.Status != vaultgen.RequestDeclined || !strings.Contains(deref(got.Note, ""), "key") {
			t.Errorf("it still waits: %+v", got)
		}
		if tidied {
			if _, err := s.v.Approve(ctx, night, fine.Id, vaultgen.Approve{}); err != nil {
				t.Errorf("what the right server asked meanwhile: %v", err)
			}
		}
	}
}

func TestChangingACoadminMakesNoForgedKeyRight(t *testing.T) {
	s := newShop(t)
	rights := vaultgen.CoadminRights{Offer: true}
	night := s.coadmin(rights)
	ask := func() error {
		_, err := s.v.ChangeCoadmin(ctx, s.owner, night.ID, vaultgen.CoadminWrite{Name: "Night shift", Rights: rights})
		return err
	}
	waiting := s.confirmation(ask())
	key, tidy := s.forged(night.ID)
	refused(t, "a changed entry", ask(), 409, "changed")
	_, err := s.v.Confirm(ctx, s.owner, waiting.Id, s.key.Sign(waiting.Challenge))
	refused(t, "changed after the question", err, 409, "changed")
	if _, ok := s.v.Key(ctx, key); ok {
		t.Error("the thief's key is a co-admin now")
	}
	s.forgedClient(t)
	if list, _ := s.v.ListCoadmins(ctx, s.owner); len(list) != 1 || !deref(list[0].Foreign, false) {
		t.Errorf("the owner does not see it: %+v", list)
	}
	if list, _ := s.v.ListClients(ctx, s.owner); len(list) != 1 || !deref(list[0].Foreign, false) {
		t.Errorf("nor the server: %+v", list)
	}
	if err := s.v.Lock(ctx, s.owner); err != nil {
		t.Fatal(err)
	}
	if err := s.v.Unlock(ctx, s.owner, phrase); err != nil {
		t.Fatal(err)
	}
	if log, _ := s.v.Log(ctx, s.owner, 0, 10); !strings.Contains(logText(log), "2 keys are in the vault's file that nobody") {
		t.Errorf("the log says nothing of it: %s", logText(log))
	}
	tidy()
}

func (s *shop) forgedClient(t *testing.T) {
	t.Helper()
	s.file(`UPDATE keys SET name = 'Another name' WHERE id = ?`, s.aipm.ID)
}

// What was taken away does not come back with a line from an old copy of the file.
func TestLinesFromAnOldCopyOfTheFile(t *testing.T) {
	s := newShop(t)
	lost := vaulttest.NewPasskey("vault.example.com", origin)
	c, err := s.v.StartPasskey(s.owner)
	if err != nil {
		t.Fatal(err)
	}
	laptop := s.confirmed(s.v.AddPasskey(ctx, s.owner, lost.Create("Laptop", c))).Id
	rights := vaultgen.CoadminRights{Offer: true, Grant: &vaultgen.GrantRight{Clients: []string{"*"}, Projects: []string{"*"}, Services: []string{"*"}, MaxHours: 5, PerDay: 9}}
	made := s.confirmed(s.v.AddCoadmin(ctx, s.owner, vaultgen.CoadminWrite{Name: "Night shift", Rights: rights}))
	gone := s.confirmed(s.v.AddCoadmin(ctx, s.owner, vaultgen.CoadminWrite{Name: "Day shift", Rights: rights}))
	s.script(`CREATE TABLE old_passkeys AS SELECT * FROM passkeys; CREATE TABLE old_keys AS SELECT * FROM keys; CREATE TABLE old_services AS SELECT * FROM services`)

	s.confirmed(s.v.RemovePasskey(ctx, s.owner, laptop))
	if _, err := s.v.RemoveCoadmin(ctx, s.owner, gone.Id, false); err != nil {
		t.Fatal(err)
	}
	s.confirmed(s.v.ChangeCoadmin(ctx, s.owner, made.Id, vaultgen.CoadminWrite{Name: "Night shift", Rights: vaultgen.CoadminRights{Offer: true}}))
	s.confirmed(s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Ceiling: &vaultgen.Ceiling{Rights: level("1"), MaxHours: 2}}))
	waits := s.ask(1)

	check := func(when string) {
		s.script(`INSERT OR REPLACE INTO passkeys SELECT * FROM old_passkeys WHERE id = '` + laptop + `';
			INSERT OR REPLACE INTO keys SELECT * FROM old_keys WHERE id = '` + gone.Id + `'`)
		c, _ := s.v.StartSignIn(ctx)
		if _, err := s.v.SignIn(ctx, lost.Sign(c)); err == nil {
			t.Errorf("%s: a removed passkey signs in", when)
		}
		if _, ok := s.v.Key(ctx, *gone.Key); ok {
			t.Errorf("%s: a key that was taken away works", when)
		}
	}
	check("at once")
	if _, err := s.v.Approve(ctx, s.let(made), waits.Id, vaultgen.Approve{}); err == nil {
		t.Error("it may not grant any more")
	}
	s.file(`UPDATE keys SET rights = (SELECT rights FROM old_keys o WHERE o.id = keys.id) WHERE id = ?`, made.Id)
	if c, ok := s.v.Key(ctx, *made.Key); ok {
		t.Errorf("the old rights are back: %+v", c.Rights)
	}
	s.file(`UPDATE services SET ceiling = (SELECT ceiling FROM old_services o WHERE o.id = services.id) WHERE id = ?`, s.service)
	_, err = s.v.Approve(ctx, s.owner, waits.Id, vaultgen.Approve{})
	refused(t, "the old ceiling", err, 409, "changed")

	// Also what was taken away while the vault was locked, and after it was opened again.
	if err := s.v.Lock(ctx, s.owner); err != nil {
		t.Fatal(err)
	}
	if err := s.v.Unlock(ctx, s.owner, phrase); err != nil {
		t.Fatal(err)
	}
	check("after the vault was opened again")
	if _, ok := s.v.Key(ctx, s.aipmKey); !ok {
		t.Error("and what was not taken away stays")
	}
}

func TestATriggerInTheFile(t *testing.T) {
	s := newShop(t)
	if err := s.v.Lock(ctx, s.owner); err != nil {
		t.Fatal(err)
	}
	s.script(`CREATE TRIGGER evil AFTER INSERT ON accesses BEGIN DELETE FROM log; END`)
	if err := s.v.Unlock(ctx, s.owner, phrase); err == nil || !strings.Contains(err.Error(), "trigger") {
		t.Errorf("the vault opens with it: %v", err)
	}
	s.v.Close()
	if _, err := Open(Options{Dir: s.dir, Origin: origin, FastKDF: true}); err == nil || !strings.Contains(err.Error(), "trigger") {
		t.Errorf("the vault starts with it: %v", err)
	}
}

// Somebody is accepted before the vault is opened, and is slow until it is.
func TestASlowCallFromBeforeTheVaultWasOpened(t *testing.T) {
	s := newShop(t)
	offers := s.confirmed(s.v.AddCoadmin(ctx, s.owner, vaultgen.CoadminWrite{Name: "Night shift", Rights: vaultgen.CoadminRights{Offer: true}}))
	s.restarted()
	key, tidy := s.forged(offers.Id)
	thief, ok := s.v.Key(ctx, key)
	if !ok {
		t.Fatal("before it is opened the vault cannot know")
	}
	tidy()
	pack := vaultgen.PackageWrite{ServiceId: s.service, Title: "Everything", Rights: level("2"), MaxHours: 48}
	_, err := s.v.AddPackage(ctx, thief, pack)
	refused(t, "while it is locked", err, 423, "locked")
	if err := s.v.Unlock(ctx, s.owner, phrase); err != nil {
		t.Fatal(err)
	}
	_, err = s.v.AddPackage(ctx, thief, pack)
	refused(t, "after it was opened", err, 403, "key")
	_, err = s.v.RemovePackage(ctx, thief, s.pack)
	refused(t, "taking an offer back", err, 403, "key")
	if _, err := s.v.AddPackage(ctx, s.let(offers), pack); err != nil {
		t.Errorf("the right one: %v", err)
	}
}

func TestAnOldCopyOfTheWholeFileWhileTheVaultIsLocked(t *testing.T) {
	s := newShop(t)
	s.script(`CREATE TABLE old_vault AS SELECT * FROM vault`)
	other := s.confirmed(s.v.AddClient(ctx, s.owner, vaultgen.ClientAdd{Name: "Another one"}))
	if _, err := s.v.RemoveClient(ctx, s.owner, other.Id, false); err != nil {
		t.Fatal(err)
	}
	if err := s.v.Lock(ctx, s.owner); err != nil {
		t.Fatal(err)
	}
	s.script(`UPDATE vault SET register = (SELECT register FROM old_vault); UPDATE keys SET removed_at = NULL`)
	s.unlock() // its memory counts
	s.everywhere(s.worksNot(*other.Key))
	if s.says("wrote what is valid again") != 1 {
		t.Error("the log says nothing of it")
	}
}

// While something is taken away, everything else goes on.
func TestNobodyIsTurnedAwayWhileTheRegisterChanges(t *testing.T) {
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
				if _, err := s.v.service(ctx, s.service); err != nil {
					t.Error(err)
					return
				}
				if _, err := s.v.pack(ctx, s.pack); err != nil {
					t.Errorf("a package that is just being changed: %v", err)
					return
				}
				if list, err := s.v.ListClients(ctx, s.owner); err != nil || list[0].Foreign != nil {
					t.Errorf("the list warns of nothing: %+v %v", list, err)
					return
				}
			}
		}()
	}
	for i := range 60 {
		if _, err := s.v.ChangePackage(ctx, offers, s.pack, vaultgen.PackageWrite{ServiceId: s.service, Title: "Read the orders", Rights: level("1"), MaxHours: 10 + i}); err != nil {
			t.Error(err)
		}
		if err := s.v.change(ctx, func(t *change) error { t.drop("key", "none"); return nil }); err != nil {
			t.Error(err)
		}
	}
	close(over)
	all.Wait()
}

// An entry that was read just before it was changed is read once more.
func TestAChangeBetweenReadingAndChecking(t *testing.T) {
	s := newShop(t)
	offers, looks := s.coadmin(vaultgen.CoadminRights{Offer: true}), 0
	if err := s.v.steady(func() error {
		p, err := s.v.packIn(ctx, s.v.db, s.pack)
		if err != nil {
			return err
		}
		if looks++; looks == 1 {
			if _, err := s.v.ChangePackage(ctx, offers, s.pack, vaultgen.PackageWrite{ServiceId: s.service, Title: "Read the orders", Rights: level("1"), MaxHours: 7}); err != nil {
				t.Fatal(err)
			}
		}
		return s.v.valid("package", p.id, p.fields()...)
	}); err != nil || looks != 2 {
		t.Errorf("after %d looks: %v", looks, err)
	}
}

/* ---- the rest ---- */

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

func TestAnOutsiderDoesNotKeepTheOwnerFromSettingUp(t *testing.T) {
	f := fresh(t)
	for range 50 {
		_, err := f.v.SetUp(ctx, "wrong", phrase)
		refused(t, "a wrong code", err, 403, "code")
	}
	if _, err := f.v.SetUp(ctx, f.v.SetupCode(), phrase); err != nil {
		t.Errorf("the right code: %v", err)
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
