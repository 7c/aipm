package core

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/7c/aipm/internal/api/gen"
)

// prose is a text of n characters in ordinary words, in one paragraph.
func prose(n int) string {
	const some = "the release waits for the numbers of the last three days "
	text := strings.Repeat(some, n/len(some)+1)
	return strings.TrimSpace(text[:n-1]) + strings.Repeat("x", n-len(strings.TrimSpace(text[:n-1])))
}

// asList is a text of about n characters as a list of short points.
func asList(n int) string {
	var b strings.Builder
	for i := 0; b.Len() < n-60; i++ {
		fmt.Fprintf(&b, "- point %d: the numbers of that day were compared\n", i+1)
	}
	return strings.TrimSpace(b.String())
}

func mentions(problems []string, parts ...string) bool {
	all := strings.Join(problems, "\n")
	for _, part := range parts {
		if !strings.Contains(all, part) {
			return false
		}
	}
	return true
}

// What an agent writes as a todo has a shape the human can read on a board of many projects.
func TestTheFormatOfATodo(t *testing.T) {
	for _, c := range []struct {
		name, title, notes string
		want               []string // what each problem says; none: it fits
	}{
		{"a short todo", "Make CI faster", "It takes 20 minutes.\n\n- cache the modules\n- split the browser tests", nil},
		{"no notes", "Renew the certificate", "", nil},
		{"a title of 140 characters", prose(140), "", nil},
		{"a title of 141 characters", prose(141), "", []string{"the title has 141 characters (at most 140)"}},
		{"letters of other alphabets count once each", strings.Repeat("ж", 140), strings.Repeat("ж", 500), nil},
		{"three codes in a title", "Move the gate of M4 behind T12, as D9 says", "", nil},
		{"a title that is a row of codes", "M4 P2 DB = S1 copy + S2 compare + S3 switch; S4 / S5 later", "",
			[]string{"the title names 7 codes (M4, P2, S1 and 4 more; at most 3)"}},
		{"names of things are not codes", "Serve HTTP/2 and IPv6 with Go 1.26 on port 7717 for 23 shops", "", nil},
		{"a paragraph of 500 characters", "Shorten the report", prose(500), nil},
		{"a paragraph of 501 characters", "Shorten the report", prose(501),
			[]string{"a paragraph of the notes has 501 characters (at most 500)", `it begins "the release waits`}},
		{"lines that run on are one paragraph", "Shorten the report", prose(200) + "\n" + prose(200) + "\n" + prose(200),
			[]string{"a paragraph of the notes has 602 characters"}},
		{"the same as three paragraphs", "Shorten the report", prose(200) + "\n\n" + prose(200) + "\n\n" + prose(200), nil},
		{"points of a list are each their own", "Shorten the report", "- " + prose(300) + "\n- " + prose(300) + "\n1. " + prose(300), nil},
		{"rows of a table and lines of code too", "Shorten the report",
			"| day | compared |\n|---|---|\n| " + prose(180) + " | 1 |\n| " + prose(180) + " | 2 |\n| " + prose(180) + " | 3 |\n\n```\n" + prose(190) + "\n" + prose(190) + "\n" + prose(190) + "\n```", nil},
		{"details of 1200 characters", "Shorten the report", asList(1200), nil},
		{"details that are too long", "Shorten the report", asList(1200) + "\n" + asList(400),
			[]string{"the notes have ", " characters (at most 1,200)", "a file of the project"}},
		{"everything at once", "M4 P2 DB = S1 + S2 + S3; S4 / S5 " + prose(120), prose(2600),
			[]string{"the title has ", "the title names 7 codes", "the notes have 2,600 characters (at most 1,200)", "a paragraph of the notes has 2,600 characters"}},
	} {
		got := todoFormat(c.title, c.notes, ownerAI)
		switch {
		case c.want == nil && len(got) > 0:
			t.Errorf("%s: it fits, but: %q", c.name, got)
		case c.want != nil && !mentions(got, c.want...):
			t.Errorf("%s: got %q, want all of %q", c.name, got, c.want)
		}
	}
	if got := todoFormat(prose(141), prose(2600), ownerAI); len(got) != 3 {
		t.Errorf("one sentence for each point, not more: %q", got)
	}
}

func wall(t *testing.T, s *Service, id string, notes string) {
	t.Helper()
	if _, err := s.db.Exec(`UPDATE todos SET notes = ? WHERE id = ?`, notes, id); err != nil {
		t.Fatal(err)
	}
}

// An agent's todo that does not fit is refused, with every point at once. The human writes as
// they like, and what stands on the board from before can still be ticked off and changed.
func TestAnAgentsTodoIsHeldToTheFormat(t *testing.T) {
	s, _, p, _, todos := waitingShop(t)
	count := func() int {
		t.Helper()
		all, err := s.ListTodos(ctx, p.Handle, "", "")
		if err != nil {
			t.Fatal(err)
		}
		return len(all)
	}
	before := count()

	_, err := s.CreateTodo(ctx, p.Handle, gen.TodoCreate{Title: "M4 P2 DB = S1 + S2 + S3; S4 / S5 later", Notes: ptr(prose(2600))}, asAgentA)
	if err == nil || !mentions([]string{err.Error()}, "not in the format for todos", "the title names 7 codes",
		"the notes have 2,600 characters (at most 1,200)", "a paragraph of the notes has 2,600 characters (at most 500)") {
		t.Fatalf("an agent's wall of text: %v", err)
	}
	var bad *Error
	if !errors.As(err, &bad) || bad.Status != 400 {
		t.Errorf("it is the caller's to put right (400): %#v", err)
	}
	if count() != before {
		t.Error("what was refused is on the board all the same")
	}
	if _, err := s.CreateTodo(ctx, p.Handle, gen.TodoCreate{Title: "M4 P2 DB = S1 + S2 + S3; S4 / S5 later", Notes: ptr(prose(2600))}, asHuman); err != nil {
		t.Errorf("the human writes as they like: %v", err)
	}
	fits := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Shorten the report", Notes: ptr("Why: nobody reads 40 pages.\n\n- keep the numbers\n- drop the history")}, asAgentA)

	// Changing it: only what changes is looked at.
	if _, err := s.UpdateTodo(ctx, fits.Id, gen.TodoPatch{Notes: ptr(prose(600))}, asAgentA); err == nil || !strings.Contains(err.Error(), "a paragraph of the notes has 600 characters") {
		t.Errorf("details changed into a wall: %v", err)
	}
	if _, err := s.UpdateTodo(ctx, fits.Id, gen.TodoPatch{Title: ptr(prose(150))}, asAgentA); err == nil || !strings.Contains(err.Error(), "the title has 150 characters") {
		t.Errorf("a title changed into a long one: %v", err)
	}
	if got := answerTodo(t, s, fits.Id, gen.TodoPatch{Notes: ptr(prose(600))}, asHuman); len(got.Notes) != 600 {
		t.Errorf("the human may: %+v", got)
	}

	// From before the format: it stays, can be ticked off, and its title can change while the
	// details are as they were.
	old := todos["T3"]
	wall(t, s, old.Id, prose(3000))
	if got := answerTodo(t, s, old.Id, gen.TodoPatch{Title: ptr("Write the release notes for 2.0")}, asAgentA); got.Title != "Write the release notes for 2.0" {
		t.Errorf("the title of an old one: %+v", got)
	}
	if got := answerTodo(t, s, old.Id, gen.TodoPatch{Notes: ptr(prose(3000)), Done: ptr(true)}, asAgentA); got.State != gen.TodoStateDone {
		t.Errorf("an old one is ticked off as it is: %+v", got)
	}

	// What an agent says about a todo is read in the same place.
	if _, err := s.UpdateTodo(ctx, todos["T2"].Id, gen.TodoPatch{Reply: ptr(prose(700))}, asAgentA); err == nil ||
		!mentions([]string{err.Error()}, "not in the format", "a paragraph of the reply has 700 characters (at most 500)") {
		t.Errorf("an agent's reply as a wall: %v", err)
	}
	if _, err := s.UpdateTodo(ctx, todos["T2"].Id, gen.TodoPatch{Reply: ptr(asList(1200) + "\n" + asList(300))}, asAgentA); err == nil ||
		!strings.Contains(err.Error(), "the reply has ") {
		t.Errorf("an agent's reply that is too long: %v", err)
	}
	if _, err := s.UpdateTodo(ctx, todos["T2"].Id, gen.TodoPatch{Reply: ptr("Ordered: the machine comes on Friday.")}, asAgentA); err != nil {
		t.Errorf("a short reply: %v", err)
	}
	if _, err := s.UpdateTodo(ctx, todos["T2"].Id, gen.TodoPatch{Reply: ptr(prose(700))}, asHuman); err != nil {
		t.Errorf("the human's reply: %v", err)
	}
}

// The list is taken when its new and changed lines fit, and every line that does not is named.
func TestTheListIsRefusedUntilItsLinesFit(t *testing.T) {
	s, _, p, _, todos := waitingShop(t)
	old := todos["T3"]
	wall(t, s, old.Id, prose(3000))
	list := func(entries ...gen.TodoSyncEntry) ([]gen.Todo, error) {
		return s.SyncTodos(ctx, p.Handle, gen.TodoSync{Todos: entries}, asAgentA)
	}
	titles := func() string {
		t.Helper()
		all, err := s.ListTodos(ctx, p.Handle, "", "")
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, td := range all {
			out = append(out, td.Title)
		}
		return strings.Join(out, " | ")
	}
	before := titles()

	_, err := list(
		gen.TodoSyncEntry{Ref: "ci", Title: "Make CI faster"},
		gen.TodoSyncEntry{Ref: "gate", Title: "M4 P2 DB = S1 + S2 + S3; S4 / S5 later"},
		gen.TodoSyncEntry{Ref: "report", Title: "Shorten the report", Notes: ptr(prose(800))},
	)
	if err == nil || !mentions([]string{err.Error()}, "2 todos of the list are not in the format for todos", "nothing of the list was taken",
		`"M4 P2 DB = S1 + S2 + S3; S4 / S5 later"`, "the title names 7 codes", `"Shorten the report"`, "a paragraph of the notes has 800 characters") {
		t.Fatalf("a list with two lines that do not fit: %v", err)
	}
	if strings.Contains(err.Error(), "Make CI faster") {
		t.Errorf("the line that fits is named too: %v", err)
	}
	if got := titles(); got != before {
		t.Errorf("something of a refused list is on the board:\n%s\nwas\n%s", got, before)
	}

	// What is finished is history: nobody is asked to rewrite it. And a line of the board that
	// the list does not change is not looked at again.
	all, err := list(
		gen.TodoSyncEntry{Ref: "ci", Title: "Make CI faster"},
		gen.TodoSyncEntry{Ref: "old", Title: "A1 A2 A3 A4 A5 were moved", Notes: ptr(prose(2000)), Done: ptr(true)},
		gen.TodoSyncEntry{Ref: old.Code, Title: old.Title, Notes: ptr(prose(3000)), Done: ptr(true)},
	)
	if err != nil {
		t.Fatalf("finished lines and unchanged ones: %v", err)
	}
	done := 0
	for _, td := range all {
		if td.State == gen.TodoStateDone && (td.Code == old.Code || deref(td.Ref, "") == "old") {
			done++
		}
	}
	if done != 2 {
		t.Errorf("both finished lines are on the board, ticked off: %d", done)
	}

	// A list that outlived the server's data brings its codes along: such a line was on a board
	// before, and comes back as it is. It says that it does not fit, like any other from before.
	all, err = list(
		gen.TodoSyncEntry{Ref: "ci", Title: "Make CI faster"},
		gen.TodoSyncEntry{Ref: "T40", Title: "Move the shop to the larger machine", Notes: ptr(prose(2000))},
	)
	if err != nil {
		t.Fatalf("a line with a code that the board does not know: %v", err)
	}
	back := false
	for _, td := range all {
		if td.Code == "T40" {
			back = td.State == gen.TodoStateOpen && mentions(deref(td.NotInFormat, nil), "the notes have 2,000 characters")
		}
	}
	if !back {
		t.Error("it is not back on the board, open and marked as not in the format")
	}

	// A line of the board that the list changes into a wall is refused like a new one.
	if _, err := list(gen.TodoSyncEntry{Ref: "ci", Title: "Make CI faster", Notes: ptr(prose(900))}); err == nil ||
		!mentions([]string{err.Error()}, "1 todo of the list is not in the format", `"Make CI faster"`) {
		t.Errorf("a changed line: %v", err)
	}
}

// A question has a shape too: one question, a short background, a few options with short labels.
func TestAQuestionIsHeldToTheFormat(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	options := func(n int) *[]gen.DecisionOption {
		out := make([]gen.DecisionOption, n)
		for i := range out {
			out[i] = gen.DecisionOption{Key: fmt.Sprintf("o%d", i+1), Label: fmt.Sprintf("Way %d", i+1)}
		}
		return &out
	}
	for _, c := range []struct {
		name string
		in   gen.DecisionCreate
		want []string
	}{
		{"a short question", gen.DecisionCreate{Question: "Keep the old address for partners?", Context: ptr("Two partners still use it.\n\n- one asked for time until March\n- the other did not answer"), Options: options(3)}, nil},
		{"a question of 200 characters", gen.DecisionCreate{Question: prose(199) + "?"}, nil},
		{"a question of 201 characters", gen.DecisionCreate{Question: prose(200) + "?"}, []string{"the question has 201 characters (at most 200)", "background"}},
		{"a question that is a row of codes", gen.DecisionCreate{Question: "D46 replaces D45: A1 before A2, or M4 with T12?"},
			[]string{"the question names 6 codes (D46, D45, A1 and 3 more; at most 3)"}},
		{"a background that is one block", gen.DecisionCreate{Question: "Keep it?", Context: ptr(prose(900))},
			[]string{"a paragraph of the background has 900 characters (at most 500)"}},
		{"a background that is too long", gen.DecisionCreate{Question: "Keep it?", Context: ptr(asList(2000) + "\n" + asList(300))},
			[]string{"the background has ", "(at most 2,000)"}},
		{"seven options", gen.DecisionCreate{Question: "Which way?", Options: options(7)}, []string{"there are 7 options (at most 6)"}},
		{"a label that is a sentence", gen.DecisionCreate{Question: "Which way?", Options: &[]gen.DecisionOption{{Key: "a", Label: "Go on"}, {Key: "b", Label: prose(61)}}},
			[]string{`the label of option 2 has 61 characters (at most 60)`, "description"}},
		{"a description that is a paragraph", gen.DecisionCreate{Question: "Which way?", Options: &[]gen.DecisionOption{{Key: "a", Label: "Go on", Description: ptr(prose(201))}}},
			[]string{"the description of option 1 has 201 characters (at most 200)"}},
	} {
		d, err := s.AskDecision(ctx, p.Handle, c.in, agentA)
		switch {
		case c.want == nil && err != nil:
			t.Errorf("%s: %v", c.name, err)
		case c.want != nil && (err == nil || !mentions([]string{err.Error()}, append(c.want, "not in the format for questions")...)):
			t.Errorf("%s: got %v (%s), want all of %q", c.name, err, d.Code, c.want)
		}
	}
	open, err := s.ListDecisions(ctx, p.Handle, "open")
	if err != nil || len(open) != 2 {
		t.Fatalf("only the two that fit were asked: %d, %v", len(open), err)
	}

	// A revised version is held to it as a new question is.
	d := open[0]
	if _, err := s.ReviseDecision(ctx, d.Id, gen.DecisionRevise{Context: ptr(prose(900)), WhatChanged: "More background."}, agentA); err == nil ||
		!mentions([]string{err.Error()}, "not in the format for questions", "a paragraph of the background has 900 characters") {
		t.Errorf("revised into a wall: %v", err)
	}
	if got := mustDecision(t, s, d.Id); got.Version != 1 {
		t.Errorf("a refused revision is no version: %+v", got.Version)
	}
	if _, err := s.ReviseDecision(ctx, d.Id, gen.DecisionRevise{Context: ptr("Two partners still use it."), WhatChanged: "Shorter."}, agentA); err != nil {
		t.Errorf("a revision that fits: %v", err)
	}
}

// What stood on the board before the format, and does not fit it, says so: the agents of its
// project are told, and the board can mark it.
func TestWhatDoesNotFitYetSaysSo(t *testing.T) {
	s, _, p, _, todos := waitingShop(t)
	wall(t, s, todos["T3"].Id, prose(3000)) // an agent's, for agents, open
	wall(t, s, todos["T2"].Id, prose(3000)) // an agent's, for the human, open
	wall(t, s, todos["T4"].Id, prose(3000)) // ticked off
	own := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Call the landlord", Notes: ptr(prose(3000))}, asHuman)
	d, err := s.AskDecision(ctx, p.Handle, gen.DecisionCreate{Question: "Keep the old address for partners?"}, agentA)
	if err != nil {
		t.Fatal(err)
	}
	answered, err := s.AskDecision(ctx, p.Handle, gen.DecisionCreate{Question: "Ship on Friday?"}, agentA)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE decisions SET context = ?`, prose(3000)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AnswerDecision(ctx, answered.Id, gen.DecisionAnswer{Text: ptr("yes")}); err != nil {
		t.Fatal(err)
	}

	all, err := s.ListTodos(ctx, p.Handle, "", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, td := range all {
		problems := deref(td.NotInFormat, nil)
		switch td.Code {
		case "T3":
			if !mentions(problems, "the notes have 3,000 characters (at most 1,200)", "a paragraph of the notes has 3,000 characters") || len(problems) != 2 {
				t.Errorf("%s does not fit and says so: %q", td.Code, problems)
			}
		case "T2":
			// For the human: its notes have more room, and they are to say why.
			if !mentions(problems, "the notes do not say why", "the notes have 3,000 characters (at most 2,000)", "a paragraph of the notes has 3,000 characters") || len(problems) != 3 {
				t.Errorf("%s does not fit and says so: %q", td.Code, problems)
			}
		default:
			if td.NotInFormat != nil {
				t.Errorf("%s (%s, by %s) fits, is done, or is the human's own: %q", td.Code, td.State, td.CreatedBy, problems)
			}
		}
	}
	if own.NotInFormat != nil {
		t.Errorf("the human's own todo: %q", *own.NotInFormat)
	}
	if got := mustDecision(t, s, d.Id); !mentions(deref(got.NotInFormat, nil), "the background has 3,000 characters (at most 2,000)") {
		t.Errorf("an open question that does not fit: %q", deref(got.NotInFormat, nil))
	}
	if got := mustDecision(t, s, answered.Id); got.NotInFormat != nil {
		t.Errorf("an answered question is history: %q", *got.NotInFormat)
	}
}

// Agents are told the format before they write, and at the start of a session what of their
// project does not fit yet.
func TestAgentsAreToldTheFormat(t *testing.T) {
	for _, want := range []string{"refused", "140", "1,200", "200", "2,000", "500", "short paragraphs or a list", "a file of the project"} {
		if !strings.Contains(KeepShort, want) {
			t.Errorf("the rule does not say %q:\n%s", want, KeepShort)
		}
	}
	for _, n := range []int{formatTitle, formatNotes, formatQuestion, formatContext, formatParagraph} {
		if !strings.Contains(KeepShort+" ", " "+grouped(n)) {
			t.Errorf("the rule says another number than the server enforces: %s is missing in\n%s", grouped(n), KeepShort)
		}
	}
	if !strings.Contains(Protocol, KeepShort) {
		t.Error("the reminder that goes with everything AIPM says to an agent does not have it")
	}
	if n := len(KeepShort); n > 420 {
		t.Errorf("it is said in every session: keep it short (%d characters)", n)
	}

	s, _, p, _, todos := waitingShop(t)
	start := func() string {
		t.Helper()
		proj, err := s.projectByRef(ctx, s.db, p.Handle)
		if err != nil {
			t.Fatal(err)
		}
		text, err := s.digest(ctx, s.db, proj)
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	if text := start(); strings.Contains(text, "not in the format") {
		t.Errorf("everything fits, and nothing is left to anybody:\n%s", text)
	}
	for _, code := range []string{"T1", "T2", "T3", "T5"} {
		wall(t, s, todos[code].Id, prose(3000))
	}
	wall(t, s, todos["T4"].Id, prose(3000)) // ticked off
	d, err := s.AskDecision(ctx, p.Handle, gen.DecisionCreate{Question: "Keep the old address for partners?"}, agentA)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE decisions SET context = ? WHERE id = ?`, prose(3000), d.Id); err != nil {
		t.Fatal(err)
	}
	text := start()
	want := "Left to you: 4 open todos (T1, T2, T3 and 1 more) and 1 open question (" + d.Code + ") of this project are from before the format and not in it."
	if !strings.Contains(text, want) || !strings.Contains(text, "The aipm status tool says what each one does not meet") {
		t.Errorf("the start of a session does not name what does not fit yet, want %q:\n%s", want, text)
	}
	if strings.Contains(text, "T4") {
		t.Errorf("what is ticked off is history:\n%s", text)
	}
}
