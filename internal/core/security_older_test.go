package core

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// What a third look before 0.16.0 found in the fixes of the second one.

// A finding that was reported before reports had to say that they are new, and name a registry,
// is still changed: a change is refused for what it gets wrong, not for what the finding lacked
// already.
func TestAFindingFromBeforeTheFormatIsStillChanged(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	reportFinding(t, s, p.Handle, aReport(), asAgentA)
	reportFinding(t, s, p.Handle, func() gen.SecurityReport { r := aReport(); r.Title = "A finding as they are reported now"; return r }(), asAgentA)
	writer, blind := holderOf(t, s, "Checker", gen.SecurityScopeRead, gen.SecurityScopeWrite), holderOf(t, s, "Writer", gen.SecurityScopeWrite)
	// As it was kept then: nothing that says it is new, and no registry beside the name.
	if _, err := s.db.ExecContext(ctx, `UPDATE security_findings SET details = ?, ecosystem = '' WHERE seq = 1`, "Unpacking an archive with a long path writes outside the folder."); err != nil {
		t.Fatal(err)
	}

	low := gen.SecuritySeverity(gen.SecurityLow)
	got, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{Severity: &low}, asHuman)
	if err != nil || got.Severity != gen.SecurityLow || got.Name != "tarsplit" || got.Ecosystem != nil {
		t.Fatalf("the human changes how severe an older finding is: %+v %v", got, err)
	}
	if line := got.Words[len(got.Words)-1]; line.Text != "Changed the severity from high to low." {
		t.Errorf("what the thread says of it: %q", line.Text)
	}
	if _, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{Advisories: &[]string{"https://advisories.example.com/tarsplit-9"}}, writer); err != nil {
		t.Errorf("a token adds an advisory to an older finding: %v", err)
	}
	if _, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{Title: ptr("The parser writes outside the folder")}, blind); err != nil {
		t.Errorf("a token that may only write changes the title of an older finding: %v", err)
	}
	// What a change gets wrong itself is refused as ever.
	if _, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{Title: ptr("")}, asHuman); statusOf(err) != 400 || !strings.Contains(err.Error(), "it has no title") {
		t.Errorf("a change that takes the title off an older finding: %v", err)
	}
	if _, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{Name: ptr("left-pad")}, asHuman); statusOf(err) != 400 || !strings.Contains(err.Error(), "left-pad does not say which registry") {
		t.Errorf("another package for an older finding, without its registry: %v", err)
	}
	// And a change can bring it into the format.
	details := "Unpacking an archive with a long path writes outside the folder.\n\n" + itIsNew
	got, err = s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{Ecosystem: ptr("npm"), Details: &details}, asHuman)
	if err != nil || deref(got.Ecosystem, "") != "npm" || !SaysNew(got.Details) {
		t.Fatalf("an older finding gets its registry and says that it is new: %+v %v", got, err)
	}
	// What is in the format stays in it: now the paragraph cannot be taken out again.
	for _, code := range []string{"S1", "S2"} {
		if _, err := s.UpdateSecurity(ctx, code, gen.SecurityPatch{Details: ptr("It writes outside the folder.")}, writer); statusOf(err) != 400 || !strings.Contains(err.Error(), "do not say that it is new") {
			t.Errorf("a change that takes the paragraph on being new out of %s: %v", code, err)
		}
	}
}

// What a report is about reads the same when it is read again: a finding is read again with
// every change of a part of it, and its name must not become another one by that.
func TestAReportReadAgainIsTheSame(t *testing.T) {
	for _, c := range []struct {
		kind                 gen.SecurityKind
		ecosystem, name      string
		wantEco, wantName    string
		wantVersion, refused string
	}{
		{gen.SecurityPackage, "", "npm:npm:lodash", "npm", "lodash", "", ""},
		{gen.SecurityPackage, "npm", "npm:npm:lodash", "npm", "lodash", "", ""},
		{gen.SecurityPackage, "", "NPM: Node:Lodash@4.17.21", "npm", "Lodash", "4.17.21", ""},
		{gen.SecurityPackage, "", "generic:go:thing", "", "", "", "says two registries"},
		{gen.SecurityPackage, "", "pkg:generic/go:thing", "", "", "", "says two registries"},
		{gen.SecurityPackage, "", "pkg:npm/npm:lodash@1.0.0", "npm", "lodash", "1.0.0", ""},
		{gen.SecurityPackage, "npm", "lodash@1@2", "npm", "lodash", "2", ""},
		{gen.SecurityPackage, "pypi", "requests==2.31.0==1", "pypi", "requests", "2.31.0==1", ""},
		{gen.SecurityPackage, "", "maven:org.example:lib:1.0:2.0", "maven", "org.example:lib", "2.0", ""},
		{gen.SecurityPackage, "", "go:github.com/gorilla/mux@v1.8.0", "go", "github.com/gorilla/mux", "v1.8.0", ""},
		{gen.SecurityPackage, "npm", "@angular/core@17", "npm", "@angular/core", "17", ""},
		{gen.SecurityImage, "", "nginx:1.2:3", "", "nginx", "3", ""},
		{gen.SecurityImage, "", "registry.example.org:5000/acme/worker:3.1", "", "registry.example.org:5000/acme/worker", "3.1", ""},
	} {
		in := aReport()
		in.Kind, in.Name, in.Version, in.Ecosystem = c.kind, c.name, "", nil
		if c.ecosystem != "" {
			in.Ecosystem = ptr(c.ecosystem)
		}
		// One that names no version with its name says it beside it.
		if c.wantVersion == "" {
			in.Version, c.wantVersion = "9.9", "9.9"
		}
		first, problems := readReport(in)
		if c.refused != "" {
			if !slices.ContainsFunc(problems, func(p string) bool { return strings.Contains(p, c.refused) }) {
				t.Errorf("%q of %q: want it refused (%s), got %q of %q, %v", c.name, c.ecosystem, c.refused, first.Name, deref(first.Ecosystem, ""), problems)
			}
			continue
		}
		if len(problems) > 0 || first.Name != c.wantName || deref(first.Ecosystem, "") != c.wantEco || first.Version != c.wantVersion {
			t.Errorf("%q of %q: %q of %q, version %q, %v", c.name, c.ecosystem, first.Name, deref(first.Ecosystem, ""), first.Version, problems)
			continue
		}
		again, problems := readReport(first)
		if len(problems) > 0 || again.Name != first.Name || deref(again.Ecosystem, "") != deref(first.Ecosystem, "") || again.Version != first.Version {
			t.Errorf("%q read again: %q of %q, version %q, %v", c.name, again.Name, deref(again.Ecosystem, ""), again.Version, problems)
		}
	}
}

// Whether somebody else closed a finding is said before their words are looked at: the holder of
// a token would otherwise try out what the human wrote. And a token is known by itself, not by
// what it is called.
func TestWhoClosedAFindingIsAskedBeforeWhatTheyWrote(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	reportFinding(t, s, p.Handle, aReport(), asAgentA)
	dismissed, open := ptr(gen.SecurityState(gen.SecurityDismissed)), ptr(gen.SecurityState(gen.SecurityOpen))
	made := makeToken(t, s, gen.SecurityTokenCreate{Name: "Checker", Scopes: both()})
	holder := func(value string) Caller {
		t.Helper()
		who, err := s.SecurityTokenAccess(ctx, value, "203.0.113.7")
		if err != nil {
			t.Fatal(err)
		}
		return Caller{Token: who}
	}
	writer, blind := holder(made.Token), holderOf(t, s, "Writer", gen.SecurityScopeWrite)

	if _, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{State: dismissed, Note: ptr("Not ours.")}, asHuman); err != nil {
		t.Fatal(err)
	}
	// The same refusal for the right words and for wrong ones, and it says who closed it.
	for _, guess := range []string{"Not ours.", "Something else."} {
		for name, who := range map[string]Caller{"a token": writer, "a token that may only write": blind} {
			_, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{State: dismissed, Note: &guess}, who)
			if statusOf(err) != 409 || !strings.Contains(err.Error(), "dismissed already, by the human") || strings.Contains(err.Error(), "by you") {
				t.Errorf("%s says %q of what the human closed: %v", name, guess, err)
			}
		}
	}
	// The human says the same again, or something else: theirs to say.
	words := len(finding(t, s, "S1").Words)
	if _, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{State: dismissed, Note: ptr("Not ours.")}, asHuman); err != nil || len(finding(t, s, "S1").Words) != words {
		t.Errorf("the human says the same again: %v", err)
	}
	if _, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{State: open}, asHuman); err != nil {
		t.Fatal(err)
	}

	// A token closes it, and gets another name: it is still the one that closed it.
	if _, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{State: dismissed, Note: ptr("Could not make it happen.")}, writer); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateSecurityToken(ctx, made.Id, gen.SecurityTokenPatch{Name: ptr("Verifier")}, asHuman); err != nil {
		t.Fatal(err)
	}
	renamed := holder(made.Token)
	if _, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{State: dismissed, Note: ptr("It needs a flag that is off.")}, renamed); err != nil {
		t.Errorf("a token that got another name changes what it wrote when it closed a finding: %v", err)
	}
	// Another token that is called what that one was called is not it.
	other := holderOf(t, s, "Checker", gen.SecurityScopeRead, gen.SecurityScopeWrite)
	if _, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{State: dismissed, Note: ptr("Mine now.")}, other); statusOf(err) != 409 {
		t.Errorf("a token with the name that the closing one had writes over its words: %v", err)
	}
	if f := finding(t, s, "S1"); deref(f.ClosedNote, "") != "It needs a flag that is off." {
		t.Errorf("what was written when it was closed: %q", deref(f.ClosedNote, ""))
	}
}

// The holder of a token reads what a finding said before a change. Only what the human wrote
// when they closed it is kept from it, and not what happens to begin like that.
func TestATokenReadsWhatAFindingSaidBefore(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	report := aReport()
	before := "Reported by your scanner: unpacking an archive with a long path writes outside the folder.\n\n" + itIsNew
	report.Details = before
	reportFinding(t, s, p.Handle, report, asAgentA)
	reader := holderOf(t, s, "Reader", gen.SecurityScopeRead)
	if _, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{Details: ptr("It writes outside the folder.\n\n" + itIsNew)}, asHuman); err != nil {
		t.Fatal(err)
	}
	seen, err := s.GetSecurity(ctx, "S1", reader)
	if err != nil {
		t.Fatal(err)
	}
	if line := seen.Words[len(seen.Words)-1]; line.Text != "Changed the details." || deref(line.Before, "") != before {
		t.Errorf("what the details said before, for a token: %+v", line)
	}
	// What the human wrote when they closed it stays theirs, in the line that keeps it.
	dismissed, open := ptr(gen.SecurityState(gen.SecurityDismissed)), ptr(gen.SecurityState(gen.SecurityOpen))
	for _, change := range []gen.SecurityPatch{{State: dismissed, Note: ptr("Their scanner is wrong, says the human.")}, {State: dismissed, Note: ptr("And ours too, says the human.")}, {State: open}} {
		if _, err := s.UpdateSecurity(ctx, "S1", change, asHuman); err != nil {
			t.Fatal(err)
		}
	}
	if seen, err = s.GetSecurity(ctx, "S1", reader); err != nil || strings.Contains(mustJSON(t, seen), "says the human") {
		t.Errorf("a token reads what the human wrote when they closed it: %v", err)
	}
	if own := finding(t, s, "S1"); !strings.Contains(mustJSON(t, own), "Their scanner is wrong, says the human.") || !strings.Contains(mustJSON(t, own), "And ours too, says the human.") {
		t.Errorf("the human reads what they wrote when they closed it, in the thread")
	}
}

// The same words again are no change of what a token wrote: no line, no time of a change, and
// nothing that says it changed something.
func TestTheSameWordsAgainChangeNothingOfWhatATokenWrote(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	reportFinding(t, s, p.Handle, aReport(), asAgentA)
	writer := holderOf(t, s, "Checker", gen.SecurityScopeRead, gen.SecurityScopeWrite)
	if _, err := s.CommentSecurity(ctx, "S1", gen.SecurityAnswer{Text: "Confirmed with 2.4.1."}, writer); err != nil {
		t.Fatal(err)
	}
	words := finding(t, s, "S1").Words
	comment := words[len(words)-1].Id
	if _, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{Seen: ptr(true)}, asHuman); err != nil {
		t.Fatal(err)
	}
	events := len(eventsOfType(t, s, "", "security.commented"))
	clock.advance(time.Minute)
	if got, err := s.UpdateSecurityComment(ctx, "S1", comment, gen.SecurityAnswer{Text: " Confirmed with 2.4.1.\n"}, writer); err != nil || got.Code != "S1" {
		t.Fatalf("the same words again: %+v %v", got, err)
	}
	f := finding(t, s, "S1")
	if len(f.Words) != len(words) || f.Words[len(f.Words)-1].EditedAt != nil || waitsOn(f) != "" {
		t.Errorf("after the same words again: %d lines, changed at %v, waits on %q", len(f.Words), f.Words[len(f.Words)-1].EditedAt, waitsOn(f))
	}
	if now := len(eventsOfType(t, s, "", "security.commented")); now != events {
		t.Errorf("the same words again are told as a change: %d events, before %d", now, events)
	}
}

// A tag is found by its name as it is kept, however the name is written where it is asked for.
func TestATagIsFoundHoweverItsNameIsWritten(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	reportFinding(t, s, p.Handle, aReport(), asAgentA)
	wide := "ｃｏｎｆｉｒｍｅｄ"
	if got, err := s.AddSecurityTag(ctx, "S1", wide, asHuman); err != nil || !slices.Equal(tagsOf(got), []string{"confirmed"}) {
		t.Fatalf("a tag in wide letters: %v %v", tagsOf(got), err)
	}
	if got, err := s.RenameSecurityTag(ctx, wide, gen.SecurityTagRename{Name: "Verified"}, asHuman); err != nil || len(got) != 1 || got[0].Tag != "verified" {
		t.Errorf("a tag renamed by its name in wide letters: %+v %v", got, err)
	}
	if got, err := s.RemoveSecurityTag(ctx, "S1", "ＶＥＲＩＦＩＥＤ", asHuman); err != nil || len(got.Tags) != 0 {
		t.Errorf("a tag taken off by its name in wide letters: %v %v", tagsOf(got), err)
	}
	if _, err := s.AddSecurityTag(ctx, "S1", "needs　retest", asHuman); err != nil {
		t.Fatal(err)
	}
	if got, err := s.DeleteSecurityTag(ctx, " Needs　 Retest ", asHuman); err != nil || len(got) != 0 {
		t.Errorf("a tag removed everywhere by its name with a wide space: %+v %v", got, err)
	}
}

// A board that ran a build on the way to 0.16.0 has the first half of what that version adds to
// the Security list, with what was written on it then: the human's notes were marked by a
// column of their own. It is brought along, notes and all, and everything that came after works
// on it.
func TestABoardFromTheWayToThisVersionIsBroughtAlong(t *testing.T) {
	const onTheWay = 32
	dir := t.TempDir()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "aipm.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range append(append([]string{}, migrations[:onTheWay]...),
		`INSERT INTO security_findings (id, seq, project_handle, project_name, same, title, severity, kind, name, version, details, state, closed_at, closed_note, reported_by, created_at, updated_at, ecosystem)
		 VALUES ('sec_old', 1, '0x1', 'Shop', 'x', 'The parser runs code from a crafted archive', 'high', 'package', 'tarsplit', '2.4.1', 'It writes outside the folder.', 'dismissed',
		 '2026-11-19T08:00:00Z', 'Not ours.', 'claude:s1', '2026-11-19T07:00:00Z', '2026-11-19T08:00:00Z', 'npm')`,
		`INSERT INTO security_words (id, finding_id, author, human, body, created_at, note) VALUES ('sew_asked', 'sec_old', 'human', 1, 'Since when?', '2026-11-19T07:10:00Z', 0)`,
		`INSERT INTO security_words (id, finding_id, author, human, body, created_at, note, edited_at) VALUES ('sew_noted', 'sec_old', 'human', 1, 'Told the maintainers.', '2026-11-19T07:20:00Z', 1, '2026-11-19T07:30:00Z')`,
		`INSERT INTO security_tokens (id, name, token, hash, can_read, can_write, created_at) VALUES ('stk_then', 'Checker', 'aipmsec_`+strings.Repeat("ab", 32)+`', '`+secretHash("aipmsec_"+strings.Repeat("ab", 32))+`', 1, 1, '2026-11-19T07:00:00Z')`,
		`INSERT INTO security_words (id, finding_id, author, human, body, created_at, note) VALUES ('sew_checked', 'sec_old', 'token:Checker', 0, 'Confirmed with 2.4.1.', '2026-11-19T07:40:00Z', 0)`,
		fmt.Sprintf(`PRAGMA user_version = %d`, onTheWay)) {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()

	clock := &fakeClock{t: time.Date(2026, 11, 19, 9, 0, 0, 0, time.UTC)}
	s, err := Open(Options{DataDir: dir, Version: "test", Now: clock.now})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	f := finding(t, s, "S1")
	if len(f.Words) != 3 || f.Words[0].Kind != gen.SecurityWordQuestion || f.Words[1].Kind != gen.SecurityWordNote || f.Words[1].Text != "Told the maintainers." || f.Words[1].EditedAt == nil ||
		f.Words[2].Kind != gen.SecurityWordAnswer || f.Words[2].By != "token:Checker" {
		t.Fatalf("what was written on it then: %+v", f.Words)
	}
	var marked int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('security_words') WHERE name = 'note'`).Scan(&marked); err != nil || marked != 0 {
		t.Errorf("the column that marked a note then is still there: %d %v", marked, err)
	}
	// What came after: tags, a token that opens it again, and the line that keeps who had closed it.
	if got, err := s.AddSecurityTag(ctx, "S1", "confirmed", asHuman); err != nil || !slices.Equal(tagsOf(got), []string{"confirmed"}) {
		t.Errorf("a tag on it: %v %v", tagsOf(got), err)
	}
	if _, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{State: ptr(gen.SecurityState(gen.SecurityDismissed)), Note: ptr("Not ours, and told them.")}, asHuman); err != nil {
		t.Errorf("the human changes what they wrote when they closed it then: %v", err)
	}
	// The token of then still works, and what it wrote then is its own to change.
	then, err := s.SecurityTokenAccess(ctx, "aipmsec_"+strings.Repeat("ab", 32), "203.0.113.7")
	if err != nil {
		t.Fatal(err)
	}
	writer := Caller{Token: then}
	if _, err := s.UpdateSecurityComment(ctx, "S1", "sew_checked", gen.SecurityAnswer{Text: "Confirmed with 2.4.1 and 2.4.2."}, writer); err != nil {
		t.Errorf("a token changes what it wrote then: %v", err)
	}
	opened, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{State: ptr(gen.SecurityState(gen.SecurityOpen))}, writer)
	if err != nil || opened.State != gen.SecurityOpen {
		t.Fatalf("a token opens it again: %+v %v", opened, err)
	}
	if line := finding(t, s, "S1").Words; deref(line[len(line)-1].Before, "") != "Dismissed by you: Not ours, and told them." {
		t.Errorf("the line that keeps how it stood: %+v", line[len(line)-1])
	}
	if _, err := s.UpdateSecurityNote(ctx, "S1", "sew_noted", gen.SecurityNote{Text: "Told the maintainers, twice."}, asHuman); err != nil {
		t.Errorf("the human changes a note of then: %v", err)
	}
}
