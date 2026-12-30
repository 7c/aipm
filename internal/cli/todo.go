package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/core"
)

// The main copy of a project's todo list is its TODO.md (todofile.go); the board in AIPM
// mirrors it. `aipm todo` is how an agent, or a person in a terminal, reads the board's list
// and works on it; `aipm todo sync` brings the two together.

const todoUsage = `aipm todo [--for OWNER] [--all] [--json]                 what is to be done, grouped by who it is for
aipm todo add "title" [--for human|ai|system|NAME] [--every daily|weekly|monthly|3d|2w|6m]
              [--due YYYY-MM-DD] [--why TEXT] [--note TEXT] [--meta key=value]... [--item PATH] [--ref KEY]
                                for the human it needs --why: why this is theirs to do, and what waits on it
aipm todo done <code>... [-m WORDS] [--not-needed]   tick off (a recurring todo rests and comes back),
                                or close as not needed any more; -m says why or what was done
aipm todo reply <code> WORDS    answer the human on the todo: your words are shown to them
aipm todo reopen <code>...      open again
aipm todo edit <code> [--title T] [--for OWNER] [--every RHYTHM | --once] [--due DATE | --no-due] [--why TEXT] [--note TEXT] [--meta key=value]...
aipm todo rm <code>...          remove
aipm todo sync                  mirror the project's TODO.md, the main copy of the list, on the board
aipm todo sync -f TODO.md|todos.json|- [--prune]   mirror another file, or a list as JSON: ` + todosShape

// todosShape is what a file with a todo list looks like.
const todosShape = `{"todos":[{"ref":"key","title":"...","owner":"ai","done":false}]}`

var everyRe = regexp.MustCompile(`^(\d+)\s*(d|day|days|w|week|weeks|m|month|months)$`)

// parseEvery reads a rhythm such as "weekly", "3d" or "2 weeks".
func parseEvery(raw string) (*gen.TodoRecurrence, error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	switch v {
	case "daily", "day":
		v = "1d"
	case "weekly", "week":
		v = "1w"
	case "monthly", "month":
		v = "1m"
	}
	m := everyRe.FindStringSubmatch(v)
	if m == nil {
		return nil, fmt.Errorf("%q is not a rhythm: use daily, weekly, monthly, or a number with d, w or m (3d, 2w, 6m)", raw)
	}
	n, _ := strconv.Atoi(m[1])
	if n < 1 {
		return nil, fmt.Errorf("%q is not a rhythm: the number must be at least 1", raw)
	}
	unit := map[byte]gen.TodoRecurrenceUnit{'d': gen.Day, 'w': gen.Week, 'm': gen.Month}[m[2][0]]
	return &gen.TodoRecurrence{Every: n, Unit: unit}, nil
}

// parseDue reads when something is due. A day alone is kept as its noon: that is the same day for a
// human in nearly every other time zone, and it is not overdue as soon as it begins.
func parseDue(raw string) (*time.Time, error) {
	raw = strings.TrimSpace(raw)
	if t, err := time.ParseInLocation(time.DateOnly, raw, time.Local); err == nil {
		t = time.Date(t.Year(), t.Month(), t.Day(), 12, 0, 0, 0, time.Local)
		return &t, nil
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04"} {
		if t, err := time.ParseInLocation(layout, raw, time.Local); err == nil {
			return &t, nil
		}
	}
	return nil, fmt.Errorf("%q is not a date: use YYYY-MM-DD", raw)
}

func parseMeta(pairs []string) (*map[string]string, error) {
	if len(pairs) == 0 {
		return nil, nil
	}
	out := map[string]string{}
	for _, pair := range pairs {
		k, v, ok := strings.Cut(pair, "=")
		if !ok || strings.TrimSpace(k) == "" {
			return nil, usageError(`--meta takes key=value, for example --meta file=README.md`)
		}
		out[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	return &out, nil
}

func todoWords(st style, t gen.Todo) string { return st.named(t.Title, t.Code) }

// until says how far away a time is: "in 3d", "2h overdue", "now".
func until(t time.Time) string {
	d := time.Until(t)
	late := d < 0
	if late {
		d = -d
	}
	var span string
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		span = fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		span = fmt.Sprintf("%dh", int(d.Hours()))
	default:
		span = fmt.Sprintf("%dd", int(d.Hours()/24))
	}
	if late {
		return span + " overdue"
	}
	return "in " + span
}

func ownerHeading(owner string) string {
	switch owner {
	case "human":
		return "FOR THE HUMAN"
	case "ai":
		return "FOR AGENTS"
	case "system":
		return "FOR THE SYSTEM"
	}
	return "FOR " + strings.ToUpper(owner)
}

func ownerRank(owner string) int {
	switch owner {
	case "human":
		return 0
	case "ai":
		return 1
	case "system":
		return 2
	}
	return 3
}

// day is the calendar day of a time here, as TODO.md writes it.
func day(t time.Time) string { return t.Local().Format("2006-01-02") }

// waited says how long ago a time is, without "ago": "4d". Under a minute it is nothing yet.
func waited(since time.Time) string {
	span, past := strings.CutSuffix(until(since), " overdue")
	if !past {
		return ""
	}
	return span
}

func todoLine(st style, t gen.Todo) string {
	mark := "☐"
	switch t.State {
	case gen.TodoStateDone:
		mark = st.ok("✔")
	case gen.TodoStateResting:
		mark = st.dim("↻")
	}
	line := fmt.Sprintf("  %s %s %s", mark, t.Title, st.ref("("+t.Code+")"))
	var extra []string // each painted by itself: a colour inside a dimmed text would end both
	add := func(part string) { extra = append(extra, st.dim(part)) }
	if t.Recurrence != nil {
		add(core.RecurrenceWords(t.Recurrence))
	}
	switch {
	case t.State == gen.TodoStateResting && t.DueAt != nil:
		add("back " + day(*t.DueAt) + ", " + until(*t.DueAt))
	case t.State == gen.TodoStateOpen && t.DueAt != nil && (t.Recurrence == nil || t.DoneAt != nil):
		if due := "due " + day(*t.DueAt) + ", " + until(*t.DueAt); time.Until(*t.DueAt) < 0 {
			extra = append(extra, st.warn(due))
		} else {
			add(due)
		}
	}
	if t.ItemPath != nil && t.ItemTitle != nil {
		add(fmt.Sprintf("about %s (%s)", *t.ItemTitle, *t.ItemPath))
	}
	if t.RevisionAskedAt != nil {
		add("the human asks for a revised version")
	}
	keys := make([]string, 0, len(t.Metadata))
	for k := range t.Metadata {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		add(k + "=" + t.Metadata[k])
	}
	if notNeeded(t) {
		add("not needed")
	}
	if !t.CreatedAt.IsZero() {
		added := "added " + day(t.CreatedAt)
		// One that came back waits since then, which its due date says.
		if span := waited(t.CreatedAt); span != "" && t.State == gen.TodoStateOpen && (t.Recurrence == nil || t.DoneAt == nil) {
			added += ", waiting " + span
		}
		add(added)
	}
	if t.DoneAt != nil && t.State != gen.TodoStateOpen {
		if notNeeded(t) {
			add("closed " + day(*t.DoneAt))
		} else {
			add("done " + day(*t.DoneAt))
		}
	}
	if t.LaterUntil != nil {
		add("the human put it off, back " + until(*t.LaterUntil))
	}
	if len(extra) > 0 {
		line += "  " + strings.Join(extra, st.dim(" · "))
	}
	return line + exchangeLines(st, t)
}

func notNeeded(t gen.Todo) bool {
	return t.Resolution != nil && *t.Resolution == gen.TodoResolutionNotNeeded
}

// exchangeLines shows the last words between the human and agents about a todo, below it.
func exchangeLines(st style, t gen.Todo) string {
	const shown = 3
	replies := t.Replies
	var b strings.Builder
	if len(replies) > shown {
		fmt.Fprintf(&b, "\n      %s", st.dim(fmt.Sprintf("… %d earlier", len(replies)-shown)))
		replies = replies[len(replies)-shown:]
	}
	for _, r := range replies {
		who := "agent"
		if r.Human {
			who = "human"
		}
		words := strings.Join(strings.Fields(r.Text), " ")
		switch {
		case r.Kind == gen.TodoReplyKindRevise && words == "":
			words = "asks for a revised version"
		case r.Kind == gen.TodoReplyKindRevise:
			words = "asks for a revised version: " + words
		case r.Kind == gen.TodoReplyKindRevised && r.Before != nil:
			words = "reworded it; before: " + strings.Join(strings.Fields(*r.Before), " ")
		case r.Kind == gen.TodoReplyKindRevised:
			words = "reworded it"
		case r.Kind == gen.TodoReplyKindNotNeeded && words == "":
			words = "closed it as not needed"
		case r.Kind == gen.TodoReplyKindNotNeeded:
			words = "not needed: " + words
		case r.Kind == gen.TodoReplyKindDone:
			words = "done: " + words
		}
		fmt.Fprintf(&b, "\n      %s %s", st.dim("↳ "+who+", "+ago(r.CreatedAt)+":"), clipWords(words, 160))
	}
	return b.String()
}

// clipWords shortens text to n characters at most, ending in "…".
func clipWords(text string, n int) string {
	r := []rune(text)
	if len(r) <= n {
		return text
	}
	return strings.TrimSpace(string(r[:n-1])) + "…"
}

// printTodos writes the list in sections: per owner what is to be done, then what rests,
// then (when asked) what is done.
func printTodos(w io.Writer, st style, todos []gen.Todo, all bool, started *bool) {
	byOwner := map[string][]gen.Todo{}
	var resting, done []gen.Todo
	for _, t := range todos {
		switch t.State {
		case gen.TodoStateOpen:
			byOwner[t.Owner] = append(byOwner[t.Owner], t)
		case gen.TodoStateResting:
			resting = append(resting, t)
		default:
			done = append(done, t)
		}
	}
	owners := make([]string, 0, len(byOwner))
	for o := range byOwner {
		owners = append(owners, o)
	}
	sort.Slice(owners, func(i, j int) bool {
		if ownerRank(owners[i]) != ownerRank(owners[j]) {
			return ownerRank(owners[i]) < ownerRank(owners[j])
		}
		return owners[i] < owners[j]
	})
	for _, o := range owners {
		st.section(w, ownerHeading(o), started)
		for _, t := range byOwner[o] {
			fmt.Fprintln(w, todoLine(st, t))
		}
	}
	if len(resting) > 0 {
		st.section(w, "RESTING (done for now, they come back)", started)
		for _, t := range resting {
			fmt.Fprintln(w, todoLine(st, t)+st.dim("  · for "+t.Owner))
		}
	}
	if all && len(done) > 0 {
		st.section(w, "DONE", started)
		for _, t := range done {
			fmt.Fprintln(w, todoLine(st, t)+st.dim("  · for "+t.Owner))
		}
	}
	if len(owners) == 0 && len(resting) == 0 && !(all && len(done) > 0) {
		fmt.Fprintln(w, st.prose("  Nothing to do. Add one with: aipm todo add \"title\""))
	}
}

func (a *app) todoList(ctx context.Context, handle, owner string) ([]gen.Todo, error) {
	path := "/api/v1/projects/" + handle + "/todos"
	if owner != "" {
		path += "?owner=" + url.QueryEscape(owner)
	}
	var list []gen.Todo
	return list, a.c.Do(ctx, "GET", path, nil, &list)
}

// todoByCode finds a todo of the project by its code (T4) or id.
func (a *app) todoByCode(ctx context.Context, handle, code string) (gen.Todo, error) {
	list, err := a.todoList(ctx, handle, "")
	if err != nil {
		return gen.Todo{}, err
	}
	for _, t := range list {
		if strings.EqualFold(t.Code, code) || t.Id == code {
			return t, nil
		}
	}
	return gen.Todo{}, fmt.Errorf("no todo %s in this project (see: aipm todo --all)", code)
}

// todoFilePath is the file that `aipm todo sync` reads: the one that was named, else the
// TODO.md at the root of the project, as long as that is the project the caller means.
func (a *app) todoFilePath(ctx context.Context, p *gen.Project, file string) (string, error) {
	if a.NoCwd {
		return "", errors.New("AIPM runs on the server here and cannot read the TODO.md of your project: give its list in todos, each entry with its code (T5) or a key of your own as ref")
	}
	if file != "" {
		if !filepath.IsAbs(file) {
			file = filepath.Join(a.Cwd, file)
		}
		_, err := os.Stat(file)
		return file, err
	}
	if here, err := a.lookupHere(ctx); err != nil || here.Id != p.Id {
		return "", fmt.Errorf("this directory is not the project %s (%s), so its TODO.md is not that project's. Say which file it is: aipm todo sync -f PATH/TODO.md --project %s", p.Name, p.Handle, p.Handle)
	}
	return findTodoFile(ProjectRoot(a.Cwd)), nil
}

// notesWithWhy are the notes of a new todo with its why as their first paragraph. The command
// writes it there itself: a server from before the rule knows no field for it.
func notesWithWhy(notes, why string) (string, error) {
	// Trimmed first, as they are stored: a first line that is indented is not code.
	if notes = strings.TrimSpace(notes); core.SaysWhy(notes) {
		return "", errors.New("this todo says why twice: in --why, and in a paragraph of --note that begins with \"Why:\". Say it once")
	}
	return core.WithWhy(notes, why), nil
}

func (a *app) cmdTodo(args []string) error {
	flags, pos := parse(args, "for", "every", "due", "note", "why", "meta", "item", "ref", "title", "f", "file", "project", "m", "message")
	ctx := context.Background()
	st := a.look()
	verb := ""
	if len(pos) > 0 {
		verb, pos = pos[0], pos[1:]
	}
	p, err := a.lookup(ctx, flags)
	if err != nil {
		return err
	}
	base := "/api/v1/projects/" + p.Handle + "/todos"

	var recurrence *gen.TodoRecurrence
	if v := first(flags, "every"); v != "" {
		if recurrence, err = parseEvery(v); err != nil {
			return err
		}
	}
	var due *time.Time
	if v := first(flags, "due"); v != "" {
		if due, err = parseDue(v); err != nil {
			return err
		}
	}
	meta, err := parseMeta(flags["meta"])
	if err != nil {
		return err
	}

	switch verb {
	case "", "list":
		list, err := a.todoList(ctx, p.Handle, first(flags, "for"))
		if err != nil {
			return err
		}
		all := first(flags, "all") != ""
		if first(flags, "json") != "" {
			if !all {
				kept := list[:0]
				for _, t := range list {
					if t.State != gen.TodoStateDone {
						kept = append(kept, t)
					}
				}
				list = kept
			}
			enc := json.NewEncoder(a.Stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(list)
		}
		started := false
		fmt.Fprintf(a.Stdout, "%s %s\n", st.bold("Todos of "+p.Name), st.ref("("+p.Handle+")"))
		printTodos(a.Stdout, st, list, all, &started)
		return nil

	case "add":
		title := strings.Join(pos, " ")
		if strings.TrimSpace(title) == "" {
			return usageError(todoUsage)
		}
		in := gen.TodoCreate{Title: title, Recurrence: recurrence, DueAt: due, Metadata: meta}
		for name, target := range map[string]**string{"for": &in.Owner, "note": &in.Notes, "item": &in.Item, "ref": &in.Ref} {
			if v := first(flags, name); v != "" {
				*target = &v
			}
		}
		if why := first(flags, "why"); why != "" {
			notes, err := notesWithWhy(deref(in.Notes), why)
			if err != nil {
				return err
			}
			in.Notes = &notes
		}
		var out gen.Todo
		if err := a.c.Do(ctx, "POST", base, in, &out); err != nil {
			return err
		}
		extra := ""
		if out.Recurrence != nil {
			extra = ", " + core.RecurrenceWords(out.Recurrence)
		}
		a.done("Todo %s added, for %s%s.\n", todoWords(st, out), out.Owner, extra)
		if asksTheHuman(out) {
			fmt.Fprintln(a.Stdout, "  "+askInstead(st, out))
		}
		return nil

	case "done", "reopen", "rm", "remove", "delete":
		if len(pos) == 0 {
			return usageError(todoUsage)
		}
		for _, code := range pos {
			t, err := a.todoByCode(ctx, p.Handle, code)
			if err != nil {
				return err
			}
			switch verb {
			case "done", "reopen":
				patch := gen.TodoPatch{Done: ptr(verb == "done")}
				if verb == "done" {
					if words := strings.TrimSpace(first(flags, "m") + first(flags, "message")); words != "" {
						patch.Reply = &words
					}
					if first(flags, "not-needed") != "" {
						patch.Done, patch.NotNeeded = nil, ptr(true)
					}
				}
				var out gen.Todo
				if err := a.c.Do(ctx, "PATCH", "/api/v1/todos/"+t.Id, patch, &out); err != nil {
					return err
				}
				// A server from before replies and closing ignores both.
				if out.Replies == nil && patch.NotNeeded != nil {
					return fmt.Errorf("the server is older than this command and cannot close %s as not needed: update and restart it", todoWords(st, out))
				}
				if out.Replies == nil && patch.Reply != nil {
					return fmt.Errorf("%s is done, but the server is older than this command and dropped your words: update and restart it, or tell the human in the chat", todoWords(st, out))
				}
				switch {
				case verb == "reopen":
					a.done("Todo %s is open again.\n", todoWords(st, out))
				case notNeeded(out):
					a.done("Todo %s is closed as not needed any more.\n", todoWords(st, out))
				case out.State == gen.TodoStateResting && out.DueAt != nil:
					a.done("Todo %s is done for now; it comes back %s (%s).\n", todoWords(st, out), until(*out.DueAt), core.RecurrenceWords(out.Recurrence))
				default:
					a.done("Todo %s is done.\n", todoWords(st, out))
				}
			default:
				if err := a.c.Do(ctx, "DELETE", "/api/v1/todos/"+t.Id, nil, nil); err != nil {
					return err
				}
				a.done("Todo %s removed.\n", todoWords(st, t))
			}
		}
		return nil

	case "reply":
		words := first(flags, "m") + first(flags, "message") // for words that begin with a dash
		if len(pos) > 1 {
			words = strings.Join(pos[1:], " ")
		}
		if len(pos) == 0 || strings.TrimSpace(words) == "" {
			return usageError("aipm todo reply <code> WORDS    answer the human on the todo: your words are shown to them")
		}
		t, err := a.todoByCode(ctx, p.Handle, pos[0])
		if err != nil {
			return err
		}
		var out gen.Todo
		if err := a.c.Do(ctx, "PATCH", "/api/v1/todos/"+t.Id, gen.TodoPatch{Reply: &words}, &out); err != nil {
			return err
		}
		if out.Replies == nil {
			return fmt.Errorf("the server is older than this command and dropped your words about %s: update and restart it, or tell the human in the chat", todoWords(st, out))
		}
		a.done("Your reply about todo %s is on the board, shown to the human.\n", todoWords(st, out))
		return nil

	case "edit":
		if len(pos) != 1 {
			return usageError(todoUsage)
		}
		t, err := a.todoByCode(ctx, p.Handle, pos[0])
		if err != nil {
			return err
		}
		patch := gen.TodoPatch{Recurrence: recurrence, DueAt: due, Metadata: meta}
		for name, target := range map[string]**string{"title": &patch.Title, "for": &patch.Owner, "note": &patch.Notes} {
			if v := first(flags, name); v != "" {
				*target = &v
			}
		}
		if why := first(flags, "why"); why != "" {
			// Into the details that come with it, or else into those that the todo has.
			from := t.Notes
			if patch.Notes != nil {
				from = strings.TrimSpace(*patch.Notes)
				if core.SaysWhy(from) {
					return errors.New("this todo says why twice: in --why, and in a paragraph of --note that begins with \"Why:\". Say it once")
				}
			}
			patch.Notes = ptr(core.WithWhy(from, why))
		}
		if first(flags, "once") != "" {
			patch.ClearRecurrence = ptr(true)
		}
		if first(flags, "no-due") != "" {
			patch.ClearDue = ptr(true)
		}
		var out gen.Todo
		if err := a.c.Do(ctx, "PATCH", "/api/v1/todos/"+t.Id, patch, &out); err != nil {
			return err
		}
		a.done("Todo %s changed.\n", todoWords(st, out))
		return nil

	case "sync":
		file := first(flags, "f")
		if file == "" {
			file = first(flags, "file")
		}
		prune, err := onOff(flags, "prune")
		if err != nil {
			return err
		}
		if file == "" || strings.EqualFold(filepath.Ext(file), ".md") {
			if prune {
				return usageError("--prune is for a list as JSON; todos that are no longer in a TODO.md are removed by their code: aipm todo rm <code>...")
			}
			if file, err = a.todoFilePath(ctx, p, file); err != nil {
				return err
			}
			return a.syncTodoFile(ctx, p, file)
		}
		var in gen.TodoSync
		if err := a.readJSONFile(file, "the todo list", todosShape, &in); err != nil {
			return err
		}
		if len(flags["prune"]) > 0 { // what is typed counts more than what the file says
			in.Prune = &prune
		}
		if in.Todos == nil {
			return fmt.Errorf(`there is no "todos" in the todo list. Expected: %s`, todosShape)
		}
		if len(in.Todos) == 0 && in.Prune != nil && *in.Prune {
			// A wrong or half-written list looks like this too.
			return errors.New("the todo list is empty, and pruning with it would remove every todo that was mirrored before. Nothing was changed. To remove todos on purpose: aipm todo rm <code>...")
		}
		var list []gen.Todo
		if err := a.c.Do(ctx, "PUT", base, in, &list); err != nil {
			return err
		}
		open := 0
		for _, t := range list {
			if t.State == gen.TodoStateOpen {
				open++
			}
		}
		a.done("Todo list mirrored: %d todos in %s, %d to be done.\n", len(list), st.bold(p.Name), open)
		return nil
	}
	return usageError(todoUsage)
}

// asksTheHuman says whether a todo is a question for the human in the clothes of a todo: such a
// thing is a decision (core.WhereToAsk). What the human wrote for themselves is theirs to word.
func asksTheHuman(t gen.Todo) bool {
	return t.Owner == "human" && t.CreatedBy != "human" && t.State == gen.TodoStateOpen && core.AsksAQuestion(t.Title)
}

// askInstead tells the agent that wrote such a todo what to do with it.
func askInstead(st style, t gen.Todo) string {
	return fmt.Sprintf("%s reads like a question for the human. What they have to choose or answer is a decision, and a todo is for what only they can do: "+
		"ask it with `aipm ask \"...\" --option key=\"...\" --recommend key`, then take the todo back with `aipm todo done %s --not-needed -m \"asked as a decision\"`.",
		st.named(t.Title, t.Code), t.Code)
}
