package core

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// hookFrom is a hook call of an agent on a machine, with what its command says of its versions;
// "" for a command from before it said any.
func hookFrom(t *testing.T, s *Service, host, user, agent, session, cwd, tools, plugin string) {
	t.Helper()
	hc := gen.HookContext{Cwd: cwd, Root: &cwd, Host: &host, User: &user}
	if tools != "" {
		hc.Tools = &tools
	}
	if plugin != "" {
		hc.Plugin = &plugin
	}
	if _, err := s.HandleHook(ctx, agent, gen.HookRequest{Native: map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": session, "cwd": cwd}, Ctx: hc}); err != nil {
		t.Fatal(err)
	}
}

func machineOf(t *testing.T, m gen.VersionMap, host string, agent gen.AgentKind) gen.VersionMachine {
	t.Helper()
	for _, row := range m.Machines {
		if row.Host == host && row.Agent == agent {
			return row
		}
	}
	t.Fatalf("no row for %s on %s in %+v", agent, host, m.Machines)
	return gen.VersionMachine{}
}

func levels(row gen.VersionMachine) []int {
	out := make([]int, len(row.Days))
	for i, d := range row.Days {
		out[i] = int(d.Level)
	}
	return out
}

// Which AIPM the agents on each machine ran, day by day: one row for each machine and agent, the
// ones that are behind first.
func TestTheVersionMap(t *testing.T) {
	s, clock := newTestService(t) // 2026-11-19, 09:00 UTC
	s.Version, s.Published = "0.13.0-dev+1a2b3c4", "0.12.0"
	shop, blog := mustProject(t, s, "ada@mac:/opt/shop"), mustProject(t, s, "root@build:/srv/blog")

	// The 19th: a laptop on the version before, a build server whose files are older than its
	// command, and a machine whose command is so old that it says nothing.
	hookFrom(t, s, "mac", "ada", "claude", "m1", "/opt/shop", "0.11.0", "0.11.0")
	hookFrom(t, s, "build", "root", "codex", "b1", "/srv/blog", "0.12.0", "0.10.0")
	hookFrom(t, s, "attic", "root", "claude", "a1", "/srv/old", "", "")
	// The 20th: the laptop is updated in the middle of the day.
	clock.advance(24 * time.Hour)
	hookFrom(t, s, "mac", "ada", "claude", "m1", "/opt/shop", "0.11.0", "0.11.0")
	clock.advance(2 * time.Hour)
	hookFrom(t, s, "mac", "ada", "claude", "m2", "/opt/shop", "0.12.0", "0.12.0")
	// The 21st: nothing. The 22nd: the laptop again, and the same machine with another agent.
	clock.advance(46 * time.Hour)
	hookFrom(t, s, "mac", "ada", "claude", "m2", "/opt/shop", "0.12.0", "0.12.0")
	hookFrom(t, s, "mac", "ada", "codex", "m3", "/opt/shop", "0.12.0", "0.12.0")
	// A session that only ever used the tools has no command that says a version: no row.
	if _, err := s.AskDecision(ctx, shop.Handle, gen.DecisionCreate{Question: "Keep the old address?"}, "claude:tools-only"); err != nil {
		t.Fatal(err)
	}

	until := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	m, err := s.VersionMap(ctx, until, 7)
	if err != nil {
		t.Fatal(err)
	}
	if m.Days != 7 || !m.Until.Equal(until) || !m.From.Equal(until.Add(-7*24*time.Hour)) || m.Server != "0.13.0-dev+1a2b3c4" || deref(m.Newest, "") != "0.12.0" {
		t.Fatalf("the map: %+v", m)
	}
	var order []string
	for _, row := range m.Machines {
		order = append(order, row.Host+"/"+string(row.Agent))
	}
	// The ones that are behind first, the worst of them at the top; then who gave a sign last.
	if want := []string{"attic/claude", "build/codex", "mac/codex", "mac/claude"}; !slices.Equal(order, want) {
		t.Fatalf("the rows are %v, want %v", order, want)
	}

	mac := machineOf(t, m, "mac", "claude")
	if got, want := levels(mac), []int{0, 0, 0, 3, 1, 0, 1}; !slices.Equal(got, want) {
		t.Fatalf("the laptop, day by day: %v, want %v", got, want)
	}
	if mac.User != "ada" || mac.Tools != "0.12.0" || mac.Plugin != "0.12.0" || mac.Level != gen.VersionUpToDate || mac.Behind != nil || mac.LastAt.Before(until.Add(-24*time.Hour)) {
		t.Fatalf("the laptop as it is now: %+v", mac)
	}
	if d := mac.Days[3]; deref(d.Tools, "") != "0.11.0" || d.Before != nil {
		t.Fatalf("the 19th: %+v", d)
	}
	// The day it was updated says what it ran at the end of it, and what before.
	if d := mac.Days[4]; deref(d.Tools, "") != "0.12.0" || deref(d.Plugin, "") != "0.12.0" || d.Before == nil || !slices.Equal(*d.Before, []string{"0.11.0"}) {
		t.Fatalf("the 20th, when it was updated: %+v", d)
	}
	if d := mac.Days[5]; d.Tools != nil || d.Plugin != nil || d.Before != nil {
		t.Fatalf("a day without a sign: %+v", d)
	}
	if len(mac.Projects) != 1 || mac.Projects[0].Handle != shop.Handle || mac.Projects[0].Name != shop.Name {
		t.Fatalf("the projects that run there: %+v", mac.Projects)
	}

	build := machineOf(t, m, "build", "codex")
	if build.Level != gen.VersionFilesOlder || deref(build.Behind, "") != "files of 0.10.0, older than its aipm (0.12.0)" || !slices.Equal(levels(build), []int{0, 0, 0, 2, 0, 0, 0}) ||
		len(build.Projects) != 1 || build.Projects[0].Handle != blog.Handle {
		t.Fatalf("the build server: %+v", build)
	}
	attic := machineOf(t, m, "attic", "claude")
	if attic.Level != gen.VersionNotSaid || attic.Tools != "" || !strings.Contains(deref(attic.Behind, ""), "says no version") || !slices.Equal(levels(attic), []int{0, 0, 0, 4, 0, 0, 0}) || len(attic.Projects) != 0 {
		t.Fatalf("the machine that says nothing: %+v", attic)
	}

	// Days are the caller's: for somebody five hours behind UTC, what was said at 09:00 UTC on
	// the 19th stays on the 19th, and what was said at 03:00 UTC on the 20th is the 19th too.
	clock.advance(time.Duration(0))
	west := time.Date(2026, 11, 23, 5, 0, 0, 0, time.UTC)
	if _, err := s.db.Exec(`INSERT INTO version_days (host, user, agent, day, tools, plugin, first_at, last_at) VALUES ('night','root','claude','2026-11-20','0.12.0','0.12.0',?,?)`,
		ts(time.Date(2026, 11, 20, 3, 0, 0, 0, time.UTC)), ts(time.Date(2026, 11, 20, 3, 30, 0, 0, time.UTC))); err != nil {
		t.Fatal(err)
	}
	if m, err = s.VersionMap(ctx, west, 7); err != nil {
		t.Fatal(err)
	}
	if got, want := levels(machineOf(t, m, "night", "claude")), []int{0, 0, 0, 1, 0, 0, 0}; !slices.Equal(got, want) {
		t.Fatalf("a sign at 03:00 UTC for somebody five hours behind: %v, want %v", got, want)
	}
	if got, want := levels(machineOf(t, m, "mac", "claude")), []int{0, 0, 0, 3, 1, 0, 1}; !slices.Equal(got, want) {
		t.Fatalf("the laptop for somebody five hours behind: %v, want %v", got, want)
	}

	// Without an end, the last day is the one that is going on in UTC.
	if m, err = s.VersionMap(ctx, time.Time{}, 1); err != nil || len(m.Machines) != 2 || !m.Until.Equal(until) {
		t.Fatalf("the day that is going on: %+v, %v", m, err)
	}
	for _, days := range []int{0, -1, 91} {
		var told *Error
		if _, err := s.VersionMap(ctx, until, days); !errors.As(err, &told) || told.Status != http.StatusBadRequest {
			t.Errorf("%d days: want it refused, got %v", days, err)
		}
	}
}

// A project that is archived or gone is not named, and what a machine ran is kept for 90 days.
func TestTheVersionMapForgets(t *testing.T) {
	s, clock := newTestService(t)
	s.Version = "0.13.0"
	shop := mustProject(t, s, "ada@mac:/opt/shop")
	hookFrom(t, s, "mac", "ada", "claude", "m1", "/opt/shop", "0.13.0", "0.13.0")
	until := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	m, err := s.VersionMap(ctx, until, 3)
	if err != nil || len(m.Machines) != 1 || len(m.Machines[0].Projects) != 1 || deref(m.Newest, "") != "0.13.0" {
		t.Fatalf("%+v %v", m, err)
	}
	if err := s.DeleteProject(ctx, shop.Handle); err != nil {
		t.Fatal(err)
	}
	if m, err = s.VersionMap(ctx, until, 3); err != nil || len(m.Machines) != 1 || len(m.Machines[0].Projects) != 0 {
		t.Fatalf("the machine stays, its project that is gone is not named: %+v %v", m, err)
	}

	count := func() (n int) {
		t.Helper()
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM version_days`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	clock.advance(89 * 24 * time.Hour)
	if err := s.Reap(ctx); err != nil || count() != 1 {
		t.Fatalf("after 89 days it is still kept: %d, %v", count(), err)
	}
	clock.advance(2 * 24 * time.Hour)
	if err := s.Reap(ctx); err != nil || count() != 0 {
		t.Fatalf("after 91 days it is forgotten: %d, %v", count(), err)
	}
	// A server that cannot say which version is out calls nobody behind.
	s.Version = "test"
	hookFrom(t, s, "attic", "root", "claude", "a1", "/srv/old", "", "")
	if m, err = s.VersionMap(ctx, time.Time{}, 1); err != nil || len(m.Machines) != 1 || m.Machines[0].Level != gen.VersionUpToDate || m.Machines[0].Behind != nil || m.Newest != nil {
		t.Fatalf("a server without a number: %+v %v", m, err)
	}
}

// hookOnMachine is a hook call of Claude Code on a machine that names its project, as a command does
// that found AIPM.conf.
func hookOnMachine(t *testing.T, s *Service, project gen.Project, session, host, user string) {
	t.Helper()
	cwd := "/opt/" + project.Name
	if _, err := s.HandleHook(ctx, "claude", gen.HookRequest{Native: map[string]any{"hook_event_name": "SessionStart", "session_id": session, "cwd": cwd},
		Ctx: gen.HookContext{Cwd: cwd, Root: &cwd, Project: &project.Handle, Host: &host, User: &user, Tools: ptr("0.12.0"), Plugin: ptr("0.12.0")}}); err != nil {
		t.Fatal(err)
	}
}

func projectsOf(row gen.VersionMachine) []string {
	var out []string
	for _, p := range row.Projects {
		out = append(out, p.Handle)
	}
	slices.Sort(out)
	return out
}

// The host and the user of a hook call are what an agent's side says. They name the machine in the
// record, on the map and on the session: an absurd one is cut, like the versions beside it.
func TestTheMachineOfAHookIsCut(t *testing.T) {
	s, _ := newTestService(t)
	shop := mustProject(t, s, "/opt/shop")
	long := strings.Repeat("h", 5000)
	hookOnMachine(t, s, shop, "long-1", long, long)
	hookOnMachine(t, s, shop, "plain-1", "attic", "ada")
	m, err := s.VersionMap(ctx, time.Time{}, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Machines) != 2 {
		t.Fatalf("two machines: %+v", m.Machines)
	}
	if row := machineOf(t, m, "attic", gen.AgentKind("claude")); row.User != "ada" || !slices.Equal(projectsOf(row), []string{shop.Handle}) {
		t.Errorf("an ordinary machine is as it said: %+v", row)
	}
	for _, row := range m.Machines {
		if row.Host == "attic" {
			continue
		}
		if n, u := len([]rune(row.Host)), len([]rune(row.User)); n > machineNameMax+1 || u > machineNameMax+1 || n < machineNameMax {
			t.Errorf("a host of 5000 characters is kept with %d, its user with %d", n, u)
		}
		// Its session carries the same name, so the projects that run there are found.
		if !slices.Equal(projectsOf(row), []string{shop.Handle}) {
			t.Errorf("the projects of the machine with the long name: %+v", row.Projects)
		}
	}
	if sess := sessionOf(t, s, "claude:long-1"); len([]rune(sess.Host)) > machineNameMax+1 || len([]rune(sess.User)) > machineNameMax+1 {
		t.Errorf("the session keeps a host of %d characters and a user of %d", len([]rune(sess.Host)), len([]rune(sess.User)))
	}
}

// The projects of a machine are those whose sessions gave a sign in the days of the map. Sessions
// are never removed, so the question is asked with that time in it; this holds the edge.
func TestTheProjectsOfAMachineAreThoseOfTheDaysShown(t *testing.T) {
	s, clock := newTestService(t)
	shop, blog := mustProject(t, s, "/opt/shop"), mustProject(t, s, "/opt/blog")
	hookOnMachine(t, s, blog, "old-1", "attic", "ada")
	clock.advance(5 * 24 * time.Hour)
	hookOnMachine(t, s, shop, "new-1", "attic", "ada")
	both := []string{blog.Handle, shop.Handle}
	slices.Sort(both)
	until := s.now().Add(time.Minute)
	for _, c := range []struct {
		days int
		want []string
	}{{3, []string{shop.Handle}}, {7, both}} {
		m, err := s.VersionMap(ctx, until, c.days)
		if err != nil {
			t.Fatal(err)
		}
		if len(m.Machines) != 1 {
			t.Fatalf("%d days: one machine: %+v", c.days, m.Machines)
		}
		if got := projectsOf(m.Machines[0]); !slices.Equal(got, c.want) {
			t.Errorf("%d days: the projects are %v, want %v", c.days, got, c.want)
		}
	}
	// A session whose last sign is in the very second where the days begin, a little after that
	// edge: it counts. Its time is longer as text than the edge, and a later time for all that.
	edge := until.Add(-3 * 24 * time.Hour)
	if _, err := s.db.ExecContext(ctx, `UPDATE sessions SET last_seen = ? WHERE id = 'claude:old-1'`, ts(edge.Add(200*time.Millisecond))); err != nil {
		t.Fatal(err)
	}
	m, err := s.VersionMap(ctx, until, 3)
	if err != nil {
		t.Fatal(err)
	}
	if got := projectsOf(m.Machines[0]); !slices.Equal(got, both) {
		t.Errorf("a sign just after the first day began: the projects are %v, want %v", got, both)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE sessions SET last_seen = ? WHERE id = 'claude:old-1'`, ts(edge.Add(-200*time.Millisecond))); err != nil {
		t.Fatal(err)
	}
	if m, err = s.VersionMap(ctx, until, 3); err != nil {
		t.Fatal(err)
	}
	if got := projectsOf(m.Machines[0]); !slices.Equal(got, []string{shop.Handle}) {
		t.Errorf("a sign just before it: the projects are %v, want %v", got, []string{shop.Handle})
	}
}
