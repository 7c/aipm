package cli

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/core"
)

// levelTodoFile is the level of a server that can mirror a TODO.md (Health.level in the API).
const levelTodoFile = 2

// syncTodoFile mirrors a TODO.md on the board. The file is the main copy: what it says goes to
// the board. What happened on the board meanwhile comes back in two ways. AIPM adds to the file
// what cannot be wrong there (codes, ticks, todos that were added on the board); everything
// that would change or remove words of the file is said to the caller, who decides.
func (a *app) syncTodoFile(ctx context.Context, p *gen.Project, path string) error {
	name := filepath.Base(path)
	raw, err := os.ReadFile(path)
	missing := errors.Is(err, os.ErrNotExist)
	if err != nil && !missing {
		return err
	}
	if len(raw) > maxTodoFile {
		return fmt.Errorf("%s is too large for a todo list (%d KB, at most %d KB)", name, len(raw)>>10, maxTodoFile>>10)
	}
	var server gen.Health
	if err := a.c.Do(ctx, "GET", "/api/v1/health", nil, &server); err != nil {
		return err
	}
	if server.Level == nil || *server.Level < levelTodoFile {
		return fmt.Errorf("the server is AIPM %s and cannot mirror a %s yet. Installing a newer one is the human's job: tell them. The file stays the main copy meanwhile; nothing was changed", server.Version, name)
	}
	board, err := a.todoList(ctx, p.Handle, "")
	if err != nil {
		return err
	}
	if missing {
		raw = []byte("# TODO\n")
	}
	doc, err := parseTodoFile(raw)
	if err != nil {
		return fmt.Errorf("%s, %w", name, err)
	}

	// The first sync says what the file says now. New lines get their code from it.
	sum := sha256.Sum256(raw)
	in, refs, taken, unsent := doc.forBoard(board, fmt.Sprintf("todo.md-%x-", sum[:6]))
	// What was added on the board and no list ever had belongs in the file, and all that is to
	// be done when there is no file.
	var added []gen.Todo
	for _, t := range board {
		if !taken[t.Id] && (missing || !t.Listed) && t.State != gen.TodoStateDone {
			added = append(added, t)
		}
	}
	if len(added) > 0 && doc.open > 0 {
		return fmt.Errorf("%s, line %d: this code block or comment is never closed, so what comes after it is not read and nothing can be added. Close it and sync again; nothing was changed", name, doc.open)
	}
	if len(doc.entries)+len(added) == 0 && (missing || len(board) == 0) {
		where := "There is no todo in " + name
		if missing {
			where = "There is no " + name
		}
		fmt.Fprintf(a.Stdout, "%s, and nothing to be done on the board of %s. Write the list like this and sync again:\n\n%s", where, named(a.look(), p), todoFileShape)
		return nil
	}
	put := func(in gen.TodoSync) ([]gen.Todo, error) {
		if len(in.Todos) == 0 {
			return board, nil
		}
		var out []gen.Todo
		return out, a.c.Do(ctx, "PUT", "/api/v1/projects/"+p.Handle+"/todos", in, &out)
	}
	now, err := put(in)
	if err != nil {
		return err
	}
	r := doc.compare(a.look(), refs, taken, added, now)
	if r.edit.changed {
		text := r.edit.text()
		after, err := parseTodoFile([]byte(text))
		if err == nil {
			err = after.holds(doc, added)
		}
		if err != nil { // better no change than a file that says something else than it should
			return fmt.Errorf("%s was not changed, because AIPM would not read it right afterwards (%w). Please report this; the board has what the file says", name, err)
		}
		if missing {
			err = createTodoFile(path, text)
		} else {
			err = writeTodoFile(path, string(raw), text)
		}
		if err != nil {
			return fmt.Errorf("the board has what %s says, but the file could not be written: %w. Sync again", name, err)
		}
		// The second one says what AIPM has just written there. It changes nothing on the board,
		// but the server has to know that the file says it: else a todo that is opened again
		// later would look like one the file has just finished.
		in, _, _, _ := after.forBoard(now, "")
		if now, err = put(in); err != nil {
			return fmt.Errorf("%s is written, but the board did not hear of it: %w. Sync again", name, err)
		}
	}

	st, todo := a.look(), 0
	for _, t := range now {
		if t.State == gen.TodoStateOpen {
			todo++
		}
	}
	if missing {
		a.done("%s is written from the board of %s: %d to be done. It is the main copy from now on: commit it, and change it there.\n", st.bold(name), named(st, p), todo)
		return nil
	}
	a.done("%s is mirrored on the board of %s: %d to be done.\n", st.bold(name), named(st, p), todo)
	if unsent > 0 {
		fmt.Fprintln(a.Stdout, st.dim(fmt.Sprintf("  %d finished before AIPM knew of them stay in the file only.", unsent)))
	}
	started := true
	if len(r.written) > 0 {
		st.section(a.Stdout, "WRITTEN INTO "+name, &started)
		for _, w := range r.written {
			fmt.Fprintln(a.Stdout, "  "+w)
		}
	}
	if len(r.left) > 0 {
		st.section(a.Stdout, "LEFT TO YOU: "+name+" says something else than the board", &started)
		for _, l := range r.left {
			fmt.Fprintln(a.Stdout, l)
		}
	}
	if older := olderInList(st, now); older != "" {
		st.section(a.Stdout, older, &started)
		n := 0
		for _, t := range now {
			if t.NotInFormat == nil {
				continue
			}
			if n++; n > olderNamed {
				continue
			}
			fmt.Fprintf(a.Stdout, "  %s: %s\n", st.named(t.Title, t.Code), st.dim(measured(*t.NotInFormat)))
		}
		if n > olderNamed {
			fmt.Fprintln(a.Stdout, st.dim(fmt.Sprintf("  and %d more", n-olderNamed)))
		}
		fmt.Fprintln(a.Stdout, "  "+st.dim("shorten them in "+name+" and sync again; what is long belongs in a file of the project: name the file"))
		if saysNoWhy(now) {
			fmt.Fprintln(a.Stdout, "  "+st.dim(whyHint))
		}
	}
	// Said once, when the todo is new: the list is the agent's, and an old one may be meant as it is.
	before := make(map[string]bool, len(board))
	for _, t := range board {
		before[t.Id] = true
	}
	asked := false
	for _, t := range now {
		if before[t.Id] || !asksTheHuman(t) {
			continue
		}
		if !asked {
			st.section(a.Stdout, "A QUESTION FOR THE HUMAN IS A DECISION", &started)
			asked = true
		}
		fmt.Fprintln(a.Stdout, "  "+askInstead(st, t))
	}
	return nil
}

func named(st style, p *gen.Project) string { return st.named(p.Name, p.Handle) }

// holds checks a file that was just added to: it has all the todos it had, and the new ones
// say what they say on the board.
func (d *todoDoc) holds(before *todoDoc, added []gen.Todo) error {
	if len(d.entries) != len(before.entries)+len(added) {
		return fmt.Errorf("%d todos instead of %d", len(d.entries), len(before.entries)+len(added))
	}
	for _, t := range added {
		at := slices.IndexFunc(d.entries, func(e todoEntry) bool { return e.code == t.Code })
		if at < 0 {
			return fmt.Errorf("%s (%s) is missing", t.Title, t.Code)
		}
		if parts := d.entries[at].differs(t); len(parts) > 0 {
			return fmt.Errorf("%s (%s) differs in %s", t.Title, t.Code, strings.Join(parts, ", "))
		}
	}
	return nil
}

// forBoard is what the file says to the server. It also returns, for each line, the code or the
// ref its todo has there (empty when the line is not sent), which todos of the board the lines
// mean, and how many finished ones AIPM never knew. A new line gets a ref that starts with
// newRef, which names this text of the file: two agents that mirror it at once mean the same todo.
func (d *todoDoc) forBoard(board []gen.Todo, newRef string) (in gen.TodoSync, refs []string, taken map[string]bool, unsent int) {
	match, taken := d.match(board, newRef)
	in.Todos, refs = []gen.TodoSyncEntry{}, make([]string, len(d.entries))
	for i, e := range d.entries {
		t := match[i]
		if t == nil && e.done && e.code == "" {
			unsent++ // the file keeps it, the board needs no more than that
			continue
		}
		if t != nil && e.isAnother(*t) {
			refs[i] = t.Code // two todos with one code: neither may overwrite the other
			continue
		}
		entry := e.forBoard(t)
		if entry.Code != nil {
			refs[i] = *entry.Code
		} else {
			entry.Ref = e.newRef(newRef)
			refs[i] = entry.Ref
		}
		in.Todos = append(in.Todos, entry)
	}
	return in, refs, taken, unsent
}

// isAnother reports whether the line only happens to have the code of this todo: no list ever
// had the todo, and its words are others. That is so after AIPM lost its data, when something
// new got a code that the file still uses.
func (e todoEntry) isAnother(t gen.Todo) bool {
	return e.code != "" && !t.Listed && !strings.EqualFold(plainTitle(t.Title), e.title)
}

func (e todoEntry) newRef(prefix string) string { return fmt.Sprintf("%s%d", prefix, e.line+1) }

// match finds the todo on the board that each line of the file means: the one with its code,
// else the one this very line was sent as before (when its code could not be written), else the
// one with its title. A new line asks for a todo that is still to be done, and a finished one
// without a code must not tick off a todo that only has the same title.
func (d *todoDoc) match(board []gen.Todo, newRef string) ([]*gen.Todo, map[string]bool) {
	out, taken := make([]*gen.Todo, len(d.entries)), map[string]bool{}
	for _, fits := range []func(todoEntry, gen.Todo) bool{
		func(e todoEntry, t gen.Todo) bool { return e.code != "" && t.Code == e.code },
		func(e todoEntry, t gen.Todo) bool { return e.code == "" && deref(t.Ref) == e.newRef(newRef) },
		func(e todoEntry, t gen.Todo) bool {
			return e.code == "" && e.done == (t.State == gen.TodoStateDone) && strings.EqualFold(plainTitle(t.Title), e.title)
		},
	} {
		for i, e := range d.entries {
			for j := range board {
				if t := &board[j]; out[i] == nil && !taken[t.Id] && fits(e, *t) {
					out[i], taken[t.Id] = t, true
				}
			}
		}
	}
	return out, taken
}

// forBoard is what a line of the file says to the server. t is the todo it means, or nil.
func (e todoEntry) forBoard(t *gen.Todo) gen.TodoSyncEntry {
	out := gen.TodoSyncEntry{Title: e.title, Recurrence: e.every, Done: ptr(e.done)}
	if e.done && e.notNeeded {
		out.NotNeeded = ptr(true)
	}
	switch {
	case t != nil:
		out.Ref, out.Code = t.Code, &t.Code
		if plainTitle(t.Title) == e.title {
			out.Title = t.Title // the same words: the stars the board has in them stay
		}
	case e.code != "":
		out.Ref, out.Code = e.code, &e.code
	}
	// A part the file leaves out is empty there only once the file had this todo before.
	said := t != nil && t.Listed
	if e.notes != "" || said {
		out.Notes = ptr(e.notes)
		if t != nil && notesOf(*t) == e.notes {
			out.Notes = &t.Notes // the same but for spaces: as the board has them
		}
	}
	if len(e.meta) > 0 || said {
		meta := map[string]string{}
		maps.Copy(meta, e.meta)
		if t != nil && maps.Equal(metaOf(*t), meta) {
			meta = t.Metadata
		}
		out.Metadata = &meta
	}
	switch {
	case e.owner != "":
		out.Owner = ptr(e.owner)
	case t == nil:
		out.Owner = ptr("ai")
	}
	if said {
		out.ClearRecurrence, out.ClearDue = ptr(e.every == nil), ptr(e.due == "")
	}
	if e.due != "" {
		out.DueAt = localDay(e.due)
		if t != nil && dueDay(*t) == e.due {
			out.DueAt = t.DueAt
		}
	}
	return out
}

// differs says in which parts the board has something else than the file, in plain words.
func (e todoEntry) differs(t gen.Todo) []string {
	var out []string
	part := func(name string, same bool) {
		if !same {
			out = append(out, name)
		}
	}
	part("its words", e.title == plainTitle(t.Title))
	part("who it is for", e.owner == "" || strings.EqualFold(e.owner, t.Owner))
	part("how often it comes back", core.RecurrenceWords(e.every) == core.RecurrenceWords(t.Recurrence))
	part("when it is due", t.Recurrence != nil || e.due == dueDay(t))
	part("its notes", e.notes == notesOf(t))
	part("its details", maps.Equal(e.meta, metaOf(t)))
	return out
}

// metaOf is the metadata of a todo as a file can say it: each value on one line.
func metaOf(t gen.Todo) map[string]string {
	out := map[string]string{}
	for k, v := range t.Metadata {
		out[k] = strings.Join(strings.Fields(v), " ")
	}
	return out
}

// todoFileReport is what a sync has to write into the file and to say.
type todoFileReport struct {
	edit          *todoFileEdit
	written, left []string
}

// compare puts the file beside what the board has after the sync: what AIPM may add to the file
// goes into the edit, the rest is for the caller. added are the todos that go into the file.
func (d *todoDoc) compare(st style, refs []string, taken map[string]bool, added, now []gen.Todo) todoFileReport {
	r := todoFileReport{edit: d.edit()}
	write := func(t gen.Todo, text string) {
		r.written = append(r.written, st.named(t.Title, t.Code)+st.dim("  "+text))
	}
	type open struct {
		at    int // the line it is about, or -1
		text  string
		lines []string
	}
	var left []open
	say := func(at int, t gen.Todo, text string, lines ...string) {
		left = append(left, open{at, st.named(t.Title, t.Code) + " " + text, lines})
	}
	inFile := map[string]bool{}
	for i, e := range d.entries {
		if refs[i] == "" {
			continue
		}
		at := slices.IndexFunc(now, func(t gen.Todo) bool { return t.Code == refs[i] })
		if at < 0 {
			at = slices.IndexFunc(now, func(t gen.Todo) bool { return e.code == "" && deref(t.Ref) == refs[i] })
		}
		if at < 0 {
			if !e.done {
				say(e.line, gen.Todo{Title: e.title, Code: e.code}, "was removed on the board. Take the line out; to have it back there, take only its code away")
			}
			continue
		}
		t := now[at]
		inFile[t.Id] = true
		if e.isAnother(t) {
			say(e.line, gen.Todo{Title: e.title, Code: e.code}, "has the code of another todo that is new on the board, so neither was touched. Take the code away here to keep both. The one on the board is:", todoFileLines(t)...)
			continue
		}
		if e.code == "" {
			r.edit.addCode(e, t.Code)
			if taken[t.Id] {
				write(t, "its code")
			} else {
				write(t, "its code; it is new on the board")
			}
		}
		done, closed := t.State == gen.TodoStateDone, notNeeded(t) && !e.notNeeded
		switch {
		case done && e.done:
			if closed {
				r.edit.notNeeded(e)
				write(t, "closed as not needed on the board"+by(t.DoneBy))
			}
			continue // finished on both sides: how it was worded does not matter any more
		case done:
			r.edit.tick(e)
			if closed {
				r.edit.notNeeded(e)
				write(t, "closed as not needed on the board"+by(t.DoneBy))
				break
			}
			write(t, "ticked off on the board"+by(t.DoneBy))
		case e.done && e.notNeeded && t.State == gen.TodoStateResting && t.DoneBy != nil && *t.DoneBy == "human":
			say(e.line, t, "is not needed any more, but the human ticked off this round: it is closed as not needed once it is due again. Leave the line as it is")
		case e.done && !e.notNeeded && t.Recurrence != nil:
			say(e.line, t, "comes back "+core.RecurrenceWords(t.Recurrence)+": leave its box empty, and tick off a round with `aipm todo done <code>`")
		case e.done:
			say(e.line, t, "was opened again on the board: empty its box")
		}
		if parts := e.differs(t); len(parts) > 0 {
			say(e.line, t, "was changed on the board ("+strings.Join(parts, ", ")+"). There it says:", todoFileLines(t)...)
		}
	}
	r.edit.add(added)
	for _, t := range added {
		inFile[t.Id] = true
		write(t, "from the board, for "+t.Owner)
	}
	for _, t := range now {
		switch {
		case inFile[t.Id] || t.State == gen.TodoStateDone:
		case t.Owner == "human" && t.CreatedBy == "human":
			say(-1, t, "is not in the file any more, but the human wrote it and only they can remove it. Write it back:", todoFileLines(t)...)
		default:
			say(-1, t, "is on the board, but not in the file any more. Remove it with `aipm todo rm <code>` if that is meant, else write it back:", todoFileLines(t)...)
		}
	}
	for _, o := range left {
		where := "  "
		if o.at >= 0 {
			where = fmt.Sprintf("  line %d: ", r.edit.lineNow(o.at))
		}
		r.left = append(r.left, where+o.text)
		for _, l := range o.lines {
			r.left = append(r.left, "      "+l)
		}
	}
	return r
}

// by says who ticked a todo off.
func by(who *string) string {
	if who == nil || *who == "" {
		return ""
	}
	if *who == "human" {
		return " by the human"
	}
	return " by an agent"
}

// olderInList is the heading for the open todos that are from before the format and not in it,
// "" when there are none.
func olderInList(st style, todos []gen.Todo) string {
	n := 0
	for _, t := range todos {
		if t.NotInFormat != nil {
			n++
		}
	}
	switch n {
	case 0:
		return ""
	case 1:
		return "LEFT TO YOU: 1 open todo is from before the format and not in it"
	}
	return fmt.Sprintf("LEFT TO YOU: %d open todos are from before the format and not in it", n)
}
