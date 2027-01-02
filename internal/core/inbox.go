package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

const messageSelect = `SELECT m.id, m.project_id, m.kind, m.decision_id, d.code, d.question, i.path, i.title, m.body, m.text, m.target_session, m.status,
	m.delivered_at, m.delivered_via, m.delivered_to, m.acked_at, m.reply, m.created_at
	FROM messages m
	LEFT JOIN decisions d ON d.id = m.decision_id
	LEFT JOIN items i ON i.id = m.item_id`

// messagesWhere loads messages with their delivery attempts.
func (s *Service) messagesWhere(ctx context.Context, db q, proj *projectRow, where string, args ...any) ([]gen.Message, error) {
	rows, err := db.QueryContext(ctx, messageSelect+` WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	out := []gen.Message{}
	index := map[string]int{}
	for rows.Next() {
		var (
			m                                                                  gen.Message
			decision, code, path, title, target, deliveredAt, via, to, ackedAt sql.NullString
			reply, question                                                    sql.NullString
			created                                                            string
		)
		if err := rows.Scan(&m.Id, &m.ProjectId, &m.Kind, &decision, &code, &question, &path, &title, &m.Body, &m.Text, &target, &m.Status,
			&deliveredAt, &via, &to, &ackedAt, &reply, &created); err != nil {
			rows.Close()
			return nil, err
		}
		m.ProjectHandle = proj.Handle
		m.DecisionId, m.DecisionCode, m.ItemPath, m.TargetSession = strPtr(decision), strPtr(code), strPtr(path), strPtr(target)
		m.ItemTitle = strPtr(title)
		m.DeliveredAt, m.DeliveredVia, m.DeliveredTo, m.AckedAt = parseTSPtr(deliveredAt), strPtr(via), strPtr(to), parseTSPtr(ackedAt)
		m.Reply, m.DecisionQuestion = strPtr(reply), strPtr(question)
		m.CreatedAt = parseTS(created)
		m.Attempts = []gen.DeliveryAttempt{}
		index[m.Id] = len(out)
		out = append(out, m)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(out) == 0 {
		return out, err
	}
	sentWith := make([]string, len(out))
	for i := range out {
		sentWith[i] = out[i].Id
	}
	pictures, err := s.picturesOf(ctx, db, sentWith)
	if err != nil {
		return nil, err
	}
	for i := range out {
		if with := pictures[out[i].Id]; len(with) > 0 {
			out[i].Pictures = &with
		}
	}
	ids := make([]any, 0, len(out))
	for _, m := range out {
		ids = append(ids, m.Id)
	}
	arows, err := db.QueryContext(ctx, `SELECT message_id, at, mechanism, session, ok, detail FROM delivery_attempts
		WHERE message_id IN (?`+strings.Repeat(",?", len(ids)-1)+`) ORDER BY id`, ids...)
	if err != nil {
		return nil, err
	}
	defer arows.Close()
	for arows.Next() {
		var (
			id, at          string
			a               gen.DeliveryAttempt
			session, detail sql.NullString
		)
		if err := arows.Scan(&id, &at, &a.Mechanism, &session, &a.Ok, &detail); err != nil {
			return nil, err
		}
		a.At, a.Session, a.Detail = parseTS(at), strPtr(session), strPtr(detail)
		out[index[id]].Attempts = append(out[index[id]].Attempts, a)
	}
	if err := arows.Err(); err != nil {
		return nil, err
	}
	arows.Close()
	return out, s.markUnheeded(ctx, db, out)
}

// createMessage queues a message from the human for the project's agents.
func (s *Service) createMessage(ctx context.Context, t *txn, proj *projectRow, kind, decisionID, itemID, body, text, target string) (string, error) {
	return s.queueMessage(ctx, t, proj, ownerHuman, kind, decisionID, itemID, body, text, target)
}

// queueMessage queues a message that actor, the human or AIPM itself, has for the agents.
func (s *Service) queueMessage(ctx context.Context, t *txn, proj *projectRow, actor, kind, decisionID, itemID, body, text, target string) (string, error) {
	id := newID("msg")
	text = text + "\n" + messageFooter(id)
	if _, err := t.ExecContext(ctx, `INSERT INTO messages (id, project_id, kind, decision_id, item_id, body, text, target_session, status, created_at)
		VALUES (?,?,?,?,?,?,?,?,'queued',?)`,
		id, proj.ID, kind, emptyNull(decisionID), emptyNull(itemID), body, text, emptyNull(target), ts(s.now())); err != nil {
		return "", err
	}
	summary := "Note for the agent queued: " + clip(body, 120)
	switch kind {
	case kindAnswer:
		summary = "Answer queued for the agent: " + clip(body, 120)
	case kindClosed:
		summary = "The agent will be told about a closed question: " + clip(body, 120)
	case kindReview:
		summary = "The agent will be told what you said to work in review: " + clip(body, 120)
	case kindTodo:
		summary = "The agent will be told what you did with a todo: " + clip(body, 120)
	case kindRevision:
		summary = "The agent will be asked to revise its question: " + clip(body, 120)
	case kindVault:
		summary = "The agent will be told: " + clip(body, 120)
	case kindFeedback:
		summary = "The agent will be asked about feedback: " + clip(body, 120)
	case kindSecurity:
		// Not what: a question about a finding says what the finding is about, and events are
		// copied into the audit log.
		summary = "The agent will be asked about a security finding"
	}
	if err := t.emit(ctx, evt{Type: "message.queued", Project: proj, Decision: decisionID, ItemID: itemID, Actor: actor,
		Summary: summary, Data: map[string]any{"message_id": id, "kind": kind}}); err != nil {
		return "", err
	}
	projectID := proj.ID
	t.after = append(t.after, func() {
		s.notifyProject(projectID)
		go s.activePush(projectID, id)
	})
	return id, nil
}

func clip(v string, n int) string {
	v = strings.Join(strings.Fields(v), " ")
	if len([]rune(v)) <= n {
		return v
	}
	return string([]rune(v)[:n]) + "…"
}

// freshFor is how long after its last sign of life a session counts as still there.
const freshFor = 30 * time.Minute

// sessionFresh reports whether a session is likely still able to receive messages.
func (s *Service) sessionFresh(ctx context.Context, db q, id string) bool {
	sess, err := s.sessionByID(ctx, db, id)
	if err != nil || sess == nil || sess.State == sessEnded {
		return false
	}
	return s.Listening(id) || s.now().Sub(sess.LastSeen) < freshFor
}

// pushable reports whether activePush would hand a message to this session with
// `codex queue`: an idle Codex session on this machine, not parked, and recently seen.
func (s *Service) pushable(sess *sessionRow) bool {
	return sess.Agent == "codex" && sess.State == sessIdle && sess.Host == s.Host && !s.Listening(sess.ID) &&
		s.now().Sub(sess.LastSeen) < freshFor
}

// canWake reports whether a message reaches an idle session now, without anyone typing in
// it: a parked waiter takes it, or activePush queues it into Codex.
func (s *Service) canWake(sess *sessionRow) bool {
	if s.Listening(sess.ID) {
		return true
	}
	if !s.pushable(sess) {
		return false
	}
	_, err := s.LookPath("codex")
	return err == nil
}

// takeTx selects the messages a session should receive now and records their delivery.
// With includeDelivered, messages delivered earlier but never acknowledged are repeated.
func (s *Service) takeTx(ctx context.Context, t *txn, proj *projectRow, session, via string, includeDelivered bool) ([]gen.Message, error) {
	all, err := s.messagesWhere(ctx, t, proj, `m.project_id = ? AND m.status != 'acked' ORDER BY m.created_at`, proj.ID)
	if err != nil {
		return nil, err
	}
	fresh := map[string]bool{}
	isFresh := func(id string) bool {
		if v, ok := fresh[id]; ok {
			return v
		}
		fresh[id] = s.sessionFresh(ctx, t, id)
		return fresh[id]
	}
	var picked []gen.Message
	for _, m := range all {
		if target := deref(m.TargetSession, ""); target != "" && target != session && isFresh(target) {
			continue
		}
		if m.Status == gen.Delivered {
			if !includeDelivered {
				continue
			}
			if to := deref(m.DeliveredTo, ""); to != "" && to != session && isFresh(to) {
				continue
			}
		}
		picked = append(picked, m)
	}
	now := s.now()
	for i := range picked {
		m := &picked[i]
		mechanism := via
		if m.Status == gen.Queued {
			if _, err := t.ExecContext(ctx, `UPDATE messages SET status = 'delivered', delivered_at = ?, delivered_via = ?, delivered_to = ? WHERE id = ?`,
				ts(now), via, emptyNull(session), m.Id); err != nil {
				return nil, err
			}
			m.Status, m.DeliveredAt, m.DeliveredVia, m.DeliveredTo = gen.Delivered, &now, &via, emptyPtr(session)
			what := "Note"
			switch m.Kind {
			case gen.MessageKindAnswer:
				what = "Answer to " + deref(m.DecisionCode, "decision")
			case gen.MessageKindClosed:
				what = "The end of " + deref(m.DecisionCode, "decision")
			case gen.MessageKindReviewed:
				what = "What you said to work in review"
			case gen.MessageKindTodo:
				what = "What you did with a todo"
			case gen.MessageKindFeedback:
				what = "Your question about feedback"
			case gen.MessageKindSecurity:
				what = "Your question about a security finding"
			case gen.MessageKindRevision:
				what = "Your request to revise a question"
			}
			if err := t.emit(ctx, evt{Type: "message.delivered", Project: proj, Decision: deref(m.DecisionId, ""),
				Session: sessionField(session), Actor: "system",
				Summary: fmt.Sprintf("%s delivered to %s via %s", what, actorOf(session), via),
				Data:    map[string]any{"message_id": m.Id, "via": via}}); err != nil {
				return nil, err
			}
		} else {
			mechanism = via + " (repeat)"
			if _, err := t.ExecContext(ctx, `UPDATE messages SET delivered_to = ? WHERE id = ?`, emptyNull(session), m.Id); err != nil {
				return nil, err
			}
			m.DeliveredTo = emptyPtr(session)
		}
		if _, err := t.ExecContext(ctx, `INSERT INTO delivery_attempts (message_id, at, mechanism, session, ok) VALUES (?,?,?,?,1)`,
			m.Id, ts(now), mechanism, emptyNull(session)); err != nil {
			return nil, err
		}
		m.Attempts = append(m.Attempts, gen.DeliveryAttempt{At: now, Mechanism: mechanism, Session: emptyPtr(session), Ok: true})
	}
	if picked == nil {
		picked = []gen.Message{}
	}
	return picked, nil
}

// take delivers what is waiting for a session. With wakes set the delivery wakes an idle
// session (the hook waiter), so a session that got something is working from then on.
func (s *Service) take(ctx context.Context, proj *projectRow, session, via string, includeDelivered, wakes bool) ([]gen.Message, error) {
	var out []gen.Message
	err := s.write(ctx, func(t *txn) error {
		was, err := s.sessionByID(ctx, t, session)
		if err != nil {
			return err
		}
		if err := s.seenSession(ctx, t, session, proj, false); err != nil {
			return err
		}
		if out, err = s.takeTx(ctx, t, proj, session, via, includeDelivered); err != nil || !wakes || len(out) == 0 {
			return err
		}
		if err := s.seenSession(ctx, t, session, proj, true); err != nil {
			return err
		}
		if was != nil && was.State != sessIdle && was.State != sessEnded {
			return nil // in the middle of a turn: the waiter of the last pause was still parked
		}
		return t.turnStarts(ctx, session, s.now())
	})
	return out, err
}

// GetInbox returns the messages a session has not acknowledged and marks them delivered.
// With wait > 0 it blocks until a new message arrives or the time is up.
func (s *Service) GetInbox(ctx context.Context, projectRef, session string, wait time.Duration, via string) (gen.Inbox, error) {
	session = agentSession(session) // what is not a session id names nobody
	out := gen.Inbox{Messages: []gen.Message{}}
	proj, err := s.projectByRef(ctx, s.db, projectRef)
	if err != nil {
		return out, err
	}
	if via == "" {
		via = "pull"
	}
	var msgs []gen.Message
	if wait > 0 {
		msgs, _, err = s.waitMessages(ctx, proj, session, wait, via, false)
		if err == nil && session != "" {
			err = s.write(ctx, func(t *txn) error { return t.workStarts(ctx, session, s.now()) }) // waiting was no work
		}
	} else {
		msgs, err = s.take(ctx, proj, session, via, true, false)
	}
	if err != nil {
		return out, err
	}
	if msgs != nil {
		out.Messages = msgs
	}
	out.Text = inboxText(out.Messages)
	return out, nil
}

func (s *Service) ackTx(ctx context.Context, t *txn, proj *projectRow, id, session string) error {
	res, err := t.ExecContext(ctx, `UPDATE messages SET status = 'acked', acked_at = ? WHERE id = ? AND project_id = ? AND status != 'acked'`,
		ts(s.now()), id, proj.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil
	}
	// A question about a security finding brought the report with it. The message stays, with
	// the human's question and the code of the finding; the report and its title do not.
	var kind, body string
	if err := t.QueryRowContext(ctx, `SELECT kind, body FROM messages WHERE id = ?`, id).Scan(&kind, &body); err != nil {
		return err
	}
	if kind == kindSecurity {
		var seq int64
		switch err := t.QueryRowContext(ctx, `SELECT f.seq FROM security_words w JOIN security_findings f ON f.id = w.finding_id WHERE w.message_id = ?`, id).Scan(&seq); {
		case errors.Is(err, sql.ErrNoRows):
			seq = 0
		case err != nil:
			return err
		}
		about := "a security finding of this project"
		if seq > 0 {
			about = fmt.Sprintf("a security finding of this project (S%d)", seq)
		}
		if _, err := t.ExecContext(ctx, `UPDATE messages SET text = ? WHERE id = ?`, "[AIPM] The human asked about "+about+":\n"+body+securityReportGone, id); err != nil {
			return err
		}
	}
	if err := questionRead(ctx, t, kind, id); err != nil {
		return err
	}
	return t.emit(ctx, evt{Type: "message.acked", Project: proj, Session: sessionField(session), Actor: actorOf(session),
		Summary: fmt.Sprintf("%s acknowledged a message from the human", actorOf(session)),
		Data:    map[string]any{"message_id": id}})
}

// questionRead settles a question about a feedback or a security finding whose answer came
// before its message went out: the agent read the question in its list, or answered without it.
// While its message waited, the question still counted as owed, as nobody had been given it. Now
// that it was read, it is answered when an agent of its project wrote after it; only a question
// that was read and has no word of such an agent after it is still owed one. What the holder of
// a token for the Security list wrote on a finding, and a line that says what was changed, is
// no answer.
func questionRead(ctx context.Context, t *txn, kind, message string) error {
	var q string
	switch kind {
	case kindFeedback:
		q = `UPDATE feedback SET asked = 0 WHERE asked = 1 AND id = (SELECT feedback_id FROM feedback_words WHERE message_id = ?1)
		     AND NOT EXISTS (SELECT 1 FROM feedback_words q JOIN messages m ON m.id = q.message_id WHERE q.feedback_id = feedback.id
		       AND (m.status != 'acked' OR NOT EXISTS (SELECT 1 FROM feedback_words a WHERE a.feedback_id = q.feedback_id AND a.human = 0 AND a.kind = 'said' AND a.rowid > q.rowid)))`
	case kindSecurity:
		q = `UPDATE security_findings SET asked = 0 WHERE asked = 1 AND id = (SELECT finding_id FROM security_words WHERE message_id = ?1)
		     AND NOT EXISTS (SELECT 1 FROM security_words q JOIN messages m ON m.id = q.message_id WHERE q.finding_id = security_findings.id
		       AND (m.status != 'acked' OR NOT EXISTS (SELECT 1 FROM security_words a WHERE a.finding_id = q.finding_id AND a.human = 0 AND a.kind = '' AND a.token_id IS NULL AND a.rowid > q.rowid)))`
	default:
		return nil
	}
	_, err := t.ExecContext(ctx, q, message)
	return err
}

// maxReply is how long an agent's reply to a message may be: one line in the delivery trail.
const maxReply = 400

// replyTx keeps what an agent said it did with a message, also when the message was acknowledged
// before, as it is when the agent moves on the item it is about.
func (s *Service) replyTx(ctx context.Context, t *txn, proj *projectRow, id, reply, session string) error {
	res, err := t.ExecContext(ctx, `UPDATE messages SET reply = ? WHERE id = ? AND project_id = ? AND COALESCE(reply, '') != ?`, reply, id, proj.ID, reply)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil
	}
	return t.emit(ctx, evt{Type: "message.replied", Project: proj, Session: sessionField(session), Actor: actorOf(session),
		Summary: fmt.Sprintf("%s says what became of a message: %s", actorOf(session), reply), Data: map[string]any{"message_id": id}})
}

// AckInbox marks messages as acted on, with a line on what the agent did if it gives one, and
// returns what is still pending.
func (s *Service) AckInbox(ctx context.Context, projectRef string, ids []string, reply, session string) (gen.Inbox, error) {
	session = agentSession(session) // what is not a session id names nobody
	reply = strings.Join(strings.Fields(reply), " ")
	if n := len([]rune(reply)); n > maxReply {
		return gen.Inbox{}, errBad("the reply is one line for the human, at most %d characters; this has %d", maxReply, n)
	}
	out := gen.Inbox{Messages: []gen.Message{}}
	proj, err := s.projectByRef(ctx, s.db, projectRef)
	if err != nil {
		return out, err
	}
	err = s.write(ctx, func(t *txn) error {
		for _, id := range ids {
			id = strings.TrimSpace(id)
			if err := s.ackTx(ctx, t, proj, id, session); err != nil {
				return err
			}
			if reply == "" {
				continue
			}
			if err := s.replyTx(ctx, t, proj, id, reply, session); err != nil {
				return err
			}
		}
		if err := s.touchSession(ctx, t, session, proj); err != nil {
			return err
		}
		msgs, err := s.takeTx(ctx, t, proj, session, "pull", true)
		out.Messages = msgs
		return err
	})
	out.Text = inboxText(out.Messages)
	return out, err
}

// ackAnswersForItem acknowledges delivered answers once the agent acts on the item they unblocked,
// and what the human said to it in review once the agent moves it on.
func (s *Service) ackAnswersForItem(ctx context.Context, t *txn, proj *projectRow, it *itemRow, session string) error {
	rows, err := t.QueryContext(ctx, `SELECT m.id FROM messages m LEFT JOIN decisions d ON d.id = m.decision_id
		WHERE m.status = 'delivered' AND (d.item_id = ?1 OR (m.item_id = ?1 AND m.kind = ?2))`, it.ID, kindReview)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		if err := s.ackTx(ctx, t, proj, id, session); err != nil {
			return err
		}
	}
	return nil
}

// ListMessages returns every message of a project with its delivery trail.
func (s *Service) ListMessages(ctx context.Context, projectRef string) ([]gen.Message, error) {
	proj, err := s.projectByRef(ctx, s.db, projectRef)
	if err != nil {
		return nil, err
	}
	return s.messagesWhere(ctx, s.db, proj, `m.project_id = ? ORDER BY m.created_at DESC LIMIT 500`, proj.ID)
}

// CreateNote queues a free-form note from the human (human action).
func (s *Service) CreateNote(ctx context.Context, projectRef string, in gen.NoteCreate) (gen.Message, error) {
	var out gen.Message
	err := s.write(ctx, func(t *txn) error {
		proj, err := s.projectByRef(ctx, t, projectRef)
		if err != nil {
			return err
		}
		body := strings.TrimSpace(in.Body)
		if body == "" {
			return errBad("the note is empty")
		}
		var item *itemRow
		if in.Item != nil && strings.TrimSpace(*in.Item) != "" {
			plan, err := s.planByRef(ctx, t, proj.ID, deref(in.Plan, ""))
			if err != nil {
				return err
			}
			if item, err = s.findItem(ctx, t, plan, *in.Item); err != nil {
				return err
			}
		}
		itemID := ""
		if item != nil {
			itemID = item.ID
		}
		id, err := s.createMessage(ctx, t, proj, kindNote, "", itemID, body, renderNote(proj, item, body), deref(in.TargetSession, ""))
		if err != nil {
			return err
		}
		if err := s.sendPictures(ctx, t, proj, id, in.Pictures); err != nil {
			return err
		}
		msgs, err := s.messagesWhere(ctx, t, proj, `m.id = ?`, id)
		if err != nil {
			return err
		}
		out = msgs[0]
		return nil
	})
	return out, err
}

// ---- waiters: sessions parked until a message arrives ----

type waiter struct {
	ch      chan struct{}
	cancel  chan struct{}
	session string
	hook    bool
}

func (s *Service) addWaiter(projectID, session string, hook bool) *waiter {
	w := &waiter{ch: make(chan struct{}, 1), cancel: make(chan struct{}), session: session, hook: hook}
	s.mu.Lock()
	set := s.waiters[projectID]
	if set == nil {
		set = map[*waiter]struct{}{}
		s.waiters[projectID] = set
	}
	if hook {
		// One hook waiter per session: the newest replaces older ones.
		for other := range set {
			if other.hook && other.session == session {
				close(other.cancel)
				delete(set, other)
				s.listenCount[session]--
			}
		}
	}
	set[w] = struct{}{}
	announce := false
	if session != "" {
		s.listenCount[session]++
		if timer := s.linger[session]; timer != nil {
			timer.Stop()
			delete(s.linger, session)
		}
		if !s.announced[session] {
			s.announced[session] = true
			announce = true
		}
	}
	s.mu.Unlock()
	if announce {
		s.emitListening(session, true)
	}
	return w
}

func (s *Service) removeWaiter(projectID string, w *waiter) {
	s.mu.Lock()
	defer s.mu.Unlock()
	set := s.waiters[projectID]
	if _, ok := set[w]; !ok {
		return // already replaced by a newer waiter
	}
	delete(set, w)
	if w.session == "" {
		return
	}
	s.listenCount[w.session]--
	if s.listenCount[w.session] > 0 {
		return
	}
	delete(s.listenCount, w.session)
	session := w.session
	// Hook waiters reconnect every poll; only report "stopped listening" if nobody returns.
	s.linger[session] = time.AfterFunc(s.Linger, func() {
		s.mu.Lock()
		gone := s.listenCount[session] == 0 && s.announced[session]
		if gone {
			delete(s.announced, session)
			delete(s.linger, session)
		}
		s.mu.Unlock()
		if gone {
			s.emitListening(session, false)
		}
	})
}

// cancelWaiters releases all hook waiters of a session (used when it ends).
func (s *Service) cancelWaiters(session string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, set := range s.waiters {
		for w := range set {
			if w.session == session && w.hook {
				close(w.cancel)
				delete(set, w)
				s.listenCount[session]--
			}
		}
	}
	if s.listenCount[session] <= 0 {
		delete(s.listenCount, session)
		delete(s.announced, session)
	}
}

func (s *Service) notifyProject(projectID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for w := range s.waiters[projectID] {
		select {
		case w.ch <- struct{}{}:
		default:
		}
	}
}

// Listening reports whether a parked waiter is connected for the session, so that a new
// message wakes it immediately.
func (s *Service) Listening(session string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.announced[session]
}

func (s *Service) emitListening(session string, on bool) {
	ctx := context.Background()
	_ = s.write(ctx, func(t *txn) error {
		sess, err := s.sessionByID(ctx, t, session)
		if err != nil || sess == nil {
			return err
		}
		var proj *projectRow
		if sess.ProjectID != "" {
			proj, _ = s.projectByRef(ctx, t, sess.ProjectID)
		}
		summary := fmt.Sprintf("%s is parked and will wake on a message", session)
		if !on {
			summary = fmt.Sprintf("%s is no longer parked", session)
		}
		return t.emit(ctx, evt{Type: "session.listening", Project: proj, Session: session, Summary: summary,
			Data: map[string]any{"listening": on}})
	})
}

// waitMessages parks the caller until a new message for the session arrives, the time is
// up, or (for hook waiters) a newer waiter replaces it.
func (s *Service) waitMessages(ctx context.Context, proj *projectRow, session string, d time.Duration, via string, hook bool) ([]gen.Message, bool, error) {
	w := s.addWaiter(proj.ID, session, hook)
	defer s.removeWaiter(proj.ID, w)
	// Parked, an idle session can be woken: what the human lined up may go out now.
	if err := s.write(ctx, func(t *txn) error {
		_, err := s.releaseNext(ctx, t, proj, "")
		return err
	}); err != nil {
		return nil, false, err
	}
	deadline := time.NewTimer(d)
	defer deadline.Stop()
	for {
		msgs, err := s.take(ctx, proj, session, via, false, hook)
		if err != nil || len(msgs) > 0 {
			return msgs, false, err
		}
		select {
		case <-w.ch:
		case <-w.cancel:
			return nil, true, nil
		case <-deadline.C:
			return nil, false, nil
		case <-ctx.Done():
			return nil, false, nil
		}
	}
}

// activePush reaches agents that cannot be woken by a waiter. Today that is Codex, through
// `codex queue`, for sessions that are open and idle.
func (s *Service) activePush(projectID, messageID string) {
	time.Sleep(400 * time.Millisecond) // let connected waiters take it first
	ctx := context.Background()
	codex, err := s.LookPath("codex")
	if err != nil {
		return
	}
	proj, err := s.projectByRef(ctx, s.db, projectID)
	if err != nil {
		return
	}
	msgs, err := s.messagesWhere(ctx, s.db, proj, `m.id = ? AND m.status = 'queued'`, messageID)
	if err != nil || len(msgs) == 0 {
		return
	}
	sessions, err := s.sessionsWhere(ctx, s.db, `project_id = ? AND agent = 'codex' AND state = 'idle' ORDER BY last_seen DESC`, proj.ID)
	if err != nil {
		return
	}
	for _, sess := range sessions {
		if target := deref(msgs[0].TargetSession, ""); target != "" && target != sess.ID && s.sessionFresh(ctx, s.db, target) {
			continue
		}
		if !s.pushable(sess) {
			continue
		}
		runErr := s.Exec(sess.Cwd, s.logFile("codex-queue"), codex, "queue", "--thread", sess.NativeID, "--message", msgs[0].Text)
		_ = s.write(ctx, func(t *txn) error {
			detail := any(nil)
			if runErr != nil {
				detail = runErr.Error()
			}
			if _, err := t.ExecContext(ctx, `INSERT INTO delivery_attempts (message_id, at, mechanism, session, ok, detail) VALUES (?,?,?,?,?,?)`,
				messageID, ts(s.now()), "codex-queue", sess.ID, runErr == nil, detail); err != nil {
				return err
			}
			if runErr != nil {
				return nil
			}
			if _, err := t.ExecContext(ctx, `UPDATE messages SET status = 'delivered', delivered_at = ?, delivered_via = 'codex-queue', delivered_to = ?
				WHERE id = ? AND status = 'queued'`, ts(s.now()), sess.ID, messageID); err != nil {
				return err
			}
			if err := t.emit(ctx, evt{Type: "message.delivered", Project: proj, Session: sess.ID,
				Summary: fmt.Sprintf("Message sent to %s via codex queue", sess.ID),
				Data:    map[string]any{"message_id": messageID, "via": "codex-queue"}}); err != nil {
				return err
			}
			// The push starts a turn: the session works on the message from now on.
			cur, err := s.sessionByID(ctx, t, sess.ID)
			if err != nil || cur == nil || cur.State != sessIdle {
				return err
			}
			if err := t.turnStarts(ctx, sess.ID, s.now()); err != nil {
				return err
			}
			return s.setSessionState(ctx, t, cur, proj, sessWorking, "")
		})
		if runErr == nil {
			return
		}
	}
}
