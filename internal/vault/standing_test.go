package vault

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/vault/driver"
)

// lasting is what the owner allows from now on, for the project that ask asks for.
func (s *shop) lasting() vaultgen.StandingAdd {
	return vaultgen.StandingAdd{ClientId: s.aipm.ID, Project: vaultgen.Project{Handle: "0x995", Name: "Web shop"}, PackageId: s.pack, MaxHours: 4, PerDay: 3, Days: 30}
}

func (s *shop) stands(in vaultgen.StandingAdd) string {
	s.t.Helper()
	id := s.confirmed(s.v.AddStanding(ctx, s.owner, in)).Id
	s.v.granting.Wait()
	return id
}

func (s *shop) standing() []vaultgen.Standing {
	s.t.Helper()
	all, err := s.v.ListStanding(ctx, s.owner)
	if err != nil {
		s.t.Fatal(err)
	}
	return all
}

// asks asks as others may, and waits until what comes of it is there.
func (s *shop) asks(c Caller, change func(*vaultgen.Ask)) vaultgen.Request {
	s.t.Helper()
	in := vaultgen.Ask{Project: vaultgen.Project{Handle: "0x995", Name: "Web shop"}, PackageId: s.pack, Hours: 4, Reason: "Test the order import", Recipient: s.prog.key()}
	if change != nil {
		change(&in)
	}
	r, err := s.v.Ask(ctx, c, in)
	if err != nil {
		s.t.Fatal(err)
	}
	s.v.granting.Wait()
	return r
}

func (s *shop) waits(what string, r vaultgen.Request) {
	s.t.Helper()
	s.v.granting.Wait()
	if now, err := s.v.GetRequest(ctx, s.owner, r.Id); err != nil || now.Status != vaultgen.RequestWaiting {
		s.t.Errorf("%s: it should wait for the owner: %+v %v", what, now, err)
	}
}

func (s *shop) isGranted(what string, r vaultgen.Request) vaultgen.Access {
	s.t.Helper()
	s.v.granting.Wait()
	now, err := s.v.GetRequest(ctx, s.owner, r.Id)
	if err != nil || now.Status != vaultgen.RequestApproved || now.AccessId == nil || deref(now.AnsweredBy, "") != "standing approval" {
		s.t.Fatalf("%s: it should be granted: %+v %v", what, now, err)
	}
	a := s.access(*now.AccessId)
	if a.State != vaultgen.AccessActive || a.GrantedBy != "standing approval" {
		s.t.Errorf("%s: %+v", what, a)
	}
	return a
}

func TestAStandingApprovalGrantsWithoutTheOwner(t *testing.T) {
	s := newShop(t)
	before := s.ask(4)
	in := s.lasting()
	_, err := s.v.AddStanding(ctx, s.owner, in)
	c := s.confirmation(err)
	if !strings.Contains(c.Summary, "without asking you") || !strings.Contains(c.Summary, "4 hours") || !strings.Contains(c.Summary, "3 times a day") || !strings.Contains(c.Summary, "30 days") {
		t.Errorf("the owner reads: %s", c.Summary)
	}
	for label, says := range map[string]string{"It gets": "Level 1", "On": "Main database, db1.example.com:3306", "Project": "Web shop (0x995) of AIPM", "Package": "Read the orders", "Asked from": "any machine", "Keep in mind": "AIPM"} {
		if got := detail(c, label); !strings.Contains(got, says) {
			t.Errorf("%s: %q, want %q", label, got, says)
		}
	}
	s.waits("before it was confirmed", before)
	if len(s.standing()) != 0 {
		t.Error("it holds before it was confirmed")
	}

	id := s.stands(in)
	s.isGranted("what waited already", before)
	r := s.asks(s.aipm, nil)
	if r.Status != vaultgen.RequestApproved {
		t.Errorf("the project is told at once: %+v", r)
	}
	a := s.isGranted("what is asked for afterwards", r)
	if left := a.EndsAt.Sub(s.clock.t); left != 4*time.Hour {
		t.Errorf("for as long as it asked: %v", left)
	}
	if got := s.prog.open(t, s.sealedFor(a.Id)); got["user"] != a.Account {
		t.Errorf("its login: %v", got)
	}
	if log, _ := s.v.Log(ctx, s.owner, 0, 1); log[0].By != "standing approval" || s.says("without asking") != 1 || s.says("“Web shop” got “Read the orders” on “Main database” for 4 hours") != 2 {
		t.Error("the log does not say what happened")
	}
	all := s.standing()
	if len(all) != 1 || all[0].Id != id || all[0].GrantedToday != 2 || all[0].Project.Handle != "0x995" || all[0].ClientName != "AIPM" || all[0].ServiceName != "Main database" ||
		all[0].Gives[0] != "Level 1" || all[0].MaxHours != 4 || all[0].PerDay != 3 || !all[0].EndsAt.Equal(s.clock.t.Add(30*24*time.Hour)) || all[0].Problem != nil {
		t.Errorf("the owner sees: %+v", all)
	}
	s.clock.advance(5 * time.Hour)
	s.tick()
	if s.fake.count() != 0 {
		t.Error("the accounts are not removed when their time is up")
	}
}

func TestWhatAStandingApprovalDoesNotGrant(t *testing.T) {
	s := newShop(t)
	other := s.confirmed(s.v.AddPackage(ctx, s.owner, vaultgen.PackageWrite{ServiceId: s.service, Title: "Change the orders", Rights: level("2"), MaxHours: 48})).Id
	alike := s.confirmed(s.v.AddPackage(ctx, s.owner, vaultgen.PackageWrite{ServiceId: s.service, Title: "Read them all", Rights: level("1"), MaxHours: 48})).Id
	second := s.let(s.confirmed(s.v.AddClient(ctx, s.owner, vaultgen.ClientAdd{Name: "Office"})))
	in := s.lasting()
	in.AskedFrom, in.PerDay = ptr("oldmac"), 2
	s.stands(in)
	from := func(machine string) func(*vaultgen.Ask) {
		return func(a *vaultgen.Ask) { a.AskedFrom = ptr(machine) }
	}
	s.waits("from no machine", s.asks(s.aipm, nil))
	s.waits("from another machine", s.asks(s.aipm, from("newmac")))
	s.waits("from another AIPM server", s.asks(second, from("oldmac")))
	s.waits("for longer", s.asks(s.aipm, func(a *vaultgen.Ask) { a.AskedFrom, a.Hours = ptr("oldmac"), 5 }))
	s.waits("another package", s.asks(s.aipm, func(a *vaultgen.Ask) { a.AskedFrom, a.PackageId = ptr("oldmac"), other }))
	s.waits("another package that gives the same", s.asks(s.aipm, func(a *vaultgen.Ask) { a.AskedFrom, a.PackageId = ptr("oldmac"), alike }))
	s.waits("another project", s.asks(s.aipm, func(a *vaultgen.Ask) { a.AskedFrom, a.Project.Handle = ptr("oldmac"), "0x111" }))
	s.isGranted("this one", s.asks(s.aipm, from("oldmac")))
	s.isGranted("under another name", s.asks(s.aipm, func(a *vaultgen.Ask) { a.AskedFrom, a.Project.Name = ptr("oldmac"), "Shop" }))
	third := s.asks(s.aipm, from("oldmac"))
	s.waits("a third one on the same day", third)

	// The owner, who thinks that this is approved, reads why it is not.
	long := s.asks(s.aipm, func(a *vaultgen.Ask) { a.AskedFrom, a.Hours = ptr("oldmac"), 5 })
	for id, says := range map[string]string{third.Id: "it grants 2 a day, and has done so", long.Id: "for 4 hours at most", s.asks(s.aipm, from("newmac")).Id: "only when it is asked from oldmac", s.asks(second, from("oldmac")).Id: ""} {
		if r, err := s.v.GetRequest(ctx, s.owner, id); err != nil || !strings.Contains(deref(r.BeyondStanding, ""), says) || (says == "") != (r.BeyondStanding == nil) {
			t.Errorf("want %q, got %q %v", says, deref(r.BeyondStanding, ""), err)
		}
	}
	if r, _ := s.v.GetRequest(ctx, s.aipm, third.Id); r.BeyondStanding != nil {
		t.Error("this is for the owner alone")
	}
	s.clock.advance(25 * time.Hour)
	s.tick()
	s.isGranted("on the next day", third)
	if r, _ := s.v.GetRequest(ctx, s.owner, third.Id); r.BeyondStanding != nil {
		t.Errorf("it is granted: %s", *r.BeyondStanding)
	}
}

func TestWhoMayGiveAStandingApproval(t *testing.T) {
	s := newShop(t)
	night := s.coadmin(everything())
	id := s.stands(s.lasting())
	for who, c := range map[string]Caller{"a co-admin": night, "an AIPM server": s.aipm, "nobody": {Role: vaultgen.RoleNone}} {
		_, err := s.v.AddStanding(ctx, c, s.lasting())
		refused(t, who+" gives one", err, 403, "only the owner")
		_, err = s.v.RemoveStanding(ctx, c, id, false)
		refused(t, who+" takes one back", err, 403, "only the owner")
	}
	if all, err := s.v.ListStanding(ctx, night); err != nil || len(all) != 1 {
		t.Errorf("a co-admin sees what is granted without it: %+v %v", all, err)
	}
	_, err := s.v.ListStanding(ctx, s.aipm)
	refused(t, "an AIPM server looks", err, 403, "")

	was := s.pack
	s.byHand()
	byHand := s.pack
	s.pack = was
	for says, change := range map[string]func(*vaultgen.StandingAdd){
		"at most":        func(a *vaultgen.StandingAdd) { a.MaxHours = 49 },
		"for how long":   func(a *vaultgen.StandingAdd) { a.MaxHours = 0 },
		"how many":       func(a *vaultgen.StandingAdd) { a.PerDay = 0 },
		"how many ":      func(a *vaultgen.StandingAdd) { a.PerDay = 101 },
		"how many days":  func(a *vaultgen.StandingAdd) { a.Days = 0 },
		"how many days ": func(a *vaultgen.StandingAdd) { a.Days = 367 },
		"which project":  func(a *vaultgen.StandingAdd) { a.Project.Handle = "*" },
		"the name":       func(a *vaultgen.StandingAdd) { a.Project.Name = " " },
		"longer than":    func(a *vaultgen.StandingAdd) { a.AskedFrom = ptr(strings.Repeat("x", 101)) },
		"no AIPM server": func(a *vaultgen.StandingAdd) { a.ClientId = night.ID },
		"no such pack":   func(a *vaultgen.StandingAdd) { a.PackageId = "pkg_1" },
		"by hand":        func(a *vaultgen.StandingAdd) { a.PackageId = byHand },
	} {
		in := s.lasting()
		change(&in)
		_, err := s.v.AddStanding(ctx, s.owner, in)
		if e := (*Error)(nil); !errors.As(err, &e) || !strings.Contains(e.Message, strings.TrimSpace(says)) {
			t.Errorf("want %q, got %v", says, err)
		}
	}
}

func TestTakingAStandingApprovalBack(t *testing.T) {
	s := newShop(t)
	id := s.stands(s.lasting())
	open := s.isGranted("while it holds", s.asks(s.aipm, nil))
	if _, err := s.v.RemoveStanding(ctx, s.owner, id, false); err != nil {
		t.Fatal(err)
	}
	s.waits("afterwards", s.asks(s.aipm, nil))
	if len(s.standing()) != 0 || len(s.v.state.Grants) != 0 || s.access(open.Id).State != vaultgen.AccessActive {
		t.Error("it is gone, and what is open stays open")
	}
	_, err := s.v.RemoveStanding(ctx, s.owner, id, false)
	refused(t, "once more", err, 404, "no such standing approval")

	id = s.stands(s.lasting()) // it grants what waits as well
	if s.fake.count() != 2 {
		t.Fatalf("%d accounts", s.fake.count())
	}
	if _, err := s.v.RemoveStanding(ctx, s.owner, id, true); err != nil {
		t.Fatal(err)
	}
	if s.fake.count() != 1 || !s.has(open.Account) {
		t.Error("only what this one granted ends with it")
	}
}

// Every way in which what the owner has agreed to is not there any more.
func TestWhatEndsAStandingApproval(t *testing.T) {
	for what, end := range map[string]func(s *shop){
		"the package changes": func(s *shop) {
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
		"the service is removed": func(s *shop) { s.confirmed(s.v.RemoveService(ctx, s.owner, s.service, false)) },
		"the AIPM server is removed": func(s *shop) {
			if _, err := s.v.RemoveClient(ctx, s.owner, s.aipm.ID, false); err != nil {
				s.t.Fatal(err)
			}
		},
		"its time is up": func(s *shop) { s.clock.advance(30 * 24 * time.Hour); s.tick() },
	} {
		t.Run(what, func(t *testing.T) {
			s := newShop(t)
			s.stands(s.lasting())
			end(s)
			s.everywhere(func(when string) {
				if len(s.standing()) != 0 {
					t.Errorf("%s: it still holds", when)
				}
			})
			if s.says("standing approval of “Web shop” for “Read the orders”") == 0 {
				t.Error("the log does not say that it ended")
			}
			if strings.Contains(what, "AIPM") || strings.Contains(what, "removed") {
				return
			}
			s.aipm, _ = s.v.Key(ctx, s.aipmKey)
			s.waits("afterwards", s.asks(s.aipm, nil))
		})
	}
}

func TestANewStandingApprovalTakesThePlaceOfTheOldOne(t *testing.T) {
	s := newShop(t)
	in := s.lasting()
	if _, err := s.v.AddStanding(ctx, s.owner, in); detail(s.confirmation(err), "Instead of") != "" {
		t.Error("there is none yet")
	}
	s.stands(in)
	in.MaxHours = 8
	if _, err := s.v.AddStanding(ctx, s.owner, in); !strings.Contains(detail(s.confirmation(err), "Instead of"), "for 4 hours at most, 3 times a day at most, until ") {
		t.Error("the owner does not see what this takes the place of")
	}
	id := s.stands(in)
	if all := s.standing(); len(all) != 1 || all[0].Id != id || all[0].MaxHours != 8 {
		t.Errorf("%+v", all)
	}
	in.AskedFrom = ptr("oldmac")
	s.stands(in)
	in.Project.Handle = "0x111"
	s.stands(in)
	if all := s.standing(); len(all) != 3 {
		t.Errorf("for another machine or project it is another one: %+v", all)
	}
}

func TestTheCeilingHoldsForStandingApprovalsToo(t *testing.T) {
	s := newShop(t)
	s.pack = s.confirmed(s.v.AddPackage(ctx, s.owner, vaultgen.PackageWrite{ServiceId: s.service, Title: "Change the orders", Rights: level("2"), MaxHours: 48})).Id
	s.stands(s.lasting())
	s.confirmed(s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Ceiling: &vaultgen.Ceiling{Rights: level("2"), MaxHours: 2}}))
	if all := s.standing(); len(all) != 1 || all[0].Problem != nil {
		t.Errorf("for two hours it still grants: %+v", all)
	}
	r, err := s.v.Ask(ctx, s.aipm, vaultgen.Ask{Project: vaultgen.Project{Handle: "0x995", Name: "Web shop"}, PackageId: s.pack, Hours: 4, Reason: "Test", Recipient: s.prog.key()})
	refused(t, "above the ceiling", err, 409, "ceiling")
	s.confirmed(s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Ceiling: &vaultgen.Ceiling{Rights: level("1"), MaxHours: 72}}))
	if all := s.standing(); len(all) != 1 || !strings.Contains(deref(all[0].Problem, ""), "ceiling") {
		t.Errorf("the owner sees why it grants nothing: %+v %+v", all, r)
	}
}

func TestStandingApprovalsWhileTheVaultIsLocked(t *testing.T) {
	s := newShop(t)
	s.stands(s.lasting())
	s.lock()
	r := s.asks(s.aipm, nil)
	s.tick()
	s.waits("while it is locked", r)
	s.unlock()
	s.tick()
	s.isGranted("after it was opened", r)

	s.lock()
	r = s.asks(s.aipm, nil)
	s.restarted()
	s.tick()
	s.unlock()
	s.tick()
	s.isGranted("after a start, when it was opened", r)
	if all := s.standing(); len(all) != 1 || all[0].GrantedToday != 2 {
		t.Errorf("what was granted counts over a start: %+v", all)
	}

	s.lock()
	if _, err := s.v.RemoveStanding(ctx, s.owner, s.standing()[0].Id, false); err != nil {
		t.Fatal(err)
	}
	r = s.asks(s.aipm, nil)
	s.restarted()
	s.unlock()
	s.tick()
	s.waits("taken back while it was locked, and started again", r)
}

func TestAServiceThatDoesNotAnswerHoldsUpNoStandingApproval(t *testing.T) {
	s := newShop(t)
	s.stands(s.lasting())
	hold := make(chan struct{})
	s.fake.onCreate = func() { <-hold }
	began := time.Now()
	in := vaultgen.Ask{Project: vaultgen.Project{Handle: "0x995", Name: "Web shop"}, PackageId: s.pack, Hours: 4, Reason: "Test", Recipient: s.prog.key()}
	r, err := s.v.Ask(ctx, s.aipm, in)
	if err != nil || r.Status != vaultgen.RequestApproved || time.Since(began) > time.Second {
		t.Errorf("whoever asks does not wait for the account: %+v %v", r, err)
	}
	if a := s.access(*r.AccessId); a.State != vaultgen.AccessMaking {
		t.Errorf("%+v", a)
	}
	close(hold)
	s.isGranted("then", r)

	s.fake.onCreate, s.fake.down = nil, errDown
	r = s.asks(s.aipm, nil)
	now, _ := s.v.GetRequest(ctx, s.owner, r.Id)
	if now.AccessId == nil || s.access(*now.AccessId).State == vaultgen.AccessActive || !strings.Contains(deref(s.access(*now.AccessId).Problem, ""), "not reachable") {
		t.Errorf("why it could not be made: %+v", now)
	}
}

type fallsOverMaking struct{ *fakeDriver }

func (fallsOverMaking) Create(context.Context, driver.Target, string, driver.Values, time.Time) (driver.Values, error) {
	panic("oh")
}

func TestADriverThatFallsOverWhileAStandingApprovalGrants(t *testing.T) {
	s := newShop(t)
	s.stands(s.lasting())
	s.v.AddDriver(fallsOverMaking{s.fake})
	r := s.asks(s.aipm, nil)
	s.v.AddDriver(s.fake)
	s.tick()
	if now, err := s.v.GetRequest(ctx, s.owner, r.Id); err != nil || now.AccessId == nil || s.access(*now.AccessId).State == vaultgen.AccessActive || s.access(*now.AccessId).State == vaultgen.AccessMaking {
		t.Errorf("the vault goes on, and the access ends: %+v %v", now, err)
	}
}
