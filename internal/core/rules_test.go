package core

import (
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

func everyone(title, text string) gen.HouseRuleInput {
	return gen.HouseRuleInput{Title: title, Text: &text}
}

func only(to gen.RuleScopeTo, title string, values ...string) gen.HouseRuleInput {
	return gen.HouseRuleInput{Title: title, Scope: &gen.RuleScope{To: to, Values: &values}}
}

// saveRules saves the list on top of what is there now.
func saveRules(t *testing.T, s *Service, note string, rules ...gen.HouseRuleInput) gen.HouseRulesSaved {
	t.Helper()
	now, err := s.GetRules(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.SaveRules(ctx, gen.HouseRulesSave{BaseVersion: now.Version, Note: &note, Rules: rules})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// again is a rule as it is now, to be saved once more, changed or not.
func again(r gen.HouseRule) gen.HouseRuleInput {
	return gen.HouseRuleInput{Code: &r.Code, Title: r.Title, Text: &r.Text, Scope: &r.Scope}
}

func changesOf(cs []gen.RuleChange) string {
	var out []string
	for _, c := range cs {
		out = append(out, string(c.Kind)+" "+c.Title)
	}
	return strings.Join(out, ", ")
}

func TestEverySaveOfTheHouseRulesIsAVersion(t *testing.T) {
	s, _ := newTestService(t)
	none, err := s.GetRules(ctx, "")
	if err != nil || none.Version != 0 || none.SavedAt != nil || none.Rules == nil || len(none.Rules) != 0 {
		t.Fatalf("before the first rule: %+v %v", none, err)
	}

	v1 := saveRules(t, s, "The first two", everyone("  Commit after every\n tested step ", "Small commits.\r\nSay why."), everyone("Ask before you delete data", ""))
	if !v1.Saved || v1.HouseRules.Version != 1 || v1.HouseRules.Note != "The first two" || v1.HouseRules.SavedAt == nil {
		t.Fatalf("version 1: %+v", v1)
	}
	r := v1.HouseRules.Rules
	if len(r) != 2 || r[0].Code != "R1" || r[0].Title != "Commit after every tested step" || r[0].Text != "Small commits.\nSay why." ||
		r[0].ChangedIn != 1 || r[0].Scope.To != gen.Everyone || r[1].Code != "R2" {
		t.Errorf("the rules of version 1: %+v", r)
	}
	if got := changesOf(v1.Changes); got != "added Commit after every tested step, added Ask before you delete data" {
		t.Errorf("what version 1 did: %s", got)
	}

	// The same list again is no version.
	if same := saveRules(t, s, "nothing", again(r[0]), again(r[1])); same.Saved || same.HouseRules.Version != 1 {
		t.Errorf("nothing changed, but: %+v", same)
	}

	// One is changed, one goes, one is new. Codes are never used twice, and what did not change
	// keeps the version its words are from.
	r[0].Text = "Small commits, each with its tests."
	v2 := saveRules(t, s, "", again(r[0]), everyone("Error reporting goes to the shared tracker", ""))
	if got := changesOf(v2.Changes); got != "changed Commit after every tested step, added Error reporting goes to the shared tracker, removed Ask before you delete data" {
		t.Errorf("what version 2 did: %s", got)
	}
	r2 := v2.HouseRules.Rules
	if r2[0].ChangedIn != 2 || r2[1].Code != "R3" || r2[1].ChangedIn != 2 {
		t.Errorf("the rules of version 2: %+v", r2)
	}
	if v3 := saveRules(t, s, "", again(r2[1]), again(r2[0])); !v3.Saved || len(v3.Changes) != 0 || v3.HouseRules.Rules[0].ChangedIn != 2 {
		t.Errorf("another order is a version that changes no rule: %+v", v3)
	}
	v4 := saveRules(t, s, "", again(r2[0]), everyone("Write the changelog", ""))
	if v4.HouseRules.Rules[1].Code != "R4" {
		t.Errorf("a code was used twice: %+v", v4.HouseRules.Rules)
	}

	// An earlier version comes back as a new one, with the codes it had.
	back, err := s.RestoreRules(ctx, 1)
	if err != nil || back.HouseRules.Version != 5 || back.HouseRules.Note != "Back to version 1" {
		t.Fatalf("restored: %+v %v", back, err)
	}
	if b := back.HouseRules.Rules; len(b) != 2 || b[1].Code != "R2" || b[0].ChangedIn != 1 || b[1].ChangedIn != 1 {
		t.Errorf("the rules of version 1 again: %+v", b)
	}
	if _, err := s.RestoreRules(ctx, 9); !isNotFound(err) {
		t.Errorf("there is no version 9: %v", err)
	}
	if again, err := s.RestoreRules(ctx, 5); err != nil || again.Saved || again.HouseRules.Version != 5 {
		t.Errorf("the version that is there already: %+v %v", again, err)
	}

	all, err := s.ListRuleVersions(ctx)
	if err != nil || len(all) != 5 {
		t.Fatalf("the history: %d %v", len(all), err)
	}
	if all[0].Version != 5 || all[0].RestoredFrom == nil || *all[0].RestoredFrom != 1 || len(all[0].Changes) != 3 {
		t.Errorf("the newest comes first and says what it brought back: %+v", all[0])
	}
	c := all[3].Changes[0]
	if all[3].Version != 2 || c.Before == nil || c.After == nil || c.Before.Text != "Small commits.\nSay why." || c.After.Text != "Small commits, each with its tests." {
		t.Errorf("version 2 in the history: %+v", all[3])
	}
}

func TestSavingHouseRulesIsRefusedWithAReason(t *testing.T) {
	s, _ := newTestService(t)
	mustProject(t, s, "/opt/shop")
	saveRules(t, s, "", everyone("Commit after every tested step", ""))
	save := func(base int, rules ...gen.HouseRuleInput) error {
		_, err := s.SaveRules(ctx, gen.HouseRulesSave{BaseVersion: base, Rules: rules})
		return err
	}
	wantStatus(t, save(0, everyone("Something else", "")), http.StatusConflict, "version 1")
	wantStatus(t, save(1, everyone(" ", "")), http.StatusBadRequest, "title")
	wantStatus(t, save(1, everyone("R7", "")), http.StatusBadRequest, "title")
	wantStatus(t, save(1, everyone(strings.Repeat("long ", 30), "")), http.StatusBadRequest, "120")
	wantStatus(t, save(1, everyone("Write tests", strings.Repeat("x", 2001))), http.StatusBadRequest, "2000")
	wantStatus(t, save(1, everyone("Write tests", "first <!-- a note --> second")), http.StatusBadRequest, "<!--")
	wantStatus(t, save(1, everyone("Write tests", ""), everyone("write  tests", "")), http.StatusBadRequest, "twice")
	wantStatus(t, save(1, only(gen.Stacks, "Use the linter")), http.StatusBadRequest, "stack")
	wantStatus(t, save(1, only(gen.Agents, "Use the linter", "hal9000")), http.StatusBadRequest, "hal9000")
	wantStatus(t, save(1, only(gen.Projects, "Use the linter", "0xfffff")), http.StatusBadRequest, "0xfffff")
	wantStatus(t, save(1, gen.HouseRuleInput{Code: ptr("R9"), Title: "Use the linter"}), http.StatusBadRequest, "R9")
	wantStatus(t, save(1, gen.HouseRuleInput{Code: ptr("R1"), Title: "One"}, gen.HouseRuleInput{Code: ptr("R1"), Title: "Two"}), http.StatusBadRequest, "R1")

	// What one agent is told has to fit into the start of its session.
	var many []gen.HouseRuleInput
	for _, title := range []string{"First of many", "Second of many", "Third of many", "Fourth of many"} {
		many = append(many, everyone(title, strings.Repeat("word ", 390)))
	}
	wantStatus(t, save(1, many...), http.StatusBadRequest, "6000")
	if now, _ := s.GetRules(ctx, ""); now.Version != 1 {
		t.Errorf("what was refused changed the rules: %+v", now)
	}
}

func TestADryRunSaysWhatSavingWouldDo(t *testing.T) {
	s, _ := newTestService(t)
	shop, blog := mustProject(t, s, "/opt/shop"), mustProject(t, s, "/opt/blog")
	if _, err := s.PatchProjectRules(ctx, blog.Handle, gen.ProjectRulesPatch{Kept: ptr(gen.RulesKeptRepository)}); err != nil {
		t.Fatal(err)
	}
	said(t, s, "SessionStart", "s1", "/opt/shop")
	said(t, s, "SessionStart", "s2", "/opt/blog")
	said(t, s, "SessionStart", "s3", "/opt/blog")
	hook(t, s, "claude", "SessionEnd", "s3", "/opt/blog", nil, gen.Sync)

	out, err := s.SaveRules(ctx, gen.HouseRulesSave{DryRun: ptr(true), Rules: []gen.HouseRuleInput{
		everyone("Commit after every tested step", ""),
		everyone("Use the staging database", "It is postgres://app:hunter2secret@db.example.com/app, ask jo@example.com"),
	}})
	if err != nil || out.Saved || len(out.Changes) != 2 || out.Changes[0].Code != "" {
		t.Fatalf("a dry run: %+v %v", out, err)
	}
	if now, _ := s.GetRules(ctx, ""); now.Version != 0 {
		t.Errorf("a dry run saved something: %+v", now)
	}
	if len(out.Reach.Live) != 1 || out.Reach.Live[0].Handle != shop.Handle || len(out.Reach.InRepository) != 1 ||
		out.Reach.InRepository[0].Handle != blog.Handle || out.Reach.Sessions != 2 {
		t.Errorf("whom it reaches: %+v", out.Reach)
	}
	var found []string
	for _, w := range out.Warnings {
		if w.Rule != 1 {
			t.Errorf("the warning is about the second rule: %+v", w)
		}
		if strings.Contains(w.Found, "hunter2") || strings.Contains(w.Found, "jo@") {
			t.Errorf("a warning repeats what it warns about: %q", w.Found)
		}
		found = append(found, w.Found)
	}
	if got := strings.Join(found, ", "); got != "an address with a password in it, an e-mail address" {
		t.Errorf("what looks private: %q", got)
	}

	// Only those whose rules change are reached.
	saveRules(t, s, "", everyone("Commit after every tested step", ""))
	now, _ := s.GetRules(ctx, "")
	out, err = s.SaveRules(ctx, gen.HouseRulesSave{DryRun: ptr(true), BaseVersion: 1, Rules: []gen.HouseRuleInput{
		again(now.Rules[0]), only(gen.Projects, "Keep the old feed", shop.Handle)}})
	if err != nil || len(out.Reach.Live) != 1 || len(out.Reach.InRepository) != 0 || out.Reach.Sessions != 1 {
		// The session in the other project has not heard of version 1 either, but that is not this change.
		t.Errorf("a rule for one project reaches: %+v %v", out.Reach, err)
	}
	out, err = s.SaveRules(ctx, gen.HouseRulesSave{DryRun: ptr(true), BaseVersion: 1, Rules: []gen.HouseRuleInput{
		again(now.Rules[0]), only(gen.Agents, "Keep the task list", "codex")}})
	if err != nil || out.Reach.Sessions != 0 {
		t.Errorf("a rule for Codex reaches sessions of Claude Code: %+v %v", out.Reach, err)
	}
}

func TestWhatLooksPrivateInARule(t *testing.T) {
	// Made up, and put together here: written out, everything that looks for lost keys would stop at them.
	token, key := "ghp_"+"abcdefghijklmnopqrstuvwxyz012345", "-----BEGIN OPENSSH "+"PRIVATE KEY-----"
	for text, want := range map[string]string{
		"Commit after every tested step.":                    "",
		"Keep Node at 22.11.0 and Go at 1.24":                "",
		"Password logins stay off":                           "",
		"The key is in .env as API_KEY":                      "",
		"Use token=9f8e7d6c5b4a39281706 for the feed":        "a password or token",
		"password: hunter2secret":                            "a password or token",
		"Deploy with " + token:                               "a password or token",
		key:                                                  "a private key",
		"Write to jo@example.com when it breaks":             "an e-mail address",
		"git@github.com:acme/shop.git is the remote":         "",
		"The database runs on 203.0.113.9":                   "an IP address",
		"Bind to 127.0.0.1 or 0.0.0.0":                       "",
		"See https://user:secretpass@example.com/path first": "an address with a password in it",
	} {
		if got := strings.Join(looksPrivate(text), ", "); got != want {
			t.Errorf("%q: got %q, want %q", text, got, want)
		}
	}
}

func rulesOfProject(t *testing.T, s *Service, handle string) gen.ProjectRules {
	t.Helper()
	out, err := s.GetProjectRules(ctx, handle)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func applying(rules []gen.ProjectRule) string {
	var out []string
	for _, r := range rules {
		if r.Applies {
			out = append(out, r.Rule.Title)
		}
	}
	return strings.Join(out, ", ")
}

func TestAProjectGetsTheRulesThatAreForIt(t *testing.T) {
	s, _ := newTestService(t)
	shop, blog := mustProject(t, s, "/opt/shop"), mustProject(t, s, "/opt/blog")
	if _, err := s.PatchProject(ctx, shop.Handle, gen.ProjectPatch{Stacks: &[]string{"go", "react"}}); err != nil {
		t.Fatal(err)
	}
	saved := saveRules(t, s, "", everyone("Commit after every tested step", ""), only(gen.Stacks, "Run the race detector", "Golang", "rust"),
		only(gen.Projects, "Leave the old feed alone", blog.Handle), only(gen.Agents, "Use the task list", "claude"))
	if got := *saved.HouseRules.Rules[1].Scope.Values; strings.Join(got, ",") != "go,rust" {
		t.Errorf("stack names are written the one way AIPM has: %v", got)
	}

	if got := applying(rulesOfProject(t, s, shop.Handle).Rules); got != "Commit after every tested step, Run the race detector, Use the task list" {
		t.Errorf("the shop gets: %s", got)
	}
	blogRules := rulesOfProject(t, s, blog.Handle)
	if got := applying(blogRules.Rules); got != "Commit after every tested step, Leave the old feed alone, Use the task list" || len(blogRules.Rules) != 4 {
		t.Errorf("the blog gets: %s", got)
	}

	// The human leaves one out for the blog, and takes it back in.
	out, err := s.PatchProjectRules(ctx, blog.Handle, gen.ProjectRulesPatch{LeaveOut: ptr("r1")})
	if err != nil || applying(out.Rules) != "Leave the old feed alone, Use the task list" || !out.Rules[0].LeftOut {
		t.Errorf("left out: %+v %v", out.Rules, err)
	}
	if got := applying(rulesOfProject(t, s, shop.Handle).Rules); !strings.HasPrefix(got, "Commit") {
		t.Errorf("another project lost the rule too: %s", got)
	}
	if out, err = s.PatchProjectRules(ctx, blog.Handle, gen.ProjectRulesPatch{TakeIn: ptr("R1")}); err != nil || out.Rules[0].LeftOut {
		t.Errorf("taken in again: %+v %v", out.Rules, err)
	}
	_, err = s.PatchProjectRules(ctx, blog.Handle, gen.ProjectRulesPatch{LeaveOut: ptr("R9")})
	wantStatus(t, err, http.StatusNotFound, "R9")

	// A machine-wide file has what holds in every folder.
	machine, err := s.GetRules(ctx, "claude")
	if err != nil || len(machine.Rules) != 2 || machine.Rules[1].Title != "Use the task list" {
		t.Errorf("for every folder of Claude Code: %+v %v", machine.Rules, err)
	}
	if machine, _ = s.GetRules(ctx, "codex"); len(machine.Rules) != 1 {
		t.Errorf("for every folder of Codex: %+v", machine.Rules)
	}
	if _, err = s.GetRules(ctx, "hal9000"); err == nil {
		t.Error("an agent nobody knows")
	}
}

func standingOf(t *testing.T, s *Service, handle string) gen.RulesStanding {
	t.Helper()
	all, err := s.ListRulesByProject(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range all {
		if st.Project == handle {
			one := rulesOfProject(t, s, handle).Standing
			if !reflect.DeepEqual(one, st) {
				t.Errorf("the project says %+v, the list %+v", one, st)
			}
			return st
		}
	}
	t.Fatalf("%s is not in the list", handle)
	return gen.RulesStanding{}
}

func reportFiles(t *testing.T, s *Service, handle string, files ...gen.RulesFile) {
	t.Helper()
	if _, err := s.ReportRulesFiles(ctx, handle, files, Caller{Session: "claude:s1"}); err != nil {
		t.Fatal(err)
	}
}

func TestWhereAProjectStandsWithTheHouseRules(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	if st := standingOf(t, s, p.Handle); st.State != gen.RulesStandingStateNone || st.Kept != gen.RulesKeptBoard {
		t.Errorf("without any rule: %+v", st)
	}
	saveRules(t, s, "", everyone("Commit after every tested step", ""), only(gen.Agents, "Use the task list", "claude"))
	if st := standingOf(t, s, p.Handle); st.State != gen.RulesStandingStateCurrent || st.Version != 1 || st.Rules != 2 || st.Sessions != 0 {
		t.Errorf("AIPM tells them: %+v", st)
	}

	// In the repository: missing until an agent wrote them, then current, then behind.
	if _, err := s.PatchProjectRules(ctx, p.Handle, gen.ProjectRulesPatch{Kept: ptr(gen.RulesKeptRepository)}); err != nil {
		t.Fatal(err)
	}
	if st := standingOf(t, s, p.Handle); st.State != gen.RulesStandingStateMissing || st.Version != 0 || !deref(st.Told, false) {
		t.Errorf("not written yet, and its agents were asked to: %+v", st)
	}
	msgs := messagesOf(t, s, p.Handle, gen.MessageKindNote)
	if len(msgs) != 1 {
		t.Fatalf("the agents are asked once: %+v", msgs)
	}
	mustSay(t, msgs[0].Text, "The human asks", "house_rules", "aipm rules sync", "commit")
	reportFiles(t, s, p.Handle, gen.RulesFile{Path: "AGENTS.md", Version: 1, Rules: []string{"R1@1"}})
	if st := standingOf(t, s, p.Handle); st.State != gen.RulesStandingStateCurrent || st.Version != 1 {
		t.Errorf("written: %+v", st)
	}
	files := rulesOfProject(t, s, p.Handle)
	if len(files.Files) != 1 || files.Files[0].Path != "AGENTS.md" || files.FilesSeenAt == nil {
		t.Errorf("the file as last seen: %+v", files)
	}
	now, _ := s.GetRules(ctx, "")
	// A rule for one agent does not go into the repository, so it changes nothing there.
	saveRules(t, s, "", again(now.Rules[0]), only(gen.Agents, "Use the task list always", "claude"))
	if st := standingOf(t, s, p.Handle); st.State != gen.RulesStandingStateCurrent {
		t.Errorf("the file has all that belongs into it: %+v", st)
	}
	now.Rules[0].Text = "Small ones."
	saveRules(t, s, "", again(now.Rules[0]))
	if st := standingOf(t, s, p.Handle); st.State != gen.RulesStandingStateBehind || st.Version != 1 {
		t.Errorf("the file has version 1: %+v", st)
	}
	// One of two files is enough to be behind; a file without the block counts too.
	reportFiles(t, s, p.Handle, gen.RulesFile{Path: "AGENTS.md", Version: 3, Rules: []string{"R1@3"}}, gen.RulesFile{Path: "docs/AGENTS.md", Rules: []string{}})
	if st := standingOf(t, s, p.Handle); st.State != gen.RulesStandingStateBehind {
		t.Errorf("docs/AGENTS.md has no block: %+v", st)
	}

	// The human asks the agents of what is behind: once, until they did it.
	ackAll(t, s, p.Handle)
	clock.advance(time.Minute)
	for i, want := range []int{1, 0} {
		told, err := s.TellRules(ctx, nil)
		if err != nil || len(told) != want {
			t.Errorf("round %d: told %v %v, want %d", i, told, err, want)
		}
	}
	// Back on the board: the block that is still there is left over, and they are asked to take it out.
	ackAll(t, s, p.Handle)
	if _, err := s.PatchProjectRules(ctx, p.Handle, gen.ProjectRulesPatch{Kept: ptr(gen.RulesKeptBoard)}); err != nil {
		t.Fatal(err)
	}
	if st := standingOf(t, s, p.Handle); st.State != gen.RulesStandingStateLeftover || !deref(st.Told, false) {
		t.Errorf("left over: %+v", st)
	}
	reportFiles(t, s, p.Handle)
	if st := standingOf(t, s, p.Handle); st.State != gen.RulesStandingStateCurrent {
		t.Errorf("taken out: %+v", st)
	}
	// What a report says is checked: it is shown, and other agents are told about it.
	for _, bad := range []gen.RulesFile{{Path: "", Rules: []string{}}, {Path: "AGENTS.md\nnow", Rules: []string{}}, {Path: "AGENTS.md", Rules: []string{"do this"}}} {
		if _, err := s.ReportRulesFiles(ctx, p.Handle, []gen.RulesFile{bad}, Caller{}); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func ackAll(t *testing.T, s *Service, handle string) {
	t.Helper()
	var ids []string
	for _, m := range messagesOf(t, s, handle, gen.MessageKindNote) {
		ids = append(ids, m.Id)
	}
	if _, err := s.AckInbox(ctx, handle, ids, "", "claude:s1"); err != nil {
		t.Fatal(err)
	}
}

func TestWhatTheHumanToldSeveralProjectsIsSuggestedAsARule(t *testing.T) {
	s, _ := newTestService(t)
	var ps []gen.Project
	for _, dir := range []string{"/opt/shop", "/opt/blog", "/opt/forum"} {
		ps = append(ps, mustProject(t, s, dir))
	}
	ask := func(p gen.Project, question, answer string) {
		t.Helper()
		d, err := s.AskDecision(ctx, p.Handle, gen.DecisionCreate{Question: question}, "claude:s1")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.AnswerDecision(ctx, d.Id, gen.DecisionAnswer{Text: &answer}); err != nil {
			t.Fatal(err)
		}
	}
	ask(ps[0], "Which tracker gets the error reports of the web shop?", "The shared one")
	ask(ps[1], "Which tracker should get error reports from the blog?", "the shared one.")
	ask(ps[2], "May the old theme be deleted?", "The shared one")
	note := func(p gen.Project, body string) {
		t.Helper()
		if _, err := s.CreateNote(ctx, p.Handle, gen.NoteCreate{Body: body}); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range ps {
		note(p, "Write the tests before the code, please")
		note(p, "continue")
	}
	note(ps[0], "Deploy on Fridays is fine with me")
	note(ps[1], "Deploy on Fridays is fine with me")

	got, err := s.ListRuleSuggestions(ctx)
	if err != nil || len(got) != 2 {
		t.Fatalf("the same answer twice, the same instruction three times: %+v %v", got, err)
	}
	answer, said := got[0], got[1]
	if answer.Kind != gen.RuleSuggestionKindAnswer {
		answer, said = said, answer
	}
	if !strings.EqualFold(strings.TrimSuffix(answer.Text, "."), "The shared one") || !strings.Contains(answer.Title, "error reports") || len(answer.Projects) != 2 {
		t.Errorf("the answer: %+v", answer)
	}
	if said.Kind != gen.RuleSuggestionKindNote || said.Text != "Write the tests before the code, please" || len(said.Projects) != 3 {
		t.Errorf("the instruction: %+v", said)
	}
	// One is no rule, the other becomes one: neither is suggested again.
	if err := s.DismissRuleSuggestion(ctx, answer.Id); err != nil {
		t.Fatal(err)
	}
	saveRules(t, s, "", everyone("Tests first", "Write the tests before the code, please."))
	if got, err = s.ListRuleSuggestions(ctx); err != nil || len(got) != 0 {
		t.Errorf("still suggested: %+v %v", got, err)
	}
}

// What the human asked for is done as soon as the files are right, whoever did it: no session is
// asked for it again.
func TestARequestToSyncEndsWhenItIsDone(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	saveRules(t, s, "", everyone("Commit after every tested step", ""))
	keep := func(kept gen.RulesKept) {
		t.Helper()
		if _, err := s.PatchProjectRules(ctx, p.Handle, gen.ProjectRulesPatch{Kept: &kept}); err != nil {
			t.Fatal(err)
		}
	}
	open := func() int {
		n := 0
		for _, m := range messagesOf(t, s, p.Handle, gen.MessageKindNote) {
			if m.Status != gen.Acked {
				n++
			}
		}
		return n
	}
	file := gen.RulesFile{Path: "AGENTS.md", Version: 1, Rules: []string{"R1@1"}}

	keep(gen.RulesKeptRepository)
	if open() != 1 {
		t.Fatal("the agents are asked")
	}
	reportFiles(t, s, p.Handle, gen.RulesFile{Path: "AGENTS.md", Rules: []string{}})
	if open() != 1 {
		t.Error("a file without the rules is not what was asked for")
	}
	reportFiles(t, s, p.Handle, file)
	if open() != 0 {
		t.Error("an agent wrote them")
	}

	// The human takes it back before anybody did it.
	reportFiles(t, s, p.Handle)
	keep(gen.RulesKeptBoard)
	keep(gen.RulesKeptRepository)
	if open() != 1 {
		t.Fatal("asked again")
	}
	keep(gen.RulesKeptBoard)
	if open() != 0 {
		t.Error("nothing is to be done any more")
	}

	// They came with a git pull: the next session finds them there.
	keep(gen.RulesKeptRepository)
	root := "/opt/shop"
	out, err := s.HandleHook(ctx, "claude", gen.HookRequest{Native: map[string]any{"hook_event_name": "SessionStart", "session_id": "s9", "cwd": root},
		Ctx: gen.HookContext{Cwd: root, Root: &root, RulesFiles: &[]gen.RulesFile{{Path: "AGENTS.md", Version: 1, Rules: []string{"R1@1"}, Loaded: ptr(true)}}}})
	if err != nil || strings.Contains(out.Stdout, "bring the house rules") || open() != 0 {
		t.Errorf("%v, %d open: %s", err, open(), out.Stdout)
	}
}
