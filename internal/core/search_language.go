package core

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/7c/aipm/internal/api/gen"
)

// The search language (the human, 2026-12-31: "a DSL language for search and +K"). One way to
// write what to look for and where, read here and nowhere else, so that the page and the palette
// mean the same by it.
//
//	nginx reload            has both words
//	"worker processes"      these words together
//	-staging                leaves out what has the word
//	nginx OR apache         either
//	in:0x955  in:billing    a project, by its handle or a piece of its name
//	kind:question,todo      only these kinds of things
//	by:me  by:agent         who wrote the part that has the words
//	where:answer            the part that has them
//	is:open                 how the thing stands: open, closed, answered
//	after:2026-12-01        when that part was written; also before: and on:, and 7d, 12h, 2w
//	also:audit              read the audit log too
//	sort:oldest             the oldest first
//
// A minus turns a qualifier around (-kind:activity). Only these keys are qualifiers: any other
// word with a colon is a word, as localhost:7717 is, and so is everything in double quotes.

const (
	searchWords    = 8   // words of one search, at most: to find and to leave out together
	searchShortest = 2   // characters of a word, at least
	searchLongest  = 300 // characters of the whole search
)

// SearchQuery is a search as it was read.
type SearchQuery struct {
	// Groups are the words to find. Every group has to be there: one word, or several of which
	// any one will do.
	Groups [][]string
	// Without are the words that what is found must not have anywhere.
	Without []string
	// Audit asks for the audit log too; Oldest for the oldest first.
	Audit, Oldest bool

	kinds, notKinds []gen.SearchKind
	in, notIn       []string // projects as they were written
	by, notBy       []string
	where, notWhere []string
	is, notIs       []string
	after, before   time.Time
	day             string // the day, when the times are one whole day

	// Once the projects are looked up: their ids, and what they are called.
	projects, notProjects         map[string]bool
	projectsSaid, notProjectsSaid []string
}

// searchKeys are the qualifiers. There are no other names for them: each one more is one more
// word with a colon that cannot be looked for without quotes.
var searchKeys = map[string]bool{"in": true, "kind": true, "by": true, "where": true, "is": true, "after": true, "before": true, "on": true, "also": true, "sort": true}

// SearchKeys are the qualifiers of the search language, in the order they are explained.
func SearchKeys() []string {
	return []string{"in", "kind", "by", "where", "is", "after", "before", "on", "also", "sort"}
}

// searchKindNames are the kinds as a human says them.
var searchKindNames = map[string]gen.SearchKind{
	"project": gen.SearchProject, "projects": gen.SearchProject,
	"plan": gen.SearchPlan, "plans": gen.SearchPlan,
	"item": gen.SearchItem, "items": gen.SearchItem, "module": gen.SearchItem, "modules": gen.SearchItem, "phase": gen.SearchItem, "phases": gen.SearchItem,
	"decision": gen.SearchDecision, "decisions": gen.SearchDecision, "question": gen.SearchDecision, "questions": gen.SearchDecision,
	"todo": gen.SearchTodo, "todos": gen.SearchTodo,
	"message": gen.SearchMessage, "messages": gen.SearchMessage, "words": gen.SearchMessage,
	"event": gen.SearchEvent, "events": gen.SearchEvent, "activity": gen.SearchEvent,
	"finding": gen.SearchFinding, "findings": gen.SearchFinding, "security": gen.SearchFinding,
	"feedback": gen.SearchFeedback, "feedbacks": gen.SearchFeedback,
	"rule": gen.SearchRule, "rules": gen.SearchRule,
	"audit": gen.SearchAudit, "log": gen.SearchAudit,
}

// searchKindSaid is each kind as the reading back of a search names it.
var searchKindSaid = map[gen.SearchKind][2]string{ // only …, no …
	gen.SearchProject: {"projects", "projects"}, gen.SearchPlan: {"plans", "plans"}, gen.SearchItem: {"modules and phases", "modules or phases"},
	gen.SearchDecision: {"questions", "questions"}, gen.SearchTodo: {"todos", "todos"}, gen.SearchMessage: {"your words", "none of your words"},
	gen.SearchEvent: {"activity", "activity"}, gen.SearchFinding: {"security findings", "security findings"}, gen.SearchFeedback: {"feedback", "feedback"}, gen.SearchRule: {"house rules", "house rules"},
	gen.SearchAudit: {"the audit log", "audit log"},
}

// searchWheres are the parts that things have, as the hits name them.
var searchWheres = []string{"title", "question", "background", "options", "answer", "revision", "what changed", "earlier version", "closing note", "details", "metadata",
	"exchange", "goal", "document", "summary", "note", "your note", "what it is about", "tags", "your words", "activity", "project", "rule", "request",
	"body", "what it gives", "workaround", "labels"}

// whereIs says whether a part is the one that a search names: by its name, or by a word of it
// (note is also a closing note). The question is the title of what was asked.
func whereIs(part, named string) bool {
	if part == named || named == "title" && part == "question" {
		return true
	}
	for _, w := range strings.Fields(part) {
		if w == named {
			return true
		}
	}
	return false
}

// byIs says whether a part was written by whom a search names.
func byIs(author, named string) bool {
	switch named {
	case ownerHuman:
		return author == ownerHuman
	case unnamedAgent:
		return author != "" && author != ownerHuman && author != ownerSystem
	}
	return strings.Contains(strings.ToLower(author), named)
}

type searchToken struct {
	not, quoted bool
	key, value  string
}

// searchTokens parts a search at its spaces, of any kind. What is in double quotes is one piece
// with its spaces, as a word or as the value of a qualifier.
func searchTokens(query string) []searchToken {
	var out []searchToken
	// A phone and some keyboards write quotes as curly ones: they mean the same here.
	rest := strings.TrimSpace(curlyQuotes.Replace(query))
	quotedUpTo := func(from string) (string, string) {
		inside, after, closed := strings.Cut(from, `"`)
		if !closed {
			after = ""
		}
		return inside, after
	}
	for rest != "" {
		var tok searchToken
		// One minus in front leaves out. Two begin a word, as they begin a flag.
		if next, size := utf8.DecodeRuneInString(rest[1:]); rest[0] == '-' && size > 0 && next != '-' && !unicode.IsSpace(next) {
			tok.not, rest = true, rest[1:]
		}
		if after, ok := strings.CutPrefix(rest, `"`); ok {
			tok.value, rest = quotedUpTo(after)
			tok.quoted = true
		} else {
			end := strings.IndexFunc(rest, unicode.IsSpace)
			if end < 0 {
				end = len(rest)
			}
			piece := rest[:end]
			if key, value, ok := strings.Cut(piece, ":"); ok && searchKeys[strings.ToLower(key)] {
				tok.key = strings.ToLower(key)
				if after, quoted := strings.CutPrefix(rest[len(key)+1:], `"`); quoted {
					tok.value, rest = quotedUpTo(after)
					tok.quoted = true
				} else {
					tok.value, rest = value, rest[end:]
				}
			} else {
				tok.value, rest = piece, rest[end:]
			}
		}
		out = append(out, tok)
		rest = strings.TrimSpace(rest)
	}
	return out
}

var curlyQuotes = strings.NewReplacer("“", `"`, "”", `"`, "„", `"`, "«", `"`, "»", `"`)

var searchAgo = regexp.MustCompile(`^([0-9]{1,4})(h|d|w)$`)

// searchWhen reads a time of the search language: a day, a time, today, yesterday, or how long
// ago. All in UTC, as the hits say their times. day says that it is a whole day.
func searchWhen(value string, now time.Time) (at time.Time, day bool, err error) {
	now = now.UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	v := strings.ToLower(strings.TrimSpace(value))
	switch v {
	case "today":
		return today, true, nil
	case "yesterday":
		return today.Add(-24 * time.Hour), true, nil
	}
	if m := searchAgo.FindStringSubmatch(v); m != nil {
		n, _ := strconv.Atoi(m[1])
		unit := map[string]time.Duration{"h": time.Hour, "d": 24 * time.Hour, "w": 7 * 24 * time.Hour}[m[2]]
		return now.Add(-time.Duration(n) * unit), false, nil
	}
	if t, err := time.Parse("2006-01-02", v); err == nil {
		return t, true, nil
	}
	for _, layout := range []string{"2006-01-02T15:04", "2006-01-02T15:04:05", time.RFC3339} {
		if t, err := time.Parse(layout, strings.ToUpper(v)); err == nil {
			return t.UTC(), false, nil
		}
	}
	return at, false, fmt.Errorf("no time")
}

// ParseSearch reads a search in the search language. now is what "7d" and "today" count from.
func ParseSearch(query string, now time.Time) (*SearchQuery, error) {
	query = strings.TrimSpace(query)
	if utf8.RuneCountInString(query) > searchLongest {
		return nil, errBad("a search has at most %d characters", searchLongest)
	}
	q := &SearchQuery{}
	const orBetween = `OR stands between two words, as in: nginx OR apache`
	tokens := searchTokens(query)
	// A word to find, not left out: what OR can stand beside.
	isWord := func(i int) bool {
		return i >= 0 && i < len(tokens) && tokens[i].key == "" && !tokens[i].not && (tokens[i].quoted || tokens[i].value != "OR") && plain(tokens[i].value) != ""
	}
	either := false
	for i, tok := range tokens {
		if tok.key == "" {
			if !tok.quoted && !tok.not && tok.value == "OR" {
				if !isWord(i-1) || !isWord(i+1) {
					return nil, errBad("%s", orBetween)
				}
				either = true
				continue
			}
			word := plain(tok.value)
			switch {
			case word == "":
			case tok.not:
				if !containsString(q.Without, word) {
					q.Without = append(q.Without, word)
				}
			case either:
				last := len(q.Groups) - 1
				if !containsString(q.Groups[last], word) {
					q.Groups[last] = append(q.Groups[last], word)
				}
			default:
				q.Groups = append(q.Groups, []string{word})
			}
			either = false
			continue
		}
		if err := q.qualify(tok, now); err != nil {
			return nil, err
		}
	}
	words := append([]string{}, q.Without...)
	for _, g := range q.Groups {
		words = append(words, g...)
	}
	for _, w := range words {
		if utf8.RuneCountInString(w) < searchShortest {
			return nil, errBad("%q is too short to look for: a word has at least %d characters", w, searchShortest)
		}
	}
	narrowed := len(q.kinds)+len(q.notKinds)+len(q.in)+len(q.notIn)+len(q.by)+len(q.notBy)+len(q.where)+len(q.notWhere)+len(q.is)+len(q.notIs) > 0 || !q.after.IsZero() || !q.before.IsZero()
	switch {
	case len(q.Groups) == 0 && !narrowed:
		return nil, errBad("say what to look for: one to %d words, or a qualifier such as in:, kind: or by:", searchWords)
	case len(words) > searchWords:
		return nil, errBad("a search has at most %d words, not %d: put words that belong together in double quotes", searchWords, len(words))
	case !q.after.IsZero() && !q.before.IsZero() && !q.before.After(q.after):
		return nil, errBad("the time that the search asks for ends before it begins: after %s, before %s", q.after.Format("2006-01-02 15:04"), q.before.Format("2006-01-02 15:04"))
	}
	return q, nil
}

// qualify takes one qualifier into the search.
func (q *SearchQuery) qualify(tok searchToken, now time.Time) error {
	values := []string{strings.TrimSpace(tok.value)}
	if !tok.quoted {
		values = values[:0]
		for _, v := range strings.Split(tok.value, ",") {
			if v = strings.TrimSpace(v); v != "" {
				values = append(values, v)
			}
		}
	}
	if len(values) == 0 || values[0] == "" {
		examples := map[string]string{"in": "in:0x955 or in:billing", "kind": "kind:question,todo", "by": "by:me or by:agent", "where": "where:answer", "is": "is:open",
			"after": "after:2026-12-01 or after:7d", "before": "before:2026-12-31", "on": "on:2026-12-30", "also": "also:audit", "sort": "sort:oldest"}
		return errBad("%s: needs a value, as in %s", tok.key, examples[tok.key])
	}
	add := func(yes, no *[]string, v string) {
		to := yes
		if tok.not {
			to = no
		}
		if !containsString(*to, v) {
			*to = append(*to, v)
		}
	}
	switch tok.key {
	case "after", "before", "on", "also", "sort":
		if tok.not {
			return errBad("a minus does not go with %s:", tok.key)
		}
	}
	for _, value := range values {
		low := strings.ToLower(value)
		switch tok.key {
		case "in":
			add(&q.in, &q.notIn, value)
		case "kind":
			kind, ok := searchKindNames[low]
			if !ok {
				return errBad("%q is no kind of thing to search: question, todo, plan, item, words, activity, finding, feedback, project, rule or audit", clip(value, 40))
			}
			to := &q.kinds
			if tok.not {
				to = &q.notKinds
			}
			known := false
			for _, k := range *to {
				known = known || k == kind
			}
			if !known {
				*to = append(*to, kind)
			}
		case "by":
			switch low {
			case "me", "human", "you", "mine", "myself":
				low = ownerHuman
			case "agent", "agents", "ai":
				low = unnamedAgent
			}
			add(&q.by, &q.notBy, low)
		case "where":
			named := strings.Join(strings.Fields(strings.NewReplacer("-", " ", "_", " ").Replace(low)), " ")
			known := false
			for _, w := range searchWheres {
				known = known || whereIs(w, named)
			}
			if !known {
				return errBad("%q is no part of a thing: %s", clip(value, 40), strings.Join(searchWheres, ", "))
			}
			add(&q.where, &q.notWhere, named)
		case "is":
			switch low {
			case "done":
				low = "closed"
			case "open", "closed", "answered":
			default:
				return errBad("is: takes open, closed or answered, not %q", clip(value, 40))
			}
			add(&q.is, &q.notIs, low)
		case "after", "before", "on":
			at, day, err := searchWhen(value, now)
			if err != nil {
				return errBad("%s: takes a day (2026-12-30), a time (2026-12-30T05:40), today, yesterday, or how long ago (7d, 12h, 2w), not %q", tok.key, clip(value, 40))
			}
			from, to := at, at
			switch tok.key {
			case "after":
				to = time.Time{}
			case "before":
				from = time.Time{}
			default:
				if !day {
					return errBad("on: takes a day, such as on:2026-12-30, on:today or on:yesterday, not %q", clip(value, 40))
				}
				to = at.Add(24 * time.Hour)
				q.day = at.Format("2006-01-02")
			}
			// Of two bounds the narrower one holds.
			if !from.IsZero() && from.After(q.after) {
				q.after = from
			}
			if !to.IsZero() && (q.before.IsZero() || to.Before(q.before)) {
				q.before = to
			}
		case "also":
			if low != "audit" {
				return errBad("also: takes audit, for the audit log, not %q", clip(value, 40))
			}
			q.Audit = true
		case "sort":
			switch low {
			case "oldest", "old":
				q.Oldest = true
			case "newest", "new":
				q.Oldest = false
			default:
				return errBad("sort: takes oldest or newest, not %q", clip(value, 40))
			}
		}
	}
	return nil
}

// Words are the words to find, as a page marks them in what was found.
func (q *SearchQuery) Words() []string {
	out := []string{}
	for _, g := range q.Groups {
		out = append(out, g...)
	}
	return out
}

// HasWords says whether a text has the words of the search: of every group one, and none of
// those to leave out.
func (q *SearchQuery) HasWords(text string) bool {
	text = plain(text)
	return q.found(text) && !q.leftOut(text)
}

// found says whether a text, as it is looked through, has one word of every group.
func (q *SearchQuery) found(text string) bool {
	for _, group := range q.Groups {
		has := false
		for _, w := range group {
			has = has || strings.Contains(text, w)
		}
		if !has {
			return false
		}
	}
	return true
}

func (q *SearchQuery) leftOut(text string) bool {
	for _, w := range q.Without {
		if strings.Contains(text, w) {
			return true
		}
	}
	return false
}

// PartPasses says whether a part of a thing is one that the search reads: by who wrote it, by
// what part it is, and by when it was written. A part without a time is none when a time is asked.
func (q *SearchQuery) PartPasses(where, by string, at time.Time) bool {
	any := func(all []string, is func(string) bool) bool {
		for _, v := range all {
			if is(v) {
				return true
			}
		}
		return false
	}
	wrote := func(named string) bool { return byIs(by, named) }
	stands := func(named string) bool { return whereIs(where, named) }
	switch {
	case len(q.by) > 0 && !any(q.by, wrote), any(q.notBy, wrote):
		return false
	case len(q.where) > 0 && !any(q.where, stands), any(q.notWhere, stands):
		return false
	case q.after.IsZero() && q.before.IsZero():
		return true
	case at.IsZero():
		return false
	}
	return !at.Before(q.after) && (q.before.IsZero() || at.Before(q.before))
}

// KindPasses says whether the search reads things of a kind at all.
func (q *SearchQuery) KindPasses(kind gen.SearchKind) bool {
	has := func(all []gen.SearchKind) bool {
		for _, k := range all {
			if k == kind {
				return true
			}
		}
		return false
	}
	return (len(q.kinds) == 0 || has(q.kinds)) && !has(q.notKinds)
}

// WantsAudit says whether the audit log is read: asked for with the search or beside it, and not
// left out by it.
func (q *SearchQuery) WantsAudit(asked bool) bool {
	named := false
	for _, k := range q.kinds {
		named = named || k == gen.SearchAudit
	}
	return (asked || q.Audit || named) && q.KindPasses(gen.SearchAudit)
}

// StatePasses says whether a thing that stands like this is one that the search reads. state is
// what it is, in words: "open", "closed", "closed answered", or "" for what has no state.
func (q *SearchQuery) StatePasses(state string) bool {
	is := strings.Fields(state)
	any := func(all []string) bool {
		for _, v := range all {
			if containsString(is, v) {
				return true
			}
		}
		return false
	}
	return (len(q.is) == 0 || any(q.is)) && !any(q.notIs)
}

// ProjectPasses says whether a thing of this project is one that the search reads. id is empty
// for what belongs to no project, or to one that is gone.
func (q *SearchQuery) ProjectPasses(id string) bool {
	return (q.projects == nil || q.projects[id]) && !q.notProjects[id]
}

// oneProject is the project that the search is narrowed to, when it is exactly one.
func (q *SearchQuery) oneProject() string {
	if len(q.projects) != 1 {
		return ""
	}
	for id := range q.projects {
		return id
	}
	return ""
}

// lookUpProjects finds the projects that the search names: each by its handle, its id, or a piece
// of its name. A piece that several names have means all of them.
func (q *SearchQuery) lookUpProjects(all map[string]*projectRow) error {
	sorted := make([]*projectRow, 0, len(all))
	for _, p := range all {
		sorted = append(sorted, p)
	}
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Name+sorted[i].Handle < sorted[j].Name+sorted[j].Handle })
	find := func(named []string) (map[string]bool, []string, error) {
		ids, said := map[string]bool{}, []string{}
		for _, name := range named {
			found := false
			for _, p := range sorted {
				if strings.EqualFold(p.Handle, name) || p.ID == name || strings.Contains(plain(p.Name), plain(name)) {
					if found = true; !ids[p.ID] {
						ids[p.ID] = true
						said = append(said, p.label())
					}
				}
			}
			if !found {
				return nil, nil, errBad("no project is called %q: in: takes a handle such as 0x955, or a piece of a project's name", clip(name, 60))
			}
		}
		return ids, said, nil
	}
	var err error
	if len(q.in) > 0 {
		if q.projects, q.projectsSaid, err = find(q.in); err != nil {
			return err
		}
	}
	if len(q.notIn) > 0 {
		if q.notProjects, q.notProjectsSaid, err = find(q.notIn); err != nil {
			return err
		}
	}
	return nil
}

// quoted writes words as the reading back shows them.
func quoted(words []string) []string {
	out := make([]string, len(words))
	for i, w := range words {
		out[i] = "“" + w + "”"
	}
	return out
}

func andList(words []string) string {
	if len(words) < 2 {
		return strings.Join(words, "")
	}
	return strings.Join(words[:len(words)-1], ", ") + " and " + words[len(words)-1]
}

// Understood says how the search was read beyond plain words, one piece each, so that a slip
// shows: a qualifier that was meant as a word, a project that another name also has.
func (q *SearchQuery) Understood() []string {
	out := []string{}
	for _, g := range q.Groups {
		if len(g) > 1 {
			out = append(out, "either "+orList(quoted(g)))
		}
	}
	for _, w := range q.Without {
		out = append(out, "without “"+w+"”")
	}
	if len(q.projectsSaid) > 0 {
		out = append(out, "in "+orList(q.projectsSaid))
	}
	if len(q.notProjectsSaid) > 0 {
		out = append(out, "not in "+orList(q.notProjectsSaid))
	}
	kinds := func(all []gen.SearchKind, i int) []string {
		said := make([]string, len(all))
		for k, kind := range all {
			said[k] = searchKindSaid[kind][i]
		}
		return said
	}
	if len(q.kinds) > 0 {
		out = append(out, "only "+andList(kinds(q.kinds, 0)))
	}
	if len(q.notKinds) > 0 {
		out = append(out, "no "+andList(kinds(q.notKinds, 1)))
	}
	who := func(all []string) string {
		said := make([]string, len(all))
		for i, v := range all {
			switch v {
			case ownerHuman:
				said[i] = "you"
			case unnamedAgent:
				said[i] = "an agent"
			default:
				said[i] = "“" + v + "”"
			}
		}
		return orList(said)
	}
	if len(q.by) > 0 {
		out = append(out, "written by "+who(q.by))
	}
	if len(q.notBy) > 0 {
		out = append(out, "not written by "+who(q.notBy))
	}
	if len(q.where) > 0 {
		out = append(out, "in the part "+orList(quoted(q.where)))
	}
	if len(q.notWhere) > 0 {
		out = append(out, "not in the part "+orList(quoted(q.notWhere)))
	}
	if len(q.is) > 0 {
		out = append(out, "only what is "+orList(q.is))
	}
	if len(q.notIs) > 0 {
		out = append(out, "leaving out what is "+orList(q.notIs))
	}
	const minute = "2006-01-02 15:04 UTC"
	switch {
	case q.day != "" && q.before.Sub(q.after) == 24*time.Hour:
		out = append(out, "on "+q.day+" (UTC)")
	default:
		if !q.after.IsZero() {
			out = append(out, "since "+q.after.Format(minute))
		}
		if !q.before.IsZero() {
			out = append(out, "before "+q.before.Format(minute))
		}
	}
	if q.Audit {
		out = append(out, "with the audit log")
	}
	if q.Oldest {
		out = append(out, "the oldest first")
	}
	return out
}
