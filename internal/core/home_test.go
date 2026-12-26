package core

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// workIn is a hook call of a session that works in root, with the project its AIPM.conf names.
func workIn(t *testing.T, s *Service, event, session, root, conf string) gen.HookResponse {
	t.Helper()
	mode := gen.Sync
	req := gen.HookRequest{Native: map[string]any{"hook_event_name": event, "session_id": session, "cwd": root},
		Ctx: gen.HookContext{Cwd: root, Root: ptr(root), Host: ptr("testhost"), User: ptr("root"), Mode: &mode}}
	if conf != "" {
		req.Ctx.Project = &conf
	}
	res, err := s.HandleHook(ctx, "claude", req)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func acrossProjects(t *testing.T, s *Service, on bool) {
	t.Helper()
	got, err := s.PatchSettings(ctx, gen.SettingsPatch{CrossProject: &on})
	if err != nil || got.CrossProject != on {
		t.Fatalf("cross_project is %v, want %v (%v)", got.CrossProject, on, err)
	}
}

func homeOf(t *testing.T, s *Service, session string) string {
	t.Helper()
	sess, err := s.sessionByID(ctx, s.db, session)
	if err != nil || sess == nil {
		t.Fatalf("session %s: %v", session, err)
	}
	return sess.ProjectID
}

func refusedAs(err error, code string) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == 403 && e.Code == code
}

func TestEveryAgentStaysInItsOwnProject(t *testing.T) {
	s, _ := newTestService(t)
	shop, blog := mustProject(t, s, "root@testhost:/opt/shop"), mustProject(t, s, "root@testhost:/opt/blog")
	workIn(t, s, "SessionStart", "in-shop", "/opt/shop", "")
	workIn(t, s, "SessionStart", "nowhere", "/opt/loose", "")

	for _, c := range []struct {
		name   string
		caller Caller
		target gen.Project
		code   string // "" when it may
	}{
		{"the human", Caller{Human: true}, blog, ""},
		{"a session in its project", Caller{Session: "claude:in-shop"}, shop, ""},
		{"a session in another project", Caller{Session: "claude:in-shop"}, blog, "other_project"},
		{"a session that says it works elsewhere", Caller{Session: "claude:in-shop", Home: blog.Handle}, blog, "other_project"},
		{"no session, home by handle", Caller{Home: strings.ToUpper(shop.Handle)}, shop, ""},
		{"no session, home by id", Caller{Home: shop.Id}, shop, ""},
		{"no session, home by place", Caller{Home: "root@testhost:/opt/shop/web"}, shop, ""},
		{"no session, another project by place", Caller{Home: "root@testhost:/opt/shop"}, blog, "other_project"},
		{"a session the server does not know, home by place", Caller{Session: "claude:new", Home: "root@testhost:/opt/shop"}, blog, "other_project"},
		{"a folder that is no project", Caller{Home: "root@testhost:/opt/loose"}, blog, "other_project"},
		{"a session in a folder that is no project", Caller{Session: "claude:nowhere", Home: "root@testhost:/opt/loose"}, blog, "other_project"},
		{"a home that is not to be read", Caller{Home: "what is this"}, blog, "other_project"},
		{"no word of where it works", Caller{}, shop, "home_unknown"},
		{"an aipm command from before this rule", Caller{Older: true}, blog, ""},
		{"an older command of a known session", Caller{Older: true, Session: "claude:in-shop"}, blog, "other_project"},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := s.MayReach(ctx, c.caller, c.target.Handle)
			if c.code == "" && err != nil || c.code != "" && !refusedAs(err, c.code) {
				t.Errorf("got %v, want %q", err, c.code)
			}
		})
	}
	err := s.MayReach(ctx, Caller{Session: "claude:in-shop"}, blog.Id)
	for _, want := range []string{"blog (" + blog.Handle + ")", "shop (" + shop.Handle + ")", "the human", "Rules"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal should say %q: %v", want, err)
		}
	}
	if err := s.MayReach(ctx, Caller{Session: "claude:in-shop"}, "0xnone"); !isNotFound(err) {
		t.Errorf("a project that does not exist is not found, got %v", err)
	}
}

func TestTheHumanMayAllowWorkAcrossProjects(t *testing.T) {
	s, _ := newTestService(t)
	shop, blog := mustProject(t, s, "root@testhost:/opt/shop"), mustProject(t, s, "root@testhost:/opt/blog")
	workIn(t, s, "SessionStart", "a", "/opt/shop", "")
	agent := Caller{Session: "claude:a"}
	if got, _ := s.GetSettings(ctx); got.CrossProject {
		t.Fatal("work across projects is off until the human turns it on")
	}
	acrossProjects(t, s, true)
	for _, c := range []Caller{agent, {}, {Home: shop.Id}} {
		if err := s.MayReach(ctx, c, blog.Handle); err != nil {
			t.Errorf("%+v is allowed to: %v", c, err)
		}
	}
	// The session goes where its folder is then, as it did before the rule.
	workIn(t, s, "UserPromptSubmit", "a", "/opt/blog", "")
	if homeOf(t, s, "claude:a") != blog.Id {
		t.Error("with work across projects a session follows its folder")
	}
	acrossProjects(t, s, false)
	if err := s.MayReach(ctx, agent, shop.Handle); !refusedAs(err, "other_project") {
		t.Errorf("off again it stays where it is: %v", err)
	}
	evs, _ := s.ListEvents(ctx, "", 0, 10)
	var said []string
	for _, e := range evs {
		if e.Type == "settings.updated" {
			said = append(said, e.Actor+": "+e.Summary)
		}
	}
	if len(said) != 2 || !strings.HasPrefix(said[0], "human: ") || said[0] == said[1] {
		t.Errorf("both changes are events in words: %q", said)
	}
}

func TestASessionKeepsItsHomeWhereverItGoes(t *testing.T) {
	s, _ := newTestService(t)
	shop, blog := mustProject(t, s, "root@testhost:/opt/shop"), mustProject(t, s, "root@testhost:/opt/blog")
	workIn(t, s, "SessionStart", "a", "/opt/shop", "")
	if _, err := s.CreateNote(ctx, shop.Handle, gen.NoteCreate{Body: "Use the new logo"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateNote(ctx, blog.Handle, gen.NoteCreate{Body: "Only for the blog"}); err != nil {
		t.Fatal(err)
	}
	for _, conf := range []string{"", blog.Id} {
		out := workIn(t, s, "UserPromptSubmit", "a", "/opt/blog", conf)
		if strings.Contains(out.Stdout, "Only for the blog") {
			t.Fatal("a session got what the human said to another project")
		}
		if homeOf(t, s, "claude:a") != shop.Id {
			t.Fatal("cd does not take a session into another project")
		}
	}
	// A session that began in no project belongs to the first one it comes to.
	workIn(t, s, "SessionStart", "b", "/opt/loose", "")
	workIn(t, s, "UserPromptSubmit", "b", "/opt/blog", "")
	workIn(t, s, "UserPromptSubmit", "b", "/opt/shop", "")
	if homeOf(t, s, "claude:b") != blog.Id {
		t.Error("the first project is the home")
	}
}

func TestTheFirstProjectASessionUsesIsItsHome(t *testing.T) {
	s, _ := newTestService(t)
	shop, blog := mustProject(t, s, "root@testhost:/opt/shop"), mustProject(t, s, "root@testhost:/opt/blog")
	c := Caller{Session: "codex:far-away"} // an agent elsewhere, over the network and without hooks
	if err := s.MayReach(ctx, c, shop.Handle); err != nil {
		t.Fatal(err)
	}
	if err := s.MayReach(ctx, c, blog.Handle); !refusedAs(err, "other_project") {
		t.Errorf("then it stays there: %v", err)
	}
	if err := s.MayReach(ctx, c, shop.Handle); err != nil {
		t.Error(err)
	}
	// A session that nothing can be written down about gets no first one.
	if err := s.MayReach(ctx, Caller{Session: "gemini:x"}, shop.Handle); !refusedAs(err, "home_unknown") {
		t.Errorf("got %v", err)
	}
}

func TestWhatIsInAProjectIsReachedLikeTheProject(t *testing.T) {
	s, _ := newTestService(t)
	mustProject(t, s, "root@testhost:/opt/shop")
	blog := mustProject(t, s, "root@testhost:/opt/blog")
	workIn(t, s, "SessionStart", "in-shop", "/opt/shop", "")
	workIn(t, s, "SessionStart", "in-blog", "/opt/blog", "")
	plan, err := s.CreatePlan(ctx, blog.Handle, samplePlan(), "")
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.AskDecision(ctx, blog.Handle, gen.DecisionCreate{Question: "Which logo?"}, "")
	if err != nil {
		t.Fatal(err)
	}
	todo, err := s.CreateTodo(ctx, blog.Handle, gen.TodoCreate{Title: "Renew the domain"}, Caller{})
	if err != nil {
		t.Fatal(err)
	}
	for part, id := range map[Part]string{PartPlan: plan.Id, PartItem: plan.Items[0].Id, PartDecision: d.Id, PartTodo: todo.Id} {
		if err := s.MayReachPart(ctx, Caller{Session: "claude:in-blog"}, part, id); err != nil {
			t.Errorf("%s in its own project: %v", part, err)
		}
		if err := s.MayReachPart(ctx, Caller{Session: "claude:in-shop"}, part, id); !refusedAs(err, "other_project") {
			t.Errorf("%s in another project: %v", part, err)
		}
		if err := s.MayReachPart(ctx, Caller{Session: "claude:in-shop"}, part, "none"); err != nil {
			t.Errorf("a %s that does not exist is for its handler to say: %v", part, err)
		}
	}
}

func TestListsHoldWhatIsOfTheOwnProject(t *testing.T) {
	s, _ := newTestService(t)
	shop, blog := mustProject(t, s, "root@testhost:/opt/shop"), mustProject(t, s, "root@testhost:/opt/blog")
	workIn(t, s, "SessionStart", "in-shop", "/opt/shop", "")
	workIn(t, s, "SessionStart", "in-blog", "/opt/blog", "")
	workIn(t, s, "SessionStart", "loose", "/opt/loose", "")
	for _, p := range []gen.Project{shop, blog} {
		if _, err := s.CreatePlan(ctx, p.Handle, samplePlan(), ""); err != nil {
			t.Fatal(err)
		}
		if _, err := s.AskDecision(ctx, p.Handle, gen.DecisionCreate{Question: "Which logo?"}, ""); err != nil {
			t.Fatal(err)
		}
	}
	agent, human, homeless := Caller{Session: "claude:in-shop"}, Caller{Human: true}, Caller{Home: "root@testhost:/opt/loose"}

	projects := func(c Caller) (out []string) {
		all, err := s.ListProjectsFor(ctx, c, false)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range all {
			out = append(out, p.Handle)
		}
		return
	}
	if got := projects(agent); len(got) != 1 || got[0] != shop.Handle {
		t.Errorf("projects of an agent: %v", got)
	}
	if len(projects(human)) != 2 || len(projects(homeless)) != 0 {
		t.Errorf("the human sees all, who has no project none: %v, %v", projects(human), projects(homeless))
	}

	sessions := func(c Caller) string {
		all, err := s.ListSessionsFor(ctx, c, "", false)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, x := range all {
			out = append(out, x.NativeId)
		}
		return strings.Join(out, " ")
	}
	if sessions(agent) != "in-shop" || sessions(homeless) != "loose" || len(strings.Fields(sessions(human))) != 3 {
		t.Errorf("sessions: %q, %q, %q", sessions(agent), sessions(homeless), sessions(human))
	}
	if _, err := s.ListSessionsFor(ctx, agent, blog.Handle, false); !refusedAs(err, "other_project") {
		t.Errorf("sessions of another project: %v", err)
	}

	ds, err := s.ListDecisionsFor(ctx, agent, "")
	if err != nil || len(ds) != 1 || ds[0].ProjectHandle != shop.Handle {
		t.Errorf("decisions: %+v, %v", ds, err)
	}
	evs, err := s.ListEventsFor(ctx, agent, "", 0, 0)
	if err != nil || len(evs) == 0 {
		t.Fatal(evs, err)
	}
	for _, e := range evs {
		if e.ProjectHandle == nil || *e.ProjectHandle != shop.Handle {
			t.Errorf("an event of elsewhere: %+v", e)
		}
	}
	if _, err := s.ListEventsFor(ctx, homeless, "", 0, 0); !refusedAs(err, "other_project") {
		t.Errorf("events without a project: %v", err)
	}
}

func TestAReferenceToAnotherProjectIsNotLookedUp(t *testing.T) {
	s, _ := newTestService(t)
	shop, blog := mustProject(t, s, "root@testhost:/opt/shop"), mustProject(t, s, "root@testhost:/opt/blog")
	for _, p := range []gen.Project{shop, blog} {
		if _, err := s.CreatePlan(ctx, p.Handle, samplePlan(), ""); err != nil {
			t.Fatal(err)
		}
	}
	workIn(t, s, "SessionStart", "a", "/opt/shop", "")
	agent := Caller{Session: "claude:a"}
	res, err := s.ResolveFor(ctx, agent, "P1 of M1", "")
	if err != nil || len(res.Matches) == 0 {
		t.Fatal(res, err)
	}
	for _, m := range res.Matches {
		if m.ProjectHandle != shop.Handle {
			t.Errorf("a match of elsewhere: %+v", m)
		}
	}
	if _, err := s.ResolveFor(ctx, agent, blog.Handle+"/PL1/M1/P1", ""); !refusedAs(err, "other_project") {
		t.Errorf("the address of another project: %v", err)
	}
	if _, err := s.ResolveFor(ctx, agent, "P1", blog.Handle); !refusedAs(err, "other_project") {
		t.Errorf("another project by name: %v", err)
	}
	if res, err := s.ResolveFor(ctx, Caller{Human: true}, blog.Handle+"/PL1/M1/P1", ""); err != nil || len(res.Matches) != 1 {
		t.Errorf("the human: %+v, %v", res, err)
	}
}

func TestRegisteringAProjectFromAnother(t *testing.T) {
	loc := func(v string) gen.ProjectEnsure { return gen.ProjectEnsure{Location: ptr("root@testhost:" + v)} }
	at := func(v string) gen.ProjectEnsure {
		return gen.ProjectEnsure{Path: &v, User: ptr("root"), Host: ptr("testhost")}
	}
	with := func(in gen.ProjectEnsure, ref string, fresh bool) gen.ProjectEnsure {
		if ref != "" {
			in.Project = &ref
		}
		if fresh {
			in.New = ptr(true)
		}
		return in
	}
	setup := func(t *testing.T) (*Service, gen.Project, gen.Project) {
		s, _ := newTestService(t)
		shop, blog := mustProject(t, s, "root@testhost:/opt/shop"), mustProject(t, s, "root@testhost:/opt/blog")
		if _, err := s.CreateTodo(ctx, shop.Handle, gen.TodoCreate{Title: "Sweep the shop"}, Caller{}); err != nil {
			t.Fatal(err)
		}
		return s, shop, blog
	}

	t.Run("a session stays", func(t *testing.T) {
		s, shop, blog := setup(t)
		workIn(t, s, "SessionStart", "a", "/opt/shop", shop.Id)
		agent := Caller{Session: "claude:a"}
		for name, in := range map[string]gen.ProjectEnsure{
			"open the other": loc("/opt/blog"), "open it by its folder": at("/opt/blog"), "a new one elsewhere": at("/opt/new"),
			"a new one elsewhere, on purpose": with(at("/opt/new"), "", true), "move the other here": with(at("/opt/shop"), blog.Handle, false),
		} {
			if _, err := s.EnsureProjectFor(ctx, in, agent); !refusedAs(err, "other_project") {
				t.Errorf("%s: %v", name, err)
			}
		}
		if p, _ := s.GetProject(ctx, blog.Handle); p.Project.Path != "/opt/blog" {
			t.Errorf("the other project was moved to %s", p.Project.Path)
		}
		if all, _ := s.ListProjects(ctx, false); len(all) != 2 {
			t.Errorf("%d projects, want 2", len(all))
		}
		if res, err := s.EnsureProjectFor(ctx, at("/opt/shop/web"), agent); err != nil || res.Project.Id != shop.Id {
			t.Errorf("its own: %+v, %v", res, err)
		}
		// Looking whether a folder is a project says no more than that.
		look := at("/opt/new")
		look.Create = ptr(false)
		if res, err := s.EnsureProjectFor(ctx, look, agent); err != nil || res.Project != nil {
			t.Errorf("a look: %+v, %v", res, err)
		}
	})

	t.Run("its project moved with it", func(t *testing.T) {
		s, shop, _ := setup(t)
		workIn(t, s, "SessionStart", "a", "/srv/shop", shop.Id)
		res, err := s.EnsureProjectFor(ctx, with(at("/srv/shop"), shop.Id, false), Caller{Session: "claude:a", Home: shop.Id})
		if err != nil || res.MovedFrom == nil || res.Project.Path != "/srv/shop" {
			t.Errorf("%+v, %v", res, err)
		}
	})

	t.Run("a session without a project gets one", func(t *testing.T) {
		s, _, blog := setup(t)
		workIn(t, s, "SessionStart", "a", "/srv/blog", "")
		agent := Caller{Session: "claude:a", Home: "root@testhost:/srv/blog"}
		// The human moved the blog here.
		if _, err := s.EnsureProjectFor(ctx, with(at("/srv/blog"), blog.Handle, false), agent); err != nil {
			t.Fatal(err)
		}
		if homeOf(t, s, "claude:a") != blog.Id {
			t.Error("it is its home now")
		}
	})

	t.Run("registered too early, then claimed", func(t *testing.T) {
		s, _, blog := setup(t)
		workIn(t, s, "SessionStart", "a", "/srv/blog", "")
		agent := Caller{Session: "claude:a", Home: "root@testhost:/srv/blog"}
		if _, err := s.EnsureProjectFor(ctx, at("/srv/blog"), agent); err != nil {
			t.Fatal(err)
		}
		// The new project is empty: it makes room for the one that lives here.
		if _, err := s.EnsureProjectFor(ctx, with(at("/srv/blog"), blog.Handle, false), agent); err != nil {
			t.Fatal(err)
		}
		if homeOf(t, s, "claude:a") != blog.Id {
			t.Error("it is its home now")
		}
	})

	t.Run("a project that is at work elsewhere did not move here", func(t *testing.T) {
		s, _, blog := setup(t)
		workIn(t, s, "SessionStart", "writer", "/opt/blog", blog.Id)
		workIn(t, s, "SessionStart", "a", "/srv/blog", "")
		agent, claim := Caller{Session: "claude:a", Home: "root@testhost:/srv/blog"}, with(at("/srv/blog"), blog.Handle, false)
		if _, err := s.EnsureProjectFor(ctx, claim, agent); !refusedAs(err, "other_project") {
			t.Errorf("got %v", err)
		}
		workIn(t, s, "SessionEnd", "writer", "/opt/blog", blog.Id)
		if res, err := s.EnsureProjectFor(ctx, claim, agent); err != nil || res.MovedFrom == nil {
			t.Errorf("once nobody is there: %+v, %v", res, err)
		}
	})

	t.Run("a copy becomes a project of its own", func(t *testing.T) {
		for _, c := range []struct {
			name   string
			caller func(shop gen.Project) Caller
		}{
			{"by its session", func(gen.Project) Caller { return Caller{Session: "claude:copy"} }},
			{"by the tools, which know no session", func(p gen.Project) Caller { return Caller{Home: p.Id} }},
		} {
			t.Run(c.name, func(t *testing.T) {
				s, shop, _ := setup(t)
				workIn(t, s, "SessionStart", "copy", "/opt/copy", shop.Id)
				workIn(t, s, "SessionStart", "other", "/opt/shop", shop.Id)
				res, err := s.EnsureProjectFor(ctx, with(at("/opt/copy"), "", true), c.caller(shop))
				if err != nil || !res.Created {
					t.Fatal(res, err)
				}
				if homeOf(t, s, "claude:copy") != res.Project.Id || homeOf(t, s, "claude:other") != shop.Id {
					t.Error("the sessions of the copy go with it, the others stay")
				}
			})
		}
	})

	t.Run("a caller that says where it is", func(t *testing.T) {
		s, _, _ := setup(t)
		if res, err := s.EnsureProjectFor(ctx, loc("/opt/far"), Caller{}); err != nil || !res.Created {
			t.Errorf("%+v, %v", res, err)
		}
		if _, err := s.EnsureProjectFor(ctx, with(loc("/opt/more"), "", true), Caller{Home: "root@testhost:/opt/shop"}); !refusedAs(err, "other_project") {
			t.Errorf("a place that is not its own: %v", err)
		}
	})
}

func TestTheGroundNamesOtherProjectsButNotTheirWork(t *testing.T) {
	s, _ := newTestService(t)
	shop, blog := mustProject(t, s, "root@testhost:/opt/shop"), mustProject(t, s, "root@testhost:/opt/blog")
	for _, p := range []gen.Project{shop, blog} {
		if _, err := s.CreateTodo(ctx, p.Handle, gen.TodoCreate{Title: "Clean up web-7.example.com for " + p.Name}, Caller{}); err != nil {
			t.Fatal(err)
		}
	}
	workIn(t, s, "SessionStart", "in-blog", "/opt/blog", "")
	mode := gen.Sync
	if _, err := s.HandleHook(ctx, "claude", gen.HookRequest{Native: map[string]any{"hook_event_name": "PreToolUse", "session_id": "in-blog", "cwd": "/opt/blog"},
		Ctx: gen.HookContext{Cwd: "/opt/blog", Root: ptr("/opt/blog"), Host: ptr("testhost"), User: ptr("root"), Mode: &mode,
			Servers: &[]gen.ServerReached{{Name: "web-7.example.com"}}}}); err != nil {
		t.Fatal(err)
	}
	mine, err := s.ListServersFor(ctx, Caller{Home: shop.Id}, "web-7.example.com")
	if err != nil || len(mine) != 1 {
		t.Fatal(mine, err)
	}
	g := mine[0]
	if len(g.Uses) != 1 || g.Uses[0].Name == nil || *g.Uses[0].Name != blog.Name || g.Uses[0].Session != nil {
		t.Errorf("who is there, by project and without its session: %+v", g.Uses)
	}
	if len(g.Mentions) != 1 || g.Mentions[0].Project != shop.Handle {
		t.Errorf("only its own work: %+v", g.Mentions)
	}
	all, err := s.ListServersFor(ctx, Caller{Human: true}, "web-7.example.com")
	if err != nil || len(all) != 1 || len(all[0].Mentions) != 2 || all[0].Uses[0].Session == nil {
		t.Errorf("the human sees everything: %+v, %v", all, err)
	}
}

func TestAnAddressInAnotherProjectIsNotAnsweredWithTheOwnItem(t *testing.T) {
	s, _ := newTestService(t)
	shop, blog := mustProject(t, s, "root@testhost:/opt/shop"), mustProject(t, s, "root@testhost:/opt/blog")
	for _, p := range []gen.Project{shop, blog} {
		if _, err := s.CreatePlan(ctx, p.Handle, samplePlan(), ""); err != nil {
			t.Fatal(err)
		}
		if _, err := s.AskDecision(ctx, p.Handle, gen.DecisionCreate{Question: "Which logo for " + p.Name + "?"}, ""); err != nil {
			t.Fatal(err)
		}
	}
	c := Caller{Home: shop.Handle}
	for _, q := range []string{"/M1/P1", "/D1", " D1", "", "/PL1/M1/P1"} {
		if res, err := s.ResolveFor(ctx, c, blog.Handle+q, ""); !refusedAs(err, "other_project") {
			t.Errorf("%q: %+v %v", blog.Handle+q, res.Matches, err)
		}
		if res, err := s.ResolveFor(ctx, c, shop.Handle+q, ""); err != nil || len(res.Matches) == 0 {
			t.Errorf("%q: %+v %v", shop.Handle+q, res.Matches, err)
		}
	}
	// What only looks like a handle names no project.
	if _, err := s.ResolveFor(ctx, c, "0xfff M1", ""); err != nil {
		t.Errorf("a number: %v", err)
	}
}

func TestASessionStartedAboveItsProjectOpensIt(t *testing.T) {
	s, _ := newTestService(t)
	shop, blog := mustProject(t, s, "root@testhost:/work/shop"), mustProject(t, s, "root@testhost:/opt/blog")
	above := Caller{Home: "root@testhost:/work"} // tools that have no session id, started in the folder above
	if _, err := s.EnsureProjectFor(ctx, gen.ProjectEnsure{Location: ptr("root@testhost:/work/shop")}, above); err != nil {
		t.Errorf("by its place: %v", err)
	}
	if _, err := s.EnsureProjectFor(ctx, gen.ProjectEnsure{Location: ptr("root@testhost:/opt/blog")}, above); !refusedAs(err, "other_project") {
		t.Errorf("one that is somewhere else: %v", err)
	}
	// Until then the refusal says what to do, and does not send the project into this folder.
	err := s.MayReach(ctx, above, shop.Handle)
	if !refusedAs(err, "other_project") || !strings.Contains(err.Error(), "root@testhost:/work/shop") || strings.Contains(err.Error(), "--project") {
		t.Errorf("below: %v", err)
	}
	if err := s.MayReach(ctx, above, blog.Handle); !refusedAs(err, "other_project") || strings.Contains(err.Error(), "/opt/blog") {
		t.Errorf("elsewhere: %v", err)
	}
	// A conversation the hooks do not know has its first project too, and only that one.
	ag := Caller{Session: "antigravity:c1", Home: "none"}
	if err := s.MayReach(ctx, ag, blog.Handle); err != nil {
		t.Errorf("its first project: %v", err)
	}
	if err := s.MayReach(ctx, ag, shop.Handle); !refusedAs(err, "other_project") {
		t.Errorf("its second: %v", err)
	}
	if err := s.MayReach(ctx, Caller{Home: "none"}, shop.Handle); !refusedAs(err, "home_unknown") {
		t.Errorf("tools that know neither folder nor session: %v", err)
	}
}

func TestASilentSessionDoesNotKeepAProjectFromMoving(t *testing.T) {
	s, clock := newTestService(t)
	shop := mustProject(t, s, "root@testhost:/opt/shop")
	workIn(t, s, "SessionStart", "gone", "/opt/shop", "")
	workIn(t, s, "Stop", "gone", "/opt/shop", "")
	in := gen.ProjectEnsure{Location: ptr("root@testhost:/srv/shop"), Project: &shop.Handle}
	claim := func() error {
		_, err := s.EnsureProjectFor(ctx, in, Caller{Session: "claude:new", Home: "root@testhost:/srv/shop"})
		return err
	}
	if err := claim(); !refusedAs(err, "other_project") {
		t.Fatalf("an agent was there just now: %v", err)
	}
	clock.advance(time.Hour)
	if err := s.Reap(ctx); err != nil {
		t.Fatal(err)
	}
	if err := claim(); err != nil {
		t.Errorf("an hour after the last sign: %v", err)
	}
}

func TestTheInstructionFilesOfAnotherFolderAreNotThoseOfTheHome(t *testing.T) {
	s, _ := newTestService(t)
	shop, blog := mustProject(t, s, "root@testhost:/opt/shop"), mustProject(t, s, "root@testhost:/opt/blog")
	start := func(source, root, conf, file string) {
		t.Helper()
		mode, files := gen.Sync, []gen.RulesFile{{Path: file, Version: 1, Rules: []string{}}}
		if _, err := s.HandleHook(ctx, "claude", gen.HookRequest{Native: map[string]any{"hook_event_name": "SessionStart", "source": source, "session_id": "a", "cwd": root},
			Ctx: gen.HookContext{Cwd: root, Root: &root, Host: ptr("testhost"), Project: &conf, Mode: &mode, RulesFiles: &files}}); err != nil {
			t.Fatal(err)
		}
	}
	has := func(p gen.Project) string {
		row, err := s.projectByRef(ctx, s.db, p.Id)
		if err != nil {
			t.Fatal(err)
		}
		return string(row.RulesFiles)
	}
	start("startup", "/opt/shop", shop.Id, "AGENTS.md")
	start("compact", "/opt/blog", blog.Id, "docs/BLOG.md") // it went there, and stays at home in the shop
	if got := has(shop); !strings.Contains(got, "AGENTS.md") || strings.Contains(got, "BLOG") {
		t.Errorf("the shop has %s", got)
	}
	start("compact", "/opt/shop", shop.Id, "docs/SHOP.md")
	if got := has(shop); !strings.Contains(got, "SHOP.md") {
		t.Errorf("back at home: %s", got)
	}
}
