package httpapi

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// The search reads every project, so only the human has it; and on request it reads the audit
// log too, where every request and hook call of the last days stands.
func TestTheSearchOverREST(t *testing.T) {
	e := newEnv(t)
	shop, blog, _ := twoProjects(e)
	inShop := func(r *http.Request) { session("claude:a1")(r); home(shop)(r) }
	inBlog := func(r *http.Request) { session("claude:b1")(r); home(blog)(r) }
	if code := e.do("POST", "/api/v1/projects/"+shop+"/todos", obj{"title": "Let the web server open more files", "notes": "In its configuration: worker_rlimit_nofile 65535;"}, nil, inShop); code != 201 {
		t.Fatalf("a todo in the shop: %d", code)
	}
	if code := e.do("POST", "/api/v1/projects/"+blog+"/decisions", obj{"question": "May worker_rlimit_nofile go up for the blog?"}, nil, inBlog); code != 201 {
		t.Fatalf("a question in the blog: %d", code)
	}
	find := "/api/v1/search?q=" + url.QueryEscape("worker_rlimit_nofile")

	var res obj
	if code := e.do("GET", find, nil, &res, asHuman); code != 200 {
		t.Fatalf("the human's search: %d %v", code, res)
	}
	hits := res["hits"].([]any)
	found := map[string]string{}
	for _, h := range hits {
		found[h.(obj)["kind"].(string)] = h.(obj)["project_handle"].(string)
	}
	if found["todo"] != shop || found["decision"] != blog || res["more"] != false || res["counts"].(obj)["todo"] != 1.0 {
		t.Fatalf("both projects are searched: %v", res)
	}
	if code := e.do("GET", find+"&project="+shop+"&kinds=todo", nil, &res, asHuman); code != 200 || len(res["hits"].([]any)) != 1 {
		t.Errorf("one project, one kind: %d %v", code, res["hits"])
	}

	// Nothing found is an empty list in the answer, with the audit log read or not.
	for _, more := range []string{"", "&audit=true"} {
		var none obj
		if code := e.do("GET", "/api/v1/search?q=nothinghasthisword"+more, nil, &none, asHuman); code != 200 {
			t.Fatalf("a search that finds nothing: %d %v", code, none)
		}
		if list, ok := none["hits"].([]any); !ok || len(list) != 0 || none["more"] != false {
			t.Errorf("nothing found%s: hits %#v, more %v", more, none["hits"], none["more"])
		}
	}

	// No agent has it: not in its own project, not with work across projects allowed.
	var no obj
	for name, who := range map[string]reqOpt{"an agent": inShop, "a command that says nothing": func(r *http.Request) { r.Header.Set("X-AIPM-Via", "cli") }} {
		if code := e.do("GET", find, nil, &no, who); code != 403 {
			t.Errorf("%s searches the board: %d %v", name, code, no)
		}
	}
	e.do("PATCH", "/api/v1/settings", obj{"cross_project": true}, nil, asHuman)
	if code := e.do("GET", find, nil, &no, inShop); code != 403 {
		t.Errorf("an agent that may work across projects searches the board: %d %v", code, no)
	}
	// What it is asked with.
	for _, bad := range []string{"", "?q=", "?q=a", "?q=worker&kinds=secrets", "?q=worker&limit=0", "?q=worker&limit=900"} {
		if code := e.do("GET", "/api/v1/search"+bad, nil, &no, asHuman); code != 400 {
			t.Errorf("%q: %d %v", bad, code, no)
		}
	}

	// The audit log: the request that wrote the todo stands there, with who made it. The searches
	// themselves do not count: they would be found by what they look for.
	var deep obj
	deadline := time.Now().Add(5 * time.Second)
	for {
		if code := e.do("GET", find+"&audit=true&kinds=audit", nil, &deep, asHuman); code != 200 {
			t.Fatalf("the audit log: %d %v", code, deep)
		}
		if len(deep["hits"].([]any)) >= 2 || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond) // the log is written after the answer
	}
	var wrote obj
	for _, h := range deep["hits"].([]any) {
		hit := h.(obj)
		if hit["kind"] != "audit" || hit["url"] != "" {
			t.Errorf("a line of the audit log: %v", hit)
		}
		if strings.Contains(hit["title"].(string), "/api/v1/search") {
			t.Errorf("a search is found by what it looks for: %v", hit)
		}
		if hit["title"] == "POST /api/v1/projects/"+shop+"/todos" {
			wrote = hit
		}
	}
	if wrote == nil || wrote["by"] != "claude:a1" || wrote["project_handle"] != shop || wrote["where"] != "request" ||
		!strings.Contains(wrote["snippet"].(string), "worker_rlimit_nofile 65535") || wrote["at"] == nil {
		t.Fatalf("the request that wrote the todo: %v among %v", wrote, deep["hits"])
	}
	if deep["audit_days"] != 1.0 || deep["audit_cut"] != false {
		t.Errorf("how much of the log was read: %v %v", deep["audit_days"], deep["audit_cut"])
	}
	// Without being asked for, the log is not read.
	if code := e.do("GET", find, nil, &res, asHuman); code != 200 || res["audit_days"] != nil {
		t.Errorf("the log read unasked: %d %v", code, res["audit_days"])
	}

	// The search language: how it was read, and what was found counted by project.
	ask := func(query string) obj {
		t.Helper()
		var out obj
		if code := e.do("GET", "/api/v1/search?q="+url.QueryEscape(query), nil, &out, asHuman); code != 200 {
			t.Fatalf("%q: %d %v", query, code, out)
		}
		return out
	}
	plain := ask("worker_rlimit_nofile")
	if len(plain["understood"].([]any)) != 0 || len(plain["projects"].([]any)) != 2 {
		t.Errorf("plain words: read back as %v, in the projects %v", plain["understood"], plain["projects"])
	}
	narrowed := ask("worker_rlimit_nofile in:" + shop + " kind:todo")
	if hits := narrowed["hits"].([]any); len(hits) != 1 || hits[0].(obj)["kind"] != "todo" || len(narrowed["understood"].([]any)) != 2 || len(narrowed["projects"].([]any)) != 1 {
		t.Errorf("a search in one project and one kind: %v", narrowed)
	}
	// The log on the search's own word, and its lines by who made them and whose they are: the
	// request that asked the question in the blog and the line of the activity about it, and
	// the request that wrote the todo in the shop.
	asked, wroteTodo := "POST /api/v1/projects/"+blog+"/decisions", "POST /api/v1/projects/"+shop+"/todos"
	for query, want := range map[string][]string{
		"worker_rlimit_nofile kind:audit by:claude:b1":                 {"event decision.asked", asked},
		"worker_rlimit_nofile kind:audit in:" + blog:                   {"event decision.asked", asked},
		"worker_rlimit_nofile kind:audit -by:claude:b1":                {wroteTodo},
		"worker_rlimit_nofile kind:audit in:blog where:request":        {asked},
		"worker_rlimit_nofile kind:audit -in:blog after:1h":            {wroteTodo},
		"worker_rlimit_nofile kind:audit before:1h":                    {},
		"worker_rlimit_nofile OR nothinghasthisword kind:audit -65535": {"event decision.asked", asked},
	} {
		out := ask(query)
		titles := []string{}
		for _, h := range out["hits"].([]any) {
			titles = append(titles, h.(obj)["title"].(string))
		}
		// The request and the line of the activity about it are of the same moment: in either order.
		slices.Sort(titles)
		slices.Sort(want)
		if !slices.Equal(titles, want) || out["audit_days"] != 1.0 {
			t.Errorf("%q: %q, want %q, days %v", query, titles, want, out["audit_days"])
		}
	}
	if out := ask("worker_rlimit_nofile also:audit"); out["audit_days"] != 1.0 || out["counts"].(obj)["audit"] != 3.0 || out["counts"].(obj)["todo"] != 1.0 {
		t.Errorf("the log beside the board: %v %v", out["audit_days"], out["counts"])
	}
	// A line of the log is not open or closed; one that is left out is not read at all.
	if out := ask("worker_rlimit_nofile kind:audit is:open"); len(out["hits"].([]any)) != 0 {
		t.Errorf("lines of the log that are open: %v", out["hits"])
	}
	if code := e.do("GET", find+"%20-kind%3Aaudit&audit=true", nil, &res, asHuman); code != 200 || res["audit_days"] != nil {
		t.Errorf("the log read though the search leaves it out: %d %v", code, res["audit_days"])
	}
	// A kind chosen of what was found leaves the log counted.
	if code := e.do("GET", find+"&audit=true&kinds=todo", nil, &res, asHuman); code != 200 || res["counts"].(obj)["audit"] != 3.0 || len(res["hits"].([]any)) != 1 {
		t.Errorf("a kind chosen with the log read: %d %v %v", code, res["counts"], res["hits"])
	}
	var refused obj
	if code := e.do("GET", "/api/v1/search?q="+url.QueryEscape("worker in:nosuchproject"), nil, &refused, asHuman); code != 400 {
		t.Errorf("a project that is not there: %d %v", code, refused)
	}
}

// A file is read from its end: the newest line first, whatever the lengths of the lines.
func TestLinesFromTheEnd(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lines.jsonl")
	var want []string
	var text strings.Builder
	for i := range 3000 {
		line := fmt.Sprintf("line %d %s", i, strings.Repeat("x", (i*37)%900))
		if i == 1500 {
			line = "long " + strings.Repeat("y", 3<<20) // longer than what is read at once
		}
		want = append(want, line)
		text.WriteString(line + "\n")
	}
	want = append(want, "no line end") // a line that is still being written
	text.WriteString("no line end")
	if err := os.WriteFile(path, []byte(text.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var got []string
	if err := linesFromEnd(f, func(line []byte) bool { got = append(got, string(line)); return true }); err != nil {
		t.Fatal(err)
	}
	slices.Reverse(got)
	if len(got) != len(want) {
		t.Fatalf("%d lines, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("line %d: %.40q, want %.40q", i, got[i], want[i])
		}
	}
	// It stops when told to.
	n := 0
	if err := linesFromEnd(f, func([]byte) bool { n++; return n < 10 }); err != nil || n != 10 {
		t.Errorf("stopped after %d lines: %v", n, err)
	}
	// An empty file has no lines.
	empty := filepath.Join(t.TempDir(), "empty")
	os.WriteFile(empty, nil, 0o600)
	e, _ := os.Open(empty)
	defer e.Close()
	if err := linesFromEnd(e, func([]byte) bool { t.Error("a line of an empty file"); return true }); err != nil {
		t.Error(err)
	}
}

// What an independent look found in the reading of the audit log before 0.15.0.
func TestTheAuditLogIsReadNewestFirst(t *testing.T) {
	e := newEnv(t)
	shop, _, _ := twoProjects(e)
	// A day with more lines that have the word than are shown: the newest are, not the oldest.
	var day strings.Builder
	for i := range 150 {
		fmt.Fprintf(&day, `{"kind":"http","method":"POST","path":"/api/v1/projects/%s/notes","home":"not said","session":"claude:a1","request":{"body":"quagga number %03d"},"ts":"2999-12-31T10:%02d:%02d.000Z"}`+"\n", shop, i, i/60, i%60)
	}
	// Lines that are no hits: a look-up of the quick find, a search, and words that only the names of fields have.
	day.WriteString(`{"kind":"http","method":"GET","path":"/api/v1/resolve","query":"q=quagga","session":"","ts":"2999-12-31T11:00:00.000Z"}` + "\n")
	day.WriteString(`{"kind":"http","method":"GET","path":"/api/v1/search","query":"q=quagga","ts":"2999-12-31T11:00:01.000Z"}` + "\n")
	day.WriteString(`{"kind":"http","method":"GET","path":"/api/v1/overview","status":200,"quagga":"a field of the line itself","ts":"2999-12-31T11:00:02.000Z"}` + "\n")
	if err := os.WriteFile(filepath.Join(e.logs, "audit-29991231.jsonl"), []byte(day.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	// Files that are no days of the log are not read, whatever they are called: a file with another
	// name, and a link that is named as the newest day and leads to a file with the word.
	aside := filepath.Join(t.TempDir(), "elsewhere.jsonl")
	for _, file := range []string{filepath.Join(e.logs, "audit-notes-of-mine.jsonl"), aside} {
		if err := os.WriteFile(file, []byte(`{"kind":"http","method":"POST","path":"/not-a-day","request":"quagga","ts":"2999-12-31T23:00:00Z"}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(aside, filepath.Join(e.logs, "audit-99991231.jsonl")); err != nil {
		t.Fatal(err)
	}
	var res obj
	if code := e.do("GET", "/api/v1/search?q=quagga&audit=true&kinds=audit", nil, &res, asHuman); code != 200 {
		t.Fatalf("the audit log: %d %v", code, res)
	}
	hits := res["hits"].([]any)
	if len(hits) != 60 || res["more"] != true || res["audit_cut"] != true || res["counts"].(obj)["audit"] != 100.0 {
		t.Fatalf("%d hits, more %v, cut %v, counts %v", len(hits), res["more"], res["audit_cut"], res["counts"])
	}
	first, last := hits[0].(obj), hits[len(hits)-1].(obj)
	if !strings.Contains(first["snippet"].(string), "quagga number 149") || !strings.Contains(last["snippet"].(string), "quagga number 090") {
		t.Errorf("the newest lines first: %v … %v", first["snippet"], last["snippet"])
	}
	// The line says its project by its address when the caller did not say where it works.
	if first["project_handle"] != shop || first["by"] != "claude:a1" || first["title"] != "POST /api/v1/projects/"+shop+"/notes" {
		t.Errorf("whose line it is: %v", first)
	}
	for _, h := range hits {
		if title := h.(obj)["title"].(string); strings.Contains(title, "/resolve") || strings.Contains(title, "/overview") || strings.Contains(title, "/not-a-day") {
			t.Errorf("a line that is no hit: %v", h)
		}
	}
	// One day was read, and it was cut there: the link and the file with another name are no days.
	if res["audit_days"] != 1.0 {
		t.Errorf("days read: %v", res["audit_days"])
	}
	if days := auditFiles(e.logs); len(days) == 0 || filepath.Base(days[0]) != "audit-29991231.jsonl" {
		t.Errorf("the days of the log, newest first: %v", days)
	}
}

// The log is looked through as it reads, not as it is written: signs that are written another
// way in the file, words over a line end, and backslashes.
func TestTheAuditLogIsReadAsItReads(t *testing.T) {
	e := newEnv(t)
	shop, _, _ := twoProjects(e)
	inShop := func(r *http.Request) { session("claude:a1")(r); home(shop)(r) }
	if code := e.do("POST", "/api/v1/projects/"+shop+"/todos", obj{"title": `Zebrafix the build in C:\new\table`,
		"notes": "Run `cd /opt/shop && make build`, then check a->b and R&D <ok>.\nThe first line ends here\nand the second line starts."}, nil, inShop); code != 201 {
		t.Fatalf("a todo: %d", code)
	}
	find := func(query, more string) []any {
		t.Helper()
		var res obj
		deadline := time.Now().Add(5 * time.Second)
		for {
			if code := e.do("GET", "/api/v1/search?audit=true&kinds=audit&q="+url.QueryEscape(query)+more, nil, &res, asHuman); code != 200 {
				t.Fatalf("%q: %d %v", query, code, res)
			}
			if hits := res["hits"].([]any); len(hits) > 0 || time.Now().After(deadline) {
				return hits
			}
			time.Sleep(50 * time.Millisecond) // the log is written after the answer
		}
	}
	// Also by the name of a field with what it says, as a line reads: in the file a quote stands between them.
	for _, query := range []string{`"make build"`, "&&", "r&d", "a->b", "<ok>", `"ends here and the second"`, `c:\new\table`, "zebrafix", `"notes: run"`, `"title: zebrafix"`} {
		hits := find(query, "")
		if len(hits) == 0 {
			t.Errorf("%q is not found in the log", query)
			continue
		}
		for _, h := range hits {
			if snippet := h.(obj)["snippet"].(string); strings.Contains(snippet, `\u00`) || strings.Contains(snippet, "C: ew") {
				t.Errorf("%q: the line is shown as it is written, not as it reads: %s", query, snippet)
			}
		}
	}
	// A project that was archived since is still the project of its lines.
	if code := e.do("PATCH", "/api/v1/projects/"+shop, obj{"archived": true}, nil, asHuman); code != 200 {
		t.Fatalf("archiving: %d", code)
	}
	hits := find("zebrafix", "&project="+shop)
	if len(hits) == 0 || hits[0].(obj)["project_handle"] != shop {
		t.Errorf("the lines of an archived project: %v", hits)
	}
}

// A number in a line reads with all its digits, however large it is.
func TestNumbersInTheAuditLogReadAsTheyAre(t *testing.T) {
	var b strings.Builder
	spoken(map[string]any{"bytes": float64(12345678), "ratio": 0.25, "ok": true, "seq": float64(3)}, &b)
	if got := b.String(); got != "bytes: 12345678 ok: true ratio: 0.25 seq: 3 " {
		t.Errorf("what a line with numbers says: %q", got)
	}
	if piece := asWritten("notes:"); piece != "notes" {
		t.Errorf("the piece of %q that a line has as it is: %q", "notes:", piece)
	}
	if piece := asWritten("localhost:7717"); piece != "localhost" {
		t.Errorf("the piece of an address that a line has as it is: %q", piece)
	}
}
