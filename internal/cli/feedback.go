package cli

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/core"
)

// Feedback: what an agent would improve in the things its project uses. It hands that in, reads
// what its own project handed in with what the human wrote on it, changes it, replies, and
// withdraws it. The command and the tools both end here.

const (
	feedbackAddUsage = `aipm feedback add "the feedback in words" --kind bug|improvement|request|other --about skill|tool|package|service|server|product|docs|other
    --name NAME --impact blocking|slowing|minor --benefit "what it gives later work and other agents" (--body TEXT | --body-file FILE.md)
    [--version V] [--component PART] [--where ADDRESS-OR-PLACE] [--frequency always|sometimes|once] [--workaround TEXT]
    [--link ADDRESS]... [--stack name=version]... [--label WORD]... [--json]
  What would make something this project uses better for later work and for other agents. Not about the project you work in:
  what is to be done there belongs in its plan and its todos. The body is markdown, as in a .md file.`
	feedbackEditUsage  = `aipm feedback edit F3 [--title T] [--kind K] [--about A] [--name N] [--impact I] [--benefit B] [--body TEXT | --body-file FILE.md] [--version V] ...   the flags of add; an empty value takes a part away`
	feedbackReplyUsage = `aipm feedback reply F3 "your answer to the human, or what is new" [--json]`
	feedbackUsage      = `aipm feedback                        what this project handed in, and how each stands
aipm feedback show F3 [--md]         one of them with its body and its thread; --md prints it as a markdown file
` + feedbackAddUsage + `
` + feedbackEditUsage + `
` + feedbackReplyUsage + `
aipm feedback rm F3                  withdraw one that is still open`
)

// feedbackCodeRe is what the code of a feedback looks like.
var feedbackCodeRe = regexp.MustCompile(`^F[0-9]{1,9}$`)

// feedbackFlags are the flags that take a value, for add and edit alike.
var feedbackFlags = []string{"project", "title", "kind", "about", "name", "impact", "benefit", "body", "body-file", "version", "component", "where", "frequency", "workaround", "link", "stack", "label"}

func (a *app) cmdFeedback(args []string) error {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return a.feedbackList(args)
	}
	switch args[0] {
	case "list", "ls":
		return a.feedbackList(args[1:])
	case "show", "get":
		return a.feedbackShow(args[1:])
	case "add", "new":
		return a.feedbackAdd(args[1:])
	case "edit", "change":
		return a.feedbackEdit(args[1:])
	case "reply", "answer":
		return a.feedbackReply(args[1:])
	case "rm", "remove", "withdraw":
		return a.feedbackWithdraw(args[1:])
	}
	return usageError(feedbackUsage)
}

// tools says whether the output is read through the tools, where a command would lead nowhere.
func (a *app) tools() bool { return strings.HasPrefix(a.Via, "mcp") }

// feedbackRef is the code of a feedback as it was given, or why it is none. What is given as the
// code becomes part of the address of the request, which the server's log keeps: words pasted
// there by mistake, such as the title, are not sent anywhere.
func feedbackRef(given string) (string, error) {
	code := strings.ToUpper(strings.TrimSpace(given))
	if feedbackCodeRe.MatchString(code) {
		return code, nil
	}
	shown := []rune(strings.Join(strings.Fields(given), " "))
	if len(shown) > 40 {
		shown = append(shown[:40], '…')
	}
	return "", fmt.Errorf("%q is not the code of a feedback. A code looks like F3: you got it when the feedback was handed in, and the list of this project's feedback names it", string(shown))
}

// bodyOf reads the body of a feedback: from the command line, or from a markdown file. Given in
// both places, one of them would be dropped without a word: usage says how it is given.
func (a *app) bodyOf(flags map[string][]string, usage string) (string, bool, error) {
	if _, both := flags["body"]; both && first(flags, "body-file") != "" {
		return "", false, usageError(usage + "\n  The body is given once: --body or --body-file, not both.")
	}
	if file := first(flags, "body-file"); file != "" {
		if !filepath.IsAbs(file) {
			file = filepath.Join(a.Cwd, file)
		}
		raw, err := os.ReadFile(file)
		if err != nil {
			return "", false, fmt.Errorf("the file with the body cannot be read: %w", err)
		}
		return string(raw), true, nil
	}
	_, given := flags["body"]
	return first(flags, "body"), given, nil
}

func (a *app) feedbackAdd(args []string) error {
	flags, pos, err := parseStrict(args, feedbackFlags...)
	if err != nil {
		return err
	}
	if len(pos) != 1 || strings.TrimSpace(pos[0]) == "" {
		return usageError(feedbackAddUsage)
	}
	if _, named := flags["title"]; named {
		return usageError(feedbackAddUsage + "\n  With add, the title is the first word after add; --title belongs to edit.")
	}
	stack, err := stackParts(flags["stack"])
	if err != nil {
		return usageError(strings.Replace(err.Error(), securityReportUsage, feedbackAddUsage, 1))
	}
	body, _, err := a.bodyOf(flags, feedbackAddUsage)
	if err != nil {
		return err
	}
	in := gen.FeedbackReport{Title: pos[0], Kind: gen.FeedbackKind(first(flags, "kind")), About: gen.FeedbackAbout(first(flags, "about")), Name: first(flags, "name"),
		Impact: gen.FeedbackImpact(first(flags, "impact")), Benefit: first(flags, "benefit"), Body: body,
		Version: strOrNil(first(flags, "version")), Component: strOrNil(first(flags, "component")), Where: strOrNil(first(flags, "where")), Workaround: strOrNil(first(flags, "workaround"))}
	if how := first(flags, "frequency"); how != "" {
		in.Frequency = ptrOf(gen.FeedbackFrequency(how))
	}
	if given := flags["link"]; len(given) > 0 {
		in.Links = &given
	}
	if len(stack) > 0 {
		in.Stack = &stack
	}
	if given := flags["label"]; len(given) > 0 {
		in.Labels = &given
	}
	return a.giveFeedback(flags, in)
}

func ptrOf[T any](v T) *T { return &v }

// giveFeedback hands a feedback in and says what became of it.
func (a *app) giveFeedback(flags map[string][]string, in gen.FeedbackReport) error {
	ctx := context.Background()
	p, err := a.lookup(ctx, flags)
	if err != nil {
		return err
	}
	var got gen.Feedback
	if err := a.c.Do(ctx, "POST", "/api/v1/projects/"+p.Handle+"/feedback", in, &got); err != nil {
		return err
	}
	if first(flags, "json") != "" {
		return printJSON(a, got)
	}
	st, out, begun := a.look(), a.Stdout, false
	st.section(out, "FEEDBACK", &begun)
	fmt.Fprintf(out, "  %s Handed in %s: %s.\n", st.ok("✔"), feedbackName(st, got.Title, got.Code), feedbackWhat(got))
	fmt.Fprintf(out, "  The human reads it on their Feedback page, with the feedback of all their projects, and says what becomes of it.\n")
	if a.tools() {
		fmt.Fprintf(out, "  Read it and what they wrote on it with feedback_list. Change it, reply on it or withdraw it with feedback_update and feedback %s.\n", got.Code)
		return nil
	}
	fmt.Fprintf(out, "  Read it and what they wrote on it: %s\n", st.command("aipm feedback show "+got.Code))
	fmt.Fprintf(out, "  Change it: %s   Withdraw it: %s\n", st.command("aipm feedback edit "+got.Code+" --body-file FILE.md"), st.command("aipm feedback rm "+got.Code))
	return nil
}

// feedbackName is a feedback by its title, with its code beside it.
func feedbackName(st style, title, code string) string {
	return fmt.Sprintf("%s (%s)", st.bold(fmt.Sprintf("%q", strings.Join(strings.Fields(title), " "))), st.ref(code))
}

// feedbackWhat is what a feedback is and is about, in one line: "bug about the tool plugkit 3.2.0, slowing".
func feedbackWhat(f gen.Feedback) string {
	return fmt.Sprintf("%s about %s, %s", f.Kind, feedbackAbout(f), f.Impact)
}

// feedbackAbout is what a feedback is about: "the tool plugkit 3.2.0".
func feedbackAbout(f gen.Feedback) string {
	about := fmt.Sprintf("the %s %s", f.About, f.Name)
	if f.About == gen.FeedbackAboutDocs || f.About == gen.FeedbackAboutOther {
		about = f.Name
		if f.About == gen.FeedbackAboutDocs {
			about = "the documents of " + f.Name
		}
	}
	if f.Version != nil {
		about += " " + *f.Version
	}
	return about
}

// feedbackState is how a feedback stands, in the colour of what that means for its agents.
func feedbackState(st style, f gen.Feedback, width int) string {
	word := fmt.Sprintf("%-*s", width, string(f.State))
	switch f.State {
	case gen.FeedbackDone, gen.FeedbackAccepted:
		return st.ok(word)
	case gen.FeedbackDeclined, gen.FeedbackWithdrawn:
		return st.dim(word)
	}
	return st.bold(word)
}

// oneLine is a text on one line, cut to n characters.
func oneLine(text string, n int) string {
	runes := []rune(strings.Join(strings.Fields(text), " "))
	if len(runes) > n {
		return string(runes[:n]) + "…"
	}
	return string(runes)
}

func (a *app) feedbackList(args []string) error {
	flags, pos, err := parseStrict(args, "project")
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return usageError(feedbackUsage)
	}
	ctx := context.Background()
	p, err := a.lookup(ctx, flags)
	if err != nil {
		return err
	}
	var list []gen.Feedback
	if err := a.c.Do(ctx, "GET", "/api/v1/projects/"+p.Handle+"/feedback", nil, &list); err != nil {
		return err
	}
	if first(flags, "json") != "" {
		return printJSON(a, list)
	}
	st, out, begun := a.look(), a.Stdout, false
	st.section(out, "FEEDBACK", &begun)
	if len(list) == 0 {
		fmt.Fprintf(out, "  This project handed in no feedback yet.\n")
		fmt.Fprintf(out, "  Feedback is %s.\n", core.FeedbackIsFor)
		if a.tools() {
			fmt.Fprintf(out, "  Hand it in with the feedback_add tool.\n")
		} else {
			fmt.Fprintf(out, "  Hand it in with:\n%s\n", indent(feedbackAddUsage, "  "))
		}
		return nil
	}
	fmt.Fprintf(out, "  %s\n", st.dim(fmt.Sprintf("What this project handed in about the things it uses: %d. The human reads it with the feedback of all their projects.", len(list))))
	for _, f := range list {
		fmt.Fprintf(out, "  %s %s\n", feedbackState(st, f, 9), a.kept(feedbackName(st, f.Title, f.Code)))
		fmt.Fprintf(out, "            %s\n", st.dim(fmt.Sprintf("%s · handed in %s", feedbackWhat(f), ago(f.CreatedAt))))
		// What the human asks is their last question, whatever they wrote or said of it since.
		asked := lastOfHuman(f, gen.FeedbackWordAsked)
		if waits := f.WaitsOn != nil && *f.WaitsOn == gen.FeedbackWaitsOnAgent; !waits {
			asked = nil
		}
		switch {
		case asked == nil:
		case a.tools():
			fmt.Fprintf(out, "            %s %s: reply with feedback_update, action reply, feedback %s\n", st.warn("The human asks"), a.kept(fmt.Sprintf("%q", oneLine(asked.Text, 160))), f.Code)
		default:
			fmt.Fprintf(out, "            %s %q: reply with %s\n", st.warn("The human asks"), oneLine(asked.Text, 160), st.command(fmt.Sprintf(`aipm feedback reply %s "..."`, f.Code)))
		}
		switch last := lastOfHuman(f, ""); {
		case last == nil || last == asked:
		case last.Kind == gen.FeedbackWordState:
			fmt.Fprintf(out, "            %s\n", a.kept(oneLine(last.Text, 200)))
		default:
			fmt.Fprintf(out, "            The human wrote %s: %s\n", ago(last.CreatedAt), a.kept(oneLine(last.Text, 200)))
		}
	}
	return nil
}

// lastOfHuman is the last line that the human wrote on a feedback, of one kind or of any, nil
// when they wrote none.
func lastOfHuman(f gen.Feedback, kind gen.FeedbackWordKind) *gen.FeedbackWord {
	for i := len(f.Words) - 1; i >= 0; i-- {
		if f.Words[i].Human && (kind == "" || f.Words[i].Kind == kind) {
			return &f.Words[i]
		}
	}
	return nil
}

func indent(text, with string) string {
	return with + strings.ReplaceAll(text, "\n", "\n"+with)
}

// feedbackMarkdown is a feedback as a markdown file, to hand to whoever maintains the thing:
// without what is only of this board, which is its code, its project, its labels and its thread.
func feedbackMarkdown(f gen.Feedback) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", f.Title)
	how := ""
	if f.Frequency != nil {
		how = ", shows " + string(*f.Frequency)
	}
	fmt.Fprintf(&b, "- Feedback: %s, %s%s\n", f.Kind, f.Impact, how)
	about := feedbackAbout(f)
	if f.Component != nil {
		about += ", its " + *f.Component
	}
	fmt.Fprintf(&b, "- About: %s\n", about)
	if f.Where != nil {
		fmt.Fprintf(&b, "- Where: %s\n", *f.Where)
	}
	fmt.Fprintf(&b, "- What it gives: %s\n", f.Benefit)
	if f.Workaround != nil {
		fmt.Fprintf(&b, "- Done instead: %s\n", strings.Join(strings.Fields(*f.Workaround), " "))
	}
	if len(f.Stack) > 0 {
		parts := make([]string, len(f.Stack))
		for i, p := range f.Stack {
			parts[i] = p.Name + " " + p.Version
		}
		fmt.Fprintf(&b, "- Used with: %s\n", strings.Join(parts, ", "))
	}
	if len(f.Links) > 0 {
		fmt.Fprintf(&b, "- Links: %s\n", strings.Join(f.Links, ", "))
	}
	// A line ends the head: a body that begins with a list would else go on with the list above
	// it, and read as more of what the program says of the feedback.
	fmt.Fprintf(&b, "- Handed in: %s\n\n---\n\n%s\n", f.CreatedAt.UTC().Format("2006-01-02"), strings.Trim(f.Body, "\n"))
	var added []gen.FeedbackWord
	for _, w := range f.Words {
		if !w.Human && w.Kind == gen.FeedbackWordSaid {
			added = append(added, w)
		}
	}
	if len(added) > 0 {
		b.WriteString("\n## Added later\n\n")
		for _, w := range added {
			fmt.Fprintf(&b, "%s: %s\n\n", w.CreatedAt.UTC().Format("2006-01-02"), strings.TrimSpace(w.Text))
		}
	}
	return b.String()
}

func (a *app) feedbackShow(args []string) error {
	flags, pos, err := parseStrict(args, "project")
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usageError(feedbackUsage)
	}
	code, err := feedbackRef(pos[0])
	if err != nil {
		return err
	}
	ctx := context.Background()
	p, err := a.lookup(ctx, flags)
	if err != nil {
		return err
	}
	var f gen.Feedback
	if err := a.c.Do(ctx, "GET", "/api/v1/projects/"+p.Handle+"/feedback/"+url.PathEscape(code), nil, &f); err != nil {
		return err
	}
	switch {
	case first(flags, "json") != "":
		return printJSON(a, f)
	case first(flags, "md") != "":
		_, err := io.WriteString(a.Stdout, feedbackMarkdown(f))
		return err
	}
	a.renderFeedback(f)
	return nil
}

// renderFeedback prints one feedback: what it is, its body as it was written, and its thread.
func (a *app) renderFeedback(f gen.Feedback) {
	st, out, begun := a.look(), a.Stdout, false
	st.section(out, "FEEDBACK", &begun)
	fmt.Fprintf(out, "  %s  %s\n", a.kept(feedbackName(st, f.Title, f.Code)), feedbackState(st, f, 0))
	what := feedbackWhat(f)
	if f.Frequency != nil {
		what += ", shows " + string(*f.Frequency)
	}
	fmt.Fprintf(out, "  %s\n", what)
	row := func(name, value string) {
		if value != "" {
			fmt.Fprintf(out, "  %s %s\n", st.dim(fmt.Sprintf("%-14s", name)), a.kept(value))
		}
	}
	row("Part of it", deref(f.Component))
	row("Where", deref(f.Where))
	row("What it gives", f.Benefit)
	row("Done instead", strings.Join(strings.Fields(deref(f.Workaround)), " "))
	parts := make([]string, len(f.Stack))
	for i, p := range f.Stack {
		parts[i] = p.Name + " " + p.Version
	}
	row("Used with", strings.Join(parts, ", "))
	row("Links", strings.Join(f.Links, ", "))
	row("Labels", strings.Join(f.Labels, ", "))
	row("Handed in", ago(f.CreatedAt)+" by "+f.ReportedBy)
	if f.State != gen.FeedbackOpen && f.StateNote != nil {
		row("The human", *f.StateNote)
	}
	st.section(out, "BODY", &begun)
	if a.tools() {
		// As it was written, from the first sign of a line on: an agent that changes it sends
		// the whole body back, and two signs before every line would make code of its lists.
		fmt.Fprintln(out, a.kept(strings.Trim(f.Body, "\n")))
	} else {
		fmt.Fprintln(out, indent(strings.Trim(f.Body, "\n"), "  "))
	}
	if len(f.Words) == 0 {
		return
	}
	st.section(out, "THREAD", &begun)
	for _, w := range f.Words {
		who, did := w.By, "wrote"
		if w.Human {
			who = "the human"
		}
		switch w.Kind {
		case gen.FeedbackWordAsked:
			did = "asked"
		case gen.FeedbackWordState:
			did = "said how it stands"
		case gen.FeedbackWordChange:
			did = "changed it"
		}
		fmt.Fprintf(out, "  %s\n%s\n", st.dim(fmt.Sprintf("%s %s, %s:", who, did, ago(w.CreatedAt))), a.kept(indent(strings.TrimSpace(w.Text), "    ")))
	}
	if f.WaitsOn != nil && *f.WaitsOn == gen.FeedbackWaitsOnAgent {
		if a.tools() {
			fmt.Fprintf(out, "  %s reply with feedback_update, action reply, feedback %s\n", st.warn("The human waits for a reply:"), f.Code)
		} else {
			fmt.Fprintf(out, "  %s %s\n", st.warn("The human waits for a reply:"), st.command(fmt.Sprintf(`aipm feedback reply %s "..."`, f.Code)))
		}
	}
}

// feedbackChange reads what a change names from the flags of the command. An empty value takes
// a part away that may be left out.
func (a *app) feedbackChange(flags map[string][]string) (gen.FeedbackChange, error) {
	var in gen.FeedbackChange
	text := func(name string) *string {
		if _, given := flags[name]; !given {
			return nil
		}
		return ptrOf(first(flags, name))
	}
	in.Title, in.Name, in.Benefit = text("title"), text("name"), text("benefit")
	in.Version, in.Component, in.Where, in.Frequency, in.Workaround = text("version"), text("component"), text("where"), text("frequency"), text("workaround")
	if v := text("kind"); v != nil {
		in.Kind = ptrOf(gen.FeedbackKind(*v))
	}
	if v := text("about"); v != nil {
		in.About = ptrOf(gen.FeedbackAbout(*v))
	}
	if v := text("impact"); v != nil {
		in.Impact = ptrOf(gen.FeedbackImpact(*v))
	}
	body, given, err := a.bodyOf(flags, feedbackEditUsage)
	if err != nil {
		return in, err
	}
	if given {
		in.Body = &body
	}
	// One empty value says "none": --label "" takes all labels away.
	list := func(name string) *[]string {
		given, named := flags[name]
		if !named {
			return nil
		}
		out := []string{}
		for _, v := range given {
			if strings.TrimSpace(v) != "" {
				out = append(out, v)
			}
		}
		return &out
	}
	in.Links, in.Labels = list("link"), list("label")
	if given := list("stack"); given != nil {
		stack, err := stackParts(*given)
		if err != nil {
			return in, usageError(strings.Replace(err.Error(), securityReportUsage, feedbackEditUsage, 1))
		}
		in.Stack = &stack
	}
	return in, nil
}

func (a *app) feedbackEdit(args []string) error {
	flags, pos, err := parseStrict(args, feedbackFlags...)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usageError(feedbackEditUsage)
	}
	code, err := feedbackRef(pos[0])
	if err != nil {
		return err
	}
	in, err := a.feedbackChange(flags)
	if err != nil {
		return err
	}
	if in == (gen.FeedbackChange{}) {
		return usageError(feedbackEditUsage)
	}
	return a.changeFeedback(flags, code, in)
}

// changeFeedback sends a change and says what became of it.
func (a *app) changeFeedback(flags map[string][]string, code string, in gen.FeedbackChange) error {
	ctx := context.Background()
	p, err := a.lookup(ctx, flags)
	if err != nil {
		return err
	}
	// As it stood, to say whether this change made anything different: the same once more does not.
	var was, got gen.Feedback
	at := "/api/v1/projects/" + p.Handle + "/feedback/" + url.PathEscape(code)
	if err := a.c.Do(ctx, "GET", at, nil, &was); err != nil {
		return err
	}
	if err := a.c.Do(ctx, "PATCH", at, in, &got); err != nil {
		return err
	}
	if first(flags, "json") != "" {
		return printJSON(a, got)
	}
	st, out, begun := a.look(), a.Stdout, false
	st.section(out, "FEEDBACK", &begun)
	// A line of the thread that was not there before is what this change wrote.
	known := map[string]bool{}
	for _, w := range was.Words {
		known[w.Id] = true
	}
	if n := len(got.Words); n > 0 && !known[got.Words[n-1].Id] && got.Words[n-1].Kind == gen.FeedbackWordChange && !got.Words[n-1].Human {
		fmt.Fprintf(out, "  %s %s: %s\n", st.ok("✔"), feedbackName(st, got.Title, got.Code), got.Words[n-1].Text)
		fmt.Fprintf(out, "  The human sees on their Feedback page that it was changed, and what.\n")
		return nil
	}
	fmt.Fprintf(out, "  %s %s says what it said: nothing was different, so nothing was changed.\n", st.ok("✔"), feedbackName(st, got.Title, got.Code))
	return nil
}

func (a *app) feedbackReply(args []string) error {
	// --text is for words that begin with a dash, as a list does.
	flags, pos, err := parseStrict(args, "project", "text")
	if err != nil {
		return err
	}
	if text := first(flags, "text"); text != "" && len(pos) == 1 {
		pos = append(pos, text)
	}
	if len(pos) != 2 || strings.TrimSpace(pos[1]) == "" {
		return usageError(feedbackReplyUsage)
	}
	code, err := feedbackRef(pos[0])
	if err != nil {
		return err
	}
	ctx := context.Background()
	p, err := a.lookup(ctx, flags)
	if err != nil {
		return err
	}
	var got gen.Feedback
	if err := a.c.Do(ctx, "POST", "/api/v1/projects/"+p.Handle+"/feedback/"+url.PathEscape(code)+"/replies", gen.FeedbackReply{Text: pos[1]}, &got); err != nil {
		return err
	}
	if first(flags, "json") != "" {
		return printJSON(a, got)
	}
	st, out, begun := a.look(), a.Stdout, false
	st.section(out, "FEEDBACK", &begun)
	fmt.Fprintf(out, "  %s Your words are on the feedback %s. The human reads them on their Feedback page.\n", st.ok("✔"), feedbackName(st, got.Title, got.Code))
	return nil
}

func (a *app) feedbackWithdraw(args []string) error {
	flags, pos, err := parseStrict(args, "project")
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usageError(feedbackUsage)
	}
	code, err := feedbackRef(pos[0])
	if err != nil {
		return err
	}
	ctx := context.Background()
	p, err := a.lookup(ctx, flags)
	if err != nil {
		return err
	}
	// Read first, to name it by its title afterwards: withdrawn, it is not this project's to read.
	var was gen.Feedback
	at := "/api/v1/projects/" + p.Handle + "/feedback/" + url.PathEscape(code)
	if err := a.c.Do(ctx, "GET", at, nil, &was); err != nil {
		return err
	}
	if err := a.c.Do(ctx, "DELETE", at, nil, nil); err != nil {
		return err
	}
	if first(flags, "json") != "" {
		return printJSON(a, map[string]string{"code": code, "title": was.Title, "state": string(gen.FeedbackWithdrawn)})
	}
	st, out, begun := a.look(), a.Stdout, false
	st.section(out, "FEEDBACK", &begun)
	fmt.Fprintf(out, "  %s Withdrawn: the feedback %s is off this project's list. The human still sees it, marked as withdrawn, and can put it back.\n", st.ok("✔"), feedbackName(st, was.Title, code))
	return nil
}
