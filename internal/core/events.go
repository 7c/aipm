package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"sync"

	"github.com/7c/aipm/internal/api/gen"
)

// Bus fans out committed events to live subscribers (the SSE stream).
type Bus struct {
	mu   sync.Mutex
	subs map[chan gen.Event]struct{}
}

func newBus() *Bus { return &Bus{subs: map[chan gen.Event]struct{}{}} }

// Subscribe returns a channel of future events and a cancel function. A subscriber that
// falls behind is dropped (its channel is closed); it reconnects and replays from the log.
func (b *Bus) Subscribe() (<-chan gen.Event, func()) {
	ch := make(chan gen.Event, 256)
	b.mu.Lock()
	b.subs[ch] = struct{}{}
	b.mu.Unlock()
	return ch, func() {
		b.mu.Lock()
		if _, ok := b.subs[ch]; ok {
			delete(b.subs, ch)
			close(ch)
		}
		b.mu.Unlock()
	}
}

// Publish delivers ev to every subscriber without blocking.
func (b *Bus) Publish(ev gen.Event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for ch := range b.subs {
		select {
		case ch <- ev:
		default:
			delete(b.subs, ch)
			close(ch)
		}
	}
}

// evt describes an event to record.
type evt struct {
	Type     string
	Project  *projectRow
	PlanID   string
	ItemID   string
	Decision string
	Session  string
	Actor    string
	Summary  string
	Data     map[string]any
}

// emit stores the event in the log and queues it for publication after commit.
func (t *txn) emit(ctx context.Context, e evt) error {
	if e.Actor == "" {
		e.Actor = "system"
	}
	if e.Data == nil {
		e.Data = map[string]any{}
	}
	data, err := json.Marshal(e.Data)
	if err != nil {
		return err
	}
	now := t.s.now()
	var projectID, projectHandle any
	if e.Project != nil {
		projectID, projectHandle = e.Project.ID, e.Project.Handle
	}
	res, err := t.ExecContext(ctx, `INSERT INTO events
		(ts, type, project_id, project_handle, plan_id, item_id, decision_id, session_id, actor, summary, data)
		VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		ts(now), e.Type, projectID, projectHandle, emptyNull(e.PlanID), emptyNull(e.ItemID),
		emptyNull(e.Decision), emptyNull(e.Session), e.Actor, e.Summary, string(data))
	if err != nil {
		return err
	}
	if err := t.sessionReported(ctx, e, now); err != nil {
		return err
	}
	seq, _ := res.LastInsertId()
	ev := gen.Event{
		Seq: seq, Ts: now, Type: e.Type, Actor: e.Actor, Summary: e.Summary, Data: e.Data,
		PlanId: emptyPtr(e.PlanID), ItemId: emptyPtr(e.ItemID),
		DecisionId: emptyPtr(e.Decision), SessionId: emptyPtr(e.Session),
	}
	if e.Project != nil {
		ev.ProjectId, ev.ProjectHandle = &e.Project.ID, &e.Project.Handle
	}
	t.events = append(t.events, ev)
	return nil
}

func emptyNull(v string) any {
	if v == "" {
		return nil
	}
	return v
}

func emptyPtr(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

const eventCols = `seq, ts, type, project_id, project_handle, plan_id, item_id, decision_id, session_id, actor, summary, data`

func scanEvents(rows *sql.Rows) ([]gen.Event, error) {
	defer rows.Close()
	out := []gen.Event{}
	for rows.Next() {
		var (
			ev                                              gen.Event
			tsv, data                                       string
			projectID, handle, plan, item, decision, sessID sql.NullString
		)
		if err := rows.Scan(&ev.Seq, &tsv, &ev.Type, &projectID, &handle, &plan, &item, &decision, &sessID,
			&ev.Actor, &ev.Summary, &data); err != nil {
			return nil, err
		}
		ev.Ts = parseTS(tsv)
		ev.ProjectId, ev.ProjectHandle = strPtr(projectID), strPtr(handle)
		ev.PlanId, ev.ItemId, ev.DecisionId, ev.SessionId = strPtr(plan), strPtr(item), strPtr(decision), strPtr(sessID)
		ev.Data = map[string]any{}
		_ = json.Unmarshal([]byte(data), &ev.Data)
		out = append(out, ev)
	}
	return out, rows.Err()
}

// ListEvents returns the activity log, newest first.
func (s *Service) ListEvents(ctx context.Context, projectRef string, before int64, limit int) ([]gen.Event, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	where, args := "1=1", []any{}
	if projectRef != "" {
		p, err := s.projectByRef(ctx, s.db, projectRef)
		if err != nil {
			return nil, err
		}
		where += " AND project_id = ?"
		args = append(args, p.ID)
	}
	if before > 0 {
		where += " AND seq < ?"
		args = append(args, before)
	}
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, `SELECT `+eventCols+` FROM events WHERE `+where+` ORDER BY seq DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	return scanEvents(rows)
}

// EventsAfter returns events with seq greater than after, oldest first, for stream replay.
func (s *Service) EventsAfter(ctx context.Context, after int64, projectID string, limit int) ([]gen.Event, error) {
	where, args := "seq > ?", []any{after}
	if projectID != "" {
		where += " AND project_id = ?"
		args = append(args, projectID)
	}
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, `SELECT `+eventCols+` FROM events WHERE `+where+` ORDER BY seq ASC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	return scanEvents(rows)
}

// LastSeq returns the newest event sequence number.
func (s *Service) LastSeq(ctx context.Context) (int64, error) {
	var seq sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT MAX(seq) FROM events`).Scan(&seq)
	return seq.Int64, err
}

// ProjectIDForRef resolves a project ref to its id (used by the stream filter).
func (s *Service) ProjectIDForRef(ctx context.Context, ref string) (string, error) {
	p, err := s.projectByRef(ctx, s.db, ref)
	if err != nil {
		return "", err
	}
	return p.ID, nil
}
