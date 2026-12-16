package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// Todos: the project's todo list, kept in AIPM instead of in a TODO.md.
//
// Every todo is for someone: the human, agents ("ai"), the system, or any other short name.
// A todo may recur; ticking a recurring todo off lets it rest until it is due again. Each
// todo can carry free key and value metadata.
//
// Agents and the human share the list, with one rule: what belongs to the human is the
// human's to tick off. An agent may file a todo for the human and later reword or withdraw
// it, but cannot tick it off, reopen it, reassign it, or touch one the human wrote.

const (
	ownerHuman  = "human"
	ownerAI     = "ai"
	ownerSystem = "system"

	maxTodoTitle   = 200
	maxTodoNotes   = 8000
	maxTodoMeta    = 20
	maxMetaValue   = 500
	maxTodosSynced = 500
)

var ownerAliases = map[string]string{
	"agent": ownerAI, "agents": ownerAI, "claude": ownerAI, "codex": ownerAI, "assistant": ownerAI, "bot": ownerAI,
	"me": ownerHuman, "user": ownerHuman, "owner": ownerHuman, "person": ownerHuman,
	"sys": ownerSystem, "automation": ownerSystem,
}

var (
	ownerRe   = regexp.MustCompile(`^[a-z][a-z0-9 _-]{0,23}$`)
	metaKeyRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,40}$`)
)

func normalizeOwner(raw string) (string, error) {
	owner := strings.Join(strings.Fields(strings.ToLower(raw)), " ")
	if alias, ok := ownerAliases[owner]; ok {
		owner = alias
	}
	if !ownerRe.MatchString(owner) {
		return "", errBad("%q is not a name a todo can be for; use human, ai, system or another short name", raw)
	}
	return owner, nil
}

func todoTitle(raw string) (string, error) {
	title := strings.Join(strings.Fields(raw), " ")
	switch {
	case title == "":
		return "", errBad("a todo needs a title")
	case len(title) > maxTodoTitle:
		return "", errBad("the todo title is too long (at most %d characters)", maxTodoTitle)
	case bareCode.MatchString(title):
		return "", errBad("%q is a code, not a title: say what is to be done in a few words (a human title is required)", title)
	}
	return title, nil
}

func todoMetadata(in *map[string]string) (string, error) {
	if in == nil || len(*in) == 0 {
		return "{}", nil
	}
	if len(*in) > maxTodoMeta {
		return "", errBad("a todo can carry at most %d pieces of metadata", maxTodoMeta)
	}
	for k, v := range *in {
		if !metaKeyRe.MatchString(k) {
			return "", errBad("metadata key %q must be a short name without spaces (letters, digits, _ . -)", k)
		}
		if len(v) > maxMetaValue {
			return "", errBad("metadata value of %q is too long (at most %d characters)", k, maxMetaValue)
		}
	}
	raw, err := json.Marshal(*in)
	return string(raw), err
}

func todoRecurrence(in *gen.TodoRecurrence) error {
	if in == nil {
		return nil
	}
	if in.Every < 1 || in.Every > 365 {
		return errBad("a todo can recur every 1 to 365 days, weeks or months")
	}
	switch in.Unit {
	case gen.Day, gen.Week, gen.Month:
		return nil
	}
	return errBad("a todo recurs by day, week or month, not by %q", in.Unit)
}

// nextDue is when a recurring todo is due again after it was done at t.
func nextDue(t time.Time, every int, unit string) time.Time {
	switch gen.TodoRecurrenceUnit(unit) {
	case gen.Week:
		return t.AddDate(0, 0, 7*every)
	case gen.Month:
		return addMonths(t, every)
	}
	return t.AddDate(0, 0, every)
}

// addMonths moves t on by n calendar months. A day the target month does not have becomes
// its last day: 31 January plus a month is 28 or 29 February, not 3 March.
func addMonths(t time.Time, n int) time.Time {
	y, m, d := t.Date()
	first := time.Date(y, m+time.Month(n), 1, t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), t.Location())
	if last := first.AddDate(0, 1, -1).Day(); d > last {
		d = last
	}
	return first.AddDate(0, 0, d-1)
}

// todoStateOf is the state a todo is in at now: a recurring todo that was done rests until
// it is due again; a one-time todo that was done is done.
func todoStateOf(recurring, done bool, due *time.Time, now time.Time) gen.TodoState {
	switch {
	case recurring && done && due != nil && due.After(now):
		return gen.TodoStateResting
	case !recurring && done:
		return gen.TodoStateDone
	}
	return gen.TodoStateOpen
}

// RecurrenceWords says a recurrence in plain words: "every week", "every 3 days".
func RecurrenceWords(r *gen.TodoRecurrence) string {
	if r == nil {
		return ""
	}
	if r.Every == 1 {
		return "every " + string(r.Unit)
	}
	return fmt.Sprintf("every %d %ss", r.Every, r.Unit)
}

const todoSelect = `SELECT t.id, t.project_id, p.handle, t.code, t.ref, t.title, t.notes, t.owner, t.recur_every, t.recur_unit,
	t.due_at, t.done_at, t.done_by, t.done_count, t.metadata, i.path, i.title, t.created_by, t.created_at, t.updated_at
	FROM todos t JOIN projects p ON p.id = t.project_id LEFT JOIN items i ON i.id = t.item_id`

func (s *Service) scanTodo(sc scanner, now time.Time) (gen.Todo, error) {
	var (
		t                                    gen.Todo
		ref, due, doneAt, doneBy, path, item sql.NullString
		unit                                 sql.NullString
		every                                sql.NullInt64
		meta, created, updated               string
	)
	if err := sc.Scan(&t.Id, &t.ProjectId, &t.ProjectHandle, &t.Code, &ref, &t.Title, &t.Notes, &t.Owner, &every, &unit,
		&due, &doneAt, &doneBy, &t.DoneCount, &meta, &path, &item, &t.CreatedBy, &created, &updated); err != nil {
		return t, err
	}
	t.Ref, t.DueAt, t.DoneAt, t.DoneBy = strPtr(ref), parseTSPtr(due), parseTSPtr(doneAt), strPtr(doneBy)
	t.ItemPath, t.ItemTitle = strPtr(path), strPtr(item)
	t.CreatedAt, t.UpdatedAt = parseTS(created), parseTS(updated)
	t.Metadata = map[string]string{}
	_ = json.Unmarshal([]byte(meta), &t.Metadata)
	if every.Valid && unit.Valid {
		t.Recurrence = &gen.TodoRecurrence{Every: int(every.Int64), Unit: gen.TodoRecurrenceUnit(unit.String)}
	}
	t.State = todoStateOf(t.Recurrence != nil, t.DoneAt != nil, t.DueAt, now)
	return t, nil
}

func (s *Service) todosWhere(ctx context.Context, db q, where string, args ...any) ([]gen.Todo, error) {
	rows, err := db.QueryContext(ctx, todoSelect+` WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	now := s.now()
	out := []gen.Todo{}
	for rows.Next() {
		t, err := s.scanTodo(rows, now)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// To be done first (what is due soonest on top), then resting, then finished.
	rank := map[gen.TodoState]int{gen.TodoStateOpen: 0, gen.TodoStateResting: 1, gen.TodoStateDone: 2}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if rank[a.State] != rank[b.State] {
			return rank[a.State] < rank[b.State]
		}
		if (a.DueAt != nil) != (b.DueAt != nil) && a.State == gen.TodoStateOpen {
			return a.DueAt != nil
		}
		if a.DueAt != nil && b.DueAt != nil && !a.DueAt.Equal(*b.DueAt) {
			return a.DueAt.Before(*b.DueAt)
		}
		return a.CreatedAt.Before(b.CreatedAt)
	})
	return out, nil
}

// GetTodo returns one todo by id.
func (s *Service) GetTodo(ctx context.Context, id string) (gen.Todo, error) {
	return s.todoByID(ctx, s.db, id)
}

func (s *Service) todoByID(ctx context.Context, db q, id string) (gen.Todo, error) {
	t, err := s.scanTodo(db.QueryRowContext(ctx, todoSelect+` WHERE t.id = ?`, id), s.now())
	if errors.Is(err, sql.ErrNoRows) {
		return t, errNotFound("todo %q not found", id)
	}
	return t, err
}

// ListTodos lists a project's todos, optionally only for one owner or in one state.
func (s *Service) ListTodos(ctx context.Context, projectRef, owner, state string) ([]gen.Todo, error) {
	proj, err := s.projectByRef(ctx, s.db, projectRef)
	if err != nil {
		return nil, err
	}
	where, args := `t.project_id = ?`, []any{proj.ID}
	if strings.TrimSpace(owner) != "" {
		o, err := normalizeOwner(owner)
		if err != nil {
			return nil, err
		}
		where += ` AND t.owner = ?`
		args = append(args, o)
	}
	all, err := s.todosWhere(ctx, s.db, where, args...)
	if err != nil || state == "" {
		return all, err
	}
	switch gen.TodoState(state) {
	case gen.TodoStateOpen, gen.TodoStateResting, gen.TodoStateDone:
	default:
		return nil, errBad("unknown todo state %q (use open, resting or done)", state)
	}
	out := []gen.Todo{}
	for _, t := range all {
		if string(t.State) == state {
			out = append(out, t)
		}
	}
	return out, nil
}

func todoLabel(t gen.Todo) string { return fmt.Sprintf("%s (%s)", t.Title, t.Code) }

func (s *Service) todoItemID(ctx context.Context, t *txn, proj *projectRow, path *string) (string, error) {
	if path == nil || strings.TrimSpace(*path) == "" {
		return "", nil
	}
	plan, err := s.planByRef(ctx, t, proj.ID, "")
	if err != nil {
		return "", err
	}
	item, err := s.findItem(ctx, t, plan, *path)
	if err != nil {
		return "", err
	}
	return item.ID, nil
}

type todoInput struct {
	title, notes, owner, metadata, itemID, ref string
	recurrence                                 *gen.TodoRecurrence
	due                                        *time.Time
}

func (s *Service) checkTodoInput(ctx context.Context, t *txn, proj *projectRow, in gen.TodoCreate, who Caller) (todoInput, error) {
	var out todoInput
	var err error
	if out.title, err = todoTitle(in.Title); err != nil {
		return out, err
	}
	out.notes = strings.TrimSpace(deref(in.Notes, ""))
	if len(out.notes) > maxTodoNotes {
		return out, errBad("the notes of a todo are too long (at most %d characters)", maxTodoNotes)
	}
	out.owner = ownerAI
	if who.Human {
		out.owner = ownerHuman
	}
	if in.Owner != nil && strings.TrimSpace(*in.Owner) != "" {
		if out.owner, err = normalizeOwner(*in.Owner); err != nil {
			return out, err
		}
	}
	if out.metadata, err = todoMetadata(in.Metadata); err != nil {
		return out, err
	}
	if err = todoRecurrence(in.Recurrence); err != nil {
		return out, err
	}
	out.recurrence, out.due = in.Recurrence, in.DueAt
	if out.itemID, err = s.todoItemID(ctx, t, proj, in.Item); err != nil {
		return out, err
	}
	out.ref = strings.TrimSpace(deref(in.Ref, ""))
	if len(out.ref) > 120 {
		return out, errBad("the ref of a todo is too long (at most 120 characters)")
	}
	if out.ref != "" {
		var id string
		err := t.QueryRowContext(ctx, `SELECT id FROM todos WHERE project_id = ? AND ref = ?`, proj.ID, out.ref).Scan(&id)
		if err == nil {
			taken, err := s.todoByID(ctx, t, id)
			if err != nil {
				return out, err
			}
			return out, errConflict("the ref %q is already used by %s; change that todo, or mirror it with the same ref", out.ref, todoLabel(taken))
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return out, err
		}
	}
	return out, nil
}

func (s *Service) insertTodo(ctx context.Context, t *txn, proj *projectRow, in todoInput, who Caller) (string, error) {
	var seq int
	if err := t.QueryRowContext(ctx, `UPDATE projects SET todo_seq = todo_seq + 1 WHERE id = ? RETURNING todo_seq`, proj.ID).Scan(&seq); err != nil {
		return "", err
	}
	now := s.now()
	id := newID("tod")
	var every, unit, due any
	if in.recurrence != nil {
		every, unit = in.recurrence.Every, string(in.recurrence.Unit)
		due = ts(now) // a recurring todo is due at once unless a first date is given
	}
	if in.due != nil {
		due = ts(*in.due)
	}
	if _, err := t.ExecContext(ctx, `INSERT INTO todos (id, project_id, code, ref, title, notes, owner, recur_every, recur_unit, due_at,
		metadata, item_id, created_by, created_at, updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		id, proj.ID, fmt.Sprintf("T%d", seq), emptyNull(in.ref), in.title, in.notes, in.owner, every, unit, due,
		in.metadata, emptyNull(in.itemID), who.Name(), ts(now), ts(now)); err != nil {
		return "", err
	}
	return id, nil
}

func (s *Service) emitTodo(ctx context.Context, t *txn, proj *projectRow, typ string, td gen.Todo, who Caller, what string) error {
	session := ""
	if !who.Human {
		session = agentSession(who.Session)
	}
	return t.emit(ctx, evt{Type: typ, Project: proj, Session: session, Actor: who.Name(),
		Summary: fmt.Sprintf("Todo %s for %s %s", todoLabel(td), td.Owner, what),
		Data:    map[string]any{"todo_id": td.Id, "code": td.Code, "owner": td.Owner}})
}

// CreateTodo adds a todo for who, the authenticated caller.
func (s *Service) CreateTodo(ctx context.Context, projectRef string, in gen.TodoCreate, who Caller) (gen.Todo, error) {
	var out gen.Todo
	err := s.write(ctx, func(t *txn) error {
		proj, err := s.projectByRef(ctx, t, projectRef)
		if err != nil {
			return err
		}
		checked, err := s.checkTodoInput(ctx, t, proj, in, who)
		if err != nil {
			return err
		}
		id, err := s.insertTodo(ctx, t, proj, checked, who)
		if err != nil {
			return err
		}
		if out, err = s.todoByID(ctx, t, id); err != nil {
			return err
		}
		return s.emitTodo(ctx, t, proj, "todo.created", out, who, "added")
	})
	return out, err
}

// mayChange enforces the one rule between agents and the human's todos. Whether the caller
// is the human is what the transport layer authenticated, never a name the caller gave.
func mayChange(td gen.Todo, who Caller, tick, reassign, other bool) error {
	if who.Human || td.Owner != ownerHuman {
		return nil
	}
	switch {
	case tick:
		return Forbidden("this todo belongs to the human: only they can tick it off or reopen it")
	case reassign:
		return Forbidden("this todo belongs to the human: an agent cannot give it to someone else")
	case other && td.CreatedBy == ownerHuman:
		return Forbidden("the human wrote this todo for themselves: an agent cannot change or remove it")
	}
	return nil
}

// setTodoDone ticks a todo off or reopens it and reports whether anything changed.
func (s *Service) setTodoDone(ctx context.Context, t *txn, td gen.Todo, done bool, who Caller) (bool, error) {
	now := s.now()
	if done {
		if td.State != gen.TodoStateOpen {
			return false, nil
		}
		var due any
		if td.DueAt != nil {
			due = ts(*td.DueAt)
		}
		if td.Recurrence != nil {
			due = ts(nextDue(now, td.Recurrence.Every, string(td.Recurrence.Unit)))
		}
		_, err := t.ExecContext(ctx, `UPDATE todos SET done_at = ?, done_by = ?, done_count = done_count + 1, due_at = ?, updated_at = ? WHERE id = ?`,
			ts(now), who.Name(), due, ts(now), td.Id)
		return true, err
	}
	if td.State == gen.TodoStateOpen {
		return false, nil
	}
	if td.Recurrence != nil {
		// Resting: due again now. That it was done before stays on record.
		_, err := t.ExecContext(ctx, `UPDATE todos SET due_at = ?, updated_at = ? WHERE id = ?`, ts(now), ts(now), td.Id)
		return true, err
	}
	_, err := t.ExecContext(ctx, `UPDATE todos SET done_at = NULL, done_by = NULL, updated_at = ? WHERE id = ?`, ts(now), td.Id)
	return true, err
}

// applyTodoPatch changes the fields of a todo that the patch names.
func (s *Service) applyTodoPatch(ctx context.Context, t *txn, td gen.Todo, in gen.TodoPatch, who Caller) (changed bool, err error) {
	set, args := []string{}, []any{}
	add := func(col string, v any) {
		set = append(set, col+" = ?")
		args = append(args, v)
	}
	if in.Title != nil {
		title, err := todoTitle(*in.Title)
		if err != nil {
			return false, err
		}
		if title != td.Title {
			add("title", title)
		}
	}
	if in.Notes != nil {
		notes := strings.TrimSpace(*in.Notes)
		if len(notes) > maxTodoNotes {
			return false, errBad("the notes of a todo are too long (at most %d characters)", maxTodoNotes)
		}
		if notes != td.Notes {
			add("notes", notes)
		}
	}
	if in.Owner != nil && strings.TrimSpace(*in.Owner) != "" {
		owner, err := normalizeOwner(*in.Owner)
		if err != nil {
			return false, err
		}
		if owner != td.Owner {
			if err := mayChange(td, who, false, true, false); err != nil {
				return false, err
			}
			add("owner", owner)
		}
	}
	if in.Metadata != nil {
		meta, err := todoMetadata(in.Metadata)
		if err != nil {
			return false, err
		}
		if old, _ := todoMetadata(&td.Metadata); meta != old {
			add("metadata", meta)
		}
	}
	// What the todo is after the change, to tell whether the change ticks it off or reopens it.
	now := s.now()
	before := todoStateOf(td.Recurrence != nil, td.DoneAt != nil, td.DueAt, now)
	recurring, done, due, dueChanged := td.Recurrence != nil, td.DoneAt != nil, td.DueAt, false
	switch {
	case deref(in.ClearRecurrence, false):
		if td.Recurrence != nil {
			add("recur_every", nil)
			add("recur_unit", nil)
			recurring = false
			if before == gen.TodoStateOpen {
				// Due (again): as a one-time todo it is still to be done. The count stays.
				add("done_at", nil)
				add("done_by", nil)
				done = false
			}
		}
	case in.Recurrence != nil && (td.Recurrence == nil || *in.Recurrence != *td.Recurrence):
		if err := todoRecurrence(in.Recurrence); err != nil {
			return false, err
		}
		add("recur_every", in.Recurrence.Every)
		add("recur_unit", string(in.Recurrence.Unit))
		recurring = true
		if td.Recurrence == nil {
			// A one-time todo that becomes recurring starts a new round now.
			add("done_at", nil)
			add("done_by", nil)
			done, due, dueChanged = false, &now, true
		}
	}
	switch {
	case deref(in.ClearDue, false):
		due, dueChanged = nil, dueChanged || due != nil
	case in.DueAt != nil:
		due, dueChanged = in.DueAt, dueChanged || due == nil || !due.Equal(*in.DueAt)
	}
	if dueChanged {
		var v any
		if due != nil {
			v = ts(*due)
		}
		add("due_at", v)
	}
	if len(set) == 0 {
		return false, nil
	}
	if err := mayChange(td, who, false, false, true); err != nil {
		return false, err
	}
	if todoStateOf(recurring, done, due, now) != before {
		if err := mayChange(td, who, true, false, false); err != nil {
			return false, Forbidden(err.Error() + ", also not by changing when it is due or how often it comes back")
		}
	}
	add("updated_at", ts(now))
	args = append(args, td.Id)
	_, err = t.ExecContext(ctx, `UPDATE todos SET `+strings.Join(set, ", ")+` WHERE id = ?`, args...)
	return true, err
}

// UpdateTodo changes a todo, ticks it off or reopens it.
func (s *Service) UpdateTodo(ctx context.Context, id string, in gen.TodoPatch, who Caller) (gen.Todo, error) {
	var out gen.Todo
	err := s.write(ctx, func(t *txn) error {
		td, err := s.todoByID(ctx, t, id)
		if err != nil {
			return err
		}
		proj, err := s.projectByRef(ctx, t, td.ProjectId)
		if err != nil {
			return err
		}
		changed, err := s.applyTodoPatch(ctx, t, td, in, who)
		if err != nil {
			return err
		}
		if changed {
			if td, err = s.todoByID(ctx, t, id); err != nil {
				return err
			}
			if err := s.emitTodo(ctx, t, proj, "todo.updated", td, who, "changed"); err != nil {
				return err
			}
		}
		if in.Done != nil {
			if err := mayChange(td, who, true, false, false); err != nil {
				return err
			}
			ticked, err := s.setTodoDone(ctx, t, td, *in.Done, who)
			if err != nil {
				return err
			}
			if ticked {
				if td, err = s.todoByID(ctx, t, id); err != nil {
					return err
				}
				typ, what := "todo.done", "done"
				if !*in.Done {
					typ, what = "todo.reopened", "reopened"
				} else if td.Recurrence != nil {
					what = "done; it comes back " + RecurrenceWords(td.Recurrence)
				}
				if err := s.emitTodo(ctx, t, proj, typ, td, who, what); err != nil {
					return err
				}
			}
		}
		out, err = s.todoByID(ctx, t, id)
		return err
	})
	return out, err
}

// DeleteTodo removes a todo.
func (s *Service) DeleteTodo(ctx context.Context, id string, who Caller) error {
	return s.write(ctx, func(t *txn) error {
		td, err := s.todoByID(ctx, t, id)
		if err != nil {
			return err
		}
		if err := mayChange(td, who, false, false, true); err != nil {
			return err
		}
		proj, err := s.projectByRef(ctx, t, td.ProjectId)
		if err != nil {
			return err
		}
		if _, err := t.ExecContext(ctx, `DELETE FROM todos WHERE id = ?`, id); err != nil {
			return err
		}
		return s.emitTodo(ctx, t, proj, "todo.deleted", td, who, "removed")
	})
}

// SyncTodos mirrors a list an agent keeps: entries are matched by ref, created or updated,
// and with prune the mirrored ones that are gone are removed. What belongs to the human is
// never ticked off, reopened or removed here.
func (s *Service) SyncTodos(ctx context.Context, projectRef string, in gen.TodoSync, who Caller) ([]gen.Todo, error) {
	if len(in.Todos) > maxTodosSynced {
		return nil, errBad("at most %d todos can be mirrored in one call", maxTodosSynced)
	}
	var projectID string
	err := s.write(ctx, func(t *txn) error {
		proj, err := s.projectByRef(ctx, t, projectRef)
		if err != nil {
			return err
		}
		projectID = proj.ID
		seen := map[string]bool{}
		for _, e := range in.Todos {
			ref := strings.TrimSpace(e.Ref)
			if ref == "" {
				return errBad("every mirrored todo needs a ref: your own stable key for it (todo %q has none)", e.Title)
			}
			if seen[ref] {
				return errBad("ref %q is used twice in this list", ref)
			}
			seen[ref] = true
			create := gen.TodoCreate{Title: e.Title, Notes: e.Notes, Owner: e.Owner, Recurrence: e.Recurrence, DueAt: e.DueAt,
				Metadata: e.Metadata, Item: e.Item, Ref: &ref}
			var id string
			err := t.QueryRowContext(ctx, `SELECT id FROM todos WHERE project_id = ? AND ref = ?`, proj.ID, ref).Scan(&id)
			existed := err == nil
			switch {
			case errors.Is(err, sql.ErrNoRows):
				checked, err := s.checkTodoInput(ctx, t, proj, create, who)
				if err != nil {
					return err
				}
				if id, err = s.insertTodo(ctx, t, proj, checked, who); err != nil {
					return err
				}
				td, err := s.todoByID(ctx, t, id)
				if err != nil {
					return err
				}
				if err := s.emitTodo(ctx, t, proj, "todo.created", td, who, "added"); err != nil {
					return err
				}
			case err != nil:
				return err
			default:
				td, err := s.todoByID(ctx, t, id)
				if err != nil {
					return err
				}
				patch := gen.TodoPatch{Title: &e.Title, Notes: e.Notes, Owner: e.Owner, Recurrence: e.Recurrence, DueAt: e.DueAt, Metadata: e.Metadata}
				if mayChange(td, who, false, false, true) != nil {
					continue // the human's own todo: left exactly as it is
				}
				if td.Owner == ownerHuman && !who.Human {
					patch.Owner = nil // stays with the human
				}
				if td.Recurrence != nil && td.DoneAt != nil {
					// For a recurring todo the list's date is its first due date. Once it was
					// done the next one is counted from then, so a repeated mirror keeps it.
					patch.DueAt = nil
				}
				changed, err := s.applyTodoPatch(ctx, t, td, patch, who)
				var refused *Error
				if errors.As(err, &refused) && refused.Status == http.StatusForbidden {
					continue // it would tick off or reopen the human's todo: left exactly as it is
				}
				if err != nil {
					return err
				}
				if changed {
					if td, err = s.todoByID(ctx, t, id); err != nil {
						return err
					}
					if err := s.emitTodo(ctx, t, proj, "todo.updated", td, who, "changed"); err != nil {
						return err
					}
				}
			}
			if e.Done != nil {
				td, err := s.todoByID(ctx, t, id)
				if err != nil {
					return err
				}
				if mayChange(td, who, true, false, false) != nil {
					continue
				}
				if existed && td.Recurrence != nil {
					// A list cannot tell this round from the last one: ticking off
					// a round of a recurring todo is todo_update's job, never a repeated mirror's.
					continue
				}
				if !*e.Done && td.State == gen.TodoStateResting {
					continue // done for this round, not for good: it comes back by itself
				}
				ticked, err := s.setTodoDone(ctx, t, td, *e.Done, who)
				if err != nil {
					return err
				}
				if ticked {
					td, _ = s.todoByID(ctx, t, id)
					typ, what := "todo.done", "done"
					if !*e.Done {
						typ, what = "todo.reopened", "reopened"
					}
					if err := s.emitTodo(ctx, t, proj, typ, td, who, what); err != nil {
						return err
					}
				}
			}
		}
		if deref(in.Prune, false) {
			// Mirrored by any agent session (sessions come and go, the list stays), never the human's.
			mirrored, err := s.todosWhere(ctx, t, `t.project_id = ? AND t.ref IS NOT NULL AND t.created_by != 'human' AND t.owner != 'human'`, proj.ID)
			if err != nil {
				return err
			}
			for _, td := range mirrored {
				if seen[deref(td.Ref, "")] {
					continue
				}
				if _, err := t.ExecContext(ctx, `DELETE FROM todos WHERE id = ?`, td.Id); err != nil {
					return err
				}
				if err := s.emitTodo(ctx, t, proj, "todo.deleted", td, who, "removed (no longer in the mirrored list)"); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.todosWhere(ctx, s.db, `t.project_id = ?`, projectID)
}

// todoBrief is the todo part of the text agents get about a project.
func (s *Service) todoBrief(ctx context.Context, proj *projectRow) (string, error) {
	todos, err := s.todosWhere(ctx, s.db, `t.project_id = ?`, proj.ID)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	forHuman, shown := 0, 0
	for _, td := range todos {
		if td.State != gen.TodoStateOpen {
			continue
		}
		if td.Owner == ownerHuman {
			forHuman++
			continue
		}
		if shown == 0 {
			b.WriteString("\nTodos (kept in AIPM; use the todo tools, not a TODO.md):\n")
		}
		shown++
		if shown > 15 {
			continue
		}
		fmt.Fprintf(&b, "- %s, for %s", todoLabel(td), td.Owner)
		if td.Recurrence != nil {
			fmt.Fprintf(&b, ", %s", RecurrenceWords(td.Recurrence))
		}
		b.WriteString("\n")
	}
	if shown > 15 {
		fmt.Fprintf(&b, "- and %d more\n", shown-15)
	}
	if forHuman > 0 {
		if shown == 0 {
			b.WriteString("\nTodos:\n")
		}
		if forHuman == 1 {
			b.WriteString("- 1 todo is for the human (only they can tick it off)\n")
		} else {
			fmt.Fprintf(&b, "- %d todos are for the human (only they can tick them off)\n", forHuman)
		}
	}
	return b.String(), nil
}
