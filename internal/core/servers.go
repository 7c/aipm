package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// Agents of several projects work on the same server without knowing of each other. The hook before
// a shell command sends the names of the servers it goes to with ssh and the like, never the
// command. When another project was on one of them minutes ago, the agent gets one line with the
// facts. No command is ever stopped.

const (
	serverRecent = 30 * time.Minute   // another project was there so lately that it matters
	serverAgain  = 2 * time.Hour      // before the same is said to the same agent again
	serverDay    = 24 * time.Hour     // what the page of a project shows
	serverKept   = 7 * 24 * time.Hour // how long a use is remembered
	maxServers   = 10                 // of one command
	maxMentions  = 20
)

var serverNameRe = regexp.MustCompile(`\A[a-z0-9](?:[a-z0-9._-]{0,251}[a-z0-9])?\z`)

// ServerName is the one form in which a server is stored and compared. What is no name of a server
// is not taken: it is shown to other agents. This machine is no server that is shared by accident.
func ServerName(raw string) (string, bool) {
	name := strings.TrimSuffix(strings.ToLower(raw), ".")
	if ip := net.ParseIP(name); ip != nil {
		return ip.String(), !ip.IsLoopback() && !ip.IsUnspecified()
	}
	// Digits and dots that are no address are a short way to write one, such as 127.1.
	if !serverNameRe.MatchString(name) || strings.Trim(name, "0123456789.") == "" || name == "localhost" || strings.HasPrefix(name, "localhost.") {
		return "", false
	}
	return name, true
}

func bareName(name string) bool { return !strings.Contains(name, ".") && net.ParseIP(name) == nil }

// sameServer says whether two names are one server: the same name, or a short one and a full one
// that begins with it.
func sameServer(a, b string) bool {
	switch {
	case a == b:
		return true
	case bareName(a) && !bareName(b) && net.ParseIP(b) == nil:
		return strings.HasPrefix(b, a+".")
	case bareName(b) && !bareName(a) && net.ParseIP(a) == nil:
		return strings.HasPrefix(a, b+".")
	}
	return false
}

// ofItsNetwork says whether an address means another machine in every private network. Those of
// 100.64.0.0/10 do not: VPNs give them out, one network for all.
func ofItsNetwork(server string) bool {
	ip := net.ParseIP(server)
	return ip != nil && (ip.IsPrivate() || ip.IsLinkLocalUnicast())
}

// serverUse is one session on one server.
type serverUse struct {
	server, called, session, agent, state, host string
	projectID                                   string
	project                                     gen.ProjectName
	archived                                    bool
	first, last                                 time.Time
	times                                       int
}

// serverUses lists who was on any server since then, latest first.
func (s *Service) serverUses(ctx context.Context, db q, since time.Time) ([]serverUse, error) {
	rows, err := db.QueryContext(ctx, `SELECT u.server, COALESCE(u.called, ''), u.session, COALESCE(s.agent, ''), COALESCE(s.state, 'ended'), COALESCE(s.host, ''),
		COALESCE(u.project_id, ''), COALESCE(p.handle, ''), COALESCE(p.name, ''), COALESCE(p.archived, 0), u.first_used, u.last_used, u.times
		FROM server_uses u LEFT JOIN sessions s ON s.id = u.session LEFT JOIN projects p ON p.id = u.project_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []serverUse
	for rows.Next() {
		var u serverUse
		var first, last string
		if err := rows.Scan(&u.server, &u.called, &u.session, &u.agent, &u.state, &u.host, &u.projectID, &u.project.Handle, &u.project.Name,
			&u.archived, &first, &last, &u.times); err != nil {
			return nil, err
		}
		u.project.Name = oneLine(u.project.Name, 80)
		if u.agent == "" {
			u.agent, _, _ = strings.Cut(u.session, ":")
		}
		u.first, u.last = parseTS(first), parseTS(last)
		if u.last.After(since) {
			out = append(out, u)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].last.After(out[j].last) })
	return out, rows.Err()
}

// forgetServers drops what is too old to say. It is done with every use, and now and then when
// there is none.
func (t *txn) forgetServers(ctx context.Context, now time.Time) error {
	if _, err := t.ExecContext(ctx, `DELETE FROM server_uses WHERE last_used < ?`, ts(now.Add(-serverKept))); err != nil {
		return err
	}
	_, err := t.ExecContext(ctx, `DELETE FROM server_warnings WHERE at < ?`, ts(now.Add(-serverAgain)))
	return err
}

// reachServers remembers the servers a command goes to, and gives what its agent is told: who else
// was there minutes ago. helper is the helper of the agent that runs the command, if one does.
func (s *Service) reachServers(ctx context.Context, t *txn, sess *sessionRow, proj *projectRow, helper string, servers []gen.ServerReached) (string, error) {
	now := s.now()
	if err := t.forgetServers(ctx, now); err != nil {
		return "", err
	}
	known, err := s.serverUses(ctx, t, now.Add(-serverKept))
	if err != nil {
		return "", err
	}
	var names []string
	for _, r := range servers[:min(len(servers), maxServers)] {
		name, ok := ServerName(r.Name)
		if !ok || slices.Contains(names, name) {
			continue
		}
		names = append(names, name)
		called, ok := ServerName(deref(r.Called, ""))
		if !ok || called == name {
			called = ""
		}
		var projectID any
		if proj != nil {
			projectID = proj.ID
		}
		if _, err := t.ExecContext(ctx, `INSERT INTO server_uses (server, session, called, project_id, first_used, last_used, times) VALUES (?,?,?,?,?,?,1)
			ON CONFLICT(server, session) DO UPDATE SET called = COALESCE(excluded.called, called), project_id = excluded.project_id,
			last_used = excluded.last_used, times = times + 1`, name, sess.ID, emptyNull(called), projectID, ts(now), ts(now)); err != nil {
			return "", err
		}
	}
	if proj == nil || !proj.ServerWatch {
		return "", nil
	}
	who := sess.ID
	if helper != "" {
		who += "/" + clip(helper, 80)
	}
	var lines, about []string
	for _, name := range names {
		if proj.ignoresServer(name) {
			continue
		}
		mine, sure := fullName(name, known)
		others := map[string]bool{}
		for _, u := range known {
			if now.Sub(u.last) > serverRecent {
				break
			}
			if u.projectID == "" || u.projectID == proj.ID || u.archived || others[u.projectID] || u.session == sess.ID {
				continue
			}
			if ofItsNetwork(name) && u.host != sess.Host {
				continue
			}
			if theirs, certain := fullName(u.server, known); !sure || !certain || !sameServer(mine, theirs) {
				continue
			}
			others[u.projectID] = true
			res, err := t.ExecContext(ctx, `INSERT INTO server_warnings (who, server, project_id, at) VALUES (?,?,?,?) ON CONFLICT DO NOTHING`,
				who, name, u.projectID, ts(now))
			if err != nil {
				return "", err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				continue // said already
			}
			about = append(about, name)
			lines = append(lines, fmt.Sprintf("The project %q (%s) works on %s too: its %s session was there %s.",
				u.project.Name, u.project.Handle, name, agentName(u.agent), agoWords(now.Sub(u.last))))
		}
	}
	if len(lines) == 0 {
		return "", nil
	}
	return "[AIPM] " + strings.Join(lines, "\n") + fmt.Sprintf("\nIf you change something there that others may depend on, look first at who is on it and what is open about it: "+
		"the aipm ground tool, or: aipm ground %s", about[0]), nil
}

func agoWords(d time.Duration) string {
	switch m := int(d.Minutes()); {
	case m < 1:
		return "just now"
	case m < 2:
		return "a minute ago"
	default:
		return fmt.Sprintf("%d minutes ago", m)
	}
}

// saidLater keeps what an agent is to be told for its next step, where its hook before a command
// cannot tell it anything (Antigravity).
func (t *txn) saidLater(ctx context.Context, session, text string) error {
	_, err := t.ExecContext(ctx, `UPDATE sessions SET say_next = CASE WHEN COALESCE(say_next, '') = '' THEN ? ELSE say_next || char(10) || ? END WHERE id = ?`, text, text, session)
	return err
}

// dropSaidLater ends the turn for what the agent was to be told in it: by the next one the times in
// it are wrong. It is said again at the next command to that server.
func (t *txn) dropSaidLater(ctx context.Context, session string) error {
	text, err := t.takeSaidLater(ctx, session)
	if err != nil || text == "" {
		return err
	}
	_, err = t.ExecContext(ctx, `DELETE FROM server_warnings WHERE who = ? OR substr(who, 1, ?) = ?`, session, len(session)+1, session+"/")
	return err
}

func (t *txn) takeSaidLater(ctx context.Context, session string) (string, error) {
	var text sql.NullString
	if err := t.QueryRowContext(ctx, `SELECT say_next FROM sessions WHERE id = ?`, session).Scan(&text); err != nil || text.String == "" {
		return "", err
	}
	_, err := t.ExecContext(ctx, `UPDATE sessions SET say_next = NULL WHERE id = ?`, session)
	return text.String, err
}

// ---- what the human sets ----

func (p *projectRow) ignoresServer(name string) bool {
	return slices.ContainsFunc(p.ServersIgnored, func(v string) bool { return sameServer(v, name) })
}

// watchServers changes whether a project's agents are warned, and about what.
func (p *projectRow) watchServers(in gen.ServerWatchPatch) (string, error) {
	summary := ""
	if in.Ignore != nil {
		name, ok := ServerName(strings.TrimSpace(*in.Ignore))
		if !ok {
			return "", errBad("%q is not the name of a server", clip(*in.Ignore, 60))
		}
		if len(p.ServersIgnored) >= 100 {
			return "", errBad("more than 100 servers to leave out: switch the warning off for this project instead")
		}
		if !slices.Contains(p.ServersIgnored, name) {
			p.ServersIgnored = append(p.ServersIgnored, name)
		}
		summary = fmt.Sprintf("Agents of %s are not warned about %s any more", p.label(), name)
	}
	if in.Heed != nil {
		name, _ := ServerName(strings.TrimSpace(*in.Heed))
		p.ServersIgnored = slices.DeleteFunc(p.ServersIgnored, func(v string) bool { return v == name })
		summary = fmt.Sprintf("Agents of %s are warned about %s again", p.label(), clip(name, 60))
	}
	if in.Enabled != nil {
		p.ServerWatch = *in.Enabled
		summary = fmt.Sprintf("Agents of %s are warned when another project works on the same server", p.label())
		if !p.ServerWatch {
			summary = fmt.Sprintf("Agents of %s are not warned about shared servers", p.label())
		}
	}
	return summary, nil
}

// ---- who is where ----

// ListServers says who was on which server in the last week: on every one, or on the one named,
// then with what names it.
func (s *Service) ListServers(ctx context.Context, asked string) ([]gen.ServerGround, error) {
	name := ""
	if strings.TrimSpace(asked) != "" {
		ok := false
		if name, ok = ServerName(strings.TrimSpace(asked)); !ok {
			return nil, errBad("%q is not the name of a server", clip(asked, 60))
		}
	}
	uses, err := s.serverUses(ctx, s.db, s.now().Add(-serverKept))
	if err != nil {
		return nil, err
	}
	full := fullNames(uses)
	out := []gen.ServerGround{}
	at := map[string]int{}
	for _, u := range uses {
		server := full[u.server]
		if name != "" && !sameServer(name, server) && name != u.called {
			continue
		}
		i, ok := at[server]
		if !ok {
			i = len(out)
			at[server] = i
			out = append(out, gen.ServerGround{Server: server, Uses: []gen.ServerUse{}, LivesHere: []gen.ProjectName{}, Mentions: []gen.ServerMention{}})
		}
		g := &out[i]
		if g.Called == nil && u.called != "" {
			g.Called = &u.called
		}
		use := gen.ServerUse{Agent: gen.AgentKind(u.agent), State: gen.SessionState(u.state), FirstUsed: u.first, LastUsed: u.last, Times: u.times,
			Session: &u.session, Host: emptyPtr(u.host)}
		if u.projectID != "" && u.project.Handle != "" {
			use.Project, use.Name = &u.project.Handle, &u.project.Name
		}
		g.Uses = append(g.Uses, use)
	}
	if name == "" {
		return out, nil
	}
	if len(out) == 0 {
		out = append(out, gen.ServerGround{Server: name, Uses: []gen.ServerUse{}, LivesHere: []gen.ProjectName{}, Mentions: []gen.ServerMention{}})
	}
	projects, err := s.allProjects(ctx, s.db, false)
	if err != nil {
		return nil, err
	}
	for i := range out {
		for _, p := range projects {
			if sameServer(p.Host, out[i].Server) {
				out[i].LivesHere = append(out[i].LivesHere, gen.ProjectName{Handle: p.Handle, Name: oneLine(p.Name, 80)})
			}
		}
		if out[i].Mentions, err = s.serverMentions(ctx, s.db, out[i].Server, deref(out[i].Called, ""), name); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// fullName is the name a server is known by: a short name counts for the full one that begins with
// it. When several do, nobody knows which one it is, and sure is false.
func fullName(name string, uses []serverUse) (full string, sure bool) {
	if !bareName(name) {
		return name, true
	}
	full = name
	for _, u := range uses {
		if u.server == name || u.server == full || !sameServer(name, u.server) {
			continue
		}
		if full != name {
			return name, false
		}
		full = u.server
	}
	return full, true
}

func fullNames(uses []serverUse) map[string]string {
	out := map[string]string{}
	for _, u := range uses {
		if _, ok := out[u.server]; !ok {
			out[u.server], _ = fullName(u.server, uses)
		}
	}
	return out
}

var hostWordRe = regexp.MustCompile(`[a-z0-9][a-z0-9._:-]*`)

// namesServer says whether a text names a server: by its full name, by the name that was asked for
// or that agents use, or by its short name when that is no everyday word such as "web".
func namesServer(text, server string, others ...string) bool {
	for _, word := range hostWordRe.FindAllString(strings.ToLower(text), -1) {
		word = strings.TrimRight(word, "._:-")
		if word == server || slices.Contains(others, word) {
			return true
		}
		if sameServer(word, server) && (!bareName(word) || strings.ContainsAny(word, "0123456789-") || len(word) > 5) {
			return true
		}
	}
	return false
}

// serverMentions lists the open work of any project that names a server.
func (s *Service) serverMentions(ctx context.Context, db q, server string, others ...string) ([]gen.ServerMention, error) {
	others = slices.DeleteFunc(others, func(v string) bool { return v == "" })
	rows, err := db.QueryContext(ctx, `SELECT * FROM (
		SELECT 'todo' AS kind, t.code, t.title, t.title || ' ' || t.notes AS said, CASE WHEN t.done_at IS NULL THEN 'open' ELSE 'resting' END AS status, p.handle, p.name, t.updated_at AS at
		  FROM todos t JOIN projects p ON p.id = t.project_id
		  WHERE p.archived = 0 AND (t.done_at IS NULL OR (t.recur_every IS NOT NULL AND t.not_needed = 0))
		UNION ALL
		SELECT 'item', i.path, i.title, i.title || ' ' || COALESCE(i.summary, '') || ' ' || COALESCE(i.note, ''), i.status, p.handle, p.name, i.updated_at
		  FROM items i JOIN plans pl ON pl.id = i.plan_id JOIN projects p ON p.id = pl.project_id
		  WHERE p.archived = 0 AND `+livePlans+` AND i.status NOT IN (?, ?)
		UNION ALL
		SELECT 'decision', d.code, d.question, d.question || ' ' || COALESCE(d.context, ''), d.status, p.handle, p.name, d.created_at
		  FROM decisions d JOIN projects p ON p.id = d.project_id WHERE p.archived = 0 AND d.status = 'open'
	  ) ORDER BY at DESC`, stDone, stSkipped)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []gen.ServerMention{}
	for rows.Next() && len(out) < maxMentions {
		var m gen.ServerMention
		var said, at string
		if err := rows.Scan(&m.Kind, &m.Code, &m.Title, &said, &m.Status, &m.Project, &m.Name, &at); err != nil {
			return nil, err
		}
		if namesServer(said, server, others...) {
			m.Name, m.Title = oneLine(m.Name, 80), oneLine(m.Title, 200)
			out = append(out, m)
		}
	}
	return out, rows.Err()
}

// sharedServers are the servers that a project and others used in the last day.
func (s *Service) sharedServers(ctx context.Context, db q, p *projectRow) ([]gen.SharedServer, error) {
	uses, err := s.serverUses(ctx, db, s.now().Add(-serverDay))
	if err != nil {
		return nil, err
	}
	full := fullNames(uses)
	now := s.now()
	out := []gen.SharedServer{}
	at := map[string]int{}
	from := map[string][]string{} // the machines this project's agents went there from
	for _, u := range uses {
		if server := full[u.server]; u.projectID == p.ID && !p.ignoresServer(server) {
			from[server] = append(from[server], u.host)
			if _, ok := at[server]; !ok {
				at[server] = len(out)
				out = append(out, gen.SharedServer{Server: server, Called: emptyPtr(u.called), With: []gen.SharedWith{}})
			}
		}
	}
	for _, u := range uses {
		server := full[u.server]
		i, ok := at[server]
		if !ok || u.projectID == p.ID || u.project.Handle == "" || u.archived || ofItsNetwork(server) && !slices.Contains(from[server], u.host) {
			continue
		}
		// Working on this server, that is: hours after its last visit an agent works elsewhere.
		working := u.state == sessWorking && now.Sub(u.last) <= serverRecent
		with := &out[i].With
		if j := slices.IndexFunc(*with, func(w gen.SharedWith) bool { return w.Project == u.project.Handle }); j >= 0 {
			(*with)[j].Working = (*with)[j].Working || working
			continue
		}
		*with = append(*with, gen.SharedWith{Project: u.project.Handle, Name: u.project.Name, LastUsed: u.last, Working: working})
	}
	return slices.DeleteFunc(out, func(v gen.SharedServer) bool { return len(v.With) == 0 }), nil
}

func ignoredJSON(list []string) string {
	raw, _ := json.Marshal(list)
	return string(raw)
}
