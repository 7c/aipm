package core

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// The human asked for "a flow where i can add notes like a forum to the findings" (2026-12-31):
// their own thread on each finding, which no agent gets.

func TestTheHumanKeepsNotesOnAFinding(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	reportFinding(t, s, p.Handle, aReport(), asAgentA)
	events := func() []gen.Event {
		t.Helper()
		all, err := s.ListEvents(ctx, "", 0, 200)
		if err != nil {
			t.Fatal(err)
		}
		return all
	}

	// A note, with its lines as they were written. Whoever writes on a finding has looked at it.
	clock.advance(time.Hour)
	got, err := s.AddSecurityNote(ctx, "S1", gen.SecurityNote{Text: "  Told the maintainers by mail.\r\n\r\nThey answer within a week, they say.  "}, asHuman)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Words) != 1 || waitsOn(got) != "" || got.SeenAt == nil {
		t.Fatalf("the finding after a note: %+v", got)
	}
	first := got.Words[0]
	if first.Kind != gen.SecurityWordNote || !first.Human || first.By != "human" || first.Text != "Told the maintainers by mail.\n\nThey answer within a week, they say." ||
		first.MessageId != nil || first.Delivery != nil || first.EditedAt != nil {
		t.Errorf("the note: %+v", first)
	}

	// It stands in the thread with what was asked and answered, oldest first, each as what it is.
	clock.advance(time.Hour)
	if _, err := s.AskSecurity(ctx, "S1", gen.SecurityQuestion{Text: "Does 2.4.2 have it too?"}, asHuman); err != nil {
		t.Fatal(err)
	}
	// The question reaches a session, which answers it: then nothing is owed any more.
	if _, err := s.GetInbox(ctx, p.Handle, agentA, 0, "test"); err != nil {
		t.Fatal(err)
	}
	clock.advance(time.Hour)
	if _, err := s.AnswerSecurity(ctx, p.Handle, "S1", gen.SecurityAnswer{Text: "Yes, 2.4.2 as well."}, asAgentA); err != nil {
		t.Fatal(err)
	}
	clock.advance(time.Hour)
	got, err = s.AddSecurityNote(ctx, "s1", gen.SecurityNote{Text: "Fixed in 2.4.3, they say. To check next week."}, asHuman)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, w := range got.Words {
		kinds = append(kinds, string(w.Kind))
	}
	if !slices.Equal(kinds, []string{"note", "question", "answer", "note"}) {
		t.Fatalf("the thread: %v", kinds)
	}
	// A note asks nobody anything: the finding waits on no agent for it, and on the human no more.
	if waitsOn(got) != "" {
		t.Errorf("after a note the finding waits on %q", waitsOn(got))
	}

	// No agent gets a note: not in a message, not in an event, not with the next question.
	inbox, err := s.GetInbox(ctx, p.Handle, agentA, 0, "test")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range inbox.Messages {
		if strings.Contains(m.Text, "maintainers") || strings.Contains(m.Text, "2.4.3") {
			t.Errorf("a note went to the agents: %s", m.Text)
		}
	}
	noted := 0
	for _, e := range events() {
		if text := mustJSON(t, e); strings.Contains(text, "maintainers") || strings.Contains(text, "2.4.3") {
			t.Errorf("a note is in an event: %s", text)
		}
		if e.Type == "security.noted" {
			noted++
			if e.ProjectId != nil && *e.ProjectId != "" || e.Summary != "The human wrote a note of their own on a security finding (S1)" {
				t.Errorf("the event of a note: %+v", e)
			}
		}
	}
	if noted != 2 {
		t.Errorf("%d events for two notes", noted)
	}
	asked, err := s.AskSecurity(ctx, "S1", gen.SecurityQuestion{Text: "And 2.4.3?"}, asHuman)
	if err != nil {
		t.Fatal(err)
	}
	inbox, _ = s.GetInbox(ctx, p.Handle, agentA, 0, "test")
	for _, m := range inbox.Messages {
		if strings.Contains(m.Text, "maintainers") || strings.Contains(m.Text, "To check next week") {
			t.Errorf("a note went along with a question: %s", m.Text)
		}
	}

	// Changing a note says when; the same words again change nothing.
	note := asked.Words[3]
	clock.advance(time.Hour)
	changed, err := s.UpdateSecurityNote(ctx, "S1", note.Id, gen.SecurityNote{Text: "Fixed in 2.4.3. Checked: it is."}, asHuman)
	if err != nil {
		t.Fatal(err)
	}
	if w := changed.Words[3]; w.Text != "Fixed in 2.4.3. Checked: it is." || w.EditedAt == nil || !w.EditedAt.After(w.CreatedAt) || w.Id != note.Id {
		t.Errorf("the note after a change: %+v", w)
	}
	at := *changed.Words[3].EditedAt
	clock.advance(time.Hour)
	if same, err := s.UpdateSecurityNote(ctx, "S1", note.Id, gen.SecurityNote{Text: " Fixed in 2.4.3. Checked: it is. "}, asHuman); err != nil || !same.Words[3].EditedAt.Equal(at) {
		t.Errorf("the same words again: %+v %v", same.Words[3], err)
	}

	// Only a note can be changed or removed: what was asked went to agents as it was, and what
	// they wrote is theirs.
	var told *Error
	for _, other := range []gen.SecurityWord{changed.Words[1], changed.Words[2]} {
		if _, err := s.UpdateSecurityNote(ctx, "S1", other.Id, gen.SecurityNote{Text: "Rewritten."}, asHuman); !errors.As(err, &told) || told.Status != 404 {
			t.Errorf("a %s changed as a note: %v", other.Kind, err)
		}
		if _, err := s.DeleteSecurityNote(ctx, "S1", other.Id, asHuman); !errors.As(err, &told) || told.Status != 404 {
			t.Errorf("a %s removed as a note: %v", other.Kind, err)
		}
	}
	// And only on its own finding.
	reportFinding(t, s, p.Handle, func() gen.SecurityReport { r := aReport(); r.Title = "Another finding"; return r }(), asAgentA)
	if _, err := s.UpdateSecurityNote(ctx, "S2", note.Id, gen.SecurityNote{Text: "Moved."}, asHuman); !errors.As(err, &told) || told.Status != 404 {
		t.Errorf("a note changed through another finding: %v", err)
	}

	// What it is asked with.
	for name, in := range map[string]gen.SecurityNote{"without words": {Text: " \n "}, "too long": {Text: strings.Repeat("a", 4001)}} {
		if _, err := s.AddSecurityNote(ctx, "S1", in, asHuman); !errors.As(err, &told) || told.Status != 400 {
			t.Errorf("a note %s: %v", name, err)
		}
		if _, err := s.UpdateSecurityNote(ctx, "S1", note.Id, in, asHuman); !errors.As(err, &told) || told.Status != 400 {
			t.Errorf("a note changed to one %s: %v", name, err)
		}
	}
	if _, err := s.AddSecurityNote(ctx, "S99", gen.SecurityNote{Text: "Nowhere."}, asHuman); !errors.As(err, &told) || told.Status != 404 {
		t.Errorf("a note on a finding that is not there: %v", err)
	}

	// No agent writes, changes or removes one.
	if _, err := s.AddSecurityNote(ctx, "S1", gen.SecurityNote{Text: "From an agent."}, asAgentA); !errors.As(err, &told) || told.Status != 403 {
		t.Errorf("an agent wrote a note: %v", err)
	}
	if _, err := s.UpdateSecurityNote(ctx, "S1", note.Id, gen.SecurityNote{Text: "From an agent."}, asAgentA); !errors.As(err, &told) || told.Status != 403 {
		t.Errorf("an agent changed a note: %v", err)
	}
	if _, err := s.DeleteSecurityNote(ctx, "S1", note.Id, asAgentA); !errors.As(err, &told) || told.Status != 403 {
		t.Errorf("an agent removed a note: %v", err)
	}

	// Removed, it is gone from the thread, and the rest stays.
	gone, err := s.DeleteSecurityNote(ctx, "S1", note.Id, asHuman)
	if err != nil || len(gone.Words) != 4 || slices.ContainsFunc(gone.Words, func(w gen.SecurityWord) bool { return w.Id == note.Id }) {
		t.Fatalf("after a note was removed: %+v %v", gone.Words, err)
	}
	if _, err := s.DeleteSecurityNote(ctx, "S1", note.Id, asHuman); !errors.As(err, &told) || told.Status != 404 {
		t.Errorf("a note removed twice: %v", err)
	}

	// A finding takes notes when it is dealt with, and when its project is gone.
	if _, err := s.UpdateSecurity(ctx, "S1", gen.SecurityPatch{State: ptr(gen.SecurityState(gen.SecurityAddressed))}, asHuman); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteProject(ctx, p.Handle); err != nil {
		t.Fatal(err)
	}
	last, err := s.AddSecurityNote(ctx, "S1", gen.SecurityNote{Text: "The project is gone; the finding still holds for the next one."}, asHuman)
	if err != nil || last.Words[len(last.Words)-1].Kind != gen.SecurityWordNote || last.State != gen.SecurityAddressed {
		t.Errorf("a note on a finding that is dealt with and whose project is gone: %+v %v", last, err)
	}

	// The search finds a note, as a note of the human's.
	res, err := s.Search(ctx, SearchFor{Words: "maintainers where:note by:me"}, asHuman)
	if err != nil || len(res.Hits) != 1 || res.Hits[0].Kind != gen.SearchFinding || res.Hits[0].Where != "your note" || deref(res.Hits[0].By, "") != "human" || res.Hits[0].Url != "/security?open=S1" {
		t.Errorf("a note in the search: %+v %v", res.Hits, err)
	}
}
