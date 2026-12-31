package core

import (
	"strings"
	"testing"

	"github.com/7c/aipm/internal/api/gen"
)

// The human, 2026-12-31: agents "shall do search packages unpublished builds and official
// commits for officially aknowledgement of the bug and do NOT post these including existing CVE
// MITRE, even including existing issues about same bug … instruct to keep security for new
// stuff". The server cannot look it up; it holds a report to saying that its agent did.

func TestAReportSaysThatTheFindingIsNew(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	const what = "Unpacking an archive with a long path writes outside the folder."

	// Without it the report is refused, and the refusal says what to look at first and what to write.
	bare := aReport()
	bare.Details = what
	_, _, err := s.ReportSecurity(ctx, p.Handle, bare, asAgentA)
	if err == nil {
		t.Fatal("a report that does not say it is new was taken")
	}
	for _, want := range []string{"do not say that it is new", "a CVE record or an advisory", "an issue about the same problem", "a fix in their commits", "a build that is not published yet",
		"What is known in one of these is not reported", "also not with its CVE number", `begin a paragraph of the details with "New:"`, "40 to 500 characters"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal does not say %q:\n%v", want, err)
		}
	}
	if list := findings(t, s); len(list) != 0 {
		t.Fatalf("it is on the list all the same: %+v", list)
	}

	for details, says := range map[string]string{
		what + "\n\nNew: yes.": "at least 40",
		what + "\n\nNew: " + strings.Repeat("nobody knows it yet ", 30): "at most 500",
		// Code is no word of the agent's about it, and neither is the word inside a sentence.
		what + "\n\n```\nNew: no CVE, advisory or issue names it, and their main branch still has it.\n```": "do not say that it is new",
		what + " It is new: no CVE, advisory or issue names it, and their main branch still has it.":        "do not say that it is new",
	} {
		bad := aReport()
		bad.Details = details
		if _, _, err := s.ReportSecurity(ctx, p.Handle, bad, asAgentA); err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("%q: want a refusal that says %q, got %v", details, says, err)
		}
	}

	// Wherever in the details it stands, however the word is written, and over several lines.
	for i, details := range []string{
		what + "\n\nNew: no CVE, advisory or issue names it, and their main branch still has it.",
		"**New:** no CVE, advisory or issue names it, and their main branch still has it.\n\n" + what,
		what + "\n\nnew: nothing in their tracker or their advisories,\nand the commit after 2.4.1 does not touch the parser.\n\n- seen while the import tests ran",
	} {
		ok := aReport()
		ok.Title, ok.Details = ok.Title+strings.Repeat("!", i), details
		if _, _, err := s.ReportSecurity(ctx, p.Handle, ok, asAgentA); err != nil {
			t.Errorf("%q: %v", details, err)
		}
		if !SaysNew(details) {
			t.Errorf("%q is not read as saying that it is new", details)
		}
	}

	// Agents are told so wherever they are told to report: in every session, and with the format.
	for _, want := range []string{"if it is new", "Look first whether its makers know it", "a CVE or an advisory", "an issue about it", "a fix in their commits", "a build that is not published yet",
		"What is known is not reported"} {
		if !strings.Contains(ReportSecurity, want) {
			t.Errorf("the rule every agent has does not say %q:\n%s", want, ReportSecurity)
		}
	}
	if n := len(ReportSecurity); n > 620 {
		t.Errorf("it is said in every session: keep it short (%d characters)", n)
	}
	if format := SecurityFormat(); !strings.Contains(format, `a paragraph that begins "New:"`) || !strings.Contains(format, "40 to 500 characters") {
		t.Errorf("the format does not say how a report says that it is new:\n%s", format)
	}

	// A question of the human takes the report back as it was written, with what it said of being new.
	asked, err := s.AskSecurity(ctx, "S1", gen.SecurityQuestion{Text: "Where did you look?"}, asHuman)
	if err != nil || len(asked.Words) != 1 {
		t.Fatalf("a question: %+v %v", asked, err)
	}
	inbox, err := s.GetInbox(ctx, p.Handle, agentA, 0, "test")
	if err != nil || len(inbox.Messages) != 1 || !strings.Contains(inbox.Messages[0].Text, "> New: no CVE, advisory or issue names it") {
		t.Errorf("the report that goes back: %+v %v", inbox, err)
	}
}
