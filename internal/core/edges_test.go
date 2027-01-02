package core

import (
	"slices"
	"strings"
	"testing"
	"time"
	_ "time/tzdata" // the test knows a real calendar wherever it runs

	"github.com/7c/aipm/internal/api/gen"
)

// berlinAround is the night of 28 March 2027 in Berlin, when the clock goes from two to three:
// that Sunday has 23 hours. It gives the edges of the seven days from Saturday the 27th to
// Friday 2 April, as a browser there counts them, and moves the clock of the test.
func berlinAround(t *testing.T) (*time.Location, []time.Time) {
	t.Helper()
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	var edges []time.Time
	for day := 27; day <= 34; day++ {
		edges = append(edges, time.Date(2027, 3, day, 0, 0, 0, 0, berlin))
	}
	if got := edges[2].Sub(edges[1]); got != 23*time.Hour {
		t.Fatalf("the Sunday has %v there", got)
	}
	return berlin, edges
}

func (c *fakeClock) goTo(at time.Time) {
	c.mu.Lock()
	c.t = at
	c.mu.Unlock()
}

// The steps of the heatmap are those of the viewer's own clock when the page says where they
// begin and end. Equal steps back from the end of today cannot know that a day had 23 hours:
// the last hour of the day before the change landed in the column of the day after.
func TestTheHeatmapCountsBetweenTheEdgesOfTheViewersDays(t *testing.T) {
	s, clock := newTestService(t)
	shop := mustProject(t, s, "root@testhost:/opt/shop")
	berlin, edges := berlinAround(t)
	turn := func(from time.Time, minutes int, session string) {
		clock.goTo(from)
		workIn(t, s, "UserPromptSubmit", session, "/opt/shop", "")
		clock.advance(time.Duration(minutes) * time.Minute)
		workIn(t, s, "Stop", session, "/opt/shop", "")
	}
	turn(time.Date(2027, 3, 27, 23, 20, 0, 0, berlin), 30, "a") // Saturday, in its last hour
	turn(time.Date(2027, 3, 28, 0, 10, 0, 0, berlin), 20, "b")  // Sunday, in its first hour
	turn(time.Date(2027, 3, 28, 23, 15, 0, 0, berlin), 40, "c") // Sunday, in its last hour
	turn(time.Date(2027, 3, 29, 0, 5, 0, 0, berlin), 10, "d")   // Monday, in its first hour
	clock.goTo(time.Date(2027, 4, 2, 10, 0, 0, 0, berlin))

	m, err := s.HeatmapBetween(ctx, edges, 1440)
	if err != nil {
		t.Fatal(err)
	}
	if got := heatOf(t, m, shop).Heat; !slices.Equal(got.Minutes, []int{30, 60, 10, 0, 0, 0, 0}) || got.TotalMinutes != 100 {
		t.Errorf("each hour in its own day: %+v", got)
	}
	if !slices.Equal(m.Together.Minutes, []int{30, 60, 10, 0, 0, 0, 0}) {
		t.Errorf("all together: %+v", m.Together)
	}
	if len(m.Edges) != 8 || !m.Edges[0].Equal(edges[0]) || !m.Edges[7].Equal(edges[7]) || !m.From.Equal(edges[0]) || !m.Until.Equal(edges[7]) || m.StepMinutes != 1440 {
		t.Errorf("the answer names what was counted: from %v until %v, edges %v", m.From, m.Until, m.Edges)
	}
	for i, e := range m.Edges {
		if !e.Equal(edges[i]) || e.Location() != time.UTC {
			t.Errorf("edge %d is %v, asked for %v", i, e, edges[i])
		}
	}

	// Equal steps back from the same end: what they say, and that they name their edges too.
	equal, err := s.Heatmap(ctx, edges[7], 1440, 7)
	if err != nil {
		t.Fatal(err)
	}
	if got := heatOf(t, equal, shop).Heat; !slices.Equal(got.Minutes, []int{0, 90, 10, 0, 0, 0, 0}) {
		t.Errorf("steps of 24 hours: %+v", got)
	}
	if len(equal.Edges) != 8 || !equal.Edges[0].Equal(equal.From) || !equal.Edges[7].Equal(equal.Until) || equal.Edges[1].Sub(equal.Edges[0]) != 24*time.Hour {
		t.Errorf("their edges: %v", equal.Edges)
	}

	// Quarters of a day: the one in which the clock was changed has five hours.
	quarters := []time.Time{time.Date(2027, 3, 27, 18, 0, 0, 0, berlin), time.Date(2027, 3, 28, 0, 0, 0, 0, berlin), time.Date(2027, 3, 28, 6, 0, 0, 0, berlin), time.Date(2027, 3, 28, 12, 0, 0, 0, berlin)}
	q, err := s.HeatmapBetween(ctx, quarters, 360)
	if err != nil {
		t.Fatal(err)
	}
	if got := heatOf(t, q, shop).Heat; !slices.Equal(got.Minutes, []int{30, 20, 0}) || quarters[2].Sub(quarters[1]) != 5*time.Hour {
		t.Errorf("by quarters of a day: %+v", got)
	}
}

// What a caller may ask for with edges of its own.
func TestTheEdgesOfAMapAreChecked(t *testing.T) {
	s, _ := newTestService(t)
	at := func(hour int) time.Time { return time.Date(2026, 11, 18, hour, 0, 0, 0, time.UTC) }
	many := func(n int, step time.Duration) []time.Time {
		out := make([]time.Time, n)
		for i := range out {
			out[i] = at(0).Add(step * time.Duration(i))
		}
		return out
	}
	for name, c := range map[string]struct {
		edges []time.Time
		step  int
		says  string
	}{
		"none":                            {nil, 60, "edges"},
		"one edge is no step":             {[]time.Time{at(1)}, 60, "2 to 61"},
		"more steps than can be drawn":    {many(62, time.Hour), 60, "2 to 61"},
		"an edge before the one before":   {[]time.Time{at(1), at(3), at(2)}, 60, "before"},
		"a step of three hours for hours": {[]time.Time{at(1), at(4)}, 60, "longer"},
		"a step of 49 hours for days":     {[]time.Time{at(0), at(49)}, 1440, "longer"},
		"a step that is none":             {[]time.Time{at(1), at(2)}, 45, "60, 360 or 1440"},
		"beyond the calendar":             {[]time.Time{time.Date(9999, 12, 31, 23, 0, 0, 0, time.UTC), time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)}, 60, "calendar"},
		"before it":                       {[]time.Time{time.Date(-1, 12, 31, 23, 0, 0, 0, time.UTC), time.Date(0, 1, 1, 0, 0, 0, 0, time.UTC)}, 60, "calendar"},
		// What a list with nothing between two commas is read as: no time, not the first moment of the year 1.
		"edges that are empty":       {[]time.Time{{}, {}}, 60, "empty"},
		"an empty edge among others": {[]time.Time{at(1), {}, at(2)}, 60, "edge 2 is empty"},
	} {
		_, err := s.HeatmapBetween(ctx, c.edges, c.step)
		if e, ok := err.(*Error); !ok || e.Status != 400 || !strings.Contains(e.Message, c.says) {
			t.Errorf("the heatmap, %s: %v", name, err)
		}
	}
	for name, c := range map[string]struct {
		edges []time.Time
		says  string
	}{
		"none":                          {nil, "edges"},
		"one edge is no day":            {[]time.Time{at(1)}, "2 to 91"},
		"more days than are kept":       {many(92, 24*time.Hour), "2 to 91"},
		"an edge before the one before": {[]time.Time{at(0), at(48), at(24)}, "before"},
		"a day of 49 hours":             {[]time.Time{at(0), at(49)}, "longer"},
		"beyond the calendar":           {[]time.Time{time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC), time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)}, "calendar"},
		"edges that are empty":          {[]time.Time{{}, {}}, "empty"},
	} {
		_, err := s.VersionMapBetween(ctx, c.edges)
		if e, ok := err.(*Error); !ok || e.Status != 400 || !strings.Contains(e.Message, c.says) {
			t.Errorf("the version map, %s: %v", name, err)
		}
	}

	// The most that can be asked for, a day of 25 hours, and a step that is empty because two
	// edges are the same moment (a calendar that left out a day has one).
	if m, err := s.HeatmapBetween(ctx, many(61, time.Hour), 60); err != nil || len(m.Together.Minutes) != 60 || len(m.Edges) != 61 {
		t.Errorf("sixty steps: %v", err)
	}
	if m, err := s.VersionMapBetween(ctx, many(91, 24*time.Hour)); err != nil || m.Days != 90 || len(m.Edges) != 91 {
		t.Errorf("ninety days: %v", err)
	}
	if _, err := s.VersionMapBetween(ctx, []time.Time{at(0), at(25)}); err != nil {
		t.Errorf("a day of 25 hours: %v", err)
	}
	if m, err := s.HeatmapBetween(ctx, []time.Time{at(1), at(1), at(2)}, 60); err != nil || len(m.Together.Minutes) != 2 {
		t.Errorf("an empty step: %+v %v", m.Together, err)
	}
}

// A step without length has no work in it, and the work around it stays where it was.
func TestAStepWithoutLengthIsEmpty(t *testing.T) {
	s, clock := newTestService(t) // 2026-11-19 09:00 UTC
	shop := mustProject(t, s, "root@testhost:/opt/shop")
	workIn(t, s, "UserPromptSubmit", "a", "/opt/shop", "")
	clock.advance(90 * time.Minute) // until 10:30
	workIn(t, s, "Stop", "a", "/opt/shop", "")
	at := func(hour int) time.Time { return time.Date(2026, 11, 19, hour, 0, 0, 0, time.UTC) }
	m, err := s.HeatmapBetween(ctx, []time.Time{at(8), at(9), at(10), at(10), at(11)}, 60)
	if err != nil {
		t.Fatal(err)
	}
	if got := heatOf(t, m, shop).Heat; !slices.Equal(got.Minutes, []int{0, 60, 0, 30}) || !slices.Equal(got.Most, []int{0, 1, 0, 1}) {
		t.Errorf("around a step without length: %+v", got)
	}
}

// A day without length has no sign in it on the version map either, also when the machine gave
// signs before and after that moment: those are the days' around it.
func TestADayWithoutLengthOnTheVersionMapIsEmpty(t *testing.T) {
	s, clock := newTestService(t)
	s.Version, s.Published = "0.13.0-dev+1a2b3c4", "0.12.0"
	mustProject(t, s, "ada@mac:/opt/shop")
	at := func(hour int) time.Time { return time.Date(2027, 3, 27, hour, 0, 0, 0, time.UTC) }
	clock.goTo(at(8))
	hookFrom(t, s, "mac", "ada", "claude", "m1", "/opt/shop", "0.12.0", "0.12.0")
	clock.goTo(at(16))
	hookFrom(t, s, "mac", "ada", "claude", "m1", "/opt/shop", "0.12.0", "0.12.0")
	clock.goTo(at(20))
	m, err := s.VersionMapBetween(ctx, []time.Time{at(0), at(12), at(12), at(24)})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := levels(machineOf(t, m, "mac", "claude")), []int{int(gen.VersionUpToDate), 0, int(gen.VersionUpToDate)}; !slices.Equal(got, want) {
		t.Errorf("day by day: %v, want %v", got, want)
	}
}

// The days of the version map are those of the viewer's clock too: a sign in the last hour of
// the Saturday before the change is the Saturday's, and one in the last hour of the Sunday of 23
// hours is the Sunday's.
func TestTheVersionMapCountsBetweenTheEdgesOfTheViewersDays(t *testing.T) {
	s, clock := newTestService(t)
	s.Version, s.Published = "0.13.0-dev+1a2b3c4", "0.12.0"
	mustProject(t, s, "ada@mac:/opt/shop")
	berlin, edges := berlinAround(t)
	clock.goTo(time.Date(2027, 3, 27, 23, 30, 0, 0, berlin)) // Saturday, in its last hour: still the old one
	hookFrom(t, s, "mac", "ada", "claude", "m1", "/opt/shop", "0.11.0", "0.11.0")
	clock.goTo(time.Date(2027, 3, 28, 23, 30, 0, 0, berlin)) // Sunday, in its last hour: updated
	hookFrom(t, s, "mac", "ada", "claude", "m2", "/opt/shop", "0.12.0", "0.12.0")
	clock.goTo(time.Date(2027, 4, 2, 10, 0, 0, 0, berlin))

	m, err := s.VersionMapBetween(ctx, edges)
	if err != nil {
		t.Fatal(err)
	}
	if m.Days != 7 || len(m.Edges) != 8 || !m.From.Equal(edges[0]) || !m.Until.Equal(edges[7]) || !m.Edges[2].Equal(edges[2]) {
		t.Fatalf("the answer names what was counted: %d days from %v until %v, %v", m.Days, m.From, m.Until, m.Edges)
	}
	mac := machineOf(t, m, "mac", "claude")
	if got, want := levels(mac), []int{int(gen.VersionOlder), int(gen.VersionUpToDate), 0, 0, 0, 0, 0}; !slices.Equal(got, want) {
		t.Fatalf("day by day: %v, want %v", got, want)
	}
	if d := mac.Days[0]; deref(d.Tools, "") != "0.11.0" || d.Before != nil {
		t.Errorf("the Saturday: %+v", d)
	}
	if d := mac.Days[1]; deref(d.Tools, "") != "0.12.0" || d.Before != nil {
		t.Errorf("the Sunday: %+v", d)
	}

	// Days of 24 hours back from the same end: the Saturday's sign falls into the Sunday.
	equal, err := s.VersionMap(ctx, edges[7], 7)
	if err != nil {
		t.Fatal(err)
	}
	if got := machineOf(t, equal, "mac", "claude"); got.Days[0].Tools != nil || deref(got.Days[1].Tools, "") != "0.12.0" || got.Days[1].Before == nil || len(equal.Edges) != 8 || equal.Edges[7].Sub(equal.Edges[6]) != 24*time.Hour {
		t.Errorf("days of 24 hours: %+v, edges %v", got.Days[:2], equal.Edges)
	}
}
