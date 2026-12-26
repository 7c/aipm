package core

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// Send-off: one pass before the human leaves. For every project it says what will
// stop the agent as of now, and it lines one instruction of theirs up in the projects they
// tick. Those become ordinary Up next entries, with the same holds, hand-over and records as
// one lined up by hand. Nothing new is stored, nothing is scheduled and nothing is woken.

const (
	// maxSaidBefore is how many earlier instructions are offered again.
	maxSaidBefore = 6
	// maxSaidBeforeLen leaves out long notes: they are about one thing, not worth repeating.
	maxSaidBeforeLen = 500
	// maxSendoffProjects is how many projects one send-off can reach.
	maxSendoffProjects = 100
)

// saidBeforeScan is how many of the latest instructions are looked at, everywhere and, when a
// project is asked about, in that project too. A variable so tests can make it small.
var saidBeforeScan = 1000

// outlookOrder is the order rows are shown in: what stops an agent first.
var outlookOrder = map[gen.SendoffOutlook]int{
	gen.OutlookStuck: 0, gen.OutlookTerminal: 1, gen.OutlookPaused: 2, gen.OutlookNobody: 3,
	gen.OutlookStops: 4, gen.OutlookIdle: 5, gen.OutlookKeeps: 6, gen.OutlookFinished: 7,
}

// GetSendoff says for every project what happens to its agent as of now, and offers the
// human's own earlier instructions.
func (s *Service) GetSendoff(ctx context.Context) (gen.Sendoff, error) {
	out := gen.Sendoff{AsOf: s.now(), Projects: []gen.SendoffProject{}}
	projects, err := s.allProjects(ctx, s.db, false)
	if err != nil {
		return out, err
	}
	for _, p := range projects {
		row, err := s.sendoffRow(ctx, s.db, p)
		if err != nil {
			return out, err
		}
		out.Projects = append(out.Projects, row)
	}
	sort.SliceStable(out.Projects, func(i, j int) bool {
		a, b := out.Projects[i], out.Projects[j]
		if outlookOrder[a.Outlook] != outlookOrder[b.Outlook] {
			return outlookOrder[a.Outlook] < outlookOrder[b.Outlook]
		}
		return a.Since != nil && (b.Since == nil || a.Since.Before(*b.Since)) // longest first
	})
	out.SaidBefore, err = s.saidBefore(ctx, s.db, "")
	return out, err
}

// agentFacts is what decides a project's outlook.
type agentFacts struct {
	blocking                 []gen.Decision // open questions that block the agent, oldest first
	attention, working, idle *sessionRow    // a session in each state, the latest seen
	wakeable                 bool           // an idle session a message reaches now
	paused, unfinished       bool
}

func (s *Service) agentFacts(ctx context.Context, db q, p *projectRow, proj gen.Project) (agentFacts, error) {
	var f agentFacts
	var err error
	if f.blocking, err = s.decisionsWhere(ctx, db, `d.project_id = ? AND d.status = 'open' AND d.blocking = 1
		ORDER BY d.created_at, d.id`, p.ID); err != nil {
		return f, err
	}
	if f.paused, err = s.queuePaused(ctx, db, p.ID); err != nil {
		return f, err
	}
	sessions, err := s.sessionsWhere(ctx, db, `project_id = ? AND state != 'ended' ORDER BY last_seen DESC`, p.ID)
	if err != nil {
		return f, err
	}
	for _, sess := range sessions {
		switch {
		case sess.State == sessAttention && f.attention == nil:
			f.attention = sess
		case sess.State == sessWorking && f.working == nil:
			f.working = sess
		case sess.State == sessIdle:
			if f.idle == nil {
				f.idle = sess
			}
			f.wakeable = f.wakeable || s.canWake(sess)
		}
	}
	plan := proj.ActivePlan
	f.unfinished = plan != nil && plan.Progress.Total > 0 && plan.Progress.Done < plan.Progress.Total &&
		(plan.Status == gen.Active || plan.Status == gen.Planned)
	return f, nil
}

// sendoffRow is one project's row: its outlook, in words, since when, and what one more
// instruction lined up there would do.
func (s *Service) sendoffRow(ctx context.Context, db q, p *projectRow) (gen.SendoffProject, error) {
	proj, err := s.buildProject(ctx, db, p)
	if err != nil {
		return gen.SendoffProject{}, err
	}
	row := gen.SendoffProject{Handle: p.Handle, Name: p.Name, Theme: emptyPtr(p.Theme), UpNext: deref(proj.UpNext, 0), Plan: proj.ActivePlan}
	if row.Next, err = s.handoverAt(ctx, db, p, row.UpNext); err != nil {
		return row, err
	}
	f, err := s.agentFacts(ctx, db, p, proj)
	if err != nil {
		return row, err
	}
	switch {
	case len(f.blocking) > 0:
		stuckRow(&row, f.blocking)
	case f.attention != nil:
		sess := s.buildSession(f.attention, p)
		row.Outlook, row.Session, row.Since = gen.OutlookTerminal, &sess, &f.attention.StateSince
		row.Line = agentName(f.attention.Agent) + " waits for you in its terminal"
		if reason := f.attention.AttentionReason.String; reason != "" {
			row.Line += ": " + reason
		}
	case f.paused:
		row.Outlook, row.Line = gen.OutlookPaused, "Up next is paused: nothing goes out until you resume it."
		if row.UpNext > 0 {
			row.Line += fmt.Sprintf(" %d lined up.", row.UpNext)
		}
		row.Since, err = lastEventAt(ctx, db, p.ID, "queue.paused")
	case !f.unfinished && row.UpNext == 0 && f.working == nil:
		err = s.finishedRow(ctx, db, &row)
	case f.working == nil && f.idle == nil:
		err = s.nobodyRow(ctx, db, p, &row)
	case row.UpNext > 0 && (f.working != nil || f.wakeable):
		row.Outlook, row.Since = gen.OutlookKeeps, &latestOf(f.working, f.idle).StateSince
		row.Line = fmt.Sprintf("%d lined up: it takes the next one each time it finishes a turn.", row.UpNext)
	case f.working != nil:
		row.Outlook, row.Since = gen.OutlookStops, &f.working.StateSince
		row.Line = "It works now, but nothing is lined up: it stops when this turn ends."
	default:
		row.Outlook, row.Since, row.Line = gen.OutlookIdle, &f.idle.StateSince, "It is idle and nothing is lined up."
		if row.UpNext > 0 && row.Next.Holding != nil {
			row.Line = "It is idle. " + *row.Next.Holding
		}
	}
	return row, err
}

func stuckRow(row *gen.SendoffProject, blocking []gen.Decision) {
	d := blocking[0]
	row.Outlook, row.Decision, row.Since = gen.OutlookStuck, &d, &d.CreatedAt
	row.Line = fmt.Sprintf("It waits for your answer to “%s” (%s).", d.Question, d.Code)
	switch more := len(blocking) - 1; {
	case more == 1:
		row.Line += " One more question blocks it too."
	case more > 1:
		row.Line += fmt.Sprintf(" %d more questions block it too.", more)
	}
}

func (s *Service) finishedRow(ctx context.Context, db q, row *gen.SendoffProject) error {
	row.Outlook = gen.OutlookFinished
	plan := row.Plan
	if plan == nil {
		row.Line = "No plan, and nothing is lined up."
		return nil
	}
	state := "has nothing left to do"
	switch plan.Status {
	case gen.Done:
		state = "is finished"
	case gen.Paused:
		state = "is paused"
	}
	row.Line = fmt.Sprintf("%s (%s) %s, and nothing is lined up.", plan.Title, plan.Code, state)
	var updated string
	if err := db.QueryRowContext(ctx, `SELECT updated_at FROM plans WHERE id = ?`, plan.Id).Scan(&updated); err != nil {
		return err
	}
	at := parseTS(updated)
	row.Since = &at
	return nil
}

// nobodyRow is a project without an open session: since when, and the session to wake.
func (s *Service) nobodyRow(ctx context.Context, db q, p *projectRow, row *gen.SendoffProject) error {
	row.Outlook, row.Line = gen.OutlookNobody, "No agent session has been open here. Start one in its terminal."
	ended, err := s.sessionsWhere(ctx, db, `project_id = ? AND state = 'ended' ORDER BY ended_at DESC LIMIT 1`, p.ID)
	if err != nil || len(ended) == 0 {
		return err
	}
	last := s.buildSession(ended[0], p)
	row.Since = last.EndedAt
	if !last.Resumable {
		row.Line = "No agent session is open. Start one in its terminal."
		return nil
	}
	row.Session, row.Line = &last, "No agent session is open. Wake the last one to carry on."
	return nil
}

func latestOf(a, b *sessionRow) *sessionRow {
	if a != nil {
		return a
	}
	return b
}

func lastEventAt(ctx context.Context, db q, projectID, typ string) (*time.Time, error) {
	var at sql.NullString
	err := db.QueryRowContext(ctx, `SELECT MAX(ts) FROM events WHERE project_id = ? AND type = ?`, projectID, typ).Scan(&at)
	return parseTSPtr(at), err
}

// handoverAt is what happens to an instruction with ahead others lined up before it.
func (s *Service) handoverAt(ctx context.Context, db q, proj *projectRow, ahead int) (gen.SendoffHandover, error) {
	out := gen.SendoffHandover{Ahead: ahead}
	hold, err := s.queueHold(ctx, db, proj, false)
	if err != nil {
		return out, err
	}
	out.Holding = emptyPtr(hold)
	switch {
	case ahead > 0:
		out.Delivery = gen.DeliveryBehind
	case hold != "":
		out.Delivery = gen.DeliveryHeld
	default:
		_, busy, _, err := s.queueSessions(ctx, db, proj, "")
		if err != nil {
			return out, err
		}
		out.Delivery = gen.DeliveryNow
		if busy > 0 {
			out.Delivery = gen.DeliveryTurnEnd
		}
	}
	return out, nil
}

// handoverOf is what happened to the entry just lined up: handed over, or where it waits.
func (s *Service) handoverOf(ctx context.Context, t *txn, proj *projectRow, entryID string) (gen.SendoffHandover, error) {
	entries, err := s.queueEntries(ctx, t, proj.ID)
	if err != nil {
		return gen.SendoffHandover{}, err
	}
	for _, e := range entries {
		if e.Id == entryID {
			return s.handoverAt(ctx, t, proj, e.Position-1)
		}
	}
	return gen.SendoffHandover{Delivery: gen.DeliveryNow}, nil
}

// SendOff lines one instruction up in every project named (human action), all or none, and
// optionally starts the catch-up from now.
func (s *Service) SendOff(ctx context.Context, in gen.SendoffCreate) (gen.SendoffResult, error) {
	out := gen.SendoffResult{Lines: []gen.SendoffLine{}}
	body, err := queueBody(in.Body)
	if err != nil {
		return out, err
	}
	refs := []string{}
	for _, ref := range in.Projects {
		if ref = strings.TrimSpace(ref); ref != "" {
			refs = append(refs, ref)
		}
	}
	switch {
	case len(refs) == 0:
		return out, errBad("tick at least one project to line the instruction up in")
	case len(refs) > maxSendoffProjects:
		return out, errBad("one send-off reaches at most %d projects", maxSendoffProjects)
	}
	catchUp := in.CatchUpFromNow != nil && *in.CatchUpFromNow
	err = s.write(ctx, func(t *txn) error {
		lines, err := s.sendOffTx(ctx, t, body, refs)
		if err != nil {
			return err
		}
		out.Lines = lines
		if catchUp {
			return s.markCaughtUp(ctx, t, nil)
		}
		return nil
	})
	if err != nil {
		return gen.SendoffResult{Lines: []gen.SendoffLine{}}, err
	}
	out.CaughtUp = catchUp
	return out, nil
}

func (s *Service) sendOffTx(ctx context.Context, t *txn, body string, refs []string) ([]gen.SendoffLine, error) {
	lines := []gen.SendoffLine{}
	seen := map[string]bool{}
	for _, ref := range refs {
		proj, err := s.projectByRef(ctx, t, ref)
		if err != nil {
			return nil, err
		}
		if seen[proj.ID] {
			continue
		}
		seen[proj.ID] = true
		if proj.Archived {
			return nil, errBad("%s is archived; bring it back before lining anything up there", proj.label())
		}
		id, err := s.lineUp(ctx, t, proj, body, "")
		if err != nil {
			return nil, err
		}
		handover, err := s.handoverOf(ctx, t, proj, id)
		if err != nil {
			return nil, err
		}
		lines = append(lines, gen.SendoffLine{Handle: proj.Handle, Name: proj.Name, Theme: emptyPtr(proj.Theme), Handover: handover})
	}
	handles := make([]string, len(lines))
	for i, l := range lines {
		handles[i] = l.Handle
	}
	return lines, t.emit(ctx, evt{Type: "sendoff.sent", Actor: "human",
		Summary: fmt.Sprintf("Send-off: lined up in %s: %s", plural(len(lines), "project"), clip(body, 120)),
		Data:    map[string]any{"projects": handles}})
}

// SaidBefore is the human's own earlier instructions, to use again. With a project (id or
// handle), those said there come first and say how often.
func (s *Service) SaidBefore(ctx context.Context, projectRef string) ([]gen.SaidBefore, error) {
	if projectRef == "" {
		return s.saidBefore(ctx, s.db, "")
	}
	p, err := s.projectByRef(ctx, s.db, projectRef)
	if err != nil {
		return nil, err
	}
	return s.saidBefore(ctx, s.db, p.ID)
}

// saidBefore is the human's own earlier instructions (their notes and what they lined up),
// the same words counted once however they were spaced or capitalised, most used first. With
// projectID, those said in that project come first, most often there first, and every entry
// says how often it was said there; the cut to six comes after, so they are not lost to a top
// six of everything.
func (s *Service) saidBefore(ctx context.Context, db q, projectID string) ([]gen.SaidBefore, error) {
	// The latest everywhere, and with a project its own latest too: a project worked on less
	// than others would otherwise have nothing of its own in the window.
	const instructions = `SELECT src, id, body, project_id, created_at FROM (
		SELECT 'note' AS src, id, body, project_id, created_at FROM messages WHERE kind = ? AND body != ?
		UNION ALL SELECT 'next', id, body, project_id, created_at FROM queue_entries
	)`
	type row struct{ key, body, projectID, created string }
	var found []row
	read := func(where string, args ...any) error {
		rows, err := db.QueryContext(ctx, instructions+where+` ORDER BY created_at DESC LIMIT ?`, append(append([]any{kindNote, syncAsked}, args...), saidBeforeScan)...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var src, id string
			var r row
			if err := rows.Scan(&src, &id, &r.body, &r.projectID, &r.created); err != nil {
				return err
			}
			r.key = src + ":" + id
			found = append(found, r)
		}
		return rows.Err()
	}
	if err := read(""); err != nil {
		return nil, err
	}
	if projectID != "" {
		if err := read(` WHERE project_id = ?`, projectID); err != nil {
			return nil, err
		}
	}
	type tally struct {
		said     gen.SaidBefore
		projects map[string]bool
		here     int
	}
	byWords := map[string]*tally{}
	seen := map[string]bool{}
	for _, r := range found {
		if seen[r.key] {
			continue
		}
		seen[r.key] = true
		body, created := r.body, r.created
		body = strings.TrimSpace(body)
		if body == "" || len(body) > maxSaidBeforeLen {
			continue
		}
		key, at := strings.ToLower(strings.Join(strings.Fields(body), " ")), parseTS(created)
		tl := byWords[key]
		if tl == nil {
			tl = &tally{said: gen.SaidBefore{Body: body, LastAt: at}, projects: map[string]bool{}}
			byWords[key] = tl
		}
		if at.After(tl.said.LastAt) {
			tl.said.Body, tl.said.LastAt = body, at
		}
		tl.said.Times++
		tl.projects[r.projectID] = true
		if projectID != "" && r.projectID == projectID {
			tl.here++
		}
	}
	out := make([]gen.SaidBefore, 0, len(byWords))
	for _, tl := range byWords {
		tl.said.Projects = len(tl.projects)
		if projectID != "" {
			tl.said.Here = ptr(tl.here)
		}
		out = append(out, tl.said)
	}
	sort.Slice(out, func(i, j int) bool {
		if hi, hj := deref(out[i].Here, 0), deref(out[j].Here, 0); hi != hj {
			return hi > hj
		}
		if out[i].Times != out[j].Times {
			return out[i].Times > out[j].Times
		}
		return out[i].LastAt.After(out[j].LastAt)
	})
	if len(out) > maxSaidBefore {
		out = out[:maxSaidBefore]
	}
	return out, nil
}
