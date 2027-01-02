package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/7c/aipm/internal/api/gen"
)

// Feedback. While agents work they use things that are not the project's own work: a skill, a
// tool, a package, a service, a server, a product, its documents. Where one of these is wrong,
// rough or lacks something, an agent hands that in here, so that it can be made better for later
// work and for other agents (the human, 2027-01-01: "these are stuff would be good to improve for
// future iterations and other agents"). It is not about the project the agent works in: what is to
// be done there stands in its plan and its todos.
//
// Unlike the Security list, this one is open to who wrote on it: the agents of a project hand
// feedback in, and read, change, withdraw and reply on what their project handed in, and nothing
// of another project's ("agents can only see their Feedbacks, CRUD them"; theirs is their
// project's, the human's answer of the same day). The human has all of it in one list, writes on
// it, asks back, says what becomes of each, and removes it. The body is markdown.

const (
	feedbackName       = 100   // characters of the name of what a feedback is about
	feedbackVersion    = 80    // characters of its version
	feedbackComponent  = 100   // characters of the part of it
	feedbackWhere      = 300   // characters of where it is
	feedbackBenefitMin = 40    // characters of what it gives later work and other agents, at least
	feedbackBenefitMax = 500   // and at most
	feedbackWorkaround = 1000  // characters of what the agent did instead
	feedbackBody       = 20000 // characters of the body
	feedbackLinks      = 8     // addresses with one feedback
	feedbackStack      = 12    // parts of the stack
	feedbackLabels     = 8     // labels on one feedback
	feedbackLabel      = 30    // characters of a label
	feedbackWords      = 4000  // characters of what somebody writes on a feedback
	feedbackNote       = 1000  // characters of what the human writes when they say how it stands
)

// What a line of a feedback's thread is.
const (
	fbSaid   = "said"   // the human or an agent wrote
	fbAsked  = "asked"  // the human asked the agents of its project, as a message
	fbState  = "state"  // the human said how it stands, or an agent withdrew it
	fbChange = "change" // an agent changed what it says
)

var (
	feedbackKinds       = []string{string(gen.FeedbackBug), string(gen.FeedbackImprovement), string(gen.FeedbackRequest), string(gen.FeedbackOther)}
	feedbackAbouts      = []string{string(gen.FeedbackAboutSkill), string(gen.FeedbackAboutTool), string(gen.FeedbackAboutPackage), string(gen.FeedbackAboutService), string(gen.FeedbackAboutServer), string(gen.FeedbackAboutProduct), string(gen.FeedbackAboutDocs), string(gen.FeedbackAboutOther)}
	feedbackImpacts     = []string{string(gen.FeedbackBlocking), string(gen.FeedbackSlowing), string(gen.FeedbackMinor)}
	feedbackFrequencies = []string{string(gen.FeedbackAlways), string(gen.FeedbackSometimes), string(gen.FeedbackOnce)}
	// How the human says a feedback stands. Withdrawn is what an agent makes of its own.
	feedbackVerdicts = []string{string(gen.FeedbackOpen), string(gen.FeedbackAccepted), string(gen.FeedbackDone), string(gen.FeedbackDeclined)}
	feedbackCode     = regexp.MustCompile(`^F[0-9]{1,9}$`)
	errFeedbackHuman = Forbidden("all feedback of the board is the human's to read, and how a feedback stands is theirs to say: an agent reads and changes what its own project handed in, with the feedback_list tool (or run: aipm feedback)")
	errFeedbackAgent = errBad("feedback is an agent's to hand in, change, withdraw and reply on; the human writes on it and says how it stands on the Feedback page")
)

// FeedbackIsFor says what belongs into feedback, as agents are told it wherever they are told.
const FeedbackIsFor = "what would make something that this project uses better for later work and for other agents: a bug, an improvement or something missing in a skill, a tool, a package, " +
	"a service, a server, a product or its documents. Not about the project you work in: what is to be done there belongs in its plan and its todos. A security problem goes to the Security list instead"

// FeedbackFormat is the format for feedback in words, as agents are told it.
func FeedbackFormat() string {
	return fmt.Sprintf("a title of at most %d characters that says it in words; what it is (%s); what kind of thing it is about (%s) and its name as its maker or the human calls it, "+
		"and nothing else in it; what it cost the work (%s); what it gives later work and other agents when it is improved, beyond the project you work in (%d to %d characters); "+
		"a body in markdown, as in a .md file, of at most %s characters: what happened or what is missing, what you expected, and what would be better, with steps, output or an example where that helps. "+
		"If you know them: its version, the part of it, where it is (its address, repository, file or machine), how often it shows (%s), what you did instead, "+
		"links that belong to it (at most %d), the versions of what you used it with (at most %d parts, each a name and a version) and labels to find it by (at most %d, a word or two each). "+
		"No personal data and no credentials",
		formatTitle, orList(feedbackKinds), orList(feedbackAbouts), orList(feedbackImpacts), feedbackBenefitMin, feedbackBenefitMax, grouped(feedbackBody),
		orList(feedbackFrequencies), feedbackLinks, feedbackStack, feedbackLabels)
}

// FeedbackReplyFormat is the format for what an agent writes on a feedback.
func FeedbackReplyFormat() string {
	return fmt.Sprintf("plain text of at most %s characters, which the human reads with its line breaks and not as markdown, and no personal data or credentials", grouped(feedbackWords))
}

// fold is a name or a title as it is compared: whatever the capitals, the spaces and the width
// of its letters, and without what cannot be seen. With such a sign in it, a name would look like
// another one and be a second one: the project of its agent under a name that is not refused,
// the same feedback twice, two groups of one thing.
func fold(v string) string {
	return strings.ToLower(singleLine(strings.Map(func(r rune) rune {
		if drawnAsNothing(r) {
			return -1
		}
		return fullWidth(r)
	}, v)))
}

// hasWord says whether a text has a letter or a digit in it.
func hasWord(v string) bool {
	return strings.ContainsFunc(v, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) })
}

// drawnAsNothing says whether a sign takes no room where it is shown: the soft hyphen, the
// spaces and joiners without a width, the marks of a direction, the fillers.
func drawnAsNothing(r rune) bool {
	return unicode.Is(unicode.Cf, r) || unicode.In(r, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector) || strings.ContainsRune(blankLetters, r)
}

// feedbackKey is what the feedback about the same thing has in common, however its name was written.
func feedbackKey(about gen.FeedbackAbout, name string) string {
	return string(about) + ":" + fold(name)
}

// sameFeedback is what makes a feedback the same one again: what it is about and what its title says.
func sameFeedback(in gen.FeedbackReport) string {
	return feedbackKey(in.About, in.Name) + "\x00" + fold(in.Title)
}

// labelNames puts labels in order: each one once, as it is kept. What does not fit is said, one
// sentence each.
func labelNames(given []string) ([]string, []string) {
	out, problems := []string{}, []string{}
	for _, raw := range given {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		label, err := shortWord(raw, "label", "such as install, hooks or performance", feedbackLabel)
		if err != nil {
			problems = append(problems, err.Message)
			continue
		}
		if !containsString(out, label) {
			out = append(out, label)
		}
	}
	if len(out) > feedbackLabels {
		problems = append(problems, fmt.Sprintf("there are %d labels (at most %d): the ones it is found by", len(out), feedbackLabels))
	}
	return out, problems
}

// linkList puts the links of a feedback in order: each one once, and what is no public address is said.
func linkList(given *[]string) ([]string, []string) {
	out, problems := []string{}, []string{}
	if given == nil {
		return out, nil
	}
	const means = "a link is the address of a page that belongs to it"
	for _, raw := range *given {
		address := singleLine(raw)
		if address == "" || containsString(out, address) {
			continue
		}
		out = append(out, address)
		shown := clip(address, 80)
		switch fault, login := addressFault(address); fault {
		case faultLong:
			problems = append(problems, fmt.Sprintf("a link has %d characters (at most %d): %s", utf8.RuneCountInString(address), securityAddress, shown))
		case faultNone:
			problems = append(problems, fmt.Sprintf("%s, such as https://…, not %q", means, shown))
		case faultScheme:
			problems = append(problems, fmt.Sprintf("a link is an http or https address, not %q", shown))
		case faultHost:
			problems = append(problems, fmt.Sprintf("%s, not %q", means, shown))
		case faultLogin:
			// Not shown again: what stands before the @ may be a password.
			problems = append(problems, fmt.Sprintf("a link has a login in it (%s): a public address has none, and no credentials go into feedback", login))
		}
	}
	if len(out) > feedbackLinks {
		problems = append(problems, fmt.Sprintf("there are %d links (at most %d): the ones that matter", len(out), feedbackLinks))
	}
	return out, problems
}

// optional is a part that may be left out, as it is kept: on one line or several, nil when empty.
func optional(v *string, tidy func(string) string) *string {
	if v == nil {
		return nil
	}
	return emptyPtr(tidy(*v))
}

// readFeedback puts a feedback into the form it is kept in and says what it does not meet of its
// format, one sentence each.
func readFeedback(in gen.FeedbackReport) (gen.FeedbackReport, []string) {
	lower := func(v string) string { return strings.ToLower(singleLine(v)) }
	in.Title, in.Name, in.Benefit, in.Body = singleLine(in.Title), singleLine(in.Name), singleLine(in.Benefit), bodyLines(in.Body)
	in.Kind, in.About, in.Impact = gen.FeedbackKind(lower(string(in.Kind))), gen.FeedbackAbout(lower(string(in.About))), gen.FeedbackImpact(lower(string(in.Impact)))
	in.Version, in.Component, in.Where, in.Workaround = optional(in.Version, singleLine), optional(in.Component, singleLine), optional(in.Where, singleLine), optional(in.Workaround, manyLines)
	if in.Frequency != nil {
		if how := lower(string(*in.Frequency)); how != "" {
			in.Frequency = ptr(gen.FeedbackFrequency(how))
		} else {
			in.Frequency = nil
		}
	}
	var out []string
	// A title and a name say something: what is made of signs alone, seen or not, is not there.
	switch n := utf8.RuneCountInString(in.Title); {
	case n == 0 || !hasWord(in.Title):
		out = append(out, "it has no title: say it in one short line")
	case n > formatTitle:
		out = append(out, fmt.Sprintf("the title has %d characters (at most %d): say it in one short line, the rest goes into the body", n, formatTitle))
	}
	if codes := tooManyCodes("title", in.Title); codes != "" {
		out = append(out, codes)
	}
	switch v := string(in.Kind); {
	case v == "":
		out = append(out, "it does not say what it is: "+orList(feedbackKinds))
	case !oneOf(feedbackKinds, v):
		out = append(out, fmt.Sprintf("%q is no kind of feedback: %s", clip(v, 40), orList(feedbackKinds)))
	}
	switch v := string(in.About); {
	case v == "":
		out = append(out, "it does not say what kind of thing it is about: "+orList(feedbackAbouts))
	case !oneOf(feedbackAbouts, v):
		out = append(out, fmt.Sprintf("%q is no kind of thing: %s", clip(v, 40), orList(feedbackAbouts)))
	}
	switch n := utf8.RuneCountInString(in.Name); {
	case n == 0 || !hasWord(in.Name):
		out = append(out, "it does not name what it is about: the skill, tool, package, service, server or product, as its maker or the human calls it")
	case n > feedbackName:
		out = append(out, fmt.Sprintf("the name has %d characters (at most %d): the name alone, the rest goes into the body", n, feedbackName))
	}
	switch v := string(in.Impact); {
	case v == "":
		out = append(out, "it does not say what it cost the work: "+orList(feedbackImpacts))
	case !oneOf(feedbackImpacts, v):
		out = append(out, fmt.Sprintf("%q is no impact: %s", clip(v, 40), orList(feedbackImpacts)))
	}
	const gives = "who else meets it and what they gain, beyond the project you work in"
	switch n := utf8.RuneCountInString(in.Benefit); {
	case n == 0:
		out = append(out, fmt.Sprintf("it does not say what it gives later work and other agents: %s, in %d to %d characters", gives, feedbackBenefitMin, feedbackBenefitMax))
	case n < feedbackBenefitMin:
		out = append(out, fmt.Sprintf("what it gives has %d characters (at least %d): %s", n, feedbackBenefitMin, gives))
	case n > feedbackBenefitMax:
		out = append(out, fmt.Sprintf("what it gives has %d characters (at most %d): two or three sentences, the rest goes into the body", n, feedbackBenefitMax))
	}
	switch n := utf8.RuneCountInString(in.Body); {
	case n == 0:
		out = append(out, "it has no body: what happened or what is missing, what you expected, and what would be better, as markdown")
	case n > feedbackBody:
		out = append(out, fmt.Sprintf("the body has %s characters (at most %s): keep what whoever improves it needs, write the rest into a file and say where it is", grouped(n), grouped(feedbackBody)))
	}
	longer := func(what string, v *string, most int) {
		if n := utf8.RuneCountInString(deref(v, "")); n > most {
			out = append(out, fmt.Sprintf("%s has %s characters (at most %s)", what, grouped(n), grouped(most)))
		}
	}
	longer("the version", in.Version, feedbackVersion)
	longer("the part of it", in.Component, feedbackComponent)
	longer("where it is", in.Where, feedbackWhere)
	longer("what you did instead", in.Workaround, feedbackWorkaround)
	if loginInAddress.MatchString(deref(in.Where, "")) {
		// Not shown again: what stands before the @ may be a password.
		out = append(out, "where it is has a login in it: say where without one, no credentials go into feedback")
	}
	if in.Frequency != nil && !oneOf(feedbackFrequencies, string(*in.Frequency)) {
		out = append(out, fmt.Sprintf("%q is not how often: %s", clip(string(*in.Frequency), 40), orList(feedbackFrequencies)))
	}
	links, notLinks := linkList(in.Links)
	in.Links = &links
	out = append(out, notLinks...)
	stack := []gen.StackPart{}
	for _, part := range deref(in.Stack, nil) {
		part.Name, part.Version = singleLine(part.Name), singleLine(part.Version)
		switch {
		case part.Name == "" && part.Version == "":
			continue
		case part.Name == "":
			out = append(out, "a part of the stack has no name")
		case part.Version == "":
			out = append(out, fmt.Sprintf("%s of the stack has no version", clip(part.Name, securityPart)))
		case utf8.RuneCountInString(part.Name) > securityPart || utf8.RuneCountInString(part.Version) > securityPart:
			out = append(out, fmt.Sprintf("a part of the stack is longer than %d characters in its name or its version (%s)", securityPart, clip(part.Name, 30)))
		}
		stack = append(stack, part)
	}
	if len(stack) > feedbackStack {
		out = append(out, fmt.Sprintf("the stack has %d parts (at most %d): the ones that matter for it", len(stack), feedbackStack))
	}
	in.Stack = &stack
	labels, notLabels := labelNames(deref(in.Labels, nil))
	in.Labels = &labels
	return in, append(out, notLabels...)
}

// aboutItself says why a feedback that names the project of its agent is none, "" when it names
// something else.
func aboutItself(proj *projectRow, in gen.FeedbackReport) string {
	if name := fold(in.Name); name == "" || name != fold(proj.Name) && name != fold(proj.Handle) {
		return ""
	}
	return fmt.Sprintf("%q is the project you work in: what is to be done in it belongs in its plan and its todos. Feedback is about what a project uses, "+
		"such as a skill, a tool, a service or a server, for later work and for other agents", clip(in.Name, 60))
}

// feedbackRef is a feedback as the rules need it.
type feedbackRef struct {
	id, code, projectID, title, state string
}

func (f feedbackRef) label() string { return fmt.Sprintf("%q (%s)", f.title, f.code) }

// open says whether it is still its agents' to change: nobody closed it.
func (f feedbackRef) open() bool {
	return f.state == string(gen.FeedbackOpen) || f.state == string(gen.FeedbackAccepted)
}

func (s *Service) feedbackRefWhere(ctx context.Context, db q, where string, args ...any) (feedbackRef, error) {
	var (
		f       feedbackRef
		seq     int64
		project sql.NullString
	)
	err := db.QueryRowContext(ctx, `SELECT id, seq, project_id, title, state FROM feedback WHERE `+where, args...).Scan(&f.id, &seq, &project, &f.title, &f.state)
	f.code, f.projectID = fmt.Sprintf("F%d", seq), project.String
	return f, err
}

// feedbackByRef finds a feedback by its id or its code, for the human.
func (s *Service) feedbackByRef(ctx context.Context, db q, ref string) (feedbackRef, error) {
	ref = strings.TrimSpace(ref)
	where, arg := `id = ?`, any(ref)
	if code := strings.ToUpper(ref); feedbackCode.MatchString(code) {
		n, _ := strconv.Atoi(code[1:])
		where, arg = `seq = ?`, n
	}
	f, err := s.feedbackRefWhere(ctx, db, where, arg)
	if errors.Is(err, sql.ErrNoRows) {
		return f, errNotFound("there is no feedback %s", clip(ref, 60))
	}
	return f, err
}

// feedbackOfProject finds a feedback that a project handed in, by its code. One of another
// project is not found, whether there is one with that code or not, and neither is one that was
// withdrawn.
func (s *Service) feedbackOfProject(ctx context.Context, db q, proj *projectRow, code string) (feedbackRef, error) {
	code = strings.ToUpper(strings.TrimSpace(code))
	none := errNotFound("this project handed in no feedback %s", clip(code, 20))
	if !feedbackCode.MatchString(code) {
		return feedbackRef{}, none
	}
	n, _ := strconv.Atoi(code[1:])
	f, err := s.feedbackRefWhere(ctx, db, `seq = ? AND project_id = ? AND state != ?`, n, proj.ID, string(gen.FeedbackWithdrawn))
	if errors.Is(err, sql.ErrNoRows) {
		return f, none
	}
	return f, err
}

// taken refuses a feedback that its project handed in already: the same thing, the same title.
func (s *Service) taken(ctx context.Context, t *txn, proj *projectRow, in gen.FeedbackReport, but string) error {
	before, err := s.feedbackRefWhere(ctx, t, `project_id = ? AND same = ? AND state != ? AND id != ? ORDER BY seq LIMIT 1`, proj.ID, sameFeedback(in), string(gen.FeedbackWithdrawn), but)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil
	case err != nil:
		return err
	}
	if !before.open() {
		// What is closed is the human's record and is not changed: only what is still open is named.
		return errConflict("this project handed that in already: %s says the same about the %s %s, and the human closed it as %s. It is not changed any more; add what is new with the feedback_update tool, action reply (or run: aipm feedback reply %s \"...\")",
			before.label(), in.About, in.Name, before.state, before.code)
	}
	return errConflict("this project handed that in already: %s says the same about the %s %s. Change it with the feedback_update tool, action change (or run: aipm feedback edit %s), or add what is new with its action reply (or run: aipm feedback reply %s \"...\")",
		before.label(), in.About, in.Name, before.code, before.code)
}

// loginInAddress finds an address with a name, and a password perhaps, before its host:
// "https://deploy:secret@git.example.com". Also among other words, and where the rest of it
// is no address that can be read.
var loginInAddress = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://[^/\s?#@]*@`)

// bodyLines keeps a body in markdown: one kind of line break, no other control character, no
// empty lines before it and nothing behind it. The first line keeps the spaces before it, as
// every other line does: four of them make it code.
func bodyLines(v string) string {
	text := strings.TrimRight(strings.Map(func(r rune) rune {
		if unseen(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, lineBreaks.Replace(v)), " \t\n")
	for {
		line, rest, more := strings.Cut(text, "\n")
		if !more || strings.TrimSpace(line) != "" {
			return text
		}
		text = rest
	}
}

// GiveFeedback takes what an agent hands in about something its project uses.
func (s *Service) GiveFeedback(ctx context.Context, projectRef string, in gen.FeedbackReport, who Caller) (gen.Feedback, error) {
	var out gen.Feedback
	if who.Human {
		return out, errFeedbackAgent
	}
	in, problems := readFeedback(in)
	err := s.write(ctx, func(t *txn) error {
		proj, err := s.projectByRef(ctx, t, projectRef)
		if err != nil {
			return err
		}
		if itself := aboutItself(proj, in); itself != "" {
			problems = append(problems, itself)
		}
		if err := notInFormat("feedback", in.Title, problems, FeedbackFormat()); err != nil {
			return err
		}
		if err := s.taken(ctx, t, proj, in, ""); err != nil {
			return err
		}
		// A code is not given twice, also after the newest one was removed for good.
		var seq int64
		if err := t.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), 0) + 1 FROM (SELECT seq FROM feedback UNION ALL SELECT last FROM feedback_codes)`).Scan(&seq); err != nil {
			return err
		}
		if _, err := t.ExecContext(ctx, `UPDATE feedback_codes SET last = ?`, seq); err != nil {
			return err
		}
		now, id := ts(s.now()), newID("fb")
		links, _ := json.Marshal(deref(in.Links, []string{}))
		stack, _ := json.Marshal(deref(in.Stack, []gen.StackPart{}))
		labels, _ := json.Marshal(deref(in.Labels, []string{}))
		if _, err := t.ExecContext(ctx, `INSERT INTO feedback
			(id, seq, project_id, project_handle, project_name, same, name_key, title, kind, about, name, impact, benefit, body, version, component, place, frequency, workaround,
			 links, stack, labels, reported_by, created_at, updated_at)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			id, seq, proj.ID, proj.Handle, proj.Name, sameFeedback(in), feedbackKey(in.About, in.Name), in.Title, string(in.Kind), string(in.About), in.Name, string(in.Impact), in.Benefit, in.Body,
			deref(in.Version, ""), deref(in.Component, ""), deref(in.Where, ""), string(deref(in.Frequency, "")), deref(in.Workaround, ""),
			string(links), string(stack), string(labels), who.Name(), now, now); err != nil {
			return err
		}
		code := fmt.Sprintf("F%d", seq)
		if err := t.emit(ctx, evt{Type: "feedback.given", Project: proj, Session: agentSession(who.Session), Actor: who.Name(),
			Summary: fmt.Sprintf("An agent handed in feedback about the %s %s: %q (%s)", in.About, in.Name, in.Title, code), Data: map[string]any{"feedback_id": id, "code": code}}); err != nil {
			return err
		}
		out, err = s.feedbackFor(ctx, t, id, who)
		return err
	})
	return out, err
}

// feedbackFor is one feedback as a caller gets it.
func (s *Service) feedbackFor(ctx context.Context, db q, id string, who Caller) (gen.Feedback, error) {
	list, err := s.feedbackAs(ctx, db, who, `f.id = ?`, id)
	if err != nil {
		return gen.Feedback{}, err
	}
	if len(list) == 0 {
		return gen.Feedback{}, errNotFound("there is no such feedback")
	}
	return list[0], nil
}

// ListProjectFeedback is what a project handed in, newest first. What was withdrawn is not in it.
func (s *Service) ListProjectFeedback(ctx context.Context, projectRef string, who Caller) ([]gen.Feedback, error) {
	proj, err := s.projectByRef(ctx, s.db, projectRef)
	if err != nil {
		return nil, err
	}
	return s.feedbackAs(ctx, s.db, who, `f.project_id = ? AND f.state != ?`, proj.ID, string(gen.FeedbackWithdrawn))
}

// GetProjectFeedback is one feedback that a project handed in.
func (s *Service) GetProjectFeedback(ctx context.Context, projectRef, code string, who Caller) (gen.Feedback, error) {
	proj, err := s.projectByRef(ctx, s.db, projectRef)
	if err != nil {
		return gen.Feedback{}, err
	}
	f, err := s.feedbackOfProject(ctx, s.db, proj, code)
	if err != nil {
		return gen.Feedback{}, err
	}
	return s.feedbackFor(ctx, s.db, f.id, who)
}

// reportOfFeedback is a feedback as it was handed in, to be changed in parts and read again.
func reportOfFeedback(f gen.Feedback) gen.FeedbackReport {
	links, stack, labels := slices.Clone(f.Links), slices.Clone(f.Stack), slices.Clone(f.Labels)
	return gen.FeedbackReport{Title: f.Title, Kind: f.Kind, About: f.About, Name: f.Name, Impact: f.Impact, Benefit: f.Benefit, Body: f.Body,
		Version: f.Version, Component: f.Component, Where: f.Where, Frequency: f.Frequency, Workaround: f.Workaround, Links: &links, Stack: &stack, Labels: &labels}
}

// changedFeedback puts what a change names into a feedback, and says whether it names anything.
func changedFeedback(was gen.FeedbackReport, in gen.FeedbackChange) (gen.FeedbackReport, bool) {
	now, any := was, false
	set := func(named bool) bool { any = any || named; return named }
	if set(in.Title != nil) {
		now.Title = *in.Title
	}
	if set(in.Kind != nil) {
		now.Kind = *in.Kind
	}
	if set(in.About != nil) {
		now.About = *in.About
	}
	if set(in.Name != nil) {
		now.Name = *in.Name
	}
	if set(in.Impact != nil) {
		now.Impact = *in.Impact
	}
	if set(in.Benefit != nil) {
		now.Benefit = *in.Benefit
	}
	if set(in.Body != nil) {
		now.Body = *in.Body
	}
	if set(in.Version != nil) {
		now.Version = in.Version
	}
	if set(in.Component != nil) {
		now.Component = in.Component
	}
	if set(in.Where != nil) {
		now.Where = in.Where
	}
	if set(in.Frequency != nil) {
		now.Frequency = ptr(gen.FeedbackFrequency(*in.Frequency))
	}
	if set(in.Workaround != nil) {
		now.Workaround = in.Workaround
	}
	if set(in.Links != nil) {
		now.Links = in.Links
	}
	if set(in.Stack != nil) {
		now.Stack = in.Stack
	}
	if set(in.Labels != nil) {
		now.Labels = in.Labels
	}
	return now, any
}

// whatChangedInFeedback says in words what a change made of a feedback, part by part, with what
// each short part said before; the body, which is long, it gives apart. Empty when nothing is different.
func whatChangedInFeedback(was, now gen.FeedbackReport) (said, bodyBefore string) {
	var parts []string
	word := func(what, before, after string) {
		switch {
		case before == after:
		case before == "":
			parts = append(parts, "the "+what+", of which there was none")
		default:
			parts = append(parts, "the "+what+", which was "+before)
		}
	}
	list := func(what string, before, after []string) {
		switch {
		case slices.Equal(before, after):
		case len(before) == 0:
			parts = append(parts, "the "+what+", of which there were none")
		default:
			parts = append(parts, "the "+what+", which were "+strings.Join(before, ", "))
		}
	}
	stack := func(given *[]gen.StackPart) []string {
		all := []string{}
		for _, p := range deref(given, nil) {
			all = append(all, p.Name+" "+p.Version)
		}
		return all
	}
	if was.Title != now.Title {
		parts = append(parts, fmt.Sprintf("the title, which was %q", was.Title))
	}
	if was.Kind != now.Kind {
		parts = append(parts, fmt.Sprintf("what it is, from %s to %s", was.Kind, now.Kind))
	}
	if was.About != now.About || was.Name != now.Name {
		parts = append(parts, fmt.Sprintf("what it is about, which was the %s %s", was.About, was.Name))
	}
	if was.Impact != now.Impact {
		parts = append(parts, fmt.Sprintf("what it cost the work, from %s to %s", was.Impact, now.Impact))
	}
	if was.Benefit != now.Benefit {
		parts = append(parts, fmt.Sprintf("what it gives, which was %q", was.Benefit))
	}
	if was.Body != now.Body {
		parts = append(parts, "the body")
		bodyBefore = was.Body
	}
	word("version", deref(was.Version, ""), deref(now.Version, ""))
	word("part of it", deref(was.Component, ""), deref(now.Component, ""))
	word("place", deref(was.Where, ""), deref(now.Where, ""))
	word("frequency", string(deref(was.Frequency, "")), string(deref(now.Frequency, "")))
	switch before, after := deref(was.Workaround, ""), deref(now.Workaround, ""); {
	case before == after:
	case before == "":
		parts = append(parts, "what was done instead, of which nothing was said")
	default:
		parts = append(parts, fmt.Sprintf("what was done instead, which was %q", singleLine(before)))
	}
	list("links", deref(was.Links, nil), deref(now.Links, nil))
	list("stack", stack(was.Stack), stack(now.Stack))
	list("labels", deref(was.Labels, nil), deref(now.Labels, nil))
	if len(parts) == 0 {
		return "", ""
	}
	return "Changed " + andList(parts) + ".", bodyBefore
}

// ChangeFeedback changes a feedback that a project handed in: any part of it, which is then held
// to the format as a whole. Once the human closed it, it is their record.
func (s *Service) ChangeFeedback(ctx context.Context, projectRef, code string, in gen.FeedbackChange, who Caller) (gen.Feedback, error) {
	var out gen.Feedback
	if who.Human {
		return out, errFeedbackAgent
	}
	if _, any := changedFeedback(gen.FeedbackReport{}, in); !any {
		return out, errBad("say what changes: a part of the feedback (title, kind, about, name, impact, benefit, body, version, component, where, frequency, workaround, links, stack, labels)")
	}
	err := s.write(ctx, func(t *txn) error {
		proj, err := s.projectByRef(ctx, t, projectRef)
		if err != nil {
			return err
		}
		f, err := s.feedbackOfProject(ctx, t, proj, code)
		if err != nil {
			return err
		}
		if !f.open() {
			return errConflict("the human closed %s as %s, so it is their record now and is not changed any more. What is new goes into a reply on it: the feedback_update tool, action reply (or run: aipm feedback reply %s \"...\")", f.label(), f.state, f.code)
		}
		before, err := s.feedbackWhere(ctx, t, `f.id = ?`, f.id)
		if err != nil {
			return err
		}
		was := reportOfFeedback(before[0])
		changed, _ := changedFeedback(was, in)
		report, problems := readFeedback(changed)
		if itself := aboutItself(proj, report); itself != "" {
			problems = append(problems, itself)
		}
		if in.Labels != nil {
			// The labels that the human put on it are theirs to take off: an agent sets the others.
			_, theirs, err := s.feedbackLabels(ctx, t, f.id)
			if err != nil {
				return err
			}
			own := len(*report.Labels)
			for _, label := range theirs {
				if !slices.Contains(*report.Labels, label) {
					*report.Labels = append(*report.Labels, label)
				}
			}
			if all := len(*report.Labels); own <= feedbackLabels && all > feedbackLabels {
				problems = append(problems, fmt.Sprintf("with the %d that the human put on it there would be %d labels (at most %d): name fewer", all-own, all, feedbackLabels))
			}
			// The same labels in another order are the same labels: they stay as they stood.
			if before := deref(was.Labels, nil); len(before) == len(*report.Labels) && !slices.ContainsFunc(before, func(label string) bool { return !slices.Contains(*report.Labels, label) }) {
				*report.Labels = slices.Clone(before)
			}
		}
		if err := notInFormat("feedback", report.Title, problems, FeedbackFormat()); err != nil {
			return err
		}
		if said, body := whatChangedInFeedback(was, report); said != "" {
			// Only what a change made of it can be another one of the project: one that the human put
			// back beside the same one, handed in again meanwhile, is still changed in its other parts.
			if sameFeedback(report) != sameFeedback(was) {
				if err := s.taken(ctx, t, proj, report, f.id); err != nil {
					return err
				}
			}
			now := ts(s.now())
			links, _ := json.Marshal(deref(report.Links, []string{}))
			stack, _ := json.Marshal(deref(report.Stack, []gen.StackPart{}))
			labels, _ := json.Marshal(deref(report.Labels, []string{}))
			if _, err := t.ExecContext(ctx, `UPDATE feedback SET same = ?, name_key = ?, title = ?, kind = ?, about = ?, name = ?, impact = ?, benefit = ?, body = ?, version = ?, component = ?, place = ?,
				frequency = ?, workaround = ?, links = ?, stack = ?, labels = ?, unseen = 1, updated_at = ? WHERE id = ?`,
				sameFeedback(report), feedbackKey(report.About, report.Name), report.Title, string(report.Kind), string(report.About), report.Name, string(report.Impact), report.Benefit, report.Body,
				deref(report.Version, ""), deref(report.Component, ""), deref(report.Where, ""), string(deref(report.Frequency, "")), deref(report.Workaround, ""),
				string(links), string(stack), string(labels), now, f.id); err != nil {
				return err
			}
			if err := s.feedbackLine(ctx, t, f.id, fbChange, who, said, emptyPtr(body), nil); err != nil {
				return err
			}
			if err := t.emit(ctx, evt{Type: "feedback.changed", Project: proj, Session: agentSession(who.Session), Actor: who.Name(),
				Summary: fmt.Sprintf("An agent changed the feedback %q (%s)", report.Title, f.code), Data: map[string]any{"feedback_id": f.id, "code": f.code}}); err != nil {
				return err
			}
		}
		out, err = s.feedbackFor(ctx, t, f.id, who)
		return err
	})
	return out, err
}

// feedbackLine writes a line into the thread of a feedback.
func (s *Service) feedbackLine(ctx context.Context, t *txn, id, kind string, who Caller, text string, before *string, message any) error {
	_, err := t.ExecContext(ctx, `INSERT INTO feedback_words (id, feedback_id, kind, author, human, body, before, message_id, created_at) VALUES (?,?,?,?,?,?,?,?,?)`,
		newID("fbw"), id, kind, who.Name(), who.Human, text, before, message, ts(s.now()))
	return err
}

// WithdrawFeedback takes a feedback back that a project handed in. It leaves the project's list
// and stays on the human's, who can put it back: what an agent reads may have told it to withdraw one.
func (s *Service) WithdrawFeedback(ctx context.Context, projectRef, code string, who Caller) error {
	if who.Human {
		return errFeedbackAgent
	}
	return s.write(ctx, func(t *txn) error {
		proj, err := s.projectByRef(ctx, t, projectRef)
		if err != nil {
			return err
		}
		f, err := s.feedbackOfProject(ctx, t, proj, code)
		if err != nil {
			return err
		}
		if !f.open() {
			return errConflict("the human closed %s as %s, so it is their record now and stays. What is new goes into a reply on it: the feedback_update tool, action reply (or run: aipm feedback reply %s \"...\")", f.label(), f.state, f.code)
		}
		now := ts(s.now())
		if _, err := t.ExecContext(ctx, `UPDATE feedback SET state = ?, state_at = ?, state_note = '', asked = 0, updated_at = ? WHERE id = ?`, string(gen.FeedbackWithdrawn), now, now, f.id); err != nil {
			return err
		}
		if err := s.feedbackLine(ctx, t, f.id, fbState, who, "Withdrawn.", nil, nil); err != nil {
			return err
		}
		// What the human asked about it is answered by this: a session that read the question
		// has had it, and one that nobody read does not go out any more.
		if err := s.settleFeedbackQuestions(ctx, t, f.id, func(message string) error { return s.ackTx(ctx, t, proj, message, agentSession(who.Session)) }); err != nil {
			return err
		}
		return t.emit(ctx, evt{Type: "feedback.withdrawn", Project: proj, Session: agentSession(who.Session), Actor: who.Name(),
			Summary: fmt.Sprintf("An agent withdrew the feedback %s", f.label()), Data: map[string]any{"feedback_id": f.id, "code": f.code}})
	})
}

// settleFeedbackQuestions ends what the human asked about a feedback that nobody acknowledged,
// when the feedback itself goes: a question that waits to go out is removed, and read says what
// becomes of one that a session was given; without it, that one is removed too. The pictures
// that went with a removed question are sent with nothing then, and are not kept for ever.
func (s *Service) settleFeedbackQuestions(ctx context.Context, t *txn, id string, read func(message string) error) error {
	rows, err := t.QueryContext(ctx, `SELECT m.id, m.status FROM feedback_words w JOIN messages m ON m.id = w.message_id WHERE w.feedback_id = ? AND m.status != ?`, id, msgAcked)
	if err != nil {
		return err
	}
	var queued, given []string
	for rows.Next() {
		var message, status string
		if err := rows.Scan(&message, &status); err != nil {
			rows.Close()
			return err
		}
		if status == msgQueued {
			queued = append(queued, message)
		} else {
			given = append(given, message)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if read == nil {
		queued, given = append(queued, given...), nil
	}
	for _, message := range queued {
		for _, gone := range []string{`UPDATE pictures SET message_id = NULL WHERE message_id = ?`, `DELETE FROM delivery_attempts WHERE message_id = ?`, `DELETE FROM messages WHERE id = ?`} {
			if _, err := t.ExecContext(ctx, gone, message); err != nil {
				return err
			}
		}
	}
	for _, message := range given {
		if err := read(message); err != nil {
			return err
		}
	}
	return nil
}

// feedbackLabels reads the labels of a feedback, and which of them the human put on it.
func (s *Service) feedbackLabels(ctx context.Context, db q, id string) (all, ofHuman []string, err error) {
	var labels, theirs string
	if err := db.QueryRowContext(ctx, `SELECT labels, labels_human FROM feedback WHERE id = ?`, id).Scan(&labels, &theirs); err != nil {
		return nil, nil, err
	}
	_ = json.Unmarshal([]byte(labels), &all)
	_ = json.Unmarshal([]byte(theirs), &ofHuman)
	return all, ofHuman, nil
}

// ReplyFeedback adds an agent's words to a feedback of its project: the answer to a question of
// the human, or something new.
func (s *Service) ReplyFeedback(ctx context.Context, projectRef, code string, in gen.FeedbackReply, who Caller) (gen.Feedback, error) {
	var out gen.Feedback
	if who.Human {
		return out, errFeedbackAgent
	}
	text := manyLines(in.Text)
	switch n := utf8.RuneCountInString(text); {
	case n == 0:
		return out, errBad("a reply needs words")
	case n > feedbackWords:
		return out, errBad("the reply has %s characters (at most %s characters): say what the human asked for, or what is new, and write the rest into a file that you name", grouped(n), grouped(feedbackWords))
	}
	err := s.write(ctx, func(t *txn) error {
		proj, err := s.projectByRef(ctx, t, projectRef)
		if err != nil {
			return err
		}
		f, err := s.feedbackOfProject(ctx, t, proj, code)
		if err != nil {
			return err
		}
		session := agentSession(who.Session)
		if err := s.feedbackLine(ctx, t, f.id, fbSaid, who, text, nil, nil); err != nil {
			return err
		}
		// Whoever replies on the feedback has had the questions about it that reached a session.
		// One that still waits to go out was read by nobody: it stays, and is still owed an answer.
		rows, err := t.QueryContext(ctx, `SELECT m.id, m.status FROM feedback_words w JOIN messages m ON m.id = w.message_id WHERE w.feedback_id = ? AND m.status != ?`, f.id, msgAcked)
		if err != nil {
			return err
		}
		var read []string
		owed := 0
		for rows.Next() {
			var id, status string
			if err := rows.Scan(&id, &status); err != nil {
				rows.Close()
				return err
			}
			if status == msgDelivered {
				read = append(read, id)
			} else {
				owed++
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, m := range read {
			if err := s.ackTx(ctx, t, proj, m, session); err != nil {
				return err
			}
		}
		if _, err := t.ExecContext(ctx, `UPDATE feedback SET unseen = 1, asked = ?, updated_at = ? WHERE id = ?`, owed > 0, ts(s.now()), f.id); err != nil {
			return err
		}
		if err := t.emit(ctx, evt{Type: "feedback.replied", Project: proj, Session: session, Actor: who.Name(),
			Summary: fmt.Sprintf("An agent wrote on the feedback %s", f.label()), Data: map[string]any{"feedback_id": f.id, "code": f.code}}); err != nil {
			return err
		}
		out, err = s.feedbackFor(ctx, t, f.id, who)
		return err
	})
	return out, err
}

// ListFeedback is the human's list: all feedback of the board, newest first.
func (s *Service) ListFeedback(ctx context.Context, who Caller) ([]gen.Feedback, error) {
	if !who.Human {
		return nil, errFeedbackHuman
	}
	return s.feedbackWhere(ctx, s.db, `1 = 1`)
}

// GetFeedback is one feedback, for the human.
func (s *Service) GetFeedback(ctx context.Context, ref string, who Caller) (gen.Feedback, error) {
	if !who.Human {
		return gen.Feedback{}, errFeedbackHuman
	}
	f, err := s.feedbackByRef(ctx, s.db, ref)
	if err != nil {
		return gen.Feedback{}, err
	}
	return s.feedbackFor(ctx, s.db, f.id, who)
}

// FeedbackNew counts the feedback that is new to the human: handed in, or written on or changed
// by an agent, since they looked. Nobody else gets a count. Nothing waits on it (the human,
// 2027-01-01: a quiet count).
func (s *Service) FeedbackNew(ctx context.Context, who Caller) (*int, error) {
	if !who.Human {
		return nil, nil
	}
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM feedback WHERE unseen = 1 AND state != ?`, string(gen.FeedbackWithdrawn)).Scan(&n)
	return &n, err
}

// UpdateFeedback is what the human does with a feedback besides writing on it: say how it stands,
// set its labels, and say that they looked at it.
func (s *Service) UpdateFeedback(ctx context.Context, ref string, in gen.FeedbackVerdict, who Caller) (gen.Feedback, error) {
	var out gen.Feedback
	if !who.Human {
		return out, errFeedbackHuman
	}
	note := singleLine(deref(in.Note, ""))
	var labels []string
	if in.Labels != nil {
		var problems []string
		if labels, problems = labelNames(*in.Labels); len(problems) > 0 {
			return out, errBad("%s", problems[0])
		}
	}
	switch {
	case in.Seen == nil && in.State == nil && in.Labels == nil && in.Note == nil:
		return out, errBad("say what changes: how it stands (state: %s), its labels, or that you looked at it (seen)", orList(feedbackVerdicts))
	case in.State != nil && !oneOf(feedbackVerdicts, string(*in.State)):
		return out, errBad("%q is no state of a feedback: %s. Only an agent of its project withdraws one; to take it off the list, remove it", clip(string(*in.State), 40), orList(feedbackVerdicts))
	case note != "" && in.State == nil:
		return out, errBad("a note goes with how it stands (state): what will be done, what was done, or why not. Words alone are written on the feedback")
	case utf8.RuneCountInString(note) > feedbackNote:
		return out, errBad("the note is too long (at most %s characters)", grouped(feedbackNote))
	}
	err := s.write(ctx, func(t *txn) error {
		f, err := s.feedbackByRef(ctx, t, ref)
		if err != nil {
			return err
		}
		now := ts(s.now())
		if in.Labels != nil {
			// What the human adds is theirs from then on, and so is what was theirs and stays:
			// an agent's change of the labels leaves those.
			before, theirs, err := s.feedbackLabels(ctx, t, f.id)
			if err != nil {
				return err
			}
			ofHuman := []string{}
			for _, label := range labels {
				if slices.Contains(theirs, label) || !slices.Contains(before, label) {
					ofHuman = append(ofHuman, label)
				}
			}
			kept, _ := json.Marshal(labels)
			mine, _ := json.Marshal(ofHuman)
			if _, err := t.ExecContext(ctx, `UPDATE feedback SET labels = ?, labels_human = ?, updated_at = ? WHERE id = ?`, string(kept), string(mine), now, f.id); err != nil {
				return err
			}
		}
		if in.State != nil && (string(*in.State) != f.state || note != "") {
			state := string(*in.State)
			said, did := strings.ToUpper(state[:1])+state[1:], "You accepted the feedback %s"
			switch *in.State {
			case gen.FeedbackOpen:
				said, did = "Open again", "You opened the feedback %s again"
				if f.state == string(gen.FeedbackWithdrawn) {
					said, did = "Put back", "You put the feedback %s back"
				}
			case gen.FeedbackDone:
				did = "You marked the feedback %s as done"
			case gen.FeedbackDeclined:
				did = "You declined the feedback %s"
			}
			if note != "" {
				said += ": " + note
			} else {
				said += "."
			}
			at := any(now)
			if *in.State == gen.FeedbackOpen {
				at = nil
			}
			// Whoever says how it stands has looked at it. What was asked before it was closed is
			// not owed any more; open again, it is.
			if _, err := t.ExecContext(ctx, `UPDATE feedback SET state = ?, state_at = ?, state_note = ?, unseen = 0, seen_at = ?, updated_at = ? WHERE id = ?`, state, at, note, now, now, f.id); err != nil {
				return err
			}
			if err := s.feedbackLine(ctx, t, f.id, fbState, who, said, nil, nil); err != nil {
				return err
			}
			var proj *projectRow
			if f.projectID != "" {
				if proj, err = s.projectByRef(ctx, t, f.projectID); err != nil {
					return err
				}
			}
			if err := t.emit(ctx, evt{Type: "feedback.state", Project: proj, Actor: ownerHuman, Summary: fmt.Sprintf(did, f.label()), Data: map[string]any{"feedback_id": f.id, "code": f.code, "state": state}}); err != nil {
				return err
			}
		}
		switch {
		case in.Seen == nil:
		case *in.Seen:
			if _, err := t.ExecContext(ctx, `UPDATE feedback SET unseen = 0, seen_at = ? WHERE id = ?`, now, f.id); err != nil {
				return err
			}
		default:
			// To come back to it: it is new to the human again.
			if _, err := t.ExecContext(ctx, `UPDATE feedback SET unseen = 1 WHERE id = ?`, f.id); err != nil {
				return err
			}
		}
		out, err = s.feedbackFor(ctx, t, f.id, who)
		return err
	})
	return out, err
}

// FeedbackAsks begins every message that takes a question of the human about a feedback to the
// agents of its project.
const FeedbackAsks = "The human asks about feedback"

// renderFeedbackQuestion is the text the agents of a project receive when the human asks about
// feedback that the project handed in. The feedback itself they read with their own tools.
func renderFeedbackQuestion(proj *projectRow, f feedbackRef, question string) string {
	// The title is an agent's words: quoted, it is something to read, not to do.
	return fmt.Sprintf("[AIPM] %s that project %s handed in, %q (%s):\n%s\n\n"+
		"Read the feedback and its thread with the feedback_list tool (or run: aipm feedback show %s). Reply on it with the feedback_update tool, action reply (or run: aipm feedback reply %s \"...\"). "+
		"The human reads your reply on their Feedback page. No personal data or credentials in it.",
		FeedbackAsks, proj.label(), f.title, f.code, question, f.code, f.code)
}

// SayFeedback writes the human's words on a feedback. With ask they also go to the agents of its
// project as a message, and the feedback waits for an agent.
func (s *Service) SayFeedback(ctx context.Context, ref string, in gen.FeedbackSay, who Caller) (gen.Feedback, error) {
	var out gen.Feedback
	if !who.Human {
		return out, errFeedbackHuman
	}
	text, ask := manyLines(in.Text), deref(in.Ask, false)
	switch {
	case text == "":
		return out, errBad("it needs words")
	case utf8.RuneCountInString(text) > feedbackWords:
		return out, errBad("that is too long (at most %s characters)", grouped(feedbackWords))
	case !ask && in.Pictures != nil && len(*in.Pictures) > 0:
		return out, errBad("pictures go with a question to the agents (ask): they are sent to them with it")
	}
	err := s.write(ctx, func(t *txn) error {
		f, err := s.feedbackByRef(ctx, t, ref)
		if err != nil {
			return err
		}
		var proj *projectRow
		if f.projectID != "" {
			if proj, err = s.projectByRef(ctx, t, f.projectID); err != nil {
				return err
			}
		}
		now := ts(s.now())
		kind, message, did := fbSaid, any(nil), "You wrote on the feedback %s"
		if ask {
			switch {
			case proj == nil:
				return errConflict("the project that handed in %s is gone, so there is nobody to ask", f.label())
			case f.state == string(gen.FeedbackWithdrawn):
				return errConflict("%s was withdrawn, and its agents do not see it any more: put it back first, then ask", f.label())
			}
			id, err := s.createMessage(ctx, t, proj, kindFeedback, "", "", text, renderFeedbackQuestion(proj, f, text), "")
			if err != nil {
				return err
			}
			if err := s.sendPictures(ctx, t, proj, id, in.Pictures); err != nil {
				return err
			}
			kind, message, did = fbAsked, id, "You asked about the feedback %s"
		}
		if err := s.feedbackLine(ctx, t, f.id, kind, who, text, nil, message); err != nil {
			return err
		}
		// Whoever writes on it has looked at it.
		if _, err := t.ExecContext(ctx, `UPDATE feedback SET asked = asked OR ?, unseen = 0, seen_at = ?, updated_at = ? WHERE id = ?`, ask, now, now, f.id); err != nil {
			return err
		}
		data := map[string]any{"feedback_id": f.id, "code": f.code}
		if ask {
			data["message_id"] = message
		}
		if err := t.emit(ctx, evt{Type: "feedback." + kind, Project: proj, Actor: ownerHuman, Summary: fmt.Sprintf(did, f.label()), Data: data}); err != nil {
			return err
		}
		out, err = s.feedbackFor(ctx, t, f.id, who)
		return err
	})
	return out, err
}

// DeleteFeedback removes a feedback for good, with its thread (human action).
func (s *Service) DeleteFeedback(ctx context.Context, ref string, who Caller) error {
	if !who.Human {
		return errFeedbackHuman
	}
	return s.write(ctx, func(t *txn) error {
		f, err := s.feedbackByRef(ctx, t, ref)
		if err != nil {
			return err
		}
		// What was asked about it and not acknowledged goes with it, whether a session read it
		// or not: there is nothing left to read or to reply on, and a question that stayed would
		// be given to its sessions again and again.
		if err := s.settleFeedbackQuestions(ctx, t, f.id, nil); err != nil {
			return err
		}
		if _, err := t.ExecContext(ctx, `DELETE FROM feedback_words WHERE feedback_id = ?`, f.id); err != nil {
			return err
		}
		if _, err := t.ExecContext(ctx, `DELETE FROM feedback WHERE id = ?`, f.id); err != nil {
			return err
		}
		var proj *projectRow
		if f.projectID != "" {
			if proj, err = s.projectByRef(ctx, t, f.projectID); err != nil {
				return err
			}
		}
		return t.emit(ctx, evt{Type: "feedback.removed", Project: proj, Actor: ownerHuman, Summary: fmt.Sprintf("You removed the feedback %s", f.label()), Data: map[string]any{"feedback_id": f.id, "code": f.code}})
	})
}

// feedbackWhere reads feedback with its thread, newest first, as the human gets it.
func (s *Service) feedbackWhere(ctx context.Context, db q, where string, args ...any) ([]gen.Feedback, error) {
	return s.feedbackAs(ctx, db, Caller{Human: true}, where, args...)
}

// feedbackAs reads feedback as a caller gets it: the human whole, an agent without what is the
// human's alone, which is whether and when they looked. An agent is told that it is asked, and
// not that what it wrote is new to the human still.
func (s *Service) feedbackAs(ctx context.Context, db q, who Caller, where string, args ...any) ([]gen.Feedback, error) {
	rows, err := db.QueryContext(ctx, `SELECT f.id, f.seq, f.project_id, COALESCE(p.handle, f.project_handle), COALESCE(p.name, f.project_name), COALESCE(p.theme, ''),
		f.name_key, f.title, f.kind, f.about, f.name, f.impact, f.benefit, f.body, f.version, f.component, f.place, f.frequency, f.workaround, f.links, f.stack, f.labels,
		f.state, f.state_at, f.state_note, f.unseen, f.asked, f.seen_at, f.reported_by, f.created_at, f.updated_at
		FROM feedback f LEFT JOIN projects p ON p.id = f.project_id WHERE `+where+` ORDER BY f.seq DESC`, args...)
	if err != nil {
		return nil, err
	}
	out := []gen.Feedback{}
	at := map[string]int{}
	for rows.Next() {
		var (
			f                                             gen.Feedback
			seq                                           int64
			project, stateAt, seen                        sql.NullString
			theme, kind, about, impact, state             string
			version, component, place, frequency, instead string
			links, stack, labels, note                    string
			unseen, asked                                 bool
			created, updated                              string
		)
		if err := rows.Scan(&f.Id, &seq, &project, &f.ProjectHandle, &f.ProjectName, &theme, &f.NameKey, &f.Title, &kind, &about, &f.Name, &impact, &f.Benefit, &f.Body,
			&version, &component, &place, &frequency, &instead, &links, &stack, &labels, &state, &stateAt, &note, &unseen, &asked, &seen, &f.ReportedBy, &created, &updated); err != nil {
			rows.Close()
			return nil, err
		}
		f.Code, f.ProjectId, f.Theme = fmt.Sprintf("F%d", seq), strPtr(project), emptyPtr(theme)
		f.Kind, f.About, f.Impact, f.State = gen.FeedbackKind(kind), gen.FeedbackAbout(about), gen.FeedbackImpact(impact), gen.FeedbackState(state)
		f.Version, f.Component, f.Where, f.Workaround = emptyPtr(version), emptyPtr(component), emptyPtr(place), emptyPtr(instead)
		if frequency != "" {
			f.Frequency = ptr(gen.FeedbackFrequency(frequency))
		}
		f.Links, f.Stack, f.Labels, f.Words = []string{}, []gen.StackPart{}, []string{}, []gen.FeedbackWord{}
		_ = json.Unmarshal([]byte(links), &f.Links)
		_ = json.Unmarshal([]byte(stack), &f.Stack)
		_ = json.Unmarshal([]byte(labels), &f.Labels)
		f.StateAt, f.StateNote, f.SeenAt = parseTSPtr(stateAt), emptyPtr(note), parseTSPtr(seen)
		f.CreatedAt, f.UpdatedAt = parseTS(created), parseTS(updated)
		switch {
		case f.State == gen.FeedbackWithdrawn:
			// There is nothing to look at and nobody to wait for.
		case unseen && who.Human:
			f.WaitsOn = ptr(gen.FeedbackWaitsOnHuman)
		case asked && (f.State == gen.FeedbackOpen || f.State == gen.FeedbackAccepted) && project.Valid:
			f.WaitsOn = ptr(gen.FeedbackWaitsOnAgent)
		}
		if !who.Human {
			f.SeenAt = nil
		}
		at[f.Id] = len(out)
		out = append(out, f)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(out) == 0 {
		return out, err
	}
	return out, s.withFeedbackWords(ctx, db, out, at)
}

// withFeedbackWords fills in the thread of each feedback, oldest first, with what became of the
// messages that took the human's questions to the agents and the pictures they sent.
func (s *Service) withFeedbackWords(ctx context.Context, db q, list []gen.Feedback, at map[string]int) error {
	only, args := `1 = 1`, []any{}
	if len(list) == 1 {
		only, args = `w.feedback_id = ?`, []any{list[0].Id}
	}
	rows, err := db.QueryContext(ctx, `SELECT w.id, w.feedback_id, w.kind, w.author, w.human, w.body, w.before, w.message_id, w.created_at,
		m.status, m.delivered_via, m.delivered_to, m.delivered_at, m.acked_at, m.reply
		FROM feedback_words w LEFT JOIN messages m ON m.id = w.message_id WHERE `+only+` ORDER BY w.rowid`, args...)
	if err != nil {
		return err
	}
	var messages []string
	for rows.Next() {
		var (
			w                                 gen.FeedbackWord
			feedbackID, kind, created         string
			before                            sql.NullString
			message                           *string
			status, via, to, when, acked, did sql.NullString
		)
		if err := rows.Scan(&w.Id, &feedbackID, &kind, &w.By, &w.Human, &w.Text, &before, &message, &created, &status, &via, &to, &when, &acked, &did); err != nil {
			rows.Close()
			return err
		}
		i, ok := at[feedbackID]
		if !ok {
			continue
		}
		w.Kind, w.Before, w.MessageId, w.CreatedAt = gen.FeedbackWordKind(kind), strPtr(before), message, parseTS(created)
		if message != nil && status.Valid {
			reached := parseTSPtr(when)
			if status.String == msgAcked {
				reached = parseTSPtr(acked)
			}
			w.Delivery = &gen.Delivery{MessageId: *message, Status: gen.DeliveryStatus(status.String), Via: strPtr(via), Session: strPtr(to), At: reached, Reply: strPtr(did)}
			messages = append(messages, *message)
		}
		list[i].Words = append(list[i].Words, w)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(messages) == 0 {
		return err
	}
	pictures, err := s.picturesOf(ctx, db, messages)
	if err != nil {
		return err
	}
	for i := range list {
		for k := range list[i].Words {
			w := &list[i].Words[k]
			if w.MessageId != nil {
				if with := pictures[*w.MessageId]; len(with) > 0 {
					w.Pictures = &with
				}
			}
		}
	}
	return nil
}
