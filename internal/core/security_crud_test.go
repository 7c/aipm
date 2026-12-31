package core

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// The human, asked what the write scope of a token for the Security list should allow beyond
// adding words to a finding (2026-12-31): "it shuold be able to CRUD whole security part". So a
// token with write reports findings, changes them and how they stand, removes them, and changes
// and removes what it wrote. What is the human's alone stays out of it: their notes, their
// questions to a project's agents, and the tokens themselves.

func holderOf(t *testing.T, s *Service, name string, scopes ...gen.SecurityScope) Caller {
	t.Helper()
	made := makeToken(t, s, gen.SecurityTokenCreate{Name: name, Scopes: scopes})
	who, err := s.SecurityTokenAccess(ctx, made.Token, "203.0.113.7")
	if err != nil {
		t.Fatal(err)
	}
	return Caller{Token: who}
}

func TestATokenWithWriteReportsChangesAndRemovesFindings(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	reportFinding(t, s, p.Handle, aReport(), asAgentA)
	writer, other := holderOf(t, s, "Checker", gen.SecurityScopeRead, gen.SecurityScopeWrite), holderOf(t, s, "Second", gen.SecurityScopeRead, gen.SecurityScopeWrite)
	reader := holderOf(t, s, "Reader", gen.SecurityScopeRead)
	if _, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{Seen: ptr(true)}, asHuman); err != nil {
		t.Fatal(err)
	}

	// ---- create: a finding of its own, held to the format of every report ----
	own := aReport()
	own.Title, own.Kind, own.Name, own.Version, own.Ecosystem = "The image runs as root", gen.SecurityImage, "registry.example.org/acme/worker:3.1", "", nil
	bad := own
	bad.Details = "It runs as root."
	if _, _, err := s.CreateSecurity(ctx, bad, writer); statusOf(err) != 400 || !strings.Contains(err.Error(), "do not say that it is new") {
		t.Errorf("a token's report that does not say it is new: %v", err)
	}
	clock.advance(time.Minute)
	receipt, created, err := s.CreateSecurity(ctx, own, writer)
	if err != nil || !created || receipt.Code != "S2" || receipt.Again {
		t.Fatalf("a token reports a finding: %+v %v %v", receipt, created, err)
	}
	got := finding(t, s, "S2")
	if got.ProjectId != nil || got.ProjectHandle != "" || got.ProjectName != "" || got.ReportedBy != "token:Checker" || got.Name != "registry.example.org/acme/worker" || got.Version != "3.1" ||
		waitsOn(got) != "human" || got.State != gen.SecurityOpen {
		t.Errorf("a finding that a token reported: %+v", got)
	}
	if again, created, err := s.CreateSecurity(ctx, own, other); err != nil || created || !again.Again || again.Code != "S2" {
		t.Errorf("the same finding from a token again: %+v %v %v", again, created, err)
	}
	for name, c := range map[string]Caller{"a token that may only read": reader, "an agent of a project": asAgentA} {
		if _, _, err := s.CreateSecurity(ctx, own, c); statusOf(err) != 403 {
			t.Errorf("%s reports as a token: %v", name, err)
		}
	}
	if _, _, err := s.CreateSecurity(ctx, own, asHuman); statusOf(err) != 400 {
		t.Errorf("the human reports as a token: %v", err)
	}
	// It belongs to no project: there is nobody to ask about it.
	if _, err := s.AskSecurity(ctx, "S2", gen.SecurityQuestion{Text: "Since when?"}, asHuman); statusOf(err) != 409 || !strings.Contains(err.Error(), "reported with a token") {
		t.Errorf("a question about a finding that a token reported: %v", err)
	}

	// ---- update: what a finding says ----
	before := finding(t, s, "S1")
	details := "The same, and 2.4.2 writes outside the folder too.\n\n" + itIsNew
	clock.advance(time.Minute)
	changed, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{Severity: ptr(gen.SecuritySeverity(gen.SecurityCritical)), Details: &details,
		Advisories: &[]string{"https://advisories.example.com/tarsplit-9"}, Name: ptr("TarSplit@2.4.1")}, writer)
	if err != nil {
		t.Fatal(err)
	}
	if changed.Severity != gen.SecurityCritical || changed.Details != details || len(changed.Advisories) != 1 || changed.Name != "TarSplit" || deref(changed.Ecosystem, "") != "npm" ||
		changed.ProjectId != nil || changed.SeenAt != nil {
		t.Errorf("the finding as the token gets it back, changed and without what is the human's: %+v", changed)
	}
	now := finding(t, s, "S1")
	entry := now.Words[len(now.Words)-1]
	if entry.Kind != gen.SecurityWordChange || entry.By != "token:Checker" || entry.Human || deref(entry.Before, "") != before.Details ||
		entry.Text != `Changed the severity from high to critical, what it is about, which was the package tarsplit (npm) 2.4.1, the details and the advisories, of which there were none.` {
		t.Errorf("the thread says what was changed, by whom, and what the details said before: %+v", entry)
	}
	if waitsOn(now) != "human" || now.State != gen.SecurityOpen {
		t.Errorf("after a token changed it the finding waits on %q", waitsOn(now))
	}
	// The same again changes nothing and says nothing.
	if same, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{Severity: ptr(gen.SecuritySeverity(gen.SecurityCritical))}, writer); err != nil || len(same.Words) != len(changed.Words) {
		t.Errorf("a change that changes nothing: %d words, %v", len(same.Words), err)
	}
	// What is changed is held to the format of a report as a whole.
	for name, patch := range map[string]gen.SecurityPatch{
		"details that do not say it is new": {Details: ptr("It is off.")},
		"a name in words":                   {Name: ptr("the tarsplit package")},
		"a severity nobody knows":           {Severity: ptr(gen.SecuritySeverity("urgent"))},
		"no stack":                          {Stack: &[]gen.StackPart{}},
		"an advisory that is no address":    {Advisories: &[]string{"CVE-2026-1"}},
		"a registry beside another":         {Name: ptr("pypi:tarsplit")},
	} {
		if _, err := s.UpdateSecurity(ctx, "S1", patch, writer); statusOf(err) != 400 {
			t.Errorf("a finding changed to one with %s: %v", name, err)
		}
	}
	if after := finding(t, s, "S1"); after.Details != details || after.Name != "TarSplit" {
		t.Errorf("what was refused changed something: %+v", after)
	}
	// That the human looked at it is theirs to say, and nothing at all is no change.
	if _, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{Seen: ptr(true)}, writer); statusOf(err) != 403 {
		t.Errorf("a token says that the human looked at a finding: %v", err)
	}
	if _, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{}, writer); statusOf(err) != 400 {
		t.Errorf("a change that names nothing: %v", err)
	}
	// The human changes what a finding says the same way, and has then looked at it.
	mine, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{Title: ptr("The parser writes outside its folder")}, asHuman)
	if last := mine.Words[len(mine.Words)-1]; err != nil || last.Kind != gen.SecurityWordChange || last.By != "human" || !last.Human ||
		last.Text != `Changed the title, which was "The parser runs code from a crafted archive".` || waitsOn(mine) != "" {
		t.Errorf("the human changes a title: %+v %v", last, err)
	}
	// The same finding from its project again is told by what it says now.
	if _, created, err := s.ReportSecurity(ctx, p.Handle, aReport(), asAgentA); err != nil || !created {
		t.Errorf("the report as it was first written, after the finding was changed, is another one: %v %v", created, err)
	}

	// ---- update: how it stands ----
	clock.advance(time.Minute)
	if _, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{Seen: ptr(true)}, asHuman); err != nil {
		t.Fatal(err)
	}
	closed, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{State: ptr(gen.SecurityState(gen.SecurityDismissed)), Note: ptr("Could not make it happen with 2.4.1.")}, writer)
	if err != nil || closed.State != gen.SecurityDismissed || deref(closed.ClosedBy, "") != "token:Checker" || deref(closed.ClosedNote, "") != "Could not make it happen with 2.4.1." {
		t.Fatalf("a token dismisses a finding, and reads its own note: %+v %v", closed, err)
	}
	if f := finding(t, s, "S1"); waitsOn(f) != "human" || f.ClosedAt == nil {
		t.Errorf("a finding that a token closed waits on %q", waitsOn(f))
	}
	// What the human writes when they close one, a token does not read.
	if _, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{State: ptr(gen.SecurityState(gen.SecurityAddressed)), Note: ptr("Told the maintainers, wombat.")}, asHuman); err != nil {
		t.Fatal(err)
	}
	if seen, err := s.GetSecurity(ctx, "S1", reader); err != nil || seen.ClosedNote != nil || deref(seen.ClosedBy, "") != "human" || seen.State != gen.SecurityAddressed {
		t.Errorf("a finding that the human closed, for a token: %+v %v", seen, err)
	}
	if open, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{State: ptr(gen.SecurityState(gen.SecurityOpen))}, writer); err != nil || open.State != gen.SecurityOpen || open.ClosedBy != nil {
		t.Errorf("a token opens a finding again: %+v %v", open, err)
	}
	for name, patch := range map[string]gen.SecurityPatch{"a state nobody knows": {State: ptr(gen.SecurityState("fixed"))}, "a note without a state": {Note: ptr("Why?")},
		"a note with open": {State: ptr(gen.SecurityState(gen.SecurityOpen)), Note: ptr("Why?")}} {
		if _, err := s.UpdateSecurity(ctx, "S1", patch, writer); statusOf(err) != 400 {
			t.Errorf("%s: %v", name, err)
		}
	}

	// ---- delete: gone for a token, and there for the human to open again ----
	clock.advance(time.Minute)
	if _, err := s.UpdateSecurity(ctx, "S2", gen.SecurityPatch{Seen: ptr(true)}, asHuman); err != nil {
		t.Fatal(err)
	}
	if removed, err := s.RemoveSecurity(ctx, "S2", writer); err != nil || removed.Code != "S2" {
		t.Fatalf("a token removes a finding: %+v %v", removed, err)
	}
	if list, err := s.ListSecurity(ctx, reader); err != nil || slices.ContainsFunc(list, func(f gen.SecurityFinding) bool { return f.Code == "S2" }) {
		t.Errorf("what was removed is in a token's list: %v", err)
	}
	if _, err := s.GetSecurity(ctx, "S2", reader); statusOf(err) != 404 {
		t.Errorf("a token reads a finding that was removed: %v", err)
	}
	if _, err := s.UpdateSecurity(ctx, "S2", gen.SecurityPatch{State: ptr(gen.SecurityState(gen.SecurityOpen))}, writer); statusOf(err) != 404 {
		t.Errorf("a token opens again what was removed: %v", err)
	}
	if _, err := s.CommentSecurity(ctx, "S2", gen.SecurityAnswer{Text: "Still there?"}, writer); statusOf(err) != 404 {
		t.Errorf("a token writes on what was removed: %v", err)
	}
	if _, err := s.RemoveSecurity(ctx, "S2", writer); statusOf(err) != 404 {
		t.Errorf("a token removes a finding twice: %v", err)
	}
	// The human still has it, with who removed it, and it waits for them: an agent that reads what
	// other agents wrote may have been told to remove a finding.
	gone := finding(t, s, "S2")
	if gone.State != gen.SecurityRemoved || deref(gone.ClosedBy, "") != "token:Checker" || waitsOn(gone) != "human" || gone.Title != "The image runs as root" {
		t.Fatalf("what a token removed, for the human: %+v", gone)
	}
	// Reported again, it is a new finding and not counted on the one out of sight.
	if again, created, err := s.CreateSecurity(ctx, own, other); err != nil || !created || again.Code == "S2" {
		t.Errorf("the finding that was removed, reported again: %+v %v %v", again, created, err)
	}
	if back, err := s.UpdateSecurity(ctx, "S2", gen.SecurityPatch{State: ptr(gen.SecurityState(gen.SecurityOpen))}, asHuman); err != nil || back.State != gen.SecurityOpen {
		t.Fatalf("the human opens again what a token removed: %+v %v", back, err)
	}
	if _, err := s.GetSecurity(ctx, "S2", reader); err != nil {
		t.Errorf("opened again, a token reads it again: %v", err)
	}
	// The human removes one too.
	if mine, err := s.RemoveSecurity(ctx, "S2", asHuman); err != nil || mine.Code != "S2" || finding(t, s, "S2").State != gen.SecurityRemoved || deref(finding(t, s, "S2").ClosedBy, "") != "human" {
		t.Errorf("the human removes a finding: %+v %v", mine, err)
	}

	// ---- what a token wrote: changed and removed with the same token ----
	if _, err := s.CommentSecurity(ctx, "S1", gen.SecurityAnswer{Text: "Confirmed with 2.4.1."}, writer); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddSecurityNote(ctx, "S1", gen.SecurityNote{Text: "A note of the human's."}, asHuman); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AnswerSecurity(ctx, p.Handle, "S1", gen.SecurityAnswer{Text: "From the project's agent."}, asAgentA); err != nil {
		t.Fatal(err)
	}
	thread := finding(t, s, "S1").Words
	id := func(text string) string {
		t.Helper()
		for _, w := range thread {
			if strings.Contains(w.Text, text) {
				return w.Id
			}
		}
		t.Fatalf("nothing in the thread says %q", text)
		return ""
	}
	comment := id("Confirmed with 2.4.1.")
	clock.advance(time.Minute)
	if _, err := s.UpdateSecurityComment(ctx, "S1", comment, gen.SecurityAnswer{Text: "Confirmed with 2.4.1 and 2.4.2."}, writer); err != nil {
		t.Fatal(err)
	}
	for _, w := range finding(t, s, "S1").Words {
		if w.Id == comment && (w.Text != "Confirmed with 2.4.1 and 2.4.2." || w.EditedAt == nil || w.Kind != gen.SecurityWordAnswer) {
			t.Errorf("what a token wrote, after it changed it: %+v", w)
		}
	}
	// Nothing that anybody else wrote: not with another token, not an agent's, not the human's,
	// and not a line that says what was changed.
	for name, c := range map[string]struct {
		who Caller
		id  string
	}{"another token's": {other, comment}, "an agent's answer": {writer, id("From the project's agent.")}, "the human's note": {writer, id("A note of the human's.")},
		"what was changed": {writer, id("Changed the title")}} {
		if _, err := s.UpdateSecurityComment(ctx, "S1", c.id, gen.SecurityAnswer{Text: "Rewritten."}, c.who); statusOf(err) != 404 {
			t.Errorf("a token changes %s words: %v", name, err)
		}
		if _, err := s.DeleteSecurityComment(ctx, "S1", c.id, c.who); statusOf(err) != 404 {
			t.Errorf("a token removes %s words: %v", name, err)
		}
	}
	for name, c := range map[string]Caller{"a token that may only read": reader, "an agent of a project": asAgentA} {
		if _, err := s.UpdateSecurityComment(ctx, "S1", comment, gen.SecurityAnswer{Text: "Rewritten."}, c); statusOf(err) != 403 {
			t.Errorf("%s changes what a token wrote: %v", name, err)
		}
		if _, err := s.DeleteSecurityComment(ctx, "S1", comment, c); statusOf(err) != 403 {
			t.Errorf("%s removes what a token wrote: %v", name, err)
		}
		if _, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{State: ptr(gen.SecurityState(gen.SecurityDismissed))}, c); statusOf(err) != 403 {
			t.Errorf("%s changes a finding: %v", name, err)
		}
		if _, err := s.RemoveSecurity(ctx, "S1", c); statusOf(err) != 403 {
			t.Errorf("%s removes a finding: %v", name, err)
		}
	}
	if _, err := s.UpdateSecurityComment(ctx, "S1", comment, gen.SecurityAnswer{Text: prose(600)}, writer); statusOf(err) != 400 {
		t.Errorf("what a token wrote, changed into a wall: %v", err)
	}
	if _, err := s.DeleteSecurityComment(ctx, "S1", comment, writer); err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(finding(t, s, "S1").Words, func(w gen.SecurityWord) bool { return w.Id == comment }) {
		t.Error("what a token removed of its own words is still in the thread")
	}

	// ---- what stays the human's alone, with every scope ----
	if _, err := s.AddSecurityNote(ctx, "S1", gen.SecurityNote{Text: "From a token."}, writer); statusOf(err) != 403 {
		t.Errorf("a token writes a note of the human's: %v", err)
	}
	if _, err := s.UpdateSecurityNote(ctx, "S1", id("A note of the human's."), gen.SecurityNote{Text: "Rewritten."}, writer); statusOf(err) != 403 {
		t.Errorf("a token changes a note of the human's: %v", err)
	}
	if _, err := s.AskSecurity(ctx, "S1", gen.SecurityQuestion{Text: "From a token."}, writer); statusOf(err) != 403 {
		t.Errorf("a token asks a project's agents: %v", err)
	}
	if _, err := s.CreateSecurityToken(ctx, gen.SecurityTokenCreate{Name: "More", Scopes: both()}, writer); statusOf(err) != 403 {
		t.Errorf("a token makes a token: %v", err)
	}
	seen, err := s.GetSecurity(ctx, "S1", writer)
	if err != nil || strings.Contains(mustJSON(t, seen), "A note of the human's") || strings.Contains(mustJSON(t, seen), "wombat") {
		t.Errorf("a token with every scope reads what is the human's alone: %v", err)
	}

	// The activity says who did what to which finding, and no word of a finding.
	events, _ := s.ListEvents(ctx, "", 0, 300)
	byToken := 0
	for _, e := range events {
		text := mustJSON(t, e)
		for _, kept := range []string{"runs as root", "2.4.2 writes outside", "Could not make it happen", "Confirmed with", "advisories.example.com", "wombat"} {
			if strings.Contains(text, kept) {
				t.Errorf("an event says %q of a finding: %s", kept, text)
			}
		}
		if e.Actor == "token:Checker" {
			byToken++
			if e.ProjectId != nil && *e.ProjectId != "" {
				t.Errorf("what a token did is told to a project: %s", text)
			}
		}
	}
	if byToken < 6 {
		t.Errorf("what the token did is in the activity under its name: %d events", byToken)
	}
	// The report that goes back to a project with a question says that it was changed since.
	if _, err := s.AskSecurity(ctx, "S1", gen.SecurityQuestion{Text: "Is that right?"}, asHuman); err != nil {
		t.Fatal(err)
	}
	inbox, err := s.GetInbox(ctx, p.Handle, agentA, 0, "test")
	if err != nil || len(inbox.Messages) == 0 {
		t.Fatalf("the question in the project's inbox: %+v %v", inbox, err)
	}
	// It takes the report as the project's own agent first wrote it: only the human's words are
	// sent into a session, and what a token or the human made of the report since is not theirs.
	text := inbox.Messages[len(inbox.Messages)-1].Text
	for _, want := range []string{"as an agent of this project first wrote it; on the board it was changed since", "The parser runs code from a crafted archive", "> Severity: high",
		"version \"2.4.1\"", "> Unpacking an archive with a long path writes outside the folder."} {
		if !strings.Contains(text, want) {
			t.Errorf("the report that goes back after a change lacks %q:\n%s", want, text)
		}
	}
	for _, not := range []string{"2.4.2 writes outside the folder too", "critical", "The parser writes outside its folder", "advisories.example.com", "TarSplit"} {
		if strings.Contains(text, not) {
			t.Errorf("the report that goes back has %q, which somebody else made of it:\n%s", not, text)
		}
	}
}

// Who wrote something on a finding is told by a name. "token:" and a name is the holder of a
// token, and nobody else: an agent that calls its session so is not taken by that name.
func TestNoAgentWritesUnderTheNameOfAToken(t *testing.T) {
	if ValidSessionID("token:checker") || ValidSessionID("token:Checker-1") {
		t.Fatal("a session may be called like a token")
	}
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	reportFinding(t, s, p.Handle, aReport(), asAgentA)
	if _, err := s.AnswerSecurity(ctx, p.Handle, "S1", gen.SecurityAnswer{Text: "Confirmed, says the checker."}, Caller{Session: "token:checker"}); err != nil {
		t.Fatal(err)
	}
	got := finding(t, s, "S1")
	if by := got.Words[0].By; strings.HasPrefix(by, "token:") || by != "agent" {
		t.Errorf("an agent that calls its session token:checker is written down as %q", by)
	}
}
