package cli

import (
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/integrations"
)

// askTwice registers the project and asks two questions with the same options.
func askTwice(t *testing.T, f *fixture) {
	t.Helper()
	if code, _, errOut := f.run("", "project", "--name", "Shop"); code != 0 {
		t.Fatalf("project: %d %q", code, errOut)
	}
	for _, q := range []string{"Which limit?", "Which colour?"} {
		if code, _, errOut := f.run("", "ask", q, "--option", "day=Per day", "--option", "total=In total"); code != 0 {
			t.Fatalf("ask: %d %q", code, errOut)
		}
	}
}

func (f *fixture) decisionOf(code string) gen.Decision {
	f.t.Helper()
	list, err := f.svc.ListDecisions(f.t.Context(), "", "")
	if err != nil {
		f.t.Fatal(err)
	}
	for _, d := range list {
		if d.Code == code {
			return d
		}
	}
	f.t.Fatalf("no decision %s", code)
	return gen.Decision{}
}

func TestClosingAQuestionFromTheShell(t *testing.T) {
	f := newFixture(t)
	askTwice(t, f)

	for _, args := range [][]string{{"close"}, {"close", "D1"}, {"close", "D1", "--answer", "x", "--not-needed"}, {"close", "D1", "--answer", " "},
		{"close", "D1", "D2", "--answer", "per day"}, {"close", "--not-needed"}} {
		if code, _, errOut := f.run("", args...); code != 2 || !strings.Contains(errOut, "aipm close <code>") {
			t.Errorf("%v should explain itself: %d %q", args, code, errOut)
		}
	}
	if code, _, errOut := f.run("", "close", "D9", "--not-needed"); code != 1 || !strings.Contains(errOut, "D9") || !strings.Contains(errOut, "Shop") {
		t.Errorf("an unknown code: %d %q", code, errOut)
	}

	// The words of an option are that option, whatever their case.
	code, out, errOut := f.run("", "close", "d1", "--answer", "per DAY")
	if code != 0 || !strings.Contains(out, "D1") || !strings.Contains(out, "Which limit?") || !strings.Contains(out, "Per day") || !strings.Contains(out, "recorded by you") {
		t.Fatalf("close with an answer: %d %q %q", code, out, errOut)
	}
	if d := f.decisionOf("D1"); d.Status != gen.Answered || *d.AnsweredBy != gen.AnsweredInChat || deref(d.AnswerOption) != "day" || d.AnswerText != nil {
		t.Fatalf("D1: %+v", d)
	}
	if code, _, errOut = f.run("", "close", "D1", "--not-needed"); code != 1 || !strings.Contains(errOut, "already answered") {
		t.Errorf("closing twice: %d %q", code, errOut)
	}

	code, out, errOut = f.run("", "close", "D2", "--not-needed")
	if code != 0 || !strings.Contains(out, "D2") || !strings.Contains(out, "taken back") {
		t.Fatalf("close as not needed: %d %q %q", code, out, errOut)
	}
	if d := f.decisionOf("D2"); d.Status != gen.Withdrawn {
		t.Fatalf("D2: %+v", d)
	}

	// An option with words of their own, and words alone.
	if code, _, errOut = f.run("", "ask", "Third?", "--option", "day=Per day"); code != 0 {
		t.Fatal(errOut)
	}
	if code, out, errOut = f.run("", "close", "D3", "--option", "day", "--answer", "but stop at 300"); code != 0 || !strings.Contains(out, "Per day — but stop at 300") {
		t.Fatalf("option and words: %d %q %q", code, out, errOut)
	}
	if code, _, errOut = f.run("", "ask", "Fourth?", "--option", "day=Per day"); code != 0 {
		t.Fatal(errOut)
	}
	if code, out, errOut = f.run("", "close", "D4", "--answer", "neither of them"); code != 0 || !strings.Contains(out, "neither of them") {
		t.Fatalf("words alone: %d %q %q", code, out, errOut)
	}
	if d := f.decisionOf("D4"); d.AnswerOption != nil || deref(d.AnswerText) != "neither of them" {
		t.Fatalf("D4: %+v", d)
	}
}

// One of them was closed on the board a moment ago: the others are closed all the same.
func TestClosingSeveralQuestionsSkipsTheClosedOnes(t *testing.T) {
	f := newFixture(t)
	askTwice(t, f)
	if _, err := f.svc.AnswerDecision(t.Context(), f.decisionOf("D1").Id, gen.DecisionAnswer{Option: ptr("day")}); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := f.run("", "close", "D1", "D2", "--not-needed")
	if code != 0 || !strings.Contains(out, "D1 is already answered") || !strings.Contains(out, "D2 is taken back") {
		t.Fatalf("close both: %d %q %q", code, out, errOut)
	}
	if d := f.decisionOf("D2"); d.Status != gen.Withdrawn {
		t.Fatalf("D2: %+v", d)
	}
	if code, _, errOut = f.run("", "close", "D1", "D2", "--not-needed"); code != 1 || !strings.Contains(errOut, "already") {
		t.Errorf("nothing left to close: %d %q", code, errOut)
	}
}

func TestNotNeededCanBeSwitchedOff(t *testing.T) {
	f := newFixture(t)
	askTwice(t, f)
	if code, _, errOut := f.run("", "close", "D1", "--not-needed=false"); code != 2 || !strings.Contains(errOut, "aipm close <code>") {
		t.Errorf("switched off: %d %q", code, errOut)
	}
	if code, _, errOut := f.run("", "close", "D1", "--not-needed=maybe"); code != 1 || !strings.Contains(errOut, "on or off") {
		t.Errorf("neither: %d %q", code, errOut)
	}
	if d := f.decisionOf("D1"); d.Status != gen.Open {
		t.Fatalf("D1 should still be open: %+v", d)
	}
}

func TestClosingAQuestionWithTheTool(t *testing.T) {
	f := newFixture(t)
	askTwice(t, f)
	cs := connectMCP(t, f, f.dir)
	if text, isErr := call(t, cs, "decision_close", map[string]any{"decision": "D1"}); !isErr || !strings.Contains(text, "not_needed") {
		t.Errorf("without a reason: %v %q", isErr, text)
	}
	if text, isErr := call(t, cs, "decision_close", map[string]any{"decision": "D1", "answer": "In total"}); isErr || !strings.Contains(text, "In total") {
		t.Errorf("with an answer: %v %q", isErr, text)
	}
	if text, isErr := call(t, cs, "decision_close", map[string]any{"decision": "D2", "not_needed": true}); isErr || !strings.Contains(text, "taken back") {
		t.Errorf("not needed: %v %q", isErr, text)
	}
	if d := f.decisionOf("D1"); d.Status != gen.Answered || deref(d.AnswerOption) != "total" {
		t.Errorf("D1: %+v", d)
	}
	// Every text an agent starts with says it.
	for name, text := range map[string]string{"instructions": Instructions, "skill": string(integrations.Skill())} {
		if !strings.Contains(text, "decision_close") || !strings.Contains(text, "in the chat") {
			t.Errorf("the %s should say to close what was answered in the chat", name)
		}
	}
}

// A server from before this says 404 to the new call; that must not read as "no such question".
func TestClosingOnAnOldServerSaysSo(t *testing.T) {
	f := newFixture(t)
	askTwice(t, f)
	target, _ := url.Parse(f.url)
	proxy := httputil.NewSingleHostReverseProxy(target)
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/chat-answer") {
			http.NotFound(w, r)
			return
		}
		r.Host = target.Host
		proxy.ServeHTTP(w, r)
	}))
	defer old.Close()
	f.url = old.URL
	if code, _, errOut := f.run("", "close", "D1", "--answer", "per day"); code != 1 || !strings.Contains(errOut, "update the server") {
		t.Fatalf("old server: %d %q", code, errOut)
	}
}

// An agent revises a question under its code, with the command and with the tool, and is told
// when the human asks for that.
func TestAnAgentRevisesItsQuestion(t *testing.T) {
	f := newFixture(t)
	if code, _, errOut := f.run("", "project", "--name", "Shop"); code != 0 {
		t.Fatal(errOut)
	}
	if code, _, errOut := f.run("", "ask", "Keep v1 webhooks?", "--option", "keep=Keep v1", "--option", "drop=Drop v1", "--recommend", "drop"); code != 0 {
		t.Fatal(errOut)
	}
	id := f.decisionOf("D1").Id
	if _, err := f.svc.AskRevision(t.Context(), id, gen.DecisionRevisionAsk{Text: "How many partners still use v1?"}); err != nil {
		t.Fatal(err)
	}
	_, out, _ := f.run("", "status")
	want(t, "the status", out, "LEFT TO YOU", "Keep v1 webhooks?", "the human asks for a revision", "How many partners still use v1?", "aipm ask --revise D1")
	if strings.Contains(out, "WAITING ON YOU\n  D1") {
		t.Errorf("it is listed as waiting on the human:\n%s", out)
	}

	code, _, errOut := f.run("", "ask", "--revise", "D1", "--context", "Two partners still use it.")
	if code == 0 || !strings.Contains(errOut, "what changed") {
		t.Errorf("a revision without what changed: %d %s", code, errOut)
	}
	code, out, errOut = f.run("", "ask", "--revise", "D1", "--changed", "Two partners still use it; the options say what happens to them.",
		"--context", "Two partners still use v1.", "--option", "keep=Keep v1 for the two", "--option", "drop=Drop v1 in March", "--recommend", "drop")
	if code != 0 {
		t.Fatal(errOut)
	}
	want(t, "the revision", out, "Keep v1 webhooks? (D1) is version 2 now", "It answers what the human asked", "How many partners still use v1?")
	if d := f.decisionOf("D1"); d.Version != 2 || d.Context != "Two partners still use v1." || d.Options[1].Label != "Drop v1 in March" || d.Question != "Keep v1 webhooks?" {
		t.Errorf("the second version: %+v", d)
	}
	if code, _, errOut = f.run("", "ask", "--revise", "D9", "--changed", "x"); code == 0 || !strings.Contains(errOut, "no question D9") {
		t.Errorf("a question that is not there: %d %s", code, errOut)
	}

	// With the tool: the question itself this time, and nothing else.
	cs := connectMCP(t, f, f.dir)
	text, isErr := call(t, cs, "decision_ask", map[string]any{"revise": "D1", "question": "Keep v1 webhooks after March?", "what_changed": "It names the month."})
	if isErr || !strings.Contains(text, "is version 3 now") || strings.Contains(text, "aipm ") {
		t.Errorf("revised with the tool: %v %q", isErr, text)
	}
	if d := f.decisionOf("D1"); d.Version != 3 || d.Question != "Keep v1 webhooks after March?" || d.Options[1].Label != "Drop v1 in March" || len(d.Earlier) != 2 {
		t.Errorf("the third version: %+v", d)
	}
	if text, isErr = call(t, cs, "decision_ask", map[string]any{"context": "no question"}); !isErr || !strings.Contains(text, "question") {
		t.Errorf("neither a question nor a revision: %v %q", isErr, text)
	}
}
