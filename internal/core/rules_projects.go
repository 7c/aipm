package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"path"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/7c/aipm/internal/api/gen"
)

// Where each project stands with the house rules: what holds there, whether its repository has
// it, and which of its sessions know it.

const maxRulesFiles = 20

// keepRulesFiles remembers what an agent's machine said about the files of the repository. It is
// shown to the human and other agents hear of it, so it has to look like what it should be.
func (s *Service) keepRulesFiles(ctx context.Context, t *txn, proj *projectRow, files []gen.RulesFile) error {
	if proj == nil {
		return nil
	}
	if len(files) > maxRulesFiles {
		return errBad("more than %d files of instructions", maxRulesFiles)
	}
	own := []gen.RulesFile{}
	for _, f := range files {
		if deref(f.MachineWide, false) {
			continue
		}
		hidden := func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) }
		if f.Path == "" || len(f.Path) > 200 || path.IsAbs(f.Path) || path.Clean(f.Path) != f.Path || strings.ContainsFunc(f.Path, hidden) {
			return errBad("%q is not the path of a file in the project", clip(f.Path, 60))
		}
		if _, err := readStamps(f.Rules); err != nil {
			return err
		}
		if f.Rules == nil {
			f.Rules = []string{}
		}
		own = append(own, gen.RulesFile{Path: f.Path, Version: max(f.Version, 0), Rules: f.Rules})
	}
	raw, _ := json.Marshal(own)
	if string(raw) == proj.RulesFiles {
		return nil // what is known already is not news
	}
	proj.RulesFiles, proj.RulesFilesAt = string(raw), ptr(s.now())
	_, err := t.ExecContext(ctx, `UPDATE projects SET rules_files = ?, rules_files_at = ? WHERE id = ?`, proj.RulesFiles, ts(*proj.RulesFilesAt), proj.ID)
	return err
}

func (p *projectRow) rulesFiles() []gen.RulesFile {
	out := []gen.RulesFile{}
	_ = json.Unmarshal([]byte(p.RulesFiles), &out)
	return out
}

// allRulesOf are the rules that hold in a project for at least one agent, whether that agent has
// worked there yet or not.
func allRulesOf(b ruleBook, p *projectRow) ruleSet {
	out := ruleSet{}
	for _, agent := range []gen.AgentKind{gen.Claude, gen.Codex, gen.Antigravity} {
		maps.Copy(out, setOf(effectiveRules(b, p, string(agent))))
	}
	return out
}

// rulesStanding says how a project stands.
func (s *Service) rulesStanding(ctx context.Context, db q, b ruleBook, p *projectRow) (gen.RulesStanding, error) {
	if p == nil {
		return gen.RulesStanding{State: gen.RulesStandingStateNone, Kept: gen.RulesKeptBoard}, nil
	}
	out := gen.RulesStanding{Project: p.Handle, Name: p.Name, Kept: p.RulesKept, Version: b.Version, State: gen.RulesStandingStateCurrent}
	shared, applies := effectiveRules(b, p, ""), allRulesOf(b, p)
	out.Rules = len(applies)

	// What the repository has: the oldest block counts, and a file without one is behind too.
	var blocks, outdated int
	oldest := 0
	for _, f := range p.rulesFiles() {
		has, _ := readStamps(f.Rules)
		if f.Version > 0 {
			blocks++
			if oldest == 0 || f.Version < oldest {
				oldest = f.Version
			}
		}
		// A block without a rule in it is one that somebody edited.
		if f.Version == 0 || len(has) == 0 || !has.same(setOf(shared)) {
			outdated++
		}
	}
	switch {
	case p.RulesKept == gen.RulesKeptRepository:
		out.Version = oldest
		switch {
		case blocks == 0 && len(shared) > 0:
			out.State = gen.RulesStandingStateMissing
		case blocks > 0 && outdated > 0:
			out.State = gen.RulesStandingStateBehind
		case len(applies) == 0:
			out.State = gen.RulesStandingStateNone
		}
	case blocks > 0:
		out.State, out.Version = gen.RulesStandingStateLeftover, oldest
	case len(applies) == 0:
		out.State = gen.RulesStandingStateNone
	}

	knows, err := s.whoKnowsTheRules(ctx, db, p, b)
	if err != nil {
		return out, err
	}
	for _, k := range knows {
		out.Sessions++
		if k.all {
			out.SessionsCurrent++
		}
	}
	if askToSync(out) != "" {
		var asked int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE project_id = ? AND kind = ? AND body = ? AND status != 'acked'`,
			p.ID, kindNote, syncAsked).Scan(&asked); err != nil {
			return out, err
		}
		if asked > 0 {
			out.Told = ptr(true)
		}
	}
	return out, nil
}

// ListRulesByProject is where every project stands, those that need something first.
func (s *Service) ListRulesByProject(ctx context.Context) ([]gen.RulesStanding, error) {
	b, err := s.rulesNow(ctx, s.db)
	if err != nil {
		return nil, err
	}
	projects, err := s.allProjects(ctx, s.db, false)
	if err != nil {
		return nil, err
	}
	out := make([]gen.RulesStanding, 0, len(projects))
	for _, p := range projects {
		st, err := s.rulesStanding(ctx, s.db, b, p)
		if err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	rank := func(st gen.RulesStanding) int {
		switch {
		case askToSync(st) != "":
			return 0
		case st.SessionsCurrent < st.Sessions:
			return 1
		case st.State == gen.RulesStandingStateNone:
			return 3
		}
		return 2
	}
	sort.SliceStable(out, func(i, j int) bool {
		if a, b := rank(out[i]), rank(out[j]); a != b {
			return a < b
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

func (s *Service) buildProjectRules(ctx context.Context, db q, p *projectRow) (gen.ProjectRules, error) {
	out := gen.ProjectRules{Rules: []gen.ProjectRule{}, Files: p.rulesFiles(), FilesSeenAt: p.RulesFilesAt, Agents: []gen.AgentKind{}}
	b, err := s.rulesNow(ctx, db)
	if err != nil {
		return out, err
	}
	all, err := s.agentsOf(ctx, db)
	if err != nil {
		return out, err
	}
	for _, a := range all[p.ID] {
		out.Agents = append(out.Agents, gen.AgentKind(a))
	}
	out.Version = b.Version
	if out.Standing, err = s.rulesStanding(ctx, db, b, p); err != nil {
		return out, err
	}
	applies := allRulesOf(b, p)
	for _, r := range b.Rules {
		_, ok := applies[r.Code]
		out.Rules = append(out.Rules, gen.ProjectRule{Rule: r, Applies: ok, LeftOut: slices.Contains(p.RulesLeftOut, r.Code)})
	}
	return out, nil
}

// GetProjectRules returns the house rules as they hold in one project.
func (s *Service) GetProjectRules(ctx context.Context, ref string) (gen.ProjectRules, error) {
	p, err := s.projectByRef(ctx, s.db, ref)
	if err != nil {
		return gen.ProjectRules{}, err
	}
	return s.buildProjectRules(ctx, s.db, p)
}

// syncAsked is what the human's request to write the rules into the files reads on the board.
const syncAsked = "Bring the house rules in this project's repository up to date"

// askForSync asks a project's agents to write the files, unless they were asked and have not
// done it yet. It says whether it asked.
func (s *Service) askForSync(ctx context.Context, t *txn, b ruleBook, p *projectRow) (bool, error) {
	st, err := s.rulesStanding(ctx, t, b, p)
	if err != nil || askToSync(st) == "" || deref(st.Told, false) {
		return false, err
	}
	text := fmt.Sprintf("[AIPM] The human asks for project %s: %s. %s", p.label(), strings.ToLower(syncAsked[:1])+syncAsked[1:], syncRules)
	_, err = s.createMessage(ctx, t, p, kindNote, "", "", syncAsked, text, "")
	return err == nil, err
}

// syncIsDone ends the request to write the files when there is nothing left to write: somebody did
// it, or the human changed their mind.
func (s *Service) syncIsDone(ctx context.Context, t *txn, p *projectRow) error {
	b, err := s.rulesNow(ctx, t)
	if err != nil {
		return err
	}
	st, err := s.rulesStanding(ctx, t, b, p)
	if err != nil || askToSync(st) != "" {
		return err
	}
	_, err = t.ExecContext(ctx, `UPDATE messages SET status = 'acked', acked_at = ? WHERE project_id = ? AND kind = ? AND body = ? AND status != 'acked'`,
		ts(s.now()), p.ID, kindNote, syncAsked)
	return err
}

// TellRules asks the agents of projects whose repository is behind to bring it up to date: of
// all of them, or of those named (human action).
func (s *Service) TellRules(ctx context.Context, refs []string) ([]string, error) {
	told := []string{}
	err := s.write(ctx, func(t *txn) error {
		b, err := s.rulesNow(ctx, t)
		if err != nil {
			return err
		}
		var projects []*projectRow
		if len(refs) == 0 {
			if projects, err = s.allProjects(ctx, t, false); err != nil {
				return err
			}
		}
		for _, ref := range refs {
			p, err := s.projectByRef(ctx, t, ref)
			if err != nil {
				return err
			}
			projects = append(projects, p)
		}
		for _, p := range projects {
			asked, err := s.askForSync(ctx, t, b, p)
			if err != nil {
				return err
			}
			if asked {
				told = append(told, p.Handle)
			}
		}
		return nil
	})
	return told, err
}

// PatchProjectRules changes where a project keeps the house rules, or leaves one out (human action).
func (s *Service) PatchProjectRules(ctx context.Context, ref string, in gen.ProjectRulesPatch) (gen.ProjectRules, error) {
	var out gen.ProjectRules
	err := s.write(ctx, func(t *txn) error {
		p, err := s.projectByRef(ctx, t, ref)
		if err != nil {
			return err
		}
		b, err := s.rulesNow(ctx, t)
		if err != nil {
			return err
		}
		var said []string
		if in.Kept != nil && *in.Kept != p.RulesKept {
			switch *in.Kept {
			case gen.RulesKeptRepository:
				said = append(said, "kept in the repository from now on")
			case gen.RulesKeptBoard:
				said = append(said, "kept on the board only from now on")
			default:
				return errBad("rules are kept on the board or in the repository, not %q", *in.Kept)
			}
			p.RulesKept = *in.Kept
		}
		name := func(code string) (string, error) {
			code = strings.ToUpper(strings.TrimSpace(code))
			if r := b.find(code); r == nil {
				return code, errNotFound("there is no house rule %s", clip(code, 20))
			}
			return code, nil
		}
		if in.LeaveOut != nil {
			code, err := name(*in.LeaveOut)
			if err != nil {
				return err
			}
			if !slices.Contains(p.RulesLeftOut, code) {
				p.RulesLeftOut = append(p.RulesLeftOut, code)
				said = append(said, fmt.Sprintf("%s (%s) does not apply here", b.find(code).Title, code))
			}
		}
		if in.TakeIn != nil {
			code, err := name(*in.TakeIn)
			if err != nil {
				return err
			}
			if at := slices.Index(p.RulesLeftOut, code); at >= 0 {
				was := *p
				p.RulesLeftOut = slices.Delete(slices.Clone(p.RulesLeftOut), at, at+1)
				if err := rulesFitIn(p, b, b, &was); err != nil {
					return err
				}
				said = append(said, fmt.Sprintf("%s (%s) applies here again", b.find(code).Title, code))
			}
		}
		if len(said) > 0 {
			raw, _ := json.Marshal(p.RulesLeftOut)
			if _, err := t.ExecContext(ctx, `UPDATE projects SET rules_kept = ?, rules_left_out = ?, updated_at = ? WHERE id = ?`,
				string(p.RulesKept), string(raw), ts(s.now()), p.ID); err != nil {
				return err
			}
			if err := t.emit(ctx, evt{Type: "rules.project", Project: p, Actor: ownerHuman,
				Summary: fmt.Sprintf("House rules of %s: %s", p.label(), strings.Join(said, "; "))}); err != nil {
				return err
			}
			// Only an agent can write the files; it is asked at once, as the human just wanted it.
			if in.Kept != nil {
				if _, err := s.askForSync(ctx, t, b, p); err != nil {
					return err
				}
				if err := s.syncIsDone(ctx, t, p); err != nil {
					return err
				}
			}
		}
		out, err = s.buildProjectRules(ctx, t, p)
		return err
	})
	return out, err
}

// ReportRulesFiles takes what an agent's machine wrote into the files of the repository.
func (s *Service) ReportRulesFiles(ctx context.Context, ref string, files []gen.RulesFile, by Caller) (gen.ProjectRules, error) {
	var out gen.ProjectRules
	err := s.write(ctx, func(t *txn) error {
		p, err := s.projectByRef(ctx, t, ref)
		if err != nil {
			return err
		}
		if err := s.touchSession(ctx, t, by.Session, p); err != nil {
			return err
		}
		before := p.RulesFiles
		if err := s.keepRulesFiles(ctx, t, p, files); err != nil {
			return err
		}
		if err := s.syncIsDone(ctx, t, p); err != nil {
			return err
		}
		if out, err = s.buildProjectRules(ctx, t, p); err != nil || p.RulesFiles == before {
			return err
		}
		what := "the block was taken out of the repository"
		for _, f := range out.Files {
			if f.Version > 0 {
				what = fmt.Sprintf("version %d is in %s", f.Version, f.Path)
			}
		}
		return t.emit(ctx, evt{Type: "rules.written", Project: p, Session: sessionField(by.Session), Actor: by.Name(),
			Summary: fmt.Sprintf("House rules of %s: %s", p.label(), what)})
	})
	return out, err
}

// ---- what could be a rule ----

const (
	suggestionScan   = 1000 // the latest answers and notes looked at
	maxSuggestions   = 5
	noteInProjects   = 3
	answerInProjects = 2
	// "go on" said in every project is no rule.
	noteMinWords = 4
)

func words(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
}

func suggestionID(kind gen.RuleSuggestionKind, text string) string {
	sum := sha256.Sum256([]byte(string(kind) + " " + strings.Join(words(text), " ")))
	return hex.EncodeToString(sum[:6])
}

// ListRuleSuggestions finds what the human said in several projects: the same instruction, or the
// same answer to the same question (human only).
func (s *Service) ListRuleSuggestions(ctx context.Context) ([]gen.RuleSuggestion, error) {
	out := []gen.RuleSuggestion{}
	b, err := s.rulesNow(ctx, s.db)
	if err != nil {
		return out, err
	}
	dismissed, err := s.dismissedSuggestions(ctx, s.db)
	if err != nil {
		return out, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT * FROM (
		SELECT 'note' AS kind, m.body AS said, '' AS question, p.handle, p.name, m.created_at AS at
		  FROM messages m JOIN projects p ON p.id = m.project_id WHERE m.kind = 'note' AND m.body != ? AND p.archived = 0
		UNION ALL
		SELECT 'answer', TRIM(COALESCE((SELECT json_extract(o.value, '$.label') FROM json_each(d.options) o
		    WHERE json_extract(o.value, '$.key') = d.answer_option), '') || CASE WHEN COALESCE(d.answer_option, '') != '' AND COALESCE(d.answer_text, '') != '' THEN ': ' ELSE '' END || COALESCE(d.answer_text, '')),
		    d.question, p.handle, p.name, d.answered_at
		  FROM decisions d JOIN projects p ON p.id = d.project_id
		  WHERE d.status = 'answered' AND COALESCE(d.answered_by, 'human') = 'human' AND p.archived = 0
	  ) ORDER BY at DESC LIMIT ?`, syncAsked, suggestionScan)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	type found struct {
		gen.RuleSuggestion
		about map[string]bool
		key   string
	}
	var all []*found
	for rows.Next() {
		var kind, said, question, handle, name, at string
		if err := rows.Scan(&kind, &said, &question, &handle, &name, &at); err != nil {
			return out, err
		}
		key := kind + " " + strings.Join(words(said), " ")
		if len(words(said)) == 0 || (kind == "note" && len(words(said)) < noteMinWords) {
			continue
		}
		about := titleWords(question)
		var group *found
		for _, f := range all {
			if f.key == key && (kind == "note" || sameRequest(about, f.about)) {
				group = f
				break
			}
		}
		if group == nil {
			group = &found{key: key, about: about, RuleSuggestion: gen.RuleSuggestion{Kind: gen.RuleSuggestionKind(kind), Text: said,
				Title: clip(question, maxRuleTitle-1), Projects: []gen.ProjectName{}}}
			group.Id = suggestionID(group.Kind, question+" "+said)
			if kind == "note" {
				group.Title, group.Id = clip(said, maxRuleTitle-1), suggestionID(group.Kind, said)
			}
			all = append(all, group)
		}
		here := gen.ProjectName{Handle: handle, Name: name}
		if !slices.Contains(group.Projects, here) {
			group.Projects = append(group.Projects, here)
		}
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	isRule := func(text string) bool {
		want := strings.Join(words(text), " ")
		return slices.ContainsFunc(b.Rules, func(r gen.HouseRule) bool {
			return strings.Contains(" "+strings.Join(words(r.Title), " ")+" | "+strings.Join(words(r.Text), " ")+" ", " "+want+" ")
		})
	}
	for _, f := range all {
		needs := noteInProjects
		if f.Kind == gen.RuleSuggestionKindAnswer {
			needs = answerInProjects
		}
		if len(f.Projects) >= needs && !slices.Contains(dismissed, f.Id) && !isRule(f.Text) {
			out = append(out, f.RuleSuggestion)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return len(out[i].Projects) > len(out[j].Projects) })
	return out[:min(len(out), maxSuggestions)], nil
}

func (s *Service) dismissedSuggestions(ctx context.Context, db q) ([]string, error) {
	raw, err := s.setting(ctx, db, "rule_suggestions_dismissed", "[]")
	var out []string
	_ = json.Unmarshal([]byte(raw), &out)
	return out, err
}

// DismissRuleSuggestion keeps a suggestion from coming back (human action).
func (s *Service) DismissRuleSuggestion(ctx context.Context, id string) error {
	if raw, err := hex.DecodeString(id); err != nil || len(raw) != 6 {
		return errBad("%q is not a suggestion", clip(id, 40))
	}
	return s.write(ctx, func(t *txn) error {
		ids, err := s.dismissedSuggestions(ctx, t)
		if err != nil || slices.Contains(ids, id) {
			return err
		}
		raw, _ := json.Marshal(append(ids, id))
		_, err = t.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES ('rule_suggestions_dismissed', ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value`, string(raw))
		return err
	})
}
