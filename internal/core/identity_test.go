package core

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/7c/aipm/internal/api/gen"
)

// A project is its id (written in AIPM.conf); where it lives is a detail that follows it.

const (
	oldHome = "mia@oldmac:/Users/mia/code/shop"
	newPath = "/Volumes/disk/shop"
)

func ensureAt(t *testing.T, s *Service, in gen.ProjectEnsure) gen.ProjectEnsureResult {
	t.Helper()
	res, err := s.EnsureProject(ctx, in, "")
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func hereOnNewMac(project string) gen.ProjectEnsure {
	return gen.ProjectEnsure{Project: ptr(project), Path: ptr(newPath), Host: ptr("newmac"), User: ptr("mia")}
}

func eventsOfType(t *testing.T, s *Service, project, typ string) []gen.Event {
	t.Helper()
	all, err := s.ListEvents(ctx, project, 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	var out []gen.Event
	for _, e := range all {
		if e.Type == typ {
			out = append(out, e)
		}
	}
	return out
}

func TestAProjectNamedByItsIDIsFoundWhereverItMoved(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, oldHome)

	// Only looking up does not move it.
	look := hereOnNewMac(p.Id)
	look.Create = ptr(false)
	found := ensureAt(t, s, look)
	if found.Created || found.Project == nil || found.Project.Id != p.Id || found.Project.Location != oldHome || found.MovedFrom != nil {
		t.Fatalf("a lookup by id finds the project and leaves it where it was: %+v", found)
	}

	// Registering it here moves it, and says from where. A handle works as well as the id.
	moved := ensureAt(t, s, hereOnNewMac(p.Handle))
	if moved.Created || moved.Project.Id != p.Id || moved.Project.Location != "mia@newmac:"+newPath {
		t.Fatalf("registering by handle should move the project here: %+v", moved.Project)
	}
	if moved.MovedFrom == nil || *moved.MovedFrom != oldHome {
		t.Fatalf("moved_from = %v, want %s", moved.MovedFrom, oldHome)
	}
	events := eventsOfType(t, s, p.Handle, "project.moved")
	if len(events) != 1 || !strings.Contains(events[0].Summary, oldHome) || !strings.Contains(events[0].Summary, newPath) ||
		!strings.Contains(events[0].Summary, p.Name+" ("+p.Handle+")") {
		t.Fatalf("one move event naming the project, old and new place: %+v", events)
	}

	// Registering again from the same place is not another move.
	again := ensureAt(t, s, hereOnNewMac(p.Id))
	if again.MovedFrom != nil || len(eventsOfType(t, s, p.Handle, "project.moved")) != 1 {
		t.Fatalf("no second move: %+v", again)
	}

	// The old place no longer belongs to it; the new one does, subdirectories included.
	old := ensureAt(t, s, gen.ProjectEnsure{Location: ptr(oldHome), Create: ptr(false)})
	if old.Project != nil {
		t.Fatalf("the old location still finds the project: %+v", old.Project)
	}
	sub := ensureAt(t, s, gen.ProjectEnsure{Path: ptr(newPath + "/web/src"), Host: ptr("newmac"), Create: ptr(false)})
	if sub.Project == nil || sub.Project.Id != p.Id {
		t.Fatalf("a subdirectory of the new place belongs to the project: %+v", sub.Project)
	}
}

func TestAnIDTheServerDoesNotKnowIsNotFound(t *testing.T) {
	s, _ := newTestService(t)
	mustProject(t, s, oldHome)
	for _, create := range []bool{true, false} {
		in := hereOnNewMac("prj_unknown")
		in.Create = ptr(create)
		_, err := s.EnsureProject(ctx, in, "")
		var e *Error
		if !errors.As(err, &e) || e.Status != 404 || !strings.Contains(e.Message, "prj_unknown") {
			t.Fatalf("create=%v: want 404 naming the id, got %v", create, err)
		}
	}
}

func withAPlan(t *testing.T, s *Service, p gen.Project) gen.Project {
	t.Helper()
	if _, err := s.CreatePlan(ctx, p.Handle, samplePlan(), "claude:s1"); err != nil {
		t.Fatal(err)
	}
	return p
}

func wantStatus(t *testing.T, err error, status int, mentions string) {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) || e.Status != status || !strings.Contains(e.Message, mentions) {
		t.Fatalf("want %d mentioning %q, got %v", status, mentions, err)
	}
}

func gone(t *testing.T, s *Service, id string) bool {
	t.Helper()
	_, err := s.projectByRef(ctx, s.db, id)
	return isNotFound(err)
}

func TestNewRegistersAProjectOfItsOwn(t *testing.T) {
	s, _ := newTestService(t)
	shop := withAPlan(t, s, mustProject(t, s, "/opt/shop"))

	// A copy in another directory, AIPM.conf and all, becomes a project of its own.
	copied := ensureAt(t, s, gen.ProjectEnsure{Location: ptr("/opt/shop-copy"), New: ptr(true)})
	if !copied.Created || copied.Project.Id == shop.Id {
		t.Fatalf("new must register another project: %+v", copied.Project)
	}

	// One directory is one project: a directory that holds a project with work in it is refused.
	_, err := s.EnsureProject(ctx, gen.ProjectEnsure{Location: ptr("/opt/shop"), New: ptr(true)}, "")
	wantStatus(t, err, 409, "shop ("+shop.Handle+")")

	_, err = s.EnsureProject(ctx, gen.ProjectEnsure{Location: ptr("/opt/shop"), New: ptr(true), Project: ptr(shop.Id)}, "")
	wantStatus(t, err, 400, "not both")
}

func TestARegistrationTakesOverAnEmptyProjectInItsWay(t *testing.T) {
	s, _ := newTestService(t)
	real := withAPlan(t, s, mustProject(t, s, oldHome))
	// After the move someone ran `aipm project` here before AIPM.conf existed: an empty project.
	stray := mustProject(t, s, "mia@newmac:"+newPath)

	moved := ensureAt(t, s, hereOnNewMac(real.Id))
	if moved.Project.Id != real.Id || moved.Project.Location != "mia@newmac:"+newPath || !gone(t, s, stray.Id) {
		t.Fatalf("the real project should take the place of the empty one: %+v", moved.Project)
	}
	events := eventsOfType(t, s, real.Handle, "project.moved")
	if len(events) != 1 || !strings.Contains(events[0].Summary, stray.Name+" ("+stray.Handle+")") {
		t.Fatalf("the move should say which empty project it removed: %+v", events)
	}

	// A project with work in it is never removed to make room.
	other := withAPlan(t, s, mustProject(t, s, "mia@newmac:/Volumes/disk/other"))
	in := hereOnNewMac(real.Id)
	in.Path = ptr("/Volumes/disk/other")
	_, err := s.EnsureProject(ctx, in, "")
	wantStatus(t, err, 409, other.Name+" ("+other.Handle+")")
	if gone(t, s, other.Id) {
		t.Fatal("a project with a plan was removed")
	}

	// new in place of an empty registration works the same way.
	empty := mustProject(t, s, "/opt/empty")
	fresh := ensureAt(t, s, gen.ProjectEnsure{Location: ptr("/opt/empty"), New: ptr(true), Name: ptr("fresh")})
	if !fresh.Created || fresh.Project.Name != "fresh" || !gone(t, s, empty.Id) {
		t.Fatalf("new should replace an empty registration: %+v", fresh.Project)
	}
}

func TestSessionsAlreadyRunningInTheNewPlaceJoinAMovedProject(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, oldHome)
	native := map[string]any{"hook_event_name": "SessionStart", "session_id": "s9", "cwd": newPath + "/web"}
	if _, err := s.HandleHook(ctx, "claude", gen.HookRequest{Native: native,
		Ctx: gen.HookContext{Cwd: newPath + "/web", Root: ptr(newPath), Host: ptr("newmac"), User: ptr("mia")}}); err != nil {
		t.Fatal(err)
	}
	if sess := sessionOf(t, s, "claude:s9"); sess.ProjectId != nil {
		t.Fatalf("before the move the session belongs to no project: %+v", sess)
	}
	ensureAt(t, s, hereOnNewMac(p.Id))
	if sess := sessionOf(t, s, "claude:s9"); sess.ProjectId == nil || *sess.ProjectId != p.Id {
		t.Fatalf("after the move the session joins the project: %+v", sess)
	}
}

func TestAHookCarryingAnIDJoinsThatProjectWhereverItRuns(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, oldHome)
	shop := mustProject(t, s, "/opt/shop")
	send := func(session, cwd, project string) {
		t.Helper()
		native := map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": session, "cwd": cwd}
		hc := gen.HookContext{Cwd: cwd, Root: ptr(cwd), Host: ptr("testhost"), User: ptr("mia")}
		if project != "" {
			hc.Project = ptr(project)
		}
		if _, err := s.HandleHook(ctx, "claude", gen.HookRequest{Native: native, Ctx: hc}); err != nil {
			t.Fatal(err)
		}
	}

	send("s1", "/somewhere/else", p.Id)
	if sess := sessionOf(t, s, "claude:s1"); sess.ProjectId == nil || *sess.ProjectId != p.Id {
		t.Fatalf("the id in the hook decides the project: %+v", sess)
	}
	// A hook never moves the project: only registering does.
	if got := ensureAt(t, s, gen.ProjectEnsure{Project: ptr(p.Id), Path: ptr("/x"), Create: ptr(false)}); got.Project.Location != oldHome {
		t.Fatalf("a hook moved the project to %s", got.Project.Location)
	}

	// The id wins over the location; an id nobody knows falls back to the location, without an error.
	send("s2", "/opt/shop/api", p.Id)
	if sess := sessionOf(t, s, "claude:s2"); sess.ProjectId == nil || *sess.ProjectId != p.Id {
		t.Fatalf("the id beats the location: %+v", sess)
	}
	send("s3", "/opt/shop/api", "prj_unknown")
	if sess := sessionOf(t, s, "claude:s3"); sess.ProjectId == nil || *sess.ProjectId != shop.Id {
		t.Fatalf("an unknown id falls back to the location: %+v", sess)
	}
}

func TestAMoveIsNewsInTheCatchup(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, oldHome)
	if _, err := s.MarkCaughtUp(ctx, nil); err != nil {
		t.Fatal(err)
	}
	ensureAt(t, s, hereOnNewMac(p.Id))
	if c := catchup(t, s); len(c.Projects) != 1 {
		t.Fatalf("a moved project is news: %+v", c)
	}
}

func sessionOf(t *testing.T, s *Service, id string) gen.Session {
	t.Helper()
	all, err := s.ListSessions(ctx, "", true)
	if err != nil {
		t.Fatal(err)
	}
	for _, sess := range all {
		if sess.Id == id {
			return sess
		}
	}
	t.Fatalf("no session %s", id)
	return gen.Session{}
}

// The name is for the human to read. An agent may correct it, and the human sees that it did.
func TestAnAgentRenamesAProject(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, oldHome)
	agent := Caller{Session: "claude:s1"}

	got, err := s.RenameProject(ctx, p.Handle, "  Shop  for\tshoes ", agent)
	if err != nil || got.Name != "Shop for shoes" || got.Id != p.Id || got.Handle != p.Handle || got.Location != p.Location {
		t.Fatalf("renamed: %+v %v", got, err)
	}
	events := eventsOfType(t, s, p.Handle, "project.renamed")
	if len(events) != 1 || events[0].Actor != "claude:s1" || !strings.Contains(events[0].Summary, p.Name) ||
		!strings.Contains(events[0].Summary, "Shop for shoes ("+p.Handle+")") {
		t.Fatalf("one event that says who, the old and the new name: %+v", events)
	}
	if !newsTypes["project.renamed"] {
		t.Error("a new name should be in the catch-up: the human looks for the old one")
	}

	// The same name again is no news.
	if got, err = s.RenameProject(ctx, p.Id, "Shop for shoes", agent); err != nil || got.Name != "Shop for shoes" {
		t.Fatalf("the same name: %+v %v", got, err)
	}
	if n := len(eventsOfType(t, s, p.Handle, "project.renamed")); n != 1 {
		t.Errorf("%d events after naming it the same again", n)
	}

	for _, bad := range []string{"", " \n ", strings.Repeat("é", 81), "Shop\x1b[31m", "Shop\u202egnp"} {
		if _, err := s.RenameProject(ctx, p.Handle, bad, agent); err == nil {
			t.Errorf("%q was taken as a name", bad)
		}
	}
	if _, err := s.RenameProject(ctx, p.Handle, strings.Repeat("é", 80), Caller{Human: true, Session: "claude:s1"}); err != nil {
		t.Errorf("80 characters: %v", err)
	}
	if events = eventsOfType(t, s, p.Handle, "project.renamed"); len(events) != 2 || !slices.ContainsFunc(events, func(e gen.Event) bool { return e.Actor == "human" }) {
		t.Errorf("the human's own renaming is the human's: %+v", events)
	}
	if _, err := s.RenameProject(ctx, "0xfffff", "Nowhere", agent); !isNotFound(err) {
		t.Errorf("an unknown project: %v", err)
	}
}
