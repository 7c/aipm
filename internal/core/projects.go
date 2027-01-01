package core

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os/user"
	"path"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/7c/aipm/internal/api/gen"
)

type projectRow struct {
	ID, Handle, Name, User, Host, Path, Description string
	Archived                                        bool
	Stacks                                          []string
	Theme                                           string // empty: follow the global theme
	CreatedAt, UpdatedAt                            time.Time
	// Standing answer: after how many minutes the recommended option of a question that does
	// not block work is taken, counted from when the question was asked or the rule was set,
	// whichever is later. Not valid: no rule.
	StandingAfter sql.NullInt64
	StandingSince time.Time
	// The house rules: where the project keeps them, the codes it leaves out, and what its files of
	// instructions had of them when an agent's machine last said so (a JSON list of gen.RulesFile).
	RulesKept    gen.RulesKept
	RulesLeftOut []string
	RulesFiles   string
	RulesFilesAt *time.Time
	// Whether its agents are warned when another project works on the same server, and the servers
	// they are not warned about.
	ServerWatch    bool
	ServersIgnored []string
}

func (p *projectRow) location() string {
	return Location{User: p.User, Host: p.Host, Path: p.Path}.String()
}

// label is how a project is named in text for humans and agents: name plus handle.
func (p *projectRow) label() string { return fmt.Sprintf("%s (%s)", p.Name, p.Handle) }

const projectCols = `id, handle, name, loc_user, loc_host, loc_path, description, archived, created_at, updated_at, stacks, COALESCE(theme, ''),
	standing_after, COALESCE(standing_since, ''), rules_kept, rules_left_out, COALESCE(rules_files, ''), rules_files_at,
	server_watch, servers_ignored`

type scanner interface{ Scan(dest ...any) error }

func scanProject(sc scanner) (*projectRow, error) {
	var p projectRow
	var created, updated, stacks, standingSince, leftOut, ignored string
	var filesAt sql.NullString
	if err := sc.Scan(&p.ID, &p.Handle, &p.Name, &p.User, &p.Host, &p.Path, &p.Description, &p.Archived, &created, &updated,
		&stacks, &p.Theme, &p.StandingAfter, &standingSince, &p.RulesKept, &leftOut, &p.RulesFiles, &filesAt, &p.ServerWatch, &ignored); err != nil {
		return nil, err
	}
	p.CreatedAt, p.UpdatedAt = parseTS(created), parseTS(updated)
	if standingSince != "" {
		p.StandingSince = parseTS(standingSince)
	}
	p.Stacks = []string{}
	_ = json.Unmarshal([]byte(stacks), &p.Stacks)
	p.RulesLeftOut = []string{}
	_ = json.Unmarshal([]byte(leftOut), &p.RulesLeftOut)
	p.RulesFilesAt = parseTSPtr(filesAt)
	p.ServersIgnored = []string{}
	_ = json.Unmarshal([]byte(ignored), &p.ServersIgnored)
	return &p, nil
}

// projectByRef finds a project by id or handle.
func (s *Service) projectByRef(ctx context.Context, db q, ref string) (*projectRow, error) {
	ref = strings.TrimSpace(ref)
	p, err := scanProject(db.QueryRowContext(ctx,
		`SELECT `+projectCols+` FROM projects WHERE id = ? OR handle = ? COLLATE NOCASE`, ref, ref))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNotFound("project %q not found", ref)
	}
	return p, err
}

// projectAt finds the project whose directory is dir or contains it (longest match wins).
func (s *Service) projectAt(ctx context.Context, db q, host, dir string) (*projectRow, error) {
	if dir == "" {
		return nil, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT `+projectCols+` FROM projects WHERE loc_host = ?`, shortHost(strings.ToLower(host)))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var best *projectRow
	for rows.Next() {
		p, err := scanProject(rows)
		if err != nil {
			return nil, err
		}
		if within(p.Path, dir) && (best == nil || len(p.Path) > len(best.Path)) {
			best = p
		}
	}
	return best, rows.Err()
}

func (s *Service) allProjects(ctx context.Context, db q, archived bool) ([]*projectRow, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+projectCols+` FROM projects WHERE archived = ? ORDER BY created_at`, archived)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*projectRow
	for rows.Next() {
		p, err := scanProject(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Service) newHandle(ctx context.Context, db q) (string, error) {
	for try := 0; try < 200; try++ {
		digits := 3
		if try >= 40 {
			digits = 4
		}
		var b [2]byte
		if _, err := rand.Read(b[:]); err != nil {
			return "", err
		}
		n := int(b[0])<<8 | int(b[1])
		handle := fmt.Sprintf("0x%0*x", digits, n%(1<<(4*digits)))
		var one int
		err := db.QueryRowContext(ctx, `SELECT 1 FROM projects WHERE handle = ?`, handle).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			return handle, nil
		}
		if err != nil {
			return "", err
		}
	}
	return "", fmt.Errorf("could not allocate a project handle")
}

func currentUser() string {
	if u, err := user.Current(); err == nil {
		return u.Username
	}
	return ""
}

// EnsureProject returns the project for an AIPM.conf id or a location, creating it unless
// create is false. Registering a project by id where it does not live yet moves it there.
func (s *Service) EnsureProject(ctx context.Context, in gen.ProjectEnsure, session string) (gen.ProjectEnsureResult, error) {
	return s.ensureProject(ctx, in, session, func(*txn) (reach, error) { return reach{all: true}, nil })
}

func (s *Service) ensureProject(ctx context.Context, in gen.ProjectEnsure, session string, reachIn func(*txn) (reach, error)) (gen.ProjectEnsureResult, error) {
	session = agentSession(session) // what is not a session id names nobody
	var out gen.ProjectEnsureResult
	var stacks []string
	if in.Stacks != nil {
		var err error
		if stacks, err = normalizeStacks(*in.Stacks); err != nil {
			return out, err
		}
	}
	ref := strings.TrimSpace(deref(in.Project, ""))
	fresh := in.New != nil && *in.New
	if ref != "" && fresh {
		return out, errBad("give either project (an existing project) or new (a new one), not both")
	}
	lookOnly := in.Create != nil && !*in.Create
	err := s.write(ctx, func(t *txn) error {
		loc, err := s.ensureLocation(ctx, t, in, ref != "", session)
		if err != nil {
			return err
		}
		var p *projectRow
		switch {
		case ref != "":
			if p, err = s.projectByConf(ctx, t, ref); err != nil {
				return err
			}
		case !fresh:
			if p, err = s.projectAt(ctx, t, loc.Host, loc.Path); err != nil {
				return err
			}
		}
		if p == nil && lookOnly {
			out = gen.ProjectEnsureResult{Created: false}
			return nil
		}
		r, err := reachIn(t)
		if err != nil {
			return err
		}
		if err := s.mayEnsure(ctx, t, r, in, loc, p); err != nil {
			return err
		}
		switch {
		case p == nil:
			if p, err = s.registerProject(ctx, t, loc, in, session); err != nil {
				return err
			}
			if fresh {
				if err := takeSessionsAt(ctx, t, p); err != nil {
					return err
				}
			}
			out.Created = true
		case ref != "" && !lookOnly:
			if p, out.MovedFrom, err = s.moveHere(ctx, t, p, loc, session); err != nil {
				return err
			}
		}
		if stacks != nil && !lookOnly && !sameStacks(stacks, p.Stacks) {
			if err := s.storeStacks(ctx, t, p, stacks, actorOf(session), session); err != nil {
				return err
			}
		}
		if err := s.touchSession(ctx, t, session, p); err != nil {
			return err
		}
		proj, err := s.buildProject(ctx, t, p)
		if err != nil {
			return err
		}
		out.Project = &proj
		return nil
	})
	return out, err
}

// ensureLocation reads the location of an ensure request. User and host default to those
// of the calling session. Without location or path it is empty, which only a lookup by id allows.
func (s *Service) ensureLocation(ctx context.Context, t *txn, in gen.ProjectEnsure, byID bool, session string) (Location, error) {
	defUser, defHost := currentUser(), s.Host
	if sess, _ := s.sessionByID(ctx, t, session); sess != nil {
		if sess.User != "" {
			defUser = sess.User
		}
		if sess.Host != "" {
			defHost = sess.Host
		}
	}
	switch {
	case in.Location != nil && strings.TrimSpace(*in.Location) != "":
		return ParseLocation(*in.Location, defUser, defHost)
	case in.Path != nil && *in.Path != "":
		return normalizeLocation(Location{User: deref(in.User, defUser), Host: deref(in.Host, defHost), Path: *in.Path})
	case byID:
		return Location{}, nil
	}
	return Location{}, errBad("give a location or a path")
}

// projectByConf finds the project an AIPM.conf names.
func (s *Service) projectByConf(ctx context.Context, t *txn, ref string) (*projectRow, error) {
	p, err := s.projectByRef(ctx, t, ref)
	if isNotFound(err) {
		return nil, errNotFound("no project has the id %q: it may be registered on another AIPM server, or removed", ref)
	}
	return p, err
}

// moveHere moves a project that is registered somewhere else to loc; the old location is returned.
func (s *Service) moveHere(ctx context.Context, t *txn, p *projectRow, loc Location, session string) (*projectRow, *string, error) {
	if loc.Path == "" || (p.Host == loc.Host && p.Path == loc.Path) {
		return p, nil, nil
	}
	removed, err := s.claimLocation(ctx, t, loc, p.ID)
	if err != nil {
		return nil, nil, err
	}
	from := p.location()
	moved, err := s.moveProject(ctx, t, p, loc, removed, session)
	return moved, &from, err
}

// registerProject creates a project at loc and gives it the sessions already running there.
func (s *Service) registerProject(ctx context.Context, t *txn, loc Location, in gen.ProjectEnsure, session string) (*projectRow, error) {
	removed, err := s.claimLocation(ctx, t, loc, "")
	if err != nil {
		return nil, err
	}
	handle, err := s.newHandle(ctx, t)
	if err != nil {
		return nil, err
	}
	// The agents of other projects read it too: it is a name and nothing more.
	name := oneLine(path.Base(loc.Path), maxProjectName)
	if given := deref(in.Name, ""); strings.TrimSpace(given) != "" {
		if name, err = projectName(given); err != nil {
			return nil, err
		}
	}
	now := s.now()
	p := &projectRow{ID: newID("prj"), Handle: handle, Name: name, User: loc.User, Host: loc.Host,
		Path: loc.Path, Description: deref(in.Description, ""), CreatedAt: now, UpdatedAt: now,
		RulesKept: gen.RulesKeptBoard, RulesLeftOut: []string{}, ServerWatch: true, ServersIgnored: []string{}}
	if _, err := t.ExecContext(ctx, `INSERT INTO projects
		(id, handle, name, loc_user, loc_host, loc_path, description, archived, created_at, updated_at) VALUES (?,?,?,?,?,?,?,?,?,?)`,
		p.ID, p.Handle, p.Name, p.User, p.Host, p.Path, p.Description, false, ts(now), ts(now)); err != nil {
		return nil, err
	}
	if err := adoptSessions(ctx, t, p); err != nil {
		return nil, err
	}
	return p, t.emit(ctx, evt{Type: "project.created", Project: p, Session: session, Actor: actorOf(session),
		Summary: fmt.Sprintf("Project %s registered at %s%s", p.label(), p.location(), removedNote(removed))})
}

// claimLocation makes room at loc for the project keep (empty for a new one): one directory
// holds one project. A project registered there with nothing in it, as when someone registered
// a moved directory before it had its AIPM.conf, is removed and returned; any other is a conflict.
func (s *Service) claimLocation(ctx context.Context, t *txn, loc Location, keep string) (*projectRow, error) {
	in, err := scanProject(t.QueryRowContext(ctx, `SELECT `+projectCols+` FROM projects WHERE loc_host = ? AND loc_path = ?`,
		loc.Host, loc.Path))
	if errors.Is(err, sql.ErrNoRows) || (err == nil && in.ID == keep) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	work, err := hasWork(ctx, t, in.ID)
	if err != nil {
		return nil, err
	}
	if work {
		return nil, errConflict("%s is registered at %s and has work in it; one directory holds one project. "+
			"Register %s in the directory where it lives now first, or keep it here", in.label(), loc, in.Name)
	}
	_, err = t.ExecContext(ctx, `DELETE FROM projects WHERE id = ?`, in.ID)
	return in, err
}

// hasWork says whether anything was put into a project. What its agents handed in to the human's
// lists counts: without its project a feedback could not be read or changed by them any more,
// and nobody could be asked about it or about a security finding.
func hasWork(ctx context.Context, t *txn, projectID string) (bool, error) {
	var work int
	err := t.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM plans WHERE project_id = ?1)
		+ (SELECT COUNT(*) FROM decisions WHERE project_id = ?1) + (SELECT COUNT(*) FROM todos WHERE project_id = ?1)
		+ (SELECT COUNT(*) FROM queue_entries WHERE project_id = ?1) + (SELECT COUNT(*) FROM messages WHERE project_id = ?1)
		+ (SELECT COUNT(*) FROM vault_asks WHERE project_id = ?1)
		+ (SELECT COUNT(*) FROM feedback WHERE project_id = ?1) + (SELECT COUNT(*) FROM security_findings WHERE project_id = ?1)`,
		projectID).Scan(&work)
	return work > 0, err
}

func removedNote(removed *projectRow) string {
	if removed == nil {
		return ""
	}
	return fmt.Sprintf("; the empty project %s registered there before was removed", removed.label())
}

// adoptSessions gives the project the untracked sessions that already run inside its directory.
func adoptSessions(ctx context.Context, t *txn, p *projectRow) error {
	_, err := t.ExecContext(ctx, `UPDATE sessions SET project_id = ?
		WHERE project_id IS NULL AND host = ? AND (root = ? OR cwd = ? OR cwd LIKE ? OR root LIKE ?)`,
		p.ID, p.Host, p.Path, p.Path, p.Path+"/%", p.Path+"/%")
	return err
}

// moveProject records that the project now lives at loc and returns the moved project. The
// project is its id; the location is only where it was registered last.
func (s *Service) moveProject(ctx context.Context, t *txn, p *projectRow, loc Location, removed *projectRow, session string) (*projectRow, error) {
	from := p.location()
	moved := *p
	moved.User, moved.Host, moved.Path, moved.UpdatedAt = loc.User, loc.Host, loc.Path, s.now()
	if _, err := t.ExecContext(ctx, `UPDATE projects SET loc_user = ?, loc_host = ?, loc_path = ?, updated_at = ? WHERE id = ?`,
		moved.User, moved.Host, moved.Path, ts(moved.UpdatedAt), moved.ID); err != nil {
		return nil, err
	}
	if err := adoptSessions(ctx, t, &moved); err != nil {
		return nil, err
	}
	err := t.emit(ctx, evt{Type: "project.moved", Project: &moved, Session: session, Actor: actorOf(session),
		Summary: fmt.Sprintf("Project %s moved from %s to %s%s", moved.label(), from, moved.location(), removedNote(removed)),
		Data:    map[string]any{"from": from, "to": moved.location()}})
	return &moved, err
}

// buildProject assembles the API view of a project including its rolled-up state.
func (s *Service) buildProject(ctx context.Context, db q, p *projectRow) (gen.Project, error) {
	if p.Stacks == nil {
		p.Stacks = []string{}
	}
	out := gen.Project{
		Stacks: p.Stacks, Theme: emptyPtr(p.Theme),
		Id: p.ID, Handle: p.Handle, Name: p.Name, Location: p.location(), User: p.User, Host: p.Host, Path: p.Path,
		Description: p.Description, Archived: p.Archived, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
		Sessions: []gen.Session{}, Attention: gen.AttentionEmpty,
		Servers: &gen.ServerWatch{Enabled: p.ServerWatch, Ignored: p.ServersIgnored},
	}
	if p.StandingAfter.Valid {
		out.StandingAnswer = &gen.StandingAnswer{AfterMinutes: int(p.StandingAfter.Int64)}
	}
	plans, err := s.plansForProject(ctx, db, p.ID)
	if err != nil {
		return out, err
	}
	out.PlanCount = ptr(len(plans))
	allDone := len(plans) > 0
	for _, pl := range plans {
		if pl.Status != planDone && pl.Status != planAbandoned {
			allDone = false
		}
	}
	if active := activePlan(plans); active != nil {
		items, err := s.itemsForPlan(ctx, db, active.ID)
		if err != nil {
			return out, err
		}
		prog := planProgress(items)
		out.Progress = prog
		out.ActivePlan = &gen.PlanSummary{Id: active.ID, Code: active.Code, Title: active.Title,
			Status: gen.PlanStatus(active.Status), Progress: prog}
		out.Now = nowLine(items)
	}

	modules, err := s.modulesOf(ctx, db, p.ID)
	if err != nil {
		return out, err
	}
	out.Week = ptr(s.week(modules))

	var openCount int
	var oldest sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*), MIN(created_at) FROM decisions d WHERE project_id = ? AND status = 'open' AND NOT `+revisionWaits,
		p.ID).Scan(&openCount, &oldest); err != nil {
		return out, err
	}
	out.OpenDecisions = openCount
	out.WaitingSince = parseTSPtr(oldest)
	var upNext int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM queue_entries WHERE project_id = ?`, p.ID).Scan(&upNext); err != nil {
		return out, err
	}
	out.UpNext = &upNext
	// Todos to be done now: one-time ones not done, recurring ones that are due.
	var todosOpen, todosHuman int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(owner = 'human'), 0) FROM todos WHERE project_id = ? AND
		NOT (not_needed = 1 AND done_at IS NOT NULL) AND ((recur_every IS NULL AND done_at IS NULL) OR (recur_every IS NOT NULL AND (done_at IS NULL OR due_at IS NULL OR due_at <= ?)))`,
		p.ID, ts(s.now())).Scan(&todosOpen, &todosHuman); err != nil {
		return out, err
	}
	out.TodosOpen, out.TodosHuman = &todosOpen, &todosHuman

	sessions, err := s.sessionsWhere(ctx, db, `project_id = ? AND state != 'ended' ORDER BY last_seen DESC`, p.ID)
	if err != nil {
		return out, err
	}
	if out.Presence, out.LastSignAt, err = s.presence(ctx, db, p.ID, sessions); err != nil {
		return out, err
	}
	working, attention := false, false
	for _, sr := range sessions {
		out.Sessions = append(out.Sessions, s.buildSession(sr, p))
		switch sr.State {
		case sessWorking:
			working = true
		case sessAttention:
			attention = true
		}
	}

	var last sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT ts FROM events WHERE project_id = ? ORDER BY seq DESC LIMIT 1`, p.ID).Scan(&last); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	out.LastActivityAt = parseTSPtr(last)

	switch {
	case openCount > 0 || attention:
		out.Attention = gen.AttentionNeedsYou
	case working:
		out.Attention = gen.AttentionWorking
	case allDone:
		out.Attention = gen.AttentionDone
	case len(sessions) > 0:
		out.Attention = gen.AttentionIdle
	case len(plans) > 0:
		out.Attention = gen.AttentionOffline
	default:
		out.Attention = gen.AttentionEmpty
	}
	return out, nil
}

// quietAfter is how long an agent may give no sign before it counts as gone: many are closed
// without a word, and one at work gives a sign with every step.
const quietAfter = 15 * time.Minute

// presence says whether an agent uses AIPM in the project now, and when the last sign of one
// was. The sessions are those that did not end. An agent that names no session, or one that is at
// home elsewhere, is known by what it reports.
func (s *Service) presence(ctx context.Context, db q, projectID string, open []*sessionRow) (gen.Presence, *time.Time, error) {
	var seen sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT MAX(last_seen) FROM sessions WHERE project_id = ?`, projectID).Scan(&seen); err != nil {
		return gen.Silent, nil, err
	}
	sign, since := parseTSPtr(seen), s.now().Add(-quietAfter)
	var before time.Time // a report from before both of them changes nothing
	if sign != nil {
		if before = *sign; since.Before(before) {
			before = since
		}
	}
	report, err := lastReport(ctx, db, projectID, before)
	if err != nil {
		return gen.Silent, nil, err
	}
	if sign == nil || report != nil && report.After(*sign) {
		sign = report
	}
	if report != nil && report.After(since) {
		return gen.InProgress, sign, nil
	}
	for _, sess := range open {
		if s.isThere(sess) {
			return gen.InProgress, sign, nil
		}
	}
	return gen.Silent, sign, nil
}

// isThere says whether an agent is there now: it waits at its terminal, is connected, or gave a sign
// a moment ago. A session that was closed without a word is open for the server, and not there.
func (s *Service) isThere(sess *sessionRow) bool {
	return sess.State == sessAttention || sess.LastSeen.After(s.now().Add(-quietAfter)) || s.Listening(sess.ID)
}

// lastReport is when an agent without a session of its own in the project last did something
// there, if that was after the given time. The log is read from its end and only as far as needed: it grows for ever, and
// every look at Home asks this for every project.
func lastReport(ctx context.Context, db q, projectID string, after time.Time) (*time.Time, error) {
	rows, err := db.QueryContext(ctx, `SELECT ts, actor NOT IN (?2, ?3) AND NOT EXISTS (SELECT 1 FROM sessions WHERE sessions.id = events.actor AND sessions.project_id = ?1)
		FROM events WHERE project_id = ?1 ORDER BY seq DESC`, projectID, ownerHuman, ownerSystem)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var at string
		var unknown bool
		if err := rows.Scan(&at, &unknown); err != nil {
			return nil, err
		}
		if t := parseTS(at); !t.After(after) {
			return nil, nil
		} else if unknown {
			return &t, nil
		}
	}
	return nil, rows.Err()
}

// ListProjects returns all projects with their rolled-up state.
func (s *Service) ListProjects(ctx context.Context, archived bool) ([]gen.Project, error) {
	rows, err := s.allProjects(ctx, s.db, archived)
	if err != nil {
		return nil, err
	}
	out := make([]gen.Project, 0, len(rows))
	for _, p := range rows {
		proj, err := s.buildProject(ctx, s.db, p)
		if err != nil {
			return nil, err
		}
		out = append(out, proj)
	}
	sortByAttention(out, func(p gen.Project) gen.Attention { return p.Attention })
	return out, nil
}

// sortByAttention puts what needs the human first, then what is working, and so on: the order
// of the home screen.
func sortByAttention[T any](xs []T, attention func(T) gen.Attention) {
	rank := map[gen.Attention]int{gen.AttentionNeedsYou: 0, gen.AttentionWorking: 1, gen.AttentionIdle: 2, gen.AttentionOffline: 3, gen.AttentionEmpty: 4, gen.AttentionDone: 5}
	sort.SliceStable(xs, func(i, j int) bool { return rank[attention(xs[i])] < rank[attention(xs[j])] })
}

// GetProject returns a project with everything the project page shows.
func (s *Service) GetProject(ctx context.Context, ref string) (gen.ProjectDetail, error) {
	var out gen.ProjectDetail
	p, err := s.projectByRef(ctx, s.db, ref)
	if err != nil {
		return out, err
	}
	if out.Project, err = s.buildProject(ctx, s.db, p); err != nil {
		return out, err
	}
	plans, err := s.plansForProject(ctx, s.db, p.ID)
	if err != nil {
		return out, err
	}
	out.Plans = make([]gen.Plan, 0, len(plans))
	for i := range plans {
		pl, err := s.buildPlan(ctx, s.db, &plans[i], p)
		if err != nil {
			return out, err
		}
		out.Plans = append(out.Plans, pl)
	}
	modules, err := s.modulesOf(ctx, s.db, p.ID)
	if err != nil {
		return out, err
	}
	out.Scope = ptr(s.scope(modules))
	if out.Decisions, err = s.decisionsWhere(ctx, s.db, `d.project_id = ? ORDER BY d.created_at DESC LIMIT 200`, p.ID); err != nil {
		return out, err
	}
	queue, err := s.buildQueue(ctx, s.db, p)
	if err != nil {
		return out, err
	}
	out.Queue = &queue
	todos, err := s.todosWhere(ctx, s.db, `t.project_id = ?`, p.ID)
	if err != nil {
		return out, err
	}
	out.Todos = &todos
	shared, err := s.sharedServers(ctx, s.db, p)
	if err != nil {
		return out, err
	}
	out.SharedServers = &shared
	sessions, err := s.sessionsWhere(ctx, s.db, `project_id = ? ORDER BY (state = 'ended'), last_seen DESC LIMIT 30`, p.ID)
	if err != nil {
		return out, err
	}
	out.Sessions = make([]gen.Session, 0, len(sessions))
	for _, sr := range sessions {
		out.Sessions = append(out.Sessions, s.buildSession(sr, p))
	}
	if out.Messages, err = s.messagesWhere(ctx, s.db, p, `m.project_id = ? ORDER BY m.created_at DESC LIMIT 100`, p.ID); err != nil {
		return out, err
	}
	return out, nil
}

// PatchProject renames, describes or archives a project (human action; agents have RenameProject).
func (s *Service) PatchProject(ctx context.Context, ref string, in gen.ProjectPatch) (gen.Project, error) {
	var out gen.Project
	err := s.write(ctx, func(t *txn) error {
		p, err := s.projectByRef(ctx, t, ref)
		if err != nil {
			return err
		}
		if in.Name != nil {
			if p.Name, err = projectName(*in.Name); err != nil {
				return err
			}
		}
		if in.Description != nil {
			p.Description = *in.Description
		}
		if in.Archived != nil {
			p.Archived = *in.Archived
		}
		if in.Theme != nil {
			if *in.Theme != "" && !knownTheme(*in.Theme) {
				return errBad("unknown theme %q; choose one of %s, or leave it empty to follow the global theme", *in.Theme, themeNames())
			}
			p.Theme = *in.Theme
		}
		if in.Stacks != nil {
			stacks, err := normalizeStacks(*in.Stacks)
			if err != nil {
				return err
			}
			p.Stacks = stacks
		}
		summary := fmt.Sprintf("Project %s updated", p.label())
		if in.StandingAnswer != nil {
			if err := s.setStandingAnswer(p, *in.StandingAnswer); err != nil {
				return err
			}
			summary = standingSummary(p)
		}
		if in.Servers != nil {
			said, err := p.watchServers(*in.Servers)
			if err != nil {
				return err
			}
			if said != "" {
				summary = said
			}
		}
		p.UpdatedAt = s.now()
		stacksJSON, _ := json.Marshal(p.Stacks)
		var standingSince any
		if p.StandingAfter.Valid {
			standingSince = ts(p.StandingSince)
		}
		if _, err := t.ExecContext(ctx, `UPDATE projects SET name = ?, description = ?, archived = ?, theme = ?, stacks = ?, standing_after = ?,
			standing_since = ?, server_watch = ?, servers_ignored = ?, updated_at = ? WHERE id = ?`,
			p.Name, p.Description, p.Archived, emptyNull(p.Theme), string(stacksJSON), p.StandingAfter, standingSince,
			p.ServerWatch, ignoredJSON(p.ServersIgnored), ts(p.UpdatedAt), p.ID); err != nil {
			return err
		}
		if err := t.emit(ctx, evt{Type: "project.updated", Project: p, Actor: "human", Summary: summary}); err != nil {
			return err
		}
		out, err = s.buildProject(ctx, t, p)
		return err
	})
	return out, err
}

const maxProjectName = 80 // characters

// unseen are characters that change what a person or an agent reads without being seen.
func unseen(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) }

// oneLine is words of somebody else as they may stand in the middle of a line: short, and nothing
// in them begins a new one.
func oneLine(v string, n int) string {
	return clip(strings.Map(func(r rune) rune {
		if unseen(r) {
			return ' '
		}
		return r
	}, v), n)
}

// projectName is a name as it is stored: one line that looks the same wherever it is shown. It
// also goes into AIPM.conf and onto terminals.
func projectName(raw string) (string, error) {
	name := strings.Join(strings.Fields(raw), " ")
	switch {
	case name == "":
		return "", errBad("name must not be empty")
	case utf8.RuneCountInString(name) > maxProjectName:
		return "", errBad("the name is too long (at most %d characters)", maxProjectName)
	case strings.ContainsFunc(name, unseen):
		return "", errBad("the name has characters that cannot be seen")
	}
	return name, nil
}

// RenameProject gives a project another name. Agents may do it too: a name changes nothing but
// what the human reads, and the event says who changed it and from what.
func (s *Service) RenameProject(ctx context.Context, ref, name string, by Caller) (gen.Project, error) {
	var out gen.Project
	name, err := projectName(name)
	if err != nil {
		return out, err
	}
	err = s.write(ctx, func(t *txn) error {
		p, err := s.projectByRef(ctx, t, ref)
		if err != nil {
			return err
		}
		if before := p.Name; before != name {
			p.Name, p.UpdatedAt = name, s.now()
			if _, err := t.ExecContext(ctx, `UPDATE projects SET name = ?, updated_at = ? WHERE id = ?`, p.Name, ts(p.UpdatedAt), p.ID); err != nil {
				return err
			}
			e := evt{Type: "project.renamed", Project: p, Actor: by.Name(), Summary: fmt.Sprintf("Project %s renamed to %s", before, p.label()),
				Data: map[string]any{"from": before, "to": name}}
			if !by.Human {
				e.Session = sessionField(by.Session)
			}
			if err := t.emit(ctx, e); err != nil {
				return err
			}
		}
		out, err = s.buildProject(ctx, t, p)
		return err
	})
	return out, err
}

// keepEnds notes when work ended that began outside a project and ended in it, before the log of
// that project is deleted. Without it the work would seem to go on until the session is heard again.
func keepEnds(ctx context.Context, t *txn, projectID string) error {
	_, err := t.ExecContext(ctx, `UPDATE events SET data = json_set(data, '$.until', x.next_at)
		FROM (SELECT seq, LEAD(ts) OVER w AS next_at, LEAD(project_id) OVER w AS next_in FROM events
			WHERE type IN ('session.started', 'session.state', 'session.ended')
			AND session_id IN (SELECT session_id FROM events WHERE project_id = ? AND session_id IS NOT NULL)
			WINDOW w AS (PARTITION BY session_id ORDER BY seq)) x
		WHERE x.seq = events.seq AND x.next_in = ? AND COALESCE(events.project_id, '') != ?
			AND json_extract(events.data, '$.state') = ?`, projectID, projectID, projectID, sessWorking)
	return err
}

// DeleteProject removes a project and everything in it (human action). What is open for it at the
// vault ends first: afterwards nobody here would know of it.
func (s *Service) DeleteProject(ctx context.Context, ref string) error {
	if err := s.endAsksOf(ctx, ref); err != nil {
		return err
	}
	return s.write(ctx, func(t *txn) error {
		p, err := s.projectByRef(ctx, t, ref)
		if err != nil {
			return err
		}
		if err := keepEnds(ctx, t, p.ID); err != nil {
			return err
		}
		if err := s.forgetPictures(ctx, t, p.ID); err != nil {
			return err
		}
		// What it found in things of third parties stays in the Security list, under the name
		// the project had last.
		if _, err := t.ExecContext(ctx, `UPDATE security_findings SET project_handle = ?, project_name = ? WHERE project_id = ?`, p.Handle, p.Name, p.ID); err != nil {
			return err
		}
		// So does the feedback it handed in about the things it used.
		if _, err := t.ExecContext(ctx, `UPDATE feedback SET project_handle = ?, project_name = ? WHERE project_id = ?`, p.Handle, p.Name, p.ID); err != nil {
			return err
		}
		if _, err := t.ExecContext(ctx, `DELETE FROM events WHERE project_id = ?`, p.ID); err != nil {
			return err
		}
		if _, err := t.ExecContext(ctx, `DELETE FROM projects WHERE id = ?`, p.ID); err != nil {
			return err
		}
		return t.emit(ctx, evt{Type: "project.deleted", Actor: "human",
			Summary: fmt.Sprintf("Project %s deleted", p.label()),
			Data:    map[string]any{"project_id": p.ID, "handle": p.Handle}})
	})
}

// Overview returns what the home screen shows.
func (s *Service) Overview(ctx context.Context) (gen.Overview, error) {
	var out gen.Overview
	var err error
	if out.Projects, err = s.ListProjects(ctx, false); err != nil {
		return out, err
	}
	if out.Decisions, err = s.decisionsWhere(ctx, s.db,
		`d.status = 'open' AND p.archived = 0 AND NOT `+revisionWaits+` ORDER BY d.created_at ASC`); err != nil {
		return out, err
	}
	byID := map[string]*gen.Project{}
	for i := range out.Projects {
		byID[out.Projects[i].Id] = &out.Projects[i]
	}
	if out.Waiting, err = s.waitingStops(ctx, byID); err != nil {
		return out, err
	}
	answered, err := s.answeredStops(ctx, byID, out.Waiting)
	if err != nil {
		return out, err
	}
	out.Waiting = append(out.Waiting, answered...)
	if out.VaultAsks, err = s.waitingAsks(ctx); err != nil {
		return out, err
	}
	if out.VaultShut, err = s.vaultShut(ctx); err != nil {
		return out, err
	}
	cutoff := ts(s.now().Add(-24 * time.Hour))
	untracked, err := s.sessionsWhere(ctx, s.db,
		`project_id IS NULL AND state != 'ended' AND last_seen > ? ORDER BY last_seen DESC LIMIT 50`, cutoff)
	if err != nil {
		return out, err
	}
	out.UntrackedSessions = make([]gen.Session, 0, len(untracked))
	for _, sr := range untracked {
		out.UntrackedSessions = append(out.UntrackedSessions, s.buildSession(sr, nil))
	}
	out.LastSeq, err = s.LastSeq(ctx)
	return out, err
}

// actorOf names the agent behind a change: its session when it named a real one, otherwise
// an unnamed agent. What an agent sends can never make it the human or the system.
func actorOf(session string) string {
	if ValidSessionID(session) {
		return session
	}
	return unnamedAgent
}

// storeStacks replaces a project's stack tags and logs the change.
func (s *Service) storeStacks(ctx context.Context, t *txn, p *projectRow, stacks []string, actor, session string) error {
	raw, _ := json.Marshal(stacks)
	if _, err := t.ExecContext(ctx, `UPDATE projects SET stacks = ?, updated_at = ? WHERE id = ?`, string(raw), ts(s.now()), p.ID); err != nil {
		return err
	}
	p.Stacks = stacks
	what := "cleared"
	if len(stacks) > 0 {
		what = strings.Join(stacks, ", ")
	}
	return t.emit(ctx, evt{Type: "project.updated", Project: p, Session: sessionField(session), Actor: actor,
		Summary: fmt.Sprintf("Stacks of %s: %s", p.label(), what), Data: map[string]any{"stacks": stacks}})
}
