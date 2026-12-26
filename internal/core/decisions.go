package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

const decisionSelect = `SELECT d.id, d.project_id, p.handle, p.name, d.code, d.question, d.context, d.options, d.allow_text,
	d.blocking, d.status, d.plan_id, d.item_id, i.path, i.title, d.asked_by, d.answer_option, d.answer_text, d.answered_at, d.created_at,
	d.snoozed_until, m.id, m.status, m.delivered_via, m.delivered_to, m.delivered_at, m.acked_at, m.reply,
	d.answered_by, d.dismissed_as, d.dismissed_at, p.archived, p.standing_after, COALESCE(p.standing_since, '')
	FROM decisions d
	JOIN projects p ON p.id = d.project_id
	LEFT JOIN items i ON i.id = d.item_id
	LEFT JOIN messages m ON m.id = (SELECT id FROM messages WHERE decision_id = d.id ORDER BY created_at DESC, rowid DESC LIMIT 1)`

func scanDecision(sc scanner) (gen.Decision, error) {
	var (
		d                                                gen.Decision
		options, created                                 string
		plan, item, itemPath, itemTitle, askedBy         sql.NullString
		ansOpt, ansText, answeredAt, snoozed             sql.NullString
		msgID, msgStatus, msgVia, msgTo, msgAt, msgAcked sql.NullString
		msgReply                                         sql.NullString
		answeredBy, dismissedAs, dismissedAt             sql.NullString
		archived                                         bool
		standingAfter                                    sql.NullInt64
		standingSince                                    string
	)
	if err := sc.Scan(&d.Id, &d.ProjectId, &d.ProjectHandle, &d.ProjectName, &d.Code, &d.Question, &d.Context, &options,
		&d.AllowText, &d.Blocking, &d.Status, &plan, &item, &itemPath, &itemTitle, &askedBy, &ansOpt, &ansText, &answeredAt, &created,
		&snoozed, &msgID, &msgStatus, &msgVia, &msgTo, &msgAt, &msgAcked, &msgReply, &answeredBy, &dismissedAs, &dismissedAt, &archived, &standingAfter, &standingSince); err != nil {
		return d, err
	}
	d.Options = []gen.DecisionOption{}
	_ = json.Unmarshal([]byte(options), &d.Options)
	d.PlanId, d.ItemId, d.ItemPath, d.ItemTitle, d.AskedBy = strPtr(plan), strPtr(item), strPtr(itemPath), strPtr(itemTitle), strPtr(askedBy)
	d.AnswerOption, d.AnswerText, d.AnsweredAt = strPtr(ansOpt), strPtr(ansText), parseTSPtr(answeredAt)
	d.CreatedAt = parseTS(created)
	if d.Status == gen.Open {
		d.SnoozedUntil = parseTSPtr(snoozed)
	}
	if d.Status == gen.Answered {
		by := gen.AnsweredByHuman // answers from before standing answers existed were all the human's
		switch other := gen.DecisionAnsweredBy(answeredBy.String); other {
		case gen.AnsweredByStandingAnswer, gen.AnsweredInChat:
			by = other
		}
		d.AnsweredBy = &by
	}
	if d.Status == gen.Dismissed {
		d.DismissedAs, d.DismissedAt = strPtr(dismissedAs), parseTSPtr(dismissedAt)
	}
	var since time.Time
	if standingSince != "" {
		since = parseTS(standingSince)
	}
	d.AutoAnswerAt = autoAnswerAt(d, snoozed.Valid, archived, standingAfter, since)
	if msgID.Valid {
		at := parseTSPtr(msgAt)
		if msgStatus.String == msgAcked0 {
			at = parseTSPtr(msgAcked)
		}
		d.Delivery = &gen.Delivery{MessageId: msgID.String, Status: gen.DeliveryStatus(msgStatus.String),
			Via: strPtr(msgVia), Session: strPtr(msgTo), At: at, Reply: strPtr(msgReply)}
	}
	return d, nil
}

const msgAcked0 = msgAcked

func (s *Service) decisionsWhere(ctx context.Context, db q, where string, args ...any) ([]gen.Decision, error) {
	rows, err := db.QueryContext(ctx, decisionSelect+` WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []gen.Decision{}
	for rows.Next() {
		d, err := scanDecision(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	return out, s.markAskedBefore(ctx, db, out)
}

// decisionByRef finds a decision by id, or by `<handle>/<code>` such as `0x995/D4`.
func (s *Service) decisionByRef(ctx context.Context, db q, ref string) (gen.Decision, error) {
	where, args := `d.id = ?`, []any{ref}
	if handle, code, ok := strings.Cut(ref, "/"); ok {
		where, args = `p.handle = ? COLLATE NOCASE AND d.code = ? COLLATE NOCASE`, []any{handle, code}
	}
	d, err := scanDecision(db.QueryRowContext(ctx, decisionSelect+` WHERE `+where, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return d, errNotFound("decision %q not found", ref)
	}
	if err != nil {
		return d, err
	}
	one := []gen.Decision{d}
	err = s.markAskedBefore(ctx, db, one)
	return one[0], err
}

// GetDecision returns one decision.
func (s *Service) GetDecision(ctx context.Context, ref string) (gen.Decision, error) {
	return s.decisionByRef(ctx, s.db, ref)
}

// ListDecisions returns decisions across projects (status may be empty), or of one project.
func (s *Service) ListDecisions(ctx context.Context, projectRef, status string) ([]gen.Decision, error) {
	where, args := "1=1", []any{}
	if projectRef != "" {
		p, err := s.projectByRef(ctx, s.db, projectRef)
		if err != nil {
			return nil, err
		}
		where += " AND d.project_id = ?"
		args = append(args, p.ID)
	}
	if status != "" {
		where += " AND d.status = ?"
		args = append(args, status)
	}
	return s.decisionsWhere(ctx, s.db, where+` ORDER BY d.created_at DESC LIMIT 500`, args...)
}

// AskDecision records a question for the human and marks the blocked item as waiting.
func (s *Service) AskDecision(ctx context.Context, projectRef string, in gen.DecisionCreate, session string) (gen.Decision, error) {
	session = agentSession(session) // what is not a session id names nobody
	var out gen.Decision
	err := s.write(ctx, func(t *txn) error {
		proj, err := s.projectByRef(ctx, t, projectRef)
		if err != nil {
			return err
		}
		question := strings.TrimSpace(in.Question)
		if question == "" {
			return errBad("question is required")
		}
		options := []gen.DecisionOption{}
		if in.Options != nil {
			seen := map[string]bool{}
			for i, o := range *in.Options {
				o.Key, o.Label = strings.TrimSpace(o.Key), strings.TrimSpace(o.Label)
				if o.Label == "" {
					return errBad("option %d needs a label", i+1)
				}
				if o.Key == "" {
					o.Key = string(rune('a' + i))
				}
				if seen[strings.ToLower(o.Key)] {
					return errBad("option key %q is used twice", o.Key)
				}
				seen[strings.ToLower(o.Key)] = true
				options = append(options, o)
			}
		}
		allowText := deref(in.AllowText, true) || len(options) == 0
		var plan *planRow
		var item *itemRow
		var noPlan error
		if p, err := s.planByRef(ctx, t, proj.ID, deref(in.Plan, "")); err == nil {
			plan = p
		} else if in.Plan != nil && *in.Plan != "" {
			return err
		} else {
			noPlan = err
		}
		if in.Item != nil && strings.TrimSpace(*in.Item) != "" {
			if plan == nil {
				return errBad("cannot attach the decision to item %q: %s", *in.Item, noPlan.Error())
			}
			if item, err = s.findItem(ctx, t, plan, *in.Item); err != nil {
				return err
			}
		}
		code, err := s.nextCode(ctx, t, "decisions", "D", proj.ID)
		if err != nil {
			return err
		}
		optJSON, _ := json.Marshal(options)
		id := newID("dec")
		var planID, itemID any
		if plan != nil {
			planID = plan.ID
		}
		if item != nil {
			itemID = item.ID
		}
		if _, err := t.ExecContext(ctx, `INSERT INTO decisions
			(id, project_id, plan_id, item_id, code, question, context, options, allow_text, blocking, status, asked_by, created_at)
			VALUES (?,?,?,?,?,?,?,?,?,?,'open',?,?)`,
			id, proj.ID, planID, itemID, code, question, deref(in.Context, ""), string(optJSON), allowText,
			deref(in.Blocking, true), emptyNull(sessionField(session)), ts(s.now())); err != nil {
			return err
		}
		summary := fmt.Sprintf("Decision %s asked: %s", code, question)
		e := evt{Type: "decision.asked", Project: proj, Decision: id, Session: sessionField(session), Actor: actorOf(session),
			Summary: summary, Data: map[string]any{"code": code}}
		if plan != nil {
			e.PlanID = plan.ID
		}
		if item != nil {
			e.ItemID = item.ID
			e.Summary += questionAbout(item.label(), deref(in.Blocking, true))
		}
		if out, err = s.decisionByRef(ctx, t, id); err != nil {
			return err
		}
		if out.AskedBefore != nil {
			e.Summary += " (asked before as " + out.AskedBefore.Code + ")"
			e.Data["asked_before"] = out.AskedBefore.Code
		}
		if err := t.emit(ctx, e); err != nil {
			return err
		}
		if item != nil && item.Status != stDone && item.Status != stSkipped {
			if err := s.setItemStatus(ctx, t, proj, plan, item, stWaiting, nil, ""); err != nil {
				return err
			}
		}
		if err := s.touchSession(ctx, t, session, proj); err != nil {
			return err
		}
		out, err = s.decisionByRef(ctx, t, id)
		return err
	})
	if err == nil && out.AutoAnswerAt != nil && !out.AutoAnswerAt.After(s.now()) {
		// The project's standing answer takes it at once: the asking agent sees the answer.
		if _, err := s.ApplyStandingAnswers(ctx); err != nil {
			return out, err
		}
		return s.GetDecision(ctx, out.Id)
	}
	return out, err
}

// questionAbout says which item a question belongs to. Only a blocking one holds it up; with the
// others the agent goes on.
func questionAbout(label string, blocking bool) string {
	if blocking {
		return " (blocks " + label + ")"
	}
	return " (about " + label + ", not blocking)"
}

// releaseItem takes an item out of waiting_decision once no open decision blocks it.
// by is who set that in motion, as setItemStatus takes it: ownerHuman for an answer.
func (s *Service) releaseItem(ctx context.Context, t *txn, proj *projectRow, itemID, by string) error {
	it, err := s.itemByID(ctx, t, itemID)
	if err != nil || it.Status != stWaiting {
		return nil //nolint: item may have been removed or moved on
	}
	var open int
	if err := t.QueryRowContext(ctx, `SELECT COUNT(*) FROM decisions WHERE item_id = ? AND status = 'open'`, itemID).Scan(&open); err != nil {
		return err
	}
	if open > 0 {
		return nil
	}
	plan, err := s.planByID(ctx, t, it.PlanID)
	if err != nil {
		return err
	}
	back := it.PrevStatus
	if back == "" || back == stWaiting {
		back = stTodo
	}
	return s.setItemStatus(ctx, t, proj, plan, it, back, nil, by)
}

// answerGiven reads an answer to a question: the option it names, and the words. Words that only
// repeat the option are none.
func answerGiven(d gen.Decision, in gen.DecisionAnswer) (chosen *gen.DecisionOption, text string, err error) {
	option := strings.TrimSpace(deref(in.Option, ""))
	if option != "" {
		for i := range d.Options {
			if strings.EqualFold(d.Options[i].Key, option) {
				chosen = &d.Options[i]
			}
		}
		if chosen == nil {
			return nil, "", errBad("option %q is not one of the choices", option)
		}
	}
	text = strings.TrimSpace(deref(in.Text, ""))
	if chosen != nil && (strings.EqualFold(text, chosen.Key) || strings.EqualFold(text, strings.TrimSpace(chosen.Label))) {
		text = ""
	}
	return chosen, text, nil
}

// AnswerDecision records the human's answer and queues it for the agent (human action). It also
// takes a question that the human dismissed, and one whose answer an agent recorded: what the
// human said is for the human to say.
func (s *Service) AnswerDecision(ctx context.Context, ref string, in gen.DecisionAnswer) (gen.Decision, error) {
	var out gen.Decision
	err := s.write(ctx, func(t *txn) error {
		d, err := s.decisionByRef(ctx, t, ref)
		if err != nil {
			return err
		}
		recorded := d.AnsweredBy != nil && *d.AnsweredBy == gen.AnsweredInChat
		if d.Status != gen.Open && d.Status != gen.Dismissed && !recorded {
			return errConflict("decision %s is already %s", d.Code, d.Status)
		}
		chosen, text, err := answerGiven(d, in)
		if err != nil {
			return err
		}
		if chosen == nil && text == "" {
			return errBad("choose an option or write an answer")
		}
		if text != "" && !d.AllowText && chosen == nil {
			return errBad("this decision only accepts one of its options")
		}
		if err := s.overtake(ctx, t, d.Id); err != nil {
			return err
		}
		proj, err := s.projectByRef(ctx, t, d.ProjectId)
		if err != nil {
			return err
		}
		if err := s.answer(ctx, t, proj, d, chosen, text, nil); err != nil {
			return err
		}
		out, err = s.decisionByRef(ctx, t, d.Id)
		return err
	})
	return out, err
}

// answer closes an open decision and hands the answer to the agent that asked. rule is nil
// for the human's own answer, or the minutes of the standing answer that gave it.
func (s *Service) answer(ctx context.Context, t *txn, proj *projectRow, d gen.Decision, chosen *gen.DecisionOption, text string, rule *int) error {
	option := ""
	if chosen != nil {
		option = chosen.Key
	}
	by, actor := gen.AnsweredByHuman, ownerHuman
	if rule != nil {
		by, actor = gen.AnsweredByStandingAnswer, "system"
	}
	if err := s.storeAnswer(ctx, t, d.Id, option, text, by); err != nil {
		return err
	}
	body := answerWords(chosen, text)
	summary, data := fmt.Sprintf("Decision %s answered: %s", d.Code, body), map[string]any{"code": d.Code}
	msgText := ""
	if rule != nil {
		summary = standingAnswerSummary(d, chosen.Label, *rule)
		data["by"], data["after_minutes"] = string(by), *rule
		msgText = renderStandingAnswer(proj, d, chosen, *rule)
	} else {
		msgText = renderAnswer(proj, d, chosen, text)
	}
	if err := t.emit(ctx, evt{Type: "decision.answered", Project: proj, Decision: d.Id, PlanID: deref(d.PlanId, ""),
		ItemID: deref(d.ItemId, ""), Actor: actor, Summary: summary, Data: data}); err != nil {
		return err
	}
	if d.ItemId != nil {
		if err := s.releaseItem(ctx, t, proj, *d.ItemId, actor); err != nil {
			return err
		}
	}
	_, err := s.createMessage(ctx, t, proj, kindAnswer, d.Id, deref(d.ItemId, ""), body, msgText, deref(d.AskedBy, ""))
	return err
}

func (s *Service) storeAnswer(ctx context.Context, t *txn, id, option, text string, by gen.DecisionAnsweredBy) error {
	_, err := t.ExecContext(ctx, `UPDATE decisions SET status = 'answered', answer_option = ?, answer_text = ?, answered_at = ?, answered_by = ?,
		dismissed_as = NULL, dismissed_at = NULL WHERE id = ?`, emptyNull(option), emptyNull(text), ts(s.now()), string(by), id)
	return err
}

// answerWords is an answer in one line: "Drop v1 — no customers left".
func answerWords(chosen *gen.DecisionOption, text string) string {
	switch {
	case chosen == nil:
		return text
	case text == "":
		return chosen.Label
	}
	return chosen.Label + " — " + text
}

// WithdrawDecision closes an open decision that the agent no longer needs.
func (s *Service) WithdrawDecision(ctx context.Context, ref, session string) (gen.Decision, error) {
	session = agentSession(session) // what is not a session id names nobody
	var out gen.Decision
	err := s.write(ctx, func(t *txn) error {
		d, err := s.decisionByRef(ctx, t, ref)
		if err != nil {
			return err
		}
		if d.Status != gen.Open {
			return errConflict("decision %s is already %s", d.Code, d.Status)
		}
		proj, err := s.projectByRef(ctx, t, d.ProjectId)
		if err != nil {
			return err
		}
		if _, err := t.ExecContext(ctx, `UPDATE decisions SET status = 'withdrawn' WHERE id = ?`, d.Id); err != nil {
			return err
		}
		if err := s.tellAsker(ctx, t, proj, d, session, renderWithdrawn(proj, d, session)); err != nil {
			return err
		}
		if err := t.emit(ctx, evt{Type: "decision.withdrawn", Project: proj, Decision: d.Id, Session: sessionField(session),
			Actor: actorOf(session), Summary: fmt.Sprintf("Decision %s withdrawn: %s", d.Code, d.Question),
			Data: map[string]any{"code": d.Code}}); err != nil {
			return err
		}
		if d.ItemId != nil {
			if err := s.releaseItem(ctx, t, proj, *d.ItemId, ""); err != nil {
				return err
			}
		}
		if err := s.touchSession(ctx, t, session, proj); err != nil {
			return err
		}
		out, err = s.decisionByRef(ctx, t, d.Id)
		return err
	})
	return out, err
}
