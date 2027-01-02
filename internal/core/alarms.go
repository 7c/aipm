package core

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/7c/aipm/internal/api/gen"
)

// Two things that go wrong quietly between the human and an agent: it asks what the human answered
// before, and it works on without a sign that an answer arrived. Both are said as facts, to the
// agent and to the human, and nothing is done about them by itself.
const (
	// Two questions are the same when this share of their words is, and every number.
	askedAgainShare = 0.7
	// "May I go on?" is asked for something else each time.
	askedMinWords = 4
	// Nine of ten answers are acknowledged within a quarter of an hour.
	remindUnheeded = 15 * time.Minute
	unheededAfter  = 30 * time.Minute
)

// sameQuestion reports whether two questions ask the same thing in nearly the same words. A
// question about version 0.5 is not the one about 0.4.
func sameQuestion(a, b wording) bool {
	if len(a.words) < askedMinWords || len(b.words) < askedMinWords || !slices.Equal(a.numbers, b.numbers) {
		return false
	}
	shared := 0
	for w := range a.words {
		if b.words[w] {
			shared++
		} else if strings.ContainsFunc(w, unicode.IsNumber) {
			return false
		}
	}
	for w := range b.words {
		if !a.words[w] && strings.ContainsFunc(w, unicode.IsNumber) {
			return false
		}
	}
	return float64(shared) >= askedAgainShare*float64(len(a.words)+len(b.words)-shared)
}

// wording is what a question is compared by: its words, and its numbers whole and in their order,
// since 1.0.1 has the words of 1.1.0, and "3 rows of table 12" those of "12 rows of table 3".
type wording struct {
	words   map[string]bool
	numbers []string
}

var numberRe = regexp.MustCompile(`\d+(?:[.,:/-]\d+)*`)

func wordingOf(question string) wording {
	out := wording{words: map[string]bool{}, numbers: numberRe.FindAllString(question, -1)}
	for _, w := range words(question) {
		out.words[w] = true
	}
	return out
}

// markAskedBefore says of each open question which one of the same project the human answered
// before in the same words, the latest answer first. Only what the human answered on the board
// counts: not a standing answer, and not what an agent recorded from its chat, which would reach
// other sessions as the human's word.
func (s *Service) markAskedBefore(ctx context.Context, db q, decisions []gen.Decision) error {
	projects := map[string]bool{}
	args := []any{}
	for _, d := range decisions {
		if d.Status == gen.Open && !projects[d.ProjectId] {
			projects[d.ProjectId] = true
			args = append(args, d.ProjectId)
		}
	}
	if len(args) == 0 {
		return nil
	}
	// Every look at Home comes through here, and most questions were never asked before: only the
	// texts are read, and the one that matches.
	rows, err := db.QueryContext(ctx, `SELECT id, project_id, question FROM decisions WHERE status = 'answered' AND COALESCE(answered_by, 'human') = 'human'
		AND project_id IN (?`+strings.Repeat(",?", len(args)-1)+`) ORDER BY answered_at DESC`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	type answered struct {
		wording
		id string
	}
	before := map[string][]answered{}
	for rows.Next() {
		var id, project, question string
		if err := rows.Scan(&id, &project, &question); err != nil {
			return err
		}
		before[project] = append(before[project], answered{wordingOf(question), id})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	for i := range decisions {
		d := &decisions[i]
		if d.Status != gen.Open {
			continue
		}
		now := wordingOf(d.Question)
		for _, was := range before[d.ProjectId] {
			if !sameQuestion(now, was.wording) {
				continue
			}
			b, err := scanDecision(db.QueryRowContext(ctx, decisionSelect+` WHERE d.id = ?`, was.id))
			if err != nil {
				return err
			}
			var chosen *gen.DecisionOption
			for j := range b.Options {
				if b.Options[j].Key == deref(b.AnswerOption, "") {
					chosen = &b.Options[j]
				}
			}
			// Keys may stand for something else now; what the human read then is the label.
			var same *string
			for j := range d.Options {
				if chosen != nil && strings.EqualFold(d.Options[j].Label, chosen.Label) {
					same = &d.Options[j].Key
				}
			}
			d.AskedBefore = &gen.AskedBefore{Id: b.Id, Code: b.Code, Question: b.Question, Answer: answerWords(chosen, deref(b.AnswerText, "")),
				AnswerOption: same, AnswerText: b.AnswerText, AnsweredAt: deref(b.AnsweredAt, b.CreatedAt)}
			break
		}
	}
	return nil
}

// ---- answers without an acknowledgement ----

// givenAt is when the session that has a message now got it first.
func givenAt(m gen.Message) time.Time {
	to := deref(m.DeliveredTo, "")
	for _, a := range m.Attempts {
		if a.Ok && deref(a.Session, "") == to && (m.DeliveredAt == nil || !a.At.Before(*m.DeliveredAt)) {
			return a.At
		}
	}
	return deref(m.DeliveredAt, m.CreatedAt)
}

// unheeded says how long a session went on after it got a message it has not acknowledged; nil
// while that is not long, or while there is no sign that it went on at all: a terminal that is
// closed, or falls silent, did not end its turn.
func (s *Service) unheeded(m gen.Message, sess *sessionRow) *gen.Unheeded {
	if m.Status != gen.Delivered || sess == nil {
		return nil
	}
	given := givenAt(m)
	atWork := sess.State != sessIdle && sess.State != sessEnded
	if ended := parseTSPtr(sess.TurnEndedAt); !atWork && ended != nil && ended.After(given) {
		if s.now().Sub(given) < unheededAfter {
			return nil
		}
		return &gen.Unheeded{Minutes: int(ended.Sub(given).Minutes()), TurnEnded: true}
	}
	// One that fell silent at work was at it until its last sign.
	atWork = atWork || sess.State == sessIdle && sess.StateSince.Sub(sess.LastSeen) >= quietAfter
	if on := sess.LastSeen.Sub(given); atWork && on >= unheededAfter {
		return &gen.Unheeded{Minutes: int(on.Minutes())}
	}
	return nil
}

// markUnheeded sets it on the messages that nobody acknowledged, except where the human let it be
// or did not say it: a standing answer comes with the same kind of message.
func (s *Service) markUnheeded(ctx context.Context, db q, msgs []gen.Message) error {
	sessions := map[string]*sessionRow{}
	for i := range msgs {
		m := &msgs[i]
		id := deref(m.DeliveredTo, "")
		if m.Status != gen.Delivered || id == "" {
			continue
		}
		if _, known := sessions[id]; !known {
			sess, err := s.sessionByID(ctx, db, id)
			if err != nil {
				return err
			}
			sessions[id] = sess
		}
		if m.Unheeded = s.unheeded(*m, sessions[id]); m.Unheeded == nil {
			continue
		}
		var letBe bool
		if err := db.QueryRowContext(ctx, `SELECT let_be OR EXISTS (SELECT 1 FROM decisions d WHERE d.id = m.decision_id AND d.answered_by = 'standing_answer')
			FROM messages m WHERE m.id = ?`, m.Id).Scan(&letBe); err != nil {
			return err
		}
		if letBe {
			m.Unheeded = nil
		}
	}
	return nil
}

// ListUnheeded lists what the human said that an agent has not acknowledged though it went on.
func (s *Service) ListUnheeded(ctx context.Context) ([]gen.Message, error) {
	out := []gen.Message{}
	var ids []string
	if err := s.eachRow(ctx, `SELECT DISTINCT p.id, '' FROM messages m JOIN projects p ON p.id = m.project_id
		WHERE m.status = 'delivered' AND m.let_be = 0 AND p.archived = 0`, nil, func(id, _ string) { ids = append(ids, id) }); err != nil {
		return nil, err
	}
	for _, id := range ids {
		proj, err := s.projectByRef(ctx, s.db, id)
		if err != nil {
			return nil, err
		}
		msgs, err := s.messagesWhere(ctx, s.db, proj, `m.project_id = ? AND m.status = 'delivered' ORDER BY m.created_at`, id)
		if err != nil {
			return nil, err
		}
		for _, m := range msgs {
			if m.Unheeded != nil {
				out = append(out, m)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}

// SettleUnheeded is what the human does about a message without an acknowledgement: send it once
// more, or let it be.
func (s *Service) SettleUnheeded(ctx context.Context, id string, how gen.UnheededAction) (gen.Message, error) {
	var out gen.Message
	if how != gen.SendAgain && how != gen.LetBe {
		return out, errBad("say send_again or let_be")
	}
	err := s.write(ctx, func(t *txn) error {
		var projectID string
		if err := t.QueryRowContext(ctx, `SELECT project_id FROM messages WHERE id = ?`, id).Scan(&projectID); err == sql.ErrNoRows {
			return errNotFound("no message %q", id)
		} else if err != nil {
			return err
		}
		proj, err := s.projectByRef(ctx, t, projectID)
		if err != nil {
			return err
		}
		load := func() (gen.Message, error) {
			msgs, err := s.messagesWhere(ctx, t, proj, `m.id = ?`, id)
			if err != nil {
				return gen.Message{}, err
			}
			return msgs[0], nil
		}
		m, err := load()
		if err != nil {
			return err
		}
		if m.Status != gen.Delivered {
			return errConflict("this message is %s", map[gen.DeliveryStatus]string{gen.Queued: "on its way", gen.Acked: "acknowledged"}[m.Status])
		}
		e := evt{Project: proj, Actor: "human", Decision: deref(m.DecisionId, ""), Data: map[string]any{"message_id": id}}
		switch how {
		case gen.SendAgain:
			if _, err := t.ExecContext(ctx, `UPDATE messages SET status = 'queued', delivered_at = NULL, delivered_via = NULL, delivered_to = NULL,
				reminded_to = NULL, let_be = 0 WHERE id = ?`, id); err != nil {
				return err
			}
			e.Type, e.Summary = "message.sent_again", fmt.Sprintf("You sent %s again", messageName(m))
			t.after = append(t.after, func() {
				s.notifyProject(projectID)
				go s.activePush(projectID, id)
			})
		case gen.LetBe:
			if _, err := t.ExecContext(ctx, `UPDATE messages SET let_be = 1 WHERE id = ?`, id); err != nil {
				return err
			}
			e.Type, e.Summary = "message.let_be", fmt.Sprintf("You let it be that %s was not acknowledged", messageName(m))
		}
		if err := t.emit(ctx, e); err != nil {
			return err
		}
		out, err = load()
		return err
	})
	return out, err
}

// messageName names a message without a word of what it says.
func messageName(m gen.Message) string {
	switch m.Kind {
	case gen.MessageKindAnswer:
		return "the answer to " + deref(m.DecisionCode, "a question")
	case gen.MessageKindClosed:
		return "the end of " + deref(m.DecisionCode, "a question")
	case gen.MessageKindReviewed:
		return "the word on work in review"
	case gen.MessageKindTodo:
		return "the word on a todo"
	case gen.MessageKindFeedback:
		return "the question about feedback"
	case gen.MessageKindSecurity:
		return "the question about a security finding"
	case gen.MessageKindRevision:
		return "the request to revise a question"
	}
	return "a note"
}

// remindOfUnheeded gives a session one line, once for each message, when it has gone on for a while
// after a message of the human without acknowledging it. AIPM's own words: facts and ids.
func (s *Service) remindOfUnheeded(ctx context.Context, t *txn, proj *projectRow, session string) (string, error) {
	msgs, err := s.messagesWhere(ctx, t, proj, `m.project_id = ? AND m.status = 'delivered' AND m.delivered_to = ?
		AND COALESCE(m.reminded_to, '') != m.delivered_to AND m.let_be = 0 AND COALESCE(d.answered_by, '') != 'standing_answer' ORDER BY m.created_at`, proj.ID, session)
	if err != nil {
		return "", err
	}
	var late []string
	for _, m := range msgs {
		waited := s.now().Sub(givenAt(m))
		if waited < remindUnheeded {
			continue
		}
		late = append(late, fmt.Sprintf("%s (%s), given to you %d minutes ago", messageName(m), m.Id, int(waited.Minutes())))
		if _, err := t.ExecContext(ctx, `UPDATE messages SET reminded_to = delivered_to WHERE id = ?`, m.Id); err != nil {
			return "", err
		}
	}
	if len(late) == 0 {
		return "", nil
	}
	return "[AIPM] The human sees no acknowledgement of " + strings.Join(late, "; ") +
		". If you acted on it, call inbox_ack and say in reply what you did. If you missed it, read it again with inbox_check. If you are still at it, just go on.", nil
}
