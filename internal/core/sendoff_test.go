package core

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// sendoffProject registers a project at /opt/<dir> with the sample plan, unless plan is false.
func sendoffProject(t *testing.T, s *Service, dir string, plan bool) gen.Project {
	t.Helper()
	p := queueProject(t, s, "/opt/"+dir, strings.ToUpper(dir[:1])+dir[1:])
	if plan {
		if _, err := s.CreatePlan(ctx, p.Handle, samplePlan(), ""); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func finishPlan(t *testing.T, s *Service, handle string) {
	t.Helper()
	for _, item := range []string{"M1/P1", "M1/P2", "M2"} {
		if _, err := s.ReportProgress(ctx, handle, gen.ProgressReport{Item: item, Status: status("done")}, ""); err != nil {
			t.Fatal(err)
		}
	}
}

func getSendoff(t *testing.T, s *Service) gen.Sendoff {
	t.Helper()
	out, err := s.GetSendoff(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func sendoffRow(t *testing.T, so gen.Sendoff, handle string) gen.SendoffProject {
	t.Helper()
	for _, r := range so.Projects {
		if r.Handle == handle {
			return r
		}
	}
	t.Fatalf("project %s has no row: %+v", handle, so.Projects)
	return gen.SendoffProject{}
}

func holding(h gen.SendoffHandover) string { return deref(h.Holding, "") }

func TestTheSendoffSaysWhatWillStopEachAgent(t *testing.T) {
	s, clock := newTestService(t)

	// Problems are made in the order they should not be shown in, so the sort is tested.
	done := sendoffProject(t, s, "done", true)
	finishPlan(t, s, done.Handle)
	agentHook(t, s, "s-done", "SessionStart", "/opt/done")
	empty := sendoffProject(t, s, "empty", false)

	keeps := sendoffProject(t, s, "keeps", true)
	agentHook(t, s, "s-keeps", "UserPromptSubmit", "/opt/keeps")
	lineUp(t, s, keeps.Handle, "Then the exporter")

	idleOld := sendoffProject(t, s, "idleold", true)
	agentHook(t, s, "s-idleold", "SessionStart", "/opt/idleold") // idle, and nothing can wake it
	clock.advance(time.Minute)
	idleNew := sendoffProject(t, s, "idlenew", true)
	agentHook(t, s, "s-idlenew", "SessionStart", "/opt/idlenew")
	parkAt(t, s, "s-idlenew", "/opt/idlenew") // idle, and a message wakes it at once

	stops := sendoffProject(t, s, "stops", true)
	agentHook(t, s, "s-stops", "UserPromptSubmit", "/opt/stops")

	nobody := sendoffProject(t, s, "nobody", true)
	agentHook(t, s, "s-nobody", "SessionStart", "/opt/nobody")
	agentHook(t, s, "s-nobody", "SessionEnd", "/opt/nobody")

	paused := sendoffProject(t, s, "paused", true)
	agentHook(t, s, "s-paused", "UserPromptSubmit", "/opt/paused")
	lineUp(t, s, paused.Handle, "Write the tests")
	if _, err := s.PatchQueue(ctx, paused.Handle, gen.QueuePatch{Paused: ptr(true)}); err != nil {
		t.Fatal(err)
	}

	terminal := sendoffProject(t, s, "terminal", true)
	hook(t, s, "claude", "Notification", "s-terminal", "/opt/terminal",
		map[string]any{"notification_type": "permission_prompt", "message": "Claude needs your permission to use Bash"}, gen.Sync)

	stuck := sendoffProject(t, s, "stuck", true)
	agentHook(t, s, "s-stuck", "UserPromptSubmit", "/opt/stuck")
	question, err := s.AskDecision(ctx, stuck.Handle, gen.DecisionCreate{Question: "Keep the v1 webhooks?",
		Options: &[]gen.DecisionOption{{Key: "keep", Label: "Keep"}, {Key: "drop", Label: "Drop"}}}, "claude:s-stuck")
	if err != nil {
		t.Fatal(err)
	}

	old := sendoffProject(t, s, "old", true)
	if _, err := s.PatchProject(ctx, old.Handle, gen.ProjectPatch{Archived: ptr(true)}); err != nil {
		t.Fatal(err)
	}

	so := getSendoff(t, s)
	want := []struct {
		project gen.Project
		outlook gen.SendoffOutlook
	}{
		{stuck, gen.OutlookStuck}, {terminal, gen.OutlookTerminal}, {paused, gen.OutlookPaused}, {nobody, gen.OutlookNobody},
		{stops, gen.OutlookStops}, {idleOld, gen.OutlookIdle}, {idleNew, gen.OutlookIdle}, {keeps, gen.OutlookKeeps},
		{done, gen.OutlookFinished}, {empty, gen.OutlookFinished},
	}
	if len(so.Projects) != len(want) {
		t.Fatalf("one row per project that is not archived, got %d: %+v", len(so.Projects), so.Projects)
	}
	for i, w := range want {
		if got := so.Projects[i]; got.Handle != w.project.Handle || got.Outlook != w.outlook {
			t.Errorf("row %d = %s %s, want %s %s", i+1, got.Name, got.Outlook, w.project.Name, w.outlook)
		}
	}
	if so.AsOf.IsZero() {
		t.Error("the snapshot says when it was taken")
	}

	row := sendoffRow(t, so, stuck.Handle)
	if row.Decision == nil || row.Decision.Id != question.Id || !strings.Contains(row.Line, "Keep the v1 webhooks?") ||
		!strings.Contains(row.Line, question.Code) || row.Since == nil || !row.Since.Equal(question.CreatedAt) {
		t.Errorf("a stuck row names the question that blocks it, so it can be answered there: %+v", row)
	}
	if row.Next.Delivery != gen.DeliveryHeld || !strings.Contains(holding(row.Next), "blocking question") {
		t.Errorf("an instruction for a stuck agent waits for the answer: %+v", row.Next)
	}

	row = sendoffRow(t, so, terminal.Handle)
	if row.Session == nil || !strings.Contains(row.Line, "permission to use Bash") || row.Since == nil {
		t.Errorf("a terminal row says why the agent waits there: %+v", row)
	}

	row = sendoffRow(t, so, paused.Handle)
	if !strings.Contains(row.Line, "paused") || row.UpNext != 1 || row.Next.Delivery != gen.DeliveryBehind || row.Next.Ahead != 1 ||
		!strings.Contains(holding(row.Next), "Paused") || row.Since == nil {
		t.Errorf("a paused row says so and since when: %+v", row)
	}

	row = sendoffRow(t, so, nobody.Handle)
	if row.Session == nil || !row.Session.Resumable || row.Session.EndedAt == nil || row.Since == nil || !row.Since.Equal(*row.Session.EndedAt) {
		t.Errorf("a nobody row offers the ended session to wake and says when it ended: %+v", row)
	}
	if row.Next.Delivery != gen.DeliveryHeld || !strings.Contains(holding(row.Next), "No agent session is open") {
		t.Errorf("nothing is started behind the human's back: %+v", row.Next)
	}

	row = sendoffRow(t, so, stops.Handle)
	if !strings.Contains(row.Line, "this turn ends") || row.Next.Delivery != gen.DeliveryTurnEnd || row.Plan == nil {
		t.Errorf("a working agent with nothing lined up stops when its turn ends: %+v", row)
	}

	if row = sendoffRow(t, so, idleNew.Handle); row.Next.Delivery != gen.DeliveryNow {
		t.Errorf("an idle agent that can be woken gets an instruction at once: %+v", row.Next)
	}
	if row = sendoffRow(t, so, idleOld.Handle); row.Next.Delivery != gen.DeliveryHeld || !strings.Contains(holding(row.Next), "cannot be woken") {
		t.Errorf("an idle agent nothing can wake holds the instruction and says why: %+v", row.Next)
	}

	row = sendoffRow(t, so, keeps.Handle)
	if row.UpNext != 1 || !strings.Contains(row.Line, "1 lined up") || row.Next.Delivery != gen.DeliveryBehind || row.Next.Ahead != 1 || row.Next.Holding != nil {
		t.Errorf("a working agent with something lined up keeps working: %+v", row)
	}

	if row = sendoffRow(t, so, done.Handle); !strings.Contains(row.Line, "finished") || row.Plan == nil {
		t.Errorf("a finished plan is said to be finished: %+v", row)
	}
	if row = sendoffRow(t, so, empty.Handle); !strings.Contains(row.Line, "No plan") || row.Since != nil {
		t.Errorf("a project without a plan says so: %+v", row)
	}
}

func TestSendingOffLinesUpOneInstructionInEveryTickedProject(t *testing.T) {
	s, _ := newTestService(t)
	idle := sendoffProject(t, s, "idle", true)
	agentHook(t, s, "s-idle", "SessionStart", "/opt/idle")
	waiter := parkAt(t, s, "s-idle", "/opt/idle")
	working := sendoffProject(t, s, "working", true)
	agentHook(t, s, "s-working", "UserPromptSubmit", "/opt/working")
	busy := sendoffProject(t, s, "busy", true)
	agentHook(t, s, "s-busy", "UserPromptSubmit", "/opt/busy")
	lineUp(t, s, busy.Handle, "Finish the importer first")
	nobody := sendoffProject(t, s, "nobody", true)
	untouched := sendoffProject(t, s, "untouched", true)

	res, err := s.SendOff(ctx, gen.SendoffCreate{Body: "  Write the release notes  ",
		Projects: []string{idle.Handle, working.Handle, busy.Handle, nobody.Handle, idle.Handle}, CatchUpFromNow: ptr(true)})
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		handle   string
		delivery gen.SendoffDelivery
		ahead    int
	}{
		{idle.Handle, gen.DeliveryNow, 0}, {working.Handle, gen.DeliveryTurnEnd, 0}, {busy.Handle, gen.DeliveryBehind, 1},
		{nobody.Handle, gen.DeliveryHeld, 0},
	}
	if len(res.Lines) != len(want) {
		t.Fatalf("one line per project, each once, in the order given: %+v", res.Lines)
	}
	for i, w := range want {
		if l := res.Lines[i]; l.Handle != w.handle || l.Handover.Delivery != w.delivery || l.Handover.Ahead != w.ahead || l.Name == "" {
			t.Errorf("line %d = %+v, want %s %s ahead %d", i+1, l, w.handle, w.delivery, w.ahead)
		}
	}
	if !strings.Contains(holding(res.Lines[3].Handover), "No agent session is open") {
		t.Errorf("a held line says why: %+v", res.Lines[3])
	}

	// The idle agent got exactly what the human typed, as an ordinary Up next hand-over.
	if got := woken(t, waiter); got.ExitCode != 2 || !strings.Contains(got.Stderr, "Write the release notes") {
		t.Fatalf("the idle agent was not handed the instruction: %+v", got)
	}
	if msgs, _ := s.ListMessages(ctx, idle.Handle); len(msgs) != 1 || msgs[0].Body != "Write the release notes" {
		t.Fatalf("the idle project's message: %+v", msgs)
	}
	for _, h := range []string{working.Handle, nobody.Handle} {
		if q, _ := s.GetQueue(ctx, h); bodies(q) != "1:Write the release notes" {
			t.Errorf("%s should have the instruction lined up: %q", h, bodies(q))
		}
	}
	if q, _ := s.GetQueue(ctx, busy.Handle); bodies(q) != "1:Finish the importer first 2:Write the release notes" {
		t.Errorf("the instruction goes behind what was lined up before: %q", bodies(q))
	}
	if q, _ := s.GetQueue(ctx, untouched.Handle); len(q.Entries) != 0 {
		t.Errorf("a project that was not ticked gets nothing: %q", bodies(q))
	}
	if blocked, reason := agentHook(t, s, "s-working", "Stop", "/opt/working"); !blocked || !strings.Contains(reason, "Write the release notes") {
		t.Errorf("the working agent gets it when its turn ends: %v %q", blocked, reason)
	}

	// One record of the send-off as a whole, and the catch-up starts from it.
	events, _ := s.ListEvents(ctx, "", 0, 200)
	var sent *gen.Event
	added := 0
	for i := range events {
		switch events[i].Type {
		case "sendoff.sent":
			sent = &events[i]
		case "queue.added":
			added++
		}
	}
	if sent == nil || sent.Actor != "human" || !strings.Contains(sent.Summary, "4 projects") || added != 5 {
		t.Fatalf("events: sendoff %+v, queue.added %d", sent, added)
	}
	c := catchup(t, s)
	if !res.CaughtUp || c.Since == nil || c.SinceSeq < sent.Seq {
		t.Fatalf("the catch-up should start from the send-off: %v %+v (send-off event %d)", res.CaughtUp, c, sent.Seq)
	}
}

func TestSendingOffIsAllOrNothing(t *testing.T) {
	s, _ := newTestService(t)
	a := sendoffProject(t, s, "alpha", true)
	full := sendoffProject(t, s, "full", true)
	agentHook(t, s, "s-full", "UserPromptSubmit", "/opt/full")
	for i := 0; i < MaxQueueEntries; i++ {
		lineUp(t, s, full.Handle, "Step")
	}
	old := sendoffProject(t, s, "old", true)
	if _, err := s.PatchProject(ctx, old.Handle, gen.ProjectPatch{Archived: ptr(true)}); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		in   gen.SendoffCreate
		code int
	}{
		{"empty instruction", gen.SendoffCreate{Body: "  ", Projects: []string{a.Handle}}, 400},
		{"too long", gen.SendoffCreate{Body: strings.Repeat("x", maxQueueBody+1), Projects: []string{a.Handle}}, 400},
		{"no project ticked", gen.SendoffCreate{Body: "Write the tests"}, 400},
		{"unknown project", gen.SendoffCreate{Body: "Write the tests", Projects: []string{a.Handle, "0xfffff"}}, 404},
		{"archived project", gen.SendoffCreate{Body: "Write the tests", Projects: []string{a.Handle, old.Handle}}, 400},
		{"a full list", gen.SendoffCreate{Body: "Write the tests", Projects: []string{a.Handle, full.Handle}}, 400},
	}
	for _, c := range cases {
		_, err := s.SendOff(ctx, c.in)
		var e *Error
		if !errors.As(err, &e) || e.Status != c.code {
			t.Errorf("%s: got %v, want status %d", c.name, err, c.code)
		}
	}
	if q, _ := s.GetQueue(ctx, a.Handle); len(q.Entries) != 0 {
		t.Fatalf("nothing is lined up anywhere when one project cannot take it: %q", bodies(q))
	}
	events, _ := s.ListEvents(ctx, "", 0, 200)
	for _, ev := range events {
		if ev.Type == "sendoff.sent" {
			t.Fatalf("a refused send-off left a record: %+v", ev)
		}
	}
}

func TestYouSaidBeforeShowsOnlyTheHumansOwnInstructions(t *testing.T) {
	s, clock := newTestService(t)
	shop := sendoffProject(t, s, "shop", true)
	blog := sendoffProject(t, s, "blog", true)
	agentHook(t, s, "s-shop", "UserPromptSubmit", "/opt/shop") // working: what is lined up stays lined up
	note := func(handle, body string) {
		t.Helper()
		clock.advance(time.Minute)
		if _, err := s.CreateNote(ctx, handle, gen.NoteCreate{Body: body}); err != nil {
			t.Fatal(err)
		}
	}

	for i := 0; i < 7; i++ {
		note(blog.Handle, "One-off note "+string(rune('A'+i)))
	}
	note(shop.Handle, "Update the docs")
	note(blog.Handle, "Update the docs")
	note(shop.Handle, "Run the full test suite")
	note(blog.Handle, "  run the   full test suite ")
	clock.advance(time.Minute)
	lineUp(t, s, shop.Handle, "Run the full test suite, then commit")
	lineUp(t, s, shop.Handle, "Run the full test suite")
	note(shop.Handle, strings.Repeat("A very long note. ", 40))

	// What an agent wrote and what the human answered to a question are not instructions.
	d, err := s.AskDecision(ctx, shop.Handle, gen.DecisionCreate{Question: "Which database?", AllowText: ptr(true)}, "claude:s-shop")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AnswerDecision(ctx, d.Id, gen.DecisionAnswer{Text: ptr("Use Postgres")}); err != nil {
		t.Fatal(err)
	}

	said := getSendoff(t, s).SaidBefore
	if len(said) != 6 {
		t.Fatalf("up to six earlier instructions: %+v", said)
	}
	first, second := said[0], said[1]
	if first.Body != "Run the full test suite" || first.Times != 3 || first.Projects != 2 {
		t.Errorf("the most used comes first, counted across projects and wordings: %+v", first)
	}
	if second.Body != "Update the docs" || second.Times != 2 || second.Projects != 2 {
		t.Errorf("then the next most used: %+v", second)
	}
	if said[2].Body != "Run the full test suite, then commit" || said[2].Times != 1 {
		t.Errorf("among those used once, the latest comes first: %+v", said[2])
	}
	for _, sb := range said {
		if strings.Contains(sb.Body, "Postgres") || strings.Contains(sb.Body, "very long") || strings.Contains(sb.Body, "One-off note A") {
			t.Errorf("%q should not be offered", sb.Body)
		}
	}
	if !said[0].LastAt.After(said[1].LastAt) {
		t.Errorf("last_at is when it was last used: %v %v", said[0].LastAt, said[1].LastAt)
	}
}

// Asked about one project, the human's earlier instructions said there come first, with how
// often; the rest follow as on the send-off page. Six at most, and never what was not theirs.
func TestYouSaidBeforeInThisProjectComesFirst(t *testing.T) {
	s, clock := newTestService(t)
	shop := sendoffProject(t, s, "shop", true)
	blog := sendoffProject(t, s, "blog", true)
	agentHook(t, s, "s-shop", "UserPromptSubmit", "/opt/shop") // working: what is lined up stays lined up
	note := func(handle, body string) {
		t.Helper()
		clock.advance(time.Minute)
		if _, err := s.CreateNote(ctx, handle, gen.NoteCreate{Body: body}); err != nil {
			t.Fatal(err)
		}
	}
	// The blog's chores are used most, so the shop's would not make a top six of everything.
	for i := 0; i < 3; i++ {
		note(blog.Handle, "Run the linter")
		for c := 0; c < 6; c++ {
			note(blog.Handle, fmt.Sprintf("Blog chore %d", c))
		}
	}
	note(blog.Handle, "Update the docs")
	note(blog.Handle, "Update the docs")
	note(shop.Handle, "Check the checkout page")
	note(shop.Handle, "update the  docs")
	clock.advance(time.Minute)
	lineUp(t, s, shop.Handle, "Check the checkout page")
	note(shop.Handle, strings.Repeat("A very long note. ", 40))
	d, err := s.AskDecision(ctx, shop.Handle, gen.DecisionCreate{Question: "Which database?", AllowText: ptr(true)}, "claude:s-shop")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AnswerDecision(ctx, d.Id, gen.DecisionAnswer{Text: ptr("Use Postgres")}); err != nil {
		t.Fatal(err)
	}

	said, err := s.SaidBefore(ctx, shop.Handle)
	if err != nil {
		t.Fatal(err)
	}
	if len(said) != 6 {
		t.Fatalf("up to six: %+v", said)
	}
	here := func(sb gen.SaidBefore) int { return deref(sb.Here, -1) }
	if said[0].Body != "Check the checkout page" || said[0].Times != 2 || here(said[0]) != 2 {
		t.Errorf("what was said most in this project comes first: %+v", said[0])
	}
	if said[1].Body != "update the  docs" || said[1].Times != 3 || here(said[1]) != 1 || said[1].Projects != 2 {
		t.Errorf("then what was said there less often, counted everywhere: %+v", said[1])
	}
	for _, sb := range said[2:] {
		if here(sb) != 0 || sb.Times != 3 {
			t.Errorf("the rest were said elsewhere, most used first: %+v", sb)
		}
	}
	for _, sb := range said {
		if strings.Contains(sb.Body, "Postgres") || strings.Contains(sb.Body, "very long") {
			t.Errorf("%q should not be offered", sb.Body)
		}
	}
	// By id too; without a project it is the send-off's list, which says nothing of "here".
	if byID, err := s.SaidBefore(ctx, shop.Id); err != nil || len(byID) != 6 || byID[0].Body != said[0].Body {
		t.Errorf("by id: %+v %v", byID, err)
	}
	all, err := s.SaidBefore(ctx, "")
	if err != nil || len(all) != 6 || all[0].Here != nil {
		t.Errorf("without a project: %+v %v", all, err)
	}
	for _, sb := range getSendoff(t, s).SaidBefore {
		if sb.Here != nil || sb.Body == "Check the checkout page" {
			t.Errorf("the send-off's list is as before: %+v", sb)
		}
	}
	if _, err := s.SaidBefore(ctx, "0xfffff"); !isNotFound(err) {
		t.Errorf("a project that is not there: %v", err)
	}
}

// A project worked on less than the others still finds its own earlier instructions, though
// they are older than everything the scan of the latest ones reaches.
func TestYouSaidBeforeInAQuietProjectIsFoundToo(t *testing.T) {
	s, clock := newTestService(t)
	shop := sendoffProject(t, s, "shop", true)
	blog := sendoffProject(t, s, "blog", true)
	old := saidBeforeScan
	saidBeforeScan = 5
	t.Cleanup(func() { saidBeforeScan = old })
	note := func(handle, body string) {
		t.Helper()
		clock.advance(time.Minute)
		if _, err := s.CreateNote(ctx, handle, gen.NoteCreate{Body: body}); err != nil {
			t.Fatal(err)
		}
	}
	note(shop.Handle, "Check the checkout page")
	for i := 0; i < 8; i++ {
		note(blog.Handle, fmt.Sprintf("Blog chore %d", i))
	}
	said, err := s.SaidBefore(ctx, shop.Handle)
	if err != nil {
		t.Fatal(err)
	}
	if len(said) == 0 || said[0].Body != "Check the checkout page" || deref(said[0].Here, 0) != 1 || said[0].Times != 1 {
		t.Fatalf("the shop's own instruction comes first, counted once: %+v", said)
	}
}

// What the human asks for with a button is worded by AIPM. It is not among their own words.
func TestYouSaidBeforeIsWhatYouSaid(t *testing.T) {
	s, _ := newTestService(t)
	saveRules(t, s, "", everyone("Commit after every tested step", ""))
	keep := gen.RulesKeptRepository
	for _, name := range []string{"shop", "blog"} {
		p := sendoffProject(t, s, name, true)
		if _, err := s.PatchProjectRules(ctx, p.Handle, gen.ProjectRulesPatch{Kept: &keep}); err != nil {
			t.Fatal(err)
		}
		if said, err := s.SaidBefore(ctx, p.Handle); err != nil || len(said) != 0 {
			t.Errorf("%+v %v", said, err)
		}
	}
}
