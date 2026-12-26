package core

import (
	"context"
	"strings"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// ReviewItem is the human's word on a module or phase that an agent put in review (human action).
// Accepted, it is done. Sent back, it is to be done again, and not in progress: nobody works on it
// until the agent takes it up, which can be the next day.
func (s *Service) ReviewItem(ctx context.Context, itemID string, accept bool, note string) (gen.Item, error) {
	var out gen.Item
	note = strings.TrimSpace(note)
	err := s.write(ctx, func(t *txn) error {
		it, err := s.itemByID(ctx, t, itemID)
		if err != nil {
			return err
		}
		plan, proj, err := s.planAndProject(ctx, t, it.PlanID)
		if err != nil {
			return err
		}
		if it.Status != stReview {
			return errConflict("%s is not in review any more: it is %s", it.label(), statusWords[it.Status])
		}
		if !accept && note == "" {
			return errBad("say what is missing or wrong, so that the agent knows what to do")
		}
		status, body := stTodo, note
		if accept {
			status, body = stDone, strings.TrimSuffix("Accepted. "+note, " ")
		}
		if err := s.setItemStatus(ctx, t, proj, plan, it, status, nil, ownerHuman); err != nil {
			return err
		}
		if _, err := s.createMessage(ctx, t, proj, kindReview, "", it.ID, body, renderReviewed(proj, it, accept, note), ""); err != nil {
			return err
		}
		out, err = s.reloadItem(ctx, t, it.ID)
		return err
	})
	return out, err
}

// addSentBack finds what the human wrote about items they sent back, for those that no agent has
// moved since: the words were written with the change to "not started", not before it.
func (s *Service) addSentBack(ctx context.Context, db q, ex *itemExtras, projectID string, items []itemRow) error {
	since := map[string]time.Time{}
	for i := range items {
		if items[i].Status == stTodo {
			since[items[i].ID] = items[i].StatusSince
		}
	}
	if len(since) == 0 {
		return nil
	}
	rows, err := db.QueryContext(ctx, `SELECT item_id, body, created_at FROM messages
		WHERE project_id = ? AND kind = ? AND item_id IS NOT NULL ORDER BY created_at`, projectID, kindReview)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, body, at string
		if err := rows.Scan(&id, &body, &at); err != nil {
			return err
		}
		if from, ok := since[id]; ok && !parseTS(at).Before(from) {
			ex.sentBack[id] = body
		}
	}
	return rows.Err()
}
