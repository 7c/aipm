package core

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// The version map says which AIPM the agents on each machine ran, day by day, and who is behind.
// Every hook call says the version of the aipm command behind it and of the files that command
// installed into the agent; the server keeps that for each machine, agent and day. A machine is
// one user on one host: AIPM is installed for a user, and two of them on a host may differ.

const (
	maxVersionDays = 90
	// versionsKept is how long the server keeps what a machine said it ran.
	versionsKept = 90 * 24 * time.Hour
	dayForm      = "2006-01-02"
)

// versionSaid writes down what an agent on a machine said it runs: one line for each day in UTC
// and each pair of versions, with the first and the last time it said so. A day of whoever looks
// at the map is found again from those two times.
func (t *txn) versionSaid(ctx context.Context, host, user, agent, tools, plugin string, now time.Time) error {
	_, err := t.ExecContext(ctx, `INSERT INTO version_days (host, user, agent, day, tools, plugin, first_at, last_at) VALUES (?,?,?,?,?,?,?,?)
		ON CONFLICT (host, user, agent, day, tools, plugin) DO UPDATE SET last_at = excluded.last_at`,
		host, user, agent, now.UTC().Format(dayForm), tools, plugin, ts(now), ts(now))
	return err
}

func (t *txn) forgetVersions(ctx context.Context, now time.Time) error {
	_, err := t.ExecContext(ctx, `DELETE FROM version_days WHERE day < ?`, now.Add(-versionsKept).UTC().Format(dayForm))
	return err
}

// versionSign is one line of the record: what a machine said it ran, from when to when on a day.
type versionSign struct {
	tools, plugin string
	first, last   time.Time
}

// VersionMap says for each machine and agent which AIPM it ran on each of these days, in days of
// 24 hours: the last one ends at until, or with the current day in UTC.
func (s *Service) VersionMap(ctx context.Context, until time.Time, days int) (gen.VersionMap, error) {
	if days < 1 || days > maxVersionDays {
		return gen.VersionMap{}, errBad("1 to %d days, not %d", maxVersionDays, days)
	}
	const day = 24 * time.Hour
	if until.IsZero() {
		until = s.now().UTC().Truncate(day).Add(day)
	}
	return s.VersionMapBetween(ctx, equalSteps(until, day, days))
}

// VersionMapBetween is the version map in days that the caller names by their edges, one more
// than there are days: where its clock is changed, a day of its own has 23 or 25 hours.
func (s *Service) VersionMapBetween(ctx context.Context, edges []time.Time) (gen.VersionMap, error) {
	var out gen.VersionMap
	const day = 24 * time.Hour
	edges, err := stepEdges(edges, maxVersionDays, 2*day, "day")
	if err != nil {
		return out, err
	}
	days := len(edges) - 1
	from, until := edges[0], edges[days]
	have := s.wanted()
	out = gen.VersionMap{From: from, Until: until, Days: days, Edges: edges, Server: s.Version, Newest: emptyPtr(have.have), Enough: emptyPtr(have.enough), Machines: []gen.VersionMachine{}}

	type machine struct{ host, user, agent string }
	// A line of a day in UTC may reach into the day before or after of whoever asks.
	rows, err := s.db.QueryContext(ctx, `SELECT host, user, agent, tools, plugin, first_at, last_at FROM version_days WHERE day >= ? AND day <= ? ORDER BY rowid`,
		from.Add(-day).Format(dayForm), until.Add(day).Format(dayForm))
	if err != nil {
		return out, err
	}
	signs := map[machine][]versionSign{}
	var order []machine
	for rows.Next() {
		var (
			m           machine
			sign        versionSign
			first, last string
		)
		if err := rows.Scan(&m.host, &m.user, &m.agent, &sign.tools, &sign.plugin, &first, &last); err != nil {
			rows.Close()
			return out, err
		}
		sign.first, sign.last = parseTS(first), parseTS(last)
		if !sign.first.Before(until) || sign.last.Before(from) {
			continue
		}
		if _, known := signs[m]; !known {
			order = append(order, m)
		}
		signs[m] = append(signs[m], sign)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}
	projects, err := s.projectsOn(ctx, from)
	if err != nil {
		return out, err
	}
	for _, m := range order {
		row := gen.VersionMachine{Host: m.host, User: m.user, Agent: gen.AgentKind(m.agent), Projects: projects[m.host+"\x00"+m.user+"\x00"+m.agent], Days: make([]gen.VersionDay, days)}
		if row.Projects == nil {
			row.Projects = []gen.VersionProject{}
		}
		var latest versionSign
		for _, sign := range signs[m] {
			if !sign.last.Before(latest.last) {
				latest = sign
			}
		}
		row.Tools, row.Plugin, row.LastAt = latest.tools, latest.plugin, latest.last
		row.Level = versionLevel(have, latest.tools, latest.plugin)
		_, shown := behindWords(have, m.agent, latest.tools, latest.plugin, true)
		row.Behind = emptyPtr(shown)
		for i := range row.Days {
			row.Days[i] = dayOf(signs[m], edges[i], edges[i+1], have)
		}
		out.Machines = append(out.Machines, row)
	}
	// Those that are behind first, the furthest at the top; then who gave a sign last.
	slices.SortStableFunc(out.Machines, func(a, b gen.VersionMachine) int {
		behind := func(m gen.VersionMachine) int {
			if m.Level > gen.VersionUpToDate {
				return -int(m.Level)
			}
			return 0
		}
		return cmp.Or(cmp.Compare(behind(a), behind(b)), b.LastAt.Compare(a.LastAt), cmp.Compare(a.Host, b.Host), cmp.Compare(a.Agent, b.Agent), cmp.Compare(a.User, b.User))
	})
	return out, nil
}

// dayOf is what a machine ran on one day, from start up to end: what it said last on that day,
// and what else before when it was updated that day.
func dayOf(signs []versionSign, start, end time.Time, have wanted) gen.VersionDay {
	var there []versionSign
	if !start.Before(end) {
		// A day without length: what the machine said at that moment is the day's beside it.
		return gen.VersionDay{Level: gen.VersionNoSign}
	}
	for _, sign := range signs {
		if sign.first.Before(end) && !sign.last.Before(start) {
			// Within the day: a line of a day in UTC may begin before it or go on after it.
			if sign.first.Before(start) {
				sign.first = start
			}
			if !sign.last.Before(end) {
				sign.last = end.Add(-time.Nanosecond)
			}
			there = append(there, sign)
		}
	}
	if len(there) == 0 {
		return gen.VersionDay{Level: gen.VersionNoSign}
	}
	slices.SortStableFunc(there, func(a, b versionSign) int { return cmp.Or(a.last.Compare(b.last), a.first.Compare(b.first)) })
	last := there[len(there)-1]
	out := gen.VersionDay{Level: versionLevel(have, last.tools, last.plugin), Tools: &last.tools, Plugin: &last.plugin}
	var before []string
	for _, sign := range there[:len(there)-1] {
		if sign.tools != last.tools && !slices.Contains(before, sign.tools) {
			before = append(before, sign.tools)
		}
	}
	if len(before) > 0 {
		out.Before = &before
	}
	return out
}

// machineNameMax is how much of a host's and of a user's name is kept: longer than any real one.
const machineNameMax = 100

// projectsOn names, for each machine and agent, the projects whose sessions gave a sign there
// since from, by name. Archived projects are left out.
func (s *Service) projectsOn(ctx context.Context, from time.Time) (map[string][]gen.VersionProject, error) {
	// Sessions are never removed, and every hook call waits while this is read: the time is part
	// of the question. Times are compared as text there, which is right from one whole second to
	// another, so it asks from the second before and the exact edge is held below.
	rows, err := s.db.QueryContext(ctx, `SELECT s.host, s.user, s.agent, s.last_seen, p.handle, p.name, COALESCE(p.theme, '')
		FROM sessions s JOIN projects p ON p.id = s.project_id WHERE s.hooked = 1 AND p.archived = 0 AND s.last_seen >= ?`,
		ts(from.Add(-time.Second).Truncate(time.Second)))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]gen.VersionProject{}
	for rows.Next() {
		var host, user, agent, seen, theme string
		var p gen.VersionProject
		if err := rows.Scan(&host, &user, &agent, &seen, &p.Handle, &p.Name, &theme); err != nil {
			return nil, err
		}
		key := host + "\x00" + user + "\x00" + agent
		if parseTS(seen).Before(from) || slices.ContainsFunc(out[key], func(known gen.VersionProject) bool { return known.Handle == p.Handle }) {
			continue
		}
		p.Theme = emptyPtr(theme)
		out[key] = append(out[key], p)
	}
	for key := range out {
		slices.SortStableFunc(out[key], func(a, b gen.VersionProject) int { return cmp.Compare(a.Name, b.Name) })
	}
	return out, rows.Err()
}
