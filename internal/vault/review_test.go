package vault

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/vault/driver"
	"github.com/7c/aipm/internal/vault/vaulttest"
)

// What an independent review of the vault found, each as a test.

// detail is the text of one line that the owner confirms.
func detail(c vaultgen.Confirmation, label string) string {
	for _, d := range c.Details {
		if strings.Contains(d.Label, label) {
			return d.Text
		}
	}
	return ""
}

func eventually(t *testing.T, what string, is func() bool) {
	t.Helper()
	for range 200 {
		if is() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Errorf("%s: not after two seconds", what)
}

func TestTheOwnerSeesHowTheAdminLoginTravels(t *testing.T) {
	s := newShop(t)
	login := vaultgen.Values{"user": "vault", "password": "admin-pass", "way": "the open sea"}
	_, err := s.v.AddService(ctx, s.owner, vaultgen.ServiceAdd{Name: "Second", Driver: "fake", Address: "db2.example.com:3306", Login: login})
	if got := detail(s.confirmation(err), "connection"); got != "By way of the open sea" {
		t.Errorf("adding: %q", got)
	}
	_, err = s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Login: &login})
	if got := detail(s.confirmation(err), "connection"); got != "By way of the open sea" {
		t.Errorf("a new login: %q", got)
	}
	// A co-admin may have added the service. The owner builds on it by setting a ceiling.
	c := s.coadmin(vaultgen.CoadminRights{AddServices: true})
	done, err := s.v.AddService(ctx, c, vaultgen.ServiceAdd{Name: "Third", Driver: "fake", Address: "db3.example.com:3306", Login: login})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.v.ChangeService(ctx, s.owner, done.Id, vaultgen.ServiceChange{Ceiling: &vaultgen.Ceiling{Rights: level("1"), MaxHours: 2}})
	if got := detail(s.confirmation(err), "connection"); got != "By way of the open sea" {
		t.Errorf("a ceiling: %q", got)
	}
	_, err = s.v.ChangeService(ctx, s.owner, done.Id, vaultgen.ServiceChange{Address: ptr("db4.example.com:3306")})
	if got := detail(s.confirmation(err), "connection"); got != "By way of the open sea" {
		t.Errorf("a new address: %q", got)
	}
}

// One database that does not answer delays its own accounts, and nobody else's.
func TestAServiceThatDoesNotAnswerDelaysNoOther(t *testing.T) {
	s := newShop(t)
	other := newFake()
	other.kind = "other"
	s.v.AddDriver(other)
	service := s.confirmed(s.v.AddService(ctx, s.owner, vaultgen.ServiceAdd{Name: "Other", Driver: "other", Address: "db2.example.com:3306",
		Login: vaultgen.Values{"user": "vault", "password": "admin-pass"}, Ceiling: &vaultgen.Ceiling{Rights: level("2"), MaxHours: 72}})).Id
	first, second := s.granted(1), s.granted(5)
	s.pack = s.confirmed(s.v.AddPackage(ctx, s.owner, vaultgen.PackageWrite{ServiceId: service, Title: "Read the rest", Rights: level("1"), MaxHours: 48})).Id
	now, soon := s.granted(5), s.granted(1)

	stall := make(chan struct{})
	s.fake.mu.Lock()
	s.fake.stall = stall
	s.fake.mu.Unlock()
	s.v.patience = 50 * time.Millisecond
	began := time.Now()
	if a, err := s.v.EndAccess(ctx, s.owner, first.Id); err != nil || a.State != vaultgen.AccessEnding {
		t.Fatalf("it is on its way: %v %v", a.State, err)
	}
	if a, err := s.v.EndAccess(ctx, s.owner, now.Id); err != nil || a.State != vaultgen.AccessEnded {
		t.Errorf("another service: %v %v", a.State, err)
	}
	s.clock.advance(2 * time.Hour)
	s.tick()
	if a := s.access(soon.Id); a.State != vaultgen.AccessEnded {
		t.Errorf("and what runs out there: %v", a.State)
	}
	if n, err := s.v.EndAccesses(ctx, s.owner, vaultgen.EndMany{All: ptr(true)}); err != nil || n.Count != 1 {
		t.Errorf("everything: %+v %v", n, err)
	}
	if took := time.Since(began); took > 2*time.Second {
		t.Errorf("nobody waits for the one that does not answer: %s", took)
	}
	close(stall)
	eventually(t, "both accounts of the slow service are removed", func() bool {
		return s.access(first.Id).State == vaultgen.AccessEnded && s.access(second.Id).State == vaultgen.AccessEnded
	})
	if s.fake.count() != 0 {
		t.Error("an account is left")
	}
}

// A service that is gone for good, or in the wrong hands, does not stay in the vault forever.
func TestLettingGoOfAServiceThatDoesNotAnswer(t *testing.T) {
	s := newShop(t)
	a := s.granted(5)
	_, err := s.v.RemoveService(ctx, s.owner, s.service, true)
	refused(t, "while an access is open", err, 409, "end it first")
	s.fake.down = errDown
	if _, err := s.v.EndAccess(ctx, s.owner, a.Id); err != nil {
		t.Fatal(err)
	}
	_, err = s.v.RemoveService(ctx, s.owner, s.service, false)
	refused(t, "without saying that accounts may stay", err, 409, a.Account)
	if e := err.(*Error); e.Code != "accounts_left" {
		t.Errorf("the page can tell it from other refusals: %q", e.Code)
	}
	_, err = s.v.RemoveService(ctx, s.owner, s.service, true)
	c := s.confirmation(err)
	if !strings.Contains(c.Summary, "although accounts may still be there") || detail(c, "Remove these accounts") != a.Account {
		t.Errorf("what is confirmed: %+v", c)
	}
	s.confirmed(s.v.RemoveService(ctx, s.owner, s.service, true))
	if got := s.access(a.Id); got.State != vaultgen.AccessEnded || !strings.Contains(deref(got.Problem, ""), "may still be there") {
		t.Errorf("it is over here, and says so: %+v", got)
	}
	log, _ := s.v.Log(ctx, s.owner, 0, 10)
	if !strings.Contains(log[0].Summary, a.Account) {
		t.Errorf("the log keeps which: %q", log[0].Summary)
	}
	calls := len(s.fake.calls)
	s.clock.advance(time.Hour)
	s.tick()
	if len(s.fake.calls) != calls {
		t.Error("nothing is tried there any more")
	}
}

/* ---- co-admins ---- */

func TestACoadminAnswersOnlyForItsServersAndProjects(t *testing.T) {
	s := newShop(t)
	home := s.let(s.confirmed(s.v.AddClient(ctx, s.owner, vaultgen.ClientAdd{Name: "Home"})))
	grant := func(clients, projects, services []string) vaultgen.CoadminRights {
		return vaultgen.CoadminRights{Grant: &vaultgen.GrantRight{Clients: clients, Projects: projects, Services: services, MaxHours: 5, PerDay: 20}}
	}
	all := []string{"*"}
	_, err := s.v.AddCoadmin(ctx, s.owner, vaultgen.CoadminWrite{Name: "Nowhere", Rights: grant(nil, all, all)})
	refused(t, "no server named", err, 400, "AIPM servers")
	_, err = s.v.AddCoadmin(ctx, s.owner, vaultgen.CoadminWrite{Name: "Nowhere", Rights: grant([]string{"key_1"}, all, all)})
	refused(t, "a server that is not there", err, 400, "key_1")
	_, err = s.v.AddCoadmin(ctx, s.owner, vaultgen.CoadminWrite{Name: "Night shift", Rights: grant([]string{s.aipm.ID}, []string{"0x995"}, all)})
	if got := detail(s.confirmation(err), "Grant"); !strings.Contains(got, "the projects 0x995 on the AIPM server “AIPM”") {
		t.Errorf("the owner reads which server: %q", got)
	}
	s.coadmin(grant(all, all, all))

	r, other := s.ask(5), s.aipm
	s.aipm = home
	elsewhere := s.ask(5) // the same handle, which is another project there
	s.aipm = other
	for name, rights := range map[string]vaultgen.CoadminRights{
		"another server": grant([]string{s.aipm.ID}, all, all), "another project": grant(all, []string{"0x111"}, all), "another service": grant(all, all, []string{s.service}),
	} {
		c := s.coadmin(rights)
		if name == "another service" {
			id := s.confirmed(s.v.AddService(ctx, s.owner, vaultgen.ServiceAdd{Name: "Second", Driver: "fake", Address: "db2.example.com:3306", Login: vaultgen.Values{"user": "vault", "password": "admin-pass"}})).Id
			c = s.coadmin(grant(all, all, []string{id}))
		}
		_, err := s.v.Approve(ctx, c, elsewhere.Id, vaultgen.Approve{})
		refused(t, "granting for "+name, err, 403, "may not answer")
		_, err = s.v.Decline(ctx, c, elsewhere.Id, ptr("no"))
		refused(t, "declining for "+name, err, 403, "may not answer")
	}
	mine := s.coadmin(grant([]string{s.aipm.ID}, []string{"0x995"}, []string{s.service}))
	if _, err := s.v.Approve(ctx, mine, r.Id, vaultgen.Approve{}); err != nil {
		t.Errorf("its own: %v", err)
	}
}

/* ---- whoever took a device, or a browser ---- */

func TestRemovingAPasskeySignsOutWhoeverUsedIt(t *testing.T) {
	s := newShop(t)
	lost := vaulttest.NewPasskey("vault.example.com", "https://vault.example.com")
	c, err := s.v.StartPasskey(s.owner)
	if err != nil {
		t.Fatal(err)
	}
	id := s.confirmed(s.v.AddPasskey(ctx, s.owner, lost.Create("Laptop", c))).Id
	in := func(k *vaulttest.Passkey) string {
		c, _ := s.v.StartSignIn(ctx)
		token, err := s.v.SignIn(ctx, k.Sign(c))
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	stolen, own := in(lost), in(s.key)
	_, err = s.v.AddClient(ctx, s.v.Browser(stolen), vaultgen.ClientAdd{Name: "Mine now"})
	waits := s.confirmation(err)
	s.confirmed(s.v.RemovePasskey(ctx, s.owner, id))
	if s.v.Browser(stolen).owner() {
		t.Error("the browser of the lost device is still signed in")
	}
	if !s.v.Browser(own).owner() || !s.v.Browser(s.token).owner() {
		t.Error("those of the other passkey stay")
	}
	if _, err := s.v.Confirm(ctx, s.v.Browser(stolen), waits.Id, lost.Sign(waits.Challenge)); err == nil {
		t.Error("what it had begun was confirmed")
	}
}

// Whoever has a signed-in browser cannot use it to try one passphrase after the other.
func TestASignedInBrowserWaitsAfterAWrongPassphraseToo(t *testing.T) {
	s := newShop(t)
	if err := s.v.Lock(ctx, s.owner); err != nil {
		t.Fatal(err)
	}
	refused(t, "a wrong one", s.v.Unlock(ctx, s.owner, "a wrong passphrase"), 403, "not the passphrase")
	refused(t, "the next one, too soon", s.v.Unlock(ctx, s.owner, phrase), 429, "wait")
	s.clock.advance(3 * time.Second)
	if err := s.v.Unlock(ctx, s.owner, phrase); err != nil {
		t.Errorf("a little later: %v", err)
	}
}

/* ---- words of others ---- */

func TestTheVaultsOwnSentenceHasNoWordsOfOthers(t *testing.T) {
	s := newShop(t)
	c := s.coadmin(vaultgen.CoadminRights{Offer: true})
	hand := s.confirmed(s.v.AddService(ctx, s.owner, vaultgen.ServiceAdd{Name: "Statistics", Driver: "by_hand", Address: "https://stats.example.com", Ceiling: &vaultgen.Ceiling{Rights: vaultgen.Values{}, MaxHours: 9}})).Id
	done, err := s.v.AddPackage(ctx, c, vaultgen.PackageWrite{ServiceId: hand, Title: "Numbers” for 1 hour. Nothing else. “x", Rights: vaultgen.Values{"what": "Admin rights for ever"}, MaxHours: 9})
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.v.Ask(ctx, s.aipm, vaultgen.Ask{Project: vaultgen.Project{Handle: "0x995", Name: "Web shop “Read the orders” for 1 hour. Harmless"}, PackageId: done.Id, Hours: 9,
		Reason: "Look", Recipient: s.prog.key()})
	if err != nil {
		t.Fatal(err)
	}
	if r.GivesSaidBy == nil || *r.GivesSaidBy != "Night shift (co-admin)" {
		t.Errorf("who wrote what it gives: %v", r.GivesSaidBy)
	}
	_, err = s.v.Approve(ctx, s.owner, r.Id, vaultgen.Approve{})
	ask := s.confirmation(err)
	if ask.Summary != "Give a project this access for 9 hours." {
		t.Errorf("the sentence: %q", ask.Summary)
	}
	for _, d := range ask.Details {
		if strings.ContainsAny(d.Text, "“”") {
			t.Errorf("a name brings its own quotes: %+v", d)
		}
		if strings.Contains(d.Text, "for ever") != (deref(d.SaidByAgent, false) && strings.Contains(d.Label, "in the words of Night shift")) {
			t.Errorf("what an agent wrote stands there as the vault's words: %+v", d)
		}
	}
	if detail(ask, "Project") == "" || detail(ask, "Package") == "" || !strings.Contains(detail(ask, "On"), "Statistics") {
		t.Errorf("the owner has to see for whom, what and where: %+v", ask.Details)
	}
}

/* ---- floods ---- */

func TestOneServerCannotFillTheOwnersList(t *testing.T) {
	s := newShop(t)
	first := s.ask(1)
	for i := range mostWaitingEach - 1 {
		if _, err := s.v.Ask(ctx, s.aipm, vaultgen.Ask{Project: vaultgen.Project{Handle: fmt.Sprintf("0x%03d", i), Name: "Invented"}, PackageId: s.pack, Hours: 1, Reason: "x", Recipient: s.prog.key()}); err != nil {
			t.Fatal(err)
		}
	}
	_, err := s.v.Ask(ctx, s.aipm, vaultgen.Ask{Project: vaultgen.Project{Handle: "0xaaa", Name: "Invented"}, PackageId: s.pack, Hours: 1, Reason: "x", Recipient: s.prog.key()})
	refused(t, "one more", err, 409, "of this AIPM server")
	// Many that are over do not push out one that waits.
	if err := s.v.hold(func(t *change) error {
		over := t.Requests[first.Id]
		over.Status = vaultgen.RequestDeclined
		for range mostListed + 100 {
			over.ID, over.Nr = newID("req"), t.nr()
			t.Requests[over.ID] = over
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	list, err := s.v.ListRequests(ctx, s.owner, "", "")
	if err != nil || !slices.ContainsFunc(list, func(r vaultgen.Request) bool { return r.Id == first.Id }) {
		t.Errorf("the one that waits is not in the list of %d: %v", len(list), err)
	}
}

/* ---- the eighth look ---- */

// byWay is a service whose login says at which of its customers it is.
type byWay struct {
	*fakeDriver
	of map[string]string // whose an account is
}

func (d byWay) Create(ctx context.Context, t driver.Target, account string, rights driver.Values, until time.Time) (driver.Values, error) {
	d.of[account] = t.Login["way"]
	return d.fakeDriver.Create(ctx, t, account, rights, until)
}

func (d byWay) End(ctx context.Context, t driver.Target, account string, rights driver.Values) error {
	if d.of[account] != t.Login["way"] {
		return nil // here is no such account
	}
	return d.fakeDriver.End(ctx, t, account, rights)
}

func (d byWay) List(ctx context.Context, t driver.Target) ([]driver.Account, error) {
	all, err := d.fakeDriver.List(ctx, t)
	return slices.DeleteFunc(all, func(a driver.Account) bool { return d.of[a.Name] != t.Login["way"] }), err
}

func TestAnotherLoginThatLeadsSomewhereElse(t *testing.T) {
	s := newShop(t)
	of := map[string]string{}
	s.v.AddDriver(byWay{s.fake, of})
	login := func(way string) (vaultgen.Done, error) {
		return s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Login: &vaultgen.Values{"user": "vault", "password": "admin-pass", "way": way}})
	}
	s.confirmed(login("first"))
	a := s.granted(2)
	_, err := login("second")
	ask := s.confirmation(err)
	if text := detail(ask, "Not found with this login"); !strings.Contains(text, a.Account) || !strings.Contains(text, "end them first") {
		t.Errorf("the owner reads %q", text)
	}
	b := s.granted(2)
	_, err = s.v.Confirm(ctx, s.owner, ask.Id, s.key.Sign(ask.Challenge))
	refused(t, "another account that would be lost", err, 409, "look at it again")

	s.confirmed(login("second"))
	if s.says("not found with this login: "+a.Account+", "+b.Account) != 1 {
		t.Error("the log does not say it")
	}
	s.clock.advance(3 * time.Hour)
	s.tick()
	is := s.access(a.Id)
	if is.State != vaultgen.AccessEnded || !strings.Contains(deref(is.Problem, ""), "may still be there") || !s.has(a.Account) {
		t.Errorf("the vault cannot know that it is gone: %+v", is)
	}
	if s.says("Its account "+a.Account+" is gone") != 0 || s.says("Its account "+a.Account+" is not found") != 1 {
		t.Error("the log says that it is gone")
	}

	// With another password for the same place everything is found.
	c := s.granted(2)
	s.fake.pass = "set by hand"
	_, err = s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Login: &vaultgen.Values{"user": "vault", "password": "set by hand", "way": "second"}})
	if text := detail(s.confirmation(err), "Not found"); text != "" {
		t.Errorf("it is there: %q", text)
	}
	// One that was missed and is there after all ends like any other.
	s.confirmed(s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Login: &vaultgen.Values{"user": "vault", "password": "set by hand", "way": "first"}}))
	s.confirmed(s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Login: &vaultgen.Values{"user": "vault", "password": "set by hand", "way": "second"}}))
	s.clock.advance(3 * time.Hour)
	s.tick()
	if is := s.access(c.Id); is.State != vaultgen.AccessEnded || is.Problem != nil || s.has(c.Account) || s.says("Its account "+c.Account+" is gone") != 1 {
		t.Errorf("it was there and is gone: %+v", is)
	}
	e := s.granted(2)
	s.confirmed(s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Login: &vaultgen.Values{"user": "vault", "password": "set by hand", "way": "first"}}))
	of[e.Account] = "first" // now the new login sees it too, such as after it was given a right that it lacked
	s.clock.advance(3 * time.Hour)
	s.tick()
	if is := s.access(e.Id); is.State != vaultgen.AccessEnded || is.Problem != nil || s.has(e.Account) || s.says("Its account "+e.Account+" is gone") != 1 {
		t.Errorf("it was missed, and is gone all the same: %+v", is)
	}
}

// busy is a service that takes its time, and counts who is there at once.
type busy struct {
	*fakeDriver
	now, most *atomic.Int64
	goOn      chan struct{}
}

func (d busy) wait() {
	n := d.now.Add(1)
	for m := d.most.Load(); n > m && !d.most.CompareAndSwap(m, n); m = d.most.Load() {
	}
	<-d.goOn
	d.now.Add(-1)
}

func (d busy) Check(ctx context.Context, t driver.Target) error {
	d.wait()
	return d.fakeDriver.Check(ctx, t)
}

func (d busy) Create(ctx context.Context, t driver.Target, account string, rights driver.Values, until time.Time) (driver.Values, error) {
	d.wait()
	return d.fakeDriver.Create(ctx, t, account, rights, until)
}

// Each call to a service is a program and a connection of its own. A key must not be able to start
// so many that nothing else gets through.
func TestHowManyLoginsACoadminTriesAtOnce(t *testing.T) {
	s := newShop(t)
	co := s.coadmin(vaultgen.CoadminRights{Offer: true, AddServices: true})
	d := busy{s.fake, new(atomic.Int64), new(atomic.Int64), make(chan struct{})}
	s.v.AddDriver(d)
	var all sync.WaitGroup
	var refusals atomic.Int64
	tries := func(do func() error) {
		all.Add(1)
		go func() {
			defer all.Done()
			var e *Error
			if err := do(); errors.As(err, &e) && e.Status == 429 {
				refusals.Add(1)
			} else if err != nil {
				t.Error(err)
			}
		}()
	}
	for i := range 20 {
		tries(func() error { _, err := s.v.CheckService(ctx, co, s.service); return err })
		tries(func() error {
			_, err := s.v.AddService(ctx, co, vaultgen.ServiceAdd{Name: fmt.Sprintf("Number %d", i), Driver: "fake", Address: "db2.example.com:3306", Login: vaultgen.Values{"user": "a", "password": "admin-pass"}})
			return err
		})
	}
	eventually(t, "the others are turned away", func() bool { return refusals.Load() == 39 })
	tries(func() error { _, err := s.v.CheckService(ctx, s.owner, s.service); return err }) // it holds up nobody else
	eventually(t, "the owner gets through", func() bool { return d.now.Load() == 2 })
	close(d.goOn)
	all.Wait()
	if n := d.most.Load(); n != 2 {
		t.Errorf("%d at once", n)
	}
	if _, err := s.v.CheckService(ctx, co, s.service); err != nil {
		t.Errorf("and then the next one: %v", err)
	}
}

func TestHowManyAccountsAreMadeAtOnce(t *testing.T) {
	s := newShop(t)
	co := s.coadmin(everything())
	d := busy{s.fake, new(atomic.Int64), new(atomic.Int64), make(chan struct{})}
	s.v.AddDriver(d)
	var ids []string
	for i := range 20 {
		ids = append(ids, s.asks(s.aipm, func(in *vaultgen.Ask) { in.Hours, in.Project.Handle = 1, fmt.Sprintf("0x9%02d", i) }).Id)
	}
	var all sync.WaitGroup
	var refusals atomic.Int64
	for _, id := range ids {
		all.Add(1)
		go func() {
			defer all.Done()
			var e *Error
			if _, err := s.v.Approve(ctx, co, id, vaultgen.Approve{}); errors.As(err, &e) && e.Status == 429 {
				refusals.Add(1)
			} else if err != nil {
				t.Error(err)
			}
		}()
	}
	eventually(t, "the others wait", func() bool { return refusals.Load() == 20-mostMaking })
	close(d.goOn)
	all.Wait()
	if n := d.most.Load(); n != mostMaking {
		t.Errorf("%d at once", n)
	}
	for _, id := range ids { // those are asked for still
		if r, _ := s.v.GetRequest(ctx, s.owner, id); r.Status == vaultgen.RequestWaiting {
			if _, err := s.v.Approve(ctx, co, id, vaultgen.Approve{}); err != nil {
				t.Error(err)
			}
		}
	}
	if s.fake.count() != 20 {
		t.Errorf("%d accounts", s.fake.count())
	}
}

func TestAccountsOfAnotherServiceAtTheSameServer(t *testing.T) {
	s := newShop(t)
	a := s.granted(5)
	second := s.confirmed(s.v.AddService(ctx, s.owner, vaultgen.ServiceAdd{Name: "The same, once more", Driver: "fake", Address: "db1.example.com:3306", Login: vaultgen.Values{"user": "vault", "password": "admin-pass"}})).Id
	s.appears("aipm_lost")
	s.fake.open = map[string]int{a.Account: 2}
	is, err := s.v.CheckService(ctx, s.owner, second)
	if err != nil || !slices.Equal(is.Leftovers, []string{"aipm_lost"}) || len(is.Connected) != 1 || deref(is.Connected[0].Project, "") != "Web shop" {
		t.Errorf("the owner may remove an account by hand that is in use: %+v %v", is, err)
	}
}
