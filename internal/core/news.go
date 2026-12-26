package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// itemNews is what the event log says about one module or phase since the human last looked.
type itemNews struct {
	from      string // its status when they looked, "" while it did not move
	noted     bool
	questions []string
	seq       int64 // the event by an agent that changed it last
}

// GetProjectNews names the modules and phases of a project that agents changed since the human
// last looked, so that they can go from one to the next. The current plan comes first.
func (s *Service) GetProjectNews(ctx context.Context, project string) (gen.ProjectNews, error) {
	out := gen.ProjectNews{Items: []gen.NewsItem{}, Questions: []gen.NewsQuestion{}}
	p, err := s.projectByRef(ctx, s.db, project)
	if err != nil {
		return out, err
	}
	if out.SinceSeq, out.Since, err = s.caughtUp(ctx, s.db); err != nil {
		return out, err
	}
	seen, err := s.projectsSeen(ctx, s.db)
	if err != nil {
		return out, err
	}
	if m := seen[p.ID]; m.seq > out.SinceSeq {
		out.SinceSeq, out.Since = m.seq, m.at
	}
	// Read before everything else: what comes in between is shown again rather than missed.
	if err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), 0) FROM events`).Scan(&out.Seq); err != nil {
		return out, err
	}
	// What was written after the last event they saw is new. Changes are made one after the other.
	var boundary sql.NullString
	err = s.db.QueryRowContext(ctx, `SELECT ts FROM events WHERE seq <= ? ORDER BY seq DESC LIMIT 1`, out.SinceSeq).Scan(&boundary)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	changed, asked, err := s.itemChanges(ctx, p.ID, out.SinceSeq)
	if err != nil {
		return out, err
	}

	plans, err := s.plansForProject(ctx, s.db, p.ID)
	if err != nil {
		return out, err
	}
	if active := activePlan(plans); active != nil {
		current := *active
		rest := make([]planRow, 0, len(plans))
		for _, pl := range plans {
			if pl.ID != current.ID {
				rest = append(rest, pl)
			}
		}
		plans = append([]planRow{current}, rest...)
	}
	for _, pl := range plans {
		added, err := s.itemsAddedAfter(ctx, pl.ID, parseTS(boundary.String), out.SinceSeq)
		if err != nil {
			return out, err
		}
		rows, err := s.itemsForPlan(ctx, s.db, pl.ID)
		if err != nil {
			return out, err
		}
		for _, it := range inTreeOrder(rows) {
			n, isNew := changed[it.ID], added[it.ID] > 0
			if n == nil {
				n = &itemNews{}
			}
			moved := !isNew && n.from != "" && n.from != it.Status
			if n.seq == 0 && !isNew || !isNew && !moved && !n.noted && len(n.questions) == 0 {
				continue
			}
			line := gen.NewsItem{PlanCode: pl.Code, PlanTitle: pl.Title, Path: it.Path, Ref: it.Ref, Title: it.Title,
				Status: gen.ItemStatus(it.Status), Added: isNew, Questions: n.questions, Seq: max(n.seq, added[it.ID])}
			if line.Questions == nil {
				line.Questions = []string{}
			}
			if moved {
				line.From = ptr(gen.ItemStatus(n.from))
			}
			if n.noted {
				line.Note = strPtr(it.Note)
			}
			out.Items = append(out.Items, line)
		}
	}
	for _, id := range asked {
		d, err := s.decisionByRef(ctx, s.db, id)
		if isNotFound(err) {
			continue // the plan it belonged to is gone, and it with it
		}
		if err != nil {
			return out, err
		}
		q := gen.NewsQuestion{Code: d.Code, Question: d.Question, Status: d.Status, ItemPath: d.ItemPath}
		for i := range plans {
			if d.PlanId != nil && plans[i].ID == *d.PlanId {
				q.PlanCode = &plans[i].Code
			}
		}
		out.Questions = append(out.Questions, q)
	}
	return out, nil
}

// itemChanges follows the events of a project after one: what became of each module and phase, by
// id, and the questions that were asked, oldest first.
func (s *Service) itemChanges(ctx context.Context, projectID string, after int64) (map[string]*itemNews, []string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT e.seq, e.type, e.actor, COALESCE(e.item_id, ''), COALESCE(e.decision_id, ''), COALESCE(d.code, ''), e.data
		FROM events e LEFT JOIN decisions d ON d.id = e.decision_id
		WHERE e.project_id = ? AND e.seq > ? AND e.type IN ('item.status', 'item.updated', 'decision.asked') ORDER BY e.seq`, projectID, after)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	changed, asked := map[string]*itemNews{}, []string{}
	for rows.Next() {
		var seq int64
		var typ, actor, itemID, decisionID, code, data string
		if err := rows.Scan(&seq, &typ, &actor, &itemID, &decisionID, &code, &data); err != nil {
			return nil, nil, err
		}
		if typ == "decision.asked" {
			asked = append(asked, decisionID)
		}
		if itemID == "" {
			continue
		}
		n := changed[itemID]
		if n == nil {
			n = &itemNews{}
			changed[itemID] = n
		}
		var d struct {
			From   string
			Status string
			Note   bool
		}
		_ = json.Unmarshal([]byte(data), &d)
		// Where it stood when they looked is where the first change took it from, also when that
		// change was their own: an answer releases the work it blocked.
		if typ == "item.status" && n.from == "" {
			n.from = d.From
		}
		if actor == ownerHuman {
			continue
		}
		n.seq = seq
		switch {
		case typ == "decision.asked" && code != "":
			n.questions = append(n.questions, code)
		case d.Note || typ == "item.updated" && d.Status != "": // up to 0.9 only the latter said so
			n.noted = true
		}
	}
	return changed, asked, rows.Err()
}

// itemsAddedAfter are the items of a plan that were not there at a moment, each with the event that
// brought it, or came next. (Times are compared as times: as texts they are of unequal length.)
func (s *Service) itemsAddedAfter(ctx context.Context, planID string, moment time.Time, after int64) (map[string]int64, error) {
	out := map[string]int64{}
	created := map[string]time.Time{}
	if err := s.eachRow(ctx, `SELECT id, created_at FROM items WHERE plan_id = ?`, []any{planID}, func(id, at string) {
		if t := parseTS(at); t.After(moment) {
			created[id] = t
		}
	}); err != nil || len(created) == 0 {
		return out, err
	}
	err := s.eachRow(ctx, `SELECT CAST(seq AS TEXT), ts FROM events WHERE plan_id = ? AND seq > ? ORDER BY seq`, []any{planID, after}, func(seqText, at string) {
		seq, _ := strconv.ParseInt(seqText, 10, 64)
		for id, t := range created {
			if out[id] == 0 && !parseTS(at).Before(t) {
				out[id] = seq
			}
		}
	})
	return out, err
}

// eachRow calls do with the two texts of every row.
func (s *Service) eachRow(ctx context.Context, query string, args []any, do func(a, b string)) error {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var a, b string
		if err := rows.Scan(&a, &b); err != nil {
			return err
		}
		do(a, b)
	}
	return rows.Err()
}

// inTreeOrder puts the items of a plan in the order the roadmap has them: each before its parts.
func inTreeOrder(rows []itemRow) []itemRow {
	children := map[string][]itemRow{}
	for _, it := range rows {
		children[it.ParentID] = append(children[it.ParentID], it)
	}
	out := make([]itemRow, 0, len(rows))
	var walk func(parent string)
	walk = func(parent string) {
		for _, it := range children[parent] {
			out = append(out, it)
			walk(it.ID)
		}
	}
	walk("")
	return out
}
