package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

func (f *fixture) runWith(extra map[string]string, args ...string) (int, string, string) {
	f.t.Helper()
	var out, errb bytes.Buffer
	env := map[string]string{"AIPM_URL": f.url, "CLAUDE_CODE_SESSION_ID": "abc", "USER": "tester", "HOME": f.home}
	for k, v := range extra {
		env[k] = v
	}
	code := Run(Env{Args: args, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errb, Cwd: f.dir,
		Getenv: func(k string) string { return env[k] }, Version: "test", LookPath: nowhere})
	return code, out.String(), errb.String()
}

func seedShop(t *testing.T, f *fixture) string {
	t.Helper()
	f.run("", "project", "--name", "Shop")
	plan := `{"title":"Stripe migration","goal":"Move billing","items":[
		{"ref":"M1","title":"Schema changes","status":"done"},
		{"ref":"M2","title":"Refund flow","children":[{"ref":"P1","title":"Refund endpoint","status":"in_progress"}]},
		{"ref":"M3","title":"Cutover"}]}`
	if code, _, errOut := f.run(plan, "plan", "-f", "-"); code != 0 {
		t.Fatalf("plan: %s", errOut)
	}
	f.run("", "ask", "Keep v1 webhooks?", "--item", "M3", "--option", "keep=Keep", "--option", "drop=Drop")
	projects, _ := f.svc.ListProjects(context.Background(), false)
	return projects[0].Handle
}

// A module nobody has begun is "not started": "todo" is the word for an entry on the todo
// list. What is shown can be said back, with a space, a hyphen or the stored word.
func TestAnItemNobodyBeganIsNotStarted(t *testing.T) {
	f := newFixture(t)
	seedShop(t, f)
	for _, word := range []string{"todo", "not started", "not-started", "Not_Started"} {
		if code, out, errOut := f.run("", "item", "M2/P1", "in_progress"); code != 0 || !strings.Contains(out, "is now working") {
			t.Fatalf("starting it: %d %q %q", code, out, errOut)
		}
		code, out, errOut := f.run("", "item", "M2/P1", word)
		if code != 0 || !strings.Contains(out, "Refund endpoint (P1) is now not started.") {
			t.Errorf("aipm item M2/P1 %q: %d %q %q", word, code, out, errOut)
		}
		if _, out, _ = f.run("", "status"); !strings.Contains(out, "[not started] Refund endpoint (M2/P1)") || strings.Contains(out, "[todo]") {
			t.Errorf("status after %q:\n%s", word, out)
		}
	}
	if code, out, _ := f.run("", "resolve", "M2/P1"); code != 0 || !strings.Contains(out, "not started") {
		t.Errorf("resolve: %d %q", code, out)
	}
	// Machines still get the stored word.
	if _, out, _ := f.run("", "status", "--json"); !strings.Contains(out, `"todo"`) || strings.Contains(out, "not started") {
		t.Errorf("--json must keep the status as the API has it:\n%s", out)
	}
}

// A status that is there but empty is a mistake (an unset variable), not "leave it as it is".
func TestAnEmptyStatusIsRefused(t *testing.T) {
	f := newFixture(t)
	seedShop(t, f)
	code, out, errOut := f.run("", "item", "M2/P1", "", "-m", "note only")
	if code != 2 || !strings.Contains(errOut, "status is empty") {
		t.Fatalf("an empty status: %d %q %q", code, out, errOut)
	}
	if _, out, _ = f.run("", "status"); strings.Contains(out, "note only") {
		t.Fatalf("the note of a refused report was kept:\n%s", out)
	}
}

// A plan file takes the same words as aipm item.
func TestAPlanFileTakesTheWordsOfTheStatus(t *testing.T) {
	f := newFixture(t)
	f.run("", "project", "--name", "Shop")
	plan := `{"title":"Stripe migration","items":[
		{"ref":"M1","title":"Schema changes","status":"not started"},
		{"ref":"M2","title":"Refund flow","children":[{"ref":"P1","title":"Refund endpoint","status":"working"},{"ref":"P2","title":"Refund page","status":"Not Started"}]}]}`
	if code, _, errOut := f.run(plan, "plan", "-f", "-"); code != 0 {
		t.Fatalf("plan: %s", errOut)
	}
	_, out, _ := f.run("", "status")
	for _, want := range []string{"[not started] Schema changes (M1)", "[working] Refund endpoint (M2/P1)", "[not started] Refund page (M2/P2)"} {
		if !strings.Contains(out, want) {
			t.Errorf("status should show %q:\n%s", want, out)
		}
	}
}

// The agent goes on while a question that does not block is open, so it holds nothing up.
func TestStatusSaysWhichQuestionBlocks(t *testing.T) {
	f := newFixture(t)
	seedShop(t, f) // asks "Keep v1 webhooks?" about M3, and waits
	if code, _, errOut := f.run("", "ask", "Which colour?", "--item", "M2", "--option", "r=Red", "--option", "b=Blue", "--non-blocking"); code != 0 {
		t.Fatal(errOut)
	}
	_, out, _ := f.run("", "status")
	for _, want := range []string{"Keep v1 webhooks?  blocks Cutover (M3)  · asked", "Which colour?  about Refund flow (M2)  · not blocking  · asked"} {
		if !strings.Contains(out, want) {
			t.Errorf("status should say %q:\n%s", want, out)
		}
	}
}

func TestStatusIsSectionedAndColouredOnlyForHumans(t *testing.T) {
	f := newFixture(t)
	handle := seedShop(t, f)

	// Captured output (an agent, a pipe) is plain text, but still in separate parts.
	code, plain, _ := f.run("", "status")
	if code != 0 || strings.Contains(plain, "\x1b[") {
		t.Fatalf("captured output must not contain colour codes: %d %q", code, plain)
	}
	for _, section := range []string{"PROJECT", "PLAN", "MODULES", "WAITING ON YOU", "SESSIONS"} {
		if !strings.Contains(plain, "\n"+section) && !strings.HasPrefix(plain, section) {
			t.Errorf("status should have a %s section:\n%s", section, plain)
		}
	}
	for _, want := range []string{"Shop (" + handle + ")", "Stripe migration (PL1)", "1 of 3 modules done", "[done] Schema changes (M1)",
		"[working] Refund endpoint (M2/P1)", "[waiting on you] Cutover (M3)", "D1", "Keep v1 webhooks?"} {
		if !strings.Contains(plain, want) {
			t.Errorf("status should show %q:\n%s", want, plain)
		}
	}
	if strings.Index(plain, "PROJECT") > strings.Index(plain, "PLAN") || strings.Index(plain, "MODULES") > strings.Index(plain, "WAITING ON YOU") {
		t.Errorf("sections are out of order:\n%s", plain)
	}

	// A human at a terminal gets colour.
	_, coloured, _ := f.runWith(map[string]string{"AIPM_COLOR": "always"}, "status")
	if !strings.Contains(coloured, "\x1b[") || !strings.Contains(stripANSI(coloured), "[working] Refund endpoint (M2/P1)") {
		t.Fatalf("AIPM_COLOR=always should colour the same content:\n%q", coloured)
	}
	if stripANSI(coloured) != plain {
		t.Errorf("coloured and plain output should differ only in colour codes:\n%q\n%q", stripANSI(coloured), plain)
	}
	// NO_COLOR wins over a forced terminal.
	if _, out, _ := f.runWith(map[string]string{"CLICOLOR_FORCE": "1", "NO_COLOR": "1"}, "status"); strings.Contains(out, "\x1b[") {
		t.Fatalf("NO_COLOR must switch colour off: %q", out)
	}
}

func TestStatusJSONIsMachineReadable(t *testing.T) {
	f := newFixture(t)
	handle := seedShop(t, f)
	code, out, _ := f.runWith(map[string]string{"AIPM_COLOR": "always"}, "status", "--json")
	var detail gen.ProjectDetail
	if code != 0 || json.Unmarshal([]byte(out), &detail) != nil || detail.Project.Handle != handle || len(detail.Plans) != 1 {
		t.Fatalf("status --json should print the project as JSON without colour: %d %q", code, out)
	}
}

func TestEventLineForTheServerConsole(t *testing.T) {
	ev := gen.Event{Seq: 7, Ts: time.Date(2026, 11, 19, 13, 44, 29, 0, time.Local), Type: "item.status", Actor: "claude:abc",
		ProjectHandle: ptr("0x4d5"), Summary: "Cart model (P1) is now working"}
	plain := formatEvent(ev, style{})
	if plain != "13:44:29  0x4d5   item.status         Cart model (P1) is now working" {
		t.Fatalf("event line = %q", plain)
	}
	coloured := formatEvent(ev, style{on: true})
	if !strings.Contains(coloured, "\x1b[") || stripANSI(coloured) != plain {
		t.Fatalf("coloured event line should carry the same text: %q", coloured)
	}
	if got := formatEvent(gen.Event{Ts: ev.Ts, Type: "session.started", Summary: "claude session started"}, style{}); !strings.Contains(got, "  -      ") {
		t.Fatalf("an event without a project keeps the columns aligned: %q", got)
	}
}

func TestProgressBar(t *testing.T) {
	s := style{}
	if got := s.bar(1, 4, 8); got != "██░░░░░░" {
		t.Fatalf("bar = %q", got)
	}
	if got := s.bar(0, 0, 8); got != "░░░░░░░░" {
		t.Fatalf("empty bar = %q", got)
	}
	if got := s.bar(5, 4, 4); got != "████" {
		t.Fatalf("overfull bar = %q", got)
	}
}
