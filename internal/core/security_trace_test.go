package core

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// What a second look before 0.16.0 found in what a token with write does: ways to change
// something without a trace that the human would see, and ways to learn what it may not read.
func TestWhatATokenChangesLeavesATrace(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	reportFinding(t, s, p.Handle, aReport(), asAgentA)
	writer, reader := holderOf(t, s, "Checker", gen.SecurityScopeRead, gen.SecurityScopeWrite), holderOf(t, s, "Reader", gen.SecurityScopeRead)
	dismissed, open := ptr(gen.SecurityState(gen.SecurityDismissed)), ptr(gen.SecurityState(gen.SecurityOpen))
	last := func() gen.SecurityWord {
		t.Helper()
		words := finding(t, s, "S1").Words
		if len(words) == 0 {
			t.Fatal("the thread is empty")
		}
		return words[len(words)-1]
	}

	// The human closes it, with why. A token does not write its own words over theirs.
	if _, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{State: dismissed, Note: ptr("Not ours, says the human.")}, asHuman); err != nil {
		t.Fatal(err)
	}
	if line := last(); line.Kind != gen.SecurityWordChange || line.Text != "Changed how it stands from open to dismissed." || line.By != "human" || line.Before != nil {
		t.Errorf("the human's closing in the thread: %+v", line)
	}
	if _, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{State: dismissed, Note: ptr("Says the token.")}, writer); statusOf(err) != 409 || !strings.Contains(err.Error(), "open it again first") {
		t.Errorf("a token writes over what the human wrote when they closed it: %v", err)
	}
	if f := finding(t, s, "S1"); deref(f.ClosedNote, "") != "Not ours, says the human." || deref(f.ClosedBy, "") != "human" {
		t.Fatalf("what the human wrote is still there: %+v", f)
	}
	// It may open it again: then the thread keeps who had closed it and what they wrote, for the
	// human; the token reads the line and not the human's words.
	clock.advance(time.Minute)
	if _, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{State: open}, writer); err != nil {
		t.Fatal(err)
	}
	if line := last(); line.Text != "Changed how it stands from dismissed to open." || line.By != "token:Checker" || deref(line.Before, "") != "Dismissed by you: Not ours, says the human." {
		t.Errorf("a token opens again what the human closed: %+v", line)
	}
	if f := finding(t, s, "S1"); waitsOn(f) != "human" || f.ClosedBy != nil {
		t.Errorf("after it the finding waits on %q", waitsOn(f))
	}
	seen, err := s.GetSecurity(ctx, "S1", reader)
	if err != nil || strings.Contains(mustJSON(t, seen), "says the human") {
		t.Errorf("a token reads what the human wrote when they closed it, from the thread: %v", err)
	}
	if line := seen.Words[len(seen.Words)-1]; line.Text != "Changed how it stands from dismissed to open." || line.Before != nil {
		t.Errorf("the line as a token reads it: %+v", line)
	}
	// A token closes it and then says something else of it: both are in the thread.
	if _, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{State: dismissed, Note: ptr("Could not make it happen.")}, writer); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{State: dismissed, Note: ptr("It needs a flag that is off by default.")}, writer); err != nil {
		t.Fatal(err)
	}
	if line := last(); line.Text != "Changed what was written when it was dismissed." || deref(line.Before, "") != "Dismissed by the token Checker: Could not make it happen." {
		t.Errorf("a token changes what it wrote when it closed a finding: %+v", line)
	}
	// What a token wrote then, a token reads.
	if seen, _ := s.GetSecurity(ctx, "S1", reader); deref(seen.Words[len(seen.Words)-1].Before, "") == "" || deref(seen.ClosedNote, "") != "It needs a flag that is off by default." {
		t.Errorf("what a token wrote when it closed a finding, for a token: %+v", seen.Words[len(seen.Words)-1])
	}
	// The same words again are no change. The human, for their part, does not write over a token's words either.
	before := len(finding(t, s, "S1").Words)
	if _, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{State: dismissed, Note: ptr("It needs a flag that is off by default.")}, writer); err != nil || len(finding(t, s, "S1").Words) != before {
		t.Errorf("the same note again: %v", err)
	}
	if _, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{State: dismissed, Note: ptr("Mine now.")}, asHuman); statusOf(err) != 409 {
		t.Errorf("the human writes over what a token wrote when it closed a finding: %v", err)
	}
	if _, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{State: open}, asHuman); err != nil {
		t.Fatal(err)
	}

	// What a token wrote on a finding, changed and removed: the words as they were stay in the thread.
	if _, err := s.CommentSecurity(ctx, "S1", gen.SecurityAnswer{Text: "Confirmed, it is critical."}, writer); err != nil {
		t.Fatal(err)
	}
	comment := last().Id
	if _, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{Seen: ptr(true)}, asHuman); err != nil {
		t.Fatal(err)
	}
	clock.advance(time.Minute)
	if _, err := s.UpdateSecurityComment(ctx, "S1", comment, gen.SecurityAnswer{Text: "Not confirmed after all."}, writer); err != nil {
		t.Fatal(err)
	}
	if line, f := last(), finding(t, s, "S1"); line.Text != "Changed what it wrote here." || deref(line.Before, "") != "Confirmed, it is critical." || waitsOn(f) != "human" {
		t.Errorf("a token changes what it wrote: %+v, the finding waits on %q", line, waitsOn(f))
	}
	if _, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{Seen: ptr(true)}, asHuman); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteSecurityComment(ctx, "S1", comment, writer); err != nil {
		t.Fatal(err)
	}
	if line, f := last(), finding(t, s, "S1"); line.Text != "Removed what it wrote here." || deref(line.Before, "") != "Not confirmed after all." || waitsOn(f) != "human" ||
		slices.ContainsFunc(f.Words, func(w gen.SecurityWord) bool { return w.Id == comment }) {
		t.Errorf("a token removes what it wrote: %+v, the finding waits on %q", line, waitsOn(f))
	}
	// A line that says what was changed is nobody's to change or remove.
	if _, err := s.DeleteSecurityComment(ctx, "S1", last().Id, writer); statusOf(err) != 404 {
		t.Errorf("a token removes a line of the record: %v", err)
	}

	// A part that took a word from the part beside it is another part: the thread says so, and
	// the change is made.
	service := aReport()
	service.Title, service.Kind, service.Name, service.Version, service.Ecosystem = "The admin page answers without a login", gen.SecurityService, "Acme API", "v2 beta", nil
	service.Stack = []gen.StackPart{{Name: "curl", Version: "8.5.0 on Debian"}, {Name: "kernel", Version: "6.8"}}
	reportFinding(t, s, p.Handle, service, asAgentA)
	moved, err := s.UpdateSecurity(ctx, "S2", gen.SecurityPatch{Name: ptr("Acme API v2"), Version: ptr("beta"), Stack: &[]gen.StackPart{{Name: "curl 8.5.0", Version: "on Debian"}, {Name: "kernel", Version: "6.8"}}}, writer)
	if err != nil || moved.Name != "Acme API v2" || moved.Version != "beta" || moved.Stack[0].Name != "curl 8.5.0" {
		t.Fatalf("a name that took a word from its version: %+v %v", moved, err)
	}
	if line := moved.Words[len(moved.Words)-1]; line.Text != "Changed what it is about, which was the service Acme API v2 beta and the stack, which was curl 8.5.0 on Debian, kernel 6.8." {
		t.Errorf("what the thread says of it: %q", line.Text)
	}
}

// A refusal is no way to read: what a token that may only write is told names a finding by its
// code, and nothing that the finding says.
func TestATokenThatMayNotReadLearnsNothingFromARefusal(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	service := aReport()
	service.Kind, service.Name, service.Ecosystem = gen.SecurityService, "Acme Mail", nil
	reportFinding(t, s, p.Handle, service, asAgentA)
	blind := holderOf(t, s, "Writer", gen.SecurityScopeWrite)
	twelve := []string{"t1", "t2", "t3", "t4", "t5", "t6", "t7", "t8", "t9", "t10", "t11", "t12"}
	if _, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{Tags: &twelve}, blind); err != nil {
		t.Fatal(err)
	}
	_, noTag := s.RemoveSecurityTag(ctx, "S1", "nosuch", blind)
	_, tooMany := s.AddSecurityTag(ctx, "S1", "one more", blind)
	_, noComment := s.UpdateSecurityComment(ctx, "S1", "sew_nosuch", gen.SecurityAnswer{Text: "x"}, blind)
	_, noVersion := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{Version: ptr("")}, blind)
	_, asPackage := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{Kind: ptr(gen.SecurityKind(gen.SecurityPackage))}, blind)
	_, noNote := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{State: ptr(gen.SecurityState(gen.SecurityOpen)), Note: ptr("x")}, blind)
	for name, err := range map[string]error{"a tag that is not there": noTag, "a thirteenth tag": tooMany, "a comment that is not there": noComment, "no version": noVersion,
		"a service as a package": asPackage, "a note with open": noNote} {
		if err == nil {
			t.Errorf("%s was taken", name)
			continue
		}
		for _, theirs := range []string{"parser", "crafted archive", "Acme", "2.4.1", "node", "Debian", "long path"} {
			if strings.Contains(err.Error(), theirs) {
				t.Errorf("the refusal of %s says %q of the finding: %v", name, theirs, err)
			}
		}
	}
	if !strings.Contains(noTag.Error(), "the finding S1") || statusOf(noVersion) != 400 || !strings.Contains(noVersion.Error(), "The format: ") {
		t.Errorf("what such a refusal says: %v / %v", noTag, noVersion)
	}
	// Whoever reads the list is told as before, with what is missing.
	reader := holderOf(t, s, "Checker", gen.SecurityScopeRead, gen.SecurityScopeWrite)
	if _, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{Version: ptr("")}, reader); err == nil || !strings.Contains(err.Error(), "which version of Acme Mail") {
		t.Errorf("the refusal for a token that reads: %v", err)
	}
}
