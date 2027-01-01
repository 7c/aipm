package core

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/7c/aipm/internal/api/gen"
)

// KeepPrivate is what every agent is told by default about what it sends to AIPM. It is an
// instruction, not a filter: AIPM does not search what arrives for names or keys.
const KeepPrivate = "Keep personal data and credentials out of everything you send to AIPM."

// WhereToAsk is the rule every agent has by default for what it needs of the human: one place for
// each kind of thing. Without it some ask in a todo ("Decide: ..."), some in a decision and some in
// the note of a module, and the human looks in three places for what waits on them (the human,
// 2026-12-29: "draw clear rules for that by default").
const WhereToAsk = "Ask the human in one place for each kind of thing. What they have to choose or answer, also a yes or no or an approval, " +
	"is a decision: decision_ask, with options and the one you recommend. What only they can do with their own hands (sign in, pay, press a button, " +
	"send a file, look at something) is a todo for the human. The note of a module or phase says where the work stands; when it waits on them it names " +
	"that decision or todo, and asks nothing itself. A reply on a todo answers what was said there and opens no new question."

// KeepShort is the format of what agents write for the human, said before they write it: what
// does not fit is refused. format.go has the rules; the numbers here are its constants, which a
// test holds together.
const KeepShort = "Todos and questions have a format, and what does not fit is refused: a todo's title in words, at most 140 characters, its notes at most 1,200; " +
	"a question at most 200, its background at most 2,000; short paragraphs or a list, none over 500. What is longer goes into a file of the project, which you name."

// SayWhy is the rule every agent has by default for a todo that it writes for the human. Of 306
// such todos on a board of some fifty projects, 71 had no notes at all and about 35 anything like a
// reason (2026-12-30; the human: "i tend to forget reasons and they just make small title with
// short description").
const SayWhy = "A todo for the human says why, or it is refused: its notes begin with a paragraph \"Why:\" on why this is theirs to do and not yours, " +
	"and what waits on it or goes wrong without it; below it, after an empty line, how: the steps and where. They follow dozens of projects and will not remember this session."

// Protocol is the short reminder appended wherever AIPM speaks to an agent.
// ReportSecurity is the rule every agent has by default for the security problems it meets in
// things that are not the project's own. Where they go is the human's list: agents write to it,
// and none of them reads it.
const ReportSecurity = "A security problem that you meet in something of a third party while you work or test (a package, a service, a docker image, a tool: " +
	"what this project cannot fix itself) goes to the human's Security list, if it is new: the aipm security_report tool, with how severe it is, its name in its " +
	"standard form, and the versions of it and of the stack you saw it with. Look first whether its makers know it: a CVE or an advisory, an issue about it, " +
	"a fix in their commits or in a build that is not published yet. What is known is not reported. Only the human reads that list."

// GiveFeedback is the rule every agent has by default for what it would improve in the things
// its project uses: it goes to the human's Feedback, which is not about the project itself.
const GiveFeedback = "What would make something this project uses better for later work and for other agents (a bug, an improvement or something missing in a skill, " +
	"a tool, a package, a service, a server or its documents) goes to the human's Feedback, on your own, when you meet it: the aipm feedback_add tool. " +
	"Not about the project you work in: what is to be done there belongs in its plan and its todos."

const Protocol = KeepPrivate + " Keep AIPM current as you work: use the aipm item_update tool when you start or finish a module or phase, " +
	"and when you talk to the human name things by title with the ref beside it " +
	"(for example \"Billing webhooks (M20)\"), never by ref alone. " + WhereToAsk + " " + KeepShort + " " + SayWhy + " " + ReportSecurity + " " + GiveFeedback + " The main copy of the todo list is TODO.md at the project's root: change the list there, commit it, " +
	"and call todo_sync to mirror it on the board and to get what the human did there."

// asksFirst are the first words of a title that asks the human to choose or to answer.
var asksFirst = []string{"decide", "choose ", "pick ", "select ", "which ", "should ", "shall ", "approve ", "confirm whether ", "confirm if ",
	"is it ok", "ok to ", "okay to ", "do we ", "do you ", "can we ", "may we ", "yes or no"}

// AsksAQuestion says whether the title of a todo reads like a question for the human: it ends in
// a question mark, or begins with a word such as Decide, Choose or Approve. Such a thing is a
// decision. It is a hint for the agent that wrote it, and nothing is refused for it.
func AsksAQuestion(title string) bool {
	title = strings.ToLower(strings.TrimSpace(title))
	if strings.HasSuffix(title, "?") {
		return true
	}
	for _, first := range asksFirst {
		if !strings.HasPrefix(title, first) {
			continue
		}
		// "Decide" is a whole word: a decision log is none.
		rest := title[len(first):]
		if strings.HasSuffix(first, " ") || rest == "" || !unicodeLetter(rest) {
			return true
		}
	}
	return false
}

func unicodeLetter(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	return r >= 'a' && r <= 'z' || r > 127
}

func lastRef(path string) string {
	if i := strings.LastIndex(path, "/"); i >= 0 {
		return path[i+1:]
	}
	return path
}

// renderAnswer is the text an agent receives when the human answers a decision.
func renderAnswer(proj *projectRow, d gen.Decision, chosen *gen.DecisionOption, text string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[AIPM] The human answered decision %s for project %s.\n", d.Code, proj.label())
	fmt.Fprintf(&b, "Question: %s\n", d.Question)
	switch {
	case chosen != nil:
		fmt.Fprintf(&b, "Answer: %s (option %q)\n", chosen.Label, chosen.Key)
		if text != "" {
			fmt.Fprintf(&b, "Comment: %s\n", text)
		}
	default:
		fmt.Fprintf(&b, "Answer: %s\n", text)
	}
	if d.ItemTitle != nil && d.ItemPath != nil {
		fmt.Fprintf(&b, "This unblocks: %s (%s)\n", *d.ItemTitle, lastRef(*d.ItemPath))
	}
	return strings.TrimRight(b.String(), "\n")
}

// closeHint tells an agent to close the questions that the human answers in the conversation.
const closeHint = "If the human answers one of these in the chat, close it with the aipm decision_close tool and what they said " +
	"(or run: aipm close D1 --answer \"...\"), so that it does not keep waiting on the board. If nobody needs the answer any more, close it as not needed."

// renderDismissed is the text an agent receives when the human closes a question without an
// answer on the board.
func renderDismissed(proj *projectRow, d gen.Decision, reason gen.DismissReason, note string) string {
	var b strings.Builder
	if reason == gen.DismissedInChat {
		fmt.Fprintf(&b, "[AIPM] The human closed decision %s for project %s on the board: they already answered it in the chat.\n", d.Code, proj.label())
	} else {
		fmt.Fprintf(&b, "[AIPM] The human dismissed decision %s for project %s: the answer is not needed any more.\n", d.Code, proj.label())
	}
	fmt.Fprintf(&b, "Question: %s\n", d.Question)
	if note != "" {
		fmt.Fprintf(&b, "Comment: %s\n", note)
	}
	if reason == gen.DismissedInChat {
		fmt.Fprintf(&b, "Go by what they said there, and record it for the board with the aipm decision_close tool (or run: aipm close %s --answer \"...\"). "+
			"If you do not find their answer in the conversation, ask them there.", d.Code)
	} else {
		b.WriteString("They chose none of the options, so do not take this as a yes to any of them. Go on without it; if you cannot, tell them why in the chat.")
	}
	return b.String()
}

// renderRecorded and renderWithdrawn tell the session that asked a question that another session
// closed it. What that session wrote is not passed on: only the human's words are.
func renderRecorded(proj *projectRow, d gen.Decision, chosen *gen.DecisionOption, words, closedBy string) string {
	who, orYou := closerWords(closedBy)
	text := fmt.Sprintf("[AIPM] Decision %s for project %s was closed by %s: it reports that the human answered in a conversation.\nQuestion: %s\n",
		d.Code, proj.label(), who, d.Question)
	switch {
	case chosen == nil:
		text += "The answer is in their own words and on the board. If you need it, ask the human."
	case words != "":
		text += fmt.Sprintf("Reported answer: %s (option %q). They also added something, which is on the board: ask the human about it before you act.", chosen.Label, chosen.Key)
	default:
		text += fmt.Sprintf("Reported answer: %s (option %q). If much depends on it, check with the human.", chosen.Label, chosen.Key)
	}
	return text + orYou
}

func renderWithdrawn(proj *projectRow, d gen.Decision, closedBy string) string {
	who, orYou := closerWords(closedBy)
	return fmt.Sprintf("[AIPM] Decision %s for project %s was taken back by %s: nobody will answer it.\nQuestion: %s\n"+
		"If you still need the answer, ask again.", d.Code, proj.label(), who, d.Question) + orYou
}

// closerWords names who closed a question, for the session that asked it.
func closerWords(closedBy string) (who, orYou string) {
	if closedBy == "" {
		return "an agent that did not say which session it is", " If that was you, there is nothing to do."
	}
	return "another session", ""
}

// renderNote is the text an agent receives for a free-form note from the human.
func renderNote(proj *projectRow, item *itemRow, body string) string {
	about := ""
	if item != nil {
		about = ", about " + item.label()
	}
	return fmt.Sprintf("[AIPM] Note from the human for project %s%s:\n%s", proj.label(), about, strings.TrimSpace(body))
}

// renderTicked is the text an agent receives when the human ticks off a todo that a module or
// phase waits on.
func renderTicked(proj *projectRow, item *itemRow, td gen.Todo) string {
	// The todo's title may be an agent's words: quoted, it is something to read, not to do.
	return fmt.Sprintf("[AIPM] The human ticked off their todo %q (%s) for project %s. %s waits on it.\n"+
		"Go on with it if nothing else holds it up, and set the item's status when you do. "+
		"Call todo_sync, so that TODO.md has the todo ticked off too.", td.Title, td.Code, proj.label(), item.label())
}

// renderReviewed is the text an agent receives when the human looked at work that was in review.
func renderReviewed(proj *projectRow, item *itemRow, accepted bool, note string) string {
	if accepted {
		text := fmt.Sprintf("[AIPM] The human looked at the work in review and accepted %q (%s) for project %s. It is done on the board.", item.Title, item.Ref, proj.label())
		if note != "" {
			text += "\nThey add:\n" + note
		}
		return text + "\nGo on with what comes next in the plan."
	}
	return fmt.Sprintf("[AIPM] The human looked at the work in review and sent %q (%s) back for project %s:\n%s\n"+
		"On the board it is not started again. Set it in_progress when you take it up, and review when they are to look at it again.",
		item.Title, item.Ref, proj.label(), note)
}

func messageFooter(id string) string {
	return fmt.Sprintf("Message id: %s. Act on it, then acknowledge it with the aipm inbox_ack tool and one line on what you did (or run: aipm ack %s).", id, id)
}

func inboxText(msgs []gen.Message) string {
	parts := make([]string, 0, len(msgs))
	for _, m := range msgs {
		parts = append(parts, m.Text)
	}
	return strings.Join(parts, "\n\n")
}

// maxAtStart is how many characters a session is told when it starts. Claude Code keeps 10,000 of
// what a hook adds, and Codex about as much.
const maxAtStart = 9800

// digest tells an agent where its project stands; injected at session start.
func (s *Service) digest(ctx context.Context, db q, proj *projectRow) (string, error) {
	return s.digestWithin(ctx, db, proj, maxAtStart)
}

// digestWithin is the digest in at most this many characters, as far as that goes: with less room
// it names fewer finished plans and open questions, and says how many there are.
func (s *Service) digestWithin(ctx context.Context, db q, proj *projectRow, room int) (string, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "[AIPM] This directory is tracked as project %q (%s). The human follows it live in the AIPM web UI.\n", proj.Name, proj.Handle)
	plans, err := s.plansForProject(ctx, db, proj.ID)
	if err != nil {
		return "", err
	}
	if active := activePlan(plans); active != nil {
		items, err := s.itemsForPlan(ctx, db, active.ID)
		if err != nil {
			return "", err
		}
		prog := planProgress(items)
		fmt.Fprintf(&b, "Active plan: %s, status %s, %d of %d modules done.\n", active.label(), active.Status, prog.Done, prog.Total)
		if now := nowLine(items); now != nil {
			if strings.Contains(*now, ": ") {
				fmt.Fprintf(&b, "%s\n", *now)
			} else {
				fmt.Fprintf(&b, "In progress: %s\n", *now)
			}
		}
		if others := len(plans) - archivedPlans(plans) - 1; others > 0 {
			fmt.Fprintf(&b, "The project has %d other plan(s); use the aipm status tool to see them.\n", others)
		}
	} else if len(plans) > 0 {
		fmt.Fprintf(&b, "Every plan of this project is %s (%d). When you have a new multi-step plan, upload it with the aipm plan_submit tool.\n", whyNoPlan(plans), len(plans))
	} else {
		b.WriteString("No plan has been submitted yet. When you have a multi-step plan, upload it with the aipm plan_submit tool.\n")
	}
	open, err := s.decisionsWhere(ctx, db, `d.project_id = ? AND d.status = 'open' ORDER BY d.created_at`, proj.ID)
	if err != nil {
		return "", err
	}
	var due []*planRow
	for i := range plans {
		if plans[i].reviewDue(s.now()) {
			due = append(due, &plans[i])
		}
	}
	end := ""
	if len(proj.Stacks) == 0 {
		end = ("This project has no stack tags yet. Call project_open with stacks set to its one to three dominant stacks " +
			"(what it is mainly built with, for example go or react), not every file type you find in it.\n")
	}
	vault, err := s.vaultAtStart(ctx, db, proj)
	if err != nil {
		return "", err
	}
	todos, err := s.todosWhere(ctx, db, `t.project_id = ?`, proj.ID)
	if err != nil {
		return "", err
	}
	end += vault + Protocol
	// A few at a time: a project with many old plans would otherwise fill the start of every
	// session. What is older than the format is the first to go: the status says it too, and what
	// waits on the human matters more.
	// The format goes next: who does not keep it is told when it is refused. And with it where
	// security problems of third parties and feedback go, which the tools say as well.
	text, older, brief := "", notInFormatYet(todos, open), strings.Replace(strings.Replace(strings.Replace(strings.Replace(end, " "+KeepShort, "", 1), " "+SayWhy, "", 1), " "+ReportSecurity, "", 1), " "+GiveFeedback, "", 1)
	for _, most := range []struct {
		plans, questions int
		older, end       string
	}{{reviewsAtStart, questionsAtStart, older, end}, {reviewsAtStart, questionsAtStart, "", end}, {reviewsAtStart, questionsAtStart, "", brief},
		{1, questionsAtStart, "", brief}, {1, 3, "", brief}, {1, 1, "", brief}, {0, 1, "", brief}, {0, 0, "", brief}} {
		text = b.String() + s.plansToDecide(due, most.plans) + questionsOpen(open, most.questions) + most.older + most.end
		if utf8.RuneCountInString(text) <= room {
			break
		}
	}
	return text, nil
}

// notInFormatYet names the open todos and questions of a project that are older than the format
// and do not fit it: they are the agents' to shorten. "" when everything fits.
func notInFormatYet(todos []gen.Todo, open []gen.Decision) string {
	var tds, qs []string
	for _, t := range todos {
		if t.NotInFormat != nil {
			tds = append(tds, t.Code)
		}
	}
	for _, d := range open {
		if d.NotInFormat != nil {
			qs = append(qs, d.Code)
		}
	}
	if len(tds)+len(qs) == 0 {
		return ""
	}
	byNumber := func(codes []string) {
		sort.SliceStable(codes, func(i, j int) bool {
			_, a := codeOf(codes[i])
			_, b := codeOf(codes[j])
			return a < b
		})
	}
	byNumber(tds)
	byNumber(qs)
	some := func(n int, one, many string, codes []string) string {
		const named = 3
		list := strings.Join(codes, ", ")
		if len(codes) > named {
			list = fmt.Sprintf("%s and %d more", strings.Join(codes[:named], ", "), len(codes)-named)
		}
		if n == 1 {
			return fmt.Sprintf("1 %s (%s)", one, list)
		}
		return fmt.Sprintf("%d %s (%s)", n, many, list)
	}
	var parts []string
	if len(tds) > 0 {
		parts = append(parts, some(len(tds), "open todo", "open todos", tds))
	}
	if len(qs) > 0 {
		parts = append(parts, some(len(qs), "open question", "open questions", qs))
	}
	verb := "are"
	if len(tds)+len(qs) == 1 {
		verb = "is"
	}
	return fmt.Sprintf("Left to you: %s of this project %s from before the format and not in it. Put them right: a todo in TODO.md, where one for the human also says why; a question by revising it (decision_ask with revise and what_changed). "+
		"The aipm status tool says what each one does not meet.\n", strings.Join(parts, " and "), verb)
}

// plansToDecide asks about the finished plans that are due, at most this many of them.
func (s *Service) plansToDecide(due []*planRow, most int) string {
	var b strings.Builder
	for i := 0; i < min(len(due), most); i++ {
		b.WriteString(reviewLine(due[i], s.now()) + "\n")
	}
	more := len(due) - most
	switch {
	case more <= 0:
	case most == 0 && more == 1:
		b.WriteString("1 finished plan waits for you to decide whether it is still relevant: the aipm status tool lists it.\n")
	case most == 0:
		fmt.Fprintf(&b, "%d finished plans wait for you to decide whether they are still relevant: the aipm status tool lists them.\n", more)
	case more == 1:
		b.WriteString("1 more finished plan waits for the same decision: the aipm status tool lists it.\n")
	default:
		fmt.Fprintf(&b, "%d more finished plans wait for the same decision: the aipm status tool lists them.\n", more)
	}
	return b.String()
}

// questionsOpen names the questions that wait on the human, at most this many of them.
func questionsOpen(open []gen.Decision, most int) string {
	if len(open) == 0 {
		return ""
	}
	var b strings.Builder
	for i, d := range open {
		if i == most {
			more := "And %d more; the aipm status tool lists them all.\n"
			if most == 0 {
				more = "Open questions that wait on the human: %d; the aipm status tool lists them all.\n"
			}
			fmt.Fprintf(&b, more, len(open)-i)
			break
		}
		if waitsForRevision(d) {
			// The human's words are theirs; the question may be an agent's, and is only to be read.
			fmt.Fprintf(&b, "Left to you: the human asks you to revise %s %q before they answer it. They wrote: %s. Revise it under its code (decision_ask with revise and what_changed).\n",
				d.Code, clip(d.Question, 200), clip(d.Revision.Text, 400))
			continue
		}
		fmt.Fprintf(&b, "Waiting on the human: %s %q", d.Code, clip(d.Question, 200))
		if d.ItemTitle != nil && d.ItemPath != nil {
			b.WriteString(questionAbout(*d.ItemTitle+" ("+lastRef(*d.ItemPath)+")", d.Blocking))
		}
		b.WriteString("\n")
	}
	b.WriteString(closeHint + "\n")
	return b.String()
}

// questionsAtStart is how many open questions the start of a session names at most: agents keep
// only so much of what a hook adds, and the house rules come after it.
const questionsAtStart = 5

// reviewsAtStart is how many finished plans the start of a session asks about at most.
const reviewsAtStart = 3

func archivedPlans(plans []planRow) int {
	n := 0
	for i := range plans {
		if plans[i].ArchivedAt != nil {
			n++
		}
	}
	return n
}

// reviewLine asks an agent to decide about a plan finished two weeks ago or more. The agent
// decides, not the human (the human, 2026-12-23).
func reviewLine(p *planRow, now time.Time) string {
	return fmt.Sprintf("%s was finished %d days ago. Decide whether it is still relevant: if it is not, archive it "+
		"with the aipm plan_archive tool (action archive; shell: aipm plan archive %s); if it is, keep it (action keep) "+
		"and you are asked again in 14 days.", p.label(), int(now.Sub(*p.FinishedAt)/(24*time.Hour)), p.Code)
}

// StatusText renders a full project status for agents (the `status` tool and CLI).
func (s *Service) StatusText(ctx context.Context, projectRef string) (string, error) {
	proj, err := s.projectByRef(ctx, s.db, projectRef)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Project %s at %s\n", proj.label(), proj.location())
	plans, err := s.plansForProject(ctx, s.db, proj.ID)
	if err != nil {
		return "", err
	}
	if len(plans) == 0 {
		b.WriteString("No plans yet.\n")
	}
	var archived []string
	for i := range plans {
		p := &plans[i]
		if p.ArchivedAt != nil {
			archived = append(archived, p.label())
			continue
		}
		items, err := s.itemsForPlan(ctx, s.db, p.ID)
		if err != nil {
			return "", err
		}
		prog := planProgress(items)
		fmt.Fprintf(&b, "\nPlan %s — %s, %d of %d modules done\n", p.label(), p.Status, prog.Done, prog.Total)
		if p.Goal != "" {
			fmt.Fprintf(&b, "Goal: %s\n", p.Goal)
		}
		writeTree(&b, items, "", 1)
		if p.reviewDue(s.now()) {
			b.WriteString(reviewLine(p, s.now()) + "\n")
		}
	}
	if len(archived) > 0 {
		fmt.Fprintf(&b, "\nArchived plans: %s\n", strings.Join(archived, ", "))
	}
	open, err := s.decisionsWhere(ctx, s.db, `d.project_id = ? AND d.status = 'open' ORDER BY d.created_at`, proj.ID)
	if err != nil {
		return "", err
	}
	if len(open) > 0 {
		b.WriteString("\nWaiting on the human:\n")
		for _, d := range open {
			fmt.Fprintf(&b, "- %s %q", d.Code, d.Question)
			if d.ItemTitle != nil && d.ItemPath != nil {
				b.WriteString(questionAbout(*d.ItemTitle+" ("+lastRef(*d.ItemPath)+")", d.Blocking))
			}
			b.WriteString("\n")
		}
	}
	todos, err := s.todoBrief(ctx, proj)
	if err != nil {
		return "", err
	}
	b.WriteString(todos)
	return strings.TrimRight(b.String(), "\n"), nil
}

func writeTree(b *strings.Builder, items []itemRow, parentID string, depth int) {
	for i := range items {
		it := &items[i]
		if it.ParentID != parentID {
			continue
		}
		fmt.Fprintf(b, "%s- [%s] %s (%s)", strings.Repeat("  ", depth-1), statusWords[it.Status], it.Title, it.Path)
		if it.Note.Valid && it.Note.String != "" {
			fmt.Fprintf(b, " — %s", it.Note.String)
		}
		b.WriteString("\n")
		writeTree(b, items, it.ID, depth+1)
	}
}

// StopGateLead introduces messages handed to an agent that was about to stop. Without it a
// real Codex session read the note as a remark from a hook and stopped anyway.
const StopGateLead = "Do not stop yet. While you were working, the human sent you the following through AIPM. " +
	"It is their next request to you: do what it says now, before you end your turn."
