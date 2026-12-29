package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/7c/aipm/internal/api/gen"
)

// Every agent stays in its own project: it reads and changes what belongs to it and nothing of
// another one, unless the human allowed work across projects in the settings. The human is not
// limited.
//
// An agent's own project, its home, is the project of its session. The first one a session works in
// stays its home, wherever it changes directory to. A caller whose session the server does not know
// says where it works (Caller.Home), as the aipm command does from the folder it runs in.
//
// This keeps agents from reaching into each other's projects by mistake, or because a text they
// read told them to. It is no wall between programs of one user: those can read each other's files.

// settingCross is the setting that lets agents work across projects.
const settingCross = "cross_project"

// Part is a kind of thing in a project that has an id of its own.
type Part string

const (
	PartPlan     Part = "plan"
	PartItem     Part = "item"
	PartDecision Part = "decision"
	PartPicture  Part = "picture"
	PartTodo     Part = "todo"
)

// projectOfPart finds the project of a part by its id. Decisions also answer to their code when only
// one project has it, which decisionByRef knows.
var projectOfPart = map[Part]string{
	PartPlan:    `SELECT project_id FROM plans WHERE id = ?`,
	PartItem:    `SELECT p.project_id FROM items i JOIN plans p ON p.id = i.plan_id WHERE i.id = ?`,
	PartTodo:    `SELECT project_id FROM todos WHERE id = ?`,
	PartPicture: `SELECT project_id FROM pictures WHERE id = ?`,
}

// reach is how far a caller may reach.
type reach struct {
	all  bool        // the human, everybody once the human allowed it, and commands from before the rule
	home *projectRow // the project it works in, if any

	// Without a home:
	first bool // a session that worked in no project yet: the first one becomes its home
	said  bool // it said where it works, and that is no project

	place     Location // where it said it works, when it named a place
	sess      *sessionRow
	sessionID string
}

func errOther(format string, args ...any) *Error {
	return &Error{http.StatusForbidden, "other_project", fmt.Sprintf(format, args...)}
}

var errHomeUnknown = &Error{http.StatusForbidden, "home_unknown", "every agent stays in its own project, and this request does not say which one that is. " +
	"The aipm command says it by itself. Others send the handle of their project, such as 0x995, in the header X-AIPM-Home; " +
	"for the tools over HTTP it goes into their address: /mcp?project=0x995, and tools that run in no folder take it from AIPM_PROJECT"}

// homeNone is what the aipm command says when it knows no folder it works in, as the tools of
// Antigravity before their first hook. It is not silent then: only commands from before the rule are.
const homeNone = "none"

const howToAllow = "If the human wants this, they can allow work across projects on the Rules page of AIPM: tell them what you need there instead of trying another way."

// refuse says why a caller may not reach a project that is not its own.
func (r reach) refuse(other *projectRow) *Error {
	switch {
	case r.home != nil:
		return errOther("%s is another project. This agent works in %s, and every agent stays in its own project. %s", other.label(), r.home.label(), howToAllow)
	case r.above(other):
		return errOther("this folder is not a project in AIPM, so nothing of %s is reached from it. That project is below it: work in its folder, "+
			"or open it first with `aipm project --location` and its place, %s", other.label(), other.location())
	case r.said:
		return errOther("this folder is not a project in AIPM, so nothing of %s is reached from it. Work in the folder of that project. "+
			"Only if the project itself was moved to this folder: `aipm project --project <handle>`", other.label())
	}
	return errHomeUnknown
}

// above says whether a caller without a project works in a folder above that of p.
func (r reach) above(p *projectRow) bool {
	return r.home == nil && r.place.Path != "" && r.place.Host == p.Host && r.place.Path != p.Path && within(r.place.Path, p.Path)
}

func (s *Service) crossProject(ctx context.Context, db q) (bool, error) {
	v, err := s.setting(ctx, db, settingCross, "")
	return v == "on", err
}

// reachOf works out how far a caller may reach.
func (s *Service) reachOf(ctx context.Context, db q, c Caller) (reach, error) {
	r := reach{sessionID: agentSession(c.Session)}
	var err error
	if r.all, err = s.crossProject(ctx, db); err != nil || c.Human || r.all {
		r.all = r.all || c.Human
		return r, err
	}
	if r.sess, err = s.sessionByID(ctx, db, r.sessionID); err != nil {
		return r, err
	}
	if r.sess != nil && r.sess.ProjectID != "" {
		r.home, err = s.projectByRef(ctx, db, r.sess.ProjectID)
		return r, err
	}
	if said := strings.TrimSpace(c.Home); said != "" && said != homeNone {
		r.said = true
		r.home, r.place, err = s.saidHome(ctx, db, said)
		return r, err
	}
	r.first = r.sess != nil || isKept(r.sessionID)
	r.all = !r.first && c.Older
	return r, nil
}

// saidHome finds the project a caller said it works in: by id or handle, or by the place.
func (s *Service) saidHome(ctx context.Context, db q, said string) (*projectRow, Location, error) {
	if !strings.ContainsAny(said, `/\`) {
		p, err := s.projectByRef(ctx, db, said)
		if isNotFound(err) {
			return nil, Location{}, nil
		}
		return p, Location{}, err
	}
	loc, err := ParseLocation(said, currentUser(), s.Host)
	if err != nil {
		return nil, Location{}, nil
	}
	p, err := s.projectAt(ctx, db, loc.Host, loc.Path)
	return p, loc, err
}

// mayReach is the rule. A session without a home gets the project as its home.
func (s *Service) mayReach(ctx context.Context, r reach, p *projectRow) error {
	switch {
	case r.all || (r.home != nil && r.home.ID == p.ID):
		return nil
	case r.first:
		return s.write(ctx, func(t *txn) error { return s.seenSession(ctx, t, r.sessionID, p, false) })
	}
	return r.refuse(p)
}

// MayReach says whether a caller may reach a project, given by id or handle.
func (s *Service) MayReach(ctx context.Context, c Caller, ref string) error {
	r, err := s.reachOf(ctx, s.db, c)
	if err != nil {
		return err
	}
	p, err := s.projectByRef(ctx, s.db, ref)
	if err != nil {
		return err
	}
	return s.mayReach(ctx, r, p)
}

// MayReachAll says whether a caller may see all projects at once.
func (s *Service) MayReachAll(ctx context.Context, c Caller) error {
	r, err := s.reachOf(ctx, s.db, c)
	switch {
	case err != nil || r.all:
		return err
	case r.home != nil:
		return errOther("this is about all projects. This agent works in %s, and every agent stays in its own project. %s", r.home.label(), howToAllow)
	}
	return r.noProject()
}

// MayReachPart says whether a caller may reach something in a project, given by its id. What does
// not exist is no matter of this rule: the one who looks for it says so.
func (s *Service) MayReachPart(ctx context.Context, c Caller, part Part, id string) error {
	var project string
	if part == PartDecision {
		d, err := s.decisionByRef(ctx, s.db, id)
		if isNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		project = d.ProjectId
	} else {
		err := s.db.QueryRowContext(ctx, projectOfPart[part], id).Scan(&project)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
	}
	return s.MayReach(ctx, c, project)
}

// ownOnly gives the project a list is limited to: the one asked for when the caller may reach it,
// else its home. It is empty for who may see all, and none is true for who has no project.
func (s *Service) ownOnly(ctx context.Context, c Caller, asked string) (ref string, none bool, r reach, err error) {
	if r, err = s.reachOf(ctx, s.db, c); err != nil {
		return "", false, r, err
	}
	switch {
	case asked != "":
		return asked, false, r, s.MayReach(ctx, c, asked)
	case r.all:
		return "", false, r, nil
	case r.home != nil:
		return r.home.ID, false, r, nil
	}
	return "", true, r, nil
}

// noProject is the refusal for a caller without a project that asks for what is in one.
func (r reach) noProject() *Error {
	if r.said {
		return errOther("this folder is not a project in AIPM; run `aipm project` to register it")
	}
	return errHomeUnknown
}

// ListProjectsFor lists the projects a caller may see.
func (s *Service) ListProjectsFor(ctx context.Context, c Caller, archived bool) ([]gen.Project, error) {
	own, none, _, err := s.ownOnly(ctx, c, "")
	if err != nil || none {
		return []gen.Project{}, err
	}
	all, err := s.ListProjects(ctx, archived)
	if err != nil || own == "" {
		return all, err
	}
	out := []gen.Project{}
	for _, p := range all {
		if p.Id == own {
			out = append(out, p)
		}
	}
	return out, nil
}

// ListSessionsFor lists the sessions a caller may see: those of its project and its own. In a
// folder that is no project these are the ones that work in it.
func (s *Service) ListSessionsFor(ctx context.Context, c Caller, asked string, includeEnded bool) ([]gen.Session, error) {
	own, none, r, err := s.ownOnly(ctx, c, asked)
	if err != nil {
		return nil, err
	}
	if !none {
		return s.ListSessions(ctx, own, includeEnded)
	}
	all, err := s.ListSessions(ctx, "", includeEnded)
	out := []gen.Session{}
	for _, x := range all {
		here := r.place.Path != "" && x.ProjectId == nil && x.Host == r.place.Host && within(r.place.Path, x.Cwd)
		if x.Id == r.sessionID || here {
			out = append(out, x)
		}
	}
	return out, err
}

// ListDecisionsFor lists the questions a caller may see.
func (s *Service) ListDecisionsFor(ctx context.Context, c Caller, status string) ([]gen.Decision, error) {
	own, none, r, err := s.ownOnly(ctx, c, "")
	if err != nil {
		return nil, err
	}
	if none {
		return nil, r.noProject()
	}
	return s.ListDecisions(ctx, own, status)
}

// ListEventsFor lists the activity a caller may see.
func (s *Service) ListEventsFor(ctx context.Context, c Caller, asked string, before int64, limit int) ([]gen.Event, error) {
	own, err := s.EventsOf(ctx, c, asked)
	if err != nil {
		return nil, err
	}
	return s.ListEvents(ctx, own, before, limit)
}

// EventsOf gives the id of the project whose events a caller may follow, empty for all of them.
func (s *Service) EventsOf(ctx context.Context, c Caller, asked string) (string, error) {
	own, none, r, err := s.ownOnly(ctx, c, asked)
	switch {
	case err != nil:
		return "", err
	case none:
		return "", r.noProject()
	case own == "":
		return "", nil
	}
	return s.ProjectIDForRef(ctx, own)
}

// ResolveFor looks up shorthand for a caller, in its own project. What only names something in
// another project is refused, so that the agent can say why it finds nothing.
func (s *Service) ResolveFor(ctx context.Context, c Caller, query, asked string) (gen.ResolveResult, error) {
	own, none, r, err := s.ownOnly(ctx, c, asked)
	if err != nil {
		return gen.ResolveResult{}, err
	}
	if none {
		return gen.ResolveResult{}, r.noProject()
	}
	if !r.all {
		// A handle in the text names its project whatever project the search is limited to.
		for _, h := range handleRe.FindAllString(query, -1) {
			if p, err := s.projectByRef(ctx, s.db, h); err == nil {
				if err := s.mayReach(ctx, r, p); err != nil {
					return gen.ResolveResult{}, err
				}
			}
		}
	}
	res, err := s.Resolve(ctx, query, own)
	if err != nil || r.all {
		return res, err
	}
	mine, elsewhere := []gen.ResolveMatch{}, ""
	for _, m := range res.Matches {
		if r.home != nil && m.ProjectHandle == r.home.Handle {
			mine = append(mine, m)
		} else {
			elsewhere = m.ProjectHandle
		}
	}
	if len(mine) == 0 && elsewhere != "" {
		return gen.ResolveResult{}, s.MayReach(ctx, c, elsewhere)
	}
	res.Matches = mine
	return res, nil
}

// ListServersFor says who was on which server. An agent learns that another project's agents were on
// it and when, which is what it needs to be careful there, and nothing of what they work on.
func (s *Service) ListServersFor(ctx context.Context, c Caller, asked string) ([]gen.ServerGround, error) {
	r, err := s.reachOf(ctx, s.db, c)
	if err != nil {
		return nil, err
	}
	out, err := s.ListServers(ctx, asked)
	if err != nil || r.all {
		return out, err
	}
	mine := ""
	if r.home != nil {
		mine = r.home.Handle
	}
	for i := range out {
		for j := range out[i].Uses {
			if u := &out[i].Uses[j]; u.Project == nil || *u.Project != mine {
				u.Session = nil
			}
		}
		own := []gen.ServerMention{}
		for _, m := range out[i].Mentions {
			if m.Project == mine {
				own = append(own, m)
			}
		}
		out[i].Mentions = own
	}
	return out, nil
}

// mayEnsure says whether a caller may open or register a project. One that has a project opens only
// that one. It may register the folder it works in as a project of its own when that is a copy, and
// give up a project that was registered there with nothing in it for the one that lives there.
// Nobody takes a project away from agents that are at work in it: then it did not move. A caller that
// has none and no session either opens one that is below its folder, or that moved to it.
func (s *Service) mayEnsure(ctx context.Context, t *txn, r reach, in gen.ProjectEnsure, loc Location, target *projectRow) error {
	if r.all || (r.home != nil && target != nil && target.ID == r.home.ID) {
		return nil
	}
	claims := in.Project != nil && target != nil && loc.Path != "" && (target.Host != loc.Host || target.Path != loc.Path)
	if claims {
		if busy, err := s.atWork(ctx, t, target, r.sessionID); err != nil {
			return err
		} else if busy {
			return errOther("%s is another project and agents are at work in it at %s, so it did not move here. %s", target.label(), target.location(), howToAllow)
		}
	}
	if r.home == nil {
		moved := claims && r.place.Path != "" && r.place.Host == loc.Host && r.place.Path == loc.Path
		if target == nil || r.first || r.above(target) || moved {
			return nil
		}
		return r.refuse(target)
	}
	if target != nil {
		if claims && r.home.Host == loc.Host && r.home.Path == loc.Path {
			if work, err := hasWork(ctx, t, r.home.ID); err != nil || !work {
				return err
			}
		}
		return r.refuse(target)
	}
	if in.New != nil && *in.New && r.worksAt(loc, in.Location != nil) {
		if taken, err := s.takenAt(ctx, t, loc, r.home); err != nil || !taken {
			return err
		}
	}
	return errOther("this agent works in %s, and every agent stays in its own project, so it does not register another one. "+
		"A session started in that folder can. %s", r.home.label(), howToAllow)
}

// atWork says whether a session other than this one is there now and works in the folder of a project.
func (s *Service) atWork(ctx context.Context, t *txn, p *projectRow, but string) (bool, error) {
	open, err := s.sessionsWhere(ctx, t, `project_id = ? AND host = ? AND state != ? AND id != ?`, p.ID, p.Host, sessEnded, but)
	for _, sess := range open {
		if (sess.Root == p.Path || within(p.Path, sess.Cwd)) && s.isThere(sess) {
			return true, err
		}
	}
	return false, err
}

// takenAt says whether another project, or a session of one, is in a folder or below it, or whether
// the folder is in a project that does not hold the home too.
func (s *Service) takenAt(ctx context.Context, t *txn, loc Location, home *projectRow) (bool, error) {
	inside := func(host, path string) bool { return path != "" && host == loc.Host && within(loc.Path, path) }
	for _, archived := range []bool{false, true} {
		all, err := s.allProjects(ctx, t, archived)
		if err != nil {
			return false, err
		}
		for _, p := range all {
			around := p.Host == loc.Host && within(p.Path, loc.Path) && !(home.Host == p.Host && within(p.Path, home.Path))
			if p.ID != home.ID && (around || inside(p.Host, p.Path)) {
				return true, nil
			}
		}
	}
	open, err := s.sessionsWhere(ctx, t, `project_id IS NOT NULL AND project_id != ? AND state != ?`, home.ID, sessEnded)
	for _, sess := range open {
		if inside(sess.Host, sess.Root) {
			return true, err
		}
	}
	return false, err
}

// worksAt says whether loc is the folder the caller works in: the one its session is known to work
// in, else the place it named, else, when it gave no other location, the folder it runs in.
func (r reach) worksAt(loc Location, named bool) bool {
	switch {
	case r.sess != nil && r.sess.Root != "":
		return r.sess.Host == loc.Host && r.sess.Root == loc.Path
	case r.place.Path != "":
		return r.place.Host == loc.Host && r.place.Path == loc.Path
	}
	return !named
}

// takeSessionsAt gives a new project the sessions that work in its folder, also those that counted
// to the project it is a copy of.
func takeSessionsAt(ctx context.Context, t *txn, p *projectRow) error {
	_, err := t.ExecContext(ctx, `UPDATE sessions SET project_id = ? WHERE host = ? AND root = ?`, p.ID, p.Host, p.Path)
	return err
}

// EnsureProjectFor is EnsureProject for a caller that may be limited to its own project.
func (s *Service) EnsureProjectFor(ctx context.Context, in gen.ProjectEnsure, c Caller) (gen.ProjectEnsureResult, error) {
	return s.ensureProject(ctx, in, c.Session, func(t *txn) (reach, error) { return s.reachOf(ctx, t, c) })
}
