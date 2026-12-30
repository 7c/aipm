package core

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// What stood on a board of some fifty projects on 2026-12-30: 306 open todos for the human, all
// written by agents, 71 of them without any notes and about 35 with anything like a reason. The
// human: "they should explain why i should be doing this … i tend to forget reasons".

const whyRegistrar = "only you have the login of the registrar, and the launch on Friday waits on the new address."

func refusedFor(t *testing.T, err error, parts ...string) {
	t.Helper()
	var bad *Error
	if err == nil || !errors.As(err, &bad) || bad.Status != 400 || bad.Code != "not_in_format" {
		t.Fatalf("it should be refused as not in the format: %v", err)
	}
	for _, part := range parts {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("the refusal does not say %q:\n%s", part, err)
		}
	}
}

// The paragraph of the notes that says why, in the forms agents write it.
func TestTheWhyOfATodo(t *testing.T) {
	for _, c := range []struct {
		name, notes, why, how string
		found                 bool
	}{
		{"none", "Point the domain to the new server.", "", "", false},
		{"no notes", "", "", "", false},
		{"first", "Why: only you have the login.\n\n1. Sign in\n2. Change the A record", "only you have the login.", "1. Sign in\n2. Change the A record", true},
		{"alone", "Why: only you have the login.", "only you have the login.", "", true},
		{"bold", "**Why:** only you have the login.\n\nSteps below.", "only you have the login.", "Steps below.", true},
		{"bold word", "**Why**: only you have the login.", "only you have the login.", "", true},
		{"small letters", "why: only you have the login.", "only you have the login.", "", true},
		{"later in the notes", "Sign in at the registrar.\n\nWhy: only you have the login.\n\nThen tell me.", "only you have the login.", "Sign in at the registrar.\n\nThen tell me.", true},
		{"over two lines", "Why: only you have the login,\nand the launch waits.\n\nSteps.", "only you have the login,\nand the launch waits.", "Steps.", true},
		{"a point of a list", "- Why: only you have the login.\n- How: sign in.", "", "", false},
		// How to do it right below, without an empty line: a list or a heading ends the why.
		{"steps right below", "Why: only you have the login.\n1. Sign in\n2. Change the A record", "only you have the login.", "1. Sign in\n2. Change the A record", true},
		{"a list right below", "Why: only you have the login.\n- sign in\n- change it", "only you have the login.", "- sign in\n- change it", true},
		{"the second line of the notes", "At the registrar.\nWhy: only you have the login.", "only you have the login.", "At the registrar.", true},
		// What is code is no why, and the rest keeps its lines as they are.
		{"in a block of code", "Run this:\n\n```\n\nWhy: not a reason\n```", "", "", false},
		{"indented as code", "Run this:\n\n    Why: not a reason", "", "", false},
		{"in a block of code of the other kind", "~~~\n```\nWhy: not a reason\n```\n~~~", "", "", false},
		{"code and line ends below", "Why: only you have the login.\n\n```\na\n\n\nb\n```\n\nTwo spaces at the end  \nbreak the line", "only you have the login.",
			"```\na\n\n\nb\n```\n\nTwo spaces at the end  \nbreak the line", true},
		{"Windows line ends", "Why: only you have the login.\r\n\r\nSteps.", "only you have the login.", "Steps.", true},
		{"a word that begins like it", "Whyever: nobody knows.", "", "", false},
		{"in the middle of a line", "I do not know why: it broke.", "", "", false},
	} {
		why, how, found := whyOf(c.notes)
		if why != c.why || how != c.how || found != c.found {
			t.Errorf("%s: why %q, how %q, found %v; want %q, %q, %v", c.name, why, how, found, c.why, c.how, c.found)
		}
	}
	if got := withWhy("1. Sign in", "only you have the login."); got != "Why: only you have the login.\n\n1. Sign in" {
		t.Errorf("a why put before the notes: %q", got)
	}
	if got := withWhy("**Why:** the old reason.\n\n1. Sign in", "the new reason."); got != "Why: the new reason.\n\n1. Sign in" {
		t.Errorf("a why that replaces the one before: %q", got)
	}
	if got := withWhy("Sign in.\n\nWhy: the old reason.", ""); got != "Sign in." {
		t.Errorf("a why taken out: %q", got)
	}
	// A why given in several paragraphs is one all the same: the first alone would be half of it.
	if got := withWhy("Steps.", "Short one.\n\nAnd the rest of it,\nover two lines."); got != "Why: Short one. And the rest of it, over two lines.\n\nSteps." {
		t.Errorf("a why of several paragraphs: %q", got)
	}
}

// An agent's todo for the human says why, or it is not taken. What the agent writes for itself,
// and what the human writes, is not held to that.
func TestATodoForTheHumanSaysWhy(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	human := ptr(ownerHuman)

	_, err := s.CreateTodo(ctx, p.Handle, gen.TodoCreate{Title: "Point the domain to the new server", Owner: human}, asAgentA)
	refusedFor(t, err, "the notes do not say why", `begins with "Why:"`, "why this is theirs to do and not yours", "what waits on it")
	_, err = s.CreateTodo(ctx, p.Handle, gen.TodoCreate{Title: "Point the domain to the new server", Owner: human, Notes: ptr("At the registrar.")}, asAgentA)
	refusedFor(t, err, "the notes do not say why")
	_, err = s.CreateTodo(ctx, p.Handle, gen.TodoCreate{Title: "Point the domain to the new server", Owner: human, Why: ptr("It is needed.")}, asAgentA)
	refusedFor(t, err, "the why has 13 characters (at least 40)")
	_, err = s.CreateTodo(ctx, p.Handle, gen.TodoCreate{Title: "Point the domain to the new server", Owner: human, Why: ptr(prose(700))}, asAgentA)
	refusedFor(t, err, "the why has 700 characters (at most 500)", "how to do it goes below it, after an empty line")

	// With the tool's own field: it becomes the first paragraph of the notes.
	td := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Point the domain to the new server", Owner: human, Why: ptr(whyRegistrar),
		Notes: ptr("1. Sign in at the registrar\n2. Change the A record to 203.0.113.7")}, asAgentA)
	if td.Notes != "Why: "+whyRegistrar+"\n\n1. Sign in at the registrar\n2. Change the A record to 203.0.113.7" ||
		deref(td.Why, "") != whyRegistrar || deref(td.How, "") != "1. Sign in at the registrar\n2. Change the A record to 203.0.113.7" || td.NotInFormat != nil {
		t.Fatalf("a todo with a why: %+v", td)
	}
	// Written into the notes, as a TODO.md and an older command have it.
	td = addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Renew the certificate of the shop", Owner: human, Notes: ptr("**Why:** " + whyRegistrar + "\n\nIt runs out on the 14th.")}, asAgentA)
	if deref(td.Why, "") != whyRegistrar || deref(td.How, "") != "It runs out on the 14th." {
		t.Errorf("a why in the notes: %+v", td)
	}
	// Twice is once too often: which one counts?
	if _, err := s.CreateTodo(ctx, p.Handle, gen.TodoCreate{Title: "Pay the invoice of the host", Owner: human, Why: ptr(whyRegistrar), Notes: ptr("Why: " + whyRegistrar)}, asAgentA); err == nil ||
		!strings.Contains(err.Error(), "says why twice") {
		t.Errorf("a why given twice: %v", err)
	}

	// Room like the background of a question, for a todo for the human only.
	long := "Why: " + whyRegistrar + "\n\n" + strings.Repeat(prose(380)+"\n\n", 4)
	if td := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Move the shop to the new host", Owner: human, Notes: &long}, asAgentA); td.NotInFormat != nil {
		t.Errorf("notes of %d characters for the human: %v", len(long), *td.NotInFormat)
	}
	_, err = s.CreateTodo(ctx, p.Handle, gen.TodoCreate{Title: "Move the shop to the new host", Notes: &long}, asAgentA)
	refusedFor(t, err, "(at most 1,200)")
	_, err = s.CreateTodo(ctx, p.Handle, gen.TodoCreate{Title: "Move the shop to the new host", Owner: human, Notes: ptr(long + strings.Repeat(prose(380)+"\n\n", 2))}, asAgentA)
	refusedFor(t, err, "(at most 2,000)")

	// Not held to it: the agent's own todos, and what the human writes.
	if own := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Make CI faster"}, asAgentA); own.NotInFormat != nil || own.Why != nil || own.How != nil {
		t.Errorf("an agent's own todo: %+v", own)
	}
	if theirs := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Call the bank"}, asHuman); theirs.NotInFormat != nil {
		t.Errorf("the human's own todo: %+v", theirs)
	}
}

// Changing a todo for the human: what an agent changes must say why afterwards. Todos from before
// stay, are named, and can be ticked off and retitled.
func TestChangingATodoForTheHumanKeepsItsWhy(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	human := ptr(ownerHuman)
	td := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Point the domain to the new server", Owner: human, Why: ptr(whyRegistrar), Notes: ptr("At the registrar.")}, asAgentA)

	// New details without a why keep the one that is there: a tool from before the rule has no
	// other way to change how it is done.
	kept := answerTodo(t, s, td.Id, gen.TodoPatch{Notes: ptr("At the registrar, under DNS.")}, asAgentA)
	if kept.Notes != "Why: "+whyRegistrar+"\n\nAt the registrar, under DNS." {
		t.Errorf("details changed without a why: %q", kept.Notes)
	}
	// New details that begin with a why of their own, however they are indented, replace the one
	// that is there: nothing is said twice.
	own := answerTodo(t, s, td.Id, gen.TodoPatch{Notes: ptr("    Why: the registrar lets only the owner of the account in, and that is you.\n\nUnder DNS.")}, asAgentA)
	if own.Notes != "Why: the registrar lets only the owner of the account in, and that is you.\n\nUnder DNS." {
		t.Errorf("details with a why of their own: %q", own.Notes)
	}
	// Taking it out is another thing, and the human does as they like.
	_, err := s.UpdateTodo(ctx, td.Id, gen.TodoPatch{Why: ptr("")}, asAgentA)
	refusedFor(t, err, "the notes do not say why")
	if cleared := answerTodo(t, s, td.Id, gen.TodoPatch{Notes: ptr("Just do it.")}, asHuman); cleared.Notes != "Just do it." {
		t.Errorf("the human's own change of the notes: %q", cleared.Notes)
	}
	answerTodo(t, s, td.Id, gen.TodoPatch{Notes: ptr("At the registrar."), Why: ptr(whyRegistrar)}, asAgentA)
	got := answerTodo(t, s, td.Id, gen.TodoPatch{Why: ptr("the registrar lets only the owner of the account change the address, and that is you.")}, asAgentA)
	if deref(got.Why, "") != "the registrar lets only the owner of the account change the address, and that is you." || deref(got.How, "") != "At the registrar." {
		t.Errorf("a why that was replaced: %+v", got)
	}
	got = answerTodo(t, s, td.Id, gen.TodoPatch{Notes: ptr("Under DNS, the A record."), Why: ptr(whyRegistrar)}, asAgentA)
	if got.Notes != "Why: "+whyRegistrar+"\n\nUnder DNS, the A record." {
		t.Errorf("notes and why in one change: %q", got.Notes)
	}

	// From before: in the data without a why.
	if _, err := s.db.ExecContext(ctx, `UPDATE todos SET notes = 'At the registrar.' WHERE id = ?`, td.Id); err != nil {
		t.Fatal(err)
	}
	old := todoState(t, s, td.Id)
	if !mentions(deref(old.NotInFormat, nil), "the notes do not say why") || old.Why != nil {
		t.Fatalf("a todo for the human from before says what it lacks: %+v", old)
	}
	if got := answerTodo(t, s, td.Id, gen.TodoPatch{Title: ptr("Point the shop's domain to the new server")}, asAgentA); got.Title != "Point the shop's domain to the new server" {
		t.Errorf("its title can change: %+v", got)
	}
	if got := answerTodo(t, s, td.Id, gen.TodoPatch{Done: ptr(true)}, asAgentA); got.State != gen.TodoStateDone || got.NotInFormat != nil {
		t.Errorf("it can be ticked off, and then nothing is asked of it: %+v", got)
	}

	// A todo that an agent hands to the human needs a why from then on.
	mine := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Renew the certificate of the shop"}, asAgentA)
	_, err = s.UpdateTodo(ctx, mine.Id, gen.TodoPatch{Owner: human}, asAgentA)
	refusedFor(t, err, "the notes do not say why")
	if got := answerTodo(t, s, mine.Id, gen.TodoPatch{Owner: human, Why: ptr(whyRegistrar)}, asAgentA); got.Owner != ownerHuman || deref(got.Why, "") != whyRegistrar {
		t.Errorf("handed over with a why: %+v", got)
	}
}

// A mirrored list: a new line for the human without a why stops the list, and what stood there
// before is left alone.
func TestAMirroredListSaysWhyForTheHuman(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	human := ptr(ownerHuman)
	// From before the rule, already mirrored.
	old := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Give me the staging key", Owner: human, Why: ptr(whyRegistrar), Ref: ptr("key")}, asAgentA)
	if _, err := s.db.ExecContext(ctx, `UPDATE todos SET notes = '' WHERE id = ?`, old.Id); err != nil {
		t.Fatal(err)
	}
	list := func(more ...gen.TodoSyncEntry) gen.TodoSync {
		return gen.TodoSync{Todos: append([]gen.TodoSyncEntry{{Ref: "key", Title: "Give me the staging key", Owner: human}}, more...)}
	}
	if _, err := s.SyncTodos(ctx, p.Handle, list(), asAgentA); err != nil {
		t.Fatalf("a list with a line from before: %v", err)
	}
	_, err := s.SyncTodos(ctx, p.Handle, list(gen.TodoSyncEntry{Ref: "dns", Title: "Point the domain to the new server", Owner: human, Notes: ptr("At the registrar.")}), asAgentA)
	if err == nil || !mentions([]string{err.Error()}, "1 todo of the list is not in the format", `"Point the domain to the new server": the notes do not say why`) {
		t.Fatalf("a new line for the human without a why: %v", err)
	}
	all, err := s.SyncTodos(ctx, p.Handle, list(gen.TodoSyncEntry{Ref: "dns", Title: "Point the domain to the new server", Owner: human,
		Notes: ptr("Why: " + whyRegistrar + "\nAt the registrar.")}), asAgentA)
	if err != nil {
		t.Fatalf("with a why: %v", err)
	}
	var dns gen.Todo
	for _, td := range all {
		if deref(td.Ref, "") == "dns" {
			dns = td
		}
	}
	if deref(dns.Why, "") != whyRegistrar+"\nAt the registrar." {
		t.Errorf("the line with its why: %+v", dns)
	}
	// The file is the main copy: a why that is taken out of it there is not kept behind its back.
	_, err = s.SyncTodos(ctx, p.Handle, list(gen.TodoSyncEntry{Ref: "dns", Title: "Point the domain to the new server", Owner: human, Notes: ptr("At the registrar.")}), asAgentA)
	if err == nil || !mentions([]string{err.Error()}, `"Point the domain to the new server": the notes do not say why`) {
		t.Fatalf("a why taken out of the list: %v", err)
	}
}

// Agents are told: at the start of a session and wherever the format is said.
func TestAgentsAreToldToSayWhy(t *testing.T) {
	for _, want := range []string{"A todo for the human says why", `begins with "Why:"`, "40 to 500 characters", "2,000"} {
		if !strings.Contains(TodoFormat(), want) {
			t.Errorf("the format for todos does not say %q:\n%s", want, TodoFormat())
		}
	}
}

// The human sends a todo back: the agents of its project are asked for a revised version, the
// todo waits on them and not on the human, and comes back under its code with what it said before
// (the human, 2026-12-30: "Also offer by todos to ask for a revision").
func TestTheHumanAsksForARevisionOfATodo(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	td := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Point the domain to the new server", Owner: ptr(ownerHuman), Notes: ptr(testWhy + "\n\nAt the registrar.")}, asAgentA)
	own := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Call the bank"}, asHuman)

	// Only the human asks, and only for what an agent wrote and is still to be done.
	var no *Error
	if _, err := s.UpdateTodo(ctx, td.Id, gen.TodoPatch{Revise: ptr(true), Reply: ptr("Which registrar?")}, asAgentA); !errors.As(err, &no) || no.Status != 403 {
		t.Errorf("an agent asks for a revision: %v", err)
	}
	if _, err := s.UpdateTodo(ctx, own.Id, gen.TodoPatch{Revise: ptr(true)}, asHuman); err == nil || !strings.Contains(err.Error(), "your own words") {
		t.Errorf("a revision of the human's own todo: %v", err)
	}
	if _, err := s.UpdateTodo(ctx, td.Id, gen.TodoPatch{Revise: ptr(true), Done: ptr(true)}, asHuman); err == nil || !strings.Contains(err.Error(), "not both") {
		t.Errorf("sent back and ticked off at once: %v", err)
	}

	got := answerTodo(t, s, td.Id, gen.TodoPatch{Revise: ptr(true), Reply: ptr("Which registrar, and where do I find the new address?")}, asHuman)
	if n := len(got.Replies); n != 1 || got.Replies[0].Kind != gen.TodoReplyKindRevise || !got.Replies[0].Human ||
		got.Replies[0].Text != "Which registrar, and where do I find the new address?" || got.Replies[0].MessageId == nil {
		t.Fatalf("the request in the exchange: %+v", got.Replies)
	}
	if got.RevisionAskedAt == nil || got.State != gen.TodoStateOpen {
		t.Errorf("it waits for its revision, and stays open: %+v", got)
	}
	mustSay(t, inboxOf(t, s, p.Handle, agentA).Text, `The human asks you to revise their todo "Point the domain to the new server" (T1)`,
		"Which registrar, and where do I find the new address?", "todo_update", "It keeps its code", "do not add another todo")
	// It waits on the agents: the rounds leave it out.
	if open, _, err := s.todosToGoThrough(ctx, ""); err != nil || len(open) != 1 || open[0].Id != own.Id {
		t.Errorf("the rounds while it waits for its revision: %+v %v", open, err)
	}

	// The agent rewords it: the request is answered, and what it said before stays.
	clock.advance(time.Minute)
	before := got.Notes
	revised := answerTodo(t, s, td.Id, gen.TodoPatch{Why: ptr("the registrar lets only the owner of the account change the address, and the launch waits on it."),
		Notes: ptr("At registrar.example, under DNS: set the A record to 203.0.113.7.")}, asAgentA)
	last := revised.Replies[len(revised.Replies)-1]
	if last.Kind != gen.TodoReplyKindRevised || last.Human || last.Before != nil || deref(last.BeforeNotes, "") != before {
		t.Fatalf("the rewording in the exchange: %+v", last)
	}
	if revised.RevisionAskedAt != nil {
		t.Errorf("it still waits for its revision: %+v", revised.RevisionAskedAt)
	}
	if _, ok := agentAnswered(revised); !ok {
		t.Error("the reworded todo does not call the human")
	}
	if open, _, err := s.todosToGoThrough(ctx, ""); err != nil || len(open) != 2 {
		t.Errorf("the rounds after the revision: %+v %v", open, err)
	}

	// Without words the agents are asked for what is most often missing.
	clock.advance(time.Minute)
	got = answerTodo(t, s, td.Id, gen.TodoPatch{Revise: ptr(true)}, asHuman)
	if got.RevisionAskedAt == nil {
		t.Fatalf("asked again: %+v", got.Replies)
	}
	mustSay(t, inboxOf(t, s, p.Handle, agentA).Text, "They did not say what is missing", "why it is theirs to do", "how to do it")
	// A title changed on request keeps the title before as well.
	clock.advance(time.Minute)
	revised = answerTodo(t, s, td.Id, gen.TodoPatch{Title: ptr("Point shop.example to the new server at the registrar")}, asAgentA)
	if last := revised.Replies[len(revised.Replies)-1]; last.Kind != gen.TodoReplyKindRevised || deref(last.Before, "") != "Point the domain to the new server" || last.BeforeNotes != nil {
		t.Errorf("a title reworded on request: %+v", last)
	}
	// An agent that answers in words instead ends the wait too: the human reads that.
	clock.advance(time.Minute)
	answerTodo(t, s, td.Id, gen.TodoPatch{Revise: ptr(true), Reply: ptr("Shorter, please.")}, asHuman)
	said := answerTodo(t, s, td.Id, gen.TodoPatch{Reply: ptr("It is as short as it can be: every step is needed.")}, asAgentA)
	if said.RevisionAskedAt != nil {
		t.Errorf("an answered request still waits: %+v", said.RevisionAskedAt)
	}
	// Notes that change without a request are no rewording to look at, as before.
	n := len(said.Replies)
	if quiet := answerTodo(t, s, td.Id, gen.TodoPatch{Notes: ptr(testWhy + "\n\nAt registrar.example, under DNS.")}, asAgentA); len(quiet.Replies) != n {
		t.Errorf("notes changed without a request: %+v", quiet.Replies[n:])
	}
	// A finished todo is not sent back.
	answerTodo(t, s, td.Id, gen.TodoPatch{Done: ptr(true)}, asHuman)
	if _, err := s.UpdateTodo(ctx, td.Id, gen.TodoPatch{Revise: ptr(true)}, asHuman); err == nil || !strings.Contains(err.Error(), "is finished") {
		t.Errorf("a revision of a finished todo: %v", err)
	}
}

// A todo for agents can be sent back as well: it stops waiting when its agent rewords it, and
// nobody is asked why it is the human's.
func TestTheHumanAsksForARevisionOfATodoForAgents(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	td := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Make CI faster", Notes: ptr("It takes 20 minutes.")}, asAgentA)
	got := answerTodo(t, s, td.Id, gen.TodoPatch{Revise: ptr(true)}, asHuman)
	if got.RevisionAskedAt == nil {
		t.Fatalf("sent back: %+v", got)
	}
	told := inboxOf(t, s, p.Handle, agentA).Text
	mustSay(t, told, `The human asks you to revise the todo "Make CI faster" (T1) for ai`, "They did not say what is missing", "what is to be done, and how")
	if strings.Contains(told, "theirs to do") {
		t.Errorf("a todo for agents is nobody's to explain as the human's:\n%s", told)
	}
	clock.advance(time.Minute)
	revised := answerTodo(t, s, td.Id, gen.TodoPatch{Title: ptr("Halve the time of CI by caching the modules"), Notes: ptr("It takes 20 minutes; the download of modules is 11 of them.")}, asAgentA)
	if revised.RevisionAskedAt != nil {
		t.Fatalf("reworded, and it still waits: %+v", revised.Replies)
	}
	if last := revised.Replies[len(revised.Replies)-1]; last.Kind != gen.TodoReplyKindRevised || deref(last.Before, "") != "Make CI faster" || deref(last.BeforeNotes, "") != "It takes 20 minutes." {
		t.Errorf("what it said before: %+v", last)
	}
	// Without a request, an agent's change of its own todo is no entry in the exchange.
	n := len(revised.Replies)
	if quiet := answerTodo(t, s, td.Id, gen.TodoPatch{Title: ptr("Halve the time of CI")}, asAgentA); len(quiet.Replies) != n {
		t.Errorf("an entry for a change nobody asked for: %+v", quiet.Replies[n:])
	}
}

// A request for a revision belongs to the round of a chore in which it was made.
func TestARevisionAskedBeforeTheLastTickIsOver(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	td := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Look at the backups", Owner: ptr(ownerHuman), Recurrence: &gen.TodoRecurrence{Every: 1, Unit: gen.Week}}, asAgentA)
	answerTodo(t, s, td.Id, gen.TodoPatch{Revise: ptr(true), Reply: ptr("Which backups?")}, asHuman)
	clock.advance(time.Hour)
	answerTodo(t, s, td.Id, gen.TodoPatch{Done: ptr(true)}, asHuman)
	clock.advance(8 * 24 * time.Hour)
	if again := todoState(t, s, td.Id); again.State != gen.TodoStateOpen || again.RevisionAskedAt != nil {
		t.Errorf("due again, a round later: state %s, revision asked %v", again.State, again.RevisionAskedAt)
	}
}
