package core

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// The human asked for "a DSL language for search and +K" (2026-12-31): one way to write what to
// look for and where, read by the server, so that the page and the palette mean the same.

func TestTheSearchLanguageIsRead(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	q, err := ParseSearch(`nginx OR Apache "Worker  Processes" -staging -"old plan" localhost:7717 --dry-run in:shop,0x955 -kind:activity by:me where:answer is:open after:7d before:2026-12-31 also:audit sort:oldest`, now)
	if err != nil {
		t.Fatal(err)
	}
	if want := [][]string{{"nginx", "apache"}, {"worker processes"}, {"localhost:7717"}, {"--dry-run"}}; !reflect.DeepEqual(q.Groups, want) {
		t.Errorf("the words to find: %q, want %q", q.Groups, want)
	}
	if want := []string{"staging", "old plan"}; !slices.Equal(q.Without, want) {
		t.Errorf("the words to leave out: %q", q.Without)
	}
	if want := []string{"nginx", "apache", "worker processes", "localhost:7717", "--dry-run"}; !slices.Equal(q.Words(), want) {
		t.Errorf("the words to mark: %q", q.Words())
	}
	if !q.Audit || !q.Oldest {
		t.Errorf("the audit log %v, the oldest first %v", q.Audit, q.Oldest)
	}
	if !q.after.Equal(now.Add(-7*24*time.Hour)) || !q.before.Equal(time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("the times: after %v, before %v", q.after, q.before)
	}
	if !slices.Equal(q.in, []string{"shop", "0x955"}) || !slices.Equal(q.notKinds, []gen.SearchKind{gen.SearchEvent}) || !slices.Equal(q.by, []string{"human"}) ||
		!slices.Equal(q.where, []string{"answer"}) || !slices.Equal(q.is, []string{"open"}) {
		t.Errorf("the qualifiers: %+v", q)
	}

	// Who wrote a part, where it stands and when.
	at := now.Add(-48 * time.Hour)
	for _, c := range []struct {
		where, by string
		at        time.Time
		want      bool
	}{
		{"answer", "human", at, true},
		{"answer", "claude:abc", at, false},
		{"background", "human", at, false},
		{"answer", "human", now.Add(-8 * 24 * time.Hour), false},
		{"answer", "human", time.Time{}, false},
	} {
		if got := q.PartPasses(c.where, c.by, c.at); got != c.want {
			t.Errorf("a part %q by %q at %v passes: %v", c.where, c.by, c.at, got)
		}
	}

	// Times as they may be written.
	for value, want := range map[string]time.Time{
		"after:2026-12-30":           time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC),
		"after:2026-12-30T05:40":     time.Date(2026, 12, 30, 5, 40, 0, 0, time.UTC),
		"after:2026-12-30T05:40:10Z": time.Date(2026, 12, 30, 5, 40, 10, 0, time.UTC),
		"after:12h":                  now.Add(-12 * time.Hour),
		"after:2w":                   now.Add(-14 * 24 * time.Hour),
		"after:today":                time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC),
		"after:yesterday":            time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC),
		"on:2026-12-30":              time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC),
	} {
		got, err := ParseSearch(value, now)
		if err != nil || !got.after.Equal(want) {
			t.Errorf("%s: %v %v", value, got, err)
		}
	}
	if day, _ := ParseSearch("on:yesterday", now); !day.before.Equal(time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("a day ends when the next begins: %v", day.before)
	}
	// Of two bounds the narrower holds.
	if two, _ := ParseSearch("after:2026-12-01 after:2026-12-20 before:2026-12-30 before:2026-12-25", now); two.after.Day() != 20 || two.before.Day() != 25 {
		t.Errorf("two bounds: %v to %v", two.after, two.before)
	}

	// Names of kinds as a human says them.
	kinds, err := ParseSearch("kind:question,todos,module,phase,words,activity,security,rules,log,plan,project", now)
	if err != nil || !slices.Equal(kinds.kinds, []gen.SearchKind{gen.SearchDecision, gen.SearchTodo, gen.SearchItem, gen.SearchMessage, gen.SearchEvent, gen.SearchFinding,
		gen.SearchRule, gen.SearchAudit, gen.SearchPlan, gen.SearchProject}) {
		t.Errorf("the kinds: %v %v", kinds, err)
	}

	// What is no qualifier is a word, and so is everything in quotes.
	words, err := ParseSearch(`http://localhost:7717 foo:bar "in:shop" "-x y" Type:module`, now)
	if err != nil || !reflect.DeepEqual(words.Groups, [][]string{{"http://localhost:7717"}, {"foo:bar"}, {"in:shop"}, {"-x y"}, {"type:module"}}) || len(words.in) != 0 || len(words.Without) != 0 {
		t.Errorf("words with a colon: %+v %v", words, err)
	}
	// A key in capitals is the same key; a value in quotes keeps its spaces and its commas.
	if q, err := ParseSearch(`IN:"my shop, the old one" By:ME zebra`, now); err != nil || !slices.Equal(q.in, []string{"my shop, the old one"}) || !slices.Equal(q.by, []string{"human"}) {
		t.Errorf("a quoted value: %+v %v", q, err)
	}
	// A tab is a space, and so is one that does not break.
	if q, err := ParseSearch("zebra\tquagga\u00a0okapi", now); err != nil || len(q.Groups) != 3 {
		t.Errorf("words parted by a tab and a space that does not break: %+v %v", q, err)
	}
	// Quotes as a phone writes them are quotes.
	if q, err := ParseSearch("“worker processes” -„old plan“ in:“my shop”", now); err != nil || !reflect.DeepEqual(q.Groups, [][]string{{"worker processes"}}) ||
		!slices.Equal(q.Without, []string{"old plan"}) || !slices.Equal(q.in, []string{"my shop"}) {
		t.Errorf("curly quotes: %+v %v", q, err)
	}
	// Qualifiers alone are a search.
	if q, err := ParseSearch("by:me where:answer after:7d", now); err != nil || len(q.Groups) != 0 {
		t.Errorf("qualifiers alone: %+v %v", q, err)
	}

	for query, says := range map[string]string{
		"":                           "say what to look for",
		"   ":                        "say what to look for",
		"a":                          "too short",
		"-staging":                   "say what to look for",
		"sort:oldest also:audit":     "say what to look for",
		"in:":                        "in: needs",
		"zebra kind:secrets":         "no kind of thing",
		"zebra is:pending":           "open, closed or answered",
		"zebra where:nowhere":        "no part",
		"zebra after:soon":           "after:",
		"zebra on:7d":                "on: takes a day",
		"zebra -after:7d":            "minus",
		"zebra -sort:oldest":         "minus",
		"zebra sort:random":          "sort:",
		"zebra also:everything":      "also:",
		"OR zebra":                   "OR stands between two words",
		"zebra OR":                   "OR stands between two words",
		"zebra OR -quagga":           "OR stands between two words",
		"zebra OR kind:todo":         "OR stands between two words",
		"zebra -q":                   "too short",
		"a1 b2 c3 d4 e5 f6 g7 h8 i9": "at most 8 words",
		"zebra after:2026-12-31 before:2026-12-01": "ends before it begins",
		strings.Repeat("zebra ", 60):               "at most 300 characters",
	} {
		var bad *Error
		if _, err := ParseSearch(query, now); !errors.As(err, &bad) || bad.Status != 400 || !strings.Contains(err.Error(), says) {
			t.Errorf("%q: want a refusal that says %q, got %v", query, says, err)
		}
	}
}

func TestTheSearchNarrowsDownByItsLanguage(t *testing.T) {
	b := boardToSearch(t)
	s := b.s
	find := func(query string) gen.SearchResult {
		t.Helper()
		res, err := s.Search(ctx, SearchFor{Words: query}, asHuman)
		if err != nil {
			t.Fatalf("%q: %v", query, err)
		}
		return res
	}
	all := find("worker_rlimit_nofile")
	if len(all.Understood) != 0 {
		t.Errorf("plain words need no reading back: %q", all.Understood)
	}
	inProject := func(res gen.SearchResult, handle string) bool {
		return len(res.Hits) > 0 && !slices.ContainsFunc(res.Hits, func(h gen.SearchHit) bool { return deref(h.ProjectHandle, "") != handle })
	}

	// A project by a piece of its name, by its handle, and left out.
	for _, query := range []string{"worker_rlimit_nofile in:blog", "worker_rlimit_nofile in:" + b.blog.Handle, "worker_rlimit_nofile in:" + strings.ToUpper(b.blog.Handle), "worker_rlimit_nofile -in:shop"} {
		res := find(query)
		if !inProject(res, b.blog.Handle) {
			t.Errorf("%q: %v", query, kindsOf(res.Hits))
		}
		if want := "in " + b.blog.Name + " (" + b.blog.Handle + ")"; !strings.HasPrefix(query, "worker_rlimit_nofile -in") && !slices.Contains(res.Understood, want) {
			t.Errorf("%q is read back as %q, want %q in it", query, res.Understood, want)
		}
	}
	if both := find("worker_rlimit_nofile in:blog,shop"); len(both.Hits) != len(all.Hits) {
		t.Errorf("either project: %d of %d", len(both.Hits), len(all.Hits))
	}
	var bad *Error
	if _, err := s.Search(ctx, SearchFor{Words: "worker_rlimit_nofile in:nosuchproject"}, asHuman); !errors.As(err, &bad) || bad.Status != 400 || !strings.Contains(err.Error(), "nosuchproject") {
		t.Errorf("a project that is not there: %v", err)
	}

	// Kinds, chosen and left out.
	if res := find("worker_rlimit_nofile kind:question"); len(res.Hits) != 1 || res.Hits[0].Kind != gen.SearchDecision || !slices.Contains(res.Understood, "only questions") {
		t.Errorf("only questions: %v %q", kindsOf(res.Hits), res.Understood)
	}
	if res := find("worker_rlimit_nofile kind:question,todo"); len(res.Hits) != 2 || !slices.Contains(res.Understood, "only questions and todos") {
		t.Errorf("questions and todos: %v %q", kindsOf(res.Hits), res.Understood)
	}
	if res := find("worker_rlimit_nofile -kind:activity,words"); len(res.Hits) == 0 || slices.ContainsFunc(res.Hits, func(h gen.SearchHit) bool { return h.Kind == gen.SearchEvent || h.Kind == gen.SearchMessage }) ||
		!slices.Contains(res.Understood, "no activity and none of your words") {
		t.Errorf("without activity and words: %v %q", kindsOf(res.Hits), res.Understood)
	}

	// Who wrote the part that has the words.
	mine := find("worker_rlimit_nofile by:me")
	// Their note, their reply on a todo, and the lines of the activity that say what they did.
	if !slices.Contains(kindsOf(mine.Hits), "message:your words") || !slices.Contains(kindsOf(mine.Hits), "todo:exchange") || !slices.Contains(mine.Understood, "written by you") ||
		slices.ContainsFunc(mine.Hits, func(h gen.SearchHit) bool { return deref(h.By, "") != "human" }) {
		t.Errorf("what the human wrote: %v %q", kindsOf(mine.Hits), mine.Understood)
	}
	if theirs := find("worker_rlimit_nofile by:agent"); len(theirs.Hits) == 0 || slices.ContainsFunc(theirs.Hits, func(h gen.SearchHit) bool { return deref(h.By, "") == "human" || h.By == nil }) {
		t.Errorf("what agents wrote: %+v", theirs.Hits)
	}
	if named := find("worker_rlimit_nofile by:" + agentA[:strings.Index(agentA, ":")]); len(named.Hits) == 0 || slices.ContainsFunc(named.Hits, func(h gen.SearchHit) bool { return deref(h.By, "") != agentA }) {
		t.Errorf("what a named agent wrote: %+v", named.Hits)
	}
	if notMine := find("worker_rlimit_nofile -by:me"); slices.ContainsFunc(notMine.Hits, func(h gen.SearchHit) bool { return deref(h.By, "") == "human" }) || len(notMine.Hits) == 0 {
		t.Errorf("not written by the human: %+v", notMine.Hits)
	}

	// The part that has the words.
	if res := find("machine where:answer"); !slices.Equal(kindsOf(res.Hits), []string{"decision:answer"}) {
		t.Errorf("in an answer: %v", kindsOf(res.Hits))
	}
	if res := find("worker_rlimit_nofile where:details"); !slices.Equal(kindsOf(res.Hits), []string{"todo:details"}) {
		t.Errorf("in the details: %v", kindsOf(res.Hits))
	}
	// A question is the title of what was asked.
	if res := find(`"open more files" where:title kind:question`); !slices.Equal(kindsOf(res.Hits), []string{"decision:question"}) {
		t.Errorf("in the title of a question: %v", kindsOf(res.Hits))
	}
	if res := find("worker_rlimit_nofile -where:background,details,document,note,activity"); slices.ContainsFunc(res.Hits, func(h gen.SearchHit) bool { return h.Where == "background" || h.Where == "details" }) || len(res.Hits) == 0 {
		t.Errorf("parts left out: %v", kindsOf(res.Hits))
	}

	// How a thing stands.
	open := find("worker_rlimit_nofile is:open")
	if slices.ContainsFunc(open.Hits, func(h gen.SearchHit) bool {
		return h.Kind == gen.SearchDecision || h.Kind == gen.SearchEvent || h.Kind == gen.SearchMessage
	}) ||
		!slices.Contains(kindsOf(open.Hits), "todo:details") || !slices.Contains(kindsOf(open.Hits), "item:note") || !slices.Contains(open.Understood, "only what is open") {
		t.Errorf("what is open: %v %q", kindsOf(open.Hits), open.Understood)
	}
	for _, query := range []string{"worker_rlimit_nofile is:answered", "worker_rlimit_nofile is:closed", "worker_rlimit_nofile is:done"} {
		if res := find(query); !slices.Equal(kindsOf(res.Hits), []string{"decision:background"}) {
			t.Errorf("%q: %v", query, kindsOf(res.Hits))
		}
	}
	if res := find("worker_rlimit_nofile -is:open"); slices.Contains(kindsOf(res.Hits), "todo:details") || !slices.Contains(kindsOf(res.Hits), "message:your words") {
		t.Errorf("leaving out what is open: %v", kindsOf(res.Hits))
	}

	// When the part was written. The board was filled a minute apart, from 09:00 on.
	answered := b.asked.CreatedAt.Add(30 * time.Second)
	late := find("worker_rlimit_nofile after:" + answered.UTC().Format("2006-01-02T15:04:05Z"))
	if len(late.Hits) == 0 || len(late.Hits) >= len(all.Hits) || slices.ContainsFunc(late.Hits, func(h gen.SearchHit) bool { return h.At == nil || h.At.Before(answered) }) {
		t.Errorf("after a time: %v of %v", kindsOf(late.Hits), kindsOf(all.Hits))
	}
	early := find("worker_rlimit_nofile before:" + answered.UTC().Format("2006-01-02T15:04:05Z"))
	if len(early.Hits) == 0 || len(early.Hits)+len(late.Hits) != len(all.Hits) {
		t.Errorf("before a time: %d, after it %d, in all %d", len(early.Hits), len(late.Hits), len(all.Hits))
	}
	if res := find("worker_rlimit_nofile on:2026-11-19"); len(res.Hits) != len(all.Hits) || !slices.Contains(res.Understood, "on 2026-11-19 (UTC)") {
		t.Errorf("on the day: %d of %d, %q", len(res.Hits), len(all.Hits), res.Understood)
	}
	if res := find("worker_rlimit_nofile on:2026-11-18"); len(res.Hits) != 0 {
		t.Errorf("on the day before: %v", kindsOf(res.Hits))
	}

	// Leaving out, and either word.
	if res := find("worker_rlimit_nofile kind:todo -puppet"); len(res.Hits) != 0 || !slices.Contains(res.Understood, "without “puppet”") {
		t.Errorf("a todo whose exchange has the word left out: %v %q", kindsOf(res.Hits), res.Understood)
	}
	either := find("puppet OR 65536 kind:todo,question")
	if !slices.Equal(kindsOf(either.Hits), []string{"todo:exchange", "decision:background"}) || !slices.Contains(either.Understood, "either “puppet” or “65536”") ||
		!slices.Equal(either.Words, []string{"puppet", "65536"}) {
		t.Errorf("either word: %v %q %q", kindsOf(either.Hits), either.Understood, either.Words)
	}

	// Qualifiers alone: what the human answered, and what waits.
	if res := find("by:me where:answer"); !slices.Equal(kindsOf(res.Hits), []string{"decision:answer"}) || !strings.Contains(res.Hits[0].Snippet, "On the test machine only.") {
		t.Errorf("what the human answered: %+v", res.Hits)
	}
	if res := find("kind:todo is:open in:blog"); len(res.Hits) != 2 || res.Hits[0].Kind != gen.SearchTodo {
		t.Errorf("the open todos of a project: %v", kindsOf(res.Hits))
	}
	// A part without words is none: a question that nobody answered has no answer by anybody.
	if _, err := s.AskDecision(ctx, b.blog.Handle, gen.DecisionCreate{Question: "Which colour for the header?"}, agentA); err != nil {
		t.Fatal(err)
	}
	if res := find("kind:question where:answer"); len(res.Hits) != 1 {
		t.Errorf("questions with an answer: %v", kindsOf(res.Hits))
	}

	// The oldest first.
	oldest := find("worker_rlimit_nofile sort:oldest")
	if len(oldest.Hits) != len(all.Hits) || !slices.Contains(oldest.Understood, "the oldest first") {
		t.Fatalf("the oldest first: %d of %d %q", len(oldest.Hits), len(all.Hits), oldest.Understood)
	}
	for i := 1; i < len(oldest.Hits); i++ {
		if a, b := oldest.Hits[i-1].At, oldest.Hits[i].At; a != nil && b != nil && a.After(*b) {
			t.Errorf("hit %d is newer than the one after it: %v", i-1, kindsOf(oldest.Hits))
		}
	}
}

// The page chooses a project and kinds from what was found. Each choice counts inside the other,
// so that what a chip or a row of the picker promises is what a tap on it shows.
func TestWhatWasFoundIsCountedByKindAndByProject(t *testing.T) {
	b := boardToSearch(t)
	s := b.s
	all, err := s.Search(ctx, SearchFor{Words: "worker_rlimit_nofile"}, asHuman)
	if err != nil {
		t.Fatal(err)
	}
	count := func(res gen.SearchResult, handle string) int {
		for _, p := range res.Projects {
			if p.Handle == handle {
				return p.Count
			}
		}
		return 0
	}
	inShop, inBlog := count(all, b.shop.Handle), count(all, b.blog.Handle)
	if inShop == 0 || inBlog == 0 || inShop+inBlog != len(all.Hits) || len(all.Projects) != 2 {
		t.Fatalf("the projects that have hits: %+v for %d hits", all.Projects, len(all.Hits))
	}
	if first := all.Projects[0]; first.Count < all.Projects[1].Count || first.Name == "" {
		t.Errorf("the project with the most first, by name: %+v", all.Projects)
	}

	// A project chosen: its hits, the kinds counted in it, and every project still to choose from.
	blog, err := s.Search(ctx, SearchFor{Words: "worker_rlimit_nofile", Project: b.blog.Handle}, asHuman)
	if err != nil || len(blog.Hits) != inBlog || count(blog, b.shop.Handle) != inShop || count(blog, b.blog.Handle) != inBlog {
		t.Fatalf("a project chosen: %d hits, %+v %v", len(blog.Hits), blog.Projects, err)
	}
	if blog.Counts[string(gen.SearchDecision)] != 0 || blog.Counts[string(gen.SearchTodo)] != 1 || all.Counts[string(gen.SearchDecision)] != 1 {
		t.Errorf("the kinds are counted in the chosen project: %v, in all %v", blog.Counts, all.Counts)
	}

	// A kind chosen: its hits, the projects counted in it, and every kind still to choose from.
	todos, err := s.Search(ctx, SearchFor{Words: "worker_rlimit_nofile", Kinds: []string{"todo"}}, asHuman)
	if err != nil || len(todos.Hits) != 1 || len(todos.Projects) != 1 || count(todos, b.blog.Handle) != 1 {
		t.Fatalf("a kind chosen: %v %+v %v", kindsOf(todos.Hits), todos.Projects, err)
	}
	if !reflect.DeepEqual(todos.Counts, all.Counts) {
		t.Errorf("every kind is still counted: %v, want %v", todos.Counts, all.Counts)
	}

	// Both: a kind that the chosen project has none of shows nothing, and says where there is some.
	none, err := s.Search(ctx, SearchFor{Words: "worker_rlimit_nofile", Kinds: []string{"decision"}, Project: b.blog.Handle}, asHuman)
	if err != nil || len(none.Hits) != 0 || count(none, b.shop.Handle) != 1 || none.Counts[string(gen.SearchTodo)] != 1 {
		t.Errorf("a kind and a project that have nothing together: %+v %v", none, err)
	}
	// What the search itself leaves out is not there to choose.
	narrowed, err := s.Search(ctx, SearchFor{Words: "worker_rlimit_nofile in:blog kind:todo,words"}, asHuman)
	if err != nil || len(narrowed.Projects) != 1 || len(narrowed.Counts) != 2 {
		t.Errorf("a search in one project and two kinds: %+v %v %v", narrowed.Projects, narrowed.Counts, err)
	}
	if _, err := s.Search(ctx, SearchFor{Words: "worker_rlimit_nofile", Project: "0xnone"}, asHuman); err == nil {
		t.Error("a project to choose that is not there was taken")
	}
}
