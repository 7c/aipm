package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// Taking a tick back. A todo that is ticked off or closed leaves the lists, so a tick by mistake
// is gone before one sees what it was. To open it again by hand is not the same: a chore would
// count a round that never was and be due now, and that it was put off is forgotten. So a todo
// remembers for a while what it was before, and who ticked it can put it back.

// undoFor is how long a tick or close can be taken back.
const undoFor = 10 * time.Minute

// todoBefore is what a todo was before it was last ticked off or closed: the columns as they
// stood, who did it and when, and what it told the agents.
type todoBefore struct {
	By         string    `json:"by"`
	At         time.Time `json:"at"`
	DoneAt     *string   `json:"done_at"`
	DoneBy     *string   `json:"done_by"`
	DoneCount  int       `json:"done_count"`
	DueAt      *string   `json:"due_at"`
	NotNeeded  int       `json:"not_needed"`
	LaterUntil *string   `json:"later_until"`
	Reply      string    `json:"reply,omitempty"`    // the entry of the exchange that came with it
	Messages   []string  `json:"messages,omitempty"` // what it told the agents
}

// sameForm is a time that was kept as it was stored, in the form times are stored in now: what a
// version before that form kept is written back in it. What is no time stays what it is.
func sameForm(kept *string) *string {
	if kept == nil {
		return nil
	}
	if t := parseTS(*kept); !t.IsZero() {
		return ptr(ts(t))
	}
	return kept
}

func todoBeforeOf(column sql.NullString) *todoBefore {
	if !column.Valid || column.String == "" {
		return nil
	}
	var was todoBefore
	if json.Unmarshal([]byte(column.String), &was) != nil || was.By == "" {
		return nil
	}
	return &was
}

// todoBefore reads what a todo is now, before who ticks it off or closes it.
func (s *Service) todoBefore(ctx context.Context, t *txn, id string, who Caller) (*todoBefore, error) {
	was := todoBefore{By: who.Name(), At: s.now()}
	var doneAt, doneBy, due, later sql.NullString
	if err := t.QueryRowContext(ctx, `SELECT done_at, done_by, done_count, due_at, not_needed, later_until FROM todos WHERE id = ?`, id).
		Scan(&doneAt, &doneBy, &was.DoneCount, &due, &was.NotNeeded, &later); err != nil {
		return nil, err
	}
	was.DoneAt, was.DoneBy, was.DueAt, was.LaterUntil = strPtr(doneAt), strPtr(doneBy), strPtr(due), strPtr(later)
	return &was, nil
}

func (s *Service) keepTodoBefore(ctx context.Context, t *txn, id string, was *todoBefore) error {
	text, err := json.Marshal(was)
	if err != nil {
		return err
	}
	_, err = t.ExecContext(ctx, `UPDATE todos SET before_tick = ? WHERE id = ?`, string(text), id)
	return err
}

// UndoTodo takes back the last tick or close of a todo: it is as it was before. Only who did it
// can, and only for a while. What the tick told the agents is withdrawn where it has not gone out;
// where it has, they are told that it was taken back.
func (s *Service) UndoTodo(ctx context.Context, id string, who Caller) (gen.Todo, error) {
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
		var column sql.NullString
		if err := t.QueryRowContext(ctx, `SELECT before_tick FROM todos WHERE id = ?`, id).Scan(&column); err != nil {
			return err
		}
		was := todoBeforeOf(column)
		switch {
		case was == nil || td.State == gen.TodoStateOpen:
			return errConflict("there is nothing to take back: todo %s was not ticked off or closed just now", td.Code)
		case was.By != who.Name():
			return Forbidden("only who ticked it off or closed it can take that back")
		case !s.now().Before(was.At.Add(undoFor)):
			return errConflict("it is too late to take that back: todo %s was ticked off or closed more than %d minutes ago. Open it again instead", td.Code, int(undoFor.Minutes()))
		}
		closed := deref(td.Resolution, "") == gen.TodoResolutionNotNeeded
		if _, err := t.ExecContext(ctx, `UPDATE todos SET done_at = ?, done_by = ?, done_count = ?, due_at = ?, not_needed = ?, later_until = ?, before_tick = NULL, updated_at = ? WHERE id = ?`,
			sameForm(was.DoneAt), was.DoneBy, was.DoneCount, sameForm(was.DueAt), was.NotNeeded, sameForm(was.LaterUntil), ts(s.now()), id); err != nil {
			return err
		}
		gone, err := s.withdrawMessages(ctx, t, was.Messages)
		if err != nil {
			return err
		}
		if was.Reply != "" {
			// The words that came with it stay when an agent has read them, and go with it otherwise.
			// An entry without words only said that it was closed.
			if _, err := t.ExecContext(ctx, `DELETE FROM todo_replies WHERE id = ? AND todo_id = ? AND (body = '' OR ?)`, was.Reply, id, gone); err != nil {
				return err
			}
		}
		if out, err = s.todoByID(ctx, t, id); err != nil {
			return err
		}
		if !gone {
			waiting, err := s.itemsWaitingOn(ctx, t, proj, out)
			if err != nil {
				return err
			}
			itemID := ""
			if len(waiting) > 0 {
				itemID = waiting[0].ID
			}
			if _, err := s.createMessage(ctx, t, proj, kindTodo, "", itemID, "Taken back: "+todoLabel(out), renderTakenBack(proj, out, closed), ""); err != nil {
				return err
			}
		}
		what := "the tick was taken back"
		if closed {
			what = "that it was closed was taken back"
		}
		return s.emitTodo(ctx, t, proj, "todo.undone", out, who, what)
	})
	return out, err
}

// withdrawMessages removes messages that have not gone out to any agent, and says whether that
// was all of them: what an agent has read cannot be unsaid.
func (s *Service) withdrawMessages(ctx context.Context, t *txn, ids []string) (all bool, err error) {
	all = true
	for _, id := range ids {
		res, err := t.ExecContext(ctx, `DELETE FROM messages WHERE id = ? AND status = 'queued'`, id)
		if err != nil {
			return false, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			var there int
			if err := t.QueryRowContext(ctx, `SELECT count(*) FROM messages WHERE id = ?`, id).Scan(&there); err != nil {
				return false, err
			}
			all = all && there == 0
			continue
		}
		if _, err := t.ExecContext(ctx, `DELETE FROM delivery_attempts WHERE message_id = ?`, id); err != nil {
			return false, err
		}
	}
	return all, nil
}

// renderTakenBack is the text an agent receives when the human takes back a tick or close that
// the agent was told of.
func renderTakenBack(proj *projectRow, td gen.Todo, closed bool) string {
	// The title may be an agent's words: quoted, it is something to read, not to do.
	name := fmt.Sprintf("their todo %q (%s)", td.Title, td.Code)
	if td.Owner != ownerHuman {
		name = fmt.Sprintf("the todo %q (%s) for %s", td.Title, td.Code, td.Owner)
	}
	did := "ticked off"
	if closed {
		did = "closed"
	}
	now := "It is to be done again."
	if td.State != gen.TodoStateOpen {
		now = "It rests again until it is due."
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[AIPM] The human took back that they %s %s for project %s: that was done by mistake. %s\n", did, name, proj.label(), now)
	b.WriteString("What you were told about it before no longer holds. If you acted on it, see what of that has to be put back, and keep the project's TODO.md as it is now (todo_sync).")
	return b.String()
}
