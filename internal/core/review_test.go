package core

import (
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

func inReview(t *testing.T, s *Service) (gen.Project, gen.Item) {
	t.Helper()
	p := mustProject(t, s, "/opt/shop")
	if _, err := s.CreatePlan(ctx, p.Handle, samplePlan(), "claude:s1"); err != nil {
		t.Fatal(err)
	}
	it, err := s.ReportProgress(ctx, p.Handle, gen.ProgressReport{Item: "M2", Status: status("review"), Note: ptr("Please look at the refund page")}, "claude:s1")
	if err != nil {
		t.Fatal(err)
	}
	return p, it
}

func reviewStops(t *testing.T, s *Service) []gen.RoundStop {
	t.Helper()
	r, err := s.GetRounds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	out := []gen.RoundStop{}
	for _, st := range r.Stops {
		if st.Kind == gen.Review {
			out = append(out, st)
		}
	}
	return out
}

func itemNow(t *testing.T, s *Service, project, path string) gen.Item {
	t.Helper()
	d, err := s.GetProject(ctx, project)
	if err != nil {
		t.Fatal(err)
	}
	var find func(items []gen.Item) *gen.Item
	find = func(items []gen.Item) *gen.Item {
		for i := range items {
			if items[i].Path == path {
				return &items[i]
			}
			if it := find(items[i].Children); it != nil {
				return it
			}
		}
		return nil
	}
	for _, pl := range d.Plans {
		if it := find(pl.Items); it != nil {
			return *it
		}
	}
	t.Fatalf("no item %s", path)
	return gen.Item{}
}

func TestTheHumanAcceptsWorkInReview(t *testing.T) {
	s, _ := newTestService(t)
	p, it := inReview(t, s)
	stops := reviewStops(t, s)
	if len(stops) != 1 || deref(stops[0].ItemId, "") != it.Id {
		t.Fatalf("a stop names the item to accept: %+v", stops)
	}
	got, err := s.ReviewItem(ctx, it.Id, true, "Nice and clear")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != gen.ItemStatusDone || deref(got.Note, "") != "Please look at the refund page" {
		t.Fatalf("accepted: %+v", got)
	}
	if n := len(reviewStops(t, s)); n != 0 {
		t.Fatalf("%d stops left", n)
	}
	in, err := s.GetInbox(ctx, p.Handle, "claude:s1", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(in.Messages) != 1 || in.Messages[0].Kind != gen.MessageKindReviewed || deref(in.Messages[0].ItemPath, "") != "M2" {
		t.Fatalf("the agent hears of it: %+v", in.Messages)
	}
	for _, want := range []string{`accepted "Refund flow" (M2)`, "Nice and clear", "shop (" + p.Handle + ")"} {
		if !strings.Contains(in.Text, want) {
			t.Fatalf("%q is missing in:\n%s", want, in.Text)
		}
	}
	// It is the human's doing, so it is no news to them.
	if _, err := s.MarkCaughtUp(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReviewItem(ctx, it.Id, true, ""); err == nil || !strings.Contains(err.Error(), "not in review") {
		t.Fatalf("what is not in review cannot be accepted: %v", err)
	}
}

func TestTheHumanSendsWorkBackWithANote(t *testing.T) {
	s, clock := newTestService(t)
	p, it := inReview(t, s)
	if _, err := s.ReviewItem(ctx, it.Id, false, "  "); err == nil || !strings.Contains(err.Error(), "what is missing") {
		t.Fatalf("sending back needs a word why: %v", err)
	}
	clock.advance(1000)
	got, err := s.ReviewItem(ctx, it.Id, false, "The total is wrong\nwith two currencies")
	if err != nil {
		t.Fatal(err)
	}
	// Nobody works on it yet: it is to be done again, and says why.
	if got.Status != gen.ItemStatusTodo || deref(got.SentBack, "") != "The total is wrong\nwith two currencies" {
		t.Fatalf("sent back: %+v", got)
	}
	if again := itemNow(t, s, p.Handle, "M2"); deref(again.SentBack, "") == "" {
		t.Fatalf("the page says it too: %+v", again)
	}
	if n := len(reviewStops(t, s)); n != 0 {
		t.Fatalf("%d stops left", n)
	}
	in, err := s.GetInbox(ctx, p.Handle, "claude:s1", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`sent "Refund flow" (M2) back`, "The total is wrong\nwith two currencies", "in_progress", "review"} {
		if !strings.Contains(in.Text, want) {
			t.Fatalf("%q is missing in:\n%s", want, in.Text)
		}
	}
	// Taking it up again acknowledges the message and takes the words off the item.
	report(t, s, p.Handle, "M2", "in_progress")
	if it := itemNow(t, s, p.Handle, "M2"); it.SentBack != nil {
		t.Fatalf("the agent took it up again: %+v", it)
	}
	msgs, err := s.ListMessages(ctx, p.Handle)
	if err != nil || len(msgs) != 1 || msgs[0].Status != gen.Acked {
		t.Fatalf("messages: %+v %v", msgs, err)
	}
	// Put back by the agent itself later, it says nothing of the earlier round.
	report(t, s, p.Handle, "M2", "todo")
	if it := itemNow(t, s, p.Handle, "M2"); it.SentBack != nil {
		t.Fatalf("that was another time: %+v", it)
	}
}

func TestAcceptingTheLastPhaseFinishesTheModuleAndThePlan(t *testing.T) {
	s, _ := newTestService(t)
	p, it := inReview(t, s)
	report(t, s, p.Handle, "M1/P1", "done")
	report(t, s, p.Handle, "M1/P2", "review")
	if _, err := s.ReviewItem(ctx, it.Id, true, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReviewItem(ctx, itemNow(t, s, p.Handle, "M1/P2").Id, true, ""); err != nil {
		t.Fatal(err)
	}
	if m := itemNow(t, s, p.Handle, "M1"); m.Status != gen.ItemStatusDone {
		t.Fatalf("module: %s", m.Status)
	}
	d, _ := s.GetProject(ctx, p.Handle)
	if d.Plans[0].Status != gen.Done {
		t.Fatalf("plan: %s", d.Plans[0].Status)
	}
	if _, err := s.ReviewItem(ctx, "itm_nothing", true, ""); !isNotFound(err) {
		t.Fatalf("no such item: %v", err)
	}
}

// The page tells work that came back to review from work it has just answered by this time.
func TestAStopForReviewSaysSinceWhen(t *testing.T) {
	s, clock := newTestService(t)
	p, it := inReview(t, s)
	first := reviewStops(t, s)[0].Since
	if first == nil || !first.Equal(itemNow(t, s, p.Handle, "M2").StatusSince) {
		t.Fatalf("since %v", first)
	}
	if _, err := s.ReviewItem(ctx, it.Id, false, "The total is wrong"); err != nil {
		t.Fatal(err)
	}
	clock.advance(10 * time.Minute)
	report(t, s, p.Handle, "M2", "review")
	if again := reviewStops(t, s)[0].Since; again == nil || !again.After(*first) {
		t.Fatalf("it is a new review: %v, before %v", again, first)
	}
}
