package vault

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/vaultgen"
	"golang.org/x/crypto/nacl/box"
)

func ptr[T any](v T) *T { return &v }

var approveAll = vaultgen.Approve{}

func level(n string) vaultgen.Values { return vaultgen.Values{"level": n} }

// recipient is the program that asks: only it can open what is sealed for it.
type recipient struct{ public, private *[32]byte }

func newRecipient() recipient {
	pub, priv, _ := box.GenerateKey(rand.Reader)
	return recipient{pub, priv}
}

func (r recipient) key() string { return base64.RawURLEncoding.EncodeToString(r.public[:]) }

func (r recipient) open(t *testing.T, sealed string) map[string]string {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(sealed)
	if err != nil {
		t.Fatal(err)
	}
	plain, ok := box.OpenAnonymous(nil, raw, r.public, r.private)
	if !ok {
		t.Fatal("the program that asked cannot open its login")
	}
	var out map[string]string
	if err := json.Unmarshal(plain, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// shop is a vault with a service, a package, an AIPM server and the program of a project.
type shop struct {
	*fixture
	service, pack string
	aipm          Caller
	aipmKey       string
	prog          recipient
}

func newShop(t *testing.T) *shop {
	t.Helper()
	s := &shop{fixture: setUp(t), prog: newRecipient()}
	s.service = s.confirmed(s.v.AddService(ctx, s.owner, vaultgen.ServiceAdd{Name: "Main database", Driver: "fake", Address: "db1.example.com:3306",
		Login: vaultgen.Values{"user": "vault", "password": "admin-pass"}, Ceiling: &vaultgen.Ceiling{Rights: level("2"), MaxHours: 72}})).Id
	s.pack = s.confirmed(s.v.AddPackage(ctx, s.owner, vaultgen.PackageWrite{ServiceId: s.service, Title: "Read the orders", Rights: level("1"), MaxHours: 48})).Id
	added := s.confirmed(s.v.AddClient(ctx, s.owner, vaultgen.ClientAdd{Name: "AIPM"}))
	s.aipm, s.aipmKey = s.let(added), *added.Key
	return s
}

// let is the caller with a key that was just handed out.
func (s *shop) let(done vaultgen.Confirmed) Caller {
	s.t.Helper()
	if done.Key == nil {
		s.t.Fatal("the key is shown once")
	}
	c, ok := s.v.Key(ctx, *done.Key)
	if !ok {
		s.t.Fatal("the key should work")
	}
	return c
}

// restarted stops the vault and starts it again: it is locked, knows nothing yet of what is valid, and
// the owner has to sign in.
func (s *shop) restarted() {
	s.t.Helper()
	s.v.Close()
	s.v = open(s.t, s.dir, s.clock, s.fake)
	c, err := s.v.StartSignIn(ctx)
	if err != nil {
		s.t.Fatal(err)
	}
	if s.token, err = s.v.SignIn(ctx, s.key.Sign(c)); err != nil {
		s.t.Fatal(err)
	}
	s.owner = s.v.Browser(s.token)
}

func (s *shop) ask(hours int) vaultgen.Request {
	s.t.Helper()
	r, err := s.v.Ask(ctx, s.aipm, vaultgen.Ask{Project: vaultgen.Project{Handle: "0x995", Name: "Web shop"}, PackageId: s.pack, Hours: hours,
		Reason: "Test the order import", Recipient: s.prog.key()})
	if err != nil {
		s.t.Fatal(err)
	}
	return r
}

func (s *shop) access(id string) vaultgen.Access {
	s.t.Helper()
	all, err := s.v.ListAccesses(ctx, s.owner, false, "")
	if err != nil {
		s.t.Fatal(err)
	}
	for _, a := range all {
		if a.Id == id {
			return a
		}
	}
	s.t.Fatalf("no access %s in %+v", id, all)
	return vaultgen.Access{}
}

func (s *shop) granted(hours int) vaultgen.Access {
	s.t.Helper()
	r := s.ask(hours)
	return s.access(s.confirmed(s.v.Approve(ctx, s.owner, r.Id, vaultgen.Approve{})).Id)
}

func (s *shop) tick() {
	s.t.Helper()
	if err := s.v.Tick(ctx); err != nil {
		s.t.Fatal(err)
	}
}

func TestFromAskingToTheEnd(t *testing.T) {
	s := newShop(t)
	r := s.ask(24)
	if r.Status != vaultgen.RequestWaiting || r.PackageTitle != "Read the orders" || r.ServiceName != "Main database" || strings.Join(r.Gives, "") != "Level 1" || r.ClientName != "AIPM" {
		t.Fatalf("asked: %+v", r)
	}
	_, err := s.v.Approve(ctx, s.owner, r.Id, vaultgen.Approve{Hours: ptr(12)})
	c := s.confirmation(err)
	if c.Summary != "Give a project this access for 12 hours." {
		t.Errorf("what the owner confirms: %q", c.Summary)
	}
	said := ""
	for _, d := range c.Details {
		if deref(d.SaidByAgent, false) {
			said += d.Text
		} else if strings.Contains(d.Text, "order import") {
			t.Error("the agent's words stand there as if they were the vault's")
		}
	}
	if said != "Test the order import" {
		t.Errorf("the agent's reason, marked as its words: %q", said)
	}
	if s.fake.count() != 0 {
		t.Fatal("no account before the confirmation")
	}
	done, err := s.v.Confirm(ctx, s.owner, c.Id, s.key.Sign(c.Challenge))
	if err != nil {
		t.Fatal(err)
	}
	a := s.access(done.Id)
	if a.State != vaultgen.AccessActive || !strings.HasPrefix(a.Account, "aipm_web_shop_") || a.GrantedBy != "owner" || !a.EndsAt.Equal(s.clock.t.Add(12*time.Hour)) || s.fake.count() != 1 {
		t.Fatalf("the access: %+v", a)
	}
	sealed, err := s.v.CollectLogin(ctx, s.aipm, a.Id)
	if err != nil {
		t.Fatal(err)
	}
	if login := s.prog.open(t, sealed.Sealed); login["password"] != "made-for-"+a.Account || login["address"] != "db1.example.com:3306" {
		t.Fatalf("the login: %v", login)
	}
	if _, ok := box.OpenAnonymous(nil, []byte(sealed.Sealed), newRecipient().public, newRecipient().private); ok {
		t.Error("nobody else can open it")
	}
	for _, c := range []Caller{s.owner, {Role: vaultgen.RoleCoadmin}, {Role: vaultgen.RoleClient, ID: "key_other"}, {}} {
		if _, err := s.v.CollectLogin(ctx, c, a.Id); err == nil {
			t.Errorf("%+v may collect it", c)
		}
	}

	s.clock.advance(11 * time.Hour)
	s.tick()
	if got := s.access(a.Id).State; got != vaultgen.AccessActive {
		t.Fatalf("not over yet: %s", got)
	}
	s.clock.advance(time.Hour)
	s.tick()
	a = s.access(a.Id)
	if a.State != vaultgen.AccessEnded || deref(a.EndedBy, "") != "time" || a.EndedAt == nil || s.fake.count() != 0 {
		t.Fatalf("its time is up: %+v, %d accounts", a, s.fake.count())
	}
	_, err = s.v.CollectLogin(ctx, s.aipm, a.Id)
	refused(t, "the login after the end", err, 409, "ended")
	_, err = s.v.Approve(ctx, s.owner, r.Id, vaultgen.Approve{})
	refused(t, "approving twice", err, 409, "approved")

	log, err := s.v.Log(ctx, s.owner, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, e := range log {
		lines = append(lines, e.By+": "+e.Summary)
		if strings.Contains(e.Summary, "order import") || strings.Contains(e.Summary, "made-for-") || strings.Contains(e.Summary, "admin-pass") {
			t.Errorf("this does not belong into the log: %s", e.Summary)
		}
	}
	all := strings.Join(lines, "\n")
	for _, want := range []string{"owner: “Web shop” got “Read the orders” on “Main database” for 12 hours", "vault: The access of “Web shop” to “Main database” ended: its time was up"} {
		if !strings.Contains(all, want) {
			t.Errorf("the log lacks %q:\n%s", want, all)
		}
	}
}

func TestAnAccountIsNeverCalledGoneBeforeItIs(t *testing.T) {
	s := newShop(t)
	a := s.granted(1)
	s.fake.down = errors.New("connection refused")
	got, err := s.v.EndAccess(ctx, s.owner, a.Id)
	if err != nil || got.State != vaultgen.AccessEnding || !strings.Contains(deref(got.Problem, ""), "connection refused") {
		t.Fatalf("not removed yet: %+v %v", got, err)
	}
	s.tick()
	if n := len(s.fake.calls); n != 2 {
		t.Fatalf("it waits before it tries again: %v", s.fake.calls)
	}
	s.clock.advance(20 * time.Second)
	s.tick()
	if got := s.access(a.Id); got.State != vaultgen.AccessEnding || len(s.fake.calls) != 3 {
		t.Fatalf("it keeps trying: %+v %v", got, s.fake.calls)
	}
	_, err = s.v.RemoveService(ctx, s.owner, s.service, false)
	refused(t, "removing the service meanwhile", err, 409, "goes on trying")
	s.fake.down = nil
	s.clock.advance(11 * time.Minute)
	s.tick()
	if got := s.access(a.Id); got.State != vaultgen.AccessEnded || got.Problem != nil || deref(got.EndedBy, "") != "owner" || s.fake.count() != 0 {
		t.Fatalf("gone now: %+v", got)
	}
}

func TestWhatCouldNotBeMadeIsCleanedUp(t *testing.T) {
	s := newShop(t)
	s.fake.down = errors.New("too many connections")
	r := s.ask(1)
	c := s.confirmation(func() error { _, err := s.v.Approve(ctx, s.owner, r.Id, vaultgen.Approve{}); return err }())
	_, err := s.v.Confirm(ctx, s.owner, c.Id, s.key.Sign(c.Challenge))
	refused(t, "a service that is down", err, 502, "too many connections")
	all, _ := s.v.ListAccesses(ctx, s.owner, true, "")
	if len(all) != 1 || all[0].State != vaultgen.AccessEnding {
		t.Fatalf("whether an account is there is not known yet: %+v", all)
	}
	s.fake.down = nil
	s.clock.advance(time.Minute)
	s.tick()
	if got := s.access(all[0].Id); got.State != vaultgen.AccessFailed || !strings.Contains(deref(got.Problem, ""), "too many connections") {
		t.Fatalf("it failed, and nothing is left: %+v", got)
	}
}

func TestEndingWhileTheAccountIsBeingMade(t *testing.T) {
	s := newShop(t)
	r := s.ask(1)
	s.fake.onCreate = func() {
		s.fake.onCreate = nil
		all, _ := s.v.ListAccesses(ctx, s.owner, true, "")
		if _, err := s.v.EndAccess(ctx, s.owner, all[0].Id); err != nil {
			t.Error(err)
		}
	}
	c := s.confirmation(func() error { _, err := s.v.Approve(ctx, s.owner, r.Id, vaultgen.Approve{}); return err }())
	_, err := s.v.Confirm(ctx, s.owner, c.Id, s.key.Sign(c.Challenge))
	refused(t, "ended meanwhile", err, 409, "ended")
	s.clock.advance(time.Minute)
	s.tick()
	if s.fake.count() != 0 {
		t.Fatalf("an account was left behind: %v", s.fake.calls)
	}
}

func TestAfterACrashOrWhileLockedNothingIsForgotten(t *testing.T) {
	s := newShop(t)
	a := s.granted(1)
	// Another one was being made when the power went out.
	b := s.granted(2)
	if err := s.v.change(ctx, func(t *change) error {
		is := t.now.Accounts[b.Id]
		is.State, is.Made = vaultgen.AccessMaking, false
		return t.set(ctx, b.Id, is)
	}); err != nil {
		t.Fatal(err)
	}
	s.v.Close()
	s.v = open(t, s.dir, s.clock, s.fake)
	s.clock.advance(3 * time.Hour)
	s.tick()
	if got := s.access2(a.Id); got.State != vaultgen.AccessEnding || !strings.Contains(deref(got.Problem, ""), "locked") {
		t.Fatalf("its time is up, but the vault is locked: %+v", got)
	}
	if s.fake.count() != 2 {
		t.Fatal("a locked vault cannot remove anything")
	}
	if err := s.v.Unlock(ctx, Caller{}, phrase); err != nil {
		t.Fatal(err)
	}
	s.tick()
	if got := s.access2(a.Id).State; got != vaultgen.AccessEnded {
		t.Errorf("after unlocking: %s", got)
	}
	if got := s.access2(b.Id).State; got != vaultgen.AccessFailed {
		t.Errorf("the one that was being made: %s", got)
	}
	if s.fake.count() != 0 {
		t.Errorf("left over: %v", s.fake.accounts)
	}
}

// access2 reads an access after a new start, when nobody is signed in.
func (s *shop) access2(id string) vaultgen.Access {
	s.t.Helper()
	s.owner = s.v.Browser(s.v.newBrowser(""))
	return s.access(id)
}

func TestAProjectAsksOnlyForWhatThereIs(t *testing.T) {
	s := newShop(t)
	good := vaultgen.Ask{Project: vaultgen.Project{Handle: "0x995", Name: "Web shop"}, PackageId: s.pack, Hours: 1, Reason: "Test", Recipient: s.prog.key()}
	for name, c := range map[string]struct {
		change func(*vaultgen.Ask)
		status int
		says   string
	}{
		"longer than the package": {func(a *vaultgen.Ask) { a.Hours = 49 }, 400, "48 hours"},
		"no such package":         {func(a *vaultgen.Ask) { a.PackageId = "pkg_none" }, 404, "package"},
		"no reason":               {func(a *vaultgen.Ask) { a.Reason = " \n" }, 400, "reason"},
		"no key to seal for":      {func(a *vaultgen.Ask) { a.Recipient = "abc" }, 400, "recipient"},
		"an empty key":            {func(a *vaultgen.Ask) { a.Recipient = base64.RawURLEncoding.EncodeToString(make([]byte, 32)) }, 400, "recipient"},
		"no project":              {func(a *vaultgen.Ask) { a.Project.Handle = "" }, 400, "project"},
	} {
		ask := good
		c.change(&ask)
		_, err := s.v.Ask(ctx, s.aipm, ask)
		refused(t, name, err, c.status, c.says)
	}
	for _, c := range []Caller{s.owner, {Role: vaultgen.RoleCoadmin}, {}} {
		_, err := s.v.Ask(ctx, c, good)
		refused(t, "asking as "+string(c.Role), err, 403, "AIPM")
	}
	r := s.ask(1)
	other := s.let(s.confirmed(s.v.AddClient(ctx, s.owner, vaultgen.ClientAdd{Name: "Another AIPM"})))
	if list, _ := s.v.ListRequests(ctx, other, "", ""); len(list) != 0 {
		t.Errorf("another AIPM server sees %+v", list)
	}
	_, err := s.v.GetRequest(ctx, other, r.Id)
	refused(t, "reading it", err, 404, "request")
	_, err = s.v.Decline(ctx, other, r.Id, nil)
	refused(t, "taking it back", err, 404, "request")
	_, err = s.v.Approve(ctx, s.aipm, r.Id, vaultgen.Approve{})
	refused(t, "approving its own", err, 403, "owner")

	// A package that changes is something else than what was asked for.
	s.confirmed(s.v.ChangePackage(ctx, s.owner, s.pack, vaultgen.PackageWrite{ServiceId: s.service, Title: "Write the orders", Rights: level("2"), MaxHours: 48}))
	if got, _ := s.v.GetRequest(ctx, s.aipm, r.Id); got.Status != vaultgen.RequestDeclined || !strings.Contains(deref(got.Note, ""), "changed") {
		t.Errorf("the old request: %+v", got)
	}
	r = s.ask(1)
	if _, err = s.v.Decline(ctx, s.owner, r.Id, ptr("Use the test database")); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.v.GetRequest(ctx, s.aipm, r.Id); got.Status != vaultgen.RequestDeclined || deref(got.Note, "") != "Use the test database" || deref(got.AnsweredBy, "") != "owner" {
		t.Errorf("declined: %+v", got)
	}
	// A lower ceiling counts at once, for packages that are there too.
	r = s.ask(1)
	s.confirmed(s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Ceiling: &vaultgen.Ceiling{Rights: level("1"), MaxHours: 72}}))
	_, err = s.v.Approve(ctx, s.owner, r.Id, vaultgen.Approve{})
	refused(t, "above the ceiling now", err, 409, "ceiling")
}

func TestServicesAndTheirAdminLogins(t *testing.T) {
	s := newShop(t)
	add := vaultgen.ServiceAdd{Name: "Second", Driver: "fake", Address: "db2.example.com:3306", Login: vaultgen.Values{"user": "vault", "password": "wrong"}}
	_, err := s.v.AddService(ctx, s.owner, add)
	refused(t, "a login that does not work", err, 400, "access denied")
	add.Login["password"] = "admin-pass"
	add.Driver = "oracle"
	_, err = s.v.AddService(ctx, s.owner, add)
	refused(t, "an unknown kind", err, 400, "oracle")
	add.Driver = "fake"
	add.Name = "Main database"
	_, err = s.v.AddService(ctx, s.owner, add)
	refused(t, "the same name twice", err, 409, "Main database")
	add.Name = "Second"
	c := s.confirmation(func() error { _, err := s.v.AddService(ctx, s.owner, add); return err }())
	if raw, _ := json.Marshal(c); strings.Contains(string(raw), "admin-pass") {
		t.Error("the password stands in the confirmation")
	}
	if _, err := s.v.Confirm(ctx, s.owner, c.Id, s.key.Sign(c.Challenge)); err != nil {
		t.Fatal(err)
	}
	list, err := s.v.ListServices(ctx, s.owner)
	if err != nil || len(list) != 2 {
		t.Fatalf("services: %+v %v", list, err)
	}
	if raw, _ := json.Marshal(list); strings.Contains(string(raw), "admin-pass") {
		t.Error("the list shows an admin login")
	}
	second := list[1]
	_, err = s.v.AddPackage(ctx, s.owner, vaultgen.PackageWrite{ServiceId: second.Id, Title: "Read", Rights: level("1"), MaxHours: 1})
	refused(t, "a package without a ceiling", err, 409, "ceiling")
	_, err = s.v.AddPackage(ctx, s.owner, vaultgen.PackageWrite{ServiceId: s.service, Title: "All", Rights: level("3"), MaxHours: 1})
	refused(t, "above the ceiling", err, 409, "level 3 is more than 2")
	_, err = s.v.AddPackage(ctx, s.owner, vaultgen.PackageWrite{ServiceId: s.service, Title: "Long", Rights: level("1"), MaxHours: 73})
	refused(t, "longer than the ceiling", err, 409, "72 hours")

	s.fake.accounts["aipm_left_over"] = "1"
	s.fake.accounts["somebody"] = "1"
	a := s.granted(1)
	check, err := s.v.CheckService(ctx, s.owner, s.service)
	if err != nil || !check.Ok || len(check.Leftovers) != 1 || check.Leftovers[0] != "aipm_left_over" {
		t.Fatalf("check: %+v %v", check, err)
	}
	_, err = s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Address: ptr("db9.example.com:3306")})
	refused(t, "another address while an access is open", err, 409, "open")
	if _, err = s.v.EndAccess(ctx, s.owner, a.Id); err != nil {
		t.Fatal(err)
	}
	waits := s.ask(1)
	s.confirmed(s.v.RemoveService(ctx, s.owner, s.service, false))
	if list, _ = s.v.ListServices(ctx, s.owner); len(list) != 1 {
		t.Errorf("removed: %+v", list)
	}
	if packs, _ := s.v.ListPackages(ctx, s.owner); len(packs) != 0 {
		t.Errorf("its packages too: %+v", packs)
	}
	if got, _ := s.v.GetRequest(ctx, s.aipm, waits.Id); got.Status != vaultgen.RequestDeclined {
		t.Errorf("and what waited for it: %+v", got)
	}
	var kept int
	s.v.db.QueryRow(`SELECT length(login) FROM services WHERE id = ?`, s.service).Scan(&kept)
	if kept != 0 {
		t.Error("the admin login of a removed service is still there")
	}
}

func TestAnAccountByHand(t *testing.T) {
	s := newShop(t)
	service := s.confirmed(s.v.AddService(ctx, s.owner, vaultgen.ServiceAdd{Name: "Statistics", Driver: "by_hand", Address: "https://stats.example.com",
		Ceiling: &vaultgen.Ceiling{Rights: vaultgen.Values{}, MaxHours: 24}})).Id
	s.pack = s.confirmed(s.v.AddPackage(ctx, s.owner, vaultgen.PackageWrite{ServiceId: service, Title: "Look at the numbers", Rights: vaultgen.Values{"what": "Read access"}, MaxHours: 24})).Id
	a := s.granted(2)
	if a.State != vaultgen.AccessByHand || !a.NeedsOwner {
		t.Fatalf("it waits for the owner to make the account: %+v", a)
	}
	_, err := s.v.CollectLogin(ctx, s.aipm, a.Id)
	refused(t, "before there is a login", err, 409, "not ready")
	_, err = s.v.EnterLogin(ctx, s.aipm, a.Id, vaultgen.Values{"user": "x"})
	refused(t, "a login from an agent", err, 403, "owner")
	if _, err = s.v.EnterLogin(ctx, s.owner, a.Id, vaultgen.Values{"user": "guest", "password": "by-hand"}); err != nil {
		t.Fatal(err)
	}
	if s.access(a.Id).NeedsOwner {
		t.Error("while it runs there is nothing to do")
	}
	sealed, err := s.v.CollectLogin(ctx, s.aipm, a.Id)
	if err != nil || s.prog.open(t, sealed.Sealed)["password"] != "by-hand" {
		t.Fatalf("the login by hand: %v", err)
	}
	s.clock.advance(3 * time.Hour)
	s.tick()
	if got := s.access(a.Id); got.State != vaultgen.AccessEnding || !got.NeedsOwner || !strings.Contains(deref(got.Problem, ""), "by hand") {
		t.Fatalf("the owner is told to remove it: %+v", got)
	}
	if got, err := s.v.MarkRemoved(ctx, s.owner, a.Id); err != nil || got.State != vaultgen.AccessEnded || got.NeedsOwner {
		t.Fatalf("removed: %+v %v", got, err)
	}
	b := s.granted(1)
	s.clock.advance(2 * time.Hour)
	s.tick()
	if got := s.access(b.Id); got.State != vaultgen.AccessEnded {
		t.Errorf("an account that was never made needs no removal: %+v", got)
	}
}

func TestTheOwnerSeesWhichMachineAsked(t *testing.T) {
	s := newShop(t)
	in := vaultgen.Ask{Project: vaultgen.Project{Handle: "0x995", Name: "Web shop"}, PackageId: s.ask(1).PackageId, Hours: 1, Reason: "x", Recipient: s.prog.key(), AskedFrom: ptr("old\nmac")}
	r, err := s.v.Ask(ctx, s.aipm, in)
	if err != nil || deref(r.AskedFrom, "") != "old mac" || r.Recipient != in.Recipient {
		t.Fatalf("%+v %v", r, err)
	}
	_, err = s.v.Approve(ctx, s.owner, r.Id, vaultgen.Approve{})
	said := ""
	for _, d := range s.confirmation(err).Details {
		if d.Label == "Asked from" {
			said = d.Text
		}
	}
	if said != "old mac, says AIPM" {
		t.Errorf("%q", said)
	}
	in.AskedFrom = ptr(strings.Repeat("x", 101))
	_, err = s.v.Ask(ctx, s.aipm, in)
	refused(t, "a long name", err, 400, "100")
}

// What a service says to its admin may name the admin's account.
func TestAnAIPMServerIsNotToldWhatTheServiceSaid(t *testing.T) {
	s := newShop(t)
	s.fake.onCreate = func() { s.fake.down = errors.New("Access denied for user 'vault_admin'") }
	r := s.ask(1)
	_, err := s.v.Approve(ctx, s.owner, r.Id, vaultgen.Approve{})
	c := s.confirmation(err)
	if _, err := s.v.Confirm(ctx, s.owner, c.Id, s.key.Sign(c.Challenge)); err == nil {
		t.Fatal("it cannot be made")
	}
	for _, by := range []Caller{s.owner, s.aipm} {
		list, err := s.v.ListAccesses(ctx, by, false, "")
		if err != nil || len(list) != 1 || list[0].Problem == nil {
			t.Fatalf("%+v %v", list, err)
		}
		if knows := strings.Contains(*list[0].Problem, "vault_admin"); knows != (by.Role == vaultgen.RoleOwner) {
			t.Errorf("%s: %q", by.Role, *list[0].Problem)
		}
	}
}
