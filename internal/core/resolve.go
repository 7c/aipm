package core

import (
	"context"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/7c/aipm/internal/api/gen"
)

var (
	handleRe   = regexp.MustCompile(`(?i)\b0x[0-9a-f]{3,4}\b`)
	rangeRe    = regexp.MustCompile(`(?i)\b([a-z]+)(\d+)\s*-\s*([a-z]*)(\d+)\b`)
	tokenSplit = regexp.MustCompile(`[\s/>.,:;›→]+`)
	decisionRe = regexp.MustCompile(`^d\d+$`)
	planRe     = regexp.MustCompile(`^pl\d+$`)
	// copiedRe is the address at the end of a reference copied from the roadmap: "AIPM 0x995/PL1/M20/P8".
	// A ref is any short word without spaces or slashes (validateItems).
	copiedRe = regexp.MustCompile(`(?i)\bAIPM\s+(0x[0-9a-f]{3,4}(?:/[^\s/]+)+)`)
	// planAddressRe is an address alone that names its plan: "0x995/PL1/M20/P8".
	planAddressRe = regexp.MustCompile(`(?i)^0x[0-9a-f]{3,4}/pl\d+(?:/[^\s/]+)*$`)
)

// typedAfter is what a human may type right after a pasted reference: a question mark, a full
// stop, a closing quote or bracket. It is taken off the address only when the address with it
// names nothing, as a ref may end in one too.
const typedAfter = "?!.,;:)]}\"'`”’»…"

var stopwords = map[string]bool{"of": true, "in": true, "the": true, "and": true, "for": true, "from": true, "to": true,
	"module": true, "modules": true, "phase": true, "phases": true, "step": true, "steps": true, "stage": true, "milestone": true,
	"plan": true, "decision": true, "project": true, "item": true}

type scored struct {
	m     gen.ResolveMatch
	score int
}

// Resolve turns agent shorthand such as "P8-9 of M20", "0x995/M20/P8" or "D4" into the
// things it refers to, each with a human title and a link into the UI.
func (s *Service) Resolve(ctx context.Context, query, projectRef string) (gen.ResolveResult, error) {
	out := gen.ResolveResult{Matches: []gen.ResolveMatch{}}
	query = strings.TrimSpace(query)
	if query == "" {
		return out, nil
	}
	// A reference copied from the roadmap ("Retry logic (P8) of Billing webhooks (M20), AIPM
	// 0x995/PL1/M20/P8") or an address with its plan names one item exactly.
	exact, err := s.exactMatches(ctx, query)
	if err != nil {
		return out, err
	}
	if len(exact) > 0 {
		out.Matches = exact
		return out, nil
	}
	// Otherwise the last address is read as shorthand, without the titles around it.
	if copied := copiedRe.FindAllStringSubmatch(query, -1); len(copied) > 0 {
		query = copied[len(copied)-1][1]
	}
	var projects []*projectRow
	handles := handleRe.FindAllString(query, -1)
	rest := strings.TrimSpace(handleRe.ReplaceAllString(query, " "))
	switch {
	case projectRef != "":
		p, err := s.projectByRef(ctx, s.db, projectRef)
		if err != nil {
			return out, err
		}
		projects = []*projectRow{p}
	case len(handles) > 0:
		for _, h := range handles {
			if p, err := s.projectByRef(ctx, s.db, h); err == nil {
				projects = append(projects, p)
			}
		}
	default:
		all, err := s.allProjects(ctx, s.db, false)
		if err != nil {
			return out, err
		}
		projects = all
	}

	// Expand ranges such as "P8-9" or "P8-P9" into alternatives for the last path segment.
	alternatives := map[string]bool{}
	rest = rangeRe.ReplaceAllStringFunc(rest, func(m string) string {
		g := rangeRe.FindStringSubmatch(m)
		from, _ := strconv.Atoi(g[2])
		to, _ := strconv.Atoi(g[4])
		if (g[3] != "" && !strings.EqualFold(g[1], g[3])) || to <= from || to-from > 50 {
			return strings.ReplaceAll(m, "-", " ")
		}
		for n := from; n <= to; n++ {
			alternatives[strings.ToLower(g[1])+strconv.Itoa(n)] = true
		}
		return " "
	})

	required := map[string]bool{}
	var decisionCodes, planCodes []string
	for _, tok := range tokenSplit.Split(strings.ToLower(rest), -1) {
		tok = strings.Trim(tok, "-()[]\"'")
		switch {
		case tok == "" || stopwords[tok]:
		case decisionRe.MatchString(tok):
			decisionCodes = append(decisionCodes, tok)
		case planRe.MatchString(tok):
			planCodes = append(planCodes, tok)
		default:
			// "M20-P8" written with a dash is a path.
			for _, part := range strings.Split(tok, "-") {
				if part != "" {
					required[part] = true
				}
			}
		}
	}
	hasItemQuery := len(required) > 0 || len(alternatives) > 0
	text := strings.ToLower(strings.TrimSpace(rest))

	var found []scored
	add := func(score int, m gen.ResolveMatch) { found = append(found, scored{m, score}) }

	for _, p := range projects {
		if len(handles) > 0 && !hasItemQuery && len(decisionCodes) == 0 && len(planCodes) == 0 {
			add(90, gen.ResolveMatch{Kind: gen.ResolveMatchKindProject, Address: p.Handle, Title: p.Name,
				Summary: ptr(p.location()), ProjectHandle: p.Handle, ProjectName: p.Name, Url: "/p/" + p.Handle})
		}
		plans, err := s.plansForProject(ctx, s.db, p.ID)
		if err != nil {
			return out, err
		}
		active := activePlan(plans)
		for i := range plans {
			pl := &plans[i]
			planWanted := len(planCodes) == 0
			for _, c := range planCodes {
				if strings.EqualFold(c, pl.Code) {
					planWanted = true
					if !hasItemQuery {
						add(85, planMatch(p, pl, active))
					}
				}
			}
			if !planWanted {
				continue
			}
			items, err := s.itemsForPlan(ctx, s.db, pl.ID)
			if err != nil {
				return out, err
			}
			byID := itemsByID(items)
			for j := range items {
				it := &items[j]
				score := 0
				if hasItemQuery {
					score = matchItem(it, required, alternatives)
				}
				if score == 0 && len(text) >= 3 && strings.Contains(strings.ToLower(it.Title+" "+it.Summary), text) {
					score = 40
				}
				if score == 0 {
					continue
				}
				if active != nil && pl.ID == active.ID {
					score += 5
				}
				add(score, itemMatch(p, pl, active, it, byID))
			}
			if !hasItemQuery || len(text) >= 3 {
				if len(planCodes) == 0 && len(text) >= 3 && strings.Contains(strings.ToLower(pl.Title+" "+pl.Goal), text) {
					add(35, planMatch(p, pl, active))
				}
			}
		}
		decisions, err := s.decisionsWhere(ctx, s.db, `d.project_id = ? ORDER BY d.created_at DESC`, p.ID)
		if err != nil {
			return out, err
		}
		for _, d := range decisions {
			score := 0
			for _, c := range decisionCodes {
				if strings.EqualFold(c, d.Code) {
					score = 95
				}
			}
			if score == 0 && len(decisionCodes) == 0 && len(text) >= 3 && strings.Contains(strings.ToLower(d.Question), text) {
				score = 30
			}
			if score == 0 {
				continue
			}
			add(score, gen.ResolveMatch{Kind: gen.ResolveMatchKindDecision, Address: p.Handle + "/" + d.Code, Title: d.Question,
				Status: ptr(string(d.Status)), ProjectHandle: p.Handle, ProjectName: p.Name,
				Url: "/p/" + p.Handle + "/decisions?d=" + d.Code})
		}
		if len(handles) == 0 && len(text) >= 3 && strings.Contains(strings.ToLower(p.Name+" "+p.Path), text) {
			add(50, gen.ResolveMatch{Kind: gen.ResolveMatchKindProject, Address: p.Handle, Title: p.Name,
				Summary: ptr(p.location()), ProjectHandle: p.Handle, ProjectName: p.Name, Url: "/p/" + p.Handle})
		}
	}

	sort.SliceStable(found, func(i, j int) bool { return found[i].score > found[j].score })
	// Structural matches make loose text matches noise.
	if len(found) > 0 && found[0].score >= 80 {
		for i, f := range found {
			if f.score < 80 {
				found = found[:i]
				break
			}
		}
	}
	for i, f := range found {
		if i >= 30 {
			break
		}
		out.Matches = append(out.Matches, f.m)
	}
	return out, nil
}

// matchItem scores an item against required path refs and alternatives for its own ref.
// exactMatches finds what copied references, or an address alone that names its plan, refer to,
// letter for letter: the project by its handle, the plan by its code, the item by its path. The
// project in the address counts, whatever project the caller limits the search to. Several
// references give several items, the last first: the roadmap writes the address at the end, so
// an earlier one may be part of a title. Nil when none names anything.
func (s *Service) exactMatches(ctx context.Context, query string) ([]gen.ResolveMatch, error) {
	var addresses []string
	for _, m := range copiedRe.FindAllStringSubmatch(query, -1) {
		addresses = append(addresses, m[1])
	}
	if len(addresses) == 0 && planAddressRe.MatchString(query) {
		addresses = []string{query}
	}
	var out []gen.ResolveMatch
	seen := map[string]bool{}
	for i := len(addresses) - 1; i >= 0; i-- {
		m, err := s.matchAddress(ctx, addresses[i])
		if err != nil {
			return nil, err
		}
		if m != nil && !seen[m.Url] {
			seen[m.Url] = true
			out = append(out, *m)
		}
	}
	return out, nil
}

// matchAddress looks up one address such as 0x995/PL1/M20/P8. What a human typed right after it
// is taken off one character at a time until it names something.
func (s *Service) matchAddress(ctx context.Context, address string) (*gen.ResolveMatch, error) {
	parts := strings.Split(address, "/")
	p, err := s.projectByRef(ctx, s.db, parts[0])
	if isNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	plans, err := s.plansForProject(ctx, s.db, p.ID)
	if err != nil {
		return nil, err
	}
	path := slices.Clone(parts[1:])
	for len(path) > 0 {
		m, err := s.matchPath(ctx, p, plans, path)
		if err != nil || m != nil {
			return m, err
		}
		last := path[len(path)-1]
		r, size := utf8.DecodeLastRuneInString(last)
		if size == 0 || !strings.ContainsRune(typedAfter, r) {
			return nil, nil
		}
		if last = last[:len(last)-size]; last == "" {
			path = path[:len(path)-1]
		} else {
			path[len(path)-1] = last
		}
	}
	return nil, nil
}

// matchPath finds the item at path in a project: in the plan its first part names, or else in the
// current plan. A plan code alone is the plan.
func (s *Service) matchPath(ctx context.Context, p *projectRow, plans []planRow, path []string) (*gen.ResolveMatch, error) {
	active := activePlan(plans)
	pl := active
	for i := range plans {
		if strings.EqualFold(plans[i].Code, path[0]) {
			pl, path = &plans[i], path[1:]
			break
		}
	}
	if pl == nil {
		return nil, nil
	}
	if len(path) == 0 {
		m := planMatch(p, pl, active)
		return &m, nil
	}
	items, err := s.itemsForPlan(ctx, s.db, pl.ID)
	if err != nil {
		return nil, err
	}
	want := strings.Join(path, "/")
	for i := range items {
		if strings.EqualFold(items[i].Path, want) {
			m := itemMatch(p, pl, active, &items[i], itemsByID(items))
			return &m, nil
		}
	}
	return nil, nil
}

// itemMatch is an item as resolve lists it. Its address names the plan unless it is the current
// one; the match always says its plan (code, title, whether current), its path and the items it sits in (from items, the
// plan's), so the web UI can act on it without reading the address.
func itemMatch(p *projectRow, pl, active *planRow, it *itemRow, byID map[string]*itemRow) gen.ResolveMatch {
	address := p.Handle + "/" + it.Path
	if !isCurrent(pl, active) {
		address = p.Handle + "/" + pl.Code + "/" + it.Path
	}
	return gen.ResolveMatch{Kind: gen.ResolveMatchKindItem, Address: address, Title: it.Title,
		Summary: emptyPtr(it.Summary), Status: ptr(it.Status), ProjectHandle: p.Handle, ProjectName: p.Name,
		Url:      "/p/" + p.Handle + "?plan=" + pl.Code + "&item=" + url.QueryEscape(it.Path),
		PlanCode: ptr(pl.Code), PlanTitle: ptr(pl.Title), PlanCurrent: ptr(isCurrent(pl, active)),
		ItemPath: ptr(it.Path), Parents: ptr(parentsOf(it, byID))}
}

// isCurrent says whether pl is the project's current plan.
func isCurrent(pl, active *planRow) bool { return active != nil && pl.ID == active.ID }

// itemsByID indexes a plan's items, once per plan, for parentsOf.
func itemsByID(items []itemRow) map[string]*itemRow {
	byID := make(map[string]*itemRow, len(items))
	for i := range items {
		byID[items[i].ID] = &items[i]
	}
	return byID
}

// parentsOf names the modules and phases an item sits in, nearest first.
func parentsOf(it *itemRow, byID map[string]*itemRow) []gen.ItemName {
	out := []gen.ItemName{}
	for parent := byID[it.ParentID]; parent != nil && len(out) < len(byID); parent = byID[parent.ParentID] {
		out = append(out, gen.ItemName{Ref: parent.Ref, Title: parent.Title})
	}
	return out
}

// planMatch is a plan as resolve lists it.
func planMatch(p *projectRow, pl, active *planRow) gen.ResolveMatch {
	return gen.ResolveMatch{Kind: gen.ResolveMatchKindPlan, Address: p.Handle + "/" + pl.Code, Title: pl.Title,
		Summary: emptyPtr(pl.Goal), Status: ptr(pl.Status), ProjectHandle: p.Handle, ProjectName: p.Name,
		Url: "/p/" + p.Handle + "?plan=" + pl.Code, PlanCode: ptr(pl.Code), PlanTitle: ptr(pl.Title),
		PlanCurrent: ptr(isCurrent(pl, active))}
}

func matchItem(it *itemRow, required, alternatives map[string]bool) int {
	segments := strings.Split(strings.ToLower(it.Path), "/")
	last := segments[len(segments)-1]
	have := map[string]bool{}
	for _, seg := range segments {
		have[seg] = true
	}
	for r := range required {
		if !have[r] {
			return 0
		}
	}
	if len(alternatives) > 0 {
		if !alternatives[last] {
			return 0
		}
		return 100
	}
	if !required[last] {
		return 0
	}
	if len(required) == len(segments) {
		return 100
	}
	return 80
}
