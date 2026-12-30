package core

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

const (
	maxLaterDays = 365
	// A todo the human replied to waits on an agent. Without an answer in this time the human
	// sees it again.
	answerExpected = 7 * 24 * time.Hour
	// What is due within this time comes before the rest.
	dueSoon = 14 * 24 * time.Hour
)

// putOff leaves an open todo of the human out of their rounds for days, or takes that back with 0.
func (s *Service) putOff(ctx context.Context, t *txn, proj *projectRow, td gen.Todo, days int, who Caller) error {
	switch {
	case !who.Human:
		return Forbidden("only the human puts a todo off")
	case days < 0 || days > maxLaterDays:
		return errBad("a todo can be put off for 0 to %d days", maxLaterDays)
	case td.Owner != ownerHuman:
		return errBad("only a todo for the human can be put off; %s is for %s", td.Code, td.Owner)
	case td.State != gen.TodoStateOpen:
		return errConflict("todo %s is not open, so there is nothing to put off", td.Code)
	}
	var until any
	what := "taken up again"
	if days > 0 {
		at := s.now().Add(time.Duration(days) * 24 * time.Hour)
		until, what = ts(at), "put off until "+at.Format("2006-01-02")
	}
	if _, err := t.ExecContext(ctx, `UPDATE todos SET later_until = ? WHERE id = ?`, until, td.Id); err != nil {
		return err
	}
	td, err := s.todoByID(ctx, t, td.Id)
	if err != nil {
		return err
	}
	return s.emitTodo(ctx, t, proj, "todo.updated", td, who, what)
}

// todosToGoThrough is every open todo of the human, of one project or of all that are not
// archived, but for those they put off (counted) and those that wait on an agent's answer.
func (s *Service) todosToGoThrough(ctx context.Context, projectID string) (todos []gen.Todo, later int, err error) {
	where, args := `t.owner = ? AND p.archived = 0 AND (t.done_at IS NULL OR t.recur_every IS NOT NULL)`, []any{ownerHuman}
	if projectID != "" {
		where, args = where+` AND t.project_id = ?`, append(args, projectID)
	}
	all, err := s.todosWhere(ctx, s.db, where, args...)
	if err != nil {
		return nil, 0, err
	}
	now := s.now()
	for _, td := range all {
		switch {
		case td.State != gen.TodoStateOpen:
		case td.LaterUntil != nil:
			later++
		case waitsOnAnAnswer(td, now):
		default:
			todos = append(todos, td)
		}
	}
	return todos, later, nil
}

func waitsOnAnAnswer(td gen.Todo, now time.Time) bool {
	if len(td.Replies) == 0 {
		return false
	}
	last := td.Replies[len(td.Replies)-1]
	return last.Human && (last.Kind == gen.TodoReplyKindReply || last.Kind == gen.TodoReplyKindRevise) && now.Sub(last.CreatedAt) < answerExpected &&
		(td.DoneAt == nil || last.CreatedAt.After(*td.DoneAt))
}

// GetTodoRounds goes through every open todo of the human, one at a time: first those on which an
// agent answered, then what several projects ask for, then what is due soon, then project by project.
func (s *Service) GetTodoRounds(ctx context.Context, project string) (gen.Rounds, error) {
	out := gen.Rounds{Stops: []gen.RoundStop{}}
	projectID := ""
	if project != "" {
		p, err := s.projectByRef(ctx, s.db, project)
		if err != nil {
			return out, err
		}
		projectID = p.ID
	}
	projects, err := s.ListProjects(ctx, false)
	if err != nil {
		return out, err
	}
	byID := map[string]*gen.Project{}
	for i := range projects {
		byID[projects[i].Id] = &projects[i]
	}
	todos, later, err := s.todosToGoThrough(ctx, projectID)
	if err != nil {
		return out, err
	}
	out.Snoozed, out.Todos = later, len(todos)

	now := s.now()
	const (
		answered = iota
		shared
		due
		rest
	)
	rank := func(group []gen.Todo) int {
		first := group[0]
		if _, ok := agentAnswered(first); ok {
			return answered
		}
		if len(group) > 1 {
			return shared
		}
		if first.DueAt != nil && first.DueAt.Before(now.Add(dueSoon)) {
			return due
		}
		return rest
	}
	sort.SliceStable(todos, func(i, j int) bool { return todos[i].CreatedAt.Before(todos[j].CreatedAt) })
	turn := map[string]int{} // the project with the oldest todo comes first
	for _, td := range todos {
		if _, ok := turn[td.ProjectId]; !ok {
			turn[td.ProjectId] = len(turn)
		}
	}
	groups := groupRequests(todos)
	sort.SliceStable(groups, func(i, j int) bool {
		a, b := groups[i], groups[j]
		ra, rb := rank(a), rank(b)
		switch {
		case ra != rb:
			return ra < rb
		case ra == due:
			return a[0].DueAt.Before(*b[0].DueAt)
		case ra == rest:
			return turn[a[0].ProjectId] < turn[b[0].ProjectId]
		}
		return false
	})
	for _, group := range groups {
		td := group[0]
		p := byID[td.ProjectId]
		if p == nil {
			continue
		}
		stop := gen.RoundStop{Id: "open:" + td.Id, Kind: gen.OpenTodo, ProjectHandle: p.Handle, ProjectName: p.Name, Theme: p.Theme,
			Title: td.Title, WaitingSeconds: secondsSince(now, td.CreatedAt), Url: "/p/" + p.Handle + "/todos", Todos: &group}
		if agent, _, named := strings.Cut(td.CreatedBy, ":"); named {
			stop.Agent = &agent
		}
		out.Stops = append(out.Stops, stop)
	}
	return out, nil
}

// groupRequests puts the same request of several projects together, in the order given. A todo
// that was talked about stands alone: its exchange is about that project.
func groupRequests(todos []gen.Todo) [][]gen.Todo {
	groups := make([][]gen.Todo, 0, len(todos))
	leaders := make([]map[string]bool, 0, len(todos))
next:
	for _, td := range todos {
		words := titleWords(td.Title)
		if len(td.Replies) > 0 {
			words = nil
		}
		for i, group := range groups {
			if !sameRequest(words, leaders[i]) {
				continue
			}
			other := true
			for _, member := range group {
				other = other && member.ProjectId != td.ProjectId
			}
			if other {
				groups[i] = append(group, td)
				continue next
			}
		}
		groups, leaders = append(groups, []gen.Todo{td}), append(leaders, words)
	}
	return groups
}

var (
	wordRe = regexp.MustCompile(`[a-z0-9]+`)
	// Words that say nothing about what a todo is about.
	commonWords = wordSet(`a about add after all an and answer any approve are as ask at be before by can check choose
		confirm decide define desired did do does enable for from give go had has have here how human if in into is it its
		let look make may me my need needs new no not of off ok on one only open optional or our out per please project provide
		put question questions review run say set should so some still tell than that the their them then there this to two up
		us use via want was we were what when where whether which who why will with would yes you your`)
)

func wordSet(list string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(list) {
		out[w] = true
	}
	return out
}

// titleWords is what a title is about: its words without the common ones, singular.
func titleWords(title string) map[string]bool {
	out := map[string]bool{}
	for _, w := range wordRe.FindAllString(strings.ToLower(title), -1) {
		if len(w) < 2 || commonWords[w] {
			continue
		}
		if len(w) > 3 && strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") {
			w = w[:len(w)-1]
		}
		out[w] = true
	}
	return out
}

// sameRequest is whether two titles ask for the same thing: at least three words that say what it
// is about in common, and those a third or more of all. Tried on the open todos of a real board with
// many projects, that found what belongs together and nothing else; looser rules did not.
func sameRequest(a, b map[string]bool) bool {
	common := 0
	for w := range a {
		if b[w] {
			common++
		}
	}
	return common >= 3 && 3*common >= len(a)+len(b)-common
}
