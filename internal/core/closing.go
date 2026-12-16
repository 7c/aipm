package core

import (
	"context"
	"fmt"
	"strings"

	"github.com/7c/aipm/internal/api/gen"
)

// Questions that are closed without an answer in AIPM. Often the human answers in the
// conversation with the agent instead, and the question would go on waiting on the board. Both
// sides can close it: the human dismisses it, which sends the agent to the conversation, and the
// agent records what the human said there (or takes the question back, WithdrawDecision). Only
// the human's words are sent to agents, so what an agent records goes nowhere but on the board,
// where it is shown as recorded and the human can replace it (AnswerDecision).

// maxDismissed is how many questions can be dismissed in one step.
const maxDismissed = 200

var dismissWords = map[gen.DismissReason]string{
	gen.DismissedInChat:    "answered in the chat",
	gen.DismissedNotNeeded: "not needed any more",
}

// DismissDecisions closes open questions without an answer here (human action). It is one step,
// so an agent that waits hears about all of them together. What is not open any more stays as it
// is, as an agent may have closed it a moment ago; when nothing is open, that is an error.
func (s *Service) DismissDecisions(ctx context.Context, in gen.DecisionDismiss) ([]gen.Decision, error) {
	why, ok := dismissWords[in.Reason]
	switch {
	case !ok:
		return nil, errBad("the reason is in_chat or not_needed")
	case len(in.Decisions) == 0:
		return nil, errBad("say which questions")
	case len(in.Decisions) > maxDismissed:
		return nil, errBad("at most %d questions at once", maxDismissed)
	}
	note := strings.TrimSpace(deref(in.Note, ""))
	out := []gen.Decision{}
	err := s.write(ctx, func(t *txn) error {
		out = out[:0]
		var closed error
		for _, ref := range in.Decisions {
			d, err := s.decisionByRef(ctx, t, ref)
			if err != nil {
				return err
			}
			if d.Status != gen.Open {
				if closed == nil {
					closed = errConflict("decision %s is already %s", d.Code, d.Status)
				}
				continue
			}
			proj, err := s.projectByRef(ctx, t, d.ProjectId)
			if err != nil {
				return err
			}
			if _, err := t.ExecContext(ctx, `UPDATE decisions SET status = 'dismissed', dismissed_as = ?, dismissed_at = ? WHERE id = ?`,
				string(in.Reason), ts(s.now()), d.Id); err != nil {
				return err
			}
			if err := t.emit(ctx, evt{Type: "decision.dismissed", Project: proj, Decision: d.Id, PlanID: deref(d.PlanId, ""), ItemID: deref(d.ItemId, ""),
				Actor: ownerHuman, Summary: fmt.Sprintf("Decision %s dismissed, %s: %s", d.Code, why, d.Question),
				Data: map[string]any{"code": d.Code, "reason": string(in.Reason)}}); err != nil {
				return err
			}
			if d.ItemId != nil {
				if err := s.releaseItem(ctx, t, proj, *d.ItemId, ownerHuman); err != nil {
					return err
				}
			}
			body := strings.ToUpper(why[:1]) + why[1:]
			if note != "" {
				body += " — " + note
			}
			if _, err := s.createMessage(ctx, t, proj, kindClosed, d.Id, deref(d.ItemId, ""), body, renderDismissed(proj, d, in.Reason, note), deref(d.AskedBy, "")); err != nil {
				return err
			}
			if d, err = s.decisionByRef(ctx, t, d.Id); err != nil {
				return err
			}
			out = append(out, d)
		}
		if len(out) == 0 {
			return closed
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// RecordChatAnswer closes a question with what the human said in the conversation with an agent.
// The words are not checked against AllowText: they said what they said.
func (s *Service) RecordChatAnswer(ctx context.Context, ref string, in gen.DecisionAnswer, session string) (gen.Decision, error) {
	session = agentSession(session) // what is not a session id names nobody
	var out gen.Decision
	err := s.write(ctx, func(t *txn) error {
		d, err := s.decisionByRef(ctx, t, ref)
		if err != nil {
			return err
		}
		toFill := d.Status == gen.Dismissed && deref(d.DismissedAs, "") == string(gen.DismissedInChat)
		if d.Status != gen.Open && !toFill {
			return errConflict("decision %s is already %s", d.Code, d.Status)
		}
		chosen, text, err := answerGiven(d, in)
		if err != nil {
			return err
		}
		if chosen == nil && text == "" {
			return errBad("say what the human said: the option, or their answer in a few words")
		}
		proj, err := s.projectByRef(ctx, t, d.ProjectId)
		if err != nil {
			return err
		}
		option := ""
		if chosen != nil {
			option = chosen.Key
		}
		if err := s.storeAnswer(ctx, t, d.Id, option, text, gen.AnsweredInChat); err != nil {
			return err
		}
		if err := t.emit(ctx, evt{Type: "decision.answered", Project: proj, Decision: d.Id, PlanID: deref(d.PlanId, ""), ItemID: deref(d.ItemId, ""),
			Session: sessionField(session), Actor: actorOf(session),
			Summary: fmt.Sprintf("Decision %s answered in the chat, as the agent recorded it: %s", d.Code, answerWords(chosen, text)),
			Data:    map[string]any{"code": d.Code, "by": string(gen.AnsweredInChat)}}); err != nil {
			return err
		}
		if d.ItemId != nil {
			if err := s.releaseItem(ctx, t, proj, *d.ItemId, ""); err != nil {
				return err
			}
		}
		// "You answered that in the chat" is done with this.
		if err := s.ackAbout(ctx, t, proj, d.Id, session); err != nil {
			return err
		}
		if err := s.tellAsker(ctx, t, proj, d, session, renderRecorded(proj, d, chosen, text, session)); err != nil {
			return err
		}
		if err := s.touchSession(ctx, t, session, proj); err != nil {
			return err
		}
		out, err = s.decisionByRef(ctx, t, d.Id)
		return err
	})
	return out, err
}

// tellAsker tells the session that asked a question that another one closed it: it may be waiting
// for the answer. Not everybody who closes one says which session it is; the asker then hears of
// it too, as it may be somebody else. The text is AIPM's own.
func (s *Service) tellAsker(ctx context.Context, t *txn, proj *projectRow, d gen.Decision, closedBy, text string) error {
	asker := deref(d.AskedBy, "")
	if asker == "" || asker == closedBy || !s.sessionFresh(ctx, t, asker) {
		return nil
	}
	_, err := s.queueMessage(ctx, t, proj, "system", kindClosed, d.Id, deref(d.ItemId, ""), "Closed by an agent", text, asker)
	return err
}

// overtake ends the messages that say a question was closed, as its answer takes their place. An
// agent that has read one without acknowledging it would else go on getting both.
func (s *Service) overtake(ctx context.Context, t *txn, decisionID string) error {
	if _, err := t.ExecContext(ctx, `DELETE FROM messages WHERE decision_id = ? AND kind = ? AND status = ?`, decisionID, kindClosed, msgQueued); err != nil {
		return err
	}
	_, err := t.ExecContext(ctx, `UPDATE messages SET status = 'acked', acked_at = ? WHERE decision_id = ? AND kind = ? AND status != 'acked'`,
		ts(s.now()), decisionID, kindClosed)
	return err
}

// ackAbout acknowledges the messages about a question for the session that acted on them.
func (s *Service) ackAbout(ctx context.Context, t *txn, proj *projectRow, decisionID, session string) error {
	msgs, err := s.messagesWhere(ctx, t, proj, `m.decision_id = ? AND m.status != 'acked'`, decisionID)
	if err != nil {
		return err
	}
	for _, m := range msgs {
		if err := s.ackTx(ctx, t, proj, m.Id, session); err != nil {
			return err
		}
	}
	return nil
}

// maxReminded is how many open questions a reminder names.
const maxReminded = 5

// openQuestions reminds a session of its questions on the board at the moment the human types
// something, because that may be the answer. Questions of sessions that have ended are everybody's.
func (s *Service) openQuestions(ctx context.Context, db q, proj *projectRow, session string) (string, error) {
	open, err := s.decisionsWhere(ctx, db, `d.project_id = ? AND d.status = 'open' AND (d.asked_by = ? OR NOT EXISTS
		(SELECT 1 FROM sessions s WHERE s.id = d.asked_by AND s.state != 'ended')) ORDER BY d.created_at`, proj.ID, session)
	if err != nil || len(open) == 0 {
		return "", err
	}
	names := []string{}
	for i, d := range open {
		if i == maxReminded {
			names = append(names, fmt.Sprintf("and %d more", len(open)-i))
			break
		}
		names = append(names, fmt.Sprintf("%s %q", d.Code, clip(d.Question, 120)))
	}
	return "[AIPM] Still waiting on the human on the board: " + strings.Join(names, ", ") + ".\n" + closeHint, nil
}
