package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// cmdStatus shows where a project stands, each part in its own section. With --json it
// prints the same data for machines.
func (a *app) cmdStatus(args []string) error {
	flags, _ := parse(args, "project")
	ctx := context.Background()
	st := a.look()
	asJSON := first(flags, "json") != ""
	p, err := a.lookup(ctx, flags)
	if errors.Is(err, errNotRegistered) {
		var all []gen.Project
		if lerr := a.c.Do(ctx, "GET", "/api/v1/projects", nil, &all); lerr != nil {
			return lerr
		}
		if len(all) == 0 {
			return err
		}
		if asJSON {
			return printJSON(a, all)
		}
		fmt.Fprintln(a.Stdout, st.warn("This directory is not registered (run `aipm project`, "+
			"or `aipm project --project <handle>` if it is one of these projects and moved here)."))
		a.renderProjects(st, all)
		return nil
	}
	if err != nil {
		return err
	}
	var d gen.ProjectDetail
	if err := a.c.Do(ctx, "GET", "/api/v1/projects/"+p.Handle, nil, &d); err != nil {
		return err
	}
	if asJSON {
		return printJSON(a, d)
	}
	a.renderProject(st, d)
	return nil
}

func printJSON(a *app, v any) error {
	enc := json.NewEncoder(a.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func (a *app) renderProjects(st style, all []gen.Project) {
	started := true
	st.section(a.Stdout, "PROJECTS", &started)
	for _, p := range all {
		line := fmt.Sprintf("  %s (%s)  %s", st.bold(p.Name), st.ref(p.Handle), st.attention(p.Attention))
		if p.ActivePlan != nil {
			line += fmt.Sprintf("  %s %d/%d  %s", st.bar(p.Progress.Done, p.Progress.Total, 10), p.Progress.Done, p.Progress.Total, p.ActivePlan.Title)
		}
		fmt.Fprintln(a.Stdout, line)
		if p.Now != nil {
			fmt.Fprintln(a.Stdout, "      "+*p.Now)
		}
		fmt.Fprintln(a.Stdout, "      "+st.dim(p.Location))
	}
}

// reviewHint asks an agent to decide about a plan finished, or last kept, two weeks ago or more,
// in the words of the tools when a tool asked. It names dates: the agent's clock may not be the
// server's, which said that it is time.
func reviewHint(st style, pl gen.Plan, tool bool) string {
	when := "was finished on " + pl.FinishedAt.Format("2006-01-02")
	if pl.KeptAt != nil {
		when += " and last kept on " + pl.KeptAt.Format("2006-01-02")
	}
	archive, keep := st.command("aipm plan archive "+pl.Code), st.command("aipm plan keep "+pl.Code)
	if tool {
		archive, keep = "plan_archive with action archive", "action keep"
	}
	return st.warn(pl.Title+" ("+pl.Code+") "+when+".") + " Decide whether it is still relevant: if it is not, archive it (" +
		archive + "); if it is, keep it (" + keep + ") and you are asked again in 14 days."
}

func span(seconds int64) string {
	d := time.Duration(seconds) * time.Second
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	return fmt.Sprintf("%dh %dm", int(d.Hours()), int(d.Minutes())%60)
}

func (a *app) renderItems(st style, items []gen.Item, indent string) {
	for _, it := range items {
		line := fmt.Sprintf("%s%s %s (%s)", indent, st.badge(string(it.Status)), st.bold(it.Title), st.ref(it.Path))
		if it.Note != nil && *it.Note != "" {
			line += " — " + *it.Note
		}
		active := it.ActiveSeconds
		if it.Status == gen.ItemStatusInProgress {
			active += int64(time.Since(it.StatusSince).Seconds())
		}
		if active >= 60 {
			line += st.dim("  · " + span(active))
		}
		fmt.Fprintln(a.Stdout, line)
		a.renderItems(st, it.Children, indent+"    ")
	}
}

func (a *app) renderProject(st style, d gen.ProjectDetail) {
	w, started := a.Stdout, false
	p := d.Project

	st.section(w, "PROJECT", &started)
	fmt.Fprintf(w, "  %s (%s)  %s\n", st.bold(p.Name), st.ref(p.Handle), st.attention(p.Attention))
	fmt.Fprintf(w, "  %s\n  %s\n", st.dim(p.Location), st.dim(a.uiURL("/p/"+p.Handle)))
	if len(p.Stacks) > 0 {
		fmt.Fprintf(w, "  stacks: %s\n", st.ref(strings.Join(p.Stacks, ", ")))
	}
	if p.StandingAnswer != nil {
		fmt.Fprintf(w, "  standing answer: questions that do not block work get your recommended option %s without an answer from the human\n",
			standingWait(p.StandingAnswer.AfterMinutes))
	}

	if len(d.Plans) == 0 {
		st.section(w, "PLAN", &started)
		fmt.Fprintln(w, st.prose("  No plan yet. Submit one with `aipm plan -f plan.json`."))
	}
	// The active plan first, then the others.
	plans := append([]gen.Plan{}, d.Plans...)
	if p.ActivePlan != nil {
		for i, pl := range plans {
			if pl.Id == p.ActivePlan.Id {
				plans[0], plans[i] = plans[i], plans[0]
			}
		}
	}
	var archived []gen.Plan
	for _, pl := range plans {
		if pl.ArchivedAt != nil {
			archived = append(archived, pl)
			continue
		}
		st.section(w, "PLAN", &started)
		line := fmt.Sprintf("  %s (%s) · %s", st.bold(pl.Title), st.ref(pl.Code), pl.Status)
		if pl.FinishedAt != nil {
			line += st.dim(" · finished " + ago(*pl.FinishedAt))
		}
		fmt.Fprintln(w, line)
		fmt.Fprintf(w, "  %s  %d of %d modules done\n", st.bar(pl.Progress.Done, pl.Progress.Total, 20), pl.Progress.Done, pl.Progress.Total)
		if pl.Goal != "" {
			fmt.Fprintf(w, "  Goal: %s\n", pl.Goal)
		}
		if pl.ReviewDue {
			fmt.Fprintln(w, "  "+reviewHint(st, pl, strings.HasPrefix(a.Via, "mcp")))
		}
		st.section(w, "MODULES", &started)
		if len(pl.Items) == 0 {
			fmt.Fprintln(w, st.dim("  This plan has no modules yet."))
		}
		a.renderItems(st, pl.Items, "  ")
	}
	if len(archived) > 0 && len(archived) == len(plans) {
		st.section(w, "PLAN", &started)
		fmt.Fprintln(w, st.prose("  Every plan of this project is archived. Submit a new one with `aipm plan -f plan.json`."))
	}
	if len(archived) > 0 {
		st.section(w, "ARCHIVED PLANS", &started)
		for _, pl := range archived {
			fmt.Fprintf(w, "  %s%s\n", st.named(pl.Title, pl.Code), st.dim(" · archived "+ago(*pl.ArchivedAt)))
		}
	}

	a.renderRulesOf(st, p.Handle, &started)

	// What the human sent back is the agent's to do, and comes before what waits on the human.
	for i := len(d.Decisions) - 1; i >= 0; i-- {
		dec := d.Decisions[i]
		if dec.Status != gen.Open || dec.Revision == nil || dec.Revision.AnsweredIn != nil {
			continue
		}
		st.section(w, "LEFT TO YOU: the human asks for a revision", &started)
		fmt.Fprintf(w, "  %s  %s\n", st.warn(dec.Code), st.bold(dec.Question))
		fmt.Fprintf(w, "      the human asks for a revision before they answer: %s\n", st.prose(dec.Revision.Text))
		fmt.Fprintf(w, "      %s\n", st.dim("revise it under its code: aipm ask --revise "+dec.Code+" --changed \"what is different\" with the new question, --context or --option"))
	}

	if d.Todos != nil {
		for _, t := range *d.Todos {
			if t.RevisionAskedAt == nil {
				continue
			}
			// The request that is open: the last one, with its words or without any.
			words, before, with := "they did not say what is missing: say what is to be done, and how", "", `--title "..." --note "..."`
			if t.Owner == "human" {
				words, before = "they did not say what is missing: say why it is theirs to do, what waits on it, and how to do it", " before they do it"
				with = `--why "..." --note "..."`
			}
			for _, r := range t.Replies {
				if r.Human && r.Kind == gen.TodoReplyKindRevise && r.CreatedAt.Equal(*t.RevisionAskedAt) && strings.TrimSpace(r.Text) != "" {
					words = r.Text
				}
			}
			st.section(w, "LEFT TO YOU: the human asks for a revision", &started)
			fmt.Fprintf(w, "  %s  %s\n", st.warn(t.Code), st.bold(t.Title))
			fmt.Fprintf(w, "      the human asks for a revised version of this todo%s: %s\n", before, st.prose(words))
			fmt.Fprintf(w, "      %s\n", st.dim("reword it under its code: aipm todo edit "+t.Code+" "+with+" (or change its line in TODO.md, then aipm todo sync)"))
		}
		olderThanFormat(w, st, *d.Todos, d.Decisions, &started)
	} else {
		olderThanFormat(w, st, nil, d.Decisions, &started)
	}

	st.section(w, "WAITING ON YOU", &started)
	open := 0
	for i := len(d.Decisions) - 1; i >= 0; i-- { // oldest first
		dec := d.Decisions[i]
		if dec.Status != gen.Open || (dec.Revision != nil && dec.Revision.AnsweredIn == nil) {
			continue
		}
		open++
		line := fmt.Sprintf("  %s  %s", st.warn(dec.Code), st.bold(dec.Question))
		if dec.ItemTitle != nil && dec.ItemPath != nil {
			word := "blocks"
			if !dec.Blocking {
				word = "about"
			}
			line += fmt.Sprintf("  %s %s (%s)", word, *dec.ItemTitle, st.ref(*dec.ItemPath))
		}
		if !dec.Blocking {
			line += st.dim("  · not blocking")
		}
		fmt.Fprintln(w, line+st.dim("  · asked "+ago(dec.CreatedAt)))
		if len(dec.Options) > 0 {
			var opts []string
			for _, o := range dec.Options {
				label := o.Key + " = " + o.Label
				if o.Recommended != nil && *o.Recommended {
					label += " " + st.ok("(recommended)")
				}
				opts = append(opts, label)
			}
			fmt.Fprintln(w, "      options: "+strings.Join(opts, ", "))
		}
		fmt.Fprintln(w, "      "+st.dim("answer at "+a.uiURL("/p/"+p.Handle+"/decisions?d="+dec.Code)))
	}
	if open == 0 {
		fmt.Fprintln(w, "  "+st.ok("Nothing. No decision is waiting on the human."))
	}

	if d.Todos != nil {
		var open []gen.Todo
		forHuman := 0
		for _, t := range *d.Todos {
			if t.State == gen.TodoStateOpen {
				open = append(open, t)
				if t.Owner == "human" {
					forHuman++
				}
			}
		}
		if len(open) > 0 {
			st.section(w, fmt.Sprintf("TODOS (%d to be done, %d for the human; all of them: aipm todo)", len(open), forHuman), &started)
			for i, t := range open {
				if i == 8 {
					fmt.Fprintln(w, st.dim(fmt.Sprintf("  and %d more", len(open)-8)))
					break
				}
				fmt.Fprintln(w, todoLine(st, t)+st.dim("  · for "+t.Owner))
			}
		}
	}

	pending := 0
	for _, m := range d.Messages {
		if m.Status != gen.Acked {
			pending++
		}
	}
	if pending > 0 {
		st.section(w, "FROM THE HUMAN, NOT YET ACKNOWLEDGED", &started)
		for i := len(d.Messages) - 1; i >= 0; i-- {
			m := d.Messages[i]
			if m.Status == gen.Acked {
				continue
			}
			state := st.warn("queued")
			if m.Status == gen.Delivered {
				state = st.paint("delivered via "+deref(m.DeliveredVia), cBlue)
			}
			fmt.Fprintf(w, "  %s  %s  %s\n", st.ref(m.Id), state, clipText(m.Body, 90))
		}
	}

	st.section(w, "SESSIONS", &started)
	if len(d.Sessions) == 0 {
		fmt.Fprintln(w, st.dim("  No agent session has connected yet."))
	}
	for _, s := range d.Sessions {
		state := map[gen.SessionState]string{gen.SessionWorking: st.paint("working", cBlue), gen.SessionIdle: st.dim("idle"),
			gen.SessionAttention: st.warn("waiting for you in the terminal"), gen.SessionEnded: st.dim("ended")}[s.State]
		line := fmt.Sprintf("  %-6s %s  %s", s.Agent, state, st.dim("seen "+ago(s.LastSeen)))
		if s.Listening {
			line += "  " + st.ok("parked, wakes on a message")
		}
		if s.Attended != nil && !*s.Attended {
			line += "  " + st.dim("headless")
		}
		if s.Activity != nil && *s.Activity != "" {
			line += "  " + clipText(*s.Activity, 70)
		}
		fmt.Fprintln(w, line)
	}
}

func deref[T any](p *T) (v T) {
	if p != nil {
		v = *p
	}
	return v
}

func clipText(v string, n int) string {
	v = strings.Join(strings.Fields(v), " ")
	if r := []rune(v); len(r) > n {
		return string(r[:n]) + "…"
	}
	return v
}

// standingWait is "at once" or "after 10 minutes", as the human chose it.
func standingWait(minutes int) string {
	switch {
	case minutes == 0:
		return "at once"
	case minutes%60 == 0 && minutes/60 == 1:
		return "after 1 hour"
	case minutes%60 == 0:
		return fmt.Sprintf("after %d hours", minutes/60)
	case minutes == 1:
		return "after 1 minute"
	default:
		return fmt.Sprintf("after %d minutes", minutes)
	}
}
