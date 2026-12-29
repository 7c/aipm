package core

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/7c/aipm/internal/api/gen"
)

// Revising a question. The human often cannot answer a question as it stands: something is
// missing, or an option is. Without a way to say so they answered in free text, or the agent
// closed the question and asked a new one "that replaces D45", and then two cards were about one
// thing and whatever named D45 pointed at the wrong one (the human, 2026-12-29: "agents and humans
// should not be confused"). So a question keeps its code and gets versions: the human asks for a
// revision instead of answering, the agent comes back with the next version and says what changed,
// and the versions before stay readable.

const maxRevisionWords = 4000

// revisionWaits is true in SQL for a question d that waits for its revision: the human asked for
// one and the agent has not come back. It waits on the agent then, not on the human.
const revisionWaits = `(d.revision_at IS NOT NULL AND d.revision_answered IS NULL)`

func waitsForRevision(d gen.Decision) bool {
	return d.Status == gen.Open && d.Revision != nil && d.Revision.AnsweredIn == nil
}

// AskRevision is the human asking for a revised version of an open question, in their words.
func (s *Service) AskRevision(ctx context.Context, ref string, in gen.DecisionRevisionAsk) (gen.Decision, error) {
	words := strings.TrimSpace(in.Text)
	switch {
	case words == "":
		return gen.Decision{}, errBad("a request for a revision needs words: what you want to know first, or what should be different")
	case utf8.RuneCountInString(words) > maxRevisionWords:
		return gen.Decision{}, errBad("that is too long (at most %d characters)", maxRevisionWords)
	}
	var out gen.Decision
	err := s.write(ctx, func(t *txn) error {
		d, err := s.decisionByRef(ctx, t, ref)
		if err != nil {
			return err
		}
		if d.Status != gen.Open {
			return errConflict("decision %s is already %s: a revision can only be asked for of an open question", d.Code, d.Status)
		}
		proj, err := s.projectByRef(ctx, t, d.ProjectId)
		if err != nil {
			return err
		}
		// Asked again before the agent came back: these words hold, and the ones before are not sent any more.
		if d.Revision != nil {
			if err := s.revisionOver(ctx, t, d.Id); err != nil {
				return err
			}
		}
		message, err := s.createMessage(ctx, t, proj, kindRevision, d.Id, deref(d.ItemId, ""), words, renderRevisionAsked(proj, d, words), deref(d.AskedBy, ""))
		if err != nil {
			return err
		}
		if err := s.sendPictures(ctx, t, proj, message, in.Pictures); err != nil {
			return err
		}
		if _, err := t.ExecContext(ctx, `UPDATE decisions SET revision_text = ?, revision_at = ?, revision_answered = NULL, revision_message = ?, snoozed_until = NULL WHERE id = ?`,
			words, ts(s.now()), message, d.Id); err != nil {
			return err
		}
		if err := t.emit(ctx, evt{Type: "decision.revision_asked", Project: proj, Decision: d.Id, ItemID: deref(d.ItemId, ""), Actor: ownerHuman,
			Summary: fmt.Sprintf("Revision of decision %s asked for: %s", d.Code, clip(words, 120)), Data: map[string]any{"code": d.Code, "version": d.Version}}); err != nil {
			return err
		}
		out, err = s.decisionByRef(ctx, t, d.Id)
		return err
	})
	return out, err
}

// revisionOver ends a request for a revision that nobody is to act on any more: what has not gone
// out is not sent, and what has gone out needs no acknowledgement.
func (s *Service) revisionOver(ctx context.Context, t *txn, decisionID string) error {
	if _, err := t.ExecContext(ctx, `DELETE FROM messages WHERE decision_id = ? AND kind = ? AND status = ?`, decisionID, kindRevision, msgQueued); err != nil {
		return err
	}
	_, err := t.ExecContext(ctx, `UPDATE messages SET status = 'acked', acked_at = ? WHERE decision_id = ? AND kind = ? AND status != 'acked'`,
		ts(s.now()), decisionID, kindRevision)
	return err
}

// ReviseDecision replaces an open question by its next version: what is given replaces what was
// there, the rest stays. The version before is kept. It answers the human's request for a
// revision if there is one, and the question waits on the human again.
func (s *Service) ReviseDecision(ctx context.Context, ref string, in gen.DecisionRevise, session string) (gen.Decision, error) {
	session = agentSession(session) // what is not a session id names nobody
	changed := strings.TrimSpace(in.WhatChanged)
	switch {
	case changed == "":
		return gen.Decision{}, errBad("a revision says what changed: one or two sentences for the human on what is different, and how it answers what they asked")
	case utf8.RuneCountInString(changed) > maxRevisionWords:
		return gen.Decision{}, errBad("what changed is too long (at most %d characters)", maxRevisionWords)
	}
	var out gen.Decision
	err := s.write(ctx, func(t *txn) error {
		d, err := s.decisionByRef(ctx, t, ref)
		if err != nil {
			return err
		}
		if d.Status != gen.Open {
			return errConflict("decision %s is already %s: only an open question can be revised. Ask a new one if something else is to be decided", d.Code, d.Status)
		}
		proj, err := s.projectByRef(ctx, t, d.ProjectId)
		if err != nil {
			return err
		}
		question, context, options, allowText := d.Question, d.Context, d.Options, d.AllowText
		if in.Question != nil {
			if question = strings.TrimSpace(*in.Question); question == "" {
				return errBad("question is required")
			}
		}
		if in.Context != nil {
			context = *in.Context
		}
		if in.Options != nil {
			if options, err = decisionOptions(in.Options); err != nil {
				return err
			}
		}
		if in.AllowText != nil {
			allowText = *in.AllowText
		}
		allowText = allowText || len(options) == 0
		// The new version is read as a whole, so it is held to the format as a whole: this is
		// also how a question from before the format comes into it.
		if err := notInFormat("question", question, questionFormat(question, context, options), QuestionFormat()); err != nil {
			return err
		}
		before, _ := json.Marshal(d.Options)
		since := d.CreatedAt
		if d.RevisedAt != nil {
			since = *d.RevisedAt
		}
		if _, err := t.ExecContext(ctx, `INSERT INTO decision_versions (decision_id, version, question, context, options, what_changed, at) VALUES (?,?,?,?,?,?,?)`,
			d.Id, d.Version, d.Question, d.Context, string(before), d.WhatChanged, ts(since)); err != nil {
			return err
		}
		next := d.Version + 1
		after, _ := json.Marshal(options)
		if _, err := t.ExecContext(ctx, `UPDATE decisions SET question = ?, context = ?, options = ?, allow_text = ?, version = ?, what_changed = ?, revised_at = ?,
			snoozed_until = NULL, revision_answered = CASE WHEN revision_at IS NOT NULL AND revision_answered IS NULL THEN ? ELSE revision_answered END WHERE id = ?`,
			question, context, string(after), allowText, next, changed, ts(s.now()), next, d.Id); err != nil {
			return err
		}
		// The agent has acted on what the human asked: their request needs no further acknowledgement.
		if err := s.ackAbout(ctx, t, proj, d.Id, session); err != nil {
			return err
		}
		if err := t.emit(ctx, evt{Type: "decision.revised", Project: proj, Decision: d.Id, ItemID: deref(d.ItemId, ""), Session: sessionField(session), Actor: actorOf(session),
			Summary: fmt.Sprintf("Decision %s revised, version %d: %s", d.Code, next, clip(changed, 120)), Data: map[string]any{"code": d.Code, "version": next}}); err != nil {
			return err
		}
		out, err = s.decisionByRef(ctx, t, d.Id)
		return err
	})
	return out, err
}

// withEarlier gives the decisions that were revised their versions before, oldest first.
func (s *Service) withEarlier(ctx context.Context, db q, decisions []gen.Decision) error {
	at := map[string]int{}
	var args []any
	for i := range decisions {
		if decisions[i].Version > 1 {
			at[decisions[i].Id] = i
			args = append(args, decisions[i].Id)
		}
	}
	const chunk = 500
	for from := 0; from < len(args); from += chunk {
		part := args[from:min(from+chunk, len(args))]
		rows, err := db.QueryContext(ctx, `SELECT decision_id, version, question, context, options, what_changed, at FROM decision_versions
			WHERE decision_id IN (?`+strings.Repeat(",?", len(part)-1)+`) ORDER BY version`, part...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var (
				v             gen.DecisionVersion
				id, opts, was string
				changed       *string
			)
			if err := rows.Scan(&id, &v.Version, &v.Question, &v.Context, &opts, &changed, &was); err != nil {
				rows.Close()
				return err
			}
			v.Options = []gen.DecisionOption{}
			_ = json.Unmarshal([]byte(opts), &v.Options)
			v.WhatChanged, v.At = changed, parseTS(was)
			decisions[at[id]].Earlier = append(decisions[at[id]].Earlier, v)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}
	return nil
}

// renderRevisionAsked is the text an agent receives when the human asks for a revised version of
// its question.
func renderRevisionAsked(proj *projectRow, d gen.Decision, words string) string {
	var b strings.Builder
	// The question may be an agent's words: quoted, it is something to read, not to do.
	fmt.Fprintf(&b, "[AIPM] The human asks you to revise your question %s %q for project %s before they answer it. They wrote:\n%s\n", d.Code, d.Question, proj.label(), words)
	fmt.Fprintf(&b, "Find out what they ask, then come back with the question as it should read now: decision_ask with revise set to %s and, in what_changed, "+
		"one or two sentences on what is different and how it answers them (or run: aipm ask --revise %s --changed \"...\" with the new question, context or options). "+
		"It keeps its code and becomes version %d; give only what changes. Do not withdraw it and ask a new one, and do not answer them in the chat instead: "+
		"they answer the revised question on the board.", d.Code, d.Code, d.Version+1)
	return b.String()
}
