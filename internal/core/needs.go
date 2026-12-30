package core

import (
	"context"
	"sort"

	"github.com/7c/aipm/internal/api/gen"
)

// Needs counts what waits on the human, by project: the number under "Needs you" on Home. It is
// taken from the overview and from the Security list as Home counts it, so that the two never
// differ.
func (s *Service) Needs(ctx context.Context) (gen.Needs, error) {
	out := gen.Needs{Projects: []gen.ProjectNeeds{}}
	o, err := s.Overview(ctx)
	if err != nil {
		return out, err
	}
	of := map[string]int{}
	for _, d := range o.Decisions {
		of[d.ProjectHandle]++
	}
	for _, w := range o.Waiting {
		of[w.ProjectHandle]++
	}
	for _, a := range o.VaultAsks {
		of[a.ProjectHandle]++
	}
	for _, v := range deref(o.VaultShut, nil) {
		of[v.ProjectHandle]++
	}
	inTerminal := func(sessions []gen.Session) int {
		n := 0
		for _, sess := range sessions {
			if string(sess.State) == sessAttention {
				n++
			}
		}
		return n
	}
	out.Total = inTerminal(o.UntrackedSessions)
	for _, p := range o.Projects {
		n := of[p.Handle] + inTerminal(p.Sessions)
		if n == 0 {
			continue
		}
		out.Total += n
		out.Projects = append(out.Projects, gen.ProjectNeeds{Id: p.Id, Handle: p.Handle, Name: p.Name, Count: n})
	}
	sort.SliceStable(out.Projects, func(i, j int) bool { return out.Projects[i].Count > out.Projects[j].Count })
	// The findings of the Security list that wait for the human, as Home counts them. They are in
	// the number for the whole board and in no project's: the list is one for all of them. It is a
	// number and nothing of a finding.
	var findings int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM security_findings WHERE unseen = 1`).Scan(&findings); err != nil {
		return out, err
	}
	out.Total += findings
	return out, nil
}
