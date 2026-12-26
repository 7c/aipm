package core

import (
	"strings"
	"testing"

	"github.com/7c/aipm/internal/api/gen"
)

func TestAnAgentSaysInOneLineWhatItDidWithAMessage(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	d, err := s.AskDecision(ctx, p.Handle, gen.DecisionCreate{Question: "Keep the old table?"}, "claude:s1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AnswerDecision(ctx, d.Id, gen.DecisionAnswer{Text: ptr("Drop it")}); err != nil {
		t.Fatal(err)
	}
	note, err := s.CreateNote(ctx, p.Handle, gen.NoteCreate{Body: "Mind the backups"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetInbox(ctx, p.Handle, "claude:s1", 0, ""); err != nil {
		t.Fatal(err)
	}
	answer := *mustDecision(t, s, d.Id).Delivery
	if _, err := s.AckInbox(ctx, p.Handle, []string{answer.MessageId}, "Dropped it;\n  the backup  is in the archive", "claude:s1"); err != nil {
		t.Fatal(err)
	}
	if got := mustDecision(t, s, d.Id).Delivery; got.Status != gen.Acked || deref(got.Reply, "") != "Dropped it; the backup is in the archive" {
		t.Fatalf("one line, on the answer: %+v", got)
	}
	// Acknowledged already, for example because the agent moved the item on: the words still count.
	if _, err := s.AckInbox(ctx, p.Handle, []string{note.Id}, "", "claude:s1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AckInbox(ctx, p.Handle, []string{note.Id}, "Checked them", "claude:s1"); err != nil {
		t.Fatal(err)
	}
	msgs, err := s.ListMessages(ctx, p.Handle)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range msgs {
		if m.Id == note.Id && deref(m.Reply, "") != "Checked them" {
			t.Fatalf("note: %+v", m)
		}
	}
	// An acknowledgement without words does not wipe them.
	if _, err := s.AckInbox(ctx, p.Handle, []string{note.Id}, "", "claude:s1"); err != nil {
		t.Fatal(err)
	}
	evs, err := s.ListEvents(ctx, p.Handle, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	said := 0
	for _, e := range evs {
		if strings.Contains(e.Summary, "Checked them") {
			said++
		}
	}
	if said != 1 {
		t.Fatalf("the activity says it once, not %d times", said)
	}
	if _, err := s.AckInbox(ctx, p.Handle, []string{note.Id}, strings.Repeat("word ", 200), "claude:s1"); err == nil || !strings.Contains(err.Error(), "one line") {
		t.Fatalf("a reply is one line: %v", err)
	}
}

func mustDecision(t *testing.T, s *Service, id string) gen.Decision {
	t.Helper()
	d, err := s.GetDecision(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return d
}
