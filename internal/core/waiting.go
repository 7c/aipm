package core

import (
	"context"
	"database/sql"
	"regexp"
	"slices"
	"sort"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// What waits on the human, and what they did about it.
//
// An agent sets a module or phase to waiting_decision, often without asking a question: it wants
// the human to look at something, choose a day, give a key. Such an item says what it waits for
// (the open todos for the human that belong to it) and the human answers it where it waits: with a
// note about it, or by ticking off one of those todos, which the agent is told. AIPM never moves
// the item on by itself: it undoes only what it did, and that is the wait a question puts on an item.

// namedTodo finds the codes of todos in what an agent wrote: T5, but not T50 for T5 or PT5.
var namedTodo = regexp.MustCompile(`\bT[0-9]+\b`)

// waitsOnHuman says whether the human may be what an item waits for.
func waitsOnHuman(status string) bool { return status == stWaiting || status == stBlocked }

// livePlans is the SQL condition for a plan someone works on: a wait in a plan that was
// paused, finished or given up keeps nobody waiting.
const livePlans = `pl.status IN ('` + planPlanning + `', '` + planPlanned + `', '` + planActive + `')`

// itemExtras is what the items of a plan carry beside their own columns.
type itemExtras struct {
	open    map[string][]string   // codes of the open questions that block an item
	forYou  map[string][]gen.Todo // the open todos for the human that a waiting item waits on
	replied map[string]time.Time  // when the human last answered a waiting item, since it began waiting
}

// todoLink is a todo for the human as the rule below needs it.
type todoLink struct {
	todo   gen.Todo
	itemID string
	number int
	at     time.Time // when the human finished it with words or closed it
}

// todosForHuman lists the todos for the human of a project: the open ones in the order of their
// codes, and those they finished with words or closed as not needed.
func (s *Service) todosForHuman(ctx context.Context, db q, projectID string) (open, answered []todoLink, err error) {
	todos, err := s.todosWhere(ctx, db, `t.project_id = ? AND t.owner = ?`, projectID, ownerHuman)
	if err != nil {
		return nil, nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT id, item_id FROM todos WHERE project_id = ? AND owner = ? AND item_id IS NOT NULL`, projectID, ownerHuman)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	itemOf := map[string]string{}
	for rows.Next() {
		var id, item string
		if err := rows.Scan(&id, &item); err != nil {
			return nil, nil, err
		}
		itemOf[id] = item
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	for _, td := range todos {
		_, n := codeOf(td.Code)
		link := todoLink{todo: td, itemID: itemOf[td.Id], number: n}
		if td.State == gen.TodoStateOpen {
			open = append(open, link)
			continue
		}
		// The last answer of this kind counts, whatever was written on the todo after it.
		for _, r := range slices.Backward(td.Replies) {
			if r.Human && r.Kind != gen.TodoReplyKindReply {
				link.at = r.CreatedAt
				answered = append(answered, link)
				break
			}
		}
	}
	sort.SliceStable(open, func(i, j int) bool { return open[i].number < open[j].number })
	return open, answered, nil
}

// waitsFor says whether an item waits for a todo: it was added for the item, or the item's summary
// or latest note names its code.
func waitsFor(it *itemRow, link todoLink) bool {
	if link.itemID == it.ID {
		return true
	}
	for _, code := range namedTodo.FindAllString(it.Summary+"\n"+it.Note.String, -1) {
		if code == link.todo.Code {
			return true
		}
	}
	return false
}

// lastReplies says when the human last answered each item: a note about it, or a todo it waited on
// that they ticked off.
func (s *Service) lastReplies(ctx context.Context, db q, projectID string) (map[string]time.Time, error) {
	rows, err := db.QueryContext(ctx, `SELECT item_id, MAX(COALESCE(written_at, created_at)) FROM messages
		WHERE project_id = ? AND kind IN (?, ?) AND item_id IS NOT NULL GROUP BY item_id`, projectID, kindNote, kindTodo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var item, at string
		if err := rows.Scan(&item, &at); err != nil {
			return nil, err
		}
		out[item] = parseTS(at)
	}
	return out, rows.Err()
}

// extrasFor gathers what the items of a plan carry. Plans without anything that waits cost one query.
// Without a plan it leaves out the open questions.
func (s *Service) extrasFor(ctx context.Context, db q, planID, projectID string, items []itemRow) (*itemExtras, error) {
	ex := &itemExtras{open: map[string][]string{}, forYou: map[string][]gen.Todo{}, replied: map[string]time.Time{}}
	if planID != "" {
		var err error
		if ex.open, err = s.openDecisionCodes(ctx, db, planID); err != nil {
			return nil, err
		}
	}
	waiting := []*itemRow{}
	for i := range items {
		if waitsOnHuman(items[i].Status) {
			waiting = append(waiting, &items[i])
		}
	}
	if len(waiting) == 0 {
		return ex, nil
	}
	todos, answered, err := s.todosForHuman(ctx, db, projectID)
	if err != nil {
		return nil, err
	}
	replies, err := s.lastReplies(ctx, db, projectID)
	if err != nil {
		return nil, err
	}
	for _, it := range waiting {
		mine := []gen.Todo{}
		for _, link := range todos {
			if waitsFor(it, link) {
				mine = append(mine, link.todo)
			}
		}
		ex.forYou[it.ID] = mine
		at := replies[it.ID]
		// An answer to a todo is one message, about the first item that waited for it. It answers
		// the others as well.
		for _, link := range answered {
			if waitsFor(it, link) && link.at.After(at) {
				at = link.at
			}
		}
		if !at.IsZero() && !at.Before(it.StatusSince) {
			ex.replied[it.ID] = at
		}
	}
	return ex, nil
}

// handedBack says whether the human did all they could for an item that waits: they replied after
// the agent last wrote to it, and no todo of theirs is left that it waits for.
func handedBack(it *itemRow, ex *itemExtras) bool {
	at, ok := ex.replied[it.ID]
	return ok && !at.Before(it.UpdatedAt) && len(ex.forYou[it.ID]) == 0
}

// waitingStops lists the modules and phases that wait on the human with no question to answer,
// longest waiting first, leaving out what the human handed back to the agent.
func (s *Service) waitingStops(ctx context.Context, projects map[string]*gen.Project) ([]gen.RoundStop, error) {
	out := []gen.RoundStop{}
	rows, err := s.db.QueryContext(ctx, `SELECT `+itemColumns("i.")+`, pl.code, pl.title, pl.project_id,
		EXISTS (SELECT 1 FROM decisions d WHERE d.item_id = i.id AND d.status = 'open')
		FROM items i JOIN plans pl ON pl.id = i.plan_id JOIN projects p ON p.id = pl.project_id
		WHERE i.status = ? AND p.archived = 0 AND `+livePlans+`
		ORDER BY i.status_since, i.id`, stWaiting)
	if err != nil {
		return nil, err
	}
	type found struct {
		item                         itemRow
		planCode, planTitle, project string
		asked                        bool
	}
	var all []found
	for rows.Next() {
		var f found
		var it itemRow
		var since, updated string
		if err := rows.Scan(&it.ID, &it.PlanID, &it.ParentID, &it.Ref, &it.Path, &it.Title, &it.Summary, &it.Status, &it.PrevStatus,
			&it.Note, &it.Depth, &it.Position, &it.StartedAt, &it.FinishedAt, &since, &it.ActiveSeconds, &it.WaitingSeconds, &updated,
			&f.planCode, &f.planTitle, &f.project, &f.asked); err != nil {
			rows.Close()
			return nil, err
		}
		it.StatusSince, it.UpdatedAt = parseTS(since), parseTS(updated)
		f.item = it
		all = append(all, f)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	now := s.now()
	byProject := map[string]*itemExtras{}
	for _, f := range all {
		p := projects[f.project]
		if p == nil {
			continue
		}
		ex := byProject[f.project]
		if ex == nil {
			items := []itemRow{}
			for _, g := range all {
				if g.project == f.project {
					items = append(items, g.item)
				}
			}
			if ex, err = s.extrasFor(ctx, s.db, "", f.project, items); err != nil {
				return nil, err
			}
			byProject[f.project] = ex
		}
		it := f.item
		todos := ex.forYou[it.ID]
		// A question about the item is a stop of its own; what else it waits on is listed too.
		if handedBack(&it, ex) || (f.asked && len(todos) == 0) {
			continue
		}
		detail := it.Note.String
		if detail == "" {
			detail = it.Summary
		}
		path, ref, code, planTitle := it.Path, it.Ref, f.planCode, f.planTitle
		out = append(out, gen.RoundStop{Id: "waiting:" + it.ID, Kind: gen.Waiting, ProjectHandle: p.Handle, ProjectName: p.Name,
			Theme: p.Theme, Title: it.Title, Detail: emptyPtr(detail), WaitingSeconds: secondsSince(now, it.StatusSince),
			Url: "/p/" + p.Handle + "?plan=" + code + "&item=" + path, ItemPath: &path, ItemRef: &ref, PlanCode: &code, PlanTitle: &planTitle, Todos: &todos})
	}
	return out, nil
}

// tellWhatWasTicked tells the agent when the human ticks off a todo that a module or phase waits
// on. The item keeps the status the agent gave it: the agent moves it on.
func (s *Service) tellWhatWasTicked(ctx context.Context, t *txn, proj *projectRow, td gen.Todo) error {
	waiting, err := s.itemsWaitingOn(ctx, t, proj, td)
	if err != nil {
		return err
	}
	for i := range waiting {
		it := &waiting[i]
		if _, err := s.createMessage(ctx, t, proj, kindTodo, "", it.ID, "Ticked off: "+todoLabel(td), renderTicked(proj, it, td), ""); err != nil {
			return err
		}
	}
	return nil
}

// itemsWaitingOn lists the modules and phases of the project's live plans that wait on a todo of
// the human: it was added for them, or their summary or latest note names it.
func (s *Service) itemsWaitingOn(ctx context.Context, t *txn, proj *projectRow, td gen.Todo) ([]itemRow, error) {
	if td.Owner != ownerHuman {
		return nil, nil
	}
	var itemID sql.NullString
	if err := t.QueryRowContext(ctx, `SELECT item_id FROM todos WHERE id = ?`, td.Id).Scan(&itemID); err != nil {
		return nil, err
	}
	rows, err := t.QueryContext(ctx, `SELECT `+itemColumns("i.")+` FROM items i JOIN plans pl ON pl.id = i.plan_id
		WHERE pl.project_id = ? AND i.status IN (?, ?) AND `+livePlans+` ORDER BY i.status_since, i.id`, proj.ID, stWaiting, stBlocked)
	if err != nil {
		return nil, err
	}
	var waiting []itemRow
	link := todoLink{todo: td, itemID: itemID.String}
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		if waitsFor(it, link) {
			waiting = append(waiting, *it)
		}
	}
	rows.Close()
	return waiting, rows.Err()
}
