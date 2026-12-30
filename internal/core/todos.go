package core

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// Todos: the project's todo list on the board. Its main copy is the TODO.md in the project,
// which agents keep and mirror here (SyncTodos), so the list outlives what AIPM stores.
//
// Every todo is for someone: the human, agents ("ai"), the system, or any other short name.
// A todo may recur; ticking a recurring todo off lets it rest until it is due again. Each
// todo can carry free key and value metadata.
//
// Agents and the human share the list. An agent may file a todo for the human, reword or
// withdraw it, and tick off any of the human's todos, as agents keep TODO.md themselves (the
// human, 2026-12-22). It may reopen what an agent ticked off, never what the human did, and it
// cannot give the human's todo to someone else or change or remove one the human wrote.

const (
	ownerHuman  = "human"
	ownerAI     = "ai"
	ownerSystem = "system"

	maxTodoTitle   = 200
	maxTodoNotes   = 8000
	maxTodoMeta    = 20
	maxMetaValue   = 500
	maxTodosSynced = 2000 // a TODO.md keeps what is finished
)

var ownerAliases = map[string]string{
	"agent": ownerAI, "agents": ownerAI, "claude": ownerAI, "codex": ownerAI, "assistant": ownerAI, "bot": ownerAI,
	"me": ownerHuman, "user": ownerHuman, "owner": ownerHuman, "person": ownerHuman,
	"sys": ownerSystem, "automation": ownerSystem,
}

var (
	ownerRe   = regexp.MustCompile(`^[a-z][a-z0-9 _-]{0,23}$`)
	metaKeyRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,40}$`)
	todoCode  = regexp.MustCompile(`^[Tt]([1-9][0-9]{0,5})$`)
)

// codeOf reads a ref that is the code of a todo: "T5" and 5, or "" when it is another key.
func codeOf(ref string) (string, int) {
	m := todoCode.FindStringSubmatch(ref)
	if m == nil {
		return "", 0
	}
	n, _ := strconv.Atoi(m[1])
	return "T" + m[1], n
}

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
func todoStateOf(recurring, done, notNeeded bool, due *time.Time, now time.Time) gen.TodoState {
	switch {
	case done && notNeeded:
		return gen.TodoStateDone // closed as not needed: finished for good, a recurring todo too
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
	t.due_at, t.done_at, t.done_by, t.done_count, t.metadata, i.path, i.title, t.created_by, t.created_at, t.updated_at, t.listed IS NOT NULL,
	t.not_needed, t.later_until, t.before_tick
	FROM todos t JOIN projects p ON p.id = t.project_id LEFT JOIN items i ON i.id = t.item_id`

func (s *Service) scanTodo(sc scanner, now time.Time) (gen.Todo, error) {
	var (
		t                                    gen.Todo
		ref, due, doneAt, doneBy, path, item sql.NullString
		unit, later, before                  sql.NullString
		every                                sql.NullInt64
		meta, created, updated               string
		notNeeded                            bool
	)
	if err := sc.Scan(&t.Id, &t.ProjectId, &t.ProjectHandle, &t.Code, &ref, &t.Title, &t.Notes, &t.Owner, &every, &unit,
		&due, &doneAt, &doneBy, &t.DoneCount, &meta, &path, &item, &t.CreatedBy, &created, &updated, &t.Listed, &notNeeded, &later, &before); err != nil {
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
	t.State = todoStateOf(t.Recurrence != nil, t.DoneAt != nil, notNeeded, t.DueAt, now)
	if t.State != gen.TodoStateOpen {
		r := gen.TodoResolutionDone
		if notNeeded {
			r = gen.TodoResolutionNotNeeded
		}
		t.Resolution = &r
	} else if until := parseTSPtr(later); until != nil && until.After(now) {
		t.LaterUntil = until
	}
	if was := todoBeforeOf(before); was != nil && t.State != gen.TodoStateOpen {
		if until := was.At.Add(undoFor); until.After(now) {
			t.UndoUntil = &until
		}
	}
	t.Replies = []gen.TodoReply{}
	if why, how, found := whyOf(t.Notes); found {
		t.Why, t.How = &why, &how
	}
	if heldToFormat(t) {
		if problems := todoFormat(t.Title, t.Notes, t.Owner); len(problems) > 0 {
			t.NotInFormat = &problems
		}
	}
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
	rows.Close()
	if err := s.withReplies(ctx, db, out); err != nil {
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
	if err != nil {
		return t, err
	}
	one := []gen.Todo{t}
	err = s.withReplies(ctx, db, one)
	return one[0], err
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
	code                                       string // empty: the next one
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
	if why := strings.TrimSpace(deref(in.Why, "")); why != "" {
		if _, _, found := whyOf(out.notes); found {
			return out, errBad("this todo says why twice: in why, and in a paragraph of its notes that begins with \"Why:\". Say it once")
		}
		out.notes = withWhy(out.notes, why)
	}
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
	code := in.code
	if code == "" {
		var seq int
		if err := t.QueryRowContext(ctx, `UPDATE projects SET todo_seq = todo_seq + 1 WHERE id = ? RETURNING todo_seq`, proj.ID).Scan(&seq); err != nil {
			return "", err
		}
		code = fmt.Sprintf("T%d", seq)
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
		id, proj.ID, code, emptyNull(in.ref), in.title, in.notes, in.owner, every, unit, due,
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
	data := map[string]any{"todo_id": td.Id, "code": td.Code, "owner": td.Owner}
	if td.Ref != nil {
		data["ref"] = *td.Ref
	}
	return t.emit(ctx, evt{Type: typ, Project: proj, Session: session, Actor: who.Name(),
		Summary: fmt.Sprintf("Todo %s for %s %s", todoLabel(td), td.Owner, what), Data: data})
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
		if !who.Human {
			if err := notInFormat("todo", checked.title, todoFormat(checked.title, checked.notes, checked.owner), TodoFormat()); err != nil {
				return err
			}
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

// todoChange is what a caller does to a todo, as far as the rules between agents and the
// human's todos care.
type todoChange int

const (
	changeTick    todoChange = iota // tick it off, or a change of rhythm or due date that does
	changeReopen                    // open it again, also by a change of rhythm or due date
	changeOwner                     // give it to someone else
	changeContent                   // its words, notes, rhythm, due date or metadata, or removing it
)

// stateChange is the change a todo going from one state to another amounts to.
func stateChange(to gen.TodoState) todoChange {
	if to == gen.TodoStateOpen {
		return changeReopen
	}
	return changeTick
}

// mayChange enforces the rules between agents and the human's todos. Whether the caller is the
// human is what the transport layer authenticated, never a name the caller gave.
func mayChange(td gen.Todo, who Caller, change todoChange) error {
	if who.Human || td.Owner != ownerHuman {
		return nil
	}
	switch change {
	case changeReopen:
		if deref(td.DoneBy, "") == ownerHuman {
			return Forbidden("the human ticked this todo off: only they can reopen it")
		}
	case changeOwner:
		return Forbidden("this todo belongs to the human: an agent cannot give it to someone else")
	case changeContent:
		if td.CreatedBy == ownerHuman {
			return Forbidden("the human wrote this todo for themselves: an agent cannot change or remove it")
		}
	}
	return nil
}

// setTodoDone ticks a todo off, closes it as not needed (notNeeded) or reopens it, and reports
// whether anything changed.
func (s *Service) setTodoDone(ctx context.Context, t *txn, td gen.Todo, done, notNeeded bool, who Caller) (bool, error) {
	now := s.now()
	closed := deref(td.Resolution, "") == gen.TodoResolutionNotNeeded
	if done && notNeeded {
		switch {
		case closed:
			return false, nil
		case td.State == gen.TodoStateDone:
			return false, errConflict("todo %s was ticked off already: reopen it first to close it as not needed", td.Code)
		case td.State == gen.TodoStateResting:
			// Done for now: it stops coming back. Whoever closed it is who may reopen it, so nobody
			// closes a round that they may not reopen.
			if mayChange(td, who, changeReopen) != nil {
				return false, Forbidden("the human ticked this round off: only they can close it before it is due again")
			}
			_, err := t.ExecContext(ctx, `UPDATE todos SET not_needed = 1, done_by = ?, later_until = NULL, before_tick = NULL, updated_at = ? WHERE id = ?`, who.Name(), ts(now), td.Id)
			return true, err
		}
		_, err := t.ExecContext(ctx, `UPDATE todos SET done_at = ?, done_by = ?, not_needed = 1, later_until = NULL, before_tick = NULL, updated_at = ? WHERE id = ?`,
			ts(now), who.Name(), ts(now), td.Id)
		return true, err
	}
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
		_, err := t.ExecContext(ctx, `UPDATE todos SET done_at = ?, done_by = ?, done_count = done_count + 1, not_needed = 0, due_at = ?, later_until = NULL, before_tick = NULL, updated_at = ? WHERE id = ?`,
			ts(now), who.Name(), due, ts(now), td.Id)
		return true, err
	}
	if td.State == gen.TodoStateOpen {
		return false, nil
	}
	if td.Recurrence != nil {
		// Resting or closed: due again now. That it was done before stays on record.
		_, err := t.ExecContext(ctx, `UPDATE todos SET due_at = ?, not_needed = 0, later_until = NULL, before_tick = NULL, updated_at = ? WHERE id = ?`, ts(now), ts(now), td.Id)
		return true, err
	}
	_, err := t.ExecContext(ctx, `UPDATE todos SET done_at = NULL, done_by = NULL, not_needed = 0, later_until = NULL, before_tick = NULL, updated_at = ? WHERE id = ?`, ts(now), td.Id)
	return true, err
}

// offPatch refuses a change of an agent that takes a todo's words out of the format. Only what
// the change makes different is looked at: a todo from before the format keeps what it says,
// and can still be given a day or another title. What is finished, or is finished with this
// change, is history and is not held to it.
func offPatch(td gen.Todo, in gen.TodoPatch, finishes bool) error {
	if finishes || td.State == gen.TodoStateDone {
		return nil
	}
	title, problems := td.Title, []string(nil)
	if in.Title != nil {
		if to, err := todoTitle(*in.Title); err == nil && to != td.Title {
			title, problems = to, titleFormat(to)
		}
	}
	// Whom it is for after the change: notes for the human say why, and a todo that is handed to
	// them needs it from then on.
	owner, notes := td.Owner, td.Notes
	if in.Owner != nil && strings.TrimSpace(*in.Owner) != "" {
		if to, err := normalizeOwner(*in.Owner); err == nil {
			owner = to
		}
	}
	if in.Notes != nil {
		notes = strings.TrimSpace(*in.Notes)
	}
	switch {
	case notes != td.Notes:
		problems = append(problems, notesFormat(notes, owner)...)
	case owner != td.Owner && owner == ownerHuman:
		problems = append(problems, whyFormat(notes)...)
	}
	return notInFormat("todo", title, problems, TodoFormat())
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
			if err := mayChange(td, who, changeOwner); err != nil {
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
	notNeeded := deref(td.Resolution, "") == gen.TodoResolutionNotNeeded
	before := todoStateOf(td.Recurrence != nil, td.DoneAt != nil, notNeeded, td.DueAt, now)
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
			add("not_needed", 0)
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
	if dueChanged || recurring != (td.Recurrence != nil) || done != (td.DoneAt != nil) || in.Recurrence != nil && td.Recurrence != nil && *in.Recurrence != *td.Recurrence {
		// When it is due or how often it comes back is another todo than the one that was ticked: that
		// tick is no longer taken back.
		add("before_tick", nil)
	}
	if len(set) == 0 {
		return false, nil
	}
	if err := mayChange(td, who, changeContent); err != nil {
		return false, err
	}
	if after := todoStateOf(recurring, done, notNeeded, due, now); after != before {
		if err := mayChange(td, who, stateChange(after)); err != nil {
			return false, Forbidden(err.Error() + ", also not by changing when it is due or how often it comes back")
		}
		if before == gen.TodoStateOpen {
			// A due round that rests now was ticked off by whoever moved its date, so that
			// their reopen rule applies to it.
			add("done_by", who.Name())
		}
	}
	add("updated_at", ts(now))
	args = append(args, td.Id)
	if _, err = t.ExecContext(ctx, `UPDATE todos SET `+strings.Join(set, ", ")+` WHERE id = ?`, args...); err != nil {
		return false, err
	}
	if !who.Human {
		title, notes := false, in.Notes != nil && strings.TrimSpace(*in.Notes) != td.Notes
		if in.Title != nil {
			to, _ := todoTitle(*in.Title)
			title = to != td.Title
		}
		// A new title of the human's todo is always something for them to see. Everything else
		// changes often and quietly: it is a rewording when the human asked for one, of a todo for
		// agents too.
		if title && td.Owner == ownerHuman || (title || notes) && td.RevisionAskedAt != nil {
			proj, err := s.projectByRef(ctx, t, td.ProjectId)
			if err != nil {
				return false, err
			}
			return true, s.reworded(ctx, t, proj, td, who, title, notes)
		}
	}
	return true, nil
}

// UpdateTodo changes a todo, ticks it off, closes it as not needed, reopens it, and adds the
// caller's words about it to its exchange.
func (s *Service) UpdateTodo(ctx context.Context, id string, in gen.TodoPatch, who Caller) (gen.Todo, error) {
	closing := deref(in.NotNeeded, false)
	if closing && in.Done != nil && !*in.Done {
		return gen.Todo{}, errBad("a todo cannot be closed as not needed and reopened at once")
	}
	words, err := replyWords(in.Reply)
	if err != nil {
		return gen.Todo{}, err
	}
	var out gen.Todo
	err = s.write(ctx, func(t *txn) error {
		td, err := s.todoByID(ctx, t, id)
		if err != nil {
			return err
		}
		proj, err := s.projectByRef(ctx, t, td.ProjectId)
		if err != nil {
			return err
		}
		revise := deref(in.Revise, false)
		if revise {
			switch {
			case !who.Human:
				return Forbidden("only the human asks for a revised version of a todo. To change it yourself: edit")
			case in.Done != nil || closing:
				return errBad("a todo is sent back for a revised version or finished, not both at once")
			case td.State != gen.TodoStateOpen:
				return errBad("%s is finished: open it again before you ask for a revised version", todoLabel(td))
			case td.CreatedBy == ownerHuman:
				return errBad("%s is in your own words: nobody else rewords it. Change it yourself", todoLabel(td))
			}
		}
		switch {
		case in.Why != nil:
			// The why is a paragraph of the notes: it replaces the one they have, in the notes that
			// come with this change or in those that are there.
			notes := withWhy(strings.TrimSpace(deref(in.Notes, td.Notes)), *in.Why)
			in.Notes = &notes
		case in.Notes != nil && !who.Human && td.Owner == ownerHuman:
			// An agent's new details that say no why keep the one that is there. It cannot take the
			// why out anyway, and a tool from before the rule has no other way to change how it is
			// done. A mirrored list does not come this way: the file says what it says.
			// Trimmed first, as they are stored: a first line that is indented is not code.
			if given := strings.TrimSpace(*in.Notes); !SaysWhy(given) {
				if why, _, had := whyOf(td.Notes); had {
					notes := withWhy(given, why)
					in.Notes = &notes
				}
			}
		}
		if !who.Human {
			if err := notInFormat("reply", td.Title, replyFormat(words), TodoFormat()); err != nil {
				return err
			}
			if err := offPatch(td, in, deref(in.Done, false) || closing); err != nil {
				return err
			}
		}
		var was *todoBefore // what it was before this request ticked it off or closed it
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
		kind := gen.TodoReplyKindReply
		if revise {
			kind = gen.TodoReplyKindRevise
		}
		if in.Done != nil || closing {
			done := closing || *in.Done
			change := changeTick
			if !done {
				change = changeReopen
			}
			if err := mayChange(td, who, change); err != nil {
				return err
			}
			if was, err = s.todoBefore(ctx, t, td.Id, who); err != nil {
				return err
			}
			ticked, err := s.setTodoDone(ctx, t, td, done, closing, who)
			if err != nil {
				return err
			}
			if !ticked || !done {
				was = nil // nothing happened, or it was opened again: nothing to take back
			}
			if ticked {
				if td, err = s.todoByID(ctx, t, id); err != nil {
					return err
				}
				typ, what := "todo.done", "done"
				switch {
				case !done:
					typ, what = "todo.reopened", "reopened"
				case closing:
					what, kind = "closed as not needed any more", gen.TodoReplyKindNotNeeded
				case td.Recurrence != nil:
					what, kind = "done; it comes back "+RecurrenceWords(td.Recurrence), gen.TodoReplyKindDone
				default:
					kind = gen.TodoReplyKindDone
				}
				if err := s.emitTodo(ctx, t, proj, typ, td, who, what); err != nil {
					return err
				}
				if kind == gen.TodoReplyKindDone && words == "" && who.Human {
					told, err := s.tellWhatWasTicked(ctx, t, proj, td)
					if err != nil {
						return err
					}
					if was != nil {
						was.Messages = append(was.Messages, told...)
					}
				}
			}
		}
		if in.LaterDays != nil {
			if err := s.putOff(ctx, t, proj, td, *in.LaterDays, who); err != nil {
				return err
			}
		}
		if in.Pictures != nil && len(*in.Pictures) > 0 && (!who.Human || words == "") {
			return errBad("pictures go with the human's words about a todo: with a reply")
		}
		if words != "" || kind == gen.TodoReplyKindNotNeeded || kind == gen.TodoReplyKindRevise {
			reply, message, err := s.answerTodo(ctx, t, proj, td, kind, words, who)
			if err != nil {
				return err
			}
			if message != "" {
				if err := s.sendPictures(ctx, t, proj, message, in.Pictures); err != nil {
					return err
				}
			}
			if was != nil && kind != gen.TodoReplyKindReply {
				was.Reply = reply
				if message != "" {
					was.Messages = append(was.Messages, message)
				}
			}
		}
		if was != nil {
			if err := s.keepTodoBefore(ctx, t, id, was); err != nil {
				return err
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
		if err := mayChange(td, who, changeContent); err != nil {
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

// SyncTodos mirrors a list an agent keeps, its TODO.md for one: entries are matched by ref or
// by the code of a todo, created or updated, and with prune the mirrored ones that are gone are
// removed.
//
// The list is the main copy, but people work on the board too. AIPM remembers what the list
// said the last time, so it can tell on which side something changed: what is new in the list
// comes here, and what was changed, ticked off or removed here stays that way while the list
// still says what it said before. When both sides changed the same thing, the board keeps its
// version. A list may tick off the human's todos, never reopen what the human ticked off, and
// never change or remove what the human wrote for themselves.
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
		refs, highest := map[string]bool{}, 0
		for i := range in.Todos {
			e := &in.Todos[i]
			if e.Ref = strings.TrimSpace(e.Ref); e.Ref == "" {
				return errBad("every mirrored todo needs a ref: your own stable key for it, or its code (todo %q has none)", e.Title)
			}
			key, code := e.Ref, e.Ref
			if e.Code != nil {
				code = strings.TrimSpace(*e.Code)
				if c, _ := codeOf(code); c == "" {
					return errBad("%q is not the code of a todo, such as T5 (todo %q)", *e.Code, e.Title)
				}
				key = "code " + strings.ToUpper(code)
			}
			if refs[key] {
				return errBad("ref %q is used twice in this list", e.Ref)
			}
			refs[key] = true
			if _, n := codeOf(code); n > highest {
				highest = n
			}
		}
		// A list that outlived what AIPM had stored brings its codes along; new todos count on from there.
		if _, err := t.ExecContext(ctx, `UPDATE projects SET todo_seq = MAX(todo_seq, ?) WHERE id = ?`, highest, proj.ID); err != nil {
			return err
		}
		seen := map[string]bool{}
		var off []*offFormat // the lines that are not in the format: the list is refused with all of them
		for _, e := range in.Todos {
			err := s.syncTodo(ctx, t, proj, e, who, seen)
			if line, is := asOffFormat(err); is {
				off = append(off, line)
				continue
			}
			if err != nil {
				return err
			}
		}
		if err := refusedList(off); err != nil {
			return err
		}
		if !deref(in.Prune, false) {
			return nil
		}
		// Mirrored by any agent session (sessions come and go, the list stays), never the human's.
		mirrored, err := s.todosWhere(ctx, t, `t.project_id = ? AND (t.ref IS NOT NULL OR t.listed IS NOT NULL) AND t.created_by != 'human' AND t.owner != 'human'`, proj.ID)
		if err != nil {
			return err
		}
		for _, td := range mirrored {
			if seen[td.Id] {
				continue
			}
			if _, err := t.ExecContext(ctx, `DELETE FROM todos WHERE id = ?`, td.Id); err != nil {
				return err
			}
			if err := s.emitTodo(ctx, t, proj, "todo.deleted", td, who, "removed ("+leftTheList+")"); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.todosWhere(ctx, s.db, `t.project_id = ?`, projectID)
}

// leftTheList is how the history says that a todo went because the mirrored list lost it.
const leftTheList = "no longer in the mirrored list"

// syncTodo brings one entry of a mirrored list into AIPM and notes in seen which todo it is.
func (s *Service) syncTodo(ctx context.Context, t *txn, proj *projectRow, e gen.TodoSyncEntry, who Caller, seen map[string]bool) error {
	finished := deref(e.Done, false) || deref(e.NotNeeded, false) // ticked off in the list: history, not held to the format
	ref, code := e.Ref, ""
	if e.Code != nil { // then the ref says nothing
		code, _ = codeOf(strings.TrimSpace(*e.Code))
		ref = ""
	} else {
		code, _ = codeOf(ref)
	}
	td, existed, err := s.mirroredTodo(ctx, t, proj, ref, code)
	if err != nil {
		return err
	}
	if !existed {
		if gone, err := s.removedOnBoard(ctx, t, proj, ref, code); err != nil || gone && !who.Human {
			return err // removed on the board: it stays removed
		}
		checked, err := s.checkTodoInput(ctx, t, proj, gen.TodoCreate{Title: e.Title, Notes: e.Notes, Owner: e.Owner, Recurrence: e.Recurrence,
			DueAt: e.DueAt, Metadata: e.Metadata, Item: e.Item, Ref: &ref}, who)
		if err != nil {
			return err
		}
		// A line that brings its code along was on a board before: the list outlived the
		// server's data, and comes back whole. It says that it does not fit, as all from before do.
		if !who.Human && !finished && code == "" {
			if err := notInFormat("todo", checked.title, todoFormat(checked.title, checked.notes, checked.owner), TodoFormat()); err != nil {
				return err
			}
		}
		checked.code = code
		id, err := s.insertTodo(ctx, t, proj, checked, who)
		if err != nil {
			return err
		}
		seen[id] = true
		if td, err = s.todoByID(ctx, t, id); err != nil {
			return err
		}
		if err := s.emitTodo(ctx, t, proj, "todo.created", td, who, "added"); err != nil {
			return err
		}
		if deref(e.Done, false) || deref(e.NotNeeded, false) {
			if err := s.syncDone(ctx, t, proj, &td, true, deref(e.NotNeeded, false), who); err != nil {
				return err
			}
		}
		return s.rememberListed(ctx, t, td.Id, listedAs(e, nil))
	}

	if seen[td.Id] {
		return errBad("%s is in this list twice: by its code and by its ref %q", todoLabel(td), deref(td.Ref, td.Code))
	}
	seen[td.Id] = true
	before, err := s.lastListed(ctx, t, td.Id)
	if err != nil {
		return err
	}
	now := listedAs(e, before)
	if err := s.rememberListed(ctx, t, td.Id, now); err != nil {
		return err
	}
	// The words of the human's own todo stay as the human wrote them; only its tick may come
	// from the list.
	if mayChange(td, who, changeContent) == nil {
		patch, err := newInList(td, e, before, who)
		if err != nil {
			return err
		}
		if !who.Human {
			if err := offPatch(td, patch, finished); err != nil {
				return err
			}
		}
		changed, err := s.applyTodoPatch(ctx, t, td, patch, who)
		var refused *Error
		if errors.As(err, &refused) && refused.Status == http.StatusForbidden {
			return nil // it would reopen what the human ticked off: left exactly as it is
		}
		if err != nil {
			return err
		}
		if changed {
			if td, err = s.todoByID(ctx, t, td.Id); err != nil {
				return err
			}
			if err := s.emitTodo(ctx, t, proj, "todo.updated", td, who, "changed"); err != nil {
				return err
			}
		}
	}
	// Crossed out as not needed in the list, and not before: closed, a recurring todo too. A
	// todo that was ticked off stays done, and an entry without it changes nothing.
	if deref(e.NotNeeded, false) && (before == nil || !deref(before.NotNeeded, false)) {
		if td.State == gen.TodoStateDone || mayChange(td, who, changeTick) != nil {
			return nil
		}
		if td.State == gen.TodoStateResting && mayChange(td, who, changeReopen) != nil {
			now.NotNeeded, now.NotBefore = nil, td.DueAt // said again once this round is over, it counts
			return s.rememberListed(ctx, t, td.Id, now)
		}
		if before != nil && before.NotBefore != nil && !sameTime(before.NotBefore, td.DueAt) {
			return nil // the round is not over by itself: the human opened it again after the list said so
		}
		return s.syncDone(ctx, t, proj, &td, true, true, who)
	}
	closedBefore := before != nil && deref(before.NotNeeded, false)
	// A list cannot tell one round of a recurring todo from the next: ticking off a round is
	// todo_update's job, never a repeated mirror's. One that the list had closed for good and has
	// open now is no round: while it is closed on the board, it is to be done again.
	stillClosed := deref(td.Resolution, "") == gen.TodoResolutionNotNeeded
	if e.Done == nil || td.Recurrence != nil && (*e.Done || !closedBefore || !stillClosed) {
		return nil
	}
	change := changeTick
	if !*e.Done {
		change = changeReopen
	}
	if mayChange(td, who, change) != nil {
		return nil
	}
	// An earlier [x] that never ticked the todo off does not count: up to 0.5.0 a mirror
	// remembered the list's tick of the human's todo and refused it. One that was closed as not
	// needed, by the list or on the board, was never ticked off either, and its [x] does count.
	saidBefore := closedBefore || before != nil && deref(before.Done, false) && (td.DoneCount > 0 || before.NotNeeded != nil || wasClosed(td))
	if *e.Done == saidBefore {
		return nil // the list says what it said before: the board may know better
	}
	return s.syncDone(ctx, t, proj, &td, *e.Done, false, who)
}

// wasClosed says whether a todo was closed as not needed at some time, open again or not.
func wasClosed(td gen.Todo) bool {
	return slices.ContainsFunc(td.Replies, func(r gen.TodoReply) bool { return r.Kind == gen.TodoReplyKindNotNeeded })
}

// syncDone ticks a todo off, closes it as not needed or reopens it because the mirrored list
// says so.
func (s *Service) syncDone(ctx context.Context, t *txn, proj *projectRow, td *gen.Todo, done, notNeeded bool, who Caller) error {
	ticked, err := s.setTodoDone(ctx, t, *td, done, notNeeded, who)
	if err != nil || !ticked {
		return err
	}
	if *td, err = s.todoByID(ctx, t, td.Id); err != nil {
		return err
	}
	switch {
	case done && notNeeded:
		return s.emitTodo(ctx, t, proj, "todo.done", *td, who, "closed as not needed any more")
	case done:
		return s.emitTodo(ctx, t, proj, "todo.done", *td, who, "done")
	}
	return s.emitTodo(ctx, t, proj, "todo.reopened", *td, who, "reopened")
}

// mirroredTodo is the todo an entry of a mirrored list means: the one with its ref, else, when
// the ref is a code, the one with that code.
func (s *Service) mirroredTodo(ctx context.Context, t *txn, proj *projectRow, ref, code string) (gen.Todo, bool, error) {
	for _, by := range []struct{ where, key string }{{`t.ref = ?`, ref}, {`t.code = ?`, code}} {
		found, err := s.todosWhere(ctx, t, `t.project_id = ? AND `+by.where, proj.ID, by.key)
		if err != nil {
			return gen.Todo{}, false, err
		}
		if len(found) > 0 {
			return found[0], true, nil
		}
	}
	return gen.Todo{}, false, nil
}

// removedOnBoard reports whether the todo with this ref or code was removed by somebody, and
// not because the list had lost it. A list that still has it must not bring it back.
func (s *Service) removedOnBoard(ctx context.Context, t *txn, proj *projectRow, ref, code string) (bool, error) {
	var summary string
	err := t.QueryRowContext(ctx, `SELECT summary FROM events WHERE project_id = ? AND type = 'todo.deleted'
		AND (json_extract(data, '$.ref') = ? OR json_extract(data, '$.code') = ?) ORDER BY seq DESC LIMIT 1`, proj.ID, ref, code).Scan(&summary)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil && !strings.HasSuffix(summary, "("+leftTheList+")"), err
}

// listedEntry is what a list last said about a todo, as it is remembered with the todo.
type listedEntry struct {
	gen.TodoSyncEntry
	// NotBefore is set while the list says "not needed" and the round rests that the human ticked
	// off: when that round is over. Only then does the list's word count.
	NotBefore *time.Time `json:"not_before,omitempty"`
}

// listedAs is what a list has said about a todo once this entry is read: an entry that leaves
// something out says nothing about it, so what was said before still counts.
func listedAs(e gen.TodoSyncEntry, before *listedEntry) listedEntry {
	e.Title = strings.Join(strings.Fields(e.Title), " ")
	if before != nil {
		e.Notes = cmp.Or(e.Notes, before.Notes)
		e.Owner = cmp.Or(e.Owner, before.Owner)
		if !deref(e.ClearRecurrence, false) {
			e.Recurrence = cmp.Or(e.Recurrence, before.Recurrence)
		}
		if !deref(e.ClearDue, false) {
			e.DueAt = cmp.Or(e.DueAt, before.DueAt)
		}
		e.Metadata = cmp.Or(e.Metadata, before.Metadata)
		e.Done = cmp.Or(e.Done, before.Done)
		if e.NotNeeded == nil && before.NotNeeded != nil {
			e.NotNeeded = new(bool) // it does not say so any more, but it did
		}
	}
	e.ClearRecurrence, e.ClearDue = nil, nil // what is missing here the list does not have
	return listedEntry{TodoSyncEntry: e}
}

func (s *Service) lastListed(ctx context.Context, t *txn, id string) (*listedEntry, error) {
	var raw sql.NullString
	if err := t.QueryRowContext(ctx, `SELECT listed FROM todos WHERE id = ?`, id).Scan(&raw); err != nil || !raw.Valid {
		return nil, err
	}
	var e listedEntry
	if err := json.Unmarshal([]byte(raw.String), &e); err != nil {
		return nil, fmt.Errorf("what the list said about todo %s: %w", id, err)
	}
	return &e, nil
}

func (s *Service) rememberListed(ctx context.Context, t *txn, id string, e listedEntry) error {
	raw, err := json.Marshal(e)
	if err != nil {
		return err
	}
	_, err = t.ExecContext(ctx, `UPDATE todos SET listed = ? WHERE id = ?`, string(raw), id)
	return err
}

func sameRhythm(a, b *gen.TodoRecurrence) bool {
	return a == b || a != nil && b != nil && *a == *b
}

func sameTime(a, b *time.Time) bool {
	return a == b || a != nil && b != nil && a.Truncate(time.Millisecond).Equal(b.Truncate(time.Millisecond)) // as they are stored
}

// newInList is what the list changes in a todo: what the entry says differently than the last
// time, unless the board changed the same thing meanwhile. What the human mirrors counts as it
// is. So does a todo that is in the list for the first time, but a todo that was made on the
// board keeps what it has there: notes, details, a date, a rhythm.
func newInList(td gen.Todo, e gen.TodoSyncEntry, before *listedEntry, who Caller) (gen.TodoPatch, error) {
	var out gen.TodoPatch
	// takes decides for one part: whether the entry says it as before, and the board still has that.
	takes := func(sameAsBefore, boardAsBefore bool) bool {
		return before == nil || who.Human || !sameAsBefore && boardAsBefore
	}
	// own decides whether the board's part, which no list ever said, stays.
	own := func(has bool) bool { return has && before == nil && td.Ref == nil && !who.Human }
	if title := strings.Join(strings.Fields(e.Title), " "); takes(before != nil && title == before.Title, before != nil && td.Title == before.Title) {
		out.Title = &e.Title
	}
	if e.Notes != nil {
		was := ""
		if before != nil {
			was = strings.TrimSpace(deref(before.Notes, ""))
		}
		if !own(td.Notes != "") && takes(strings.TrimSpace(*e.Notes) == was, td.Notes == was) {
			out.Notes = e.Notes
		}
	}
	if e.Owner != nil && strings.TrimSpace(*e.Owner) != "" && (who.Human || td.Owner != ownerHuman) { // what is the human's stays with the human
		owner, err := normalizeOwner(*e.Owner)
		if err != nil {
			return out, err
		}
		was := ""
		if before != nil && before.Owner != nil {
			was, _ = normalizeOwner(*before.Owner)
		}
		if takes(owner == was, was == "" || td.Owner == was) {
			out.Owner = e.Owner
		}
	}
	if e.Metadata != nil {
		was := map[string]string{}
		if before != nil {
			was = deref(before.Metadata, was)
		}
		if !own(len(td.Metadata) > 0) && takes(maps.Equal(*e.Metadata, was), maps.Equal(td.Metadata, was)) {
			out.Metadata = e.Metadata
		}
	}
	var was listedEntry
	if before != nil {
		was = *before
	}
	if e.Recurrence != nil || deref(e.ClearRecurrence, false) {
		if !own(td.Recurrence != nil) && takes(sameRhythm(e.Recurrence, was.Recurrence), sameRhythm(td.Recurrence, was.Recurrence)) {
			out.Recurrence = e.Recurrence
			out.ClearRecurrence = ptr(e.Recurrence == nil)
		}
	}
	// For a recurring todo the list's date is its first due date. Once it was done the next one
	// is counted from then, so a repeated mirror keeps it.
	stopped := td.Recurrence != nil && deref(out.ClearRecurrence, false)
	switch {
	case e.DueAt != nil && (td.Recurrence == nil || td.DoneAt == nil || stopped):
		starts := td.Recurrence == nil && out.Recurrence != nil // a new chore begins on its date, not now
		if !own(td.DueAt != nil) && takes(sameTime(e.DueAt, was.DueAt) && !starts, sameTime(td.DueAt, was.DueAt) || td.Recurrence != nil && was.DueAt == nil) {
			out.DueAt = e.DueAt
		}
	case deref(e.ClearDue, false) && (td.Recurrence == nil || stopped):
		// The date of a chore that stops coming back was the next round's, not the list's.
		if stopped || takes(was.DueAt == nil, sameTime(td.DueAt, was.DueAt)) {
			out.ClearDue = ptr(true)
		}
	}
	return out, nil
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
			b.WriteString("\nTodos (the board's copy; the main copy is TODO.md, todo_sync brings them together):\n")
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
			b.WriteString("- 1 todo is for the human\n")
		} else {
			fmt.Fprintf(&b, "- %d todos are for the human\n", forHuman)
		}
	}
	return b.String(), nil
}
