package core

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/7c/aipm/internal/api/gen"
)

// The search for the human. The quick find (Resolve) reads titles, because it is for jumping to
// something one knows the name of. Who wants to know where a word stands, and who ordered what
// it names, needs the rest: the background of a question and its answer, the details of a todo,
// the document of a plan, a note, their own words (the human, 2026-12-30: "i want to freely
// search for 'worker_rlimit_nofile' among all project, i wanted know who ordered the change").
//
// It reads every project, so only the human has it: an agent stays in its own.

const (
	searchWords    = 6   // words of one search, at most
	searchShortest = 2   // characters of a word, at least
	searchLongest  = 200 // characters of the whole search
	searchDefault  = 60  // hits, unless asked otherwise
	searchMost     = 200 // hits, at most
)

// SearchFor is what the human looks for.
type SearchFor struct {
	Words   string
	Project string   // only this project, by id or handle
	Kinds   []string // only these kinds; none: all
	Limit   *int     // hits at most; nil: searchDefault
}

// Snippet is the text around the first of the words that stands in it, on one line.
func Snippet(text string, words []string) string { return snippet(text, words) }

var searchKinds = []gen.SearchKind{gen.SearchProject, gen.SearchPlan, gen.SearchItem, gen.SearchDecision, gen.SearchTodo, gen.SearchMessage,
	gen.SearchEvent, gen.SearchFinding, gen.SearchRule, gen.SearchAudit}

// SearchWords are the words of a search: split at spaces of any kind, what is in double quotes as
// one word with its spaces, all in small letters.
func SearchWords(query string) ([]string, error) {
	query = strings.TrimSpace(query)
	if utf8.RuneCountInString(query) > searchLongest {
		return nil, errBad("a search has at most %d characters", searchLongest)
	}
	var words []string
	add := func(w string) {
		if w = strings.ToLower(strings.Join(strings.Fields(w), " ")); w != "" && !containsString(words, w) {
			words = append(words, w)
		}
	}
	for query != "" {
		if rest, ok := strings.CutPrefix(query, `"`); ok {
			phrase, after, closed := strings.Cut(rest, `"`)
			if !closed {
				after = ""
			}
			add(phrase)
			query = strings.TrimSpace(after)
			continue
		}
		// Up to the next space of any kind, a tab and a space that does not break included. A
		// quote in the middle of a word opens no phrase: it is looked for as it is.
		end := strings.IndexFunc(query, unicode.IsSpace)
		if end < 0 {
			end = len(query)
		}
		add(query[:end])
		query = strings.TrimSpace(query[end:])
	}
	switch {
	case len(words) == 0:
		return nil, errBad("say what to look for: one to %d words", searchWords)
	case len(words) > searchWords:
		return nil, errBad("a search has at most %d words, not %d: put words that belong together in double quotes", searchWords, len(words))
	}
	for _, w := range words {
		if utf8.RuneCountInString(w) < searchShortest {
			return nil, errBad("%q is too short to look for: a word has at least %d characters", w, searchShortest)
		}
	}
	return words, nil
}

func containsString(all []string, one string) bool {
	for _, s := range all {
		if s == one {
			return true
		}
	}
	return false
}

// part is one part of a thing that has words: the background of a question, the note of a module.
type part struct {
	where, text, by string
	at              time.Time
}

// searching is one search while it runs.
type searching struct {
	words   []string
	project string // id; empty: every project
	hits    []gen.SearchHit
}

// A board has some thousands of things of each kind, a few megabytes of words in all (measured on
// one of some fifty projects, 2026-12-30: 0.4 to 0.7 MB for each of plans, modules, questions and
// todos, 2 MB of activity). So the search reads them and looks itself, in small letters of every
// alphabet and at what a human reads: the database folds only ASCII, and it stores lists with
// the names of their fields and some signs written another way.

// plain is a text as it is looked through: in small letters, with one space wherever there are
// spaces or line ends, so that words in quotes are found over a line end.
func plain(text string) string { return strings.Join(strings.Fields(strings.ToLower(text)), " ") }

// in is the condition that narrows a question to the project that was asked for, with its value.
func (q *searching) in(col string) (string, []any) {
	if q.project == "" {
		return "", nil
	}
	return " WHERE " + col + " = ?", []any{q.project}
}

// pick gives the part of a thing that the hit shows, if the thing has every word in its parts
// taken together: the first part that has the first word, or else the first that has any.
func (q *searching) pick(parts []part) (part, bool) {
	texts := make([]string, len(parts))
	for i, p := range parts {
		texts[i] = plain(p.text)
	}
	all := strings.Join(texts, "\n")
	for _, w := range q.words {
		if !strings.Contains(all, w) {
			return part{}, false
		}
	}
	for _, w := range q.words {
		for i, text := range texts {
			if strings.Contains(text, w) {
				return parts[i], true
			}
		}
	}
	// Words in quotes that only the parts together have do not happen: a line end parts them.
	return parts[0], true
}

// take puts a thing among the hits, with the part of it that is shown.
func (q *searching) take(h gen.SearchHit, p part) {
	h.Where, h.Snippet = p.where, snippet(p.text, q.words)
	if p.by != "" {
		h.By = &p.by
	}
	if !p.at.IsZero() {
		h.At = &p.at
	}
	q.hits = append(q.hits, h)
}

// add takes a thing as a hit if its parts have every word.
func (q *searching) add(h gen.SearchHit, parts []part) {
	if p, ok := q.pick(parts); ok {
		q.take(h, p)
	}
}

// snippet is the text around the first of the words that stands in it, on one line.
func snippet(text string, words []string) string {
	const before, after = 70, 130
	line := []rune(strings.Join(strings.Fields(text), " "))
	low := []rune(strings.ToLower(string(line)))
	at := -1
	for _, w := range words {
		if i := strings.Index(string(low), w); i >= 0 {
			at = utf8.RuneCountInString(string(low)[:i])
			break
		}
	}
	if at < 0 || len(low) != len(line) {
		at = 0 // letters whose small form has another length: from the beginning
	}
	from, to := max(0, at-before), min(len(line), at+after)
	out := strings.TrimSpace(string(line[from:to]))
	if from > 0 {
		out = "…" + out
	}
	if to < len(line) {
		out += "…"
	}
	return out
}

// Search finds what has every one of the words, in every project or in one, newest first.
func (s *Service) Search(ctx context.Context, in SearchFor, who Caller) (gen.SearchResult, error) {
	out := gen.SearchResult{Query: strings.TrimSpace(in.Words), Hits: []gen.SearchHit{}, Counts: map[string]int{}}
	if !who.Human {
		return out, Forbidden("the search reads every project, and every agent stays in its own: only the human has it. In your own project: status, resolve and todo_list")
	}
	words, err := SearchWords(in.Words)
	if err != nil {
		return out, err
	}
	out.Words = words
	want := map[gen.SearchKind]bool{}
	for _, k := range in.Kinds {
		if k = strings.TrimSpace(k); k == "" {
			continue
		}
		known := false
		for _, kind := range searchKinds {
			known = known || string(kind) == k
		}
		if !known {
			return out, errBad("%q is no kind of thing to search: project, plan, item, decision, todo, message, event, finding, rule or audit", k)
		}
		want[gen.SearchKind(k)] = true
	}
	limit := searchDefault
	if in.Limit != nil {
		if limit = *in.Limit; limit < 1 || limit > searchMost {
			return out, errBad("1 to %d hits, not %d", searchMost, limit)
		}
	}
	q := &searching{words: words}
	if strings.TrimSpace(in.Project) != "" {
		proj, err := s.projectByRef(ctx, s.db, in.Project)
		if err != nil {
			return out, err
		}
		q.project = proj.ID
	}
	for _, source := range []struct {
		kind gen.SearchKind
		read func(context.Context, *searching) error
	}{{gen.SearchProject, s.searchProjects}, {gen.SearchPlan, s.searchPlans}, {gen.SearchItem, s.searchItems}, {gen.SearchDecision, s.searchDecisions},
		{gen.SearchTodo, s.searchTodos}, {gen.SearchMessage, s.searchMessages}, {gen.SearchEvent, s.searchEvents}, {gen.SearchFinding, s.searchFindings},
		{gen.SearchRule, s.searchRules}} {
		if len(want) > 0 && !want[source.kind] {
			continue
		}
		if err := source.read(ctx, q); err != nil {
			return out, err
		}
	}
	// Newest first; what has no time at the end.
	sort.SliceStable(q.hits, func(i, j int) bool {
		a, b := q.hits[i].At, q.hits[j].At
		switch {
		case a == nil || b == nil:
			return a != nil
		}
		return a.After(*b)
	})
	for _, h := range q.hits {
		out.Counts[string(h.Kind)]++
	}
	out.More = len(q.hits) > limit
	// A list also when it is empty: the answer says "hits": [], which the page counts.
	out.Hits = append([]gen.SearchHit{}, q.hits[:min(limit, len(q.hits))]...)
	return out, nil
}

// of is a hit of a project, before its parts are looked at.
func of(kind gen.SearchKind, handle, name, theme, title, code, url string) gen.SearchHit {
	h := gen.SearchHit{Kind: kind, Title: title, Url: url}
	if handle != "" {
		h.ProjectHandle, h.ProjectName, h.Theme = &handle, &name, emptyPtr(theme)
	}
	h.Code = emptyPtr(code)
	return h
}

func fact(format string, args ...any) *string {
	out := fmt.Sprintf(format, args...)
	return &out
}

// dayAndTime is a time as a fact says it: the day and the minute, in UTC.
func dayAndTime(v string) string {
	t := parseTS(v)
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format("2006-01-02 15:04") + " UTC"
}

func timeWords(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format("2006-01-02 15:04") + " UTC"
}

func (s *Service) searchProjects(ctx context.Context, q *searching) error {
	where, args := q.in("p.id")
	rows, err := s.db.QueryContext(ctx, `SELECT p.handle, p.name, COALESCE(p.theme,''), COALESCE(p.loc_user,''), COALESCE(p.loc_host,''), COALESCE(p.loc_path,''),
		COALESCE(p.description,''), p.created_at FROM projects p`+where, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var handle, name, theme, user, host, path, description, created string
		if err := rows.Scan(&handle, &name, &theme, &user, &host, &path, &description, &created); err != nil {
			return err
		}
		place := path
		if host != "" {
			place = strings.TrimPrefix(user+"@", "@") + host + ":" + path
		}
		q.add(of(gen.SearchProject, handle, name, theme, name, handle, "/p/"+handle),
			[]part{{where: "project", text: name + " (" + handle + ") " + place + " " + description, at: parseTS(created)}})
	}
	return rows.Err()
}

// searchPlans reads every plan with its goal and its document as it stands now: one thing.
func (s *Service) searchPlans(ctx context.Context, q *searching) error {
	where, args := q.in("p.id")
	rows, err := s.db.QueryContext(ctx, `SELECT p.handle, p.name, COALESCE(p.theme,''), pl.code, pl.title, COALESCE(pl.goal,''), pl.status, COALESCE(pl.created_by,''), pl.created_at,
		COALESCE(d.body,''), COALESCE(d.created_at,'')
		FROM plans pl JOIN projects p ON p.id = pl.project_id LEFT JOIN plan_documents d ON d.plan_id = pl.id AND d.version = pl.doc_version`+where, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var handle, name, theme, code, title, goal, status, by, created, document, written string
		if err := rows.Scan(&handle, &name, &theme, &code, &title, &goal, &status, &by, &created, &document, &written); err != nil {
			return err
		}
		at := parseTS(created)
		p, ok := q.pick([]part{{"title", title, by, at}, {"goal", goal, by, at}, {"document", document, by, parseTS(written)}})
		if !ok {
			continue
		}
		to := "/p/" + handle + "?plan=" + code
		if p.where == "document" {
			to = "/p/" + handle + "/document?plan=" + code
		}
		h := of(gen.SearchPlan, handle, name, theme, title, code, to)
		h.Fact = fact("%s", strings.ReplaceAll(status, "_", " "))
		q.take(h, p)
	}
	return rows.Err()
}

func (s *Service) searchItems(ctx context.Context, q *searching) error {
	where, args := q.in("p.id")
	rows, err := s.db.QueryContext(ctx, `SELECT p.handle, p.name, COALESCE(p.theme,''), pl.code, pl.title, i.path, i.title, COALESCE(i.summary,''), COALESCE(i.note,''), i.status, i.updated_at
		FROM items i JOIN plans pl ON pl.id = i.plan_id JOIN projects p ON p.id = pl.project_id`+where, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var handle, name, theme, plan, planTitle, path, title, summary, note, status, updated string
		if err := rows.Scan(&handle, &name, &theme, &plan, &planTitle, &path, &title, &summary, &note, &status, &updated); err != nil {
			return err
		}
		h := of(gen.SearchItem, handle, name, theme, title, path, "/p/"+handle+"?plan="+plan+"&item="+url.QueryEscape(path))
		h.Fact = fact("%s, in the plan %s (%s)", strings.ReplaceAll(status, "_", " "), planTitle, plan)
		at := parseTS(updated)
		q.add(h, []part{{where: "note", text: note, at: at}, {where: "title", text: title, at: at}, {where: "summary", text: summary, at: at}})
	}
	return rows.Err()
}

// optionWords are the options of a question as they are read, and the label of the one chosen.
func optionWords(raw, chosen string) (words, label string) {
	var options []gen.DecisionOption
	_ = json.Unmarshal([]byte(raw), &options)
	var b strings.Builder
	for _, o := range options {
		b.WriteString(o.Label + " " + deref(o.Description, "") + "\n")
		if o.Key == chosen {
			label = o.Label
		}
	}
	return b.String(), label
}

// searchDecisions reads every question with all it has: its background, options and answer, what
// the human asked to revise, and what it said in its versions before.
func (s *Service) searchDecisions(ctx context.Context, q *searching) error {
	where, args := q.in("p.id")
	// The versions before a revision, by their question.
	earlier := map[string][]part{}
	versions, err := s.db.QueryContext(ctx, `SELECT v.decision_id, v.question, COALESCE(v.context,''), COALESCE(v.options,''), COALESCE(v.what_changed,''), v.at, COALESCE(d.asked_by,'')
		FROM decision_versions v JOIN decisions d ON d.id = v.decision_id ORDER BY v.version`)
	if err != nil {
		return err
	}
	for versions.Next() {
		var id, was, background, options, changed, at, by string
		if err := versions.Scan(&id, &was, &background, &options, &changed, &at, &by); err != nil {
			versions.Close()
			return err
		}
		choices, _ := optionWords(options, "")
		earlier[id] = append(earlier[id], part{"earlier version", was + "\n" + background + "\n" + choices + "\n" + changed, by, parseTS(at)})
	}
	versions.Close()
	if err := versions.Err(); err != nil {
		return err
	}
	// What the human wrote about a question and what the question itself keeps only in part: every
	// request for a revision (the question has the last one), and why they closed it.
	wrote, err := s.db.QueryContext(ctx, `SELECT decision_id, kind, body, created_at FROM messages
		WHERE decision_id IS NOT NULL AND (kind = 'revision' OR kind = 'closed' AND body != 'Closed by an agent') ORDER BY created_at`)
	if err != nil {
		return err
	}
	for wrote.Next() {
		var id, kind, body, at string
		if err := wrote.Scan(&id, &kind, &body, &at); err != nil {
			wrote.Close()
			return err
		}
		where := "revision"
		if kind == kindClosed {
			where = "closing note"
		}
		earlier[id] = append(earlier[id], part{where, body, ownerHuman, parseTS(at)})
	}
	wrote.Close()
	if err := wrote.Err(); err != nil {
		return err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT d.id, p.handle, p.name, COALESCE(p.theme,''), d.code, d.question, COALESCE(d.context,''), COALESCE(d.options,''), d.status,
		COALESCE(d.asked_by,''), COALESCE(d.answer_option,''), COALESCE(d.answer_text,''), COALESCE(d.answered_at,''), COALESCE(d.answered_by,''), COALESCE(d.dismissed_as,''),
		COALESCE(d.revision_text,''), COALESCE(d.revision_at,''), COALESCE(d.revision_answered,''), COALESCE(d.what_changed,''), COALESCE(d.revised_at,''), d.created_at
		FROM decisions d JOIN projects p ON p.id = d.project_id`+where, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, handle, name, theme, code, question, background, options, status, by, option, text, answeredAt, answeredBy, dismissedAs string
		var revision, revisionAt, revisionAnswered, changed, revisedAt, created string
		if err := rows.Scan(&id, &handle, &name, &theme, &code, &question, &background, &options, &status, &by, &option, &text, &answeredAt, &answeredBy, &dismissedAs,
			&revision, &revisionAt, &revisionAnswered, &changed, &revisedAt, &created); err != nil {
			return err
		}
		choices, label := optionWords(options, option)
		at := parseTS(created)
		// The answer is the human's own words only when they gave it on the board: in the chat an
		// agent wrote them down, and a standing answer took the agent's recommendation.
		answerer := ""
		if answeredAt != "" && (answeredBy == "" || answeredBy == string(gen.AnsweredByHuman)) {
			answerer = ownerHuman
		}
		parts := []part{{"question", question, by, at}, {"background", background, by, at}, {"options", choices, by, at},
			{"answer", strings.TrimSpace(label + " " + text), answerer, parseTS(answeredAt)},
			{"revision", revision, ownerHuman, parseTS(revisionAt)}, {"what changed", changed, by, parseTS(revisedAt)}}
		q.add(decisionHit(handle, name, theme, code, question, label, status, text, answeredAt, answeredBy, dismissedAs, revisionAt, revisionAnswered), append(parts, earlier[id]...))
	}
	return rows.Err()
}

// decisionHit is a question as a hit, with what became of it: who ordered something is read there.
func decisionHit(handle, name, theme, code, question, label, status, text, answeredAt, answeredBy, dismissedAs, revisionAt, revisionAnswered string) gen.SearchHit {
	h := of(gen.SearchDecision, handle, name, theme, question, code, "/p/"+handle+"/decisions?d="+code)
	switch gen.DecisionStatus(status) {
	case gen.Answered:
		said := strings.TrimSpace(label)
		if text = strings.Join(strings.Fields(text), " "); text != "" {
			said = strings.TrimPrefix(said+" — "+text, " — ")
		}
		who := "you answered"
		switch gen.DecisionAnsweredBy(answeredBy) {
		case gen.AnsweredInChat:
			who = "you answered in the chat, as its agent wrote down"
		case gen.AnsweredByStandingAnswer:
			who = "answered by your standing answer"
		}
		h.Fact = fact("%s: %s (%s)", who, clip(said, 200), dayAndTime(answeredAt))
	case gen.Withdrawn:
		h.Fact = fact("withdrawn by its agent, without an answer")
	case gen.Dismissed:
		h.Fact = fact("closed without an answer here: %s", strings.ReplaceAll(dismissedAs, "_", " "))
	default:
		h.Fact = fact("open, waits on you")
		if revisionAt != "" && revisionAnswered == "" {
			h.Fact = fact("open, sent back: waits on its agent for a revised version")
		}
	}
	return h
}

// everyProject are the projects by their id, archived ones too: what was said in them is still found.
func (s *Service) everyProject(ctx context.Context) (map[string]*projectRow, error) {
	projects := map[string]*projectRow{}
	for _, archived := range []bool{false, true} {
		all, err := s.allProjects(ctx, s.db, archived)
		if err != nil {
			return nil, err
		}
		for _, p := range all {
			projects[p.ID] = p
		}
	}
	return projects, nil
}

// searchTodos reads every todo as the board reads it, with its exchange: one thing.
func (s *Service) searchTodos(ctx context.Context, q *searching) error {
	todos, err := s.todosWhere(ctx, s.db, `1 = 1`)
	if err != nil {
		return err
	}
	projects, err := s.everyProject(ctx)
	if err != nil {
		return err
	}
	for _, td := range todos {
		p := projects[td.ProjectId]
		if p == nil || q.project != "" && p.ID != q.project {
			continue
		}
		h := of(gen.SearchTodo, p.Handle, p.Name, p.Theme, td.Title, td.Code, "/p/"+p.Handle+"/todos?q="+td.Code+"&list=all")
		switch {
		case td.State == gen.TodoStateOpen && td.RevisionAskedAt != nil:
			h.Fact = fact("to be done, for %s; sent back: waits on its agent for a revised version", td.Owner)
		case td.State == gen.TodoStateOpen:
			h.Fact = fact("to be done, for %s", td.Owner)
		case deref(td.Resolution, "") == gen.TodoResolutionNotNeeded:
			h.Fact = fact("closed as not needed by %s (%s)", deref(td.DoneBy, "someone"), timeWords(td.DoneAt))
		case td.State == gen.TodoStateResting:
			h.Fact = fact("done for now by %s (%s); it comes back", deref(td.DoneBy, "someone"), timeWords(td.DoneAt))
		default:
			h.Fact = fact("done by %s (%s)", deref(td.DoneBy, "someone"), timeWords(td.DoneAt))
		}
		keys := make([]string, 0, len(td.Metadata))
		for k := range td.Metadata {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var meta strings.Builder
		for _, k := range keys {
			meta.WriteString(k + "=" + td.Metadata[k] + "\n")
		}
		parts := []part{{"title", td.Title, td.CreatedBy, td.CreatedAt}, {"details", td.Notes, td.CreatedBy, td.UpdatedAt}, {"metadata", meta.String(), td.CreatedBy, td.UpdatedAt}}
		for _, r := range td.Replies {
			parts = append(parts, part{"exchange", r.Text + "\n" + deref(r.Before, "") + "\n" + deref(r.BeforeNotes, ""), r.By, r.CreatedAt})
		}
		q.add(h, parts)
	}
	return nil
}

// searchMessages reads what the human wrote to agents and what is not found with the thing it was
// about: notes, and what they wrote about work in review. What AIPM wrote in their name (a
// request to bring the rules up to date, "Accepted." without a word) is none of their words.
func (s *Service) searchMessages(ctx context.Context, q *searching) error {
	where, args := "", []any{syncAsked}
	if q.project != "" {
		where, args = " AND p.id = ?", append(args, q.project)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT p.handle, p.name, COALESCE(p.theme,''), m.kind, m.body, m.created_at, COALESCE(m.status,''), COALESCE(m.delivered_to,'')
		FROM messages m JOIN projects p ON p.id = m.project_id WHERE m.kind IN ('note', 'reviewed') AND m.body != ? AND m.body != 'Accepted.'`+where, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var handle, name, theme, kind, body, created, status, to string
		if err := rows.Scan(&handle, &name, &theme, &kind, &body, &created, &status, &to); err != nil {
			return err
		}
		title := "Your note to the agents of " + name
		if kind == "reviewed" {
			title = "What you wrote about work in review, in " + name
		}
		h := of(gen.SearchMessage, handle, name, theme, title, "", "/p/"+handle+"/sessions")
		switch status {
		case msgAcked:
			h.Fact = fact("acknowledged by %s", strings.TrimSpace("an agent "+to))
		case "":
		default:
			h.Fact = fact("%s", status)
		}
		q.add(h, []part{{"your words", body, ownerHuman, parseTS(created)}})
	}
	return rows.Err()
}

// searchEvents reads the activity: the newest lines, as many as a busy board writes in months.
func (s *Service) searchEvents(ctx context.Context, q *searching) error {
	const newest = 200000
	where, args := q.in("p.id")
	rows, err := s.db.QueryContext(ctx, `SELECT p.handle, p.name, COALESCE(p.theme,''), e.summary, COALESCE(e.actor,''), e.ts
		FROM events e JOIN projects p ON p.id = e.project_id`+where+` ORDER BY e.seq DESC LIMIT ?`, append(args, newest)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var handle, name, theme, summary, actor, ts string
		if err := rows.Scan(&handle, &name, &theme, &summary, &actor, &ts); err != nil {
			return err
		}
		q.add(of(gen.SearchEvent, handle, name, theme, clip(summary, 140), "", "/p/"+handle+"/activity"), []part{{"activity", summary, actor, parseTS(ts)}})
	}
	return rows.Err()
}

func (s *Service) searchFindings(ctx context.Context, q *searching) error {
	// A finding outlives its project: only a project that is there is linked.
	projects, err := s.everyProject(ctx)
	if err != nil {
		return err
	}
	said := map[string][]part{}
	words, err := s.db.QueryContext(ctx, `SELECT finding_id, author, human, body, created_at FROM security_words ORDER BY rowid`)
	if err != nil {
		return err
	}
	for words.Next() {
		var id, author, body, created string
		var human bool
		if err := words.Scan(&id, &author, &human, &body, &created); err != nil {
			words.Close()
			return err
		}
		if human {
			author = ownerHuman
		}
		said[id] = append(said[id], part{"exchange", body, author, parseTS(created)})
	}
	words.Close()
	if err := words.Err(); err != nil {
		return err
	}
	where, args := q.in("f.project_id")
	rows, err := s.db.QueryContext(ctx, `SELECT f.id, f.seq, COALESCE(f.project_id,''), COALESCE(f.project_name,''), f.title, f.name, COALESCE(f.version,''), COALESCE(f.stack,''),
		f.details, COALESCE(f.reference,''), COALESCE(f.closed_note,''), COALESCE(f.closed_at,''), f.severity, f.state, COALESCE(f.reported_by,''), f.created_at
		FROM security_findings f`+where, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, projectID, name, title, thing, version, stack, details, reference, note, closed, severity, state, by, created string
		var seq int
		if err := rows.Scan(&id, &seq, &projectID, &name, &title, &thing, &version, &stack, &details, &reference, &note, &closed, &severity, &state, &by, &created); err != nil {
			return err
		}
		code := fmt.Sprintf("S%d", seq)
		// The project as it is called now; the name the finding kept when its project is gone.
		handle := ""
		if p := projects[projectID]; p != nil {
			handle, name = p.Handle, p.Name
		}
		// By its code, which opens it whatever its state: the list by itself shows what is open.
		h := of(gen.SearchFinding, handle, name, "", title, code, "/security?open="+code)
		h.Fact = fact("%s, %s", severity, strings.ReplaceAll(state, "_", " "))
		var with []gen.StackPart
		_ = json.Unmarshal([]byte(stack), &with)
		about := thing + " " + version
		for _, p := range with {
			about += ", " + p.Name + " " + p.Version
		}
		at := parseTS(created)
		q.add(h, append([]part{{"details", details, by, at}, {"title", title, by, at}, {"what it is about", about + " " + reference, by, at}, {"note", note, ownerHuman, parseTS(closed)}}, said[id]...))
	}
	return rows.Err()
}

// searchRules reads the house rules as they stand now. They are for every project.
func (s *Service) searchRules(ctx context.Context, q *searching) error {
	if q.project != "" {
		return nil
	}
	book, err := s.rulesNow(ctx, s.db)
	if err != nil {
		return err
	}
	for _, r := range book.Rules {
		h := of(gen.SearchRule, "", "", "", "House rule "+r.Code, r.Code, "/rules")
		h.Fact = fact("version %d of the house rules", book.Version)
		var at time.Time
		if book.SavedAt != nil {
			at = *book.SavedAt
		}
		q.add(h, []part{{"rule", r.Text, ownerHuman, at}})
	}
	return nil
}
