package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/core"
)

// The search for the human: everything on the board, and on request the audit log, where every
// request and hook call of the last days stands as it was made. The log is some hundred megabytes
// and is read line by line, so it has a limit in time and in hits, and says when it was cut.
const (
	auditSearchTime = 5 * time.Second
	auditSearchHits = 100
)

func (a *api) Search(ctx context.Context, r gen.SearchRequestObject) (gen.SearchResponseObject, error) {
	in := core.SearchFor{Words: r.Params.Q, Project: val(r.Params.Project), Limit: r.Params.Limit}
	for _, k := range strings.Split(val(r.Params.Kinds), ",") {
		if k = strings.TrimSpace(k); k != "" {
			in.Kinds = append(in.Kinds, k)
		}
	}
	// Everything, to count it; the limit is applied when the log has been read too.
	limit, most := 60, 200
	if in.Limit != nil {
		limit = *in.Limit
	}
	whole := in
	if limit >= 1 && limit <= most {
		whole.Limit = &most
	}
	out, err := a.s.svc.Search(ctx, whole, coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	if val(r.Params.Audit) && (len(in.Kinds) == 0 || slices.Contains(in.Kinds, string(gen.SearchAudit))) {
		project := ""
		if in.Project != "" {
			p, err := a.s.svc.GetProject(ctx, in.Project)
			if err != nil {
				return nil, err
			}
			project = p.Project.Id
		}
		hits, days, cut := a.s.searchAudit(ctx, out.Words, project)
		out.Hits = append(out.Hits, hits...)
		sort.SliceStable(out.Hits, func(i, j int) bool {
			x, y := out.Hits[i].At, out.Hits[j].At
			if x == nil || y == nil {
				return x != nil
			}
			return x.After(*y)
		})
		if len(hits) > 0 {
			out.Counts[string(gen.SearchAudit)] = len(hits)
		}
		out.AuditDays, out.AuditCut = &days, &cut
	}
	out.More = out.More || len(out.Hits) > limit
	out.Hits = out.Hits[:min(limit, len(out.Hits))]
	return gen.Search200JSONResponse(out), nil
}

// A day of the audit log, as the log itself names its files. Nothing else in that folder is read,
// whatever it is called, and nothing that is no plain file.
var auditDay = regexp.MustCompile(`^audit-[0-9]{8}\.jsonl$`)

// auditFiles are the days of the audit log, the newest first.
func auditFiles(dir string) []string {
	entries, _ := os.ReadDir(dir)
	var files []string
	for _, e := range entries {
		if info, err := os.Lstat(filepath.Join(dir, e.Name())); err == nil && info.Mode().IsRegular() && auditDay.MatchString(e.Name()) {
			files = append(files, filepath.Join(dir, e.Name()))
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(files)))
	return files
}

// linesFromEnd gives the lines of a file, the last one first, until each says to stop. The log is
// written oldest first, and what is looked for is mostly recent: read from its beginning, a
// search that ran out of time had the oldest lines of a day and none of the newest.
func linesFromEnd(f *os.File, each func(line []byte) (goOn bool)) error {
	const block = 1 << 20
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	// rest is the end of a line whose beginning stands further up in the file.
	var rest []byte
	for at := size; at > 0; {
		n := min(int64(block), at)
		at -= n
		buf := make([]byte, n, int(n)+len(rest))
		if _, err := f.ReadAt(buf, at); err != nil && err != io.EOF {
			return err
		}
		buf = append(buf, rest...)
		first := 0
		if at > 0 {
			// What stands before the first line end belongs to a line that began further up.
			if first = bytes.IndexByte(buf, '\n') + 1; first == 0 {
				rest = buf
				continue
			}
		}
		rest = append([]byte{}, buf[:first]...)
		for lines := buf[first:]; len(lines) > 0; {
			lines = bytes.TrimSuffix(lines, []byte{'\n'})
			cut := bytes.LastIndexByte(lines, '\n') + 1
			if line := lines[cut:]; len(line) > 0 && !each(line) {
				return nil
			}
			lines = lines[:cut]
		}
	}
	if len(rest) > 0 {
		each(bytes.TrimSuffix(rest, []byte{'\n'}))
	}
	return nil
}

// searchAudit reads the audit log for lines that have every word, newest first: how many days of
// it were read, and whether it was cut short by its limit in time or in hits.
func (s *Server) searchAudit(ctx context.Context, words []string, project string) (hits []gen.SearchHit, days int, cut bool) {
	hits = []gen.SearchHit{}
	if s.audit == nil || len(words) == 0 {
		return hits, 0, false
	}
	// Whose line it is: the log names a project by its id or its handle. One that was archived since
	// is still the project of its lines.
	projects := map[string]auditProject{}
	for _, archived := range []bool{false, true} {
		all, err := s.svc.ListProjects(ctx, archived)
		if err != nil {
			continue
		}
		for _, p := range all {
			n := auditProject{p.Id, p.Handle, p.Name, val(p.Theme)}
			projects[p.Id], projects[p.Handle] = n, n
		}
	}
	// A first look at the line as it is written, to pass over most of them fast: by the longest
	// piece of each word that a line has as it is. The line is then read as it reads.
	var needles [][]byte
	for _, w := range words {
		if piece := asWritten(w); len(piece) >= 2 {
			needles = append(needles, []byte(piece))
		}
	}
	began := time.Now()
	for _, file := range auditFiles(s.audit.Dir()) {
		f, err := os.Open(file)
		if err != nil {
			continue
		}
		days++
		n := 0
		_ = linesFromEnd(f, func(line []byte) bool {
			if hit, ok := auditHit(line, needles, words, project, projects); ok {
				hits = append(hits, hit)
			}
			if n++; len(hits) >= auditSearchHits || n%200 == 0 && (time.Since(began) > auditSearchTime || ctx.Err() != nil) {
				cut = true
			}
			return !cut
		})
		f.Close()
		if cut {
			break
		}
	}
	return hits, days, cut
}

type auditProject struct{ id, handle, name, theme string }

// auditHit is a line of the audit log as a hit, if what it says has every word. A search and a
// look-up of the quick find are none: they would be found by what they look for.
func auditHit(line []byte, needles [][]byte, words []string, project string, projects map[string]auditProject) (gen.SearchHit, bool) {
	low := bytes.ToLower(line)
	for _, n := range needles {
		if !bytes.Contains(low, n) {
			return gen.SearchHit{}, false
		}
	}
	var rec struct {
		Ts, Kind, Method, Path, Query, Session, Actor, Home, Project, Type, Summary string
		Request, Response, Data                                                     any
	}
	if json.Unmarshal(line, &rec) != nil || rec.Path == "/api/v1/search" || rec.Path == "/api/v1/resolve" {
		return gen.SearchHit{}, false
	}
	// What the line says, as it reads, and not what its own fields are called: every line has a
	// status and a kind.
	var said strings.Builder
	hit := gen.SearchHit{Kind: gen.SearchAudit, Where: "request", Title: strings.TrimSpace(rec.Method + " " + rec.Path)}
	if rec.Kind == "http" {
		spoken(rec.Request, &said)
		spoken(rec.Response, &said)
		said.WriteString(rec.Path + " " + rec.Query + " " + rec.Session)
	} else {
		hit.Where, hit.Title = "activity", strings.TrimSpace(rec.Kind+" "+rec.Type)
		said.WriteString(rec.Summary + " ")
		spoken(rec.Data, &said)
		said.WriteString(rec.Session)
	}
	text := said.String()
	if !hasAll(text, words) {
		return gen.SearchHit{}, false
	}
	hit.Snippet = core.Snippet(text, words)
	// Which project: where the caller said it works, or else the one that the address names.
	named := ""
	if _, after, ok := strings.Cut(rec.Path, "/api/v1/projects/"); ok {
		named, _, _ = strings.Cut(after, "/")
	}
	var whose auditProject
	for _, ref := range []string{rec.Home, rec.Project, named} {
		if p, ok := projects[ref]; ok {
			whose = p
			break
		}
	}
	if project != "" && whose.id != project {
		return gen.SearchHit{}, false
	}
	if whose.id != "" {
		hit.ProjectHandle, hit.ProjectName = &whose.handle, &whose.name
		if whose.theme != "" {
			hit.Theme = &whose.theme
		}
	}
	if by := rec.Session; by != "" {
		hit.By = &by
	} else if rec.Actor != "" {
		hit.By = &rec.Actor
	}
	if at, err := time.Parse(time.RFC3339Nano, rec.Ts); err == nil {
		hit.At = &at
	}
	return hit, true
}

func hasAll(text string, words []string) bool {
	text = strings.Join(strings.Fields(strings.ToLower(text)), " ")
	for _, w := range words {
		if !strings.Contains(text, w) {
			return false
		}
	}
	return true
}

// asWritten is the longest piece of a word that a line of the log has as it is. The log writes
// some signs another way (&, <, > and quotes as escapes), and a space in the words may be a line
// end there.
func asWritten(word string) string {
	longest := ""
	for _, piece := range strings.FieldsFunc(word, func(r rune) bool {
		return r == '&' || r == '<' || r == '>' || r == '"' || r == '\\' || r == '\u2028' || r == '\u2029' || unicode.IsSpace(r) || unicode.IsControl(r)
	}) {
		if len(piece) > len(longest) {
			longest = piece
		}
	}
	return longest
}

// spoken writes what a part of a line says: the names and the values in it, in the order they
// have, as words. Names are sorted, since the log does not keep their order.
func spoken(v any, b *strings.Builder) {
	switch x := v.(type) {
	case string:
		b.WriteString(x + " ")
	case float64, bool:
		fmt.Fprint(b, x, " ")
	case []any:
		for _, e := range x {
			spoken(e, b)
		}
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			b.WriteString(k + ": ")
			spoken(x[k], b)
		}
	}
}
