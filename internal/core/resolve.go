package core

import (
	"context"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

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
)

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
	// A reference copied from the roadmap carries the titles too ("Retry logic (P8) of Billing
	// webhooks (M20), AIPM 0x995/PL1/M20/P8"); its address alone says which item it is.
	if copied := copiedRe.FindAllStringSubmatch(query, -1); len(copied) == 1 {
		query = copied[0][1]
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
						add(85, gen.ResolveMatch{Kind: gen.ResolveMatchKindPlan, Address: p.Handle + "/" + pl.Code, Title: pl.Title,
							Summary: emptyPtr(pl.Goal), Status: ptr(pl.Status), ProjectHandle: p.Handle, ProjectName: p.Name,
							Url: "/p/" + p.Handle + "?plan=" + pl.Code})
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
				address := p.Handle + "/" + it.Path
				if active == nil || pl.ID != active.ID {
					address = p.Handle + "/" + pl.Code + "/" + it.Path
				}
				add(score, gen.ResolveMatch{Kind: gen.ResolveMatchKindItem, Address: address, Title: it.Title,
					Summary: emptyPtr(it.Summary), Status: ptr(it.Status), ProjectHandle: p.Handle, ProjectName: p.Name,
					Url: "/p/" + p.Handle + "?plan=" + pl.Code + "&item=" + url.QueryEscape(it.Path)})
			}
			if !hasItemQuery || len(text) >= 3 {
				if len(planCodes) == 0 && len(text) >= 3 && strings.Contains(strings.ToLower(pl.Title+" "+pl.Goal), text) {
					add(35, gen.ResolveMatch{Kind: gen.ResolveMatchKindPlan, Address: p.Handle + "/" + pl.Code, Title: pl.Title,
						Summary: emptyPtr(pl.Goal), Status: ptr(pl.Status), ProjectHandle: p.Handle, ProjectName: p.Name,
						Url: "/p/" + p.Handle + "?plan=" + pl.Code})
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
