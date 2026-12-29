package core

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/7c/aipm/internal/api/gen"
)

// starts sends the hook of a session that starts, with what its machine read in the files of
// instructions, and returns what the agent is told.
func starts(t *testing.T, s *Service, agent, session, cwd, source string, files ...gen.RulesFile) string {
	t.Helper()
	mode := gen.Sync
	res, err := s.HandleHook(ctx, agent, gen.HookRequest{
		Native: map[string]any{"hook_event_name": "SessionStart", "session_id": session, "cwd": cwd, "source": source},
		Ctx:    gen.HookContext{Cwd: cwd, Root: &cwd, Host: ptr("testhost"), User: ptr("root"), Mode: &mode, RulesFiles: &files}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Stdout == "" {
		return ""
	}
	return additionalContext(t, res, "SessionStart")
}

func mustNotSay(t *testing.T, text string, words ...string) {
	t.Helper()
	for _, w := range words {
		if strings.Contains(text, w) {
			t.Errorf("%q does not belong there:\n%s", w, text)
		}
	}
}

func block(path string, version int, loaded bool, stamps ...string) gen.RulesFile {
	return gen.RulesFile{Path: path, Version: version, Rules: append([]string{}, stamps...), Loaded: &loaded}
}

func TestASessionIsToldTheHouseRulesWhenItStarts(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	if _, err := s.EnsureProject(ctx, gen.ProjectEnsure{Location: ptr("/opt/shop"), Stacks: &[]string{"go"}}, agentA); err != nil {
		t.Fatal(err)
	}
	mustProject(t, s, "/opt/blog")
	mustNotSay(t, starts(t, s, "claude", "s0", "/opt/shop", "startup"), "House rules")

	saveRules(t, s, "",
		everyone("Commit after every tested step", "Small ones.\nThe message says why."),
		only(gen.Stacks, "Run the linter", "go"),
		only(gen.Agents, "Use the task list", "codex"),
		only(gen.Projects, "Never touch the old theme", p.Handle))

	got := starts(t, s, "claude", "s1", "/opt/shop", "startup")
	mustSay(t, got, "[AIPM] House rules, version 1", "- Commit after every tested step (R1): Small ones.\n  The message says why.",
		"- Run the linter (R2)", "- Never touch the old theme (R4)", "project's own instructions", "decision_ask")
	mustNotSay(t, got, "task list")
	if at := strings.Index(got, "This directory is tracked"); at < 0 || at > strings.Index(got, "House rules") {
		t.Errorf("first where the project stands, then the rules:\n%s", got)
	}
	mustSay(t, starts(t, s, "codex", "c1", "/opt/shop", "startup"), "Use the task list (R3)")
	mustNotSay(t, starts(t, s, "claude", "b1", "/opt/blog", "startup"), "linter", "old theme")
	// A session knows them until its context is cut down or opened anew.
	mustNotSay(t, said(t, s, "UserPromptSubmit", "s1", "/opt/shop"), "ouse rules")
	mustSay(t, starts(t, s, "claude", "s1", "/opt/shop", "compact"), "House rules, version 1")
	// In a folder that is no project, AIPM says nothing.
	mustNotSay(t, starts(t, s, "claude", "s9", "/opt/tools", "startup"), "ouse rules")
}

func TestARunningSessionIsToldWhatChangedOnce(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	mustProject(t, s, "/opt/blog")
	saveRules(t, s, "", everyone("Commit after every tested step", ""), everyone("Ask before deploying", ""), everyone("Write in English", ""))
	starts(t, s, "claude", "s1", "/opt/shop", "startup")
	starts(t, s, "claude", "b1", "/opt/blog", "startup")

	now, _ := s.GetRules(ctx, "")
	now.Rules[0].Text = "Small ones."
	saveRules(t, s, "", again(now.Rules[0]), again(now.Rules[2]), only(gen.Projects, "Never touch the old theme", p.Handle))
	got := said(t, s, "PostToolBatch", "s1", "/opt/shop")
	mustSay(t, got, "version 1 is now version 2", "- Changed, now: Commit after every tested step (R1): Small ones.",
		"- New: Never touch the old theme (R4)", "- Does not apply here any more: Ask before deploying (R2)", "project's own instructions")
	mustNotSay(t, got, "English")
	for _, event := range []string{"PostToolBatch", "UserPromptSubmit"} {
		mustNotSay(t, said(t, s, event, "s1", "/opt/shop"), "ouse rules")
	}
	mustNotSay(t, said(t, s, "UserPromptSubmit", "b1", "/opt/blog"), "old theme")

	// It is in the history that they were told, and to whom.
	events, err := s.ListEvents(ctx, p.Handle, 0, 20)
	if err != nil {
		t.Fatal(err)
	}
	told := 0
	for _, e := range events {
		if e.Type == "rules.told" {
			told++
		}
	}
	if told != 1 {
		t.Errorf("rules.told: %d times", told)
	}

	// A version that changes nothing for a project is no news there; leaving a rule out is.
	now, _ = s.GetRules(ctx, "")
	saveRules(t, s, "", again(now.Rules[0]), again(now.Rules[1]), again(now.Rules[2]), only(gen.Agents, "Use the task list", "codex"))
	mustNotSay(t, said(t, s, "UserPromptSubmit", "s1", "/opt/shop"), "ouse rules")
	if _, err := s.PatchProjectRules(ctx, p.Handle, gen.ProjectRulesPatch{LeaveOut: ptr("R3")}); err != nil {
		t.Fatal(err)
	}
	mustSay(t, said(t, s, "UserPromptSubmit", "s1", "/opt/shop"), "Other house rules (version 3) hold in this project", "Does not apply here any more: Write in English (R3)")
	// The last rule goes too.
	saveRules(t, s, "")
	mustSay(t, said(t, s, "UserPromptSubmit", "s1", "/opt/shop"), "Does not apply here any more: Commit after every tested step (R1)")
	mustNotSay(t, starts(t, s, "claude", "s2", "/opt/shop", "startup"), "ouse rules")
}

// The rules come first and the human's message after them: what they say now is the last word.
func TestAMessageComesAfterTheRules(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	said(t, s, "UserPromptSubmit", "s1", "/opt/shop") // open since before there were any
	saveRules(t, s, "", everyone("Commit after every tested step", ""))
	if _, err := s.CreateNote(ctx, p.Handle, gen.NoteCreate{Body: "Use the blue one"}); err != nil {
		t.Fatal(err)
	}
	got := said(t, s, "PostToolBatch", "s1", "/opt/shop")
	if i, j := strings.Index(got, "House rules, version 1"), strings.Index(got, "Use the blue one"); i < 0 || j < i {
		t.Errorf("the rules in full, then the note: %s", got)
	}
}

func TestRulesThatAFileHasAreNotToldAgain(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	saveRules(t, s, "", everyone("Commit after every tested step", ""), everyone("Write in English", ""), only(gen.Agents, "Use the task list", "claude"))
	if _, err := s.PatchProjectRules(ctx, p.Handle, gen.ProjectRulesPatch{Kept: ptr(gen.RulesKeptRepository)}); err != nil {
		t.Fatal(err)
	}
	ackAll(t, s, p.Handle)
	mustSay(t, starts(t, s, "claude", "s0", "/opt/shop", "startup"), "House rules, version 1", "not there yet", "aipm rules sync")

	// The file has what is for everyone; what is for this agent alone is told.
	got := starts(t, s, "claude", "s1", "/opt/shop", "startup", block("AGENTS.md", 1, true, "R1@1", "R2@1"))
	mustSay(t, got, "- New: Use the task list (R3)")
	mustNotSay(t, got, "Commit after", "Write in English", "aipm rules sync")
	// With the machine-wide file too, nothing is left to say.
	wide := block("~/.claude/rules/aipm.md", 1, true, "R1@1", "R2@1", "R3@1")
	wide.MachineWide = ptr(true)
	mustNotSay(t, starts(t, s, "claude", "s2", "/opt/shop", "startup", block("AGENTS.md", 1, true, "R1@1", "R2@1"), wide), "ouse rules")
	if got := rulesOfProject(t, s, p.Handle).Files; len(got) != 1 || got[0].Path != "AGENTS.md" {
		t.Errorf("the project remembers its own files only: %+v", got)
	}
	// A file that this agent does not read is none.
	mustSay(t, starts(t, s, "codex", "c1", "/opt/shop", "startup", block("AGENTS.md", 1, false, "R1@1", "R2@1")), "House rules, version 1", "Commit after")

	// The board goes on: the file is behind, the session gets the difference and is asked to write it.
	now, _ := s.GetRules(ctx, "")
	now.Rules[1].Text = "In the code too."
	saveRules(t, s, "", again(now.Rules[0]), again(now.Rules[1]), again(now.Rules[2]))
	got = starts(t, s, "claude", "s3", "/opt/shop", "startup", block("AGENTS.md", 1, true, "R1@1", "R2@1"), wide)
	mustSay(t, got, "at version 2", "- Changed, now: Write in English (R2): In the code too.", "not up to date (version 1)", "aipm rules sync")
	mustNotSay(t, got, "Commit after")

	// What nobody can read is no reason to keep the rules, or anything else, from a session.
	got = starts(t, s, "claude", "s4", "/opt/shop", "startup", block("/etc/passwd", 1, true, "R1@1"), block("AGENTS.md", 1, true, "rm -rf"))
	mustSay(t, got, "This directory is tracked", "Write in English")
}

func TestTheStartOfASessionStaysReadable(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	// As much as a start can have: finished plans to decide about, a plan at work, open questions,
	// the human's own words, and rules as long as they may be.
	plan := func(title string) gen.Plan {
		pl, err := s.CreatePlan(ctx, p.Handle, gen.PlanCreate{Title: title, Items: &[]gen.ItemInput{{Ref: "M1", Title: "The work that has to be done for " + title}}}, agentA)
		if err != nil {
			t.Fatal(err)
		}
		return pl
	}
	report := func(pl gen.Plan, now string) {
		if _, err := s.ReportProgress(ctx, p.Handle, gen.ProgressReport{Item: "M1", Plan: ptr(pl.Code), Status: status(now)}, agentA); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 4; i++ {
		report(plan(fmt.Sprintf("Finished plan %d with a title as long as titles are", i)), "done")
	}
	clock.advance(15 * 24 * time.Hour)
	report(plan("The plan at work"), "in_progress")
	var rules []gen.HouseRuleInput
	for i := 0; i < 5; i++ {
		rules = append(rules, everyone(fmt.Sprintf("Rule number %d for all", i), strings.Repeat("word ", 230)))
	}
	saveRules(t, s, "", rules...)
	for i := 0; i < 12; i++ {
		d, err := s.AskDecision(ctx, p.Handle, gen.DecisionCreate{Item: ptr("M1"), Question: fmt.Sprintf("Question %d?", i)}, agentA)
		if err != nil {
			t.Fatal(err)
		}
		// Questions from before the format for questions are as long as they were.
		if _, err := s.db.Exec(`UPDATE decisions SET question = ? WHERE id = ?`, fmt.Sprintf("Question %d: %s?", i, strings.Repeat("what about it ", 40)), d.Id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.CreateNote(ctx, p.Handle, gen.NoteCreate{Body: "First the refunds. " + strings.Repeat("They matter. ", 40)}); err != nil {
		t.Fatal(err)
	}
	keep := gen.RulesKeptRepository
	if _, err := s.PatchProjectRules(ctx, p.Handle, gen.ProjectRulesPatch{Kept: &keep}); err != nil {
		t.Fatal(err)
	}
	got := starts(t, s, "claude", "s1", "/opt/shop", "startup")
	// Claude Code keeps 10,000 characters of what a hook adds, and Codex about as much.
	if n := utf8.RuneCountInString(got); n > 9800 {
		t.Errorf("%d characters do not reach an agent", n)
	}
	mustSay(t, got, "Rule number 4 for all", "First the refunds", "The plan at work", "TODO.md", "Waiting on the human", "more; the aipm status tool lists them all", "finished plan")
}

// The human's request to write the files goes out as their message. The start does not say it a
// second time.
func TestTheRequestToSyncIsMadeOnce(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	saveRules(t, s, "", everyone("Commit after every tested step", ""))
	keep := gen.RulesKeptRepository
	if _, err := s.PatchProjectRules(ctx, p.Handle, gen.ProjectRulesPatch{Kept: &keep}); err != nil {
		t.Fatal(err)
	}
	if got := starts(t, s, "claude", "s1", "/opt/shop", "startup"); strings.Count(got, "action sync") != 1 {
		t.Errorf("asked %d times:\n%s", strings.Count(got, "action sync"), got)
	}
	ackAll(t, s, p.Handle)
	if got := starts(t, s, "claude", "s2", "/opt/shop", "startup"); strings.Count(got, "action sync") != 1 {
		t.Errorf("it is still to be done:\n%s", got)
	}
}

// Taking a rule out and bringing the version back gives the same rule, not another one.
func TestARuleBroughtBackIsNoNews(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	v1 := saveRules(t, s, "", everyone("Commit after every tested step", "Small ones."), everyone("Write in English", ""))
	starts(t, s, "claude", "s1", "/opt/shop", "startup")
	keep := gen.RulesKeptRepository
	if _, err := s.PatchProjectRules(ctx, p.Handle, gen.ProjectRulesPatch{Kept: &keep}); err != nil {
		t.Fatal(err)
	}
	reportFiles(t, s, p.Handle, block("AGENTS.md", 1, true, "R1@1", "R2@1"))
	saveRules(t, s, "", again(v1.HouseRules.Rules[1]))
	if _, err := s.RestoreRules(ctx, 1); err != nil {
		t.Fatal(err)
	}
	mustNotSay(t, said(t, s, "UserPromptSubmit", "s1", "/opt/shop"), "ouse rules")
	if st := standingOf(t, s, p.Handle); st.State != gen.RulesStandingStateCurrent {
		t.Errorf("the repository has these very words: %+v", st)
	}
}

// What an agent says of its project can bring more rules into it than reach a session. Then the
// words of some are left out, by name, and the human can still work on the rules.
func TestAProjectWithMoreRulesThanReachASession(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	setStacks := func(stacks ...string) {
		if _, err := s.EnsureProject(ctx, gen.ProjectEnsure{Location: ptr("/opt/shop"), Stacks: &stacks}, agentA); err != nil {
			t.Fatal(err)
		}
	}
	setStacks("go")
	long := func(title string, to gen.RuleScopeTo, values ...string) gen.HouseRuleInput {
		r := everyone(title, strings.TrimSpace(strings.Repeat("word ", 380)))
		r.Scope = &gen.RuleScope{To: to, Values: &values}
		return r
	}
	now := saveRules(t, s, "", long("For all, one", gen.Everyone), long("For all, two", gen.Everyone), long("With React, one", gen.Stacks, "react"), long("With React, two", gen.Stacks, "react")).HouseRules.Rules
	setStacks("go", "react")

	got := starts(t, s, "claude", "s1", "/opt/shop", "startup")
	if n := 2 * strings.Count(got, "word word"); n != 3*380 {
		t.Errorf("%d words", n)
	}
	mustSay(t, got, "For all, one (R1): word", "With React, one (R3): word", "- With React, two (R4) …", "house_rules")

	// The same length or less is saved, more is not.
	now[0].Text = strings.Replace(now[0].Text, "word", "Word", 1)
	list := []gen.HouseRuleInput{again(now[0]), again(now[1]), again(now[2]), again(now[3])}
	saveRules(t, s, "a typo", list...)
	more := now[1]
	more.Text += " more"
	list[1] = again(more)
	if _, err := s.SaveRules(ctx, gen.HouseRulesSave{BaseVersion: 2, Rules: list}); err == nil || !strings.Contains(err.Error(), "only 6000 reach") {
		t.Errorf("longer still: %v", err)
	}

	// A rule that was left out comes back only when it fits.
	if _, err := s.PatchProjectRules(ctx, p.Handle, gen.ProjectRulesPatch{LeaveOut: ptr("R4")}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PatchProjectRules(ctx, p.Handle, gen.ProjectRulesPatch{TakeIn: ptr("R4")}); err == nil || !strings.Contains(err.Error(), "only 6000 reach") {
		t.Errorf("too much with it: %v", err)
	}
	if got := applying(rulesOfProject(t, s, p.Handle).Rules); strings.Contains(got, "With React, two") {
		t.Errorf("it stays out: %s", got)
	}
}

// A block that somebody changed by hand is there, though nobody knows what is in it.
func TestABlockThatWasEditedIsStillABlock(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	saveRules(t, s, "", everyone("Commit after every tested step", ""))
	keep, board := gen.RulesKeptRepository, gen.RulesKeptBoard
	if _, err := s.PatchProjectRules(ctx, p.Handle, gen.ProjectRulesPatch{Kept: &keep}); err != nil {
		t.Fatal(err)
	}
	mustSay(t, starts(t, s, "claude", "s1", "/opt/shop", "startup", block("AGENTS.md", 1, true)), "Commit after every tested step (R1)")
	if st := standingOf(t, s, p.Handle); st.State != gen.RulesStandingStateBehind || st.Version != 1 {
		t.Errorf("not as they should be: %+v", st)
	}
	if _, err := s.PatchProjectRules(ctx, p.Handle, gen.ProjectRulesPatch{Kept: &board}); err != nil {
		t.Fatal(err)
	}
	if st := standingOf(t, s, p.Handle); st.State != gen.RulesStandingStateLeftover {
		t.Errorf("to be taken out: %+v", st)
	}
}

// The web UI does not offer to make a house rule of the one note that AIPM words itself, and
// knows it by its words.
func TestTheWebKnowsTheRequestToSync(t *testing.T) {
	b, err := os.ReadFile("../../web/src/lib/rules.ts")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `SYNC_ASKED = "`+syncAsked+`"`) {
		t.Fatalf("web/src/lib/rules.ts does not have %q", syncAsked)
	}
}
