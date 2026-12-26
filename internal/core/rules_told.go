package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/7c/aipm/internal/api/gen"
)

// Telling sessions the house rules: all of them at the start, unless a file of instructions that
// the agent reads has them, and later only what changed.

// projectWins is what an agent does when a house rule and the project's own file disagree (the
// human, 2026-12-25).
const projectWins = "Where one of them disagrees with the project's own instructions (AGENTS.md and the like), " +
	"go by the project's and ask the human which one holds, with the aipm decision_ask tool."

// syncRules is what brings the rules into the repository, or out of it.
const syncRules = "Call the aipm house_rules tool with action sync (or run: aipm rules sync) and commit the file it changes."

// ruleLine is one rule as an agent reads it, in a session and in a file.
func ruleLine(r gen.HouseRule) string {
	line := fmt.Sprintf("- %s (%s)", r.Title, r.Code)
	if r.Text == "" {
		return line
	}
	return line + ": " + strings.ReplaceAll(r.Text, "\n", "\n  ")
}

// RuleList is the rules as an agent reads them, in a session and in a file.
func RuleList(rules []gen.HouseRule) string {
	lines := make([]string, len(rules))
	for i, r := range rules {
		lines[i] = ruleLine(r)
	}
	return strings.Join(lines, "\n")
}

// toldLine is a line about one rule: in full, and by its title alone.
type toldLine struct{ full, title string }

func lineFor(r gen.HouseRule, before string) toldLine {
	title := fmt.Sprintf("- %s%s (%s)", before, r.Title, r.Code)
	return toldLine{full: strings.Replace(ruleLine(r), "- ", "- "+before, 1), title: title}
}

// withinReach puts the lines together so that they reach an agent. A version that is too long is
// refused when the human saves it, but what an agent says of its project's stacks can bring more
// rules into it than that. The words of those that do not fit are left out then, by name.
func withinReach(lines []toldLine) string {
	left := maxRulesTold + 20*len(lines) // for what stands before the titles
	for _, l := range lines {
		left -= utf8.RuneCountInString(l.title) + 1
	}
	out, cut := make([]string, 0, len(lines)+1), false
	for _, l := range lines {
		more := utf8.RuneCountInString(l.full) - utf8.RuneCountInString(l.title)
		if more > max(left, 0) {
			out, cut = append(out, l.title+" …"), true
			continue
		}
		left -= more
		out = append(out, l.full)
	}
	if cut {
		out = append(out, "Where a title ends in …, the words of the rule did not fit here: read them with the aipm house_rules tool (or: aipm rules).")
	}
	return strings.Join(out, "\n")
}

// rulesInFull tells every rule that holds.
func rulesInFull(b ruleBook, rules []gen.HouseRule) string {
	lines := make([]toldLine, len(rules))
	for i, r := range rules {
		lines[i] = lineFor(r, "")
	}
	return fmt.Sprintf("[AIPM] House rules, version %d: what the human wants every agent to do, in their words. Follow them. %s\n%s",
		b.Version, projectWins, withinReach(lines))
}

// rulesDifference tells what differs between what somebody has and what holds now; empty when
// nothing does.
func (s *Service) rulesDifference(ctx context.Context, db q, b ruleBook, has ruleSet, rules []gen.HouseRule) (string, error) {
	var lines []toldLine
	holds := setOf(rules)
	for _, r := range rules {
		switch v, ok := has[r.Code]; {
		case !ok:
			lines = append(lines, lineFor(r, "New: "))
		case v != r.ChangedIn:
			lines = append(lines, lineFor(r, "Changed, now: "))
		}
	}
	gone := make([]string, 0, len(has))
	for code := range has {
		if _, ok := holds[code]; !ok {
			gone = append(gone, code)
		}
	}
	slices.SortFunc(gone, func(a, b string) int { return len(a)*1000 + strings.Compare(a, b) - len(b)*1000 })
	for _, code := range gone {
		title, err := s.titleOfRule(ctx, db, b, code, has[code])
		if err != nil {
			return "", err
		}
		line := "- Does not apply here any more: " + title
		lines = append(lines, toldLine{full: line, title: line})
	}
	return withinReach(lines), nil
}

// titleOfRule names a rule that does not hold, by the words somebody has of it.
func (s *Service) titleOfRule(ctx context.Context, db q, b ruleBook, code string, version int) (string, error) {
	r := b.find(code)
	if r == nil {
		then, err := s.rulesOfVersion(ctx, db, version)
		if err != nil && !isNotFound(err) {
			return "", err
		}
		r = then.find(code)
	}
	if r == nil {
		return code, nil
	}
	return fmt.Sprintf("%s (%s)", r.Title, code), nil
}

func (t *txn) rulesWereTold(ctx context.Context, session string, b ruleBook, rules []gen.HouseRule) error {
	raw, _ := json.Marshal(rulesTold{Version: b.Version, Rules: setOf(rules)})
	_, err := t.ExecContext(ctx, `UPDATE sessions SET rules_told = ? WHERE id = ?`, string(raw), session)
	return err
}

// rulesAtStart is what a session is told of the house rules when it starts, resumes or was
// compacted, and what it is asked to do about the files. Files of instructions that the agent reads
// by itself are not repeated.
func (s *Service) rulesAtStart(ctx context.Context, t *txn, sess *sessionRow, proj *projectRow, files *[]gen.RulesFile) (text, ask string, err error) {
	if files != nil {
		// What nobody can make sense of is no reason to keep the human's words from the session.
		if err := s.keepRulesFiles(ctx, t, proj, *files); err != nil && !isBad(err) {
			return "", "", err
		}
		if proj != nil {
			if err := s.syncIsDone(ctx, t, proj); err != nil {
				return "", "", err
			}
		}
	}
	b, err := s.rulesNow(ctx, t)
	if err != nil || b.Version == 0 {
		return "", "", err
	}
	rules := effectiveRules(b, proj, sess.Agent)
	has := ruleSet{}
	for _, f := range deref(files, nil) {
		if !deref(f.Loaded, false) || f.Version == 0 {
			continue
		}
		stamps, err := readStamps(f.Rules)
		if err != nil {
			continue // a file nobody can read has no rules; they are told instead
		}
		for code, v := range stamps {
			has[code] = max(v, has[code])
		}
	}
	switch {
	case len(has) == 0 && len(rules) > 0:
		text = rulesInFull(b, rules)
	case len(has) > 0:
		diff, err := s.rulesDifference(ctx, t, b, has, rules)
		if err != nil {
			return "", "", err
		}
		if diff != "" {
			text = fmt.Sprintf("[AIPM] The house rules of the human are at version %d. In this project this differs from what your files of instructions say of them:\n%s\n%s",
				b.Version, diff, projectWins)
		}
	}
	st, err := s.rulesStanding(ctx, t, b, proj)
	if err != nil {
		return "", "", err
	}
	return text, askToSync(st), t.rulesWereTold(ctx, sess.ID, b, rules)
}

// rulesSince is what a session that goes on is told when other rules hold for it than those it
// knows, and what it is asked to do about the files; empty when it knows them.
func (s *Service) rulesSince(ctx context.Context, t *txn, sess *sessionRow, proj *projectRow) (text, ask string, err error) {
	b, err := s.rulesNow(ctx, t)
	if err != nil || b.Version == 0 {
		return "", "", err
	}
	var raw sql.NullString
	if err := t.QueryRowContext(ctx, `SELECT rules_told FROM sessions WHERE id = ?`, sess.ID).Scan(&raw); err != nil {
		return "", "", err
	}
	rules := effectiveRules(b, proj, sess.Agent)
	var told rulesTold
	if raw.Valid {
		_ = json.Unmarshal([]byte(raw.String), &told)
	}
	if told.Rules.same(setOf(rules)) {
		if told.Version == b.Version {
			return "", "", nil
		}
		return "", "", t.rulesWereTold(ctx, sess.ID, b, rules) // a version that changed nothing here
	}
	if len(told.Rules) == 0 {
		text = rulesInFull(b, rules)
	} else {
		diff, err := s.rulesDifference(ctx, t, b, told.Rules, rules)
		if err != nil {
			return "", "", err
		}
		what := fmt.Sprintf("The human changed the house rules, version %d is now version %d.", told.Version, b.Version)
		if told.Version == b.Version {
			what = fmt.Sprintf("Other house rules (version %d) hold in this project from now on.", b.Version)
		}
		text = fmt.Sprintf("[AIPM] %s For you that means:\n%s\nThis holds from now on. %s", what, diff, projectWins)
	}
	st, err := s.rulesStanding(ctx, t, b, proj)
	if err != nil {
		return "", "", err
	}
	if err := t.rulesWereTold(ctx, sess.ID, b, rules); err != nil {
		return "", "", err
	}
	return text, askToSync(st), t.emit(ctx, evt{Type: "rules.told", Project: proj, Session: sess.ID, Actor: ownerSystem,
		Summary: fmt.Sprintf("House rules, version %d, told to a running %s session", b.Version, agentName(sess.Agent)),
		Data:    map[string]any{"version": b.Version}})
}

// unlessAsked is the request to write the files, or nothing where the human's own message with it
// goes out in the same breath.
func unlessAsked(ask string, msgs []gen.Message) string {
	if slices.ContainsFunc(msgs, func(m gen.Message) bool { return m.Kind == kindNote && m.Body == syncAsked }) {
		return ""
	}
	return ask
}

// askToSync asks an agent for what only it can do: write the files of the repository.
func askToSync(st gen.RulesStanding) string {
	switch st.State {
	case gen.RulesStandingStateMissing:
		return "The human wants the house rules in this project's repository too, and they are not there yet. " + syncRules
	case gen.RulesStandingStateBehind:
		return fmt.Sprintf("This project keeps the house rules in its repository, and what is there is not up to date (version %d). %s", st.Version, syncRules)
	case gen.RulesStandingStateLeftover:
		return "The human does not want the house rules in this project's repository any more, and they are still there. " + syncRules
	}
	return ""
}
