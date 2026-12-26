package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/7c/aipm/internal/api/gen"
)

// House rules: what the human wants every agent to do, written once. Every save is a version that
// is kept for good. A rule has a code that is never used again, and remembers the version its words
// are from, so that one can say of an agent, or of a file, which rules it has.
//
// They are the human's own words, so AIPM may tell them to every session. No agent changes them.

const (
	maxRules     = 60
	maxRuleTitle = 120
	maxRuleText  = 2000
	maxRuleNote  = 200
	// What one agent is told at most. Claude Code and Codex keep about 10,000 characters of what a
	// hook adds at the start of a session, and the state of the project has to fit in there too.
	maxRulesTold = 6000
)

// ruleBook is one version of the house rules; version 0 is before there were any.
type ruleBook struct {
	Version      int
	Note         string
	SavedAt      *time.Time
	RestoredFrom *int
	Rules        []gen.HouseRule
}

func (b ruleBook) api() gen.HouseRules {
	return gen.HouseRules{Version: b.Version, Note: b.Note, SavedAt: b.SavedAt, Rules: b.Rules}
}

func (b ruleBook) find(code string) *gen.HouseRule {
	for i := range b.Rules {
		if b.Rules[i].Code == code {
			return &b.Rules[i]
		}
	}
	return nil
}

func scanRules(sc scanner) (ruleBook, error) {
	b := ruleBook{Rules: []gen.HouseRule{}}
	var saved, rules string
	var from sql.NullInt64
	if err := sc.Scan(&b.Version, &b.Note, &rules, &from, &saved); err != nil {
		return b, err
	}
	at := parseTS(saved)
	b.SavedAt = &at
	if from.Valid {
		b.RestoredFrom = ptr(int(from.Int64))
	}
	return b, json.Unmarshal([]byte(rules), &b.Rules)
}

const ruleCols = `version, note, rules, restored_from, saved_at`

// rulesNow is the newest version.
func (s *Service) rulesNow(ctx context.Context, db q) (ruleBook, error) {
	b, err := scanRules(db.QueryRowContext(ctx, `SELECT `+ruleCols+` FROM rule_versions ORDER BY version DESC LIMIT 1`))
	if errors.Is(err, sql.ErrNoRows) {
		return ruleBook{Rules: []gen.HouseRule{}}, nil
	}
	return b, err
}

func (s *Service) rulesOfVersion(ctx context.Context, db q, version int) (ruleBook, error) {
	b, err := scanRules(db.QueryRowContext(ctx, `SELECT `+ruleCols+` FROM rule_versions WHERE version = ?`, version))
	if errors.Is(err, sql.ErrNoRows) {
		return b, errNotFound("there is no version %d of the house rules", version)
	}
	return b, err
}

// GetRules returns the house rules; with an agent, those that hold for it in every folder.
func (s *Service) GetRules(ctx context.Context, agent string) (gen.HouseRules, error) {
	b, err := s.rulesNow(ctx, s.db)
	if err != nil {
		return b.api(), err
	}
	if agent != "" {
		if !gen.AgentKind(agent).Valid() {
			return b.api(), errBad("unknown agent %q", agent)
		}
		b.Rules = effectiveRules(b, nil, agent)
	}
	return b.api(), nil
}

// ListRuleVersions is the history, newest first, each version with what it did.
func (s *Service) ListRuleVersions(ctx context.Context) ([]gen.RulesVersion, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+ruleCols+` FROM rule_versions ORDER BY version`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []gen.RulesVersion{}
	var before ruleBook
	for rows.Next() {
		b, err := scanRules(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, gen.RulesVersion{Version: b.Version, Note: b.Note, SavedAt: *b.SavedAt, RestoredFrom: b.RestoredFrom,
			Rules: b.Rules, Changes: ruleChanges(before.Rules, b.Rules)})
		before = b
	}
	slices.Reverse(out)
	return out, rows.Err()
}

func sameScope(a, b gen.RuleScope) bool {
	return a.To == b.To && slices.Equal(deref(a.Values, nil), deref(b.Values, nil))
}

func sameWords(a, b gen.HouseRule) bool { return a.Title == b.Title && a.Text == b.Text }

// ruleChanges says what turns one list of rules into another: what is new or different in the
// order of the new list, then what is gone.
func ruleChanges(before, after []gen.HouseRule) []gen.RuleChange {
	out := []gen.RuleChange{}
	old := ruleBook{Rules: before}
	kept := map[string]bool{}
	for i := range after {
		r := after[i]
		was := old.find(r.Code)
		if r.Code == "" || was == nil {
			out = append(out, gen.RuleChange{Kind: gen.Added, Code: r.Code, Title: r.Title, After: &r})
			continue
		}
		kept[r.Code] = true
		if !sameWords(*was, r) || !sameScope(was.Scope, r.Scope) {
			out = append(out, gen.RuleChange{Kind: gen.Changed, Code: r.Code, Title: r.Title, Before: was, After: &r})
		}
	}
	for i := range before {
		if r := before[i]; !kept[r.Code] {
			out = append(out, gen.RuleChange{Kind: gen.Removed, Code: r.Code, Title: r.Title, Before: &r})
		}
	}
	return out
}

func ruleTitle(raw string) (string, error) {
	title := strings.Join(strings.Fields(raw), " ")
	switch {
	case title == "":
		return "", errBad("a rule needs a title: what is to be done, in a few words")
	case utf8.RuneCountInString(title) > maxRuleTitle:
		return "", errBad("the title %q is too long (at most %d characters); the rest goes into the text", clip(title, 40), maxRuleTitle)
	case bareCode.MatchString(title):
		return "", errBad("%q is a code, not a title: say what is to be done in a few words", title)
	}
	return title, nil
}

// ruleWords refuses what would not reach an agent as it was written: characters nobody sees, and
// HTML comments, which Claude Code cuts out of its files of instructions and AIPM marks its block with.
func ruleWords(title, text string) (string, error) {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	hidden := func(r rune) bool {
		return (unicode.IsControl(r) && r != '\n' && r != '\t') || unicode.Is(unicode.Bidi_Control, r)
	}
	switch {
	case utf8.RuneCountInString(text) > maxRuleText:
		return "", errBad("the text of %q is too long (at most %d characters)", title, maxRuleText)
	case strings.ContainsFunc(title+text, hidden):
		return "", errBad("the rule %q has characters that cannot be seen", title)
	case strings.Contains(title+text, "<!--") || strings.Contains(title+text, "-->"):
		return "", errBad("the rule %q has an HTML comment (<!-- … -->): agents do not see those", title)
	}
	return text, nil
}

func (s *Service) ruleScope(ctx context.Context, db q, title string, in *gen.RuleScope, was *gen.HouseRule) (gen.RuleScope, error) {
	none := []string{}
	if in == nil {
		if was != nil {
			return was.Scope, nil
		}
		return gen.RuleScope{To: gen.Everyone, Values: &none}, nil
	}
	if !in.To.Valid() {
		return *in, errBad("the rule %q is for %q; it can be for everyone, stacks, agents or projects", title, in.To)
	}
	values := none
	add := func(v string) {
		if !slices.Contains(values, v) {
			values = append(values, v)
		}
	}
	for _, raw := range deref(in.Values, none) {
		v := strings.ToLower(strings.TrimSpace(raw))
		switch in.To {
		case gen.Stacks:
			tag, err := normalizeStacks([]string{v})
			if err != nil {
				return *in, err
			}
			add(tag[0])
		case gen.Agents:
			if !gen.AgentKind(v).Valid() {
				return *in, errBad("the rule %q is for %q, which is no agent AIPM knows", title, raw)
			}
			add(v)
		case gen.Projects:
			p, err := s.projectByRef(ctx, db, v)
			switch {
			case err == nil:
				add(p.Handle)
			case isNotFound(err) && was != nil && slices.Contains(deref(was.Scope.Values, none), v):
				// The project was deleted since the rule was saved.
			case isNotFound(err):
				return *in, errBad("the rule %q is for project %q, which does not exist", title, raw)
			default:
				return *in, err
			}
		}
	}
	if in.To != gen.Everyone && len(values) == 0 {
		what := map[gen.RuleScopeTo]string{gen.Stacks: "a stack", gen.Agents: "an agent", gen.Projects: "a project that exists"}
		return *in, errBad("say for whom the rule %q is: it needs at least %s", title, what[in.To])
	}
	if len(values) > 50 {
		return *in, errBad("the rule %q names more than 50", title)
	}
	return gen.RuleScope{To: in.To, Values: &values}, nil
}

// rulesFromInput checks a list and makes rules of it. A new rule has no code yet.
func (s *Service) rulesFromInput(ctx context.Context, db q, now ruleBook, in []gen.HouseRuleInput) ([]gen.HouseRule, error) {
	if len(in) > maxRules {
		return nil, errBad("at most %d rules; %d are more than any agent follows", maxRules, len(in))
	}
	out := make([]gen.HouseRule, 0, len(in))
	codes, titles := map[string]bool{}, map[string]bool{}
	for _, r := range in {
		title, err := ruleTitle(r.Title)
		if err != nil {
			return nil, err
		}
		text, err := ruleWords(title, deref(r.Text, ""))
		if err != nil {
			return nil, err
		}
		code := strings.ToUpper(strings.TrimSpace(deref(r.Code, "")))
		var was *gen.HouseRule
		if code != "" {
			if was = now.find(code); was == nil {
				return nil, errBad("there is no rule %s in version %d; leave the code of a new rule empty", code, now.Version)
			}
			if codes[code] {
				return nil, errBad("the rule %s is in the list twice", code)
			}
			codes[code] = true
		}
		if key := strings.ToLower(title); titles[key] {
			return nil, errBad("%q is in the list twice", title)
		} else {
			titles[key] = true
		}
		scope, err := s.ruleScope(ctx, db, title, r.Scope, was)
		if err != nil {
			return nil, err
		}
		rule := gen.HouseRule{Code: code, Title: title, Text: text, Scope: scope}
		if was != nil && sameWords(*was, rule) {
			rule.ChangedIn = was.ChangedIn
		}
		out = append(out, rule)
	}
	return out, nil
}

// SaveRules makes the list the next version of the house rules, or says what that would do
// (human action).
func (s *Service) SaveRules(ctx context.Context, in gen.HouseRulesSave) (gen.HouseRulesSaved, error) {
	note := strings.Join(strings.Fields(deref(in.Note, "")), " ")
	if utf8.RuneCountInString(note) > maxRuleNote {
		return gen.HouseRulesSaved{}, errBad("the note is too long (at most %d characters)", maxRuleNote)
	}
	var out gen.HouseRulesSaved
	err := s.write(ctx, func(t *txn) error {
		now, err := s.rulesNow(ctx, t)
		if err != nil {
			return err
		}
		if in.BaseVersion != now.Version {
			return errConflict("the house rules are at version %d by now, and this list was made from version %d. Load them again, so that nothing is lost", now.Version, in.BaseVersion)
		}
		rules, err := s.rulesFromInput(ctx, t, now, in.Rules)
		if err != nil {
			return err
		}
		out, err = s.saveRules(ctx, t, now, rules, note, nil, deref(in.DryRun, false))
		return err
	})
	return out, err
}

// RestoreRules makes the rules of an earlier version the rules again (human action).
func (s *Service) RestoreRules(ctx context.Context, version int) (gen.HouseRulesSaved, error) {
	var out gen.HouseRulesSaved
	err := s.write(ctx, func(t *txn) error {
		now, err := s.rulesNow(ctx, t)
		if err != nil {
			return err
		}
		then, err := s.rulesOfVersion(ctx, t, version)
		if err != nil {
			return err
		}
		for i := range then.Rules {
			r := &then.Rules[i]
			// Otherwise it keeps the version its words are from: whoever has them has this rule.
			if is := now.find(r.Code); is != nil && sameWords(*is, *r) {
				r.ChangedIn = is.ChangedIn
			}
		}
		out, err = s.saveRules(ctx, t, now, then.Rules, fmt.Sprintf("Back to version %d", version), &version, false)
		return err
	})
	return out, err
}

func (s *Service) saveRules(ctx context.Context, t *txn, now ruleBook, rules []gen.HouseRule, note string, from *int, dry bool) (gen.HouseRulesSaved, error) {
	out := gen.HouseRulesSaved{HouseRules: now.api(), Changes: ruleChanges(now.Rules, rules), Warnings: ruleWarnings(rules),
		Reach: gen.RulesReach{Live: []gen.ProjectName{}, InRepository: []gen.ProjectName{}}}
	next := ruleBook{Version: now.Version + 1, Note: note, RestoredFrom: from, Rules: rules}
	sameOrder := len(rules) == len(now.Rules)
	for i := 0; sameOrder && i < len(rules); i++ {
		sameOrder = rules[i].Code == now.Rules[i].Code
	}
	changed := len(out.Changes) > 0 || !sameOrder
	seq := 0
	if changed {
		last, err := s.setting(ctx, t, "rule_seq", "0")
		if err != nil {
			return out, err
		}
		fmt.Sscan(last, &seq)
	}
	for i := range rules {
		r := &rules[i]
		if r.Code == "" {
			seq++
			r.Code = fmt.Sprintf("R%d", seq)
		}
		if r.ChangedIn == 0 {
			r.ChangedIn = next.Version
		}
	}
	if err := s.rulesFit(ctx, t, now, next); err != nil {
		return out, err
	}
	reach, err := s.rulesReach(ctx, t, now, next)
	if err != nil {
		return out, err
	}
	out.Reach = reach
	if dry || !changed {
		return out, nil
	}

	at := s.now()
	next.SavedAt = &at
	raw, _ := json.Marshal(rules)
	if _, err := t.ExecContext(ctx, `INSERT INTO rule_versions (version, note, rules, restored_from, saved_at) VALUES (?,?,?,?,?)`,
		next.Version, note, string(raw), from, ts(at)); err != nil {
		return out, err
	}
	if _, err := t.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES ('rule_seq', ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, fmt.Sprint(seq)); err != nil {
		return out, err
	}
	out.Saved, out.HouseRules, out.Changes = true, next.api(), ruleChanges(now.Rules, rules)
	words := changeWords(out.Changes)
	if from != nil {
		words = fmt.Sprintf("back to version %d", *from)
	}
	return out, t.emit(ctx, evt{Type: "rules.saved", Actor: ownerHuman, Summary: fmt.Sprintf("House rules, version %d: %s", next.Version, words),
		Data: map[string]any{"version": next.Version, "note": note}})
}

// changeWords says in one line what a version did.
func changeWords(changes []gen.RuleChange) string {
	if len(changes) == 0 {
		return "another order"
	}
	var parts []string
	for _, c := range changes {
		parts = append(parts, fmt.Sprintf("%s %s (%s)", c.Kind, c.Title, c.Code))
	}
	if len(parts) > 3 {
		parts = append(parts[:3], fmt.Sprintf("and %d more", len(changes)-3))
	}
	return strings.Join(parts, ", ")
}

// ---- who gets which rule ----

// effectiveRules are the rules that hold for an agent in a project. Without a project they are
// those of every folder. Without an agent they are those of the project whoever works in it: what
// its repository holds.
func effectiveRules(b ruleBook, proj *projectRow, agent string) []gen.HouseRule {
	out := []gen.HouseRule{}
	for _, r := range b.Rules {
		values := deref(r.Scope.Values, nil)
		fits := false
		switch r.Scope.To {
		case gen.Everyone:
			fits = true
		case gen.Agents:
			fits = agent != "" && slices.Contains(values, agent)
		case gen.Stacks:
			fits = proj != nil && slices.ContainsFunc(proj.Stacks, func(stack string) bool { return slices.Contains(values, stack) })
		case gen.Projects:
			fits = proj != nil && slices.Contains(values, proj.Handle)
		}
		if fits && (proj == nil || !slices.Contains(proj.RulesLeftOut, r.Code)) {
			out = append(out, r)
		}
	}
	return out
}

// ruleSet is which rules somebody has: codes with the version their words are from.
type ruleSet map[string]int

func setOf(rules []gen.HouseRule) ruleSet {
	out := ruleSet{}
	for _, r := range rules {
		out[r.Code] = r.ChangedIn
	}
	return out
}

func (a ruleSet) same(b ruleSet) bool {
	if len(a) != len(b) {
		return false
	}
	for code, v := range a {
		if b[code] != v {
			return false
		}
	}
	return true
}

var stampRe = regexp.MustCompile(`^(R[1-9][0-9]{0,5})@([1-9][0-9]{0,5})$`)

// Stamp is how a file says which rule it has, for example R3@7.
func Stamp(r gen.HouseRule) string { return fmt.Sprintf("%s@%d", r.Code, r.ChangedIn) }

func readStamps(stamps []string) (ruleSet, error) {
	out := ruleSet{}
	for _, v := range stamps {
		m := stampRe.FindStringSubmatch(v)
		if m == nil {
			return nil, errBad("%q does not say which rule it is; it looks like R3@7", clip(v, 40))
		}
		n := 0
		fmt.Sscan(m[2], &n)
		out[m[1]] = n
	}
	return out, nil
}

// agentsOf are the agents that worked in each project so far, by project id.
func (s *Service) agentsOf(ctx context.Context, db q) (map[string][]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT DISTINCT project_id, agent FROM sessions WHERE project_id IS NOT NULL ORDER BY agent`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var id, agent string
		if err := rows.Scan(&id, &agent); err != nil {
			return nil, err
		}
		if gen.AgentKind(agent).Valid() {
			out[id] = append(out[id], agent)
		}
	}
	return out, rows.Err()
}

// rulesFit refuses a version of which some agent would be told more than reaches it. Where that is
// so already, for what an agent said of its project, a version that makes it no longer is fine.
func (s *Service) rulesFit(ctx context.Context, db q, now, next ruleBook) error {
	projects, err := s.allProjects(ctx, db, false)
	if err != nil {
		return err
	}
	for _, p := range append([]*projectRow{nil}, projects...) {
		if err := rulesFitIn(p, now, next, p); err != nil {
			return err
		}
	}
	return nil
}

// rulesFitIn is rulesFit for one project, or for every folder; was is the project before.
func rulesFitIn(p *projectRow, now, next ruleBook, was *projectRow) error {
	for _, agent := range []gen.AgentKind{gen.Claude, gen.Codex, gen.Antigravity} {
		n := utf8.RuneCountInString(RuleList(effectiveRules(next, p, string(agent))))
		if n <= maxRulesTold || n <= utf8.RuneCountInString(RuleList(effectiveRules(now, was, string(agent)))) {
			continue
		}
		whose := "The rules for every project"
		if p != nil {
			whose = "The rules for " + p.label()
		}
		return errBad("%s are %d characters together, and only %d reach an agent at the start of a session. "+
			"Shorten some, or give them only to the projects that need them", whose, n, maxRulesTold)
	}
	return nil
}

// rulesReach says whose rules differ between two versions, and how many open sessions hear of that.
func (s *Service) rulesReach(ctx context.Context, db q, now, next ruleBook) (gen.RulesReach, error) {
	out := gen.RulesReach{Live: []gen.ProjectName{}, InRepository: []gen.ProjectName{}}
	projects, err := s.allProjects(ctx, db, false)
	if err != nil {
		return out, err
	}
	agents, err := s.agentsOf(ctx, db)
	if err != nil {
		return out, err
	}
	for _, p := range projects {
		differs := func(agent string) bool {
			return !setOf(effectiveRules(now, p, agent)).same(setOf(effectiveRules(next, p, agent)))
		}
		if slices.ContainsFunc(append([]string{""}, agents[p.ID]...), differs) {
			name := gen.ProjectName{Handle: p.Handle, Name: p.Name}
			if p.RulesKept == gen.RulesKeptRepository {
				out.InRepository = append(out.InRepository, name)
			} else {
				out.Live = append(out.Live, name)
			}
		}
		knows, err := s.whoKnowsTheRules(ctx, db, p, next)
		if err != nil {
			return out, err
		}
		for _, k := range knows {
			if !k.all && differs(k.agent) {
				out.Sessions++
			}
		}
	}
	return out, nil
}

// rulesTold is what a session was told of the house rules, or read in its files.
type rulesTold struct {
	Version int     `json:"v"`
	Rules   ruleSet `json:"rules"`
}

// knowsRules says of one open session whether it knows all the rules that hold for it.
type knowsRules struct {
	agent string
	all   bool
}

// whoKnowsTheRules says for every open session of a project whether it knows them as they are in b.
func (s *Service) whoKnowsTheRules(ctx context.Context, db q, p *projectRow, b ruleBook) ([]knowsRules, error) {
	rows, err := db.QueryContext(ctx, `SELECT agent, COALESCE(rules_told, '{}') FROM sessions WHERE project_id = ? AND state != 'ended'`, p.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []knowsRules
	for rows.Next() {
		var agent, raw string
		if err := rows.Scan(&agent, &raw); err != nil {
			return nil, err
		}
		var told rulesTold
		_ = json.Unmarshal([]byte(raw), &told)
		out = append(out, knowsRules{agent, told.Rules.same(setOf(effectiveRules(b, p, agent)))})
	}
	return out, rows.Err()
}
