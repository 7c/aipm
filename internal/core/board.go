package core

import (
	"context"

	"github.com/7c/aipm/internal/api/gen"
)

// Board returns what the board across projects shows, in one call: for every project that is
// not archived and has a current plan, the project, that plan with its items, and the
// project's open decisions. The order is the home screen's.
func (s *Service) Board(ctx context.Context) (gen.Board, error) {
	out := gen.Board{Projects: []gen.BoardProject{}}
	rows, err := s.allProjects(ctx, s.db, false)
	if err != nil {
		return out, err
	}
	open, err := s.decisionsWhere(ctx, s.db, `d.status = 'open' AND p.archived = 0 ORDER BY d.created_at ASC`)
	if err != nil {
		return out, err
	}
	openOf := map[string][]gen.Decision{}
	for _, d := range open {
		openOf[d.ProjectId] = append(openOf[d.ProjectId], d)
	}
	for _, p := range rows {
		plans, err := s.plansForProject(ctx, s.db, p.ID)
		if err != nil {
			return out, err
		}
		current := activePlan(plans)
		if current == nil {
			continue
		}
		entry := gen.BoardProject{Decisions: append([]gen.Decision{}, openOf[p.ID]...)}
		if entry.Project, err = s.buildProject(ctx, s.db, p); err != nil {
			return out, err
		}
		if entry.Plan, err = s.buildPlan(ctx, s.db, current, p); err != nil {
			return out, err
		}
		out.Projects = append(out.Projects, entry)
	}
	sortByAttention(out.Projects, func(bp gen.BoardProject) gen.Attention { return bp.Project.Attention })
	return out, nil
}
