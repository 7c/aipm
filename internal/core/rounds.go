package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// Rounds: the two things a human does when coming back to several projects.
//
// Catch-up says what changed in each project since they last said "I'm caught up". The
// marker is an event number kept on the server, so every browser agrees. Rounds is the
// ordered list of everything that needs them now.

const (
	settingCaughtUpSeq = "caughtup_seq"
	settingCaughtUpAt  = "caughtup_at"
)

// newsTypes are the events that count as "something happened" in a catch-up. Session
// chatter and message plumbing are left out, and so is whatever the human did themselves.
var newsTypes = map[string]bool{
	"project.created": true, "project.moved": true, "project.renamed": true, "plan.created": true, "plan.updated": true, "plan.document": true, "items.synced": true,
	"item.status": true, "item.updated": true, "decision.asked": true, "decision.withdrawn": true,
	"todo.created": true, "todo.done": true, "todo.replied": true,
}

// isNews says whether an event counts as something that happened. An answer the human's standing
// answer gave is news: the human did not give it. So is one that an agent recorded.
func isNews(typ, actor string, auto bool) bool {
	return newsTypes[typ] || auto || typ == "decision.answered" && actor != ownerHuman
}

func (s *Service) caughtUp(ctx context.Context, db q) (int64, *time.Time, error) {
	seqText, err := s.setting(ctx, db, settingCaughtUpSeq, "0")
	if err != nil {
		return 0, nil, err
	}
	at, err := s.setting(ctx, db, settingCaughtUpAt, "")
	if err != nil {
		return 0, nil, err
	}
	seq, _ := strconv.ParseInt(seqText, 10, 64)
	if at == "" {
		return seq, nil, nil
	}
	t := parseTS(at)
	return seq, &t, nil
}

// seenMark is up to which event the human has seen things, and when they said so.
type seenMark struct {
	seq int64
	at  *time.Time
}

// projectsSeen are the projects the human caught up with alone, by id.
func (s *Service) projectsSeen(ctx context.Context, db q) (map[string]seenMark, error) {
	rows, err := db.QueryContext(ctx, `SELECT project_id, seq, at FROM project_seen`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]seenMark{}
	for rows.Next() {
		var id, at string
		var m seenMark
		if err := rows.Scan(&id, &m.seq, &at); err != nil {
			return nil, err
		}
		t := parseTS(at)
		m.at = &t
		out[id] = m
	}
	return out, rows.Err()
}

type span struct{ from, to time.Time }

// covered is the total time covered by the spans, counting overlaps once.
func covered(spans []span) int64 {
	sort.Slice(spans, func(i, j int) bool { return spans[i].from.Before(spans[j].from) })
	var total time.Duration
	var end time.Time
	for _, sp := range spans {
		if !sp.to.After(sp.from) {
			continue
		}
		if sp.from.After(end) {
			total += sp.to.Sub(sp.from)
			end = sp.to
		} else if sp.to.After(end) {
			total += sp.to.Sub(end)
			end = sp.to
		}
	}
	return int64(total.Round(time.Second).Seconds())
}

type statusChange struct {
	at       time.Time
	from, to string
}

// projectNews is what the event log says about one project since the marker.
type projectNews struct {
	events  int
	asked   []string // decisions asked, by id
	first   time.Time
	changes map[string][]statusChange // item id -> its status changes, in order
	done    []string                  // item ids that were finished, in order
	auto    []string                  // decisions the standing answer answered, by id
}

// GetCatchup says what changed in every project since the human last said they were caught up.
func (s *Service) GetCatchup(ctx context.Context) (gen.Catchup, error) {
	out := gen.Catchup{Projects: []gen.CatchupProject{}}
	sinceSeq, since, err := s.caughtUp(ctx, s.db)
	if err != nil {
		return out, err
	}
	out.SinceSeq, out.Since = sinceSeq, since
	seen, err := s.projectsSeen(ctx, s.db)
	if err != nil {
		return out, err
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), 0) FROM events`).Scan(&out.Seq); err != nil {
		return out, err
	}
	projects, err := s.ListProjects(ctx, false)
	if err != nil {
		return out, err
	}

	news := map[string]*projectNews{}
	rows, err := s.db.QueryContext(ctx, `SELECT e.project_id, e.type, e.actor, e.ts, COALESCE(e.item_id, ''), COALESCE(e.decision_id, ''), e.data
		FROM events e LEFT JOIN project_seen ps ON ps.project_id = e.project_id
		WHERE e.seq > ? AND e.project_id IS NOT NULL AND e.seq > COALESCE(ps.seq, 0) ORDER BY e.seq`, sinceSeq)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var projectID, typ, actor, at, itemID, decisionID, data string
		if err := rows.Scan(&projectID, &typ, &actor, &at, &itemID, &decisionID, &data); err != nil {
			rows.Close()
			return out, err
		}
		auto := typ == "decision.answered" && answeredByRule(data)
		if !isNews(typ, actor, auto) {
			continue
		}
		n := news[projectID]
		if n == nil {
			n = &projectNews{first: parseTS(at), changes: map[string][]statusChange{}}
			news[projectID] = n
		}
		if typ == "item.status" {
			// What the human set in motion (an answer releasing the work it blocked) is not
			// news, but time worked and waited still follow it.
			var d struct{ From, Status string }
			_ = json.Unmarshal([]byte(data), &d)
			n.changes[itemID] = append(n.changes[itemID], statusChange{at: parseTS(at), from: d.From, to: d.Status})
			if d.Status == stDone && actor != ownerHuman {
				n.done = append(n.done, itemID)
			}
		}
		if actor == ownerHuman {
			continue
		}
		n.events++
		if typ == "decision.asked" {
			n.asked = append(n.asked, decisionID)
		}
		if auto {
			n.auto = append(n.auto, decisionID)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}

	now := s.now()
	for _, p := range projects {
		n := news[p.Id]
		if n == nil || n.events == 0 {
			out.Quiet++
			continue
		}
		cp := gen.CatchupProject{Handle: p.Handle, Name: p.Name, Theme: p.Theme, Attention: p.Attention, Now: p.Now,
			Events: n.events, ModulesDone: []gen.CatchupItem{}, QuestionsAsked: len(n.asked), AutoAnswered: []gen.CatchupAnswer{}}
		for _, id := range n.auto {
			d, err := s.decisionByRef(ctx, s.db, id)
			if err != nil {
				return out, err
			}
			cp.AutoAnswered = append(cp.AutoAnswered, gen.CatchupAnswer{Code: d.Code, Question: d.Question, Answer: optionLabel(d)})
		}
		if cp.QuestionsOpen, err = s.countOpen(ctx, n.asked); err != nil {
			return out, err
		}
		items, err := s.catchupItems(ctx, p.Id)
		if err != nil {
			return out, err
		}
		reported := map[string]bool{}
		for _, id := range n.done {
			it, ok := items[id]
			// A module that was finished and then reopened is not reported as done, and one
			// finished twice is reported once.
			if !ok || it.status != stDone || reported[id] {
				continue
			}
			reported[id] = true
			if it.depth == 1 {
				cp.ModulesDone = append(cp.ModulesDone, gen.CatchupItem{Path: it.path, Title: it.title})
			} else {
				cp.PhasesDone++
			}
		}
		// Time worked and time waited: for every piece of work without parts of its own,
		// follow its status through the window; overlapping work counts once.
		start := n.first
		if since != nil {
			start = *since
		}
		if m := seen[p.Id]; m.at != nil && m.at.After(start) {
			start = *m.at
		}
		var worked, waited []span
		for id, it := range items {
			if !it.leaf {
				continue
			}
			// Work created after the window opened, even created in progress, counts from then.
			cur, from := it.status, start
			if it.created.After(from) {
				from = it.created
			}
			changes := n.changes[id]
			if len(changes) > 0 {
				cur = changes[0].from
			}
			add := func(to time.Time) {
				switch cur {
				case stInProgress:
					worked = append(worked, span{from, to})
				case stWaiting, stBlocked:
					waited = append(waited, span{from, to})
				}
			}
			for _, ch := range changes {
				add(ch.at)
				cur, from = ch.to, ch.at
			}
			add(now)
		}
		cp.WorkedSeconds, cp.WaitedSeconds = covered(worked), covered(waited)
		out.Projects = append(out.Projects, cp)
	}
	return out, nil
}

// countOpen says how many of the decisions are still open.
func (s *Service) countOpen(ctx context.Context, decisionIDs []string) (int, error) {
	if len(decisionIDs) == 0 {
		return 0, nil
	}
	args := make([]any, len(decisionIDs))
	for i, id := range decisionIDs {
		args[i] = id
	}
	var open int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM decisions WHERE status = 'open' AND id IN (?`+
		strings.Repeat(",?", len(args)-1)+`)`, args...).Scan(&open)
	return open, err
}

type catchupItem struct {
	path, title, status string
	depth               int
	leaf                bool
	created             time.Time
}

func (s *Service) catchupItems(ctx context.Context, projectID string) (map[string]catchupItem, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT i.id, COALESCE(i.parent_id, ''), i.path, i.title, i.status, i.depth, i.created_at
		FROM items i JOIN plans pl ON pl.id = i.plan_id WHERE pl.project_id = ?`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]catchupItem{}
	hasParts := map[string]bool{}
	for rows.Next() {
		var id, parent, created string
		var it catchupItem
		if err := rows.Scan(&id, &parent, &it.path, &it.title, &it.status, &it.depth, &created); err != nil {
			return nil, err
		}
		it.created = parseTS(created)
		out[id], hasParts[parent] = it, true
	}
	// Asked of the database for each item, this took most of the time of the catch-up.
	for id, it := range out {
		it.leaf = !hasParts[id]
		out[id] = it
	}
	return out, rows.Err()
}

// MarkCaughtUp moves the marker: to the event the human was looking at (seq), or to now.
// It never moves back and never past the last event.
func (s *Service) MarkCaughtUp(ctx context.Context, seq *int64) (gen.Catchup, error) {
	if err := s.write(ctx, func(t *txn) error { return s.markCaughtUp(ctx, t, seq) }); err != nil {
		return gen.Catchup{}, err
	}
	return s.GetCatchup(ctx)
}

// MarkProjectCaughtUp does the same for one project; the others keep their news.
func (s *Service) MarkProjectCaughtUp(ctx context.Context, project string, seq *int64) (gen.Catchup, error) {
	err := s.write(ctx, func(t *txn) error {
		p, err := s.projectByRef(ctx, t, project)
		if err != nil {
			return err
		}
		target, err := t.markSeen(ctx, evt{Type: "catchup.marked", Project: p, Actor: ownerHuman, Summary: "The human is caught up with " + p.Name}, seq)
		if err != nil {
			return err
		}
		_, err = t.ExecContext(ctx, `INSERT INTO project_seen (project_id, seq, at) VALUES (?, ?, ?)
			ON CONFLICT(project_id) DO UPDATE SET seq = MAX(seq, excluded.seq), at = excluded.at`, p.ID, target, ts(s.now()))
		return err
	})
	if err != nil {
		return gen.Catchup{}, err
	}
	return s.GetCatchup(ctx)
}

// markSeen writes down that the human has seen things and returns up to which event: the one they
// were looking at, or everything so far.
func (t *txn) markSeen(ctx context.Context, e evt, seq *int64) (int64, error) {
	if err := t.emit(ctx, e); err != nil {
		return 0, err
	}
	latest := t.events[len(t.events)-1].Seq
	if seq != nil && *seq < latest {
		return *seq, nil
	}
	return latest, nil
}

func (s *Service) markCaughtUp(ctx context.Context, t *txn, seq *int64) error {
	current, _, err := s.caughtUp(ctx, t)
	if err != nil {
		return err
	}
	target, err := t.markSeen(ctx, evt{Type: "catchup.marked", Actor: ownerHuman, Summary: "The human is caught up"}, seq)
	if err != nil {
		return err
	}
	target = max(target, current)
	for key, value := range map[string]string{settingCaughtUpSeq: strconv.FormatInt(target, 10), settingCaughtUpAt: ts(s.now())} {
		if _, err := t.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value); err != nil {
			return err
		}
	}
	return nil
}

// MaxSnoozeMinutes is the longest a question can be left out of rounds: a week.
const MaxSnoozeMinutes = 7 * 24 * 60

// SnoozeDecision leaves an open decision out of rounds for a while. Zero minutes ends a snooze.
func (s *Service) SnoozeDecision(ctx context.Context, ref string, minutes int) (gen.Decision, error) {
	if minutes < 0 || minutes > MaxSnoozeMinutes {
		return gen.Decision{}, errBad("snooze for 0 to %d minutes", MaxSnoozeMinutes)
	}
	var id string
	err := s.write(ctx, func(t *txn) error {
		d, err := s.decisionByRef(ctx, t, ref)
		if err != nil {
			return err
		}
		if d.Status != gen.Open {
			return errConflict("decision %s is %s; only an open decision can be snoozed", d.Code, d.Status)
		}
		id = d.Id
		proj, err := s.projectByRef(ctx, t, d.ProjectId)
		if err != nil {
			return err
		}
		var until any
		summary := fmt.Sprintf("Snooze ended for decision %s: %s", d.Code, d.Question)
		if minutes > 0 {
			until = ts(s.now().Add(time.Duration(minutes) * time.Minute))
			summary = fmt.Sprintf("Decision %s snoozed for %s: %s", d.Code, humanMinutes(minutes), d.Question)
		}
		if _, err := t.ExecContext(ctx, `UPDATE decisions SET snoozed_until = ? WHERE id = ?`, until, d.Id); err != nil {
			return err
		}
		return t.emit(ctx, evt{Type: "decision.snoozed", Project: proj, Decision: d.Id, Actor: "human", Summary: summary,
			Data: map[string]any{"code": d.Code, "minutes": minutes}})
	})
	if err != nil {
		return gen.Decision{}, err
	}
	return s.decisionByRef(ctx, s.db, id)
}

func humanMinutes(m int) string {
	switch {
	case m%60 == 0 && m >= 60:
		if m == 60 {
			return "1 hour"
		}
		return fmt.Sprintf("%d hours", m/60)
	case m == 1:
		return "1 minute"
	}
	return fmt.Sprintf("%d minutes", m)
}

func agentName(kind string) string {
	switch kind {
	case "claude":
		return "Claude"
	case "codex":
		return "Codex"
	case "":
		return "The agent"
	}
	return strings.ToUpper(kind[:1]) + kind[1:]
}

func secondsSince(now, then time.Time) int64 {
	if d := now.Sub(then); d > 0 {
		return int64(d.Seconds())
	}
	return 0
}

// GetRounds lists everything that needs the human, in the order to go through it:
// questions that block an agent (oldest first), questions that do not, work that waits
// without a question, todos on which an agent answered, agents waiting in a terminal,
// agents that stopped with an unfinished plan, and work marked for review.
func (s *Service) GetRounds(ctx context.Context) (gen.Rounds, error) {
	out := gen.Rounds{Stops: []gen.RoundStop{}}
	projects, err := s.ListProjects(ctx, false)
	if err != nil {
		return out, err
	}
	byID := map[string]*gen.Project{}
	for i := range projects {
		byID[projects[i].Id] = &projects[i]
	}
	now := s.now()

	decisions, err := s.decisionsWhere(ctx, s.db, `d.status = 'open' AND p.archived = 0 ORDER BY d.created_at, d.id`)
	if err != nil {
		return out, err
	}
	for _, blocking := range []bool{true, false} {
		for i := range decisions {
			d := decisions[i]
			p := byID[d.ProjectId]
			if d.Blocking != blocking || p == nil {
				continue
			}
			if d.SnoozedUntil != nil && d.SnoozedUntil.After(now) {
				out.Snoozed++
				continue
			}
			if waitsForRevision(d) {
				continue // the agent has it, and the human nothing to answer until it is back
			}
			stop := gen.RoundStop{Id: "decision:" + d.Id, Kind: gen.Question, ProjectHandle: p.Handle, ProjectName: p.Name, Theme: p.Theme,
				Title: d.Question, WaitingSeconds: secondsSince(now, d.CreatedAt), Url: "/p/" + p.Handle + "/decisions?d=" + d.Code,
				Decision: &d, ItemPath: d.ItemPath}
			if d.AskedBy != nil {
				if kind, _, ok := strings.Cut(*d.AskedBy, ":"); ok {
					stop.Agent = &kind
				}
			}
			out.Stops = append(out.Stops, stop)
		}
	}

	waiting, err := s.waitingStops(ctx, byID)
	if err != nil {
		return out, err
	}
	out.Stops = append(out.Stops, waiting...)
	waits := map[string]bool{}
	for _, st := range waiting {
		waits[st.ProjectHandle] = true
	}
	answered, err := s.answeredStops(ctx, byID, waiting)
	if err != nil {
		return out, err
	}
	out.Stops = append(out.Stops, answered...)

	todos, _, err := s.todosToGoThrough(ctx, "")
	if err != nil {
		return out, err
	}
	out.Todos = len(todos)

	var terminal, idle []gen.RoundStop
	for i := range projects {
		p := &projects[i]
		busy := false
		var resting *gen.Session
		for j := range p.Sessions {
			sess := p.Sessions[j]
			switch sess.State {
			case gen.SessionAttention:
				busy = true
				agent := string(sess.Agent)
				terminal = append(terminal, gen.RoundStop{Id: "session:" + sess.Id, Kind: gen.Terminal, ProjectHandle: p.Handle,
					ProjectName: p.Name, Theme: p.Theme, Title: agentName(agent) + " is waiting for you in the terminal",
					Detail: sess.AttentionReason, WaitingSeconds: secondsSince(now, sess.StateSince), Url: "/p/" + p.Handle + "/sessions",
					Session: &sess, Agent: &agent})
			case gen.SessionWorking:
				busy = true
			case gen.SessionIdle:
				if resting == nil || sess.LastSeen.After(resting.LastSeen) {
					resting = &sess
				}
			}
		}
		plan := p.ActivePlan
		unfinished := plan != nil && plan.Progress.Total > 0 && plan.Progress.Done < plan.Progress.Total &&
			(plan.Status == gen.Active || plan.Status == gen.Planned)
		// An agent that waits on the human stopped for that; the stop that says so is enough.
		if busy || resting == nil || !unfinished || p.OpenDecisions > 0 || waits[p.Handle] {
			continue
		}
		agent := string(resting.Agent)
		detail := fmt.Sprintf("%d of %d modules of %s are done.", plan.Progress.Done, plan.Progress.Total, plan.Title)
		if p.Now != nil {
			detail += " In progress: " + *p.Now
		}
		idle = append(idle, gen.RoundStop{Id: "idle:" + resting.Id, Kind: gen.Idle, ProjectHandle: p.Handle, ProjectName: p.Name,
			Theme: p.Theme, Title: agentName(agent) + " stopped with the plan unfinished", Detail: &detail,
			WaitingSeconds: secondsSince(now, resting.StateSince), Url: "/p/" + p.Handle, Session: resting, Agent: &agent})
	}
	longestFirst := func(stops []gen.RoundStop) {
		sort.SliceStable(stops, func(i, j int) bool { return stops[i].WaitingSeconds > stops[j].WaitingSeconds })
	}
	longestFirst(terminal)
	longestFirst(idle)
	out.Stops = append(append(out.Stops, terminal...), idle...)

	rows, err := s.db.QueryContext(ctx, `SELECT i.id, i.path, i.ref, i.title, i.status_since, i.note, pl.project_id, pl.code
		FROM items i JOIN plans pl ON pl.id = i.plan_id JOIN projects p ON p.id = pl.project_id
		WHERE i.status = 'review' AND p.archived = 0 AND pl.archived_at IS NULL ORDER BY i.status_since, i.id`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, path, ref, title, since, projectID, planCode string
		var note sql.NullString
		if err := rows.Scan(&id, &path, &ref, &title, &since, &note, &projectID, &planCode); err != nil {
			return out, err
		}
		p, at := byID[projectID], parseTS(since)
		if p == nil {
			continue
		}
		out.Stops = append(out.Stops, gen.RoundStop{Id: "item:" + id, Since: &at, Kind: gen.Review, ProjectHandle: p.Handle, ProjectName: p.Name,
			Theme: p.Theme, Title: title, Detail: strPtr(note), WaitingSeconds: secondsSince(now, at),
			Url: "/p/" + p.Handle + "?plan=" + planCode + "&item=" + path, ItemId: &id, ItemPath: &path, ItemRef: &ref, PlanCode: &planCode})
	}
	return out, rows.Err()
}
