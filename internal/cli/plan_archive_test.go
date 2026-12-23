package cli

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

// movingClock is a server clock a test can move forward.
type movingClock struct {
	mu  sync.Mutex
	off time.Duration
}

func (c *movingClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Now().UTC().Add(c.off)
}

func (c *movingClock) advance(d time.Duration) {
	c.mu.Lock()
	c.off += d
	c.mu.Unlock()
}

// handle is the project of the fixture's directory.
func (f *fixture) handle() string {
	f.t.Helper()
	projects, err := f.svc.ListProjects(context.Background(), false)
	if err != nil || len(projects) == 0 {
		f.t.Fatalf("no project: %v", err)
	}
	return projects[0].Handle
}

// finishShop finishes the plan seedShop made.
func finishShop(t *testing.T, f *fixture) {
	t.Helper()
	for _, item := range []string{"M2", "M3"} {
		if code, _, errOut := f.run("", "item", item, "done"); code != 0 {
			t.Fatalf("%s done: %s", item, errOut)
		}
	}
}

// Agents archive, keep and restore a finished plan from the command line; status names an
// archived plan instead of listing it.
func TestAgentsArchiveKeepAndRestorePlans(t *testing.T) {
	f := newFixture(t)
	seedShop(t, f)
	if code, _, errOut := f.run("", "plan", "archive", "PL1"); code == 0 || !strings.Contains(errOut, "only a done or abandoned plan") {
		t.Fatalf("archiving an open plan: %d %q", code, errOut)
	}
	if code, _, errOut := f.run("", "plan", "archive"); code != 2 || !strings.Contains(errOut, "aipm plan archive|keep|restore PL1") {
		t.Fatalf("without a plan code: %d %q", code, errOut)
	}
	if code, _, errOut := f.run("", "plan", "archive", "PL9"); code == 0 || !strings.Contains(errOut, "PL9") {
		t.Fatalf("an unknown plan: %d %q", code, errOut)
	}
	finishShop(t, f)

	code, out, errOut := f.run("", "plan", "keep", "PL1")
	if code != 0 || !strings.Contains(out, `Stripe migration (PL1) is kept`) || !strings.Contains(out, "14 days") {
		t.Fatalf("keep: %d %q %q", code, out, errOut)
	}
	if code, out, errOut = f.run("", "plan", "archive", "PL1"); code != 0 || !strings.Contains(out, "Stripe migration (PL1) is archived") {
		t.Fatalf("archive: %d %q %q", code, out, errOut)
	}
	if code, out, errOut = f.run("", "plan", "archive", "PL1"); code != 0 || !strings.Contains(out, "Stripe migration (PL1) was archived already") {
		t.Fatalf("archived twice: %d %q %q", code, out, errOut)
	}
	_, out, _ = f.run("", "status")
	if strings.Contains(out, "Schema changes") || !strings.Contains(out, "ARCHIVED PLANS") || !strings.Contains(out, "Stripe migration (PL1)") {
		t.Fatalf("status with an archived plan:\n%s", out)
	}
	if code, out, errOut = f.run("", "plan", "restore", "PL1"); code != 0 || !strings.Contains(out, "Stripe migration (PL1) is restored") {
		t.Fatalf("restore: %d %q %q", code, out, errOut)
	}
	if code, out, errOut = f.run("", "plan", "restore", "PL1"); code != 0 || !strings.Contains(out, "Stripe migration (PL1) is not archived") {
		t.Fatalf("restored twice: %d %q %q", code, out, errOut)
	}
	if _, out, _ = f.run("", "status"); !strings.Contains(out, "Schema changes") || strings.Contains(out, "ARCHIVED PLANS") {
		t.Fatalf("status after the restore:\n%s", out)
	}
	if code, out, _ = f.run("", "plan", "archive", "PL1", "--json"); code != 0 || !strings.Contains(out, `"archived_at"`) {
		t.Fatalf("--json: %d %q", code, out)
	}
}

// 14 days after a plan was finished, status asks the agent to decide, in the words of the
// command line or of the tools.
func TestStatusAsksAboutAPlanFinishedTwoWeeksAgo(t *testing.T) {
	clock := &movingClock{}
	f := newFixtureWith(t, clock.now)
	seedShop(t, f)
	finishShop(t, f)
	ask := "Stripe migration (PL1) was finished"
	if _, out, _ := f.run("", "status"); strings.Contains(out, ask) {
		t.Fatalf("asked too soon:\n%s", out)
	}
	plans, err := f.svc.ListPlans(context.Background(), f.handle())
	if err != nil || len(plans) != 1 || plans[0].FinishedAt == nil {
		t.Fatalf("the finished plan: %+v %v", plans, err)
	}
	// The command names the date: the agent's clock may not be the server's.
	ask += " on " + plans[0].FinishedAt.Format("2006-01-02")
	clock.advance(15 * 24 * time.Hour)
	_, out, _ := f.run("", "status")
	for _, want := range []string{ask, "still relevant", "aipm plan archive PL1", "aipm plan keep PL1"} {
		if !strings.Contains(out, want) {
			t.Errorf("status lacks %q:\n%s", want, out)
		}
	}
	cs := connectMCP(t, f, f.dir)
	text, isErr := call(t, cs, "status", nil)
	if isErr || !strings.Contains(text, ask) || !strings.Contains(text, "plan_archive") || strings.Contains(text, "aipm plan archive") {
		t.Fatalf("status as a tool: %v\n%s", isErr, text)
	}
	if text, isErr = call(t, cs, "plan_archive", map[string]any{"plan": "PL1", "action": "keep"}); isErr || !strings.Contains(text, "is kept") {
		t.Fatalf("plan_archive keep: %v %s", isErr, text)
	}
	if text, _ = call(t, cs, "status", nil); strings.Contains(text, ask) {
		t.Fatalf("asked again right after it was kept:\n%s", text)
	}
	if text, isErr = call(t, cs, "plan_archive", map[string]any{"plan": "PL1", "action": "archive"}); isErr || !strings.Contains(text, "is archived") {
		t.Fatalf("plan_archive archive: %v %s", isErr, text)
	}
	if text, isErr = call(t, cs, "plan_archive", map[string]any{"plan": "PL1", "action": "forget"}); !isErr || !strings.Contains(text, "archive, keep or restore") {
		t.Fatalf("an unknown action: %v %s", isErr, text)
	}
	if text, isErr = call(t, cs, "plan_archive", map[string]any{"plan": "PL1", "action": "restore"}); isErr || !strings.Contains(text, "is restored") {
		t.Fatalf("plan_archive restore: %v %s", isErr, text)
	}
}
