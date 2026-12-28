package vault

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/vault/driver"
	"github.com/7c/aipm/internal/vault/vaulttest"
)

// Each protection of the vault was switched off by itself, to see whether a test minds. These are the
// tests of those that none did mind.

/* ---- passkeys and confirmations ---- */

// signsIn signs a browser in with a passkey.
func (f *fixture) signsIn(k *vaulttest.Passkey) (token string) {
	f.t.Helper()
	c, err := f.v.StartSignIn(ctx)
	if err == nil {
		token, err = f.v.SignIn(ctx, k.Sign(c))
	}
	if err != nil {
		f.t.Fatal(err)
	}
	return token
}

func TestWhatANewPasskeyHasToShow(t *testing.T) {
	f := setUp(t)
	laptop := vaulttest.NewPasskey("vault.example.com", origin)
	p384, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	weak, _ := x509.MarshalPKIXPublicKey(&p384.PublicKey)
	browser := f.v.Browser(f.signsIn(f.key))
	for what, c := range map[string]struct {
		change func(in *vaultgen.PasskeyAdd)
		wait   time.Duration
		status int
	}{
		"a key of a kind that the vault does not know": {func(in *vaultgen.PasskeyAdd) { in.PublicKey = vaulttest.B64(weak) }, 0, 400},
		"another id than the device made":              {func(in *vaultgen.PasskeyAdd) { in.CredentialId = vaulttest.B64([]byte("0123456789abcdef")) }, 0, 403},
		"a challenge of another browser": {func(in *vaultgen.PasskeyAdd) {
			c, _ := f.v.StartPasskey(browser)
			*in = laptop.Create("Laptop", c)
		}, 0, 403},
		"an old challenge": {func(*vaultgen.PasskeyAdd) {}, challengeStays + time.Second, 403},
	} {
		chl, err := f.v.StartPasskey(f.owner)
		if err != nil {
			t.Fatal(err)
		}
		in := laptop.Create("Laptop", chl)
		c.change(&in)
		f.clock.advance(c.wait)
		_, err = f.v.AddPasskey(ctx, f.owner, in)
		refused(t, what, err, c.status, "")
	}
	// The browser in which the vault was set up needs no passkey for the first one, and for the next
	// one like everybody.
	first := f.owner
	first.passkey = ""
	chl, _ := f.v.StartPasskey(first)
	_, err := f.v.AddPasskey(ctx, first, laptop.Create("Laptop", chl))
	f.confirmation(err)
}

func TestTwoFirstPasskeysAtOnce(t *testing.T) {
	f := fresh(t)
	token, err := f.v.SetUp(ctx, f.v.SetupCode(), phrase)
	if err != nil {
		t.Fatal(err)
	}
	f.owner = f.v.Browser(token)
	f.v.changing.Lock() // so that both find none
	done := make(chan error)
	for range 2 {
		c, _ := f.v.StartPasskey(f.owner)
		go func() {
			_, err := f.v.AddPasskey(ctx, f.owner, vaulttest.NewPasskey("vault.example.com", origin).Create("Phone", c))
			done <- err
		}()
	}
	time.Sleep(100 * time.Millisecond)
	f.v.changing.Unlock()
	a, b := <-done, <-done
	if a == nil {
		a, b = b, a
	}
	refused(t, "the second of them", a, 409, "meanwhile")
	if b != nil || len(f.v.doors()) != 1 {
		t.Errorf("the first: %v", b)
	}
}

func TestThePasskeyThatAnsweredLastSignsABrowserOut(t *testing.T) {
	s := newShop(t)
	lost := vaulttest.NewPasskey("vault.example.com", origin)
	c, _ := s.v.StartPasskey(s.owner)
	id := s.confirmed(s.v.AddPasskey(ctx, s.owner, lost.Create("Laptop", c))).Id
	token := s.signsIn(s.key)
	_, err := s.v.AddClient(ctx, s.v.Browser(token), vaultgen.ClientAdd{Name: "Another one"})
	ask := s.confirmation(err)
	if _, err := s.v.Confirm(ctx, s.v.Browser(token), ask.Id, lost.Sign(ask.Challenge)); err != nil {
		t.Fatal(err)
	}
	s.confirmed(s.v.RemovePasskey(ctx, s.owner, id))
	if s.v.Browser(token).owner() {
		t.Error("whoever has the lost device sits at this browser, and is still signed in")
	}
}

func TestTheLastPasskeyIsNotRemovedByTwoAtOnce(t *testing.T) {
	s := newShop(t)
	laptop := vaulttest.NewPasskey("vault.example.com", origin)
	c, _ := s.v.StartPasskey(s.owner)
	second := s.confirmed(s.v.AddPasskey(ctx, s.owner, laptop.Create("Laptop", c))).Id
	keys, _ := s.v.ListPasskeys(ctx, s.owner)
	_, err := s.v.RemovePasskey(ctx, s.owner, keys[0].Id)
	waits := s.confirmation(err)
	s.confirmed(s.v.RemovePasskey(ctx, s.owner, second))
	_, err = s.v.Confirm(ctx, s.owner, waits.Id, s.key.Sign(waits.Challenge))
	refused(t, "the other one, which is the last by now", err, 409, "last passkey")
}

func TestAConfirmationWaitsNotForLong(t *testing.T) {
	s := newShop(t)
	asks := func() vaultgen.Confirmation {
		_, err := s.v.AddClient(ctx, s.owner, vaultgen.ClientAdd{Name: "Another one"})
		return s.confirmation(err)
	}
	old := asks()
	s.clock.advance(challengeStays + time.Second)
	_, err := s.v.Confirm(ctx, s.owner, old.Id, s.key.Sign(old.Challenge))
	refused(t, "an old one", err, 403, "start again")

	was := asks()
	s.lock()
	_, err = s.v.AddClient(ctx, s.owner, vaultgen.ClientAdd{Name: "Another one"})
	refused(t, "something new while the vault is locked", err, 423, "locked")
	s.unlock()
	_, err = s.v.Confirm(ctx, s.owner, was.Id, s.key.Sign(was.Challenge))
	refused(t, "one from before the vault was locked", err, 404, "start again")
	if all, _ := s.v.ListClients(ctx, s.owner); len(all) != 1 {
		t.Errorf("somebody was let in: %+v", all)
	}

	_, err = s.v.perform(ctx, s.coadmin(everything()), &operation{name: "Something new", run: func(context.Context, Caller) (vaultgen.Done, error) {
		t.Error("it was done")
		return vaultgen.Done{}, nil
	}})
	refused(t, "a co-admin, with an operation that says nothing about co-admins", err, 403, "only the owner")
}

func TestThePageNeedsHTTPS(t *testing.T) {
	for _, address := range []string{"http://vault.example.com", "ftp://vault.example.com", "https://", "vault.example.com", "https://vault.example.com/there", "http://localhost.example.com", ""} {
		if v, err := Open(Options{Dir: t.TempDir(), Origin: address, FastKDF: true}); err == nil {
			v.Close()
			t.Errorf("%q is taken as the address of the page", address)
		}
	}
	v, err := Open(Options{Dir: t.TempDir(), Origin: "http://localhost:7718", FastKDF: true})
	if err != nil {
		t.Fatal(err)
	}
	v.Close()
}

/* ---- requests ---- */

func TestOneProjectCannotFillTheListOfItsServer(t *testing.T) {
	s := newShop(t)
	for range mostWaiting {
		s.ask(1)
	}
	in := vaultgen.Ask{Project: vaultgen.Project{Handle: "0x995", Name: "Web shop"}, PackageId: s.pack, Hours: 1, Reason: "x", Recipient: s.prog.key()}
	_, err := s.v.Ask(ctx, s.aipm, in)
	refused(t, "one more", err, 409, "of this project")
	in.Project.Handle = "0x111"
	if _, err := s.v.Ask(ctx, s.aipm, in); err != nil {
		t.Errorf("another project: %v", err)
	}
}

func TestWhatWasAnsweredStaysAnswered(t *testing.T) {
	s := newShop(t)
	r := s.ask(2)
	_, err := s.v.Approve(ctx, s.owner, r.Id, vaultgen.Approve{Hours: ptr(3)})
	refused(t, "longer than it asked for", err, 400, "2 hours")
	a := s.confirmed(s.v.Approve(ctx, s.owner, r.Id, approveAll))
	for who, c := range map[string]Caller{"its server": s.aipm, "the owner": s.owner} {
		_, err := s.v.Decline(ctx, c, r.Id, nil)
		refused(t, who+" declines what was granted", err, 409, "approved already")
	}
	if got, _ := s.v.GetRequest(ctx, s.owner, r.Id); got.Status != vaultgen.RequestApproved || deref(got.AccessId, "") != a.Id {
		t.Errorf("%+v", got)
	}
}

func TestAnOpenAccessIsNeverForgotten(t *testing.T) {
	s := newShop(t)
	a := s.granted(48)
	if err := s.v.hold(func(t *change) error { // many others that are over, each with an access of its own
		one, its := t.Requests[a.RequestId], t.Accesses[a.Id]
		for range mostOver + mostOver/5 {
			its.ID, its.Nr, its.State = newID("acc"), t.nr(), vaultgen.AccessEnded
			one.ID, one.Nr, one.Access = newID("req"), t.nr(), its.ID
			t.Requests[one.ID], t.Accesses[its.ID] = one, its
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if n := len(s.v.state.Accesses); n != mostOver {
		t.Errorf("%d are kept", n)
	}
	if _, err := s.v.EndAccess(ctx, s.owner, a.Id); err != nil || s.has(a.Account) {
		t.Errorf("the vault does not know of an account that it has made: %v", err)
	}
}

/* ---- accesses ---- */

func TestAnAIPMServerSeesItsAccessesAlone(t *testing.T) {
	s := newShop(t)
	a := s.granted(5)
	other := s.let(s.confirmed(s.v.AddClient(ctx, s.owner, vaultgen.ClientAdd{Name: "Another AIPM"})))
	for _, open := range []bool{true, false} {
		for _, project := range []string{"", "0x995"} {
			if all, err := s.v.ListAccesses(ctx, other, open, project); err != nil || len(all) != 0 {
				t.Errorf("another one sees %+v %v", all, err)
			}
			if all, _ := s.v.ListAccesses(ctx, s.aipm, open, project); len(all) != 1 || all[0].Id != a.Id {
				t.Errorf("its own: %+v", all)
			}
		}
	}
}

func TestTheLoginGoesWithTheAccess(t *testing.T) {
	s := newShop(t)
	late, held := s.granted(1), s.granted(5)
	s.clock.advance(time.Hour) // and the vault has not looked yet
	_, err := s.v.CollectLogin(ctx, s.aipm, late.Id)
	refused(t, "when its time is up", err, 409, "ended")
	s.holdsOn(held.Account)
	if _, err := s.v.EndAccess(ctx, s.owner, held.Id); err != nil {
		t.Fatal(err)
	}
	if s.sealedFor(held.Id) != "" {
		t.Error("the account is still there, and the vault keeps its login")
	}
	s.rounds()
	if got := s.access(held.Id); got.State != vaultgen.AccessEnding || !s.has(held.Account) {
		t.Errorf("it was tried often, and is still there: %+v", got)
	}
}

func TestWhatTheOwnerDoesByHandIsDoneOnce(t *testing.T) {
	s := newShop(t)
	made := s.granted(5)
	_, err := s.v.MarkRemoved(ctx, s.owner, made.Id)
	refused(t, "an account that the vault made", err, 409, "made by hand")
	s.holdsOn(made.Account)
	if _, err := s.v.EndAccess(ctx, s.owner, made.Id); err != nil {
		t.Fatal(err)
	}
	_, err = s.v.MarkRemoved(ctx, s.owner, made.Id)
	refused(t, "and when it ends", err, 409, "made by hand")
	s.byHand()
	a := s.granted(5)
	if _, err := s.v.EnterLogin(ctx, s.owner, a.Id, vaultgen.Values{"user": "guest"}); err != nil {
		t.Fatal(err)
	}
	was := s.sealedFor(a.Id)
	_, err = s.v.EnterLogin(ctx, s.owner, a.Id, vaultgen.Values{"user": "another"})
	refused(t, "a second login", err, 409, "does not wait")
	if s.sealedFor(a.Id) != was {
		t.Error("it is there all the same")
	}
	_, err = s.v.MarkRemoved(ctx, s.owner, a.Id)
	refused(t, "removed while it is open", err, 409, "has ended")
	if _, err := s.v.EndAccess(ctx, s.owner, a.Id); err != nil {
		t.Fatal(err)
	}
	s.rounds()
	if got := s.access(a.Id); got.State != vaultgen.AccessEnding || deref(got.Problem, "") != removeByHand || s.v.state.Accesses[a.Id].Tries != 0 {
		t.Errorf("the vault tries to remove what it has not made: %+v", got)
	}

	// Ended between granting it and telling the owner to make it.
	r := s.ask(5)
	begun, err := s.v.begin(s.owner, r.Id, 5, s.v.state.Services[s.v.state.Requests[r.Id].Service])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.v.EndAccess(ctx, s.owner, begun.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.v.make(ctx, begun); err != nil {
		t.Error(err)
	}
	if got := s.access(begun.ID); got.State != vaultgen.AccessEnded || got.NeedsOwner {
		t.Errorf("the owner is to make an account that nobody wants any more: %+v", got)
	}
}

func TestAServiceThatDoesNotAnswerIsAskedOnceARound(t *testing.T) {
	s := newShop(t)
	for range 5 {
		s.granted(1)
	}
	s.fake.down = driver.ErrNoAnswer
	calls := len(s.fake.calls)
	s.clock.advance(2 * time.Hour)
	s.tick()
	if n := len(s.fake.calls) - calls; n != 1 {
		t.Errorf("it was asked %d times, and each time takes as long as the vault waits", n)
	}
	s.fake.down = nil
	s.rounds()
	if s.fake.count() != 0 {
		t.Errorf("%d accounts are left", s.fake.count())
	}
}

func TestTheNameOfAnAccount(t *testing.T) {
	for _, project := range []string{"Web shop", strings.Repeat("a very long name ", 9), "Größe & Söhne", "東京", "", "'; DROP TABLE x"} {
		name := accountName(project)
		if len(name) > 32 || !strings.HasPrefix(name, driver.Prefix) || strings.Trim(name, "abcdefghijklmnopqrstuvwxyz0123456789_") != "" {
			t.Errorf("%q becomes %q", project, name)
		}
	}
}

/* ---- services and packages ---- */

func TestACoadminIsHeldToItsRightsOfNow(t *testing.T) {
	s := newShop(t)
	was := s.coadmin(vaultgen.CoadminRights{Offer: true, AddServices: true, Grant: everything().Grant})
	add := vaultgen.ServiceAdd{Name: "Mine", Driver: "fake", Address: "x.example.com:1", Login: vaultgen.Values{"user": "x", "password": "admin-pass"}}
	pack := vaultgen.PackageWrite{ServiceId: s.service, Title: "More", Rights: level("1"), MaxHours: 1}
	s.confirmed(s.v.ChangeCoadmin(ctx, s.owner, was.ID, vaultgen.CoadminWrite{Name: "Night shift", Rights: vaultgen.CoadminRights{Grant: &vaultgen.GrantRight{
		Clients: []string{"*"}, Projects: []string{"0x111"}, Services: []string{"*"}, MaxHours: 1, PerDay: 1}}}))
	is := was
	is.Rights = s.v.state.Keys[was.ID].Rights
	r := s.ask(1)
	for who, c := range map[string]Caller{"let in before that": was, "now": is} {
		tried := len(s.fake.seen)
		_, err := s.v.AddService(ctx, c, add)
		refused(t, who+": adding a service", err, 403, "co-admin")
		if who == "now" && len(s.fake.seen) != tried {
			t.Error("the vault goes where somebody sends it who may add nothing")
		}
		_, err = s.v.AddPackage(ctx, c, pack)
		refused(t, who+": offering", err, 403, "offers packages")
		_, err = s.v.ChangePackage(ctx, c, s.pack, pack)
		refused(t, who+": changing a package", err, 403, "offers packages")
		_, err = s.v.RemovePackage(ctx, c, s.pack)
		refused(t, who+": removing a package", err, 403, "offers packages")
		_, err = s.v.Approve(ctx, c, r.Id, approveAll)
		refused(t, who+": granting", err, 403, "of the project 0x995")
		_, err = s.v.Decline(ctx, c, r.Id, nil)
		refused(t, who+": declining", err, 403, "of the project 0x995")
	}
}

func TestTheCeilingIsLowerByTheTimeItIsOffered(t *testing.T) {
	s := newShop(t)
	offers := s.coadmin(vaultgen.CoadminRights{Offer: true})
	*s.during() = func() {
		s.confirmed(s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Ceiling: &vaultgen.Ceiling{Rights: level("1"), MaxHours: 72}}))
	}
	_, err := s.v.AddPackage(ctx, offers, vaultgen.PackageWrite{ServiceId: s.service, Title: "Change the orders", Rights: level("2"), MaxHours: 1})
	refused(t, "above the ceiling of now", err, 409, "ceiling")
}

func TestAPackageStaysWithItsService(t *testing.T) {
	s := newShop(t)
	other := s.confirmed(s.v.AddService(ctx, s.owner, vaultgen.ServiceAdd{Name: "Another database", Driver: "fake", Address: "db2.example.com:3306",
		Login: vaultgen.Values{"user": "vault", "password": "admin-pass"}, Ceiling: &vaultgen.Ceiling{Rights: level("2"), MaxHours: 72}})).Id
	_, err := s.v.ChangePackage(ctx, s.owner, s.pack, vaultgen.PackageWrite{ServiceId: other, Title: "Read the orders", Rights: level("1"), MaxHours: 48})
	refused(t, "moving it", err, 400, "stays with its service")
}

func TestTwoChangesOfAServiceThatDoNotGoTogether(t *testing.T) {
	login := vaultgen.ServiceChange{Login: &vaultgen.Values{"user": "other", "password": "admin-pass"}}
	address := vaultgen.ServiceChange{Address: ptr("db2.example.com:3306")}
	for what, two := range map[string][2]vaultgen.ServiceChange{"a login for the old address": {login, address}, "a new address for the old login": {address, login}} {
		s := newShop(t)
		_, err := s.v.ChangeService(ctx, s.owner, s.service, two[0])
		waits := s.confirmation(err)
		s.confirmed(s.v.ChangeService(ctx, s.owner, s.service, two[1]))
		_, err = s.v.Confirm(ctx, s.owner, waits.Id, s.key.Sign(waits.Challenge))
		refused(t, what, err, 409, "changed meanwhile")
		if check, err := s.v.CheckService(ctx, s.owner, s.service); err != nil || !check.Ok {
			t.Errorf("%s: the service works no more: %+v %v", what, check, err)
		}
	}
}

/* ---- standing approvals ---- */

func TestWhatChangesWhileAStandingApprovalIsConfirmed(t *testing.T) {
	for what, during := range map[string]func(s *shop){
		"the AIPM server is removed": func(s *shop) {
			if _, err := s.v.RemoveClient(ctx, s.owner, s.aipm.ID, false); err != nil {
				s.t.Fatal(err)
			}
		},
		"the package changes": func(s *shop) {
			s.clock.advance(time.Second)
			s.confirmed(s.v.ChangePackage(ctx, s.owner, s.pack, vaultgen.PackageWrite{ServiceId: s.service, Title: "Read the orders", Rights: level("2"), MaxHours: 48}))
		},
		"the package is removed": func(s *shop) {
			if _, err := s.v.RemovePackage(ctx, s.owner, s.pack); err != nil {
				s.t.Fatal(err)
			}
		},
		"the service has another address": func(s *shop) {
			s.confirmed(s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Address: ptr("db2.example.com:3306")}))
		},
		"the ceiling is lower": func(s *shop) {
			s.confirmed(s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Ceiling: &vaultgen.Ceiling{Rights: level("1"), MaxHours: 3}}))
		},
	} {
		s := newShop(t)
		_, err := s.v.AddStanding(ctx, s.owner, s.lasting())
		c := s.confirmation(err)
		during(s)
		if _, err := s.v.Confirm(ctx, s.owner, c.Id, s.key.Sign(c.Challenge)); err == nil || len(s.standing()) != 0 {
			t.Errorf("%s: the owner has said yes to something else than what holds now", what)
		}
	}
}

func TestAStandingApprovalThatGoesWhileItGrants(t *testing.T) {
	s := newShop(t)
	id := s.stands(s.lasting())
	s.lock()
	r := s.asks(s.aipm, nil)
	s.unlock()
	*s.during() = func() {
		if _, err := s.v.RemoveStanding(ctx, s.owner, id, false); err != nil {
			t.Error(err)
		}
	}
	s.tick()
	s.waits("taken back a moment before", r)
	if s.fake.count() != 0 {
		t.Error("an account was made")
	}

	s.v.AddDriver(s.fake)
	id = s.stands(s.lasting())
	one := s.v.state.Requests[s.isGranted("what waited", r).RequestId]
	ends := s.v.state.Standing[id].Ends
	if s.v.state.mayStand(id, one, ends.Add(-time.Second)) != nil || s.v.state.mayStand(id, one, ends) == nil {
		t.Error("it holds until its end and no longer")
	}
}

func TestAStopWhileAStandingApprovalGrants(t *testing.T) {
	s := newShop(t)
	s.stands(s.lasting())
	s.fake.onCreate = func() { time.Sleep(200 * time.Millisecond) }
	r, err := s.v.Ask(ctx, s.aipm, vaultgen.Ask{Project: vaultgen.Project{Handle: "0x995", Name: "Web shop"}, PackageId: s.pack, Hours: 4, Reason: "Test", Recipient: s.prog.key()})
	if err != nil || r.Status != vaultgen.RequestApproved {
		t.Fatalf("%+v %v", r, err)
	}
	s.restarted()
	s.unlock()
	s.tick()
	s.isGranted("what was being made when the vault stopped", r)
}

/* ---- changes ---- */

// A change works on a copy of its own of everything there is, of what comes later in the state too.
// So one that is refused in its middle has changed nothing.
func TestAChangeThatIsRefusedLeavesNothing(t *testing.T) {
	s := full(t)
	was, file := s.snapshot(), s.read()
	no := errors.New("no")
	for name, way := range map[string]func(func(t *change) error) error{"change": s.v.change, "accept": s.v.accept, "hold": s.v.hold, "mention": s.v.mention} {
		if err := way(func(c *change) error {
			c.note(s.owner, "vault.setup", "", "It was not")
			for _, of := range c.maps(t) {
				of.Clear()
			}
			return no
		}); !errors.Is(err, no) {
			t.Fatalf("%s: %v", name, err)
		}
		if is := s.snapshot(); !slices.Equal(is, was) {
			t.Errorf("%s left something of a change that was refused:\n%s\nand before\n%s", name, is, was)
		}
		if !slices.Equal(s.read(), file) {
			t.Errorf("%s has written a change that was refused", name)
		}
	}
}
