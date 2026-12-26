package core

import (
	"context"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// Plans grow while agents work on them. How much came in against how much got done says whether a
// project comes to an end. It is counted in modules, as the progress beside it.
const (
	scopeWeek = 7 * 24 * time.Hour
	scopeDays = 56
	// An agent may upload a plan in several steps; what comes in the first hour is its beginning.
	planBegins = time.Hour
)

// moduleTimes is when a module came into its plan, and when it was done (zero while it is not).
type moduleTimes struct{ added, done time.Time }

// modulesOf lists the modules of all plans of a project, without those that were skipped and
// those that an abandoned plan left undone.
func (s *Service) modulesOf(ctx context.Context, db q, projectID string) ([]moduleTimes, error) {
	rows, err := db.QueryContext(ctx, `SELECT i.created_at, CASE WHEN i.status = 'done' THEN COALESCE(i.finished_at, i.updated_at) ELSE '' END
		FROM items i JOIN plans p ON p.id = i.plan_id
		WHERE p.project_id = ? AND i.depth = 1 AND i.status != 'skipped' AND (i.status = 'done' OR p.status != 'abandoned')`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []moduleTimes
	for rows.Next() {
		var added, done string
		if err := rows.Scan(&added, &done); err != nil {
			return nil, err
		}
		m := moduleTimes{added: parseTS(added)}
		if done != "" {
			m.done = parseTS(done)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// week counts what came in and what got done in the last 7 days.
func (s *Service) week(modules []moduleTimes) gen.WorkFlow {
	var out gen.WorkFlow
	since := s.now().Add(-scopeWeek)
	for _, m := range modules {
		if m.added.After(since) {
			out.Added++
		}
		if m.done.After(since) {
			out.Done++
		}
	}
	return out
}

// scope counts, for each day until now, the modules that were planned and those that were done.
func (s *Service) scope(modules []moduleTimes) []gen.ScopeDay {
	out := []gen.ScopeDay{}
	if len(modules) == 0 {
		return out
	}
	now := s.now()
	first := now
	for _, m := range modules {
		if m.added.Before(first) {
			first = m.added
		}
	}
	const day = 24 * time.Hour
	// Whole days back from now, as long as there was a module.
	days := min(int(now.Sub(first)/day), scopeDays)
	for ; days >= 0; days-- {
		at := now.Add(-time.Duration(days) * day)
		d := gen.ScopeDay{At: at}
		for _, m := range modules {
			if !m.added.After(at) {
				d.Planned++
			}
			if !m.done.IsZero() && !m.done.After(at) {
				d.Done++
			}
		}
		out = append(out, d)
	}
	return out
}

// addedLater counts the modules of a plan that were not there when it began.
func addedLater(items []itemRow, created time.Time) int {
	n := 0
	for i := range items {
		if items[i].Depth == 1 && items[i].Status != stSkipped && items[i].CreatedAt.After(created.Add(planBegins)) {
			n++
		}
	}
	return n
}
