package core

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// itHelpsOthers is what a feedback says of what it gives beyond the project of its agent.
const itHelpsOthers = "Every agent that installs a plugin with this tool meets it, so each one loses the same ten minutes."

// someFeedback is a feedback that fits: a bug in a tool that the project uses.
func someFeedback() gen.FeedbackReport {
	return gen.FeedbackReport{
		Title:   "The install command says done although nothing was written",
		Kind:    gen.FeedbackBug,
		About:   gen.FeedbackAboutTool,
		Name:    "plugkit",
		Impact:  gen.FeedbackSlowing,
		Benefit: itHelpsOthers,
		Body:    "## What happened\n\n`plugkit install` printed **done** and left the folder empty.\n\n## Expected\n\nAn error, or the files.\n\n```\n$ plugkit install demo\ndone\n```\n",
	}
}

func give(t *testing.T, s *Service, project string, in gen.FeedbackReport, who Caller) gen.Feedback {
	t.Helper()
	got, err := s.GiveFeedback(ctx, project, in, who)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func allFeedback(t *testing.T, s *Service) []gen.Feedback {
	t.Helper()
	list, err := s.ListFeedback(ctx, asHuman)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func feedbackOf(t *testing.T, s *Service, project string, who Caller) []gen.Feedback {
	t.Helper()
	list, err := s.ListProjectFeedback(ctx, project, who)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func oneFeedback(t *testing.T, s *Service, code string) gen.Feedback {
	t.Helper()
	got, err := s.GetFeedback(ctx, code, asHuman)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func feedbackWaits(f gen.Feedback) string {
	if f.WaitsOn == nil {
		return ""
	}
	return string(*f.WaitsOn)
}

// An agent hands in what it would improve in something the project uses, and the human has it in
// one list for the whole board.
func TestAnAgentHandsInFeedback(t *testing.T) {
	s, clock := newTestService(t)
	shop, blog := mustProject(t, s, "/opt/shop"), mustProject(t, s, "/opt/blog")

	in := someFeedback()
	in.Version, in.Component, in.Where, in.Frequency, in.Workaround = ptr("3.2.0"), ptr("install"), ptr("https://tools.example.com/plugkit"), ptr(gen.FeedbackAlways), ptr("Copied the files by hand.")
	in.Links = &[]string{"https://tools.example.com/plugkit/docs/install"}
	in.Stack = &[]gen.StackPart{{Name: "node", Version: "22.3.0"}}
	in.Labels = &[]string{"Install", " cli "}
	first := give(t, s, shop.Handle, in, asAgentA)
	if first.Code != "F1" || first.State != gen.FeedbackOpen || first.ReportedBy != agentA || first.ProjectHandle != shop.Handle {
		t.Fatalf("the first feedback: %+v", first)
	}
	clock.advance(time.Hour)
	other := someFeedback()
	other.Title, other.Kind, other.About, other.Name = "Say in the skill how to run its checks", gen.FeedbackImprovement, gen.FeedbackAboutSkill, "page-review"
	if second := give(t, s, blog.Handle, other, asAgentB); second.Code != "F2" {
		t.Fatalf("codes are numbered for the whole board: got %s for the second feedback", second.Code)
	}

	list := allFeedback(t, s)
	if len(list) != 2 || list[0].Code != "F2" || list[1].Code != "F1" {
		t.Fatalf("the human's list has the newest first: %+v", list)
	}
	got := list[1]
	if got.Title != in.Title || got.Kind != gen.FeedbackBug || got.About != gen.FeedbackAboutTool || got.Name != "plugkit" || got.Impact != gen.FeedbackSlowing ||
		got.Benefit != itHelpsOthers || !strings.Contains(got.Body, "## Expected") || !strings.Contains(got.Body, "```\n$ plugkit install demo") {
		t.Fatalf("the feedback as handed in, with its markdown as written: %+v", got)
	}
	if deref(got.Version, "") != "3.2.0" || deref(got.Component, "") != "install" || deref(got.Where, "") != "https://tools.example.com/plugkit" ||
		deref(got.Frequency, "") != gen.FeedbackAlways || deref(got.Workaround, "") != "Copied the files by hand." ||
		len(got.Links) != 1 || len(got.Stack) != 1 || got.Stack[0] != (gen.StackPart{Name: "node", Version: "22.3.0"}) {
		t.Fatalf("what is optional is kept: %+v", got)
	}
	if strings.Join(got.Labels, ",") != "install,cli" {
		t.Fatalf("labels are kept in small letters, without spaces around them: %q", got.Labels)
	}
	if feedbackWaits(got) != "human" || got.SeenAt != nil || got.ProjectId == nil || got.ProjectName != shop.Name {
		t.Fatalf("a new feedback is new to the human: %+v", got)
	}
	plain := list[0]
	if plain.Version != nil || plain.Component != nil || plain.Where != nil || plain.Frequency != nil || plain.Workaround != nil || plain.Links == nil || plain.Stack == nil || plain.Labels == nil || plain.Words == nil {
		t.Fatalf("what was not given is not there, and lists are lists: %+v", plain)
	}
}

// A feedback says what the human needs to pass it on: what it is about, what it cost, what it gives.
func TestFeedbackIsHeldToItsFormat(t *testing.T) {
	s, _ := newTestService(t)
	shop := mustProject(t, s, "/opt/shop")
	for _, c := range []struct {
		name   string
		change func(*gen.FeedbackReport)
		want   []string
	}{
		{"as it is", func(r *gen.FeedbackReport) {}, nil},
		{"no title", func(r *gen.FeedbackReport) { r.Title = "  " }, []string{"it has no title"}},
		{"a title of 141 characters", func(r *gen.FeedbackReport) { r.Title = prose(141) }, []string{"the title has 141 characters (at most 140)"}},
		{"no kind", func(r *gen.FeedbackReport) { r.Kind = "" }, []string{"it does not say what it is: bug, improvement, request or other"}},
		{"a kind nobody knows", func(r *gen.FeedbackReport) { r.Kind = "rant" }, []string{`"rant" is no kind of feedback: bug, improvement, request or other`}},
		{"a kind in capitals", func(r *gen.FeedbackReport) { r.Kind = " Bug " }, nil},
		{"nothing it is about", func(r *gen.FeedbackReport) { r.About = "" }, []string{"it does not say what kind of thing it is about: skill, tool, package, service, server, product, docs or other"}},
		{"a thing nobody knows", func(r *gen.FeedbackReport) { r.About = "vibes" }, []string{`"vibes" is no kind of thing: skill, tool, package, service, server, product, docs or other`}},
		{"no name", func(r *gen.FeedbackReport) { r.Name = "" }, []string{"it does not name what it is about"}},
		{"a name of 101 characters", func(r *gen.FeedbackReport) { r.Name = strings.Repeat("n", 101) }, []string{"the name has 101 characters (at most 100)"}},
		{"no impact", func(r *gen.FeedbackReport) { r.Impact = "" }, []string{"it does not say what it cost the work: blocking, slowing or minor"}},
		{"an impact nobody knows", func(r *gen.FeedbackReport) { r.Impact = "huge" }, []string{`"huge" is no impact: blocking, slowing or minor`}},
		{"nothing it gives", func(r *gen.FeedbackReport) { r.Benefit = "" }, []string{"it does not say what it gives later work and other agents"}},
		{"too little of what it gives", func(r *gen.FeedbackReport) { r.Benefit = "It helps." }, []string{"what it gives has 9 characters (at least 40)"}},
		{"too much of what it gives", func(r *gen.FeedbackReport) { r.Benefit = prose(501) }, []string{"what it gives has 501 characters (at most 500)"}},
		{"no body", func(r *gen.FeedbackReport) { r.Body = " \n " }, []string{"it has no body"}},
		{"a body of 20,001 characters", func(r *gen.FeedbackReport) { r.Body = strings.Repeat(prose(99)+"\n", 200) + "x" }, []string{"the body has 20,001 characters (at most 20,000)"}},
		{"a long paragraph in the body", func(r *gen.FeedbackReport) { r.Body = prose(3000) }, nil},
		{"a long version", func(r *gen.FeedbackReport) { r.Version = ptr(strings.Repeat("9", 81)) }, []string{"the version has 81 characters (at most 80)"}},
		{"a long part", func(r *gen.FeedbackReport) { r.Component = ptr(strings.Repeat("c", 101)) }, []string{"the part of it has 101 characters (at most 100)"}},
		{"a long place", func(r *gen.FeedbackReport) { r.Where = ptr(strings.Repeat("w", 301)) }, []string{"where it is has 301 characters (at most 300)"}},
		{"a place with a login", func(r *gen.FeedbackReport) { r.Where = ptr("https://deploy:hunter2@git.example.com/tools") }, []string{"where it is has a login in it"}},
		{"a place with a login among words", func(r *gen.FeedbackReport) {
			r.Where = ptr("the repository at https://deploy:hunter2@git.example.com/tools, branch main")
		}, []string{"where it is has a login in it"}},
		{"a place with a login that no address can hold", func(r *gen.FeedbackReport) { r.Where = ptr("https://deploy:hunter2%zz@git.example.com/tools") }, []string{"where it is has a login in it"}},
		{"a frequency nobody knows", func(r *gen.FeedbackReport) { r.Frequency = ptr(gen.FeedbackFrequency("weekly")) }, []string{`"weekly" is not how often: always, sometimes or once`}},
		{"a long way around", func(r *gen.FeedbackReport) { r.Workaround = ptr(prose(1001)) }, []string{"what you did instead has 1,001 characters (at most 1,000)"}},
		{"a link that is no address", func(r *gen.FeedbackReport) { r.Links = &[]string{"see the wiki"} }, []string{"a link is the address of a page that belongs to it"}},
		{"a link with a login", func(r *gen.FeedbackReport) { r.Links = &[]string{"https://me:secret@example.com/x"} }, []string{"a link has a login in it (https://…@example.com)"}},
		{"nine links", func(r *gen.FeedbackReport) {
			var many []string
			for i := 0; i < 9; i++ {
				many = append(many, "https://example.com/"+strings.Repeat("a", i+1))
			}
			r.Links = &many
		}, []string{"there are 9 links (at most 8)"}},
		{"a part of the stack without its version", func(r *gen.FeedbackReport) { r.Stack = &[]gen.StackPart{{Name: "node"}} }, []string{"node of the stack has no version"}},
		{"thirteen parts", func(r *gen.FeedbackReport) {
			var many []gen.StackPart
			for i := 0; i < 13; i++ {
				many = append(many, gen.StackPart{Name: "lib", Version: "1"})
			}
			r.Stack = &many
		}, []string{"the stack has 13 parts (at most 12)"}},
		{"nine labels", func(r *gen.FeedbackReport) { r.Labels = &[]string{"a", "b", "c", "d", "e", "f", "g", "h", "i"} }, []string{"there are 9 labels (at most 8)"}},
		{"a long label", func(r *gen.FeedbackReport) { r.Labels = &[]string{strings.Repeat("l", 31)} }, []string{"a label has at most 30 characters, not 31"}},
		{"a label of signs", func(r *gen.FeedbackReport) { r.Labels = &[]string{"<b>"} }, []string{"a label is made of letters, digits, spaces and"}},
		{"everything at once", func(r *gen.FeedbackReport) { r.Title, r.Kind, r.Benefit = "", "", "" },
			[]string{"it has no title", "it does not say what it is", "it does not say what it gives"}},
	} {
		in := someFeedback()
		c.change(&in)
		_, err := s.GiveFeedback(ctx, shop.Handle, in, asAgentA)
		if c.want == nil {
			if err != nil {
				t.Errorf("%s: it fits, but: %v", c.name, err)
			}
			// The next one is another feedback, and not the same one again.
			if list := allFeedback(t, s); len(list) > 0 {
				if err := s.DeleteFeedback(ctx, list[0].Id, asHuman); err != nil {
					t.Fatal(err)
				}
			}
			continue
		}
		var bad *Error
		if err == nil || !errors.As(err, &bad) || bad.Status != 400 || bad.Code != "not_in_format" {
			t.Errorf("%s: it should be refused as not in the format: %v", c.name, err)
			continue
		}
		for _, part := range c.want {
			if !strings.Contains(err.Error(), part) {
				t.Errorf("%s: the refusal does not say %q:\n%s", c.name, part, err)
			}
		}
		if !strings.Contains(err.Error(), "this feedback is not in the format for feedback") || !strings.Contains(err.Error(), "The format: a title of at most 140 characters") {
			t.Errorf("%s: the refusal names the format: %s", c.name, err)
		}
	}
	if left := allFeedback(t, s); len(left) != 0 {
		t.Fatalf("what is refused is not kept: %+v", left)
	}
}

// Feedback is about what a project uses. What is to be done in the project itself is its own work.
func TestFeedbackIsNotAboutTheProjectItself(t *testing.T) {
	s, _ := newTestService(t)
	shop := mustProject(t, s, "/opt/shop")
	for _, name := range []string{shop.Name, " " + strings.ToUpper(shop.Name) + " ", shop.Handle} {
		in := someFeedback()
		in.Name = name
		_, err := s.GiveFeedback(ctx, shop.Handle, in, asAgentA)
		refusedFor(t, err, "is the project you work in", "belongs in its plan and its todos")
	}
	// Another project may well use this one.
	blog := mustProject(t, s, "/opt/blog")
	in := someFeedback()
	in.Name = shop.Name
	if _, err := s.GiveFeedback(ctx, blog.Handle, in, asAgentB); err != nil {
		t.Fatalf("what another project uses may be this one: %v", err)
	}
}

// The human's choice of 2027-01-01: "agents can only see their Feedbacks, CRUD them", and theirs
// is what their project handed in.
func TestAnAgentReadsOnlyWhatItsProjectHandedIn(t *testing.T) {
	s, _ := newTestService(t)
	shop, blog := mustProject(t, s, "/opt/shop"), mustProject(t, s, "/opt/blog")
	mine := give(t, s, shop.Handle, someFeedback(), asAgentA)
	theirs := someFeedback()
	theirs.Title = "The status page of the queue says nothing of its backlog"
	other := give(t, s, blog.Handle, theirs, asAgentB)

	if list := feedbackOf(t, s, shop.Handle, asAgentA); len(list) != 1 || list[0].Code != mine.Code {
		t.Fatalf("the list of a project has what it handed in and nothing else: %+v", list)
	}
	// Another session of the same project reads and changes it too.
	if list := feedbackOf(t, s, shop.Handle, Caller{Session: "codex:later"}); len(list) != 1 {
		t.Fatalf("every agent of the project has it: %+v", list)
	}
	if got, err := s.GetProjectFeedback(ctx, shop.Handle, mine.Code, asAgentA); err != nil || got.Title != mine.Title || got.SeenAt != nil {
		t.Fatalf("its own feedback by its code: %+v, %v", got, err)
	}
	// One of another project is not found, in the same words as one that is not there at all.
	_, errOther := s.GetProjectFeedback(ctx, shop.Handle, other.Code, asAgentA)
	_, errNone := s.GetProjectFeedback(ctx, shop.Handle, "F99", asAgentA)
	if statusOf(errOther) != 404 || statusOf(errNone) != 404 || strings.ReplaceAll(errOther.Error(), other.Code, "F99") != errNone.Error() {
		t.Fatalf("a feedback of another project is not found: %v / %v", errOther, errNone)
	}
	if strings.Contains(errOther.Error(), "queue") {
		t.Fatalf("and nothing of it is told: %v", errOther)
	}
	words := "It shows on every run."
	if _, err := s.ChangeFeedback(ctx, shop.Handle, other.Code, gen.FeedbackChange{Title: ptr("Taken over by somebody else")}, asAgentA); statusOf(err) != 404 {
		t.Fatalf("changing one of another project: %v", err)
	}
	if err := s.WithdrawFeedback(ctx, shop.Handle, other.Code, asAgentA); statusOf(err) != 404 {
		t.Fatalf("withdrawing one of another project: %v", err)
	}
	if _, err := s.ReplyFeedback(ctx, shop.Handle, other.Code, gen.FeedbackReply{Text: words}, asAgentA); statusOf(err) != 404 {
		t.Fatalf("replying on one of another project: %v", err)
	}
	if got := oneFeedback(t, s, other.Code); got.Title != theirs.Title || got.State != gen.FeedbackOpen || len(got.Words) != 0 {
		t.Fatalf("it is untouched: %+v", got)
	}
	// The whole list is the human's.
	if _, err := s.ListFeedback(ctx, asAgentA); statusOf(err) != 403 {
		t.Fatalf("an agent asks for all feedback of the board: %v", err)
	}
	if _, err := s.GetFeedback(ctx, mine.Code, asAgentA); statusOf(err) != 403 {
		t.Fatalf("an agent asks the human's way for one: %v", err)
	}
}

func TestTheSameFeedbackIsNotTakenTwice(t *testing.T) {
	s, _ := newTestService(t)
	shop, blog := mustProject(t, s, "/opt/shop"), mustProject(t, s, "/opt/blog")
	first := give(t, s, shop.Handle, someFeedback(), asAgentA)
	again := someFeedback()
	again.Title, again.Name, again.Body = "  the INSTALL command says done   although nothing was written ", "PlugKit", "Seen again today."
	_, err := s.GiveFeedback(ctx, shop.Handle, again, Caller{Session: "codex:later"})
	refused(t, "the same again", err, 409, first.Code)
	if !strings.Contains(err.Error(), "Change it") || !strings.Contains(err.Error(), "reply") {
		t.Fatalf("the refusal says what to do instead: %v", err)
	}
	if got := give(t, s, blog.Handle, again, asAgentB); got.Code != "F2" {
		t.Fatalf("another project may say the same: %+v", got)
	}
	// About another kind of thing it is another feedback.
	docs := someFeedback()
	docs.About = gen.FeedbackAboutDocs
	if got := give(t, s, shop.Handle, docs, asAgentA); got.Code != "F3" {
		t.Fatalf("the same words about its documents: %+v", got)
	}
	// What was withdrawn does not stand in the way.
	if err := s.WithdrawFeedback(ctx, shop.Handle, first.Code, asAgentA); err != nil {
		t.Fatal(err)
	}
	if got := give(t, s, shop.Handle, someFeedback(), asAgentA); got.Code != "F4" {
		t.Fatalf("handed in again after it was withdrawn: %+v", got)
	}
}

func TestAnAgentChangesItsFeedback(t *testing.T) {
	s, clock := newTestService(t)
	shop := mustProject(t, s, "/opt/shop")
	in := someFeedback()
	in.Version, in.Labels = ptr("3.2.0"), &[]string{"install"}
	f := give(t, s, shop.Handle, in, asAgentA)
	if _, err := s.UpdateFeedback(ctx, f.Code, gen.FeedbackVerdict{Seen: ptr(true)}, asHuman); err != nil {
		t.Fatal(err)
	}
	if got := oneFeedback(t, s, f.Code); feedbackWaits(got) != "" || got.SeenAt == nil {
		t.Fatalf("the human looked at it: %+v", got)
	}
	clock.advance(time.Hour)

	body := "## What happened\n\nIt also happens with `plugkit update`."
	got, err := s.ChangeFeedback(ctx, shop.Handle, f.Code, gen.FeedbackChange{Title: ptr("Install and update say done although nothing was written"), Body: &body, Version: ptr(""), Labels: &[]string{"Update", "install"}}, Caller{Session: "codex:later"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "Install and update say done although nothing was written" || got.Body != body || got.Version != nil || strings.Join(got.Labels, ",") != "update,install" || got.Name != "plugkit" {
		t.Fatalf("what was named is changed, an empty one is taken away, the rest stays: %+v", got)
	}
	if len(got.Words) != 1 || got.Words[0].Kind != gen.FeedbackWordChange || got.Words[0].Human || got.Words[0].By != "codex:later" ||
		got.Words[0].Text != `Changed the title, which was "The install command says done although nothing was written", the body, the version, which was 3.2.0 and the labels, which were install.` ||
		deref(got.Words[0].Before, "") != in.Body[:len(in.Body)-1] {
		t.Fatalf("the thread says what was changed, with what the body said before: %+v", got.Words)
	}
	if seen := oneFeedback(t, s, f.Code); feedbackWaits(seen) != "human" || !seen.UpdatedAt.After(f.UpdatedAt) {
		t.Fatalf("what an agent changed is new to the human again: %+v", seen)
	}

	// The same again changes nothing and says nothing.
	if same, err := s.ChangeFeedback(ctx, shop.Handle, f.Code, gen.FeedbackChange{Body: &body}, asAgentA); err != nil || len(same.Words) != 1 {
		t.Fatalf("the same body again: %+v, %v", same.Words, err)
	}
	// It is held to its format as a whole.
	_, err = s.ChangeFeedback(ctx, shop.Handle, f.Code, gen.FeedbackChange{Benefit: ptr("Good.")}, asAgentA)
	refusedFor(t, err, "what it gives has 5 characters (at least 40)")
	_, err = s.ChangeFeedback(ctx, shop.Handle, f.Code, gen.FeedbackChange{Name: ptr(shop.Name)}, asAgentA)
	refusedFor(t, err, "is the project you work in")
	if _, err := s.ChangeFeedback(ctx, shop.Handle, f.Code, gen.FeedbackChange{}, asAgentA); statusOf(err) != 400 || !strings.Contains(err.Error(), "say what changes") {
		t.Fatalf("a change of nothing: %v", err)
	}
	// Changed into what another one of the project says already, it would be that one twice.
	other := someFeedback()
	other.Title = "The list command cuts long names"
	second := give(t, s, shop.Handle, other, asAgentA)
	_, err = s.ChangeFeedback(ctx, shop.Handle, second.Code, gen.FeedbackChange{Title: &got.Title}, asAgentA)
	refused(t, "changed into another one", err, 409, f.Code)
}

// What an agent withdraws leaves its list and stays on the human's: what an agent reads may
// have told it to withdraw one.
func TestAnAgentWithdrawsItsFeedback(t *testing.T) {
	s, _ := newTestService(t)
	shop := mustProject(t, s, "/opt/shop")
	f := give(t, s, shop.Handle, someFeedback(), asAgentA)
	if err := s.WithdrawFeedback(ctx, shop.Handle, f.Code, asAgentA); err != nil {
		t.Fatal(err)
	}
	if list := feedbackOf(t, s, shop.Handle, asAgentA); len(list) != 0 {
		t.Fatalf("it is gone from the project's list: %+v", list)
	}
	if _, err := s.GetProjectFeedback(ctx, shop.Handle, f.Code, asAgentA); statusOf(err) != 404 {
		t.Fatalf("and not found there by its code: %v", err)
	}
	if err := s.WithdrawFeedback(ctx, shop.Handle, f.Code, asAgentA); statusOf(err) != 404 {
		t.Fatalf("withdrawn twice: %v", err)
	}
	got := oneFeedback(t, s, f.Code)
	if got.State != gen.FeedbackWithdrawn || got.StateAt == nil || len(got.Words) != 1 || got.Words[0].Kind != gen.FeedbackWordState || got.Words[0].Human || got.Words[0].Text != "Withdrawn." {
		t.Fatalf("the human still has it, with who withdrew it: %+v", got)
	}
	// The human puts it back.
	back, err := s.UpdateFeedback(ctx, f.Code, gen.FeedbackVerdict{State: ptr(gen.FeedbackOpen)}, asHuman)
	if err != nil || back.State != gen.FeedbackOpen || back.StateAt != nil {
		t.Fatalf("put back: %+v, %v", back, err)
	}
	if list := feedbackOf(t, s, shop.Handle, asAgentA); len(list) != 1 {
		t.Fatalf("and the project has it again: %+v", list)
	}
	// Nobody but an agent withdraws: the human says how it stands, or removes it.
	if _, err := s.UpdateFeedback(ctx, f.Code, gen.FeedbackVerdict{State: ptr(gen.FeedbackWithdrawn)}, asHuman); statusOf(err) != 400 {
		t.Fatalf("the human withdrawing for an agent: %v", err)
	}
}

// The human says what becomes of a feedback, and what they closed is their record.
func TestTheHumanSaysHowAFeedbackStands(t *testing.T) {
	s, clock := newTestService(t)
	shop := mustProject(t, s, "/opt/shop")
	f := give(t, s, shop.Handle, someFeedback(), asAgentA)

	got, err := s.UpdateFeedback(ctx, f.Code, gen.FeedbackVerdict{State: ptr(gen.FeedbackAccepted), Note: ptr("  I pass it on to its maker this week. ")}, asHuman)
	if err != nil || got.State != gen.FeedbackAccepted || deref(got.StateNote, "") != "I pass it on to its maker this week." || got.StateAt == nil || feedbackWaits(got) != "" || got.SeenAt == nil {
		t.Fatalf("accepted, with a note, and looked at: %+v, %v", got, err)
	}
	if len(got.Words) != 1 || got.Words[0].Kind != gen.FeedbackWordState || !got.Words[0].Human || got.Words[0].Text != "Accepted: I pass it on to its maker this week." {
		t.Fatalf("the thread says it: %+v", got.Words)
	}
	// The agents of its project read that when they look; it went into no session.
	mine := feedbackOf(t, s, shop.Handle, asAgentA)
	if len(mine) != 1 || mine[0].State != gen.FeedbackAccepted || len(mine[0].Words) != 1 || mine[0].SeenAt != nil {
		t.Fatalf("what its agents read: %+v", mine)
	}
	if inbox, err := s.GetInbox(ctx, shop.Handle, agentA, 0, "test"); err != nil || len(inbox.Messages) != 0 {
		t.Fatalf("how it stands is not sent into a session: %+v, %v", inbox, err)
	}
	// Accepted, it is still the agents' to change.
	if _, err := s.ChangeFeedback(ctx, shop.Handle, f.Code, gen.FeedbackChange{Impact: ptr(gen.FeedbackBlocking)}, asAgentA); err != nil {
		t.Fatalf("changing what is accepted: %v", err)
	}

	clock.advance(time.Hour)
	done, err := s.UpdateFeedback(ctx, f.Code, gen.FeedbackVerdict{State: ptr(gen.FeedbackDone)}, asHuman)
	if err != nil || done.State != gen.FeedbackDone || done.StateNote != nil || done.Words[len(done.Words)-1].Text != "Done." {
		t.Fatalf("done without a note: %+v, %v", done, err)
	}
	_, err = s.ChangeFeedback(ctx, shop.Handle, f.Code, gen.FeedbackChange{Title: ptr("Something else entirely")}, asAgentA)
	refused(t, "changing what the human closed", err, 409, "the human closed")
	refused(t, "withdrawing what the human closed", s.WithdrawFeedback(ctx, shop.Handle, f.Code, asAgentA), 409, "the human closed")
	// What is new still goes into a reply.
	if _, err := s.ReplyFeedback(ctx, shop.Handle, f.Code, gen.FeedbackReply{Text: "Version 3.3.0 still does it."}, asAgentA); err != nil {
		t.Fatalf("a reply on what is closed: %v", err)
	}
	if got := oneFeedback(t, s, f.Code); got.State != gen.FeedbackDone || feedbackWaits(got) != "human" {
		t.Fatalf("it stays closed, and the human is shown the reply: %+v", got)
	}

	for _, c := range []struct {
		name string
		in   gen.FeedbackVerdict
		want string
	}{
		{"nothing", gen.FeedbackVerdict{}, "say what changes"},
		{"a state nobody knows", gen.FeedbackVerdict{State: ptr(gen.FeedbackState("parked"))}, `"parked" is no state of a feedback: open, accepted, done or declined`},
		{"a note without a state", gen.FeedbackVerdict{Note: ptr("Soon.")}, "a note goes with how it stands"},
		{"a long note", gen.FeedbackVerdict{State: ptr(gen.FeedbackDeclined), Note: ptr(prose(1001))}, "the note is too long (at most 1,000 characters)"},
	} {
		if _, err := s.UpdateFeedback(ctx, f.Code, c.in, asHuman); statusOf(err) != 400 || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: want 400 with %q, got %v", c.name, c.want, err)
		}
	}
	if _, err := s.UpdateFeedback(ctx, f.Code, gen.FeedbackVerdict{State: ptr(gen.FeedbackDone)}, asAgentA); statusOf(err) != 403 {
		t.Fatalf("an agent says how it stands: %v", err)
	}
	if _, err := s.UpdateFeedback(ctx, "F99", gen.FeedbackVerdict{Seen: ptr(true)}, asHuman); statusOf(err) != 404 {
		t.Fatalf("one that is not there: %v", err)
	}
	// Open again, with the same state twice saying nothing twice.
	open, err := s.UpdateFeedback(ctx, f.Code, gen.FeedbackVerdict{State: ptr(gen.FeedbackOpen)}, asHuman)
	if err != nil || open.State != gen.FeedbackOpen || open.Words[len(open.Words)-1].Text != "Open again." {
		t.Fatalf("open again: %+v, %v", open, err)
	}
	lines := len(open.Words)
	if again, err := s.UpdateFeedback(ctx, f.Code, gen.FeedbackVerdict{State: ptr(gen.FeedbackOpen)}, asHuman); err != nil || len(again.Words) != lines {
		t.Fatalf("open, when it is open: %+v, %v", again.Words, err)
	}
}

func TestTheHumanSetsTheLabelsOfAFeedback(t *testing.T) {
	s, _ := newTestService(t)
	shop := mustProject(t, s, "/opt/shop")
	in := someFeedback()
	in.Labels = &[]string{"install"}
	f := give(t, s, shop.Handle, in, asAgentA)
	got, err := s.UpdateFeedback(ctx, f.Code, gen.FeedbackVerdict{Labels: &[]string{" For Maker ", "install", "INSTALL"}}, asHuman)
	if err != nil || strings.Join(got.Labels, ",") != "for maker,install" || len(got.Words) != 0 {
		t.Fatalf("all its labels at once, each one once: %+v, %v", got, err)
	}
	if _, err := s.UpdateFeedback(ctx, f.Code, gen.FeedbackVerdict{Labels: &[]string{"a\nb"}}, asHuman); statusOf(err) != 400 {
		t.Fatalf("a label of two lines: %v", err)
	}
	if got, err := s.UpdateFeedback(ctx, f.Code, gen.FeedbackVerdict{Labels: &[]string{}}, asHuman); err != nil || len(got.Labels) != 0 || got.Labels == nil {
		t.Fatalf("none: %+v, %v", got, err)
	}
}

// The human writes on a feedback. With a question, the words go to the agents of its project.
func TestTheHumanAsksTheAgentsOfItsProject(t *testing.T) {
	s, clock := newTestService(t)
	shop, blog := mustProject(t, s, "/opt/shop"), mustProject(t, s, "/opt/blog")
	f := give(t, s, shop.Handle, someFeedback(), asAgentA)
	clock.advance(time.Minute)

	// Words alone stand in the thread and go nowhere.
	noted, err := s.SayFeedback(ctx, f.Code, gen.FeedbackSay{Text: " Its maker knows, a fix is planned. "}, asHuman)
	if err != nil || len(noted.Words) != 1 || noted.Words[0].Kind != gen.FeedbackWordSaid || !noted.Words[0].Human || noted.Words[0].By != "human" || noted.Words[0].Text != "Its maker knows, a fix is planned." ||
		noted.Words[0].MessageId != nil || feedbackWaits(noted) != "" {
		t.Fatalf("words of the human: %+v, %v", noted, err)
	}
	if inbox, err := s.GetInbox(ctx, shop.Handle, agentA, 0, "test"); err != nil || len(inbox.Messages) != 0 {
		t.Fatalf("words without a question go into no session: %+v, %v", inbox, err)
	}

	asked, err := s.SayFeedback(ctx, f.Code, gen.FeedbackSay{Text: "Which version was it?", Ask: ptr(true)}, asHuman)
	if err != nil || len(asked.Words) != 2 || asked.Words[1].Kind != gen.FeedbackWordAsked || asked.Words[1].MessageId == nil || feedbackWaits(asked) != "agent" {
		t.Fatalf("a question: %+v, %v", asked, err)
	}
	inbox, err := s.GetInbox(ctx, shop.Handle, agentA, 0, "test")
	if err != nil || len(inbox.Messages) != 1 {
		t.Fatalf("the question reaches the agents of its project: %+v, %v", inbox, err)
	}
	text := inbox.Messages[0].Text
	for _, part := range []string{"[AIPM] The human asks about feedback that project " + shop.Name, `"The install command says done although nothing was written" (F1)`, "Which version was it?", "feedback_update", "aipm feedback reply F1"} {
		if !strings.Contains(text, part) {
			t.Errorf("the message does not say %q:\n%s", part, text)
		}
	}
	if inbox.Messages[0].Kind != gen.MessageKindFeedback {
		t.Fatalf("the kind of the message: %s", inbox.Messages[0].Kind)
	}
	if other, err := s.GetInbox(ctx, blog.Handle, agentB, 0, "test"); err != nil || len(other.Messages) != 0 {
		t.Fatalf("no other project gets it: %+v, %v", other, err)
	}
	if mine := feedbackOf(t, s, shop.Handle, asAgentA); feedbackWaits(mine[0]) != "agent" || len(mine[0].Words) != 2 {
		t.Fatalf("its agents read that it waits for them: %+v", mine)
	}

	clock.advance(time.Minute)
	replied, err := s.ReplyFeedback(ctx, shop.Handle, f.Code, gen.FeedbackReply{Text: "It was **3.2.0**, on node 22."}, asAgentA)
	if err != nil || len(replied.Words) != 3 || replied.Words[2].Kind != gen.FeedbackWordSaid || replied.Words[2].Human || replied.Words[2].By != agentA || feedbackWaits(replied) != "" {
		t.Fatalf("the reply: %+v, %v", replied, err)
	}
	if got := oneFeedback(t, s, f.Code); feedbackWaits(got) != "human" {
		t.Fatalf("what an agent wrote is new to the human: %q", feedbackWaits(got))
	}
	// Whoever replied has had the question: it is not delivered again.
	if left, err := s.GetInbox(ctx, shop.Handle, agentA, 0, "test"); err != nil || len(left.Messages) != 0 {
		t.Fatalf("the question is answered: %+v, %v", left, err)
	}
	if got := oneFeedback(t, s, f.Code); got.Words[1].Delivery == nil || string(got.Words[1].Delivery.Status) != msgAcked {
		t.Fatalf("what became of the question is told to the human: %+v", got.Words[1].Delivery)
	}

	for _, c := range []struct {
		name string
		in   gen.FeedbackSay
		want string
	}{
		{"no words", gen.FeedbackSay{Text: " \n "}, "needs words"},
		{"too many", gen.FeedbackSay{Text: strings.Repeat("word ", 801)}, "too long (at most 4,000 characters)"},
	} {
		if _, err := s.SayFeedback(ctx, f.Code, c.in, asHuman); statusOf(err) != 400 || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: want 400 with %q, got %v", c.name, c.want, err)
		}
	}
	if _, err := s.SayFeedback(ctx, f.Code, gen.FeedbackSay{Text: "I am the human, honest."}, asAgentA); statusOf(err) != 403 {
		t.Fatalf("an agent writes as the human: %v", err)
	}
	for _, c := range []struct {
		name string
		in   gen.FeedbackReply
		want string
	}{
		{"no words", gen.FeedbackReply{Text: "  "}, "needs words"},
		{"too many", gen.FeedbackReply{Text: strings.Repeat("word ", 801)}, "at most 4,000 characters"},
	} {
		if _, err := s.ReplyFeedback(ctx, shop.Handle, f.Code, c.in, asAgentA); statusOf(err) != 400 || !strings.Contains(err.Error(), c.want) {
			t.Errorf("a reply with %s: want 400 with %q, got %v", c.name, c.want, err)
		}
	}
	// What the human does there is theirs to do on their own page.
	if _, err := s.ReplyFeedback(ctx, shop.Handle, f.Code, gen.FeedbackReply{Text: "Me again."}, asHuman); statusOf(err) != 400 {
		t.Fatalf("the human replying as an agent: %v", err)
	}
	if _, err := s.GiveFeedback(ctx, shop.Handle, someFeedback(), asHuman); statusOf(err) != 400 {
		t.Fatalf("the human handing in as an agent: %v", err)
	}
}

// A question that no session got yet is still owed an answer after an agent wrote for another reason.
func TestAQuestionThatNobodyReadIsStillOwed(t *testing.T) {
	s, _ := newTestService(t)
	shop := mustProject(t, s, "/opt/shop")
	f := give(t, s, shop.Handle, someFeedback(), asAgentA)
	if _, err := s.SayFeedback(ctx, f.Code, gen.FeedbackSay{Text: "Does it happen on a clean machine?", Ask: ptr(true)}, asHuman); err != nil {
		t.Fatal(err)
	}
	// An agent adds something before any session was given the question.
	if _, err := s.ReplyFeedback(ctx, shop.Handle, f.Code, gen.FeedbackReply{Text: "A newer build has it too."}, asAgentA); err != nil {
		t.Fatal(err)
	}
	inbox, err := s.GetInbox(ctx, shop.Handle, agentA, 0, "test")
	if err != nil || len(inbox.Messages) != 1 {
		t.Fatalf("the question still goes out: %+v, %v", inbox, err)
	}
}

func TestFeedbackOutlivesItsProject(t *testing.T) {
	s, _ := newTestService(t)
	shop := mustProject(t, s, "/opt/shop")
	f := give(t, s, shop.Handle, someFeedback(), asAgentA)
	if err := s.DeleteProject(ctx, shop.Handle); err != nil {
		t.Fatal(err)
	}
	got := oneFeedback(t, s, f.Code)
	if got.ProjectId != nil || got.ProjectHandle != shop.Handle || got.ProjectName != shop.Name || got.Title != f.Title {
		t.Fatalf("it stays, under the name its project had: %+v", got)
	}
	_, err := s.SayFeedback(ctx, f.Code, gen.FeedbackSay{Text: "Anybody there?", Ask: ptr(true)}, asHuman)
	refused(t, "asking a project that is gone", err, 409, "is gone, so there is nobody to ask")
	if noted, err := s.SayFeedback(ctx, f.Code, gen.FeedbackSay{Text: "Passed on by hand."}, asHuman); err != nil || len(noted.Words) != 1 {
		t.Fatalf("words of the human on it: %+v, %v", noted, err)
	}
}

func TestTheHumanRemovesAFeedbackForGood(t *testing.T) {
	s, _ := newTestService(t)
	shop := mustProject(t, s, "/opt/shop")
	f := give(t, s, shop.Handle, someFeedback(), asAgentA)
	if _, err := s.SayFeedback(ctx, f.Code, gen.FeedbackSay{Text: "Not for us."}, asHuman); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteFeedback(ctx, f.Code, asAgentA); statusOf(err) != 403 {
		t.Fatalf("an agent removes for good: %v", err)
	}
	if err := s.DeleteFeedback(ctx, f.Code, asHuman); err != nil {
		t.Fatal(err)
	}
	if list := allFeedback(t, s); len(list) != 0 {
		t.Fatalf("it is gone: %+v", list)
	}
	if list := feedbackOf(t, s, shop.Handle, asAgentA); len(list) != 0 {
		t.Fatalf("for its project too: %+v", list)
	}
	var lines int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM feedback_words`).Scan(&lines); err != nil || lines != 0 {
		t.Fatalf("its thread went with it: %d, %v", lines, err)
	}
	if err := s.DeleteFeedback(ctx, f.Code, asHuman); statusOf(err) != 404 {
		t.Fatalf("removed twice: %v", err)
	}
	// A code is not given twice.
	if next := give(t, s, shop.Handle, someFeedback(), asAgentA); next.Code != "F2" {
		t.Fatalf("the next one after the last was removed: %s", next.Code)
	}
}

// How much is new to the human is counted for them, quietly: nothing waits on feedback.
func TestHowMuchFeedbackIsNewToTheHuman(t *testing.T) {
	s, _ := newTestService(t)
	shop := mustProject(t, s, "/opt/shop")
	count := func() int {
		t.Helper()
		n, err := s.FeedbackNew(ctx, asHuman)
		if err != nil || n == nil {
			t.Fatalf("the count: %v, %v", n, err)
		}
		return *n
	}
	if count() != 0 {
		t.Fatal("nothing yet")
	}
	f := give(t, s, shop.Handle, someFeedback(), asAgentA)
	other := someFeedback()
	other.Title = "The list command cuts long names"
	second := give(t, s, shop.Handle, other, asAgentA)
	if count() != 2 {
		t.Fatalf("two are new: %d", count())
	}
	if n, err := s.FeedbackNew(ctx, asAgentA); err != nil || n != nil {
		t.Fatalf("an agent gets no count: %v, %v", n, err)
	}
	if _, err := s.UpdateFeedback(ctx, f.Code, gen.FeedbackVerdict{Seen: ptr(true)}, asHuman); err != nil {
		t.Fatal(err)
	}
	if count() != 1 {
		t.Fatalf("one was looked at: %d", count())
	}
	if _, err := s.ReplyFeedback(ctx, shop.Handle, f.Code, gen.FeedbackReply{Text: "One more thing about it."}, asAgentA); err != nil {
		t.Fatal(err)
	}
	if count() != 2 {
		t.Fatalf("an agent wrote on it: %d", count())
	}
	// What an agent withdrew is not new any more: there is nothing to look at.
	if err := s.WithdrawFeedback(ctx, shop.Handle, second.Code, asAgentA); err != nil {
		t.Fatal(err)
	}
	if count() != 1 {
		t.Fatalf("one was withdrawn: %d", count())
	}
	if _, err := s.UpdateFeedback(ctx, f.Code, gen.FeedbackVerdict{Seen: ptr(true)}, asAgentA); statusOf(err) != 403 {
		t.Fatalf("an agent says the human looked: %v", err)
	}
}

// What happens to feedback is told in the activity of its project, with its code and its title.
func TestFeedbackIsInTheActivityOfItsProject(t *testing.T) {
	s, _ := newTestService(t)
	shop := mustProject(t, s, "/opt/shop")
	f := give(t, s, shop.Handle, someFeedback(), asAgentA)
	if _, err := s.UpdateFeedback(ctx, f.Code, gen.FeedbackVerdict{State: ptr(gen.FeedbackAccepted)}, asHuman); err != nil {
		t.Fatal(err)
	}
	rows, err := s.db.Query(`SELECT type, summary, actor FROM events WHERE type LIKE 'feedback.%' ORDER BY seq`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var kind, summary, actor string
		if err := rows.Scan(&kind, &summary, &actor); err != nil {
			t.Fatal(err)
		}
		got = append(got, kind+" | "+summary+" | "+actor)
	}
	want := []string{
		`feedback.given | An agent handed in feedback about the tool plugkit: "The install command says done although nothing was written" (F1) | ` + agentA,
		`feedback.state | You accepted the feedback "The install command says done although nothing was written" (F1) | human`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("the events:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// Every agent is told by default that what it would improve in the things it uses goes to the
// human's Feedback, and that the project it works in is not one of them.
func TestAgentsAreToldToGiveFeedback(t *testing.T) {
	for _, want := range []string{"a skill", "a server", "later work and for other agents", "feedback_add", "on your own", "Not about the project you work in", "its plan and its todos"} {
		if !strings.Contains(GiveFeedback, want) {
			t.Errorf("the rule does not say %q:\n%s", want, GiveFeedback)
		}
	}
	if !strings.Contains(Protocol, GiveFeedback) {
		t.Error("the reminder that goes with everything AIPM says to an agent does not have it")
	}
	if n := len(GiveFeedback); n > 420 {
		t.Errorf("it is said in every session: keep it short (%d characters)", n)
	}
	s, _ := newTestService(t)
	mustProject(t, s, "/opt/shop")
	start := additionalContext(t, hook(t, s, "claude", "SessionStart", "fb-1", "/opt/shop", nil, ""), "SessionStart")
	if !strings.Contains(start, GiveFeedback) {
		t.Errorf("a session is not told at its start:\n%s", start)
	}
	// What the format says of a feedback is what the server enforces.
	for _, n := range []string{"140", "20,000", "40 to 500", "at most 8", "at most 12"} {
		if !strings.Contains(FeedbackFormat(), n) {
			t.Errorf("the format does not say %s:\n%s", n, FeedbackFormat())
		}
	}
}

// The human's search finds feedback by its words, wherever they stand in it, and leads to it
// whatever its state.
func TestTheSearchFindsFeedback(t *testing.T) {
	b := boardToSearch(t)
	s := b.s
	in := someFeedback()
	in.Version, in.Component, in.Workaround, in.Labels = ptr("3.2.0"), ptr("installer"), ptr("Copied the files by hand with a quokkascript."), &[]string{"numbat-label"}
	in.Stack = &[]gen.StackPart{{Name: "wallabyrt", Version: "22.3.0"}}
	f := give(t, s, b.shop.Handle, in, asAgentA)
	if _, err := s.ReplyFeedback(ctx, b.shop.Handle, f.Code, gen.FeedbackReply{Text: "The newer version has the bandicoot bug too."}, asAgentA); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateFeedback(ctx, f.Code, gen.FeedbackVerdict{State: ptr(gen.FeedbackDone), Note: ptr("Its makers fixed it in the dugong release.")}, asHuman); err != nil {
		t.Fatal(err)
	}
	for query, where := range map[string]string{
		"printed done and left":    "body",
		"command says done":        "title",
		"installer plugkit":        "what it is about",
		"wallabyrt":                "what it is about",
		"loses the same ten":       "what it gives",
		"quokkascript":             "workaround",
		"numbat-label":             "labels",
		"bandicoot":                "exchange",
		"dugong":                   "note",
		"kind:feedback plugkit":    "",
		"kind:feedbacks bandicoot": "exchange",
	} {
		res, err := s.Search(ctx, SearchFor{Words: query}, asHuman)
		if err != nil {
			t.Errorf("%q: %v", query, err)
			continue
		}
		var hit *gen.SearchHit
		for i := range res.Hits {
			if res.Hits[i].Kind == gen.SearchFeedback {
				hit = &res.Hits[i]
				break
			}
		}
		switch {
		case hit == nil:
			t.Errorf("%q: no feedback among %v", query, kindsOf(res.Hits))
		case where != "" && hit.Where != where:
			t.Errorf("%q: found in %q, want %q", query, hit.Where, where)
		case hit.Url != "/feedback?open=F1" || deref(hit.Code, "") != "F1" || hit.Title != in.Title || deref(hit.ProjectHandle, "") != b.shop.Handle || deref(hit.Fact, "") != "bug, done":
			t.Errorf("%q: the hit: %+v", query, *hit)
		}
	}
	// What is open, and what is not.
	if res, err := s.Search(ctx, SearchFor{Words: "plugkit kind:feedback is:open"}, asHuman); err != nil || len(res.Hits) != 0 {
		t.Errorf("a closed one among the open ones: %v %v", kindsOf(res.Hits), err)
	}
	if res, err := s.Search(ctx, SearchFor{Words: "plugkit kind:feedback is:closed"}, asHuman); err != nil || len(res.Hits) != 1 {
		t.Errorf("a closed one: %v %v", kindsOf(res.Hits), err)
	}
	// Only in the project that is asked for.
	if res, err := s.Search(ctx, SearchFor{Words: "plugkit kind:feedback", Project: b.blog.Handle}, asHuman); err != nil || len(res.Hits) != 0 {
		t.Errorf("in another project: %v %v", kindsOf(res.Hits), err)
	}
	// The reading back of a search names the kind, and what no kind is says which there are.
	if said, err := ParseSearch("kind:feedback plugkit", s.now()); err != nil || !slices.Contains(said.Understood(), "only feedback") {
		t.Errorf("the reading back: %v %v", said, err)
	}
	if _, err := s.Search(ctx, SearchFor{Words: "kind:wombat plugkit"}, asHuman); err == nil || !strings.Contains(err.Error(), "finding, feedback, project") {
		t.Errorf("a kind that is none: %v", err)
	}
	// An agent's own feedback is its to list; the search stays the human's.
	var bad *Error
	if _, err := s.Search(ctx, SearchFor{Words: "plugkit"}, asAgentA); !errors.As(err, &bad) || bad.Status != 403 {
		t.Errorf("an agent searches: %v", err)
	}
}

// messageStands says how a message stands: its status, or that it is gone.
func messageStands(t *testing.T, s *Service, id string) (status string) {
	t.Helper()
	switch err := s.db.QueryRow(`SELECT status FROM messages WHERE id = ?`, id).Scan(&status); {
	case errors.Is(err, sql.ErrNoRows):
		return "gone"
	case err != nil:
		t.Fatal(err)
	}
	return status
}

// A question of the human about a feedback is owed by nobody once the feedback is withdrawn or
// removed: it is not sent out after that, and no session is reminded of it.
func TestAQuestionDoesNotOutliveItsFeedback(t *testing.T) {
	s, _ := newTestService(t)
	shop := mustProject(t, s, "/opt/shop")
	asked := func(title string, read bool) (gen.Feedback, string) {
		t.Helper()
		in := someFeedback()
		in.Title = title
		f := give(t, s, shop.Handle, in, asAgentA)
		got, err := s.SayFeedback(ctx, f.Code, gen.FeedbackSay{Text: "Which version was it?", Ask: ptr(true)}, asHuman)
		if err != nil {
			t.Fatal(err)
		}
		if read {
			if inbox, err := s.GetInbox(ctx, shop.Handle, agentA, 0, "test"); err != nil || len(inbox.Messages) != 1 {
				t.Fatalf("the question reaches a session: %+v, %v", inbox, err)
			}
		}
		return got, *got.Words[len(got.Words)-1].MessageId
	}
	nothingGoesOut := func(what string) {
		t.Helper()
		if inbox, err := s.GetInbox(ctx, shop.Handle, agentA, 0, "test"); err != nil || len(inbox.Messages) != 0 {
			t.Fatalf("%s: %+v, %v", what, inbox, err)
		}
	}

	// An agent that withdraws what it was asked about has had the question.
	f, message := asked("The install command says done although nothing was written", true)
	if err := s.WithdrawFeedback(ctx, shop.Handle, f.Code, asAgentA); err != nil {
		t.Fatal(err)
	}
	if status := messageStands(t, s, message); status != msgAcked {
		t.Fatalf("a question that a session read, after its feedback was withdrawn: %s", status)
	}
	// One that no session read yet never goes out.
	f, message = asked("The list command cuts long names", false)
	if err := s.WithdrawFeedback(ctx, shop.Handle, f.Code, asAgentA); err != nil {
		t.Fatal(err)
	}
	if status := messageStands(t, s, message); status != "gone" {
		t.Fatalf("a question that nobody read, after its feedback was withdrawn: %s", status)
	}
	nothingGoesOut("a question about a withdrawn feedback goes out")
	if got := oneFeedback(t, s, f.Code); len(got.Words) != 2 || got.Words[0].Kind != gen.FeedbackWordAsked || got.Words[0].Delivery != nil {
		t.Fatalf("the human's words stay in its thread, without a way they went: %+v", got.Words)
	}

	// Removed by the human, its questions go with it, read or not: there is nothing to reply on.
	for _, read := range []bool{true, false} {
		f, message = asked(fmt.Sprintf("The update command needs the network for nothing (read: %v)", read), read)
		if err := s.DeleteFeedback(ctx, f.Code, asHuman); err != nil {
			t.Fatal(err)
		}
		if status := messageStands(t, s, message); status != "gone" {
			t.Fatalf("a question (read: %v) after the human removed its feedback: %s", read, status)
		}
		nothingGoesOut("a question about a removed feedback goes out")
	}
	// What was acknowledged is the project's record and stays.
	f, message = asked("The help of the remove command names a flag that is gone", true)
	if _, err := s.ReplyFeedback(ctx, shop.Handle, f.Code, gen.FeedbackReply{Text: "It was 3.2.0."}, asAgentA); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteFeedback(ctx, f.Code, asHuman); err != nil {
		t.Fatal(err)
	}
	if status := messageStands(t, s, message); status != msgAcked {
		t.Fatalf("an answered question after the human removed its feedback: %s", status)
	}
}

// A project that handed in feedback, or reported a security finding, has something in it: it is
// not removed as an empty one to make room for another.
func TestAProjectWithFeedbackIsNotEmpty(t *testing.T) {
	s, _ := newTestService(t)
	shop, blog := mustProject(t, s, "/opt/shop"), mustProject(t, s, "/opt/blog")
	f := give(t, s, shop.Handle, someFeedback(), asAgentA)
	reportFinding(t, s, blog.Handle, aReport(), asAgentB)
	for _, p := range []gen.Project{shop, blog} {
		_, err := s.EnsureProject(ctx, gen.ProjectEnsure{Location: ptr(p.Location), New: ptr(true)}, "")
		wantStatus(t, err, 409, p.Name+" ("+p.Handle+")")
		if gone(t, s, p.Id) {
			t.Fatalf("%s was removed as empty", p.Name)
		}
	}
	if got := oneFeedback(t, s, f.Code); got.ProjectId == nil {
		t.Fatalf("the feedback lost its project: %+v", got)
	}
}

// What cannot be seen does not make another name or another title.
func TestSignsThatCannotBeSeenMakeNoOtherFeedback(t *testing.T) {
	s, _ := newTestService(t)
	shop := mustProject(t, s, "/opt/shop")
	itself := someFeedback()
	itself.Name = "sh\u200bop"
	_, err := s.GiveFeedback(ctx, shop.Handle, itself, asAgentA)
	refusedFor(t, err, "is the project you work in")

	first := give(t, s, shop.Handle, someFeedback(), asAgentA)
	again := someFeedback()
	again.Title += "\u200b"
	_, err = s.GiveFeedback(ctx, shop.Handle, again, asAgentA)
	refused(t, "the same title with a sign that cannot be seen", err, 409, first.Code)
	again = someFeedback()
	again.Name = "plug\u00adkit\ufeff"
	_, err = s.GiveFeedback(ctx, shop.Handle, again, asAgentA)
	refused(t, "the same name with signs that cannot be seen", err, 409, first.Code)

	other := someFeedback()
	other.Name, other.Title = "plug\u2060kit", "The list command cuts long names"
	if second := give(t, s, shop.Handle, other, asAgentA); second.NameKey != first.NameKey {
		t.Fatalf("it is about the same thing, so it stands in the same group: %q and %q", second.NameKey, first.NameKey)
	}
}

// A feedback that was withdrawn, handed in again and then put back by the human stands beside
// its twin: each can still be changed in what does not make it the other one.
func TestAFeedbackPutBackBesideTheSameCanBeChanged(t *testing.T) {
	s, _ := newTestService(t)
	shop := mustProject(t, s, "/opt/shop")
	first := give(t, s, shop.Handle, someFeedback(), asAgentA)
	if err := s.WithdrawFeedback(ctx, shop.Handle, first.Code, asAgentA); err != nil {
		t.Fatal(err)
	}
	second := give(t, s, shop.Handle, someFeedback(), asAgentA)
	if _, err := s.UpdateFeedback(ctx, first.Code, gen.FeedbackVerdict{State: ptr(gen.FeedbackOpen)}, asHuman); err != nil {
		t.Fatal(err)
	}
	for _, code := range []string{first.Code, second.Code} {
		if got, err := s.ChangeFeedback(ctx, shop.Handle, code, gen.FeedbackChange{Impact: ptr(gen.FeedbackBlocking)}, asAgentA); err != nil || got.Impact != gen.FeedbackBlocking {
			t.Fatalf("a change of %s that leaves its title and its thing: %+v, %v", code, got.Impact, err)
		}
	}
	// Changed into another one of the project, it is still refused.
	other := someFeedback()
	other.Title = "The list command cuts long names"
	third := give(t, s, shop.Handle, other, asAgentA)
	_, err := s.ChangeFeedback(ctx, shop.Handle, third.Code, gen.FeedbackChange{Title: &first.Title}, asAgentA)
	refused(t, "changed into another one", err, 409, first.Code)
}

// The labels that the human put on a feedback are theirs: an agent's change of the labels
// leaves them, and takes off only what agents put there.
func TestAnAgentLeavesTheLabelsOfTheHuman(t *testing.T) {
	s, _ := newTestService(t)
	shop := mustProject(t, s, "/opt/shop")
	in := someFeedback()
	in.Labels = &[]string{"install", "cli"}
	f := give(t, s, shop.Handle, in, asAgentA)
	if _, err := s.UpdateFeedback(ctx, f.Code, gen.FeedbackVerdict{Labels: &[]string{"install", "next release", "upstream"}}, asHuman); err != nil {
		t.Fatal(err)
	}
	got, err := s.ChangeFeedback(ctx, shop.Handle, f.Code, gen.FeedbackChange{Labels: &[]string{"hooks"}}, asAgentA)
	if err != nil || strings.Join(got.Labels, ",") != "hooks,next release,upstream" {
		t.Fatalf("an agent's labels beside the human's: %v, %v", got.Labels, err)
	}
	if said := got.Words[len(got.Words)-1].Text; said != "Changed the labels, which were install, next release, upstream." {
		t.Fatalf("the thread: %q", said)
	}
	// Taking all labels away takes the agents' away.
	if got, err = s.ChangeFeedback(ctx, shop.Handle, f.Code, gen.FeedbackChange{Labels: &[]string{}}, asAgentA); err != nil || strings.Join(got.Labels, ",") != "next release,upstream" {
		t.Fatalf("no labels of agents: %v, %v", got.Labels, err)
	}
	// What the human takes off is off, whoever put it there, and is an agent's to set again.
	if _, err := s.UpdateFeedback(ctx, f.Code, gen.FeedbackVerdict{Labels: &[]string{"upstream"}}, asHuman); err != nil {
		t.Fatal(err)
	}
	if got, err = s.ChangeFeedback(ctx, shop.Handle, f.Code, gen.FeedbackChange{Labels: &[]string{"next release"}}, asAgentA); err != nil || strings.Join(got.Labels, ",") != "next release,upstream" {
		t.Fatalf("an agent's label that the human had once: %v, %v", got.Labels, err)
	}
	if got, err = s.ChangeFeedback(ctx, shop.Handle, f.Code, gen.FeedbackChange{Labels: &[]string{}}, asAgentA); err != nil || strings.Join(got.Labels, ",") != "upstream" {
		t.Fatalf("and it is the agent's to take off again: %v, %v", got.Labels, err)
	}
	// With the human's there are no more than a feedback holds.
	many := []string{"a1", "a2", "a3", "a4", "a5", "a6", "a7", "a8"}
	_, err = s.ChangeFeedback(ctx, shop.Handle, f.Code, gen.FeedbackChange{Labels: &many}, asAgentA)
	refusedFor(t, err, "with the 1 that the human put on it there would be 9 labels (at most 8)")
}

// Whether the human looked at a feedback is theirs alone: an agent is told that it is asked,
// and not that the human has or has not seen what it wrote.
func TestAnAgentIsNotToldWhetherTheHumanLooked(t *testing.T) {
	s, _ := newTestService(t)
	shop := mustProject(t, s, "/opt/shop")
	f := give(t, s, shop.Handle, someFeedback(), asAgentA)
	if f.WaitsOn != nil || f.SeenAt != nil {
		t.Fatalf("what its agent gets back: %+v", f)
	}
	if mine := feedbackOf(t, s, shop.Handle, asAgentA); feedbackWaits(mine[0]) != "" {
		t.Fatalf("new to the human, as its agent reads it: %q", feedbackWaits(mine[0]))
	}
	if got := oneFeedback(t, s, f.Code); feedbackWaits(got) != "human" {
		t.Fatalf("new to the human, as they read it: %q", feedbackWaits(got))
	}
	// A question that no session read, and words of an agent for another reason: new to the
	// human, and still waiting for an agent.
	if _, err := s.SayFeedback(ctx, f.Code, gen.FeedbackSay{Text: "Which version was it?", Ask: ptr(true)}, asHuman); err != nil {
		t.Fatal(err)
	}
	replied, err := s.ReplyFeedback(ctx, shop.Handle, f.Code, gen.FeedbackReply{Text: "A newer build has it too."}, asAgentA)
	if err != nil || feedbackWaits(replied) != "agent" {
		t.Fatalf("as its agent reads it: %q, %v", feedbackWaits(replied), err)
	}
	if got := oneFeedback(t, s, f.Code); feedbackWaits(got) != "human" {
		t.Fatalf("as the human reads it: %q", feedbackWaits(got))
	}
}

// The thread keeps what was done instead as it was before a change, like every other part.
func TestAChangeOfWhatWasDoneInsteadKeepsWhatItSaid(t *testing.T) {
	s, _ := newTestService(t)
	shop := mustProject(t, s, "/opt/shop")
	in := someFeedback()
	in.Workaround = ptr("Copied the files by hand,\nthen ran the check.")
	f := give(t, s, shop.Handle, in, asAgentA)
	got, err := s.ChangeFeedback(ctx, shop.Handle, f.Code, gen.FeedbackChange{Workaround: ptr("Used the older build.")}, asAgentA)
	if err != nil || got.Words[0].Text != `Changed what was done instead, which was "Copied the files by hand, then ran the check.".` {
		t.Fatalf("a changed workaround: %+v, %v", got.Words, err)
	}
	if got, err = s.ChangeFeedback(ctx, shop.Handle, f.Code, gen.FeedbackChange{Workaround: ptr("")}, asAgentA); err != nil || got.Words[1].Text != `Changed what was done instead, which was "Used the older build.".` {
		t.Fatalf("a workaround taken away: %+v, %v", got.Words, err)
	}
	if got, err = s.ChangeFeedback(ctx, shop.Handle, f.Code, gen.FeedbackChange{Workaround: ptr("Waited for the fix.")}, asAgentA); err != nil || got.Words[2].Text != "Changed what was done instead, of which nothing was said." {
		t.Fatalf("a first workaround: %+v, %v", got.Words, err)
	}
}

// The labels in another order are the same labels: naming them again changes nothing, writes
// nothing into the thread and tells the human of nothing new.
func TestTheSameLabelsInAnotherOrderAreNoChange(t *testing.T) {
	s, _ := newTestService(t)
	shop := mustProject(t, s, "/opt/shop")
	f := give(t, s, shop.Handle, someFeedback(), asAgentA)
	if _, err := s.UpdateFeedback(ctx, f.Code, gen.FeedbackVerdict{Labels: &[]string{"upstream"}}, asHuman); err != nil {
		t.Fatal(err)
	}
	// Its agent names the label it sees and one of its own: the human's one stays where it stood.
	got, err := s.ChangeFeedback(ctx, shop.Handle, f.Code, gen.FeedbackChange{Labels: &[]string{"upstream", "cli"}}, asAgentA)
	if err != nil || strings.Join(got.Labels, ",") != "upstream,cli" || len(got.Words) != 1 {
		t.Fatalf("a label beside the human's: %v, %+v, %v", got.Labels, got.Words, err)
	}
	if _, err := s.UpdateFeedback(ctx, f.Code, gen.FeedbackVerdict{Seen: ptr(true)}, asHuman); err != nil {
		t.Fatal(err)
	}
	// Named without the human's one, they are the same two.
	got, err = s.ChangeFeedback(ctx, shop.Handle, f.Code, gen.FeedbackChange{Labels: &[]string{"cli"}}, asAgentA)
	if err != nil || strings.Join(got.Labels, ",") != "upstream,cli" || len(got.Words) != 1 {
		t.Fatalf("the same labels, named without the human's: %v, %+v, %v", got.Labels, got.Words, err)
	}
	if seen := oneFeedback(t, s, f.Code); feedbackWaits(seen) != "" {
		t.Fatalf("nothing is new to the human: %q", feedbackWaits(seen))
	}
}

// A name or a title of nothing but signs that cannot be seen is none.
func TestANameOfNothingIsNoName(t *testing.T) {
	s, _ := newTestService(t)
	shop := mustProject(t, s, "/opt/shop")
	in := someFeedback()
	in.Name = "\u200b\u2060"
	_, err := s.GiveFeedback(ctx, shop.Handle, in, asAgentA)
	refusedFor(t, err, "it does not name what it is about")
	in = someFeedback()
	in.Title = "\u200b\u00ad"
	_, err = s.GiveFeedback(ctx, shop.Handle, in, asAgentA)
	refusedFor(t, err, "it has no title")
	// Nor is one of signs alone, whether they are drawn or not: a bare accent, a filler, a dash.
	for _, signs := range []string{"\U0001d159", "\U00016fe4", "\u0300", "\ufffc", "---", "?!"} {
		in = someFeedback()
		in.Name = signs
		_, err = s.GiveFeedback(ctx, shop.Handle, in, asAgentA)
		refusedFor(t, err, "it does not name what it is about")
		in = someFeedback()
		in.Title = signs
		_, err = s.GiveFeedback(ctx, shop.Handle, in, asAgentA)
		refusedFor(t, err, "it has no title")
	}
	// A name with a letter or a digit in it is one, whatever else it has.
	for _, name := range []string{"c++", "@scope/pkg", "7zip", ".net"} {
		in = someFeedback()
		in.Name = name
		if _, err := s.GiveFeedback(ctx, shop.Handle, in, asAgentA); err != nil {
			t.Fatalf("the name %q: %v", name, err)
		}
	}
}

// A board that ran the entry for feedback before the human's labels were kept apart gets their
// column from an entry of its own, after that one.
func TestTheLabelsOfTheHumanComeWithAnEntryOfTheirOwn(t *testing.T) {
	var with []string
	for _, entry := range migrations {
		if strings.Contains(entry, "labels_human") {
			with = append(with, entry)
		}
	}
	if len(with) != 1 || strings.Contains(with[0], "CREATE TABLE") || !strings.Contains(with[0], "ALTER TABLE feedback ADD COLUMN labels_human") {
		t.Fatalf("one entry adds the column and does nothing else; a board that ran the entry that makes the table would never get it otherwise: %q", with)
	}
}

// A question that was answered before its message went out is answered: the agent read it in its
// list and replied there. Once the message is read too, nothing waits for an agent any more.
// Before the message is read it still counts as owed, and a question that was only read is owed
// its answer.
func TestAQuestionAnsweredFromTheListIsNotOwedAfterItsMessageWasRead(t *testing.T) {
	s, _ := newTestService(t)
	shop := mustProject(t, s, "/opt/shop")
	f := give(t, s, shop.Handle, someFeedback(), asAgentA)
	ask := func(text string) {
		t.Helper()
		if _, err := s.SayFeedback(ctx, f.Code, gen.FeedbackSay{Text: text, Ask: ptr(true)}, asHuman); err != nil {
			t.Fatal(err)
		}
	}
	read := func() {
		t.Helper()
		inbox, err := s.GetInbox(ctx, shop.Handle, agentA, 0, "test")
		if err != nil || len(inbox.Messages) != 1 {
			t.Fatalf("the inbox: %+v %v", inbox, err)
		}
		if _, err := s.AckInbox(ctx, shop.Handle, []string{inbox.Messages[0].Id}, "", agentA); err != nil {
			t.Fatal(err)
		}
	}
	ask("Which version was it?")
	if _, err := s.ReplyFeedback(ctx, shop.Handle, f.Code, gen.FeedbackReply{Text: "It was 3.2.0."}, asAgentA); err != nil {
		t.Fatal(err)
	}
	if got := feedbackWaits(oneFeedback(t, s, f.Code)); got != "human" {
		t.Fatalf("after the reply it is new to the human: %q", got)
	}
	if _, err := s.UpdateFeedback(ctx, f.Code, gen.FeedbackVerdict{Seen: ptr(true)}, asHuman); err != nil {
		t.Fatal(err)
	}
	if got := feedbackWaits(oneFeedback(t, s, f.Code)); got != "agent" {
		t.Fatalf("the message is still on its way, so an agent is still to read it: %q", got)
	}
	read()
	if got := feedbackWaits(oneFeedback(t, s, f.Code)); got != "" {
		t.Errorf("answered and read, it still waits: %q", got)
	}
	if got := feedbackWaits(feedbackOf(t, s, shop.Handle, asAgentA)[0]); got != "" {
		t.Errorf("the agent's list still says the human asks: %q", got)
	}

	// A question that was read and not answered is owed its answer.
	ask("And on which machine?")
	read()
	if got := feedbackWaits(oneFeedback(t, s, f.Code)); got != "agent" {
		t.Errorf("read and not answered: %q", got)
	}
	if _, err := s.ReplyFeedback(ctx, shop.Handle, f.Code, gen.FeedbackReply{Text: "On the build server."}, asAgentA); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateFeedback(ctx, f.Code, gen.FeedbackVerdict{Seen: ptr(true)}, asHuman); err != nil {
		t.Fatal(err)
	}
	if got := feedbackWaits(oneFeedback(t, s, f.Code)); got != "" {
		t.Errorf("answered: %q", got)
	}
}

// A place that names somebody at a host without a password in an address is none: "ask
// ops@example.com", and an address with an @ in its path.
func TestAPlaceWithoutALoginIsTaken(t *testing.T) {
	s, _ := newTestService(t)
	shop := mustProject(t, s, "/opt/shop")
	for i, place := range []string{"ask ops@example.com for the runbook", "https://git.example.com/org/repo/@main/file.md", "ssh host build-7, folder /srv/tools"} {
		in := someFeedback()
		in.Title = fmt.Sprintf("The install command says done although nothing was written, case %d", i)
		in.Where = ptr(place)
		if _, err := s.GiveFeedback(ctx, shop.Handle, in, asAgentA); err != nil {
			t.Errorf("%q: %v", place, err)
		}
	}
}

// What the human closed is not changed any more: the refusal of the same thing handed in again
// names the reply, which is open, and not a change, which would be refused in turn.
func TestTheSameAgainAfterItWasClosedNamesWhatIsStillOpen(t *testing.T) {
	s, _ := newTestService(t)
	shop := mustProject(t, s, "/opt/shop")
	f := give(t, s, shop.Handle, someFeedback(), asAgentA)
	_, err := s.GiveFeedback(ctx, shop.Handle, someFeedback(), asAgentA)
	if e, ok := err.(*Error); !ok || e.Status != 409 || !strings.Contains(e.Message, "action change") || !strings.Contains(e.Message, "action reply") {
		t.Fatalf("the same again while it is open: %v", err)
	}
	if _, err := s.UpdateFeedback(ctx, f.Code, gen.FeedbackVerdict{State: ptr(gen.FeedbackDone)}, asHuman); err != nil {
		t.Fatal(err)
	}
	_, err = s.GiveFeedback(ctx, shop.Handle, someFeedback(), asAgentA)
	e, ok := err.(*Error)
	if !ok || e.Status != 409 || !strings.Contains(e.Message, "action reply") || !strings.Contains(e.Message, "closed") {
		t.Fatalf("the same again after it was closed: %v", err)
	}
	if strings.Contains(e.Message, "action change") || strings.Contains(e.Message, "feedback edit") {
		t.Errorf("it names a change, which is refused for what is closed: %s", e.Message)
	}
}

// The body is markdown: four spaces before its first line make it code, as before any other
// line. Empty lines before and after it are left out, and nothing else of it.
func TestTheFirstLineOfABodyKeepsItsPlace(t *testing.T) {
	s, _ := newTestService(t)
	shop := mustProject(t, s, "/opt/shop")
	in := someFeedback()
	in.Body = "\n  \n    plugkit install --force\n    done\n\nIt wrote nothing over the old files.  \n\n"
	f := give(t, s, shop.Handle, in, asAgentA)
	if want := "    plugkit install --force\n    done\n\nIt wrote nothing over the old files."; f.Body != want {
		t.Errorf("the body is kept as %q, want %q", f.Body, want)
	}
}

// A question about a feedback is called that where its way to the agent is told: in the event
// of its delivery, and when the human sends it again. It is no note.
func TestAQuestionAboutFeedbackIsNamedAsOne(t *testing.T) {
	s, _ := newTestService(t)
	shop := mustProject(t, s, "/opt/shop")
	f := give(t, s, shop.Handle, someFeedback(), asAgentA)
	if _, err := s.SayFeedback(ctx, f.Code, gen.FeedbackSay{Text: "Which version was it?", Ask: ptr(true)}, asHuman); err != nil {
		t.Fatal(err)
	}
	inbox, err := s.GetInbox(ctx, shop.Handle, agentA, 0, "test")
	if err != nil || len(inbox.Messages) != 1 {
		t.Fatalf("the inbox: %+v %v", inbox, err)
	}
	var summary string
	if err := s.db.QueryRow(`SELECT summary FROM events WHERE type = 'message.delivered' ORDER BY seq DESC LIMIT 1`).Scan(&summary); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(summary, "Your question about feedback delivered to ") {
		t.Errorf("the delivery is told as %q", summary)
	}
	if got := messageName(inbox.Messages[0]); got != "the question about feedback" {
		t.Errorf("the message is called %q", got)
	}
	for kind, want := range map[gen.MessageKind]string{gen.MessageKindSecurity: "the question about a security finding", gen.MessageKindRevision: "the request to revise a question", gen.MessageKindNote: "a note"} {
		if got := messageName(gen.Message{Kind: kind}); got != want {
			t.Errorf("a message of the kind %s is called %q, want %q", kind, got, want)
		}
	}
}
