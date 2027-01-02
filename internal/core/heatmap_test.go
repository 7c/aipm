package core

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

func heatOf(t *testing.T, m gen.Heatmap, p gen.Project) gen.HeatmapProject {
	t.Helper()
	for _, x := range m.Projects {
		if x.Id == p.Id {
			return x
		}
	}
	t.Fatalf("%s is not in the heatmap", p.Name)
	return gen.HeatmapProject{}
}

func TestTheHeatmapSaysWhenAgentsWereAtWork(t *testing.T) {
	s, clock := newTestService(t) // 2026-11-19 09:00 UTC
	shop, blog := mustProject(t, s, "root@testhost:/opt/shop"), mustProject(t, s, "root@testhost:/opt/blog")
	empty := mustProject(t, s, "root@testhost:/opt/empty")
	turn := func(event, session, root string) { workIn(t, s, event, session, root, "") }

	turn("SessionStart", "a", "/opt/shop") // there and idle
	clock.advance(30 * time.Minute)        // 09:30
	turn("UserPromptSubmit", "a", "/opt/shop")
	clock.advance(45 * time.Minute) // 10:15
	turn("UserPromptSubmit", "b", "/opt/shop")
	clock.advance(5 * time.Minute) // 10:20
	turn("Stop", "a", "/opt/shop")
	clock.advance(10 * time.Minute) // 10:30
	turn("Stop", "b", "/opt/shop")
	clock.advance(3 * time.Hour) // 13:30
	turn("UserPromptSubmit", "c", "/opt/blog")
	clock.advance(12 * time.Minute) // 13:42, and still at it

	until := time.Date(2026, 11, 19, 14, 0, 0, 0, time.UTC)
	m, err := s.Heatmap(ctx, time.Time{}, 60, 6)
	if err != nil {
		t.Fatal(err)
	}
	if !m.Until.Equal(until) || !m.From.Equal(until.Add(-6*time.Hour)) || m.StepMinutes != 60 {
		t.Errorf("the current hour is the last step: %v to %v", m.From, m.Until)
	}
	// 08 09 10 11 12 13
	h := heatOf(t, m, shop)
	if !slices.Equal(h.Heat.Minutes, []int{0, 30, 30, 0, 0, 0}) || !slices.Equal(h.Heat.Most, []int{0, 1, 2, 0, 0, 0}) || h.Heat.TotalMinutes != 60 {
		t.Errorf("two at once count once, and are two: %+v", h.Heat)
	}
	b := heatOf(t, m, blog)
	if !slices.Equal(b.Heat.Minutes, []int{0, 0, 0, 0, 0, 12}) || b.Presence != gen.InProgress || len(b.Sessions) != 1 || b.Sessions[0].State != gen.SessionWorking {
		t.Errorf("at work now: %+v", b)
	}
	if e := heatOf(t, m, empty); e.Heat.TotalMinutes != 0 || len(e.Heat.Minutes) != 6 || len(e.Sessions) != 0 || e.Presence != gen.Silent {
		t.Errorf("a project without agents has its row too: %+v", e)
	}
	if !slices.Equal(m.Together.Minutes, []int{0, 30, 30, 0, 0, 12}) || m.Together.TotalMinutes != 72 {
		t.Errorf("all together: %+v", m.Together)
	}
	var order []string
	for _, p := range m.Projects {
		order = append(order, p.Name)
	}
	if got := strings.Join(order, " "); got != "blog shop empty" {
		t.Errorf("at work now first, then the longest: %s", got)
	}

	// Steps of a day, by the clock of the one who asks; what began before the first step counts from it.
	day, err := s.Heatmap(ctx, time.Date(2026, 11, 19, 10, 10, 0, 0, time.UTC), 1440, 1)
	if err != nil || !slices.Equal(heatOf(t, day, shop).Heat.Minutes, []int{40}) {
		t.Errorf("the day that ended at 10:10: %+v %v", heatOf(t, day, shop).Heat, err)
	}
	late, err := s.Heatmap(ctx, time.Date(2026, 11, 19, 11, 10, 0, 0, time.UTC), 60, 1)
	if err != nil || !slices.Equal(heatOf(t, late, shop).Heat.Minutes, []int{20}) || heatOf(t, late, shop).Heat.Most[0] != 2 {
		t.Errorf("10:10 to 11:10: %+v %v", heatOf(t, late, shop).Heat, err)
	}
}

func TestTheHeatmapTakesWhatItCanDraw(t *testing.T) {
	s, _ := newTestService(t)
	for _, c := range [][2]int{{0, 24}, {30, 24}, {60, 0}, {60, 61}, {-60, 5}} {
		if _, err := s.Heatmap(ctx, time.Time{}, c[0], c[1]); err == nil {
			t.Errorf("%v is refused", c)
		}
	}
	m, err := s.Heatmap(ctx, time.Time{}, 60, 24)
	if err != nil || m.Projects == nil || len(m.Together.Minutes) != 24 {
		t.Errorf("an empty board: %+v %v", m, err)
	}
}

// The answer has to be written down: JSON knows the years 0 to 9999. An end beyond them, or one
// so early that the first step lies before them, is said to be wrong, not answered with nothing.
func TestAnEndOutsideTheCalendarIsRefused(t *testing.T) {
	s, _ := newTestService(t)
	west := time.FixedZone("west", -12*3600)
	for name, until := range map[string]time.Time{
		"the last hour of 9999, twelve hours behind UTC": time.Date(9999, 12, 31, 23, 0, 0, 0, west),
		"the first moment of the year 0":                 time.Date(0, 1, 1, 0, 0, 0, 0, time.UTC),
		"a year before all years":                        time.Date(-40, 6, 1, 0, 0, 0, 0, time.UTC),
	} {
		_, err := s.Heatmap(ctx, until, 60, 24)
		if e, ok := err.(*Error); !ok || e.Status != 400 || !strings.Contains(e.Message, "calendar") {
			t.Errorf("the heatmap, %s: %v", name, err)
		}
		_, err = s.VersionMap(ctx, until, 28)
		if e, ok := err.(*Error); !ok || e.Status != 400 || !strings.Contains(e.Message, "calendar") {
			t.Errorf("the version map, %s: %v", name, err)
		}
	}
	// The edges of the calendar themselves can be shown.
	for name, until := range map[string]time.Time{
		"the end of 9999":       time.Date(9999, 12, 31, 23, 0, 0, 0, time.UTC),
		"a day into the year 0": time.Date(0, 1, 2, 0, 0, 0, 0, time.UTC),
		"the last hour of 9999, twelve hours ahead of UTC": time.Date(9999, 12, 31, 23, 0, 0, 0, time.FixedZone("east", 12*3600)),
	} {
		if m, err := s.Heatmap(ctx, until, 60, 24); err != nil {
			t.Errorf("the heatmap, %s: %v", name, err)
		} else if _, err := json.Marshal(m); err != nil {
			t.Errorf("the heatmap, %s, cannot be written: %v", name, err)
		}
		if m, err := s.VersionMap(ctx, until, 1); err != nil {
			t.Errorf("the version map, %s: %v", name, err)
		} else if _, err := json.Marshal(m); err != nil {
			t.Errorf("the version map, %s, cannot be written: %v", name, err)
		}
	}
}

func TestAnAgentWithoutHooksIsAtWorkFromItsFirstReport(t *testing.T) {
	s, clock := newTestService(t)
	shop := mustProject(t, s, "root@testhost:/opt/shop")
	if _, err := s.CreatePlan(ctx, shop.Handle, samplePlan(), "codex:x"); err != nil {
		t.Fatal(err)
	}
	clock.advance(10 * time.Minute)
	m, err := s.Heatmap(ctx, time.Time{}, 60, 1)
	if err != nil || heatOf(t, m, shop).Heat.Minutes[0] != 10 {
		t.Errorf("%+v %v", heatOf(t, m, shop).Heat, err)
	}
	// Silent since: it counts as at work until AIPM takes it for gone.
	clock.advance(20 * time.Minute)
	if err := s.Reap(ctx); err != nil {
		t.Fatal(err)
	}
	clock.advance(time.Hour)
	if m, err = s.Heatmap(ctx, time.Time{}, 60, 2); err != nil || heatOf(t, m, shop).Heat.TotalMinutes != 15 {
		t.Errorf("until 15 minutes after its last sign: %+v %v", heatOf(t, m, shop).Heat, err)
	}
}

func TestTheHeatmapReadsOnlyTheTimeItShows(t *testing.T) {
	s, clock := newTestService(t)
	shop := mustProject(t, s, "root@testhost:/opt/shop")
	for i := range 30 {
		workIn(t, s, "UserPromptSubmit", fmt.Sprint("s", i), "/opt/shop", "")
		clock.advance(time.Hour)
		workIn(t, s, "Stop", fmt.Sprint("s", i), "/opt/shop", "")
		clock.advance(47 * time.Hour)
	}
	m, err := s.Heatmap(ctx, time.Time{}, 1440, 28)
	if err != nil {
		t.Fatal(err)
	}
	h := heatOf(t, m, shop).Heat
	if h.TotalMinutes != 13*60 {
		t.Errorf("13 hours in 28 days: %+v", h)
	}
}

func TestWorkBeforeTheProjectWasRegisteredCountsInIt(t *testing.T) {
	s, clock := newTestService(t) // 2026-11-19 09:00 UTC
	workIn(t, s, "UserPromptSubmit", "a", "/opt/new", "")
	clock.advance(10 * time.Minute) // the agent sets its project up in the middle of its first turn
	loc := "root@testhost:/opt/new"
	res, err := s.EnsureProject(ctx, gen.ProjectEnsure{Location: &loc}, "claude:a")
	if err != nil {
		t.Fatal(err)
	}
	clock.advance(10 * time.Minute)
	for _, moment := range []string{"still at it", "the turn is over"} {
		m, err := s.Heatmap(ctx, time.Time{}, 60, 1)
		if err != nil {
			t.Fatal(err)
		}
		if h := heatOf(t, m, *res.Project).Heat; h.TotalMinutes != 20 {
			t.Errorf("%s: %+v", moment, h)
		}
		workIn(t, s, "Stop", "a", "/opt/new", "")
	}
}

func TestWorkWhoseEndIsNotInTheLogAnyMoreDoesNotGoOnForEver(t *testing.T) {
	s, clock := newTestService(t) // 2026-11-19 09:00 UTC
	workIn(t, s, "UserPromptSubmit", "a", "/opt/new", "")
	clock.advance(10 * time.Minute)
	p := mustProject(t, s, "root@testhost:/opt/new")
	workIn(t, s, "Stop", "a", "/opt/new", "")
	if err := s.DeleteProject(ctx, p.Handle); err != nil { // takes what the log says of it along
		t.Fatal(err)
	}
	clock.advance(5 * time.Hour)
	again := mustProject(t, s, "root@testhost:/opt/new")
	m, err := s.Heatmap(ctx, time.Time{}, 60, 24)
	if err != nil {
		t.Fatal(err)
	}
	if h := heatOf(t, m, again).Heat; h.TotalMinutes != 10 {
		t.Errorf("it worked for 10 minutes: %+v", h)
	}
	workIn(t, s, "SessionStart", "a", "/opt/new", "") // what it does next is not the end of that either
	if m, err = s.Heatmap(ctx, time.Time{}, 60, 24); err != nil {
		t.Fatal(err)
	}
	if h := heatOf(t, m, again).Heat; h.TotalMinutes != 10 {
		t.Errorf("heard again, it still worked for 10 minutes: %+v", h)
	}
}

func TestWorkThatWentOnInADeletedProjectEndsThere(t *testing.T) {
	s, clock := newTestService(t)
	shop, blog := mustProject(t, s, "root@testhost:/opt/shop"), mustProject(t, s, "root@testhost:/opt/blog")
	acrossProjects(t, s, true)
	workIn(t, s, "UserPromptSubmit", "a", "/opt/shop", "")
	clock.advance(10 * time.Minute)
	workIn(t, s, "Stop", "a", "/opt/blog", "")
	if err := s.DeleteProject(ctx, blog.Handle); err != nil {
		t.Fatal(err)
	}
	clock.advance(5 * time.Hour)
	workIn(t, s, "UserPromptSubmit", "a", "/opt/shop", "")
	clock.advance(5 * time.Minute)
	m, err := s.Heatmap(ctx, time.Time{}, 60, 8)
	if err != nil {
		t.Fatal(err)
	}
	if h := heatOf(t, m, shop).Heat; h.TotalMinutes != 15 {
		t.Errorf("10 minutes then and 5 now: %+v", h)
	}
}
