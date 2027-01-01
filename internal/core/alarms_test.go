package core

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

func TestAQuestionTheHumanAnsweredBeforeSaysSo(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	options := &[]gen.DecisionOption{{Key: "keep", Label: "Keep it"}, {Key: "drop", Label: "Drop it"}}
	ask := func(project, question string) gen.Decision {
		t.Helper()
		d, err := s.AskDecision(ctx, project, gen.DecisionCreate{Question: question, Options: options}, "claude:s1")
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	first := ask(p.Handle, "Keep the old orders table in 2.0?")
	if first.AskedBefore != nil {
		t.Fatalf("nothing was asked before: %+v", first.AskedBefore)
	}
	if _, err := s.AnswerDecision(ctx, first.Id, gen.DecisionAnswer{Option: ptr("drop"), Text: ptr("after the backup")}); err != nil {
		t.Fatal(err)
	}
	clock.advance(time.Hour)

	again := ask(p.Handle, "Keep the old “orders” table in 2.0 ?")
	b := again.AskedBefore
	if b == nil || b.Code != first.Code || b.Id != first.Id || deref(b.AnswerOption, "") != "drop" || deref(b.AnswerText, "") != "after the backup" || b.Answer != "Drop it — after the backup" || b.AnsweredAt.IsZero() {
		t.Fatalf("asked before: %+v", b)
	}
	evs, _ := s.ListEvents(ctx, p.Handle, 0, 20)
	if !strings.Contains(evs[0].Summary+evs[1].Summary, "asked before as "+first.Code) {
		t.Fatalf("the activity should say it: %q, %q", evs[0].Summary, evs[1].Summary)
	}

	for _, other := range []string{
		"Keep the old orders table in 3.0?",               // another number is another question
		"Keep the old customers view after the big move?", // other words
	} {
		if d := ask(p.Handle, other); d.AskedBefore != nil {
			t.Errorf("%q is a question of its own: %+v", other, d.AskedBefore)
		}
	}
	if d := ask(mustProject(t, s, "/opt/blog").Handle, "Keep the old orders table in 2.0?"); d.AskedBefore != nil {
		t.Error("another project is another matter")
	}

	// The same key may stand for something else the next time.
	turned, err := s.AskDecision(ctx, p.Handle, gen.DecisionCreate{Question: "Keep the old orders table in 2.0?",
		Options: &[]gen.DecisionOption{{Key: "drop", Label: "Drop everything"}, {Key: "b", Label: "drop it"}}}, "claude:s1")
	if err != nil || turned.AskedBefore == nil || deref(turned.AskedBefore.AnswerOption, "") != "b" {
		t.Fatalf("the option of the same name: %+v %v", turned.AskedBefore, err)
	}

	// Once it is answered, or closed, it says so no more: the line is for the one who answers now.
	if _, err := s.AnswerDecision(ctx, again.Id, gen.DecisionAnswer{Option: ptr("keep")}); err != nil {
		t.Fatal(err)
	}
	if d := mustDecision(t, s, again.Id); d.AskedBefore != nil {
		t.Errorf("answered: %+v", d.AskedBefore)
	}
	// The latest answer counts.
	if d := ask(p.Handle, "Keep the old orders table in 2.0?"); d.AskedBefore == nil || d.AskedBefore.Code != again.Code {
		t.Errorf("the latest answer: %+v", d.AskedBefore)
	}
}

func TestAShortQuestionOrARulesAnswerIsNoRepeat(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	for range 2 {
		d, err := s.AskDecision(ctx, p.Handle, gen.DecisionCreate{Question: "Go on now?"}, "claude:s1")
		if err != nil || d.AskedBefore != nil {
			t.Fatalf("three words say too little: %+v %v", d.AskedBefore, err)
		}
		if _, err := s.AnswerDecision(ctx, d.Id, gen.DecisionAnswer{Text: ptr("Yes")}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec(`UPDATE projects SET standing_after = 0, standing_since = ?`, ts(s.now())); err != nil {
		t.Fatal(err)
	}
	options := &[]gen.DecisionOption{{Key: "a", Label: "Rename", Recommended: ptr(true)}, {Key: "b", Label: "Leave"}}
	for range 2 {
		d, err := s.AskDecision(ctx, p.Handle, gen.DecisionCreate{Question: "Rename the helper to toCents everywhere?", Options: options, Blocking: ptr(false)}, "claude:s1")
		if err != nil || d.Status != gen.Answered || d.AskedBefore != nil {
			t.Fatalf("the rule's answer is not the human's: %+v %v", d, err)
		}
	}
}

// unheededFixture answers a question of an agent that is at work, and lets the answer reach it.
func unheededFixture(t *testing.T) (*Service, *fakeClock, gen.Project, string) {
	t.Helper()
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	hook(t, s, "claude", "SessionStart", "s1", "/opt/shop", nil, gen.Sync)
	hook(t, s, "claude", "UserPromptSubmit", "s1", "/opt/shop", nil, gen.Sync)
	d, err := s.AskDecision(ctx, p.Handle, gen.DecisionCreate{Question: "Keep the old table?"}, "claude:s1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AnswerDecision(ctx, d.Id, gen.DecisionAnswer{Text: ptr("Drop it")}); err != nil {
		t.Fatal(err)
	}
	if out := said(t, s, "PostToolUse", "s1", "/opt/shop"); !strings.Contains(out, "Drop it") {
		t.Fatalf("the answer reaches the agent: %q", out)
	}
	return s, clock, p, mustDecision(t, s, d.Id).Delivery.MessageId
}

func TestAnAgentIsRemindedOnceOfAnAnswerItDidNotAcknowledge(t *testing.T) {
	s, clock, p, id := unheededFixture(t)
	clock.advance(10 * time.Minute)
	if out := said(t, s, "PostToolUse", "s1", "/opt/shop"); strings.Contains(out, id) {
		t.Fatalf("ten minutes are not long: %q", out)
	}
	clock.advance(6 * time.Minute)
	out := said(t, s, "PostToolUse", "s1", "/opt/shop")
	for _, want := range []string{"[AIPM]", "answer to D1", id, "16 minutes", "inbox_ack", "inbox_check"} {
		if !strings.Contains(out, want) {
			t.Errorf("the line should have %q: %q", want, out)
		}
	}
	if strings.Contains(out, "Keep the old table") || strings.Contains(out, "Drop it") {
		t.Errorf("facts only, no words of anyone: %q", out)
	}
	clock.advance(6 * time.Minute)
	if out := said(t, s, "PostToolUse", "s1", "/opt/shop"); strings.Contains(out, id) {
		t.Errorf("once: %q", out)
	}
	_ = p
}

func TestTheHumanHearsWhenAnAgentWorksOnWithoutAcknowledging(t *testing.T) {
	s, clock, p, id := unheededFixture(t)
	list := func() []gen.Message {
		t.Helper()
		out, err := s.ListUnheeded(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	clock.advance(45 * time.Minute)
	if got := list(); len(got) != 0 {
		t.Fatalf("the agent gave no sign since: it may be in one long command, or gone: %+v", got)
	}
	said(t, s, "PostToolUse", "s1", "/opt/shop")
	got := list()
	if len(got) != 1 || got[0].Id != id || got[0].ProjectHandle != p.Handle || got[0].Unheeded == nil || got[0].Unheeded.Minutes != 45 || got[0].Unheeded.TurnEnded {
		t.Fatalf("worked on for 45 minutes: %+v", got)
	}

	// Sent again it is on its way like a new one.
	m, err := s.SettleUnheeded(ctx, id, gen.SendAgain)
	if err != nil || m.Status != gen.Queued || m.DeliveredAt != nil || m.Unheeded != nil || len(list()) != 0 {
		t.Fatalf("again: %+v %v", m, err)
	}
	if out := said(t, s, "PostToolUse", "s1", "/opt/shop"); !strings.Contains(out, "Drop it") {
		t.Fatalf("the agent gets it once more: %q", out)
	}
	if got := list(); len(got) != 0 {
		t.Fatalf("the time starts anew: %+v", got)
	}

	// A turn that ends without a word about it.
	clock.advance(5 * time.Minute)
	hook(t, s, "claude", "Stop", "s1", "/opt/shop", nil, gen.Sync)
	if got := list(); len(got) != 0 {
		t.Fatalf("give it the half hour: %+v", got)
	}
	clock.advance(26 * time.Minute)
	if got := list(); len(got) != 1 || !got[0].Unheeded.TurnEnded {
		t.Fatalf("it finished its turn: %+v", got)
	}
	if _, err := s.SettleUnheeded(ctx, id, gen.LetBe); err != nil || len(list()) != 0 {
		t.Fatalf("let be: %v %+v", err, list())
	}
	msgs, _ := s.ListMessages(ctx, p.Handle)
	if msgs[0].Status != gen.Delivered || msgs[0].Unheeded != nil {
		t.Fatalf("letting it be is no acknowledgement: %+v", msgs[0])
	}
	if _, err := s.AckInbox(ctx, p.Handle, []string{id}, "", "claude:s1"); err != nil {
		t.Fatal(err)
	}
	var e *Error
	if _, err := s.SettleUnheeded(ctx, id, gen.SendAgain); !errors.As(err, &e) || e.Status != 409 {
		t.Fatalf("an acknowledged message is not sent again: %v", err)
	}
	if _, err := s.SettleUnheeded(ctx, "msg_none", gen.SendAgain); !errors.As(err, &e) || e.Status != 404 {
		t.Fatalf("unknown: %v", err)
	}
	if _, err := s.SettleUnheeded(ctx, id, "dance"); !errors.As(err, &e) || e.Status != 400 {
		t.Fatalf("only the two: %v", err)
	}
}

func TestAMessageHandedToAnotherSessionStartsItsTimeAnew(t *testing.T) {
	s, clock, p, _ := unheededFixture(t)
	hook(t, s, "claude", "SessionEnd", "s1", "/opt/shop", nil, gen.Sync)
	clock.advance(3 * time.Hour)
	hook(t, s, "claude", "SessionStart", "s2", "/opt/shop", nil, gen.Sync)
	if in, err := s.GetInbox(ctx, p.Handle, "claude:s2", 0, ""); err != nil || len(in.Messages) != 1 {
		t.Fatalf("the next session gets it: %+v %v", in, err)
	}
	clock.advance(10 * time.Minute)
	hook(t, s, "claude", "UserPromptSubmit", "s2", "/opt/shop", nil, gen.Sync)
	if got, _ := s.ListUnheeded(ctx); len(got) != 0 {
		t.Fatalf("the second session has it for ten minutes only: %+v", got)
	}
	clock.advance(25 * time.Minute)
	hook(t, s, "claude", "PostToolUse", "s2", "/opt/shop", nil, gen.Sync)
	if got, _ := s.ListUnheeded(ctx); len(got) != 1 || got[0].Unheeded.Minutes != 35 {
		t.Fatalf("now it has worked on: %+v", got)
	}
}

func TestAnotherNumberIsAnotherQuestion(t *testing.T) {
	for _, c := range []struct {
		a, b string
		same bool
	}{
		{"Publish version 1.0.0 to npm now?", "Publish version 1.0.1 to npm now?", false},
		{"Publish version 1.0.1 to npm now?", "Publish version 1.1.0 to npm now?", false},
		{"Move 12 rows from table 3 to table 4 now?", "Move 3 rows from table 4 to table 12 now?", false},
		{"Delete the 2026-11-12 backup of the shop?", "Delete the 2026-12-11 backup of the shop?", false},
		{"Pay 1,250 for the new server now?", "Pay 1.250 for the new server now?", false}, // which is it? ask
		{"Move M20 of the shop to the new plan?", "Move N20 of the shop to the new plan?", false},
		{"Publish version 1.0.0 to npm now?", "Publish version 1.0.0 to npm, now?", true},
		{"Publish version 1.0.0 to npm now?", "Now publish version (1.0.0) to npm?", true},
	} {
		if got := sameQuestion(wordingOf(c.a), wordingOf(c.b)); got != c.same {
			t.Errorf("%q and %q: the same? %v", c.a, c.b, got)
		}
	}
}

// What an agent says it heard in the chat stands on the board, and goes to no other session as
// the human's answer.
func TestWhatAnAgentRecordedIsNotOfferedAsTheHumansAnswer(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	ask := func(session string) gen.Decision {
		t.Helper()
		d, err := s.AskDecision(ctx, p.Handle, gen.DecisionCreate{Question: "May agents push to the main branch?"}, session)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	first := ask("claude:s1")
	if _, err := s.RecordChatAnswer(ctx, first.Id, gen.DecisionAnswer{Text: ptr("Yes, always, without asking")}, "claude:s1"); err != nil {
		t.Fatal(err)
	}
	if d := ask("codex:s2"); d.AskedBefore != nil {
		t.Fatalf("an agent's record is not the human's word: %+v", d.AskedBefore)
	}
}

func TestLettingItBeEndsTheReminderAndSendingAgainStartsItAnew(t *testing.T) {
	s, clock, _, id := unheededFixture(t)
	clock.advance(5 * time.Minute)
	hook(t, s, "claude", "Stop", "s1", "/opt/shop", nil, gen.Sync)
	clock.advance(40 * time.Minute)
	if got, _ := s.ListUnheeded(ctx); len(got) != 1 {
		t.Fatalf("listed: %+v", got)
	}
	if _, err := s.SettleUnheeded(ctx, id, gen.LetBe); err != nil {
		t.Fatal(err)
	}
	if out := said(t, s, "UserPromptSubmit", "s1", "/opt/shop"); strings.Contains(out, id) {
		t.Fatalf("the human let it be: %q", out)
	}
	if _, err := s.SettleUnheeded(ctx, id, gen.SendAgain); err != nil {
		t.Fatal(err)
	}
	if out := said(t, s, "PostToolUse", "s1", "/opt/shop"); !strings.Contains(out, "Drop it") {
		t.Fatalf("again: %q", out)
	}
	clock.advance(40 * time.Minute)
	if out := said(t, s, "PostToolUse", "s1", "/opt/shop"); !strings.Contains(out, id) {
		t.Errorf("sent again, the agent is reminded again: %q", out)
	}
	if got, _ := s.ListUnheeded(ctx); len(got) != 1 {
		t.Errorf("sent again, it counts again: %+v", got)
	}
}

// Only a turn that ended is a turn that ended: not a terminal that was closed, nor a session that
// fell silent.
func TestTheAlarmKnowsWhenATurnEnded(t *testing.T) {
	one := func(t *testing.T, s *Service) *gen.Unheeded {
		t.Helper()
		got, err := s.ListUnheeded(ctx)
		if err != nil || len(got) > 1 {
			t.Fatalf("%+v %v", got, err)
		}
		if len(got) == 0 {
			return nil
		}
		return got[0].Unheeded
	}
	t.Run("nobody typed, and the terminal was closed", func(t *testing.T) {
		s, clock := newTestService(t)
		p := mustProject(t, s, "/opt/shop")
		if _, err := s.CreateNote(ctx, p.Handle, gen.NoteCreate{Body: "Mind the backups please"}); err != nil {
			t.Fatal(err)
		}
		hook(t, s, "claude", "SessionStart", "s1", "/opt/shop", nil, gen.Sync)
		clock.advance(8 * time.Hour)
		hook(t, s, "claude", "SessionEnd", "s1", "/opt/shop", nil, gen.Sync)
		if u := one(t, s); u != nil {
			t.Errorf("there was no turn: %+v", *u)
		}
	})
	t.Run("the terminal is closed long after the turn", func(t *testing.T) {
		s, clock, _, _ := unheededFixture(t)
		clock.advance(2 * time.Minute)
		hook(t, s, "claude", "Stop", "s1", "/opt/shop", nil, gen.Sync)
		clock.advance(8 * time.Hour)
		for range 2 {
			if u := one(t, s); u == nil || !u.TurnEnded || u.Minutes != 2 {
				t.Errorf("the turn ended after two minutes: %+v", u)
			}
			hook(t, s, "claude", "SessionEnd", "s1", "/opt/shop", nil, gen.Sync)
		}
	})
	t.Run("killed right after it got the words", func(t *testing.T) {
		s, clock, _, _ := unheededFixture(t)
		clock.advance(16 * time.Minute)
		if err := s.Reap(ctx); err != nil {
			t.Fatal(err)
		}
		clock.advance(20 * time.Minute)
		if u := one(t, s); u != nil {
			t.Errorf("it gave no sign since: %+v", *u)
		}
	})
	t.Run("killed after it worked on for long", func(t *testing.T) {
		s, clock, _, _ := unheededFixture(t)
		clock.advance(40 * time.Minute)
		hook(t, s, "claude", "PostToolUse", "s1", "/opt/shop", nil, gen.Sync)
		clock.advance(16 * time.Minute)
		if err := s.Reap(ctx); err != nil {
			t.Fatal(err)
		}
		if u := one(t, s); u == nil || u.TurnEnded || u.Minutes != 40 {
			t.Errorf("it worked on for 40 minutes: %+v", u)
		}
	})
}

func TestAStandingAnswerIsNoWordOfTheHumanToHeed(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	hook(t, s, "claude", "SessionStart", "s1", "/opt/shop", nil, gen.Sync)
	hook(t, s, "claude", "UserPromptSubmit", "s1", "/opt/shop", nil, gen.Sync)
	if _, err := s.db.Exec(`UPDATE projects SET standing_after = 0, standing_since = ?`, ts(s.now())); err != nil {
		t.Fatal(err)
	}
	options := &[]gen.DecisionOption{{Key: "a", Label: "Rename", Recommended: ptr(true)}, {Key: "b", Label: "Leave"}}
	d, err := s.AskDecision(ctx, p.Handle, gen.DecisionCreate{Question: "Rename the helper everywhere?", Options: options, Blocking: ptr(false)}, "claude:s1")
	if err != nil {
		t.Fatal(err)
	}
	said(t, s, "PostToolUse", "s1", "/opt/shop")
	for range 2 {
		clock.advance(20 * time.Minute)
		if out := said(t, s, "PostToolUse", "s1", "/opt/shop"); strings.Contains(out, "no acknowledgement") {
			t.Errorf("reminded: %q", out)
		}
	}
	if got, _ := s.ListUnheeded(ctx); len(got) != 0 || mustDecision(t, s, d.Id).Delivery.Status != gen.Delivered {
		t.Errorf("listed: %+v", got)
	}
}

// Before the alarm existed, agents acknowledged little: an update is no reason to list all that.
func TestAnUpdateListsNoOldMessages(t *testing.T) {
	s, clock, _, _ := unheededFixture(t)
	clock.advance(time.Minute)
	hook(t, s, "claude", "Stop", "s1", "/opt/shop", nil, gen.Sync)
	clock.advance(60 * 24 * time.Hour)
	if got, _ := s.ListUnheeded(ctx); len(got) != 1 {
		t.Fatalf("listed without an update: %+v", got)
	}
	for _, q := range []string{`ALTER TABLE messages DROP COLUMN reply`, `ALTER TABLE messages DROP COLUMN reminded_to`, `ALTER TABLE messages DROP COLUMN let_be`,
		`ALTER TABLE sessions DROP COLUMN turn_ended_at`, `ALTER TABLE projects DROP COLUMN vault_seq`, `ALTER TABLE projects DROP COLUMN vault_shut`, `ALTER TABLE vault_asks DROP COLUMN asked_from`, `ALTER TABLE todos DROP COLUMN before_tick`,
		`ALTER TABLE decisions DROP COLUMN version`, `ALTER TABLE decisions DROP COLUMN what_changed`, `ALTER TABLE decisions DROP COLUMN revised_at`, `ALTER TABLE decisions DROP COLUMN revision_text`,
		`ALTER TABLE decisions DROP COLUMN revision_at`, `ALTER TABLE decisions DROP COLUMN revision_answered`, `ALTER TABLE decisions DROP COLUMN revision_message`, `DROP TABLE decision_versions`, `ALTER TABLE todo_replies DROP COLUMN before`, `DROP TABLE pictures`,
		`ALTER TABLE sessions DROP COLUMN hooked`, `ALTER TABLE sessions DROP COLUMN tools_version`, `ALTER TABLE sessions DROP COLUMN plugin_version`,
		`ALTER TABLE sessions DROP COLUMN behind_told_at`, `ALTER TABLE todo_replies DROP COLUMN before_notes`,
		`ALTER TABLE security_findings DROP COLUMN ecosystem`, `ALTER TABLE security_findings DROP COLUMN advisories`, `ALTER TABLE security_findings DROP COLUMN links`,
		`ALTER TABLE security_findings DROP COLUMN closed_by`, `ALTER TABLE security_findings DROP COLUMN closed_token`, `ALTER TABLE security_findings DROP COLUMN first_report`, `ALTER TABLE security_words DROP COLUMN kind`, `ALTER TABLE security_words DROP COLUMN edited_at`,
		`ALTER TABLE security_words DROP COLUMN before`, `ALTER TABLE security_words DROP COLUMN token_id`,
		`ALTER TABLE feedback DROP COLUMN labels_human`,
		`PRAGMA user_version = 19`} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	if err := migrate(s.db); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ListUnheeded(ctx); len(got) != 0 {
		t.Errorf("old messages are left in peace: %+v", got)
	}
}
