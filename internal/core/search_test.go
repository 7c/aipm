package core

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// The human looked for the name of a setting to find out who had ordered a change (2026-12-30:
// "i want to freely search for 'worker_rlimit_nofile' among all project, i wanted know who
// ordered the change"). It stood in the background of two questions and in the details of a
// todo, where the quick find, which reads titles, does not look.

type searchBoard struct {
	s          *Service
	clock      *fakeClock
	shop, blog gen.Project
	asked      gen.Decision
}

// boardToSearch is two projects in which a setting's name stands in many kinds of things.
func boardToSearch(t *testing.T) searchBoard {
	t.Helper()
	s, clock := newTestService(t)
	b := searchBoard{s: s, clock: clock, shop: mustProject(t, s, "/opt/shop"), blog: mustProject(t, s, "/opt/blog")}
	plan := samplePlan()
	plan.Document = ptr("# Stripe migration\n\nThe web server needs more open files first: worker_rlimit_nofile is at its default.")
	if _, err := s.CreatePlan(ctx, b.shop.Handle, plan, agentA); err != nil {
		t.Fatal(err)
	}
	clock.advance(time.Minute)
	noteAs(t, s, b.shop.Handle, "M2", "in_progress", "Raised worker_rlimit_nofile on the test machine", agentA)
	clock.advance(time.Minute)
	var err error
	if b.asked, err = s.AskDecision(ctx, b.shop.Handle, gen.DecisionCreate{Question: "May the web server open more files at once?",
		Context: ptr("The log of the web server said \"too many open files\" on two mornings of last week, each time while the nightly report was still being written.\n\nNothing was lost, but pages were slow.\n\nThe change:\n\n- `worker_rlimit_nofile 65536`\n- `worker_connections 16384`"),
		Options: &[]gen.DecisionOption{{Key: "yes", Label: "Yes, more files"}, {Key: "no", Label: "No, as it is"}}}, agentA); err != nil {
		t.Fatal(err)
	}
	clock.advance(time.Minute)
	if _, err := s.AnswerDecision(ctx, b.asked.Id, gen.DecisionAnswer{Option: ptr("yes"), Text: ptr("On the test machine only.")}); err != nil {
		t.Fatal(err)
	}
	clock.advance(time.Minute)
	td := addTodo(t, s, b.blog.Handle, gen.TodoCreate{Title: "Let the web server of the blog open more files", Owner: ptr(ownerHuman),
		Notes: ptr(testWhy + "\n\nIn nginx.conf: `worker_rlimit_nofile 65535;`, then a reload.")}, asAgentA)
	clock.advance(time.Minute)
	answerTodo(t, s, td.Id, gen.TodoPatch{Reply: ptr("Is worker_rlimit_nofile not set by Puppet?")}, asHuman)
	clock.advance(time.Minute)
	if _, err := s.CreateNote(ctx, b.blog.Handle, gen.NoteCreate{Body: "Leave worker_rlimit_nofile alone until I say so."}); err != nil {
		t.Fatal(err)
	}
	// Things that look alike and are not it.
	addTodo(t, s, b.blog.Handle, gen.TodoCreate{Title: "Count the workers", Notes: ptr("workerXrlimitXnofile is no setting; 100% of the workers are busy")}, asAgentA)
	return b
}

func kindsOf(hits []gen.SearchHit) []string {
	var out []string
	for _, h := range hits {
		out = append(out, string(h.Kind)+":"+h.Where)
	}
	return out
}

func hitOf(t *testing.T, res gen.SearchResult, kind gen.SearchKind, where string) gen.SearchHit {
	t.Helper()
	for _, h := range res.Hits {
		if h.Kind == kind && h.Where == where {
			return h
		}
	}
	t.Fatalf("no hit of kind %s in its %s among %v", kind, where, kindsOf(res.Hits))
	return gen.SearchHit{}
}

func TestTheHumanSearchesEverythingOnTheBoard(t *testing.T) {
	b := boardToSearch(t)
	s := b.s
	res, err := s.Search(ctx, SearchFor{Words: "worker_rlimit_nofile"}, asHuman)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.Words, []string{"worker_rlimit_nofile"}) || res.More {
		t.Errorf("the words looked for: %v, more %v", res.Words, res.More)
	}

	// The question, with what was answered: that is who ordered it.
	q := hitOf(t, res, gen.SearchDecision, "background")
	if q.Title != "May the web server open more files at once?" || deref(q.Code, "") != "D1" || deref(q.ProjectHandle, "") != b.shop.Handle ||
		q.Url != "/p/"+b.shop.Handle+"/decisions?d=D1" || deref(q.By, "") != agentA {
		t.Errorf("the question: %+v", q)
	}
	if fact := deref(q.Fact, ""); !strings.Contains(fact, "you answered: Yes, more files") || !strings.Contains(fact, "On the test machine only.") {
		t.Errorf("what became of the question: %q", fact)
	}
	if !strings.Contains(q.Snippet, "worker_rlimit_nofile 65536") || strings.Contains(q.Snippet, "\n") || !strings.HasPrefix(q.Snippet, "…") {
		t.Errorf("the words around the hit, on one line: %q", q.Snippet)
	}
	// The todo, its exchange, the plan's document, the note of a module, and the human's own words.
	td := hitOf(t, res, gen.SearchTodo, "details")
	if deref(td.Code, "") != "T1" || td.Url != "/p/"+b.blog.Handle+"/todos?q=T1&list=all" || !strings.Contains(deref(td.Fact, ""), "to be done, for human") {
		t.Errorf("the todo: %+v", td)
	}
	// What was said about a todo is a part of it: found with it, and by itself where only it has the words.
	if said, err := s.Search(ctx, SearchFor{Words: "set by puppet", Kinds: []string{"todo"}}, asHuman); err != nil || len(said.Hits) != 1 || said.Hits[0].Where != "exchange" ||
		deref(said.Hits[0].By, "") != "human" || deref(said.Hits[0].Code, "") != "T1" {
		t.Errorf("the human's reply on the todo: %+v %v", said.Hits, err)
	}
	if doc := hitOf(t, res, gen.SearchPlan, "document"); doc.Title != "Stripe migration" || deref(doc.Code, "") != "PL1" || doc.Url != "/p/"+b.shop.Handle+"/document?plan=PL1" {
		t.Errorf("the plan's document: %+v", doc)
	}
	// A module says which plan it is of by the plan's title, with the code beside it.
	if note := hitOf(t, res, gen.SearchItem, "note"); note.Title != "Refund flow" || deref(note.Code, "") != "M2" ||
		deref(note.Fact, "") != "in progress, in the plan Stripe migration (PL1)" || note.Url != "/p/"+b.shop.Handle+"?plan=PL1&item=M2" {
		t.Errorf("the note of a module: %+v", note)
	}
	if mine := hitOf(t, res, gen.SearchMessage, "your words"); deref(mine.By, "") != "human" || deref(mine.ProjectHandle, "") != b.blog.Handle ||
		!strings.Contains(mine.Snippet, "Leave worker_rlimit_nofile alone") {
		t.Errorf("the human's note: %+v", mine)
	}
	// Newest first, and nothing that only looks alike: the underscore is no wildcard.
	for i := 1; i < len(res.Hits); i++ {
		if a, b := res.Hits[i-1].At, res.Hits[i].At; a != nil && b != nil && a.Before(*b) {
			t.Errorf("hit %d is older than the one after it: %v", i-1, kindsOf(res.Hits))
		}
	}
	for _, h := range res.Hits {
		if h.Title == "Count the workers" {
			t.Errorf("a todo that only looks alike is found: %+v", h)
		}
	}
	// One hit for one thing, however many of its parts have the word.
	if res.Counts[string(gen.SearchDecision)] != 1 || res.Counts[string(gen.SearchTodo)] != 1 || res.Counts[string(gen.SearchPlan)] != 1 {
		t.Errorf("how many of each kind: %v", res.Counts)
	}

	// Every word has to be there, in whatever case; what is in quotes is one word with its spaces.
	for query, want := range map[string]int{"WORKER_RLIMIT 65536": 1, "worker_rlimit puppet": 1, `"more files at"`: 1, `"files more"`: 0, "100%": 1, "10_%": 0, "nginx.conf": 1} {
		got, err := s.Search(ctx, SearchFor{Words: query, Kinds: []string{"decision", "todo"}}, asHuman)
		if err != nil || len(got.Hits) != want {
			t.Errorf("%q: %d hits, want %d (%v) %v", query, len(got.Hits), want, kindsOf(got.Hits), err)
		}
	}
	// Narrowed down to a project and to kinds, and cut at a limit that says so.
	if in, _ := s.Search(ctx, SearchFor{Words: "worker_rlimit_nofile", Project: b.blog.Handle}, asHuman); len(in.Hits) == 0 || slices.ContainsFunc(in.Hits, func(h gen.SearchHit) bool {
		return deref(h.ProjectHandle, "") != b.blog.Handle
	}) {
		t.Errorf("in one project: %v", kindsOf(in.Hits))
	}
	if few, _ := s.Search(ctx, SearchFor{Words: "worker_rlimit_nofile", Limit: ptr(2)}, asHuman); len(few.Hits) != 2 || !few.More || few.Counts[string(gen.SearchTodo)] != 1 {
		t.Errorf("cut at two: %d hits, more %v, counts %v", len(few.Hits), few.More, few.Counts)
	}

	// Nothing found is an empty list, not none at all: the page counts it.
	if none, err := s.Search(ctx, SearchFor{Words: "nothinghasthisword"}, asHuman); err != nil || none.Hits == nil || len(none.Hits) != 0 || none.More || len(none.Counts) != 0 {
		t.Errorf("a search that finds nothing: %+v %v", none, err)
	}
	// What it is asked with.
	var bad *Error
	for _, query := range []string{"", "  ", "a", `""`, "one two three four five six seven eight nine"} {
		if _, err := s.Search(ctx, SearchFor{Words: query}, asHuman); !errors.As(err, &bad) || bad.Status != 400 {
			t.Errorf("%q: %v", query, err)
		}
	}
	if _, err := s.Search(ctx, SearchFor{Words: "worker", Kinds: []string{"secrets"}}, asHuman); !errors.As(err, &bad) || bad.Status != 400 {
		t.Errorf("a kind that there is not: %v", err)
	}
	// It reads every project: no agent has it.
	if _, err := s.Search(ctx, SearchFor{Words: "worker_rlimit_nofile"}, asAgentA); !errors.As(err, &bad) || bad.Status != 403 {
		t.Errorf("an agent searches the board: %v", err)
	}
}

// What else has words: the question and its other parts, activity, findings, projects, rules.
func TestTheSearchReadsEveryPartOfAThing(t *testing.T) {
	b := boardToSearch(t)
	s := b.s
	for query, want := range map[string]string{
		"open more files at once":    "decision:question",
		`"as it is"`:                 "decision:options",
		"test machine only":          "decision:answer",
		"server of the blog":         "todo:title",
		"refunds go through":         "item:summary",
		"backfill customers":         "item:title",
		"billing to the new stripe":  "plan:goal",
		"stripe migration submitted": "event:activity",
		"/opt/blog":                  "project:project",
	} {
		res, err := s.Search(ctx, SearchFor{Words: query}, asHuman)
		if err != nil || !slices.Contains(kindsOf(res.Hits), want) {
			t.Errorf("%q: want %s among %v %v", query, want, kindsOf(res.Hits), err)
		}
	}
	// A question that was sent back and revised: what was asked for, and the version before.
	d, err := s.AskDecision(ctx, b.shop.Handle, gen.DecisionCreate{Question: "Keep the old webhooks?", Context: ptr("Two partners use the zebra endpoint.")}, agentA)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AskRevision(ctx, d.Id, gen.DecisionRevisionAsk{Text: "Which partners are on the quagga plan?"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReviseDecision(ctx, d.Id, gen.DecisionRevise{Context: ptr("Acme and Globex use it."), WhatChanged: "Named the partners"}, agentA); err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string]string{"quagga": "decision:revision", "zebra": "decision:earlier version"} {
		res, err := s.Search(ctx, SearchFor{Words: query}, asHuman)
		if err != nil || !slices.Contains(kindsOf(res.Hits), want) {
			t.Errorf("%q: want %s among %v %v", query, want, kindsOf(res.Hits), err)
		}
	}
	// A security finding: the list is the human's, and so is the search.
	if _, _, err := s.ReportSecurity(ctx, b.shop.Handle, gen.SecurityReport{Title: "The archive tool writes outside its folder", Severity: gen.SecurityHigh, Kind: gen.SecurityPackage,
		Name: "tarfish", Version: "2.1.0", Stack: []gen.StackPart{{Name: "go", Version: "1.26"}}, Details: "A crafted archive with ../ in a name is unpacked outside the folder.\n\n" + itIsNew, Ecosystem: ptr("go")}, asAgentA); err != nil {
		t.Fatal(err)
	}
	// The link opens the finding whatever its state: the list by itself shows only what is open.
	if res, err := s.Search(ctx, SearchFor{Words: "crafted tarfish"}, asHuman); err != nil || !slices.Contains(kindsOf(res.Hits), "finding:details") || res.Hits[0].Url != "/security?open=S1" {
		t.Errorf("a finding: %v %v", kindsOf(res.Hits), err)
	}
}

// What an independent look found before 0.15.0: things that had the words and were not found.
func TestTheSearchFindsWhatHasTheWords(t *testing.T) {
	b := boardToSearch(t)
	s := b.s
	count := func(query string, kinds ...string) int {
		t.Helper()
		res, err := s.Search(ctx, SearchFor{Words: query, Kinds: kinds}, asHuman)
		if err != nil {
			t.Fatalf("%q: %v", query, err)
		}
		return len(res.Hits)
	}
	// Capital letters that are no ASCII: as written, in small letters and in capitals.
	if _, err := s.AskDecision(ctx, b.shop.Handle, gen.DecisionCreate{Question: "Dürfen wir die Übergabe ändern?", Context: ptr("ΑΘΗΝΑ и Москва")}, agentA); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"Übergabe", "übergabe", "ÜBERGABE", "ändern", "αθηνα", "москва"} {
		if n := count(query, "decision"); n != 1 {
			t.Errorf("%q: %d questions", query, n)
		}
	}
	if n := count("übergabe", "event"); n != 1 {
		t.Errorf("the activity line of that question: %d", n)
	}
	// Words that stand in different parts of one thing.
	td := addTodo(t, s, b.blog.Handle, gen.TodoCreate{Title: "Look at the zebra crossing"}, asAgentA)
	answerTodo(t, s, td.Id, gen.TodoPatch{Reply: ptr("Is the quagga involved?")}, asHuman)
	if n := count("zebra quagga", "todo"); n != 1 {
		t.Errorf("a todo with one word in its title and one in its exchange: %d", n)
	}
	if n := count("billing worker_rlimit_nofile", "plan"); n != 1 {
		t.Errorf("a plan with one word in its goal and one in its document: %d", n)
	}
	// Options as they read, not as they are stored.
	if _, err := s.AskDecision(ctx, b.shop.Handle, gen.DecisionCreate{Question: "Who signs the contract?",
		Options: &[]gen.DecisionOption{{Key: "rd", Label: "Yes, R&D agreed"}, {Key: "keep", Label: "No: keep it if size >= 5"}}}, agentA); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"r&d", `"size >= 5"`, ">= size", `"keep it"`} {
		if n := count(query, "decision"); n != 1 {
			t.Errorf("%q in the options of a question: %d", query, n)
		}
	}
	// Words in quotes over a line end, and a project by its place.
	if n := count(`"first: worker_rlimit_nofile"`, "plan"); n != 1 {
		t.Errorf("words in quotes in a document: %d", n)
	}
	if _, err := s.db.Exec(`UPDATE plan_documents SET body = replace(body, 'files first: worker', 'files first:' || char(10) || 'worker')`); err != nil {
		t.Fatal(err)
	}
	if n := count(`"first: worker_rlimit_nofile"`, "plan"); n != 1 {
		t.Errorf("the same over a line end: %d", n)
	}
	if n := count(":/opt/shop", "project"); n != 1 {
		t.Errorf("a project by its place: %d", n)
	}
	// A tab is a space: two words, not one.
	if words, err := SearchWords("zebra\tquagga\u00a0okapi"); err != nil || !slices.Equal(words, []string{"zebra", "quagga", "okapi"}) {
		t.Errorf("words parted by a tab and a space that does not break: %v %v", words, err)
	}
	// Who answered: the human on the board, the human in the chat as its agent wrote it down,
	// or the standing answer.
	for by, want := range map[string]string{"chat": "you answered in the chat, as its agent wrote down: Yes, more files", "standing_answer": "answered by your standing answer: Yes, more files"} {
		if _, err := s.db.Exec(`UPDATE decisions SET answered_by = ? WHERE id = ?`, by, b.asked.Id); err != nil {
			t.Fatal(err)
		}
		res, err := s.Search(ctx, SearchFor{Words: "test machine only", Kinds: []string{"decision"}}, asHuman)
		if err != nil || len(res.Hits) != 1 || !strings.HasPrefix(deref(res.Hits[0].Fact, ""), want) || res.Hits[0].By != nil {
			t.Errorf("answered by %s: %+v %v", by, res.Hits, err)
		}
	}
	// What the human wrote and what is kept in full only beside the question: an earlier request
	// for a revision, what an earlier version said had changed, and why a question was closed.
	d, err := s.AskDecision(ctx, b.blog.Handle, gen.DecisionCreate{Question: "Keep the old webhooks for partners?"}, agentA)
	if err != nil {
		t.Fatal(err)
	}
	for _, round := range []struct{ asked, changed string }{{"Which partners are on the tapir plan?", "Named the two capybara partners"}, {"And until when?", "Added the date"}} {
		if _, err := s.AskRevision(ctx, d.Id, gen.DecisionRevisionAsk{Text: round.asked}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ReviseDecision(ctx, d.Id, gen.DecisionRevise{Context: ptr("Background after: " + round.changed), WhatChanged: round.changed}, agentA); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec(`INSERT INTO messages (id, project_id, kind, decision_id, body, text, status, created_at) SELECT 'msg_closed1', project_id, 'closed', id, ?, 'x', 'queued', ? FROM decisions WHERE id = ?`,
		"Not needed any more — The axolotl index stays, do not touch it", ts(s.now()), d.Id); err != nil {
		t.Fatal(err)
	}
	for query, where := range map[string]string{"tapir plan": "revision", "capybara partners": "earlier version", "axolotl index": "closing note"} {
		res, err := s.Search(ctx, SearchFor{Words: query, Kinds: []string{"decision"}}, asHuman)
		if err != nil || len(res.Hits) != 1 || res.Hits[0].Where != where || deref(res.Hits[0].Code, "") != d.Code {
			t.Errorf("%q: want the question in its %s, got %v %v", query, where, kindsOf(res.Hits), err)
		}
	}
	// A finding that the human closed with a note: the note is from when it was closed, and the
	// project is called what it is called now.
	if _, _, err := s.ReportSecurity(ctx, b.shop.Handle, gen.SecurityReport{Title: "The archive tool writes outside its folder", Severity: gen.SecurityHigh, Kind: gen.SecurityPackage,
		Name: "tarfish", Version: "2.1.0", Stack: []gen.StackPart{{Name: "go", Version: "1.26"}}, Details: "A crafted archive is unpacked outside the folder.\n\n" + itIsNew, Ecosystem: ptr("go")}, asAgentA); err != nil {
		t.Fatal(err)
	}
	closed := s.now().Add(96 * time.Hour).UTC().Truncate(time.Second)
	if _, err := s.db.Exec(`UPDATE security_findings SET state = 'addressed', closed_at = ?, closed_note = 'Told the maintainers about the wombat'`, ts(closed)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE projects SET name = 'Shop of the future' WHERE id = ?`, b.shop.Id); err != nil {
		t.Fatal(err)
	}
	if res, err := s.Search(ctx, SearchFor{Words: "wombat"}, asHuman); err != nil || len(res.Hits) != 1 || res.Hits[0].Where != "note" || res.Hits[0].At == nil || !res.Hits[0].At.Equal(closed) ||
		deref(res.Hits[0].ProjectName, "") != "Shop of the future" || deref(res.Hits[0].By, "") != "human" {
		t.Errorf("the note on a finding: %+v %v", res.Hits, err)
	}
	if res, _ := s.Search(ctx, SearchFor{Words: `"go 1.26"`, Kinds: []string{"finding"}}, asHuman); len(res.Hits) != 1 {
		t.Errorf("a finding by its stack as it reads: %v", kindsOf(res.Hits))
	}
	// What AIPM wrote itself in the human's name is none of their words.
	if _, err := s.db.Exec(`INSERT INTO messages (id, project_id, kind, body, text, status, created_at) SELECT 'msg_sys1', id, 'note', ?, 'x', 'queued', ? FROM projects LIMIT 1`, syncAsked, ts(s.now())); err != nil {
		t.Fatal(err)
	}
	if n := count("house rules repository", "message"); n != 0 {
		t.Errorf("a request that AIPM wrote is found as the human's note: %d", n)
	}
}
