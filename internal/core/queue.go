package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/7c/aipm/internal/api/gen"
)

// Up next: instructions the human lines up for a project. They are handed to the agent
// one at a time, as ordinary notes: the next one goes out the moment the agent finishes its
// turn (through the Stop hook, so it keeps working), or at once when the agent is idle and
// something can wake it (a parked waiter, or a push into Codex).
//
// Only the human writes to the list, and nothing is ever sent that they did not write. The
// list is held back while a blocking question is open, while an earlier message is still on
// its way, while it is paused, while another session is in the middle of a turn, and while
// no agent session is open or none can be woken.

// MaxQueueEntries is how many instructions can be lined up for one project.
const MaxQueueEntries = 50

// maxQueueBody is the longest one instruction may be.
const maxQueueBody = 8000

func (s *Service) queuePaused(ctx context.Context, db q, projectID string) (bool, error) {
	var paused bool
	err := db.QueryRowContext(ctx, `SELECT queue_paused FROM projects WHERE id = ?`, projectID).Scan(&paused)
	return paused, err
}

func (s *Service) queueEntries(ctx context.Context, db q, projectID string) ([]gen.QueueEntry, error) {
	rows, err := db.QueryContext(ctx, `SELECT e.id, e.body, e.created_at, i.path, i.title FROM queue_entries e
		LEFT JOIN items i ON i.id = e.item_id WHERE e.project_id = ? ORDER BY e.position, e.created_at, e.id`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []gen.QueueEntry{}
	for rows.Next() {
		var e gen.QueueEntry
		var created string
		var path, title sql.NullString
		if err := rows.Scan(&e.Id, &e.Body, &created, &path, &title); err != nil {
			return nil, err
		}
		e.CreatedAt, e.ItemPath, e.ItemTitle, e.Position = parseTS(created), strPtr(path), strPtr(title), len(out)+1
		out = append(out, e)
	}
	return out, rows.Err()
}

// queueHold says in plain words why the list is not moving, or "" when the next entry may
// go out. turnEnding is true inside the Stop hook, where a session is known to be there.
func (s *Service) queueHold(ctx context.Context, db q, proj *projectRow, turnEnding bool) (string, error) {
	paused, err := s.queuePaused(ctx, db, proj.ID)
	if err != nil {
		return "", err
	}
	if paused {
		return "Paused. Nothing is handed over until you resume.", nil
	}
	var blocking, onTheWay int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM decisions WHERE project_id = ? AND status = 'open' AND blocking = 1`,
		proj.ID).Scan(&blocking); err != nil {
		return "", err
	}
	if blocking > 0 {
		return "A blocking question is open: the agent gets your answer first.", nil
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE project_id = ? AND status = 'queued'`,
		proj.ID).Scan(&onTheWay); err != nil {
		return "", err
	}
	if onTheWay > 0 {
		return "An earlier message is still on its way to the agent; one thing at a time.", nil
	}
	if turnEnding {
		return "", nil
	}
	open, busy, wakeable, err := s.queueSessions(ctx, db, proj, "")
	if err != nil {
		return "", err
	}
	if open == 0 {
		return "No agent session is open. Nothing is started behind your back; wake or start a session and the list continues.", nil
	}
	if busy == 0 && wakeable == 0 {
		return "The agent is idle and cannot be woken from here. Type in its session, and it gets this when that turn ends.", nil
	}
	return "", nil
}

// queueSessions counts the project's open sessions, leaving out the one whose turn is
// ending: all of them, those in the middle of a turn, and the idle ones a message reaches
// now without anyone typing in them.
func (s *Service) queueSessions(ctx context.Context, db q, proj *projectRow, ending string) (open, busy, wakeable int, err error) {
	sessions, err := s.sessionsWhere(ctx, db, `project_id = ? AND state != 'ended' AND id != ?`, proj.ID, ending)
	if err != nil {
		return 0, 0, 0, err
	}
	for _, sess := range sessions {
		open++
		switch {
		case sess.State == sessWorking || sess.State == sessAttention:
			busy++
		case sess.State == sessIdle && s.canWake(sess):
			wakeable++
		}
	}
	return open, busy, wakeable, nil
}

func (s *Service) buildQueue(ctx context.Context, db q, proj *projectRow) (gen.Queue, error) {
	out := gen.Queue{ProjectHandle: proj.Handle}
	var err error
	if out.Paused, err = s.queuePaused(ctx, db, proj.ID); err != nil {
		return out, err
	}
	if out.Entries, err = s.queueEntries(ctx, db, proj.ID); err != nil {
		return out, err
	}
	if len(out.Entries) > 0 || out.Paused {
		hold, err := s.queueHold(ctx, db, proj, false)
		if err != nil {
			return out, err
		}
		if hold != "" {
			out.Holding = &hold
		}
	}
	return out, nil
}

// GetQueue returns what is lined up for a project.
func (s *Service) GetQueue(ctx context.Context, projectRef string) (gen.Queue, error) {
	proj, err := s.projectByRef(ctx, s.db, projectRef)
	if err != nil {
		return gen.Queue{}, err
	}
	return s.buildQueue(ctx, s.db, proj)
}

// releaseNext turns the first entry into a note for the agent, if nothing holds the list
// back. ending is the session whose turn is ending (inside its Stop hook), or "" elsewhere.
// It reports whether an entry went out.
func (s *Service) releaseNext(ctx context.Context, t *txn, proj *projectRow, ending string) (bool, error) {
	var id, body, written string
	var itemID sql.NullString
	err := t.QueryRowContext(ctx, `SELECT id, body, item_id, created_at FROM queue_entries WHERE project_id = ?
		ORDER BY position, created_at, id LIMIT 1`, proj.ID).Scan(&id, &body, &itemID, &written)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	hold, err := s.queueHold(ctx, t, proj, ending != "")
	if err != nil || hold != "" {
		return false, err
	}
	// One at a time: nothing goes out while another session is in the middle of a turn, it
	// may be on the previous instruction. Outside the Stop hook an entry only goes to an
	// idle agent that it wakes at once; a working agent gets it when its turn ends, and one
	// that cannot be woken when it next finishes a turn.
	_, busy, wakeable, err := s.queueSessions(ctx, t, proj, ending)
	if err != nil {
		return false, err
	}
	if busy > 0 || (ending == "" && wakeable == 0) {
		return false, nil
	}
	var item *itemRow
	if itemID.Valid {
		if item, err = s.itemByID(ctx, t, itemID.String); err != nil {
			item = nil // the item is gone; the instruction still stands
		}
	}
	about := ""
	if item != nil {
		about = ", about " + item.label()
	}
	text := fmt.Sprintf("[AIPM] Next instruction from the human for project %s%s (they lined it up for when you finish):\n%s",
		proj.label(), about, body)
	msgID, err := s.createMessage(ctx, t, proj, kindNote, "", itemID.String, body, text, "")
	if err != nil {
		return false, err
	}
	// Words lined up before an item began to wait answer nothing about that wait.
	if _, err := t.ExecContext(ctx, `UPDATE messages SET written_at = ? WHERE id = ?`, written, msgID); err != nil {
		return false, err
	}
	if _, err := t.ExecContext(ctx, `DELETE FROM queue_entries WHERE id = ?`, id); err != nil {
		return false, err
	}
	return true, t.emit(ctx, evt{Type: "queue.sent", Project: proj, ItemID: itemID.String, Actor: "system",
		Summary: "Up next handed to the agent: " + clip(body, 120), Data: map[string]any{"entry_id": id, "message_id": msgID}})
}

// queueBody is an instruction as it is stored: trimmed, not empty, not too long.
func queueBody(raw string) (string, error) {
	body := strings.TrimSpace(raw)
	if body == "" {
		return "", errBad("the instruction is empty")
	}
	if len(body) > maxQueueBody {
		return "", errBad("the instruction is too long (at most %d characters)", maxQueueBody)
	}
	return body, nil
}

// lineUp puts an instruction at the end of the project's list and hands the first one to an
// idle agent if nothing holds the list back. It returns the new entry's id.
func (s *Service) lineUp(ctx context.Context, t *txn, proj *projectRow, body, itemID string) (string, error) {
	var count, last int
	if err := t.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(MAX(position), 0) FROM queue_entries WHERE project_id = ?`,
		proj.ID).Scan(&count, &last); err != nil {
		return "", err
	}
	if count >= MaxQueueEntries {
		return "", errBad("at most %d instructions can be lined up for one project, and %s has that many", MaxQueueEntries, proj.label())
	}
	id := newID("que")
	if _, err := t.ExecContext(ctx, `INSERT INTO queue_entries (id, project_id, item_id, body, position, created_at) VALUES (?,?,?,?,?,?)`,
		id, proj.ID, emptyNull(itemID), body, last+1, ts(s.now())); err != nil {
		return "", err
	}
	if err := t.emit(ctx, evt{Type: "queue.added", Project: proj, ItemID: itemID, Actor: "human",
		Summary: "Lined up for the agent: " + clip(body, 120), Data: map[string]any{"entry_id": id}}); err != nil {
		return "", err
	}
	_, err := s.releaseNext(ctx, t, proj, "")
	return id, err
}

// AddToQueue lines up an instruction (human action). An idle agent gets it at once.
func (s *Service) AddToQueue(ctx context.Context, projectRef string, in gen.QueueAdd) (gen.Queue, error) {
	var out gen.Queue
	body, err := queueBody(in.Body)
	if err != nil {
		return out, err
	}
	err = s.write(ctx, func(t *txn) error {
		proj, err := s.projectByRef(ctx, t, projectRef)
		if err != nil {
			return err
		}
		itemID := ""
		if in.Item != nil && strings.TrimSpace(*in.Item) != "" {
			plan, err := s.planByRef(ctx, t, proj.ID, deref(in.Plan, ""))
			if err != nil {
				return err
			}
			item, err := s.findItem(ctx, t, plan, *in.Item)
			if err != nil {
				return err
			}
			itemID = item.ID
		}
		if _, err := s.lineUp(ctx, t, proj, body, itemID); err != nil {
			return err
		}
		out, err = s.buildQueue(ctx, t, proj)
		return err
	})
	return out, err
}

// PatchQueue pauses or resumes the list (human action). Resuming hands the next entry to an idle agent.
func (s *Service) PatchQueue(ctx context.Context, projectRef string, in gen.QueuePatch) (gen.Queue, error) {
	var out gen.Queue
	err := s.write(ctx, func(t *txn) error {
		proj, err := s.projectByRef(ctx, t, projectRef)
		if err != nil {
			return err
		}
		if in.Paused != nil {
			was, err := s.queuePaused(ctx, t, proj.ID)
			if err != nil {
				return err
			}
			if was != *in.Paused {
				if _, err := t.ExecContext(ctx, `UPDATE projects SET queue_paused = ? WHERE id = ?`, *in.Paused, proj.ID); err != nil {
					return err
				}
				typ, summary := "queue.resumed", "Up next resumed"
				if *in.Paused {
					typ, summary = "queue.paused", "Up next paused"
				}
				if err := t.emit(ctx, evt{Type: typ, Project: proj, Actor: "human", Summary: summary}); err != nil {
					return err
				}
				if !*in.Paused {
					if _, err := s.releaseNext(ctx, t, proj, ""); err != nil {
						return err
					}
				}
			}
		}
		out, err = s.buildQueue(ctx, t, proj)
		return err
	})
	return out, err
}

func (s *Service) queueEntryProject(ctx context.Context, t *txn, id string) (*projectRow, error) {
	var projectID string
	err := t.QueryRowContext(ctx, `SELECT project_id FROM queue_entries WHERE id = ?`, id).Scan(&projectID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNotFound("that instruction is not on the list (it may have been handed to the agent already)")
	}
	if err != nil {
		return nil, err
	}
	return s.projectByRef(ctx, t, projectID)
}

// PatchQueueEntry rewords an instruction or moves it in the order (human action).
func (s *Service) PatchQueueEntry(ctx context.Context, id string, in gen.QueueEntryPatch) (gen.Queue, error) {
	var out gen.Queue
	err := s.write(ctx, func(t *txn) error {
		proj, err := s.queueEntryProject(ctx, t, id)
		if err != nil {
			return err
		}
		if in.Body != nil {
			body, err := queueBody(*in.Body)
			if err != nil {
				return err
			}
			if _, err := t.ExecContext(ctx, `UPDATE queue_entries SET body = ? WHERE id = ?`, body, id); err != nil {
				return err
			}
		}
		if in.Position != nil {
			entries, err := s.queueEntries(ctx, t, proj.ID)
			if err != nil {
				return err
			}
			order := make([]string, 0, len(entries))
			for _, e := range entries {
				if e.Id != id {
					order = append(order, e.Id)
				}
			}
			at := *in.Position - 1
			if at < 0 {
				at = 0
			}
			if at > len(order) {
				at = len(order)
			}
			order = append(order[:at], append([]string{id}, order[at:]...)...)
			for i, entry := range order {
				if _, err := t.ExecContext(ctx, `UPDATE queue_entries SET position = ? WHERE id = ?`, i+1, entry); err != nil {
					return err
				}
			}
		}
		if err := t.emit(ctx, evt{Type: "queue.changed", Project: proj, Actor: "human", Summary: "Up next was changed",
			Data: map[string]any{"entry_id": id}}); err != nil {
			return err
		}
		out, err = s.buildQueue(ctx, t, proj)
		return err
	})
	return out, err
}

// RemoveQueueEntry takes an instruction off the list (human action).
func (s *Service) RemoveQueueEntry(ctx context.Context, id string) (gen.Queue, error) {
	var out gen.Queue
	err := s.write(ctx, func(t *txn) error {
		proj, err := s.queueEntryProject(ctx, t, id)
		if err != nil {
			return err
		}
		var body string
		_ = t.QueryRowContext(ctx, `SELECT body FROM queue_entries WHERE id = ?`, id).Scan(&body)
		if _, err := t.ExecContext(ctx, `DELETE FROM queue_entries WHERE id = ?`, id); err != nil {
			return err
		}
		if err := t.emit(ctx, evt{Type: "queue.removed", Project: proj, Actor: "human",
			Summary: "Taken off Up next: " + clip(body, 120), Data: map[string]any{"entry_id": id}}); err != nil {
			return err
		}
		out, err = s.buildQueue(ctx, t, proj)
		return err
	})
	return out, err
}
