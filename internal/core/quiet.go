package core

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// Agents forget the board in the middle of long work. A session that reported nothing for a
// while gets one line with the facts, once until it reports again. The line is AIPM's own: of
// what agents wrote it only names titles, as the start of a session does.
const (
	quietTurns = 8
	quietWork  = 30 * time.Minute
	// After this many turns in a folder that is no project the agent is told, once.
	strayTurns = 5
)

// sessionReported starts the count of a session anew when it put something on the board.
func (t *txn) sessionReported(ctx context.Context, e evt, now time.Time) error {
	kind, _, _ := strings.Cut(e.Type, ".")
	switch kind {
	case "plan", "item", "items", "decision", "todo", "project", "message":
	default:
		return nil
	}
	// What was delivered to a session is not something it reported.
	if !ValidSessionID(e.Actor) || e.Type == "message.delivered" {
		return nil
	}
	_, err := t.ExecContext(ctx, `UPDATE sessions SET quiet_turns = 0, reported_at = ?, reminded = 0 WHERE id = ?`, ts(now), e.Actor)
	return err
}

// remindQuiet counts the turns of a session, and gives the line it gets when it has been quiet for
// long: at a prompt by its turns, in the middle of a turn by the time it has worked on.
func (s *Service) remindQuiet(ctx context.Context, t *txn, sess *sessionRow, proj *projectRow, prompt bool) (string, error) {
	var turns int
	var reminded bool
	var reported, began sql.NullString
	if err := t.QueryRowContext(ctx, `SELECT quiet_turns, reminded, reported_at, turn_at FROM sessions WHERE id = ?`, sess.ID).
		Scan(&turns, &reminded, &reported, &began); err != nil {
		return "", err
	}
	if prompt {
		if _, err := t.ExecContext(ctx, `UPDATE sessions SET quiet_turns = quiet_turns + 1, turn_at = ? WHERE id = ?`, ts(s.now()), sess.ID); err != nil {
			return "", err
		}
	}
	if reminded {
		return "", nil
	}
	line := ""
	switch {
	case proj == nil:
		if prompt && turns >= strayTurns && !scratchFolder(sess.Root) {
			line = "[AIPM] This folder is not a project on the human's board. If it is a project they should be able to follow, " +
				"register it with project_open and commit the AIPM.conf it writes. If not, go on: this is said once."
		}
	case prompt:
		if turns >= quietTurns {
			line = fmt.Sprintf("[AIPM] No board update from this session for %d turns.", turns)
		}
	default:
		// The turn began with a prompt or a message, not when the session went to work: a turn that the human
		// stopped has no end. An update in the turn starts the time anew, and so does a wait for
		// the human. Between two turns there is no time to count.
		since := parseTSPtr(began)
		if since == nil {
			break
		}
		if at := parseTSPtr(reported); at != nil && at.After(*since) {
			since = at
		}
		if worked := s.now().Sub(*since); worked >= quietWork {
			line = fmt.Sprintf("[AIPM] No board update from this session for %d minutes of work.", int(worked.Minutes()))
		}
	}
	if line == "" {
		return "", nil
	}
	if proj != nil {
		about, err := s.whatToReport(ctx, t, proj)
		if err != nil {
			return "", err
		}
		line += " " + about
	}
	_, err := t.ExecContext(ctx, `UPDATE sessions SET reminded = 1 WHERE id = ?`, sess.ID)
	return line, err
}

// turnStarts notes that a turn of the session began without a prompt: a message of the human woke it.
func (t *txn) turnStarts(ctx context.Context, session string, now time.Time) error {
	_, err := t.ExecContext(ctx, `UPDATE sessions SET turn_at = ? WHERE id = ?`, ts(now), session)
	return err
}

// workStarts counts the time a session works in this turn from now. Between turns it does nothing.
func (t *txn) workStarts(ctx context.Context, session string, now time.Time) error {
	_, err := t.ExecContext(ctx, `UPDATE sessions SET turn_at = ? WHERE id = ? AND turn_at IS NOT NULL`, ts(now), session)
	return err
}

// whatToReport says what the board has at the moment, and what to call when that is not so.
func (s *Service) whatToReport(ctx context.Context, db q, proj *projectRow) (string, error) {
	plans, err := s.plansForProject(ctx, db, proj.ID)
	if err != nil {
		return "", err
	}
	active := activePlan(plans)
	if active == nil {
		return "The board has no plan in progress. If this is work in several steps, upload it with plan_submit; for something small, just go on.", nil
	}
	items, err := s.itemsForPlan(ctx, db, active.ID)
	if err != nil {
		return "", err
	}
	const ask = " If that moved, call item_update; if you are on something else, just go on."
	for i := range items {
		if items[i].Status == stInProgress {
			return "In progress on the board: " + *nowLine(items) + "." + ask, nil
		}
	}
	return fmt.Sprintf("Nothing of the plan %s is in progress on the board. If you are working on it, call item_update; if you are on something else, just go on.",
		active.label()), nil
}

func scratchFolder(path string) bool {
	for _, dir := range []string{"/tmp", "/var/tmp", "/private/tmp", "/private/var/folders", "/var/folders"} {
		if path == dir || strings.HasPrefix(path, dir+"/") {
			return true
		}
	}
	return false
}
