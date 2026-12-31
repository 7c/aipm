package core

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// The human, 2026-12-31: "in /security - we will introduce tagging from tokens, if a
// securit-area-token has write permission, it can crud tags, that agent can also dismiss the
// finding". A tag is a word or two on a finding that says how far the checking of it is.

func tagsOf(f gen.SecurityFinding) []string {
	out := []string{}
	for _, tag := range f.Tags {
		out = append(out, tag.Tag)
	}
	return out
}

func TestFindingsAreTagged(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	reportFinding(t, s, p.Handle, aReport(), asAgentA)
	second := aReport()
	second.Title = "Another finding in the same package"
	reportFinding(t, s, p.Handle, second, asAgentA)
	writer, reader := holderOf(t, s, "Checker", gen.SecurityScopeRead, gen.SecurityScopeWrite), holderOf(t, s, "Reader", gen.SecurityScopeRead)
	blind := holderOf(t, s, "Writer", gen.SecurityScopeWrite)
	for _, code := range []string{"S1", "S2"} {
		if _, err := s.UpdateSecurity(ctx, code, gen.SecurityPatch{Seen: ptr(true)}, asHuman); err != nil {
			t.Fatal(err)
		}
	}
	if none := finding(t, s, "S1"); none.Tags == nil || len(none.Tags) != 0 {
		t.Fatalf("a finding without tags has a list of none: %#v", none.Tags)
	}

	// A token with write puts a tag on a finding: in small letters, with who set it and when.
	clock.advance(time.Hour)
	got, err := s.AddSecurityTag(ctx, "S1", "  Confirmed ", writer)
	if err != nil || len(got.Tags) != 1 || got.Tags[0].Tag != "confirmed" || got.Tags[0].By != "token:Checker" || got.Tags[0].At.IsZero() || got.ProjectId != nil || got.Title == "" {
		t.Fatalf("a token tags a finding, and gets it back as it reads it: %+v %v", got, err)
	}
	set := got.Tags[0].At
	// A tag is a word on the side: the finding does not wait for the human because of it.
	if f := finding(t, s, "S1"); waitsOn(f) != "" {
		t.Errorf("a tagged finding waits on %q", waitsOn(f))
	}
	// The same again changes nothing, however it is written.
	clock.advance(time.Hour)
	if same, err := s.AddSecurityTag(ctx, "s1", "CONFIRMED", writer); err != nil || len(same.Tags) != 1 || !same.Tags[0].At.Equal(set) {
		t.Errorf("the same tag again: %+v %v", same.Tags, err)
	}
	// The human tags too, with words.
	if mine, err := s.AddSecurityTag(ctx, "S1", "Needs  retest", asHuman); err != nil || !slices.Equal(tagsOf(mine), []string{"confirmed", "needs retest"}) || mine.Tags[1].By != "human" || mine.ProjectId == nil {
		t.Fatalf("the human tags a finding: %+v %v", mine.Tags, err)
	}
	// A token that reads sees the tags, with who set them.
	if seen, err := s.GetSecurity(ctx, "S1", reader); err != nil || !slices.Equal(tagsOf(seen), []string{"confirmed", "needs retest"}) || seen.Tags[1].By != "human" {
		t.Errorf("the tags for a token that reads: %+v %v", seen.Tags, err)
	}
	// A token that may only write gets back the code and how the finding stands, and nothing it says.
	back, err := s.AddSecurityTag(ctx, "S2", "confirmed", blind)
	if err != nil || back.Code != "S2" || back.State != gen.SecurityOpen || back.Title != "" || back.Details != "" || back.Name != "" || len(back.Tags) != 0 || len(back.Words) != 0 || back.Stack == nil {
		t.Errorf("what a token that may only write gets back: %+v %v", back, err)
	}
	if back, err := s.UpdateSecurity(ctx, "S2", gen.SecurityPatch{Severity: ptr(gen.SecuritySeverity(gen.SecurityLow))}, blind); err != nil || back.Title != "" || back.Severity != "" || back.Code != "S2" {
		t.Errorf("a change by a token that may only write: %+v %v", back, err)
	}

	// All tags at once: what is not named is taken off, what is new is set, what stays keeps who set it.
	clock.advance(time.Hour)
	all, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{Tags: &[]string{"Fixed Upstream", "confirmed", "fixed upstream"}}, writer)
	if err != nil || !slices.Equal(tagsOf(all), []string{"confirmed", "fixed upstream"}) || !all.Tags[0].At.Equal(set) || all.Tags[1].By != "token:Checker" {
		t.Fatalf("all tags at once: %+v %v", all.Tags, err)
	}
	if f := finding(t, s, "S1"); waitsOn(f) != "" || len(f.Words) != 0 {
		t.Errorf("tags alone make the finding wait on %q and write %d lines into its thread", waitsOn(f), len(f.Words))
	}
	// One taken off.
	if less, err := s.RemoveSecurityTag(ctx, "S1", "Fixed upstream", writer); err != nil || !slices.Equal(tagsOf(less), []string{"confirmed"}) {
		t.Fatalf("a tag taken off: %+v %v", less.Tags, err)
	}
	if _, err := s.RemoveSecurityTag(ctx, "S1", "fixed upstream", writer); statusOf(err) != 404 {
		t.Errorf("a tag taken off twice: %v", err)
	}

	// The tags there are, each with how many findings have it: the most used first.
	if _, err := s.AddSecurityTag(ctx, "S2", "poc", asHuman); err != nil {
		t.Fatal(err)
	}
	counts, err := s.ListSecurityTags(ctx, reader)
	if err != nil || len(counts) != 2 || counts[0] != (gen.SecurityTagCount{Tag: "confirmed", Count: 2}) || counts[1] != (gen.SecurityTagCount{Tag: "poc", Count: 1}) {
		t.Fatalf("the tags there are: %+v %v", counts, err)
	}
	// Called something else, on every finding that has it; one that has both keeps the new one once.
	if _, err := s.AddSecurityTag(ctx, "S2", "verified", writer); err != nil {
		t.Fatal(err)
	}
	clock.advance(time.Hour)
	renamed, err := s.RenameSecurityTag(ctx, "Confirmed", gen.SecurityTagRename{Name: " Verified "}, asHuman)
	if err != nil || len(renamed) != 2 || renamed[0] != (gen.SecurityTagCount{Tag: "verified", Count: 2}) {
		t.Fatalf("a tag renamed: %+v %v", renamed, err)
	}
	// Whoever calls a tag something else has set it: the token had written "confirmed", and
	// "verified" is the human's word.
	if one := finding(t, s, "S1"); one.Tags[0].Tag != "verified" || one.Tags[0].By != "human" || !one.Tags[0].At.After(set) {
		t.Errorf("who set a tag that was renamed: %+v", one.Tags)
	}
	if one, two := finding(t, s, "S1"), finding(t, s, "S2"); !slices.Equal(tagsOf(one), []string{"verified"}) || !slices.Contains(tagsOf(two), "verified") || slices.Contains(tagsOf(two), "confirmed") || len(two.Tags) != 2 {
		t.Errorf("after the rename: %v and %v", tagsOf(one), tagsOf(two))
	}
	if _, err := s.RenameSecurityTag(ctx, "nosuchtag", gen.SecurityTagRename{Name: "other"}, writer); statusOf(err) != 404 {
		t.Errorf("a tag that no finding has, renamed: %v", err)
	}
	// Taken off every finding.
	if left, err := s.DeleteSecurityTag(ctx, "verified", writer); err != nil || len(left) != 1 || left[0].Tag != "poc" {
		t.Fatalf("a tag removed everywhere: %+v %v", left, err)
	}
	if _, err := s.DeleteSecurityTag(ctx, "verified", writer); statusOf(err) != 404 {
		t.Errorf("a tag removed twice: %v", err)
	}

	// What a tag looks like, and how many a finding has.
	for name, tag := range map[string]string{"nothing": "  ", "41 characters": strings.Repeat("a", 41), "a slash": "a/b", "a comma": "a,b", "a line break": "a\nb/c", "a quote": `a"b`,
		// Signs alone are no word, and two of them are parts of an address.
		"a dot": ".", "two dots": "..", "a hash": "#", "a dash": "-", "a colon": ":", "signs": ".-_:",
		// What cannot be seen makes two tags that look the same.
		"a filler that is a letter": "\u3164", "a tag with a filler": "confirmed\u3164", "another filler": "\u115fx", "a zero-width joiner": "con\u200dfirmed"} {
		if _, err := s.AddSecurityTag(ctx, "S1", tag, writer); statusOf(err) != 400 {
			t.Errorf("a tag with %s: %v", name, err)
		}
	}
	for _, fine := range []string{"cve-2026-0001", "c++", "stage: poc", "ß-test", "#1", "2.4.x"} {
		if _, err := s.AddSecurityTag(ctx, "S1", fine, writer); err != nil {
			t.Errorf("the tag %q: %v", fine, err)
		}
	}
	// Wide letters are the letters: one tag, not two that look alike.
	if wide, err := s.AddSecurityTag(ctx, "S1", "ｃ＋＋　ｗｉｄｅ", writer); err != nil || !slices.Contains(tagsOf(wide), "c++ wide") {
		t.Errorf("a tag in wide letters: %v %v", tagsOf(wide), err)
	}
	many := []string{"t1", "t2", "t3", "t4", "t5", "t6", "t7", "t8", "t9", "t10", "t11", "t12", "t13"}
	if _, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{Tags: &many}, writer); statusOf(err) != 400 || !strings.Contains(err.Error(), "at most 12") {
		t.Errorf("thirteen tags: %v", err)
	}
	if full, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{Tags: ptr(many[:12])}, writer); err != nil || len(full.Tags) != 12 {
		t.Fatalf("twelve tags: %v", err)
	}
	if _, err := s.AddSecurityTag(ctx, "S1", "one more", writer); statusOf(err) != 400 {
		t.Errorf("a thirteenth tag: %v", err)
	}
	if none, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{Tags: &[]string{}}, writer); err != nil || len(none.Tags) != 0 {
		t.Errorf("no tags at all: %+v %v", none.Tags, err)
	}

	// Who may: a token that only reads changes no tag, and no agent of a project reaches any.
	for name, c := range map[string]Caller{"a token that may only read": reader, "an agent of a project": asAgentA} {
		if _, err := s.AddSecurityTag(ctx, "S1", "mine", c); statusOf(err) != 403 {
			t.Errorf("%s tags a finding: %v", name, err)
		}
		if _, err := s.RemoveSecurityTag(ctx, "S2", "poc", c); statusOf(err) != 403 {
			t.Errorf("%s takes a tag off: %v", name, err)
		}
		if _, err := s.RenameSecurityTag(ctx, "poc", gen.SecurityTagRename{Name: "proof"}, c); statusOf(err) != 403 {
			t.Errorf("%s renames a tag: %v", name, err)
		}
		if _, err := s.DeleteSecurityTag(ctx, "poc", c); statusOf(err) != 403 {
			t.Errorf("%s removes a tag everywhere: %v", name, err)
		}
		if _, err := s.UpdateSecurity(ctx, "S2", gen.SecurityPatch{Tags: &[]string{"mine"}}, c); statusOf(err) != 403 {
			t.Errorf("%s sets the tags of a finding: %v", name, err)
		}
	}
	if _, err := s.ListSecurityTags(ctx, asAgentA); statusOf(err) != 403 {
		t.Errorf("an agent of a project lists the tags: %v", err)
	}
	if _, err := s.ListSecurityTags(ctx, blind); statusOf(err) != 403 {
		t.Errorf("a token that may only write lists the tags: %v", err)
	}
	if mine, err := s.ListSecurityTags(ctx, asHuman); err != nil || len(mine) != 1 {
		t.Errorf("the human lists the tags: %+v %v", mine, err)
	}

	// What was removed is gone for a token: it tags nothing there, and its tags are not counted for it.
	if _, err := s.RemoveSecurity(ctx, "S2", asHuman); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddSecurityTag(ctx, "S2", "late", writer); statusOf(err) != 404 {
		t.Errorf("a token tags what was removed: %v", err)
	}
	if counts, err := s.ListSecurityTags(ctx, reader); err != nil || len(counts) != 0 {
		t.Errorf("the tags of what was removed, for a token: %+v %v", counts, err)
	}
	if counts, err := s.ListSecurityTags(ctx, asHuman); err != nil || len(counts) != 1 {
		t.Errorf("the tags of what was removed, for the human: %+v %v", counts, err)
	}
	// Nor does it rename or take off a tag there: for it no finding has that tag, whether one
	// that was removed has it or not.
	if _, err := s.RenameSecurityTag(ctx, "poc", gen.SecurityTagRename{Name: "proof"}, writer); statusOf(err) != 404 {
		t.Errorf("a token renames a tag of what was removed: %v", err)
	}
	if _, err := s.DeleteSecurityTag(ctx, "poc", writer); statusOf(err) != 404 {
		t.Errorf("a token takes a tag off what was removed: %v", err)
	}
	if two := finding(t, s, "S2"); !slices.Equal(tagsOf(two), []string{"poc"}) {
		t.Errorf("the tags of what was removed, after a token tried: %v", tagsOf(two))
	}

	// The search finds a finding by its tag, and the activity names no tag.
	if _, err := s.AddSecurityTag(ctx, "S1", "wombat-checked", writer); err != nil {
		t.Fatal(err)
	}
	if res, err := s.Search(ctx, SearchFor{Words: "wombat-checked where:tags kind:finding"}, asHuman); err != nil || len(res.Hits) != 1 || res.Hits[0].Where != "tags" || res.Hits[0].Url != "/security?open=S1" {
		t.Errorf("a finding by its tag: %+v %v", res.Hits, err)
	}
	events, _ := s.ListEvents(ctx, "", 0, 300)
	tagged := 0
	for _, e := range events {
		if e.Type != "security.tagged" {
			continue
		}
		tagged++
		if text := mustJSON(t, e); strings.Contains(text, "wombat") || strings.Contains(text, "verified") || strings.Contains(text, "poc") {
			t.Errorf("an event names a tag: %s", text)
		}
	}
	if tagged < 6 {
		t.Errorf("tagging is in the activity: %d events", tagged)
	}
}
