package cli

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/7c/aipm/internal/api/gen"
)

func feedbackList(t *testing.T, f *fixture) []gen.Feedback {
	t.Helper()
	list, err := f.svc.ListFeedback(context.Background(), theHuman)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// itHelpsOthers is what a feedback says of what it gives beyond the project of its agent.
const itHelpsOthers = "Every agent that installs a plugin with this tool meets it, so each one loses the same ten minutes."

// An agent hands feedback in with the command, reads what its project handed in, changes it,
// replies to the human on it, and withdraws it.
func TestTheCommandHandsInFeedback(t *testing.T) {
	f := newFixture(t)
	if code, _, errOut := f.run("", "project", "--name", "Shop"); code != 0 {
		t.Fatal(errOut)
	}
	// Nothing yet, and the command says what feedback is for.
	code, out, errOut := f.run("", "feedback")
	if code != 0 {
		t.Fatalf("an empty list: %d %s", code, errOut)
	}
	want(t, "an empty list", out, "FEEDBACK", "This project handed in no feedback yet", "aipm feedback add", "Not about the project you work in")

	// The body is a markdown file.
	f.write(t, "notes.md", "## What happened\n\n`plugkit install` printed **done** and left the folder empty.\n\n## Expected\n\nAn error, or the files.\n")
	add := []string{"feedback", "add", "The install command says done although nothing was written", "--kind", "bug", "--about", "tool", "--name", "plugkit", "--impact", "slowing",
		"--benefit", itHelpsOthers, "--body-file", "notes.md", "--version", "3.2.0", "--component", "install", "--where", "https://tools.example.com/plugkit", "--frequency", "always",
		"--workaround", "Copied the files by hand.", "--link", "https://tools.example.com/plugkit/docs/install", "--stack", "node=22.3.0", "--label", "install", "--label", "cli"}
	code, out, errOut = f.run("", add...)
	if code != 0 {
		t.Fatalf("handing in: %d %s", code, errOut)
	}
	want(t, "handing in", out, "FEEDBACK", "Handed in", `"The install command says done although nothing was written" (F1)`, "bug", "the tool plugkit 3.2.0", "slowing",
		"The human reads it on their Feedback page", "aipm feedback show F1", "aipm feedback edit F1")
	got := feedbackList(t, f)
	if len(got) != 1 || got[0].Kind != gen.FeedbackBug || got[0].About != gen.FeedbackAboutTool || got[0].Name != "plugkit" || got[0].Impact != gen.FeedbackSlowing || got[0].Benefit != itHelpsOthers ||
		!strings.Contains(got[0].Body, "## Expected") || deref(got[0].Version) != "3.2.0" || deref(got[0].Component) != "install" || deref(got[0].Where) != "https://tools.example.com/plugkit" ||
		got[0].Frequency == nil || *got[0].Frequency != gen.FeedbackAlways || deref(got[0].Workaround) != "Copied the files by hand." || len(got[0].Links) != 1 ||
		len(got[0].Stack) != 1 || got[0].Stack[0] != (gen.StackPart{Name: "node", Version: "22.3.0"}) || strings.Join(got[0].Labels, ",") != "install,cli" || got[0].ReportedBy == "" {
		t.Fatalf("what the command passed on: %+v", got)
	}

	// The same again is not taken twice, and what says too little is refused with every point.
	if code, _, errOut = f.run("", add...); code == 0 || !strings.Contains(errOut, "handed that in already") || !strings.Contains(errOut, "(F1)") || !strings.Contains(errOut, "aipm feedback reply F1") {
		t.Fatalf("the same again: %d %s", code, errOut)
	}
	code, _, errOut = f.run("", "feedback", "add", "Something is off", "--kind", "rant", "--about", "tool", "--name", "plugkit", "--impact", "minor", "--body", "It is off.")
	if code == 0 {
		t.Fatal("a feedback of a kind nobody knows and without what it gives was taken")
	}
	want(t, "the refusal", errOut, "not in the format for feedback", `"rant" is no kind of feedback`, "it does not say what it gives later work and other agents", "The format: ")
	if code, _, errOut = f.run("", "feedback", "add", "--kind", "bug"); code != 2 || !strings.Contains(errOut, "aipm feedback add") {
		t.Fatalf("handing in without a title: %d %s", code, errOut)
	}
	if code, _, errOut = f.run("", append(add, "--stack", "linux 6.8")...); code != 2 || !strings.Contains(errOut, "name=version") {
		t.Fatalf("a part of the stack that is no name=version: %d %s", code, errOut)
	}
	if code, _, errOut = f.run("", "feedback", "add", "Another one", "--kind", "bug", "--about", "tool", "--name", "plugkit", "--impact", "minor", "--benefit", itHelpsOthers, "--body-file", "nowhere.md"); code == 0 ||
		!strings.Contains(errOut, "the file with the body cannot be read") {
		t.Fatalf("a body file that is not there: %d %s", code, errOut)
	}
	// A second one, with its body on the command line, for a machine.
	code, out, errOut = f.run("", "feedback", "add", "Say in the skill how to run its checks", "--kind", "improvement", "--about", "skill", "--name", "page-review", "--impact", "minor",
		"--benefit", itHelpsOthers, "--body", "The skill names the checks and not the command that runs them.", "--json")
	var made gen.Feedback
	if err := json.Unmarshal([]byte(out), &made); code != 0 || err != nil || made.Code != "F2" || made.State != gen.FeedbackOpen {
		t.Fatalf("for a machine: %d %q %v %s", code, out, err, errOut)
	}

	// The list of the project, newest first.
	code, out, errOut = f.run("", "feedback")
	if code != 0 {
		t.Fatalf("the list: %d %s", code, errOut)
	}
	want(t, "the list", out, "FEEDBACK", `"Say in the skill how to run its checks" (F2)`, `"The install command says done although nothing was written" (F1)`, "open",
		"improvement", "the skill page-review", "bug", "the tool plugkit 3.2.0", "slowing")
	if strings.Index(out, "(F2)") > strings.Index(out, "(F1)") {
		t.Fatalf("the newest first:\n%s", out)
	}
	_, out, _ = f.run("", "feedback", "list", "--json")
	var listed []gen.Feedback
	if err := json.Unmarshal([]byte(out), &listed); err != nil || len(listed) != 2 || listed[0].Code != "F2" {
		t.Fatalf("the list for a machine: %q %v", out, err)
	}

	// One of them, whole.
	code, out, errOut = f.run("", "feedback", "show", "F1")
	if code != 0 {
		t.Fatalf("one of them: %d %s", code, errOut)
	}
	want(t, "one of them", out, "FEEDBACK", `"The install command says done although nothing was written" (F1)`, "open", "bug", "the tool plugkit 3.2.0", "install", "slowing", "always",
		"https://tools.example.com/plugkit", itHelpsOthers, "Copied the files by hand.", "https://tools.example.com/plugkit/docs/install", "node 22.3.0", "install, cli",
		"BODY", "## What happened", "`plugkit install` printed **done**")
	// As a markdown file, to paste elsewhere.
	code, out, _ = f.run("", "feedback", "show", "f1", "--md")
	if code != 0 || !strings.HasPrefix(out, "# The install command says done although nothing was written\n") {
		t.Fatalf("as markdown: %d %q", code, out)
	}
	want(t, "as markdown", out, "- Feedback: bug, slowing", "- About: the tool plugkit 3.2.0, its install", "- What it gives: "+itHelpsOthers, "- Used with: node 22.3.0", "## What happened\n\n`plugkit install`")
	// A line ends the head, so that a body that begins with a list does not go on with it.
	want(t, "as markdown", out, "\n- Handed in: ", "\n\n---\n\n## What happened")
	if strings.Contains(out, "FEEDBACK") || strings.Contains(out, "Shop") || strings.Contains(out, "Labels") {
		t.Fatalf("the markdown has nothing of the board in it, its labels included:\n%s", out)
	}
	if code, _, errOut = f.run("", "feedback", "show", "F9"); code == 0 || !strings.Contains(errOut, "this project handed in no feedback F9") {
		t.Fatalf("one that is not there: %d %s", code, errOut)
	}
	// Words where the code belongs, as when a title is pasted there, are not sent anywhere.
	if code, _, errOut = f.run("", "feedback", "show", "The install command says done"); code == 0 || !strings.Contains(errOut, "is not the code of a feedback") || !strings.Contains(errOut, "F3") {
		t.Fatalf("words instead of a code: %d %s", code, errOut)
	}

	// A change of some parts.
	code, out, errOut = f.run("", "feedback", "edit", "F1", "--impact", "blocking", "--title", "Install and update say done although nothing was written", "--version", "", "--label", "update")
	if code != 0 {
		t.Fatalf("a change: %d %s", code, errOut)
	}
	want(t, "a change", out, "Changed", `"Install and update say done although nothing was written" (F1)`)
	if got := feedbackList(t, f)[1]; got.Impact != gen.FeedbackBlocking || got.Version != nil || strings.Join(got.Labels, ",") != "update" || got.Name != "plugkit" || len(got.Words) != 1 {
		t.Fatalf("what the change made of it: %+v", got)
	}
	if code, _, errOut = f.run("", "feedback", "edit", "F1"); code != 2 || !strings.Contains(errOut, "aipm feedback edit") {
		t.Fatalf("a change of nothing: %d %s", code, errOut)
	}
	if code, _, errOut = f.run("", "feedback", "edit", "F1", "--benefit", "Good."); code == 0 || !strings.Contains(errOut, "what it gives has 5 characters") {
		t.Fatalf("a change that does not fit: %d %s", code, errOut)
	}

	// The human asks, the question is in the inbox and in the list, the agent replies on the code.
	if _, err := f.svc.SayFeedback(context.Background(), "F1", gen.FeedbackSay{Text: "Which version was it?", Ask: ptrTo(true)}, theHuman); err != nil {
		t.Fatal(err)
	}
	_, out, _ = f.run("", "inbox")
	want(t, "the inbox", out, "Which version was it?", "(F1)", "aipm feedback reply F1")
	_, out, _ = f.run("", "feedback")
	want(t, "the list while the human waits", out, "The human asks", "Which version was it?", `aipm feedback reply F1 "..."`)
	_, out, _ = f.run("", "feedback", "show", "F1")
	want(t, "the thread", out, "THREAD", "the human asked", "Which version was it?", "changed")
	code, out, errOut = f.run("", "feedback", "reply", "F1", "It was 3.2.0, on node 22.")
	if code != 0 {
		t.Fatalf("the reply: %d %s", code, errOut)
	}
	want(t, "the reply", out, "Your words are on the feedback", "(F1)", "The human reads them")
	if _, out, _ = f.run("", "inbox"); strings.Contains(out, "Which version was it?") {
		t.Fatalf("the question is still in the inbox after its reply:\n%s", out)
	}
	if code, _, errOut = f.run("", "feedback", "reply", "F1"); code != 2 || !strings.Contains(errOut, "aipm feedback reply") {
		t.Fatalf("a reply without words: %d %s", code, errOut)
	}
	// Words that begin with a dash, as a list does.
	if code, _, errOut = f.run("", "feedback", "reply", "F1", "--text", "- seen on two machines\n- not on a third"); code != 0 {
		t.Fatalf("a reply that is a list: %d %s", code, errOut)
	}

	// What the human says of it is read in the list.
	if _, err := f.svc.UpdateFeedback(context.Background(), "F2", gen.FeedbackVerdict{State: ptrTo(gen.FeedbackDone), Note: ptrTo("The skill says it now.")}, theHuman); err != nil {
		t.Fatal(err)
	}
	_, out, _ = f.run("", "feedback")
	want(t, "the list afterwards", out, "done", "Done: The skill says it now.")
	if code, _, errOut = f.run("", "feedback", "rm", "F2"); code == 0 || !strings.Contains(errOut, "the human closed") {
		t.Fatalf("withdrawing what the human closed: %d %s", code, errOut)
	}

	// Withdrawn, it is gone from the project's list and still on the human's.
	code, out, errOut = f.run("", "feedback", "rm", "F1")
	if code != 0 {
		t.Fatalf("withdrawing: %d %s", code, errOut)
	}
	want(t, "withdrawing", out, "Withdrawn", "(F1)", "The human still sees it")
	if _, out, _ = f.run("", "feedback"); strings.Contains(out, "(F1)") || !strings.Contains(out, "(F2)") {
		t.Fatalf("the list after withdrawing:\n%s", out)
	}
	if got := feedbackList(t, f)[1]; got.State != gen.FeedbackWithdrawn {
		t.Fatalf("the human's list: %+v", got)
	}
	// What the command does not know says what there is.
	if code, _, errOut = f.run("", "feedback", "frobnicate"); code != 2 || !strings.Contains(errOut, "aipm feedback add") || !strings.Contains(errOut, "aipm feedback reply") {
		t.Fatalf("a word the command does not know: %d %s", code, errOut)
	}
}

func ptrTo[T any](v T) *T { return &v }

// The same through the tools, which say what belongs into feedback and whose it is.
func TestMCPHandsInFeedback(t *testing.T) {
	f := newFixture(t)
	cs := connectMCP(t, f, f.dir)
	opening := cs.InitializeResult().Instructions
	want(t, "the opening", opening, "feedback_add", "not about this project")
	if len(opening) > 4000 {
		t.Errorf("the opening has %d characters: clients cut it at 4000", len(opening))
	}
	tools, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	says := map[string][]string{
		"feedback_add":    {"a skill", "a server", "Not about the project you work in", "markdown", "at most 20,000", "refused", "Security list", "No personal data"},
		"feedback_list":   {"this project handed in", "the human wrote"},
		"feedback_update": {"change", "reply", "withdraw", "the human closed"},
	}
	for _, tool := range tools.Tools {
		for _, part := range says[tool.Name] {
			if !strings.Contains(tool.Description, part) {
				t.Errorf("%s does not say %q: %s", tool.Name, part, tool.Description)
			}
		}
		delete(says, tool.Name)
	}
	if len(says) > 0 {
		t.Fatalf("tools that are not there: %v", says)
	}

	if _, isErr := call(t, cs, "project_open", map[string]any{"name": "Shop"}); isErr {
		t.Fatal("project_open failed")
	}
	text, isErr := call(t, cs, "feedback_list", nil)
	if isErr || !strings.Contains(text, "handed in no feedback yet") || !strings.Contains(text, "feedback_add") || strings.Contains(text, "aipm ") {
		t.Fatalf("an empty list: %v %q", isErr, text)
	}
	feedback := map[string]any{"title": "The install command says done although nothing was written", "kind": "bug", "about": "tool", "name": "plugkit", "impact": "slowing",
		"body": "## What happened\n\n`plugkit install` printed **done** and left the folder empty."}
	feedback["benefit"] = "Good."
	text, isErr = call(t, cs, "feedback_add", feedback)
	if !isErr || !strings.Contains(text, "not in the format for feedback") || !strings.Contains(text, "what it gives has 5 characters") || strings.Contains(text, "aipm ") {
		t.Fatalf("one that says too little of what it gives: %v %q", isErr, text)
	}
	feedback["benefit"], feedback["version"], feedback["labels"] = itHelpsOthers, "3.2.0", []string{"install"}
	feedback["stack"], feedback["links"] = []map[string]any{{"name": "node", "version": "22.3.0"}}, []string{"https://tools.example.com/plugkit/docs/install"}
	text, isErr = call(t, cs, "feedback_add", feedback)
	if isErr || !strings.Contains(text, "(F1)") || !strings.Contains(text, "feedback_update") || strings.Contains(text, "aipm ") {
		t.Fatalf("handing in through the tools: %v %q", isErr, text)
	}
	if got := feedbackList(t, f)[0]; deref(got.Version) != "3.2.0" || len(got.Stack) != 1 || len(got.Links) != 1 || len(got.Labels) != 1 || !strings.HasPrefix(got.ReportedBy, "claude:") {
		t.Fatalf("what the tool passed on: %+v", got)
	}
	text, isErr = call(t, cs, "feedback_add", feedback)
	if !isErr || !strings.Contains(text, "handed that in already") || !strings.Contains(text, "feedback_update") || strings.Contains(text, "aipm ") {
		t.Fatalf("the same again: %v %q", isErr, text)
	}

	text, isErr = call(t, cs, "feedback_list", nil)
	if isErr || !strings.Contains(text, `"The install command says done although nothing was written" (F1)`) || strings.Contains(text, "aipm ") {
		t.Fatalf("the list: %v %q", isErr, text)
	}
	text, isErr = call(t, cs, "feedback_list", map[string]any{"feedback": "F1"})
	if isErr || !strings.Contains(text, "## What happened") || !strings.Contains(text, itHelpsOthers) || strings.Contains(text, "aipm ") {
		t.Fatalf("one of them: %v %q", isErr, text)
	}

	if _, err := f.svc.SayFeedback(context.Background(), "F1", gen.FeedbackSay{Text: "Which version was it?", Ask: ptrTo(true)}, theHuman); err != nil {
		t.Fatal(err)
	}
	text, _ = call(t, cs, "inbox_check", nil)
	want(t, "the inbox", text, "Which version was it?", "feedback_update")
	text, isErr = call(t, cs, "feedback_update", map[string]any{"feedback": "F1", "action": "reply", "text": "It was 3.2.0."})
	if isErr || !strings.Contains(text, "(F1)") || strings.Contains(text, "aipm ") {
		t.Fatalf("the reply through the tools: %v %q", isErr, text)
	}
	text, isErr = call(t, cs, "feedback_update", map[string]any{"feedback": "F1", "action": "change", "impact": "blocking", "body": "## What happened\n\nIt also happens with `plugkit update`."})
	if isErr || !strings.Contains(text, "Changed") || strings.Contains(text, "aipm ") {
		t.Fatalf("a change through the tools: %v %q", isErr, text)
	}
	if got := feedbackList(t, f)[0]; got.Impact != gen.FeedbackBlocking || !strings.Contains(got.Body, "plugkit update") || len(got.Words) != 3 {
		t.Fatalf("what became of it: %+v", got)
	}
	for _, c := range []struct {
		name string
		in   map[string]any
		want string
	}{
		{"a reply without words", map[string]any{"feedback": "F1", "action": "reply"}, "a reply needs your words in text"},
		{"a change of nothing", map[string]any{"feedback": "F1", "action": "change"}, "say what changes"},
		{"an action nobody knows", map[string]any{"feedback": "F1", "action": "close"}, `unknown action "close": use change, reply or withdraw`},
		{"a pasted reference", map[string]any{"feedback": `Feedback "The install command" (F1)`, "action": "reply", "text": "Yes."}, "is not the code of a feedback"},
	} {
		if text, isErr := call(t, cs, "feedback_update", c.in); !isErr || !strings.Contains(text, c.want) || strings.Contains(text, "aipm ") {
			t.Errorf("%s: %v %q", c.name, isErr, text)
		}
	}
	text, isErr = call(t, cs, "feedback_update", map[string]any{"feedback": "F1", "action": "withdraw"})
	if isErr || !strings.Contains(text, "Withdrawn") || strings.Contains(text, "aipm ") {
		t.Fatalf("withdrawing through the tools: %v %q", isErr, text)
	}
	if got := feedbackList(t, f)[0]; got.State != gen.FeedbackWithdrawn {
		t.Fatalf("the human's list: %+v", got)
	}
}

// What the command says of a feedback is what became of it, and a flag that it does not use is
// not taken in silence.
func TestTheCommandSaysWhatBecameOfFeedback(t *testing.T) {
	f := newFixture(t)
	if code, _, errOut := f.run("", "project", "--name", "Shop"); code != 0 {
		t.Fatal(errOut)
	}
	f.write(t, "notes.md", "## What happened\n\nIt left the folder empty.\n")
	const title = "The install command says done although nothing was written"
	add := []string{"feedback", "add", title, "--kind", "bug", "--about", "tool", "--name", "plugkit", "--impact", "slowing", "--benefit", itHelpsOthers}

	// The title is the first word of the command, and the body is given once.
	if code, _, errOut := f.run("", append(add, "--body", "It left the folder empty.", "--title", "Another title")...); code != 2 || !strings.Contains(errOut, "the title is the first word after add") {
		t.Fatalf("a title in two places: %d %s", code, errOut)
	}
	if code, _, errOut := f.run("", append(add, "--body", "From the command line.", "--body-file", "notes.md")...); code != 2 || !strings.Contains(errOut, "--body or --body-file, not both") {
		t.Fatalf("a body in two places: %d %s", code, errOut)
	}
	if got := feedbackList(t, f); len(got) != 0 {
		t.Fatalf("neither was handed in: %+v", got)
	}
	if code, _, errOut := f.run("", append(add, "--body-file", "notes.md")...); code != 0 {
		t.Fatalf("handing in: %d %s", code, errOut)
	}
	if code, _, errOut := f.run("", "feedback", "edit", "F1", "--body", "From the command line.", "--body-file", "notes.md"); code != 2 || !strings.Contains(errOut, "--body or --body-file, not both") {
		t.Fatalf("a changed body in two places: %d %s", code, errOut)
	}

	// A change that changes nothing says so.
	code, out, errOut := f.run("", "feedback", "edit", "F1", "--impact", "blocking")
	if code != 0 {
		t.Fatalf("a change: %d %s", code, errOut)
	}
	want(t, "a change", out, "Changed what it cost the work, from slowing to blocking.", "The human sees on their Feedback page that it was changed")
	code, out, errOut = f.run("", "feedback", "edit", "F1", "--impact", "blocking")
	if code != 0 || !strings.Contains(out, "nothing was different") || strings.Contains(out, "Changed what it cost") || strings.Contains(out, "that it was changed") {
		t.Fatalf("the same change again: %d %s %s", code, out, errOut)
	}

	// What the human asks is their question, also after they said how the feedback stands.
	if _, err := f.svc.SayFeedback(context.Background(), "F1", gen.FeedbackSay{Text: "Which version was it?", Ask: ptrTo(true)}, theHuman); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.UpdateFeedback(context.Background(), "F1", gen.FeedbackVerdict{State: ptrTo(gen.FeedbackAccepted), Note: ptrTo("I pass it on to its maker.")}, theHuman); err != nil {
		t.Fatal(err)
	}
	_, out, _ = f.run("", "feedback")
	want(t, "the list while the human waits", out, `The human asks "Which version was it?"`, "Accepted: I pass it on to its maker.")
	if strings.Contains(out, `asks "Accepted`) {
		t.Fatalf("how it stands is not what the human asks:\n%s", out)
	}

	// Withdrawing names it by its title, with its code beside it.
	code, out, errOut = f.run("", "feedback", "rm", "F1")
	if code != 0 {
		t.Fatalf("withdrawing: %d %s", code, errOut)
	}
	want(t, "withdrawing", out, "Withdrawn", `"`+title+`" (F1)`, "The human still sees it")
}

// Words that begin with a dash are words, not a flag: a title about a flag of a tool is the
// natural case. And what comes after "--" is never a flag.
func TestArgumentsThatBeginWithADashAndAreWords(t *testing.T) {
	flags, pos := parse([]string{"--force is ignored by plugkit install", "--kind", "bug", "--note=a b", "--", "--force", "-x", "--kind"}, "kind")
	if len(pos) != 4 || pos[0] != "--force is ignored by plugkit install" || pos[1] != "--force" || pos[2] != "-x" || pos[3] != "--kind" {
		t.Errorf("what is no flag: %q", pos)
	}
	if first(flags, "kind") != "bug" || first(flags, "note") != "a b" || len(flags) != 2 {
		t.Errorf("the flags: %v", flags)
	}
	// A flag that takes a value and got none is told apart from one that is set.
	if _, _, err := parseStrict([]string{"--json", "--version"}, "version"); err == nil || !strings.Contains(err.Error(), "--version") {
		t.Errorf("a value that was forgotten: %v", err)
	}
	if flags, _, err := parseStrict([]string{"--json", "--version", "3"}, "version"); err != nil || first(flags, "version") != "3" || first(flags, "json") != "true" {
		t.Errorf("all said: %v %v", flags, err)
	}
	// A flag in the place of a value is a value that was forgotten, not the value: said with "=",
	// it is one. Words that begin with dashes are words.
	if _, _, err := parseStrict([]string{"F1", "--version", "--json"}, "version"); err == nil || !strings.Contains(err.Error(), "--version") || !strings.Contains(err.Error(), "--version=--json") {
		t.Errorf("a flag where a value belongs: %v", err)
	}
	for _, said := range [][]string{{"--workaround=--no-cache"}, {"--workaround", "--force is ignored"}, {"--workaround", "- a list"}, {"--workaround", "-1"}, {"--workaround", "--"}, {"--workaround", "--3"}} {
		if flags, _, err := parseStrict(said, "workaround"); err != nil || first(flags, "workaround") == "" || first(flags, "workaround") == "true" {
			t.Errorf("%q: %v %v", said, flags, err)
		}
	}
	// A command that only asks which flags were said sees no more than those.
	if flags, _ = parse([]string{"--json"}, "json"); len(flags) != 1 || first(flags, "json") != "true" {
		t.Errorf("a flag said last: %v", flags)
	}

	f := newFixture(t)
	if code, _, errOut := f.run("", "project", "--name", "Shop"); code != 0 {
		t.Fatal(errOut)
	}
	code, _, errOut := f.run("", "feedback", "add", "--force is ignored by the install command of plugkit", "--kind", "bug", "--about", "tool", "--name", "plugkit", "--impact", "slowing",
		"--benefit", itHelpsOthers, "--body", "## What happened\n\n`plugkit install --force` wrote nothing over the old files and said nothing.", "--version", "3.2.0")
	if code != 0 {
		t.Fatalf("a title that begins with a dash: %d %s", code, errOut)
	}
	if got := feedbackList(t, f); len(got) != 1 || got[0].Title != "--force is ignored by the install command of plugkit" {
		t.Fatalf("what was handed in: %+v", got)
	}
	// A value that was forgotten is said, and nothing is changed: it was stored as "true".
	for _, args := range [][]string{{"feedback", "edit", "F1", "--version"}, {"feedback", "edit", "F1", "--impact", "blocking", "--name"}, {"feedback", "reply", "F1", "--text"}} {
		code, out, errOut := f.run("", args...)
		if code != 2 || !strings.Contains(errOut, "needs a value") || !strings.Contains(errOut, args[len(args)-1]) {
			t.Errorf("%v: %d %s %s", args, code, out, errOut)
		}
	}
	if got := feedbackList(t, f)[0]; deref(got.Version) != "3.2.0" || got.Name != "plugkit" || got.Impact != gen.FeedbackSlowing || len(got.Words) != 0 {
		t.Errorf("after flags without their value: %+v", got)
	}
	if code, _, errOut = f.run("", "feedback", "reply", "F1", "--", "--force needs a capital F there, as its help says."); code != 0 {
		t.Errorf("a reply that begins with a dash, after --: %d %s", code, errOut)
	}
}
