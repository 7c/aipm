package core

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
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

// Heatmap says for each project in how many minutes of each step an agent was at work. The last
// step ends at until, or with the current hour.
func (s *Service) Heatmap(ctx context.Context, until time.Time, stepMinutes, steps int) (gen.Heatmap, error) {
	var out gen.Heatmap
	if stepMinutes != 60 && stepMinutes != 360 && stepMinutes != 1440 {
		return out, errBad("a step is 60, 360 or 1440 minutes, not %d", stepMinutes)
	}
	if steps < 1 || steps > maxHeatSteps {
		return out, errBad("1 to %d steps, not %d", maxHeatSteps, steps)
	}
	now, step := s.now().UTC(), time.Duration(stepMinutes)*time.Minute
	if until.IsZero() {
		until = now.Truncate(time.Hour).Add(time.Hour)
	}
	until = until.UTC()
	from := until.Add(-step * time.Duration(steps))
	spans, err := s.workSpans(ctx, from, until, now)
	if err != nil {
		return out, err
	}
	out = gen.Heatmap{From: from, Until: until, StepMinutes: stepMinutes, Projects: []gen.HeatmapProject{}}
	projects, err := s.allProjects(ctx, s.db, false)
	if err != nil {
		return out, err
	}
	var together []workSpan
	for _, p := range projects {
		row := gen.HeatmapProject{Id: p.ID, Handle: p.Handle, Name: p.Name, Theme: emptyPtr(p.Theme), Heat: heatIn(spans[p.ID], from, step, steps)}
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
	out.Together = heatIn(together, from, step, steps)
	slices.SortStableFunc(out.Projects, func(a, b gen.HeatmapProject) int {
		return cmp.Or(cmp.Compare(nearness(a), nearness(b)), cmp.Compare(b.Heat.TotalMinutes, a.Heat.TotalMinutes), cmp.Compare(a.Name, b.Name))
	})
	return out, nil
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
func heatIn(spans []workSpan, from time.Time, step time.Duration, steps int) gen.Heat {
	type edge struct {
		at time.Time
		by int
	}
	edges := make([]edge, 0, 2*len(spans))
	for _, w := range spans {
		edges = append(edges, edge{w.from, 1}, edge{w.to, -1})
	}
	slices.SortFunc(edges, func(a, b edge) int { return cmp.Or(a.at.Compare(b.at), cmp.Compare(a.by, b.by)) })
	covered := make([]time.Duration, steps)
	h := gen.Heat{Minutes: make([]int, steps), Most: make([]int, steps)}
	running := 0
	for i, e := range edges {
		if i > 0 && running > 0 {
			for at := edges[i-1].at; at.Before(e.at); {
				n := int(at.Sub(from) / step)
				if n >= steps {
					break
				}
				end := earliest(e.at, from.Add(step*time.Duration(n+1)))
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
