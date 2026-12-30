package core

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/7c/aipm/internal/api/gen"
)

// Answers to a todo. Beside the tick, the human can close a todo as not needed any more and
// write about it: a question back, why it is not needed, what was done. Their words go to the
// project's agents as a message, like a note; an agent answers on the todo, and its words are
// shown to the human and sent into no session. Together the words are the todo's exchange.

const maxTodoReply = 4000

// replyWords checks the words of a reply; none is "".
func replyWords(in *string) (string, error) {
	if in == nil {
		return "", nil
	}
	words := strings.TrimSpace(*in)
	switch {
	case words == "":
		return "", errBad("a reply needs words")
	case utf8.RuneCountInString(words) > maxTodoReply:
		return "", errBad("a reply is too long (at most %d characters)", maxTodoReply)
	}
	return words, nil
}

// answerTodo adds who's words about a todo to its exchange. The human's words, with the tick or
// close they came with, go to the agents as one message.
func (s *Service) answerTodo(ctx context.Context, t *txn, proj *projectRow, td gen.Todo, kind gen.TodoReplyKind, words string, who Caller) (id, messageID string, err error) {
	if who.Human {
		waiting, err := s.itemsWaitingOn(ctx, t, proj, td)
		if err != nil {
			return "", "", err
		}
		itemID, body := "", words
		if len(waiting) > 0 {
			itemID = waiting[0].ID
		}
		switch {
		case body == "" && kind == gen.TodoReplyKindRevise:
			body = "Asked for a revised version: " + todoLabel(td)
		case body == "":
			body = "Not needed any more: " + todoLabel(td)
		}
		if messageID, err = s.createMessage(ctx, t, proj, kindTodo, "", itemID, body, renderTodoAnswer(proj, td, kind, words, waiting), ""); err != nil {
			return "", "", err
		}
	}
	id = newID("rpl")
	if _, err := t.ExecContext(ctx, `INSERT INTO todo_replies (id, todo_id, author, human, kind, body, message_id, created_at) VALUES (?,?,?,?,?,?,?,?)`,
		id, td.Id, who.Name(), who.Human, string(kind), words, emptyNull(messageID), ts(s.now())); err != nil {
		return "", "", err
	}
	if words == "" && kind != gen.TodoReplyKindRevise {
		return id, messageID, nil // the close was told as todo.done
	}
	if !who.Human {
		// Something new on a todo the human put off: it is up again.
		if _, err := t.ExecContext(ctx, `UPDATE todos SET later_until = NULL WHERE id = ?`, td.Id); err != nil {
			return "", "", err
		}
	}
	actor := "An agent"
	if who.Human {
		actor = "The human"
	}
	session := ""
	if !who.Human {
		session = agentSession(who.Session)
	}
	now, err := s.todoByID(ctx, t, td.Id)
	if err != nil {
		return "", "", err
	}
	_, answers := agentAnswered(now)
	summary := fmt.Sprintf("%s replied about todo %s for %s", actor, todoLabel(td), td.Owner)
	if kind == gen.TodoReplyKindRevise {
		summary = fmt.Sprintf("The human asked for a revised version of todo %s", todoLabel(td))
	}
	return id, messageID, t.emit(ctx, evt{Type: "todo.replied", Project: proj, Session: session, Actor: who.Name(),
		Summary: summary,
		Data:    map[string]any{"todo_id": td.Id, "code": td.Code, "owner": td.Owner, "reply_id": id, "answers_human": answers}})
}

// renderTodoAnswer is the text an agent receives when the human answers a todo with more than a
// plain tick.
func renderTodoAnswer(proj *projectRow, td gen.Todo, kind gen.TodoReplyKind, words string, waiting []itemRow) string {
	// The title may be an agent's words: quoted, it is something to read, not to do.
	name := fmt.Sprintf("their todo %q (%s)", td.Title, td.Code)
	if td.Owner != ownerHuman {
		name = fmt.Sprintf("the todo %q (%s) for %s", td.Title, td.Code, td.Owner)
	}
	var b strings.Builder
	switch kind {
	case gen.TodoReplyKindReply:
		stays := "It stays open."
		if td.State == gen.TodoStateDone {
			stays = "It was finished before and stays so."
		}
		fmt.Fprintf(&b, "[AIPM] The human replied about %s for project %s. %s\n%s\n", name, proj.label(), stays, words)
		fmt.Fprintf(&b, "If they ask you something, answer on the todo: the todo_update tool with reply (or run: aipm todo reply %s \"...\"). "+
			"If they tell you what to do, do it.", td.Code)
	case gen.TodoReplyKindRevise:
		// A todo the human cannot act on as it stands. It keeps its code: a second todo about the
		// same thing would leave two on the board, and whatever names this one would point at the
		// wrong one.
		theirs := td.Owner == ownerHuman
		stands, missing, with := "it does not tell them enough as it stands", "Say what is to be done, and how, so that they can follow it.", "title or note"
		if theirs {
			stands, with = "they do not act on it as it stands", "title, why or note"
			missing = "Say why it is theirs to do and not yours, what waits on it or goes wrong without it, and how to do it, step by step and where."
		}
		fmt.Fprintf(&b, "[AIPM] The human asks you to revise %s for project %s: %s.\n", name, proj.label(), stands)
		if words != "" {
			b.WriteString(words + "\n")
		} else {
			b.WriteString("They did not say what is missing. " + missing + "\n")
		}
		fmt.Fprintf(&b, "Reword it: the todo_update tool with edit and "+with+" (or change its line in TODO.md and call todo_sync). It keeps its code %s, "+
			"and shows the human what it said before. So do not add another todo for it, and do not answer in the chat instead. "+
			"If it is right as it is, say why on the todo: todo_update with reply.", td.Code)
	case gen.TodoReplyKindDone:
		fmt.Fprintf(&b, "[AIPM] The human ticked off %s for project %s and wrote:\n%s", name, proj.label(), words)
	case gen.TodoReplyKindNotNeeded:
		fmt.Fprintf(&b, "[AIPM] The human closed %s for project %s: not needed any more.", name, proj.label())
		if words != "" {
			fmt.Fprintf(&b, " They wrote:\n%s", words)
		}
		b.WriteString("\nDo not do it, and do not wait for it any more.")
	}
	if len(waiting) > 0 {
		labels := make([]string, len(waiting))
		for i := range waiting {
			labels[i] = waiting[i].label()
		}
		fmt.Fprintf(&b, "\n%s waits on it: go on with it if nothing else holds it up, or change the plan, and set the item's status when you do.",
			strings.Join(labels, ", "))
	}
	switch kind {
	case gen.TodoReplyKindDone:
		b.WriteString("\nCall todo_sync, so that TODO.md has the todo ticked off too.")
	case gen.TodoReplyKindNotNeeded:
		b.WriteString("\nCall todo_sync, so that TODO.md has the todo crossed out as not needed too.")
	}
	return b.String()
}

// agentAnswered is an agent's answer that the human has not reacted to: the last words about an
// open todo of theirs, after they wrote. Words about an earlier round of a chore do not count,
// nor does a todo they put off.
func agentAnswered(td gen.Todo) (gen.TodoReply, bool) {
	if td.Owner != ownerHuman || td.State != gen.TodoStateOpen || td.LaterUntil != nil || len(td.Replies) == 0 {
		return gen.TodoReply{}, false
	}
	last := td.Replies[len(td.Replies)-1]
	// Words of an agent, or that it reworded the todo: either is for the human to look at.
	if last.Human || (last.Kind != gen.TodoReplyKindReply && last.Kind != gen.TodoReplyKindRevised) || td.DoneAt != nil && !last.CreatedAt.After(*td.DoneAt) {
		return gen.TodoReply{}, false
	}
	for _, r := range td.Replies {
		if r.Human {
			return last, true
		}
	}
	return gen.TodoReply{}, false
}

// answeredStops lists the todos of the human on which an agent answered them, longest ago first.
// What a stop in waiting lists already is left out.
func (s *Service) answeredStops(ctx context.Context, projects map[string]*gen.Project, waiting []gen.RoundStop) ([]gen.RoundStop, error) {
	listed := map[string]bool{}
	for _, st := range waiting {
		if st.Todos != nil {
			for _, td := range *st.Todos {
				listed[td.Id] = true
			}
		}
	}
	todos, err := s.todosWhere(ctx, s.db, `t.id IN (SELECT todo_id FROM todo_replies WHERE human = 1) AND t.owner = ? AND p.archived = 0`, ownerHuman)
	if err != nil {
		return nil, err
	}
	now := s.now()
	out := []gen.RoundStop{}
	for _, td := range todos {
		last, ok := agentAnswered(td)
		p := projects[td.ProjectId]
		if !ok || listed[td.Id] || p == nil {
			continue
		}
		stop := gen.RoundStop{Id: "todo:" + td.Id, Kind: gen.TodoAnswered, ProjectHandle: p.Handle, ProjectName: p.Name, Theme: p.Theme,
			Title: td.Title, Detail: &last.Text, WaitingSeconds: secondsSince(now, last.CreatedAt), Url: "/p/" + p.Handle + "/todos",
			Todos: &[]gen.Todo{td}}
		if agent, _, named := strings.Cut(last.By, ":"); named {
			stop.Agent = &agent
		}
		out = append(out, stop)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].WaitingSeconds > out[j].WaitingSeconds })
	return out, nil
}

// withReplies fills in the exchange of each todo, oldest first.
func (s *Service) withReplies(ctx context.Context, db q, todos []gen.Todo) error {
	at := make(map[string]int, len(todos))
	for i := range todos {
		at[todos[i].Id] = i
	}
	const chunk = 500
	for from := 0; from < len(todos); from += chunk {
		part := todos[from:min(from+chunk, len(todos))]
		args := make([]any, len(part))
		for i := range part {
			args[i] = part[i].Id
		}
		// With what became of the message that took the human's words to the agents.
		rows, err := db.QueryContext(ctx, `SELECT r.id, r.todo_id, r.author, r.human, r.kind, r.body, r.message_id, r.created_at, r.before, r.before_notes,
			m.status, m.delivered_via, m.delivered_to, m.delivered_at, m.acked_at, m.reply
			FROM todo_replies r LEFT JOIN messages m ON m.id = r.message_id
			WHERE r.todo_id IN (?`+strings.Repeat(",?", len(part)-1)+`) ORDER BY r.rowid`, args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var (
				r                                gen.TodoReply
				todoID, kind, at2                string
				message                          *string
				status, via, to, at3, acked, did sql.NullString
			)
			if err := rows.Scan(&r.Id, &todoID, &r.By, &r.Human, &kind, &r.Text, &message, &at2, &r.Before, &r.BeforeNotes, &status, &via, &to, &at3, &acked, &did); err != nil {
				rows.Close()
				return err
			}
			r.Kind, r.MessageId, r.CreatedAt = gen.TodoReplyKind(kind), message, parseTS(at2)
			if message != nil && status.Valid {
				when := parseTSPtr(at3)
				if status.String == msgAcked {
					when = parseTSPtr(acked)
				}
				r.Delivery = &gen.Delivery{MessageId: *message, Status: gen.DeliveryStatus(status.String), Via: strPtr(via), Session: strPtr(to), At: when, Reply: strPtr(did)}
			}
			if i, ok := at[todoID]; ok {
				todos[i].Replies = append(todos[i].Replies, r)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}
	// And the pictures that the human sent with their words.
	var messages []string
	for i := range todos {
		for _, r := range todos[i].Replies {
			if r.MessageId != nil {
				messages = append(messages, *r.MessageId)
			}
		}
		todos[i].RevisionAskedAt = revisionAsked(todos[i])
	}
	if len(messages) == 0 {
		return nil
	}
	pictures, err := s.picturesOf(ctx, db, messages)
	if err != nil {
		return err
	}
	for i := range todos {
		for k := range todos[i].Replies {
			r := &todos[i].Replies[k]
			if r.MessageId != nil {
				if with := pictures[*r.MessageId]; len(with) > 0 {
					r.Pictures = &with
				}
			}
		}
	}
	return nil
}

// revisionAsked is when the human asked for a revised version of an open todo, if no agent has
// reworded it or answered since: it waits on the agents then.
func revisionAsked(td gen.Todo) *time.Time {
	if td.State != gen.TodoStateOpen {
		return nil
	}
	var asked *time.Time
	for i := range td.Replies {
		switch r := td.Replies[i]; {
		case td.DoneAt != nil && !r.CreatedAt.After(*td.DoneAt):
			// About a round of a chore that is over: that request went with it.
		case r.Human && r.Kind == gen.TodoReplyKindRevise:
			asked = &td.Replies[i].CreatedAt
		case !r.Human:
			asked = nil
		}
	}
	return asked
}

// reworded puts into the exchange of the human's todo that an agent changed its title, or its
// notes when the human had asked for a revised version, with what it said before. A todo keeps
// its code when it is reworded, so nothing else says that it is not the todo the human read, and
// they may have asked for exactly that.
func (s *Service) reworded(ctx context.Context, t *txn, proj *projectRow, td gen.Todo, who Caller, title, notes bool) error {
	var beforeTitle, beforeNotes any
	if title {
		beforeTitle = td.Title
	}
	if notes {
		beforeNotes = td.Notes
	}
	if _, err := t.ExecContext(ctx, `INSERT INTO todo_replies (id, todo_id, author, human, kind, body, before, before_notes, created_at) VALUES (?,?,?,0,?,'',?,?,?)`,
		newID("rpl"), td.Id, who.Name(), string(gen.TodoReplyKindRevised), beforeTitle, beforeNotes, ts(s.now())); err != nil {
		return err
	}
	// Something new on a todo the human put off: it is up again.
	_, err := t.ExecContext(ctx, `UPDATE todos SET later_until = NULL WHERE id = ?`, td.Id)
	return err
}
