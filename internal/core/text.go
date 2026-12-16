package core

import (
	"context"
	"fmt"
	"strings"

	"github.com/7c/aipm/internal/api/gen"
)

// KeepPrivate is what every agent is told by default about what it sends to AIPM. It is an
// instruction, not a filter: AIPM does not search what arrives for names or keys.
const KeepPrivate = "Keep personal data and credentials out of everything you send to AIPM."

// Protocol is the short reminder appended wherever AIPM speaks to an agent.
const Protocol = KeepPrivate + " Keep AIPM current as you work: use the aipm item_update tool when you start or finish a module or phase, " +
	"raise questions for the human with decision_ask, and when you talk to the human name things by title with the ref beside it " +
	"(for example \"Billing webhooks (M20)\"), never by ref alone. The main copy of the todo list is TODO.md at the project's root: change the list there, commit it, " +
	"and call todo_sync to mirror it on the board and to get what the human did there."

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

// renderNote is the text an agent receives for a free-form note from the human.
func renderNote(proj *projectRow, item *itemRow, body string) string {
	about := ""
	if item != nil {
		about = ", about " + item.label()
	}
	return fmt.Sprintf("[AIPM] Note from the human for project %s%s:\n%s", proj.label(), about, strings.TrimSpace(body))
}

func messageFooter(id string) string {
	return fmt.Sprintf("Message id: %s. Act on it, then acknowledge it with the aipm inbox_ack tool (or run: aipm ack %s).", id, id)
}

func inboxText(msgs []gen.Message) string {
	parts := make([]string, 0, len(msgs))
	for _, m := range msgs {
		parts = append(parts, m.Text)
	}
	return strings.Join(parts, "\n\n")
}

// digest tells an agent where its project stands; injected at session start.
func (s *Service) digest(ctx context.Context, db q, proj *projectRow) (string, error) {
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
		if others := len(plans) - 1; others > 0 {
			fmt.Fprintf(&b, "The project has %d other plan(s); use the aipm status tool to see them.\n", others)
		}
	} else {
		b.WriteString("No plan has been submitted yet. When you have a multi-step plan, upload it with the aipm plan_submit tool.\n")
	}
	open, err := s.decisionsWhere(ctx, db, `d.project_id = ? AND d.status = 'open' ORDER BY d.created_at`, proj.ID)
	if err != nil {
		return "", err
	}
	for _, d := range open {
		fmt.Fprintf(&b, "Waiting on the human: %s %q", d.Code, d.Question)
		if d.ItemTitle != nil && d.ItemPath != nil {
			b.WriteString(questionAbout(*d.ItemTitle+" ("+lastRef(*d.ItemPath)+")", d.Blocking))
		}
		b.WriteString("\n")
	}
	if len(proj.Stacks) == 0 {
		b.WriteString("This project has no stack tags yet. Call project_open with stacks set to its one to three dominant stacks " +
			"(what it is mainly built with, for example go or react), not every file type you find in it.\n")
	}
	b.WriteString(Protocol)
	return b.String(), nil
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
	for i := range plans {
		p := &plans[i]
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
