package core

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// The heatmap says when agents were at work in each project. It is read from what the log has
// anyway: every session says when it starts to work and when it stops.

const (
	maxHeatSteps = 60
	// A session that began to work before the first step still counts in it. None works longer
	// without a sign in the log than this.
	heatLookBack = 36 * time.Hour
)

// workSpan is a time in which one session was at work.
type workSpan struct{ from, to time.Time }

// workChange is one line of the log about a session.
type workChange struct {
	at                      time.Time
	project, session, state string
	until                   time.Time // set when what came next was deleted with another project
	// What the session does now, and since when.
	now   string
	since time.Time
}

// Heatmap says for each project in how many minutes of each step an agent was at work, in equal
// steps: the last one ends at until, or with the current hour.
func (s *Service) Heatmap(ctx context.Context, until time.Time, stepMinutes, steps int) (gen.Heatmap, error) {
	if stepMinutes != 60 && stepMinutes != 360 && stepMinutes != 1440 {
		return gen.Heatmap{}, errBad("a step is 60, 360 or 1440 minutes, not %d", stepMinutes)
	}
	if steps < 1 || steps > maxHeatSteps {
		return gen.Heatmap{}, errBad("1 to %d steps, not %d", maxHeatSteps, steps)
	}
	if until.IsZero() {
		until = s.now().UTC().Truncate(time.Hour).Add(time.Hour)
	}
	return s.HeatmapBetween(ctx, equalSteps(until, time.Duration(stepMinutes)*time.Minute, steps), stepMinutes)
}

// HeatmapBetween is the heatmap in steps that the caller names by their edges, one more than
// there are steps: the days and quarters of a day of its own clock are not all equally long.
// stepMinutes says how long a step usually is.
func (s *Service) HeatmapBetween(ctx context.Context, edges []time.Time, stepMinutes int) (gen.Heatmap, error) {
	var out gen.Heatmap
	if stepMinutes != 60 && stepMinutes != 360 && stepMinutes != 1440 {
		return out, errBad("a step is 60, 360 or 1440 minutes, not %d", stepMinutes)
	}
	edges, err := stepEdges(edges, maxHeatSteps, 2*time.Duration(stepMinutes)*time.Minute, "step")
	if err != nil {
		return out, err
	}
	now, steps := s.now().UTC(), len(edges)-1
	from, until := edges[0], edges[steps]
	spans, err := s.workSpans(ctx, from, until, now)
	if err != nil {
		return out, err
	}
	out = gen.Heatmap{From: from, Until: until, StepMinutes: stepMinutes, Edges: edges, Projects: []gen.HeatmapProject{}}
	projects, err := s.allProjects(ctx, s.db, false)
	if err != nil {
		return out, err
	}
	var together []workSpan
	for _, p := range projects {
		row := gen.HeatmapProject{Id: p.ID, Handle: p.Handle, Name: p.Name, Theme: emptyPtr(p.Theme), Heat: heatIn(spans[p.ID], edges)}
		together = append(together, spans[p.ID]...)
		open, err := s.sessionsWhere(ctx, s.db, `project_id = ? AND state != 'ended' ORDER BY last_seen DESC`, p.ID)
		if err != nil {
			return out, err
		}
		if row.Presence, row.LastSignAt, err = s.presence(ctx, s.db, p.ID, open); err != nil {
			return out, err
		}
		row.Sessions = s.sessionsThere(open, p)
		out.Projects = append(out.Projects, row)
	}
	out.Together = heatIn(together, edges)
	slices.SortStableFunc(out.Projects, func(a, b gen.HeatmapProject) int {
		return cmp.Or(cmp.Compare(nearness(a), nearness(b)), cmp.Compare(b.Heat.TotalMinutes, a.Heat.TotalMinutes), cmp.Compare(a.Name, b.Name))
	})
	return out, nil
}

// equalSteps are the edges of steps of one length, the last of which ends at until.
func equalSteps(until time.Time, step time.Duration, steps int) []time.Time {
	edges := make([]time.Time, steps+1)
	for i := range edges {
		edges[i] = until.Add(-step * time.Duration(steps-i))
	}
	return edges
}

// stepEdges checks the edges of the steps of a map and gives them in UTC: one more than there
// are steps, at most `most` steps, none that begins before the one before it, none longer than
// longest, and all of it within the calendar. A step may be empty: a calendar that left out a
// day has one.
func stepEdges(edges []time.Time, most int, longest time.Duration, step string) ([]time.Time, error) {
	// Nothing between two commas of a list is read as no time at all, which is also the first
	// moment of the year 1: nobody asks for that one.
	for i, e := range edges {
		if e.IsZero() {
			return nil, errBad("edge %d is empty: every edge is a date and a time, such as 2027-03-28T22:00:00Z", i+1)
		}
	}
	if len(edges) < 2 || len(edges) > most+1 {
		return nil, errBad("2 to %d edges, for 1 to %d %ss, not %d", most+1, most, step, len(edges))
	}
	out := make([]time.Time, len(edges))
	for i, e := range edges {
		out[i] = e.UTC()
	}
	if err := inCalendar(out[0], out[len(out)-1]); err != nil {
		return nil, err
	}
	for i := 1; i < len(out); i++ {
		if out[i].Before(out[i-1]) {
			return nil, errBad("edge %d lies before the one before it: they go from the beginning of the first %s to the end of the last", i+1, step)
		}
		if out[i].Sub(out[i-1]) > longest {
			return nil, errBad("%s %d is longer than %s: that is no %s of a calendar", step, i, durationWords(longest), step)
		}
	}
	return out, nil
}

// durationWords is "2 hours" or "48 hours".
func durationWords(d time.Duration) string {
	if hours := int(d / time.Hour); hours != 1 {
		return fmt.Sprintf("%d hours", hours)
	}
	return "1 hour"
}

// inCalendar refuses a stretch of time that the answer could not name: what is written down has
// the years 0 to 9999, in UTC.
func inCalendar(from, until time.Time) error {
	if from.UTC().Year() < 0 || until.UTC().Year() > 9999 {
		return errBad("that time is outside the calendar: what is shown begins in the year 0 at the earliest and ends in the year 9999 at the latest, in UTC")
	}
	return nil
}

// nearness sorts the projects: an agent at work, one that is there, none.
func nearness(p gen.HeatmapProject) int {
	switch {
	case len(p.Sessions) > 0 && p.Sessions[0].State == gen.SessionWorking:
		return 0
	case p.Presence == gen.InProgress:
		return 1
	}
	return 2
}

// sessionsThere are the open sessions that are there now, as presence counts them; those at work first.
func (s *Service) sessionsThere(open []*sessionRow, p *projectRow) []gen.Session {
	out := []gen.Session{}
	for _, sess := range open {
		if sess.State == sessWorking || s.isThere(sess) {
			out = append(out, s.buildSession(sess, p))
		}
	}
	slices.SortStableFunc(out, func(a, b gen.Session) int {
		atWork := func(x gen.Session) int {
			if x.State == gen.SessionWorking {
				return 0
			}
			return 1
		}
		return cmp.Compare(atWork(a), atWork(b))
	})
	return out
}

// workSpans reads from the log when sessions were at work between from and until, by project. The
// log is read from its end and only as far as needed: it grows for ever.
func (s *Service) workSpans(ctx context.Context, from, until, now time.Time) (map[string][]workSpan, error) {
	// An agent may register its project in the middle of its first turn. The log has none for what
	// came before; it was work on that project all the same.
	rows, err := s.db.QueryContext(ctx, `SELECT e.ts, e.type, COALESCE(e.project_id, s.project_id, ''), e.session_id, e.data,
			COALESCE(s.state, ''), COALESCE(s.state_since, '')
		FROM events e LEFT JOIN sessions s ON s.id = e.session_id
		WHERE e.type IN ('session.started', 'session.state', 'session.ended') AND e.session_id IS NOT NULL ORDER BY e.seq DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var changes []workChange // the latest first
	for rows.Next() {
		var c workChange
		var at, kind, data, since string
		if err := rows.Scan(&at, &kind, &c.project, &c.session, &data, &c.now, &since); err != nil {
			return nil, err
		}
		c.since = parseTS(since)
		if c.at = parseTS(at); c.at.Before(from.Add(-heatLookBack)) {
			break
		}
		var d struct {
			State string `json:"state"`
			Since string `json:"silent_since"`
			Until string `json:"until"`
		}
		_ = json.Unmarshal([]byte(data), &d)
		c.state, c.until = d.State, parseTS(d.Until)
		if d.Since != "" { // it was found silent later than it counts as gone
			c.at = parseTS(d.Since)
		}
		changes = append(changes, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := map[string][]workSpan{}
	ends := map[string]time.Time{} // when what a session did next began
	for _, c := range changes {
		to, ok := ends[c.session]
		if !ok {
			// Nothing came after it, so it still goes on. Unless the log lost the end: it goes with the
			// project it was in, when that is deleted.
			if to = now; c.now != sessWorking {
				to = latest(c.at, c.since)
			}
		}
		if to = earliest(to, now); !c.until.IsZero() {
			to = earliest(to, c.until)
		}
		ends[c.session] = c.at
		if c.state != sessWorking || c.project == "" {
			continue
		}
		if w := (workSpan{latest(c.at, from), earliest(to, until)}); w.from.Before(w.to) {
			out[c.project] = append(out[c.project], w)
		}
	}
	return out, nil
}

func latest(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func earliest(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// heatIn counts for each step the minutes in which one or more of the spans run, and how many run
// at once at most. A step in which somebody worked for a second has at least one minute.
func heatIn(spans []workSpan, edges []time.Time) gen.Heat {
	type edge struct {
		at time.Time
		by int
	}
	changes := make([]edge, 0, 2*len(spans))
	for _, w := range spans {
		changes = append(changes, edge{w.from, 1}, edge{w.to, -1})
	}
	slices.SortFunc(changes, func(a, b edge) int { return cmp.Or(a.at.Compare(b.at), cmp.Compare(a.by, b.by)) })
	steps := len(edges) - 1
	covered := make([]time.Duration, steps)
	h := gen.Heat{Minutes: make([]int, steps), Most: make([]int, steps)}
	running := 0
	for i, e := range changes {
		if i > 0 && running > 0 {
			for at := changes[i-1].at; at.Before(e.at); {
				// The step that at lies in: the last one that has begun. Steps without length
				// before it are passed over.
				n := sort.Search(len(edges), func(k int) bool { return edges[k].After(at) }) - 1
				if n < 0 {
					at = earliest(e.at, edges[0])
					continue
				}
				if n >= steps {
					break
				}
				end := earliest(e.at, edges[n+1])
				covered[n] += end.Sub(at)
				h.Most[n] = max(h.Most[n], running)
				at = end
			}
		}
		running += e.by
	}
	for i, d := range covered {
		if d >= time.Second {
			h.Minutes[i] = max(1, int(d.Round(time.Minute)/time.Minute))
			h.TotalMinutes += h.Minutes[i]
		}
	}
	return h
}
