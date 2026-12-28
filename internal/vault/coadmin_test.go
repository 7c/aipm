package vault

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/vaultgen"
)

func (s *shop) coadmin(rights vaultgen.CoadminRights) Caller {
	s.t.Helper()
	return s.let(s.confirmed(s.v.AddCoadmin(ctx, s.owner, vaultgen.CoadminWrite{Name: "Night shift", Rights: rights})))
}

func TestACoadminGrantsWithoutTheOwnerButOnlyWithinItsLimits(t *testing.T) {
	s := newShop(t)
	night := s.coadmin(vaultgen.CoadminRights{Grant: &vaultgen.GrantRight{Clients: []string{"*"}, Projects: []string{"0x995"}, Services: []string{s.service}, MaxHours: 4, PerDay: 2}})

	r := s.ask(4)
	done, err := s.v.Approve(ctx, night, r.Id, vaultgen.Approve{})
	if err != nil {
		t.Fatalf("within its limits: %v", err)
	}
	if a := s.access(done.Id); a.State != vaultgen.AccessActive || a.GrantedBy != "Night shift (co-admin)" {
		t.Fatalf("granted: %+v", a)
	}
	r = s.ask(5)
	_, err = s.v.Approve(ctx, night, r.Id, vaultgen.Approve{})
	refused(t, "longer than it may", err, 403, "4 hours")
	if _, err = s.v.Approve(ctx, night, r.Id, vaultgen.Approve{Hours: ptr(4)}); err != nil {
		t.Fatalf("a shorter time: %v", err)
	}
	r = s.ask(1)
	_, err = s.v.Approve(ctx, night, r.Id, vaultgen.Approve{})
	refused(t, "a third one on the same day", err, 403, "2 a day")
	s.clock.advance(25 * time.Hour)
	if _, err = s.v.Approve(ctx, night, r.Id, vaultgen.Approve{}); err != nil {
		t.Fatalf("on the next day: %v", err)
	}
	other, err := s.v.Ask(ctx, s.aipm, vaultgen.Ask{Project: vaultgen.Project{Handle: "0x111", Name: "Web shop"}, PackageId: s.pack, Hours: 1, Reason: "Me too", Recipient: s.prog.key()})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.v.Approve(ctx, night, other.Id, vaultgen.Approve{})
	refused(t, "another project, whatever it calls itself", err, 403, "project")
	_, err = s.v.Decline(ctx, night, other.Id, ptr("Not at night"))
	refused(t, "nor does it decline for that one", err, 403, "project")
	if _, err = s.v.Decline(ctx, night, s.ask(1).Id, ptr("Not at night")); err != nil {
		t.Errorf("who may grant may decline: %v", err)
	}

	// Two at once do not get past the number per day.
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok, now := 0, make(chan struct{})
	for range 8 {
		one := s.ask(1)
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-now
			if _, err := s.v.Approve(ctx, night, one.Id, vaultgen.Approve{}); err == nil {
				mu.Lock()
				ok++
				mu.Unlock()
			}
		}()
	}
	close(now)
	wg.Wait()
	if ok != 1 {
		t.Errorf("one was left for this day, %d were granted", ok)
	}
}

func TestACoadminOffersUpToTheCeilingAndNoFurther(t *testing.T) {
	s := newShop(t)
	c := s.coadmin(vaultgen.CoadminRights{Offer: true})
	pack := vaultgen.PackageWrite{ServiceId: s.service, Title: "Change the orders", Rights: level("2"), MaxHours: 72}
	done, err := s.v.AddPackage(ctx, c, pack)
	if err != nil {
		t.Fatalf("up to the ceiling: %v", err)
	}
	list, _ := s.v.ListPackages(ctx, s.aipm)
	if len(list) != 2 || list[1].CreatedBy != "Night shift (co-admin)" {
		t.Fatalf("offered: %+v", list)
	}
	pack.Rights = level("3")
	_, err = s.v.ChangePackage(ctx, c, done.Id, pack)
	refused(t, "above it", err, 409, "ceiling")
	r := s.ask(1)
	_, err = s.v.Approve(ctx, c, r.Id, vaultgen.Approve{})
	refused(t, "granting with the right to offer", err, 403, "grant")
	if _, err = s.v.RemovePackage(ctx, c, done.Id); err != nil {
		t.Errorf("taking its offer back: %v", err)
	}
}

func TestWhatNoCoadminCanDo(t *testing.T) {
	s := newShop(t)
	c := s.coadmin(vaultgen.CoadminRights{Offer: true, AddServices: true, Grant: &vaultgen.GrantRight{Clients: []string{"*"}, Projects: []string{"*"}, Services: []string{"*"}, MaxHours: 72, PerDay: 100}})
	asked := len(s.fake.seen)
	for name, do := range map[string]func() error{
		"raise a ceiling": func() error {
			_, err := s.v.ChangeService(ctx, c, s.service, vaultgen.ServiceChange{Ceiling: &vaultgen.Ceiling{Rights: level("3"), MaxHours: 999}})
			return err
		},
		"change an admin login": func() error {
			_, err := s.v.ChangeService(ctx, c, s.service, vaultgen.ServiceChange{Login: &vaultgen.Values{"user": "x", "password": "admin-pass"}})
			return err
		},
		"remove a service": func() error { _, err := s.v.RemoveService(ctx, c, s.service, false); return err },
		"add a service with a ceiling": func() error {
			_, err := s.v.AddService(ctx, c, vaultgen.ServiceAdd{Name: "Mine", Driver: "fake", Address: "x:1", Login: vaultgen.Values{"user": "x", "password": "admin-pass"},
				Ceiling: &vaultgen.Ceiling{Rights: level("3"), MaxHours: 999}})
			return err
		},
		"let in another co-admin": func() error {
			_, err := s.v.AddCoadmin(ctx, c, vaultgen.CoadminWrite{Name: "Friend", Rights: vaultgen.CoadminRights{Offer: true}})
			return err
		},
		"change its own rights": func() error {
			_, err := s.v.ChangeCoadmin(ctx, c, c.ID, vaultgen.CoadminWrite{Name: "Night shift", Rights: c.Rights})
			return err
		},
		"remove a co-admin": func() error { _, err := s.v.RemoveCoadmin(ctx, c, c.ID, false); return err },
		"let in a client":   func() error { _, err := s.v.AddClient(ctx, c, vaultgen.ClientAdd{Name: "x"}); return err },
		"remove a client":   func() error { _, err := s.v.RemoveClient(ctx, c, s.aipm.ID, false); return err },
		"lock the vault":    func() error { return s.v.Lock(ctx, c) },
	} {
		err := do()
		refused(t, name, err, 403, "only the owner")
	}
	if len(s.fake.seen) != asked {
		t.Error("the vault has tried a login that somebody gave it who may not")
	}
	// It can put a login in; what can be had there is up to the owner.
	done, err := s.v.AddService(ctx, c, vaultgen.ServiceAdd{Name: "Mine", Driver: "fake", Address: "x:1", Login: vaultgen.Values{"user": "x", "password": "admin-pass"}})
	if err != nil {
		t.Fatalf("add a service: %v", err)
	}
	_, err = s.v.AddPackage(ctx, c, vaultgen.PackageWrite{ServiceId: done.Id, Title: "All of it", Rights: level("1"), MaxHours: 1})
	refused(t, "offering there before the owner has set a ceiling", err, 409, "ceiling")
}

func TestTakingTheKeyOfACoadminAway(t *testing.T) {
	s := newShop(t)
	done := s.confirmed(s.v.AddCoadmin(ctx, s.owner, vaultgen.CoadminWrite{Name: "Night shift", Rights: vaultgen.CoadminRights{
		Grant: &vaultgen.GrantRight{Clients: []string{"*"}, Projects: []string{"*"}, Services: []string{"*"}, MaxHours: 72, PerDay: 100}}}))
	night := s.let(done)
	mine := s.granted(10)
	r := s.ask(10)
	its, err := s.v.Approve(ctx, night, r.Id, vaultgen.Approve{})
	if err != nil {
		t.Fatal(err)
	}
	if list, _ := s.v.ListCoadmins(ctx, s.owner); len(list) != 1 || list[0].GrantedToday != 1 {
		t.Errorf("the list: %+v", list)
	}
	if _, err := s.v.RemoveCoadmin(ctx, s.owner, night.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.v.Key(ctx, *done.Key); ok {
		t.Error("its key still works")
	}
	if got := s.access(its.Id).State; got != vaultgen.AccessEnded {
		t.Errorf("what it granted: %s", got)
	}
	if got := s.access(mine.Id).State; got != vaultgen.AccessActive {
		t.Errorf("what the owner granted stays: %s", got)
	}
	// A caller that was let in a moment ago and is removed now does not get through either.
	r = s.ask(1)
	_, err = s.v.Approve(ctx, night, r.Id, vaultgen.Approve{})
	refused(t, "with the key that was taken away", err, 403, "taken away")
}

func TestTheRightsOfACoadminReadAsSentences(t *testing.T) {
	s := newShop(t)
	_, err := s.v.AddCoadmin(ctx, s.owner, vaultgen.CoadminWrite{Name: "Night\nshift", Rights: vaultgen.CoadminRights{Offer: true,
		Grant: &vaultgen.GrantRight{Clients: []string{"*"}, Projects: []string{"0x995"}, Services: []string{s.service}, MaxHours: 4, PerDay: 2}}})
	c := s.confirmation(err)
	text := c.Summary
	for _, d := range c.Details {
		text += "\n" + d.Label + ": " + d.Text
	}
	for _, want := range []string{"Let in the co-admin “Night shift”", "without you", "ceiling", "0x995", "Main database", "4 hours", "2 a day"} {
		if !strings.Contains(text, want) {
			t.Errorf("%q is missing in:\n%s", want, text)
		}
	}
	for name, rights := range map[string]vaultgen.CoadminRights{
		"nothing at all":  {},
		"no project":      {Grant: &vaultgen.GrantRight{Services: []string{"*"}, MaxHours: 1, PerDay: 1}},
		"no such service": {Grant: &vaultgen.GrantRight{Clients: []string{"*"}, Projects: []string{"*"}, Services: []string{"srv_none"}, MaxHours: 1, PerDay: 1}},
		"too many":        {Grant: &vaultgen.GrantRight{Clients: []string{"*"}, Projects: []string{"*"}, Services: []string{"*"}, MaxHours: 1, PerDay: 1001}},
		"no time":         {Grant: &vaultgen.GrantRight{Clients: []string{"*"}, Projects: []string{"*"}, Services: []string{"*"}, PerDay: 1}},
	} {
		_, err := s.v.AddCoadmin(ctx, s.owner, vaultgen.CoadminWrite{Name: "X", Rights: rights})
		refused(t, name, err, 400, "")
	}
}

func TestACoadminIsToldWhatItMayDoAndWhatItMayGrant(t *testing.T) {
	s := newShop(t)
	night := s.coadmin(vaultgen.CoadminRights{Grant: &vaultgen.GrantRight{Clients: []string{"*"}, Projects: []string{"0x995"}, Services: []string{s.service}, MaxHours: 4, PerDay: 1}})
	me, err := s.v.Me(ctx, night)
	if err != nil || me.May == nil || !strings.Contains(strings.Join(*me.May, "\n"), "4 hours") || me.GrantedToday == nil || *me.GrantedToday != 0 {
		t.Fatalf("%+v %v", me, err)
	}
	if owner, err := s.v.Me(ctx, s.owner); err != nil || owner.May != nil || owner.GrantedToday != nil {
		t.Errorf("the owner has no such limits: %+v %v", owner, err)
	}

	mine := s.ask(12)
	other, err := s.v.Ask(ctx, s.aipm, vaultgen.Ask{Project: vaultgen.Project{Handle: "0x111", Name: "Blog"}, PackageId: s.pack, Hours: 1, Reason: "Me too", Recipient: s.prog.key()})
	if err != nil {
		t.Fatal(err)
	}
	barred := func(c Caller) map[string]*string {
		t.Helper()
		list, err := s.v.ListRequests(ctx, c, "", "")
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]*string{}
		for _, r := range list {
			out[r.Id] = r.Barred
		}
		return out
	}
	got := barred(night)
	if got[mine.Id] != nil {
		t.Errorf("it may grant this one for a shorter time: %s", *got[mine.Id])
	}
	if got[other.Id] == nil || !strings.Contains(*got[other.Id], "0x111") {
		t.Errorf("and not one of another project: %v", got[other.Id])
	}
	for id, why := range barred(s.owner) {
		if why != nil {
			t.Errorf("the owner is told %q about %s", *why, id)
		}
	}
	if _, err := s.v.Approve(ctx, night, mine.Id, vaultgen.Approve{Hours: ptr(4)}); err != nil {
		t.Fatal(err)
	}
	next := s.ask(1)
	got = barred(night)
	if got[next.Id] == nil || !strings.Contains(*got[next.Id], "1 a day") {
		t.Errorf("nothing more on this day: %v", got[next.Id])
	}
	if got[mine.Id] != nil {
		t.Errorf("nothing is said about one that was answered: %s", *got[mine.Id])
	}
	if me, _ = s.v.Me(ctx, night); *me.GrantedToday != 1 {
		t.Errorf("granted today: %d", *me.GrantedToday)
	}
}

func TestNobodyIsCalledAsTheVaultCallsOthers(t *testing.T) {
	s := newShop(t)
	id := s.confirmed(s.v.AddCoadmin(ctx, s.owner, vaultgen.CoadminWrite{Name: "Night shift", Rights: everything()})).Id
	for _, name := range []string{"owner", " Owner ", "human", "Standing approval", "time"} {
		_, err := s.v.AddCoadmin(ctx, s.owner, vaultgen.CoadminWrite{Name: name, Rights: everything()})
		refused(t, "a co-admin called "+name, err, 400, "somebody else")
		_, err = s.v.ChangeCoadmin(ctx, s.owner, id, vaultgen.CoadminWrite{Name: name, Rights: everything()})
		refused(t, "a co-admin that is to be called "+name, err, 400, "somebody else")
		_, err = s.v.AddClient(ctx, s.owner, vaultgen.ClientAdd{Name: name})
		refused(t, "an AIPM server called "+name, err, 400, "somebody else")
	}
}

func TestANameCarriesNothingUnseen(t *testing.T) {
	// U+009B begins a command of the terminal, just as ESC [ does; U+202E turns the line around.
	got, err := title("the name", "Web\u009b2J\u202e shop\u200b\x1b", 80)
	if err != nil || got != "Web 2J shop" {
		t.Errorf("%q %v", got, err)
	}
}

// Whoever may only offer must not be able to push out of the log what somebody else did.
func TestACoadminDoesNotEmptyTheLog(t *testing.T) {
	s := newShop(t)
	night := s.coadmin(vaultgen.CoadminRights{Offer: true, AddServices: true})
	s.granted(5)
	offer := vaultgen.PackageWrite{ServiceId: s.service, Title: "x", Rights: level("1"), MaxHours: 1}
	var last string
	for i := range mostOffers {
		var done vaultgen.Done
		var err error
		if i%2 == 0 {
			done, err = s.v.AddPackage(ctx, night, offer)
			last = done.Id
		} else {
			_, err = s.v.ChangePackage(ctx, night, last, offer)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := s.v.AddPackage(ctx, night, offer)
	refused(t, "one more offer", err, 403, "100 things a day")
	_, err = s.v.ChangePackage(ctx, night, last, offer)
	refused(t, "one more change", err, 403, "100 things a day")
	seen := len(s.fake.seen)
	_, err = s.v.AddService(ctx, night, vaultgen.ServiceAdd{Name: "Another", Driver: "fake", Address: "db2.example.com:3306", Login: vaultgen.Values{"user": "a", "password": "admin-pass"}})
	refused(t, "a service", err, 403, "100 things a day")
	if len(s.fake.seen) != seen {
		t.Error("it was tried all the same")
	}
	if _, err = s.v.RemovePackage(ctx, night, last); err != nil {
		t.Errorf("taking back is not counted: %v", err)
	}
	if _, err := s.v.AddPackage(ctx, s.owner, offer); err != nil && s.confirmation(err).Id == "" {
		t.Errorf("the owner: %v", err)
	}
	s.clock.advance(25 * time.Hour)
	if _, err = s.v.AddPackage(ctx, night, offer); err != nil {
		t.Errorf("the next day: %v", err)
	}

	_ = s.v.mention(func(c *change) error { // years later
		for range 2 * mostEntries {
			c.add(vaultgen.LogEntry{Action: "package.add", Summary: "“x” is offered"})
		}
		return nil
	})
	got := 0
	for _, e := range s.v.state.Log {
		if strings.Contains(e.Summary, "“Web shop” got") {
			got++
		}
	}
	if got != 1 || len(s.v.state.Log) > mostEntries+mostEntries/10 {
		t.Errorf("of %d lines, %d say who got what", len(s.v.state.Log), got)
	}
	if _, err := s.v.RemoveCoadmin(ctx, s.owner, night.ID, false); err != nil || len(s.v.state.Grants) != 0 {
		t.Errorf("what is counted goes with it: %v %v", s.v.state.Grants, err)
	}
}
