package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

type planRow struct {
	ID, ProjectID, Code, Title, Goal, Status string
	DocVersion                               int
	CreatedAt, UpdatedAt                     time.Time
	// FinishedAt is when it became done or abandoned; ArchivedAt and KeptAt are only set on a
	// finished plan.
	FinishedAt, ArchivedAt, KeptAt *time.Time
	ArchivedBy                     string
}

const planCols = `id, project_id, code, title, goal, status, doc_version, created_at, updated_at, finished_at, archived_at, archived_by, kept_at`

func scanPlan(sc scanner) (*planRow, error) {
	var p planRow
	var created, updated string
	var finished, archived, archivedBy, kept sql.NullString
	if err := sc.Scan(&p.ID, &p.ProjectID, &p.Code, &p.Title, &p.Goal, &p.Status, &p.DocVersion, &created, &updated,
		&finished, &archived, &archivedBy, &kept); err != nil {
		return nil, err
	}
	p.CreatedAt, p.UpdatedAt = parseTS(created), parseTS(updated)
	p.FinishedAt, p.ArchivedAt, p.KeptAt = parseTSPtr(finished), parseTSPtr(archived), parseTSPtr(kept)
	p.ArchivedBy = archivedBy.String
	return &p, nil
}

// reviewAfter is how long after a plan was finished, or last kept, an agent is asked whether it
// is still relevant (the human, 2026-12-23: "after 14 days").
const reviewAfter = 14 * 24 * time.Hour

func planFinished(status string) bool { return status == planDone || status == planAbandoned }

// moveStatus gives the plan its next status and what follows from it: a plan that is finished
// now knows since when, and one that is open again is not finished, kept or archived.
func (p *planRow) moveStatus(next string, now time.Time) {
	switch {
	case !planFinished(next):
		p.FinishedAt, p.KeptAt, p.ArchivedAt, p.ArchivedBy = nil, nil, nil, ""
	case p.FinishedAt == nil:
		p.FinishedAt = &now
	}
	p.Status = next
}

// reviewDue says whether an agent is to decide now whether the finished plan is still relevant.
func (p *planRow) reviewDue(now time.Time) bool {
	if p.FinishedAt == nil || p.ArchivedAt != nil {
		return false
	}
	since := *p.FinishedAt
	if p.KeptAt != nil && p.KeptAt.After(since) {
		since = *p.KeptAt
	}
	return now.Sub(since) >= reviewAfter
}

// savePlanState writes a plan's status with its finished, kept and archived times.
func savePlanState(ctx context.Context, t *txn, p *planRow) error {
	_, err := t.ExecContext(ctx, `UPDATE plans SET status = ?, finished_at = ?, archived_at = ?, archived_by = ?, kept_at = ?, updated_at = ? WHERE id = ?`,
		p.Status, tsOrNull(p.FinishedAt), tsOrNull(p.ArchivedAt), emptyNull(p.ArchivedBy), tsOrNull(p.KeptAt), ts(p.UpdatedAt), p.ID)
	return err
}

func (p *planRow) label() string { return fmt.Sprintf("%q (%s)", p.Title, p.Code) }

type itemRow struct {
	ID, PlanID, ParentID, Ref, Path, Title, Summary, Status, PrevStatus string
	Note                                                                sql.NullString
	Depth, Position                                                     int
	StartedAt, FinishedAt                                               sql.NullString
	StatusSince, UpdatedAt, CreatedAt                                   time.Time
	ActiveSeconds, WaitingSeconds                                       int64
}

// label names an item for humans: title first, ref beside it.
func (it *itemRow) label() string { return fmt.Sprintf("%s (%s)", it.Title, it.Ref) }

var itemCols = itemColumns("")

// itemColumns lists what scanItem reads, each with the given table prefix such as "i.".
func itemColumns(t string) string {
	return strings.NewReplacer("$", t).Replace(`$id, $plan_id, COALESCE($parent_id,''), $ref, $path, $title, $summary, $status, COALESCE($prev_status,''), $note,
	$depth, $position, $started_at, $finished_at, $status_since, $active_seconds, $waiting_seconds, $updated_at, $created_at`)
}

// scanItem reads an item, and into more what a query asks for after it.
func scanItem(sc scanner, more ...any) (*itemRow, error) {
	var it itemRow
	var since, updated, created string
	if err := sc.Scan(append([]any{&it.ID, &it.PlanID, &it.ParentID, &it.Ref, &it.Path, &it.Title, &it.Summary, &it.Status, &it.PrevStatus,
		&it.Note, &it.Depth, &it.Position, &it.StartedAt, &it.FinishedAt, &since, &it.ActiveSeconds, &it.WaitingSeconds, &updated, &created}, more...)...); err != nil {
		return nil, err
	}
	it.StatusSince, it.UpdatedAt, it.CreatedAt = parseTS(since), parseTS(updated), parseTS(created)
	return &it, nil
}

func (s *Service) plansForProject(ctx context.Context, db q, projectID string) ([]planRow, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+planCols+` FROM plans WHERE project_id = ? ORDER BY created_at, code`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []planRow
	for rows.Next() {
		p, err := scanPlan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

func (s *Service) planByID(ctx context.Context, db q, id string) (*planRow, error) {
	p, err := scanPlan(db.QueryRowContext(ctx, `SELECT `+planCols+` FROM plans WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNotFound("plan %q not found", id)
	}
	return p, err
}

// planByRef finds a plan of a project by code or id; an empty ref means the active plan.
func (s *Service) planByRef(ctx context.Context, db q, projectID, ref string) (*planRow, error) {
	plans, err := s.plansForProject(ctx, db, projectID)
	if err != nil {
		return nil, err
	}
	ref = strings.TrimSpace(ref)
	if ref == "" {
		if p := activePlan(plans); p != nil {
			return p, nil
		}
		if len(plans) > 0 {
			return nil, errNotFound("every plan of this project is %s: name one by its code, or submit a new one", whyNoPlan(plans))
		}
		return nil, errNotFound("this project has no plan yet; submit one first")
	}
	for i := range plans {
		if plans[i].ID == ref || strings.EqualFold(plans[i].Code, ref) {
			return &plans[i], nil
		}
	}
	return nil, errNotFound("plan %q not found in this project", ref)
}

// whyNoPlan says what the plans of a project are when none of them is the current plan, which
// happens when each is archived or abandoned.
func whyNoPlan(plans []planRow) string {
	switch archived := archivedPlans(plans); archived {
	case len(plans):
		return "archived"
	case 0:
		return "abandoned"
	default:
		return "abandoned or archived"
	}
}

// activePlan picks the plan the human most likely cares about right now.
func activePlan(plans []planRow) *planRow {
	rank := map[string]int{planActive: 0, planPlanned: 1, planPlanning: 2, planPaused: 3, planDone: 4}
	var best *planRow
	for i := range plans {
		p := &plans[i]
		r, ok := rank[p.Status]
		if !ok || p.ArchivedAt != nil {
			continue
		}
		if best == nil || r < rank[best.Status] || (r == rank[best.Status] && p.UpdatedAt.After(best.UpdatedAt)) {
			best = p
		}
	}
	return best
}

func (s *Service) itemsForPlan(ctx context.Context, db q, planID string) ([]itemRow, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+itemCols+` FROM items WHERE plan_id = ? ORDER BY depth, position`, planID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []itemRow
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *it)
	}
	return out, rows.Err()
}

func (s *Service) itemByID(ctx context.Context, db q, id string) (*itemRow, error) {
	it, err := scanItem(db.QueryRowContext(ctx, `SELECT `+itemCols+` FROM items WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNotFound("item %q not found", id)
	}
	return it, err
}

var pathSplit = regexp.MustCompile(`\s*[/>.›]\s*|\s+`)

// findItem locates an item of a plan by path (`M20/P8`, also `M20.P8`, `M20 > P8`, `M20 P8`)
// or by a ref that is unique within the plan.
func (s *Service) findItem(ctx context.Context, db q, plan *planRow, ref string) (*itemRow, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, errBad("item is required")
	}
	items, err := s.itemsForPlan(ctx, db, plan.ID)
	if err != nil {
		return nil, err
	}
	it, ambiguous := itemInPlan(items, ref)
	if it != nil {
		return it, nil
	}
	if len(ambiguous) > 0 {
		return nil, errBad("item ref %q is ambiguous, use a full path: %s", ref, strings.Join(ambiguous, ", "))
	}
	return nil, s.itemNotFound(ctx, db, plan, items, ref)
}

// itemInPlan finds ref among items: by path first, then by a ref that only one item has. When
// several items have that ref, their paths come back instead.
func itemInPlan(items []itemRow, ref string) (*itemRow, []string) {
	candidates := []string{ref, strings.Join(pathSplit.Split(ref, -1), "/")}
	if strings.Contains(ref, "-") {
		candidates = append(candidates, strings.ReplaceAll(ref, "-", "/"))
	}
	for _, c := range candidates {
		for i := range items {
			if strings.EqualFold(items[i].Path, c) {
				return &items[i], nil
			}
		}
	}
	var hits []*itemRow
	for i := range items {
		if strings.EqualFold(items[i].Ref, ref) {
			hits = append(hits, &items[i])
		}
	}
	if len(hits) == 1 {
		return hits[0], nil
	}
	paths := make([]string, 0, len(hits))
	for _, h := range hits {
		paths = append(paths, h.Path)
	}
	return nil, paths
}

// itemNotFound says which plan was searched, what it holds, and which other plan of the
// project has the item, so an agent that meant another plan can name it.
func (s *Service) itemNotFound(ctx context.Context, db q, plan *planRow, items []itemRow, ref string) error {
	known := make([]string, 0, min(len(items), maxKnownItems))
	for i := 0; i < len(items) && i < maxKnownItems; i++ {
		known = append(known, items[i].Path)
	}
	msg := fmt.Sprintf("item %q not found in plan %q (%s); known items: %s", ref, plan.Title, plan.Code, strings.Join(known, ", "))
	others, err := s.plansForProject(ctx, db, plan.ProjectID)
	if err != nil {
		return err
	}
	for i := range others {
		other := &others[i]
		if other.ID == plan.ID {
			continue
		}
		otherItems, err := s.itemsForPlan(ctx, db, other.ID)
		if err != nil {
			return err
		}
		if it, ambiguous := itemInPlan(otherItems, ref); it != nil || len(ambiguous) > 0 {
			msg += fmt.Sprintf(". %q is in plan %q (%s): name that plan (plan %s; on the command line --plan %s)", ref, other.Title, other.Code, other.Code, other.Code)
			break
		}
	}
	return errNotFound("%s", msg)
}

// maxKnownItems is how many items a not-found message lists.
const maxKnownItems = 30

// planProgress counts finished modules (depth 1), ignoring skipped ones.
func planProgress(items []itemRow) gen.Progress {
	var p gen.Progress
	for i := range items {
		if items[i].Depth != 1 || items[i].Status == stSkipped {
			continue
		}
		p.Total++
		if items[i].Status == stDone {
			p.Done++
		}
	}
	return p
}

// nowLine names the item in progress in plain language, or what is waiting on the human.
func nowLine(items []itemRow) *string {
	byID := map[string]*itemRow{}
	for i := range items {
		byID[items[i].ID] = &items[i]
	}
	pick := func(status string) *itemRow {
		var best *itemRow
		for i := range items {
			it := &items[i]
			if it.Status != status {
				continue
			}
			if best == nil || it.Depth > best.Depth || (it.Depth == best.Depth && it.UpdatedAt.After(best.UpdatedAt)) {
				best = it
			}
		}
		return best
	}
	chain := func(it *itemRow) string {
		var parts []string
		for cur := it; cur != nil; cur = byID[cur.ParentID] {
			parts = append([]string{cur.label()}, parts...)
		}
		return strings.Join(parts, " › ")
	}
	if it := pick(stInProgress); it != nil {
		return ptr(chain(it))
	}
	if it := pick(stWaiting); it != nil {
		return ptr("Waiting on you: " + chain(it))
	}
	if it := pick(stBlocked); it != nil {
		return ptr("Blocked: " + chain(it))
	}
	if it := pick(stReview); it != nil {
		return ptr("In review: " + chain(it))
	}
	return nil
}

func (s *Service) buildPlan(ctx context.Context, db q, p *planRow, proj *projectRow) (gen.Plan, error) {
	out := gen.Plan{Id: p.ID, ProjectId: p.ProjectID, ProjectHandle: proj.Handle, Code: p.Code, Title: p.Title, Goal: p.Goal,
		Status: gen.PlanStatus(p.Status), DocVersion: p.DocVersion, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
		FinishedAt: p.FinishedAt, ArchivedAt: p.ArchivedAt, KeptAt: p.KeptAt, ReviewDue: p.reviewDue(s.now())}
	if p.ArchivedBy != "" {
		out.ArchivedBy = &p.ArchivedBy
	}
	items, err := s.itemsForPlan(ctx, db, p.ID)
	if err != nil {
		return out, err
	}
	ex, err := s.extrasFor(ctx, db, p.ID, p.ProjectID, items)
	if err != nil {
		return out, err
	}
	out.Progress = planProgress(items)
	out.Added = ptr(addedLater(items, p.CreatedAt))
	out.Items = buildItemTree(items, ex, "")
	return out, nil
}

func (s *Service) openDecisionCodes(ctx context.Context, db q, planID string) (map[string][]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT item_id, code FROM decisions
		WHERE plan_id = ? AND status = 'open' AND item_id IS NOT NULL ORDER BY created_at`, planID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var item, code string
		if err := rows.Scan(&item, &code); err != nil {
			return nil, err
		}
		out[item] = append(out[item], code)
	}
	return out, rows.Err()
}

func buildItem(it *itemRow, ex *itemExtras) gen.Item {
	codes := ex.open[it.ID]
	if codes == nil {
		codes = []string{}
	}
	out := gen.Item{
		Id: it.ID, PlanId: it.PlanID, Ref: it.Ref, Path: it.Path, Title: it.Title, Summary: it.Summary,
		Status: gen.ItemStatus(it.Status), Note: strPtr(it.Note), Depth: it.Depth, Position: it.Position,
		StartedAt: parseTSPtr(it.StartedAt), FinishedAt: parseTSPtr(it.FinishedAt), StatusSince: it.StatusSince,
		ActiveSeconds: it.ActiveSeconds, WaitingSeconds: it.WaitingSeconds, OpenDecisions: codes,
		Children: []gen.Item{}, UpdatedAt: it.UpdatedAt,
	}
	if words, ok := ex.sentBack[it.ID]; ok {
		out.SentBack = &words
	}
	if waitsOnHuman(it.Status) {
		todos := ex.forYou[it.ID]
		if todos == nil {
			todos = []gen.Todo{}
		}
		out.TodosForYou = &todos
		if at, ok := ex.replied[it.ID]; ok {
			out.RepliedAt = &at
		}
	}
	return out
}

func buildItemTree(items []itemRow, ex *itemExtras, parentID string) []gen.Item {
	out := []gen.Item{}
	for i := range items {
		if items[i].ParentID != parentID {
			continue
		}
		node := buildItem(&items[i], ex)
		node.Children = buildItemTree(items, ex, items[i].ID)
		out = append(out, node)
	}
	return out
}

var bareCode = regexp.MustCompile(`^[A-Za-z]{0,6}[-_ .]?\d+([-_. ]\d+)*$`)

// validateItems enforces the rule that makes agent shorthand resolvable: every item has a
// short ref and a real human title.
func validateItems(inputs []gen.ItemInput, depth int, parentPath string) error {
	if depth > 4 {
		return errBad("items may be nested at most 4 levels deep (at %s)", parentPath)
	}
	seen := map[string]bool{}
	for _, in := range inputs {
		ref := strings.TrimSpace(in.Ref)
		where := strings.TrimPrefix(parentPath+"/"+ref, "/")
		switch {
		case ref == "":
			return errBad("every item needs a ref (under %q)", parentPath)
		case len(ref) > 24 || strings.ContainsAny(ref, "/ \t\n"):
			return errBad("ref %q must be short and without spaces or slashes", ref)
		case seen[strings.ToLower(ref)]:
			return errBad("ref %q is used twice under %q", ref, parentPath)
		}
		seen[strings.ToLower(ref)] = true
		title := strings.TrimSpace(in.Title)
		if title == "" || strings.EqualFold(title, ref) || bareCode.MatchString(title) {
			return errBad("item %s needs a human title, not a code (got %q); the human reads titles such as \"Billing webhooks\"", where, in.Title)
		}
		if in.Status != nil && !itemStatuses[string(*in.Status)] {
			return errBad("item %s has unknown status %q", where, *in.Status)
		}
		if in.Children != nil {
			if err := validateItems(*in.Children, depth+1, where); err != nil {
				return err
			}
		}
	}
	return nil
}

// upsertItems creates or updates items by path and records which paths were listed.
func (s *Service) upsertItems(ctx context.Context, t *txn, proj *projectRow, plan *planRow, existing map[string]*itemRow,
	parentID, parentPath string, depth int, inputs []gen.ItemInput, seen map[string]bool, session string) error {
	now := s.now()
	for i, in := range inputs {
		ref := strings.TrimSpace(in.Ref)
		p := strings.TrimPrefix(parentPath+"/"+ref, "/")
		key := strings.ToLower(p)
		seen[key] = true
		title, summary := strings.TrimSpace(in.Title), strings.TrimSpace(deref(in.Summary, ""))
		it := existing[key]
		if it == nil {
			status := stTodo
			if in.Status != nil {
				status = string(*in.Status)
			}
			it = &itemRow{ID: newID("itm"), PlanID: plan.ID, ParentID: parentID, Ref: ref, Path: p, Title: title,
				Summary: summary, Status: status, Depth: depth, Position: i, StatusSince: now, UpdatedAt: now}
			var started, finished any
			if status == stInProgress || status == stDone {
				started = ts(now)
			}
			if status == stDone {
				finished = ts(now)
			}
			if _, err := t.ExecContext(ctx, `INSERT INTO items
				(id, plan_id, parent_id, ref, path, title, summary, status, depth, position, started_at, finished_at, status_since, created_at, updated_at)
				VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
				it.ID, plan.ID, emptyNull(parentID), ref, p, title, summary, status, depth, i, started, finished, ts(now), ts(now), ts(now)); err != nil {
				return err
			}
			existing[key] = it
		} else {
			if in.Summary == nil {
				summary = it.Summary
			}
			if _, err := t.ExecContext(ctx, `UPDATE items SET title = ?, summary = ?, position = ?, updated_at = ? WHERE id = ?`,
				title, summary, i, ts(now), it.ID); err != nil {
				return err
			}
			it.Title, it.Summary, it.Position = title, summary, i
			if in.Status != nil && string(*in.Status) != it.Status {
				if err := s.setItemStatus(ctx, t, proj, plan, it, string(*in.Status), nil, session); err != nil {
					return err
				}
			}
		}
		if in.Children != nil {
			if err := s.upsertItems(ctx, t, proj, plan, existing, it.ID, p, depth+1, *in.Children, seen, session); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) nextCode(ctx context.Context, db q, table, prefix, projectID string) (string, error) {
	rows, err := db.QueryContext(ctx, `SELECT code FROM `+table+` WHERE project_id = ?`, projectID)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	max := 0
	for rows.Next() {
		var code string
		if err := rows.Scan(&code); err != nil {
			return "", err
		}
		if n, err := strconv.Atoi(strings.TrimPrefix(code, prefix)); err == nil && n > max {
			max = n
		}
	}
	return fmt.Sprintf("%s%d", prefix, max+1), rows.Err()
}

// CreatePlan stores a new plan with its item tree and optional document.
func (s *Service) CreatePlan(ctx context.Context, projectRef string, in gen.PlanCreate, session string) (gen.Plan, error) {
	session = agentSession(session) // what is not a session id names nobody
	var out gen.Plan
	err := s.write(ctx, func(t *txn) error {
		proj, err := s.projectByRef(ctx, t, projectRef)
		if err != nil {
			return err
		}
		title := strings.TrimSpace(in.Title)
		if title == "" {
			return errBad("plan title is required")
		}
		var items []gen.ItemInput
		if in.Items != nil {
			items = *in.Items
		}
		if err := validateItems(items, 1, ""); err != nil {
			return err
		}
		status := planPlanned
		if len(items) == 0 {
			status = planPlanning
		}
		if in.Status != nil {
			if !planStatuses[string(*in.Status)] {
				return errBad("unknown plan status %q", *in.Status)
			}
			status = string(*in.Status)
		}
		code, err := s.nextCode(ctx, t, "plans", "PL", proj.ID)
		if err != nil {
			return err
		}
		now := s.now()
		plan := &planRow{ID: newID("pln"), ProjectID: proj.ID, Code: code, Title: title,
			Goal: strings.TrimSpace(deref(in.Goal, "")), CreatedAt: now, UpdatedAt: now}
		plan.moveStatus(status, now)
		if _, err := t.ExecContext(ctx, `INSERT INTO plans (id, project_id, code, title, goal, status, doc_version, created_by, created_at, updated_at, finished_at)
			VALUES (?,?,?,?,?,?,0,?,?,?,?)`, plan.ID, proj.ID, code, title, plan.Goal, status, emptyNull(session), ts(now), ts(now), tsOrNull(plan.FinishedAt)); err != nil {
			return err
		}
		if doc := deref(in.Document, ""); strings.TrimSpace(doc) != "" {
			if err := s.storeDocument(ctx, t, plan, doc); err != nil {
				return err
			}
		}
		if err := s.upsertItems(ctx, t, proj, plan, map[string]*itemRow{}, "", "", 1, items, map[string]bool{}, session); err != nil {
			return err
		}
		if err := t.emit(ctx, evt{Type: "plan.created", Project: proj, PlanID: plan.ID, Session: session, Actor: actorOf(session),
			Summary: fmt.Sprintf("Plan %s submitted with %d modules", plan.label(), len(items))}); err != nil {
			return err
		}
		if err := s.autoPlanStatus(ctx, t, proj, plan, ""); err != nil {
			return err
		}
		if err := s.touchSession(ctx, t, session, proj); err != nil {
			return err
		}
		out, err = s.buildPlan(ctx, t, plan, proj)
		return err
	})
	return out, err
}

func (s *Service) storeDocument(ctx context.Context, t *txn, plan *planRow, doc string) error {
	plan.DocVersion++
	now := s.now()
	if _, err := t.ExecContext(ctx, `INSERT INTO plan_documents (plan_id, version, body, created_at) VALUES (?,?,?,?)`,
		plan.ID, plan.DocVersion, doc, ts(now)); err != nil {
		return err
	}
	_, err := t.ExecContext(ctx, `UPDATE plans SET doc_version = ?, updated_at = ? WHERE id = ?`, plan.DocVersion, ts(now), plan.ID)
	return err
}

func (s *Service) planAndProject(ctx context.Context, db q, planID string) (*planRow, *projectRow, error) {
	plan, err := s.planByID(ctx, db, planID)
	if err != nil {
		return nil, nil, err
	}
	proj, err := s.projectByRef(ctx, db, plan.ProjectID)
	return plan, proj, err
}

// GetPlan returns one plan with its item tree.
func (s *Service) GetPlan(ctx context.Context, planID string) (gen.Plan, error) {
	plan, proj, err := s.planAndProject(ctx, s.db, planID)
	if err != nil {
		return gen.Plan{}, err
	}
	return s.buildPlan(ctx, s.db, plan, proj)
}

// ListPlans returns all plans of a project.
func (s *Service) ListPlans(ctx context.Context, projectRef string) ([]gen.Plan, error) {
	proj, err := s.projectByRef(ctx, s.db, projectRef)
	if err != nil {
		return nil, err
	}
	plans, err := s.plansForProject(ctx, s.db, proj.ID)
	if err != nil {
		return nil, err
	}
	out := make([]gen.Plan, 0, len(plans))
	for i := range plans {
		p, err := s.buildPlan(ctx, s.db, &plans[i], proj)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// PatchPlan changes a plan's title, goal or status, archives or restores it, or records that an
// agent keeps it. Who is the human is what the transport authenticated.
func (s *Service) PatchPlan(ctx context.Context, planID string, in gen.PlanPatch, who Caller) (gen.Plan, error) {
	session := ""
	if !who.Human {
		session = agentSession(who.Session) // what is not a session id names nobody
	}
	var out gen.Plan
	err := s.write(ctx, func(t *txn) error {
		plan, proj, err := s.planAndProject(ctx, t, planID)
		if err != nil {
			return err
		}
		now := s.now()
		var said []string
		// What the plan says and its status. Only these make it the plan changed last, which is
		// what picks the current plan among plans of the same status; archiving, restoring and
		// keeping an old plan must not make it the current one.
		changed := false
		if in.Title != nil {
			title := strings.TrimSpace(*in.Title)
			if title == "" {
				return errBad("plan title must not be empty")
			}
			if title != plan.Title {
				plan.Title, changed = title, true
			}
		}
		if in.Goal != nil {
			if goal := strings.TrimSpace(*in.Goal); goal != plan.Goal {
				plan.Goal, changed = goal, true
			}
		}
		if in.Status != nil && string(*in.Status) != plan.Status {
			if !planStatuses[string(*in.Status)] {
				return errBad("unknown plan status %q", *in.Status)
			}
			plan.moveStatus(string(*in.Status), now)
			said, changed = append(said, "is now "+plan.Status), true
		}
		finishedOnly := func(what string) error {
			if planFinished(plan.Status) {
				return nil
			}
			return errBad("only a done or abandoned plan can be %s; %s is %s", what, plan.label(), plan.Status)
		}
		if in.Archived != nil && *in.Archived != (plan.ArchivedAt != nil) {
			if *in.Archived {
				if err := finishedOnly("archived"); err != nil {
					return err
				}
				plan.ArchivedAt, plan.ArchivedBy = &now, who.Name()
				said = append(said, "archived")
			} else {
				// Brought back, it is relevant: the 14 days count again from now.
				plan.ArchivedAt, plan.ArchivedBy, plan.KeptAt = nil, "", &now
				said = append(said, "restored")
			}
		}
		if deref(in.Kept, false) {
			if err := finishedOnly("kept"); err != nil {
				return err
			}
			plan.KeptAt = &now
			said = append(said, "kept: still relevant")
		}
		if !changed && len(said) == 0 {
			out, err = s.buildPlan(ctx, t, plan, proj) // nothing to change, nothing to tell
			return err
		}
		if len(said) == 0 {
			said = append(said, "updated")
		}
		if changed {
			plan.UpdatedAt = now
		}
		if _, err := t.ExecContext(ctx, `UPDATE plans SET title = ?, goal = ? WHERE id = ?`, plan.Title, plan.Goal, plan.ID); err != nil {
			return err
		}
		if err := savePlanState(ctx, t, plan); err != nil {
			return err
		}
		if err := t.emit(ctx, evt{Type: "plan.updated", Project: proj, PlanID: plan.ID, Session: session, Actor: who.Name(),
			Summary: fmt.Sprintf("Plan %s %s", plan.label(), strings.Join(said, ", ")),
			Data:    map[string]any{"status": plan.Status, "archived": plan.ArchivedAt != nil}}); err != nil {
			return err
		}
		if err := s.touchSession(ctx, t, session, proj); err != nil {
			return err
		}
		out, err = s.buildPlan(ctx, t, plan, proj)
		return err
	})
	return out, err
}

// PutPlanDocument stores a new version of the plan document.
func (s *Service) PutPlanDocument(ctx context.Context, planID, doc, session string) (gen.PlanDocument, error) {
	session = agentSession(session) // what is not a session id names nobody
	err := s.write(ctx, func(t *txn) error {
		plan, proj, err := s.planAndProject(ctx, t, planID)
		if err != nil {
			return err
		}
		if strings.TrimSpace(doc) == "" {
			return errBad("document is empty")
		}
		if err := s.storeDocument(ctx, t, plan, doc); err != nil {
			return err
		}
		if err := s.touchSession(ctx, t, session, proj); err != nil {
			return err
		}
		return t.emit(ctx, evt{Type: "plan.document", Project: proj, PlanID: plan.ID, Session: session, Actor: actorOf(session),
			Summary: fmt.Sprintf("Plan %s document updated (version %d)", plan.label(), plan.DocVersion)})
	})
	if err != nil {
		return gen.PlanDocument{}, err
	}
	return s.GetPlanDocument(ctx, planID, 0)
}

// GetPlanDocument returns a document version; version 0 means the latest.
func (s *Service) GetPlanDocument(ctx context.Context, planID string, version int) (gen.PlanDocument, error) {
	out := gen.PlanDocument{PlanId: planID}
	plan, err := s.planByID(ctx, s.db, planID)
	if err != nil {
		return out, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT version, created_at FROM plan_documents WHERE plan_id = ? ORDER BY version`, planID)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var v int
		var created string
		if err := rows.Scan(&v, &created); err != nil {
			rows.Close()
			return out, err
		}
		out.Versions = append(out.Versions, struct {
			CreatedAt time.Time `json:"created_at"`
			Version   int       `json:"version"`
		}{parseTS(created), v})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}
	if version == 0 {
		version = plan.DocVersion
	}
	if version == 0 {
		return out, errNotFound("plan %s has no document", plan.Code)
	}
	out.Version = version
	err = s.db.QueryRowContext(ctx, `SELECT body FROM plan_documents WHERE plan_id = ? AND version = ?`, planID, version).Scan(&out.Document)
	if errors.Is(err, sql.ErrNoRows) {
		return out, errNotFound("plan %s has no document version %d", plan.Code, version)
	}
	return out, err
}

// SyncItems upserts the item tree of a plan and optionally prunes unlisted items.
func (s *Service) SyncItems(ctx context.Context, planID string, in gen.ItemsSync, session string) (gen.Plan, error) {
	session = agentSession(session) // what is not a session id names nobody
	var out gen.Plan
	err := s.write(ctx, func(t *txn) error {
		plan, proj, err := s.planAndProject(ctx, t, planID)
		if err != nil {
			return err
		}
		if err := validateItems(in.Items, 1, ""); err != nil {
			return err
		}
		rows, err := s.itemsForPlan(ctx, t, plan.ID)
		if err != nil {
			return err
		}
		existing := map[string]*itemRow{}
		for i := range rows {
			existing[strings.ToLower(rows[i].Path)] = &rows[i]
		}
		before := len(existing)
		seen := map[string]bool{}
		if err := s.upsertItems(ctx, t, proj, plan, existing, "", "", 1, in.Items, seen, session); err != nil {
			return err
		}
		removed := 0
		if in.Prune != nil && *in.Prune {
			for key, it := range existing {
				if !seen[key] {
					if _, err := t.ExecContext(ctx, `DELETE FROM items WHERE id = ?`, it.ID); err != nil {
						return err
					}
					removed++
				}
			}
		}
		if _, err := t.ExecContext(ctx, `UPDATE plans SET updated_at = ? WHERE id = ?`, ts(s.now()), plan.ID); err != nil {
			return err
		}
		if err := t.emit(ctx, evt{Type: "items.synced", Project: proj, PlanID: plan.ID, Session: session, Actor: actorOf(session),
			Summary: fmt.Sprintf("Plan %s revised: %d items added, %d removed", plan.label(), len(existing)-before, removed)}); err != nil {
			return err
		}
		if err := s.autoPlanStatus(ctx, t, proj, plan, ""); err != nil {
			return err
		}
		if err := s.touchSession(ctx, t, session, proj); err != nil {
			return err
		}
		out, err = s.buildPlan(ctx, t, plan, proj)
		return err
	})
	return out, err
}

// setItemStatus applies a status change with timing, parent rollup and plan rollup.
// session says who made the change: an agent session (already checked by agentSession),
// "" for a rollup by the server, or ownerHuman for a change the human's own action made,
// such as an answer releasing the item it blocked. No caller can pass ownerHuman: it is
// never a session id.
func (s *Service) setItemStatus(ctx context.Context, t *txn, proj *projectRow, plan *planRow, it *itemRow,
	status string, note *string, session string) error {
	if !itemStatuses[status] {
		return errBad("unknown item status %q (use todo, in_progress, waiting_decision, blocked, review, done or skipped)", status)
	}
	now := s.now()
	old := it.Status
	changed := old != status
	if changed {
		elapsed := int64(now.Sub(it.StatusSince).Seconds())
		if elapsed < 0 {
			elapsed = 0
		}
		switch old {
		case stInProgress:
			it.ActiveSeconds += elapsed
		case stWaiting, stBlocked:
			it.WaitingSeconds += elapsed
		}
		if status == stWaiting {
			it.PrevStatus = old
		}
		it.Status, it.StatusSince = status, now
		if status == stInProgress && !it.StartedAt.Valid {
			it.StartedAt = sql.NullString{String: ts(now), Valid: true}
		}
		if status == stDone {
			it.FinishedAt = sql.NullString{String: ts(now), Valid: true}
		} else {
			it.FinishedAt = sql.NullString{}
		}
	}
	hasNote := note != nil && strings.TrimSpace(*note) != ""
	if hasNote {
		it.Note = sql.NullString{String: strings.TrimSpace(*note), Valid: true}
	}
	if !changed && !hasNote {
		return nil
	}
	it.UpdatedAt = now
	if _, err := t.ExecContext(ctx, `UPDATE items SET status = ?, prev_status = ?, note = ?, started_at = ?, finished_at = ?,
		status_since = ?, active_seconds = ?, waiting_seconds = ?, updated_at = ? WHERE id = ?`,
		it.Status, emptyNull(it.PrevStatus), it.Note, it.StartedAt, it.FinishedAt, ts(it.StatusSince),
		it.ActiveSeconds, it.WaitingSeconds, ts(now), it.ID); err != nil {
		return err
	}
	e := evt{Type: "item.updated", Project: proj, PlanID: plan.ID, ItemID: it.ID, Session: sessionField(session), Actor: actorOf(session),
		Summary: it.label() + ": " + it.Note.String,
		Data:    map[string]any{"path": it.Path, "status": it.Status}}
	if hasNote {
		e.Data["note"] = true
	}
	if changed {
		e.Type = "item.status"
		e.Summary = fmt.Sprintf("%s is now %s", it.label(), statusWords[status])
		if hasNote {
			e.Summary += " — " + it.Note.String
		}
		e.Data["from"] = old
	}
	switch session {
	case "":
		e.Actor = ownerSystem
	case ownerHuman:
		e.Actor = ownerHuman
	}
	if err := t.emit(ctx, e); err != nil {
		return err
	}
	if !changed {
		return nil
	}
	if session != "" && session != ownerHuman {
		if err := s.ackAnswersForItem(ctx, t, proj, it, session); err != nil {
			return err
		}
	}
	// What follows from it by itself is AIPM's doing; from what the human did, it is the human's,
	// and no news to them.
	by := ""
	if session == ownerHuman {
		by = ownerHuman
	}
	if it.ParentID != "" {
		if err := s.rollUpParent(ctx, t, proj, plan, it, by); err != nil {
			return err
		}
	}
	return s.autoPlanStatus(ctx, t, proj, plan, by)
}

// rollUpParent keeps a module in step with its phases.
func (s *Service) rollUpParent(ctx context.Context, t *txn, proj *projectRow, plan *planRow, child *itemRow, by string) error {
	parent, err := s.itemByID(ctx, t, child.ParentID)
	if err != nil {
		return err
	}
	rows, err := t.QueryContext(ctx, `SELECT status FROM items WHERE parent_id = ?`, parent.ID)
	if err != nil {
		return err
	}
	allClosed, anyDone := true, false
	for rows.Next() {
		var st string
		if err := rows.Scan(&st); err != nil {
			rows.Close()
			return err
		}
		if st == stDone {
			anyDone = true
		} else if st != stSkipped {
			allClosed = false
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	// A phase that has moved at all (worked on, parked, finished) means its module is under
	// way; leaving a phase out does not.
	moved := child.Status != stTodo && child.Status != stSkipped
	switch {
	case allClosed && anyDone && (parent.Status == stTodo || parent.Status == stInProgress):
		return s.setItemStatus(ctx, t, proj, plan, parent, stDone, nil, by)
	case child.Status == stInProgress && parent.Status == stDone:
		return s.setItemStatus(ctx, t, proj, plan, parent, stInProgress, nil, by)
	case moved && parent.Status == stTodo:
		return s.setItemStatus(ctx, t, proj, plan, parent, stInProgress, nil, by)
	}
	return nil
}

// autoPlanStatus moves a plan between planned, active and done as its modules progress.
func (s *Service) autoPlanStatus(ctx context.Context, t *txn, proj *projectRow, plan *planRow, by string) error {
	rows, err := t.QueryContext(ctx, `SELECT status FROM items WHERE plan_id = ? AND depth = 1`, plan.ID)
	if err != nil {
		return err
	}
	total, started, closed, done := 0, 0, 0, 0
	for rows.Next() {
		var st string
		if err := rows.Scan(&st); err != nil {
			rows.Close()
			return err
		}
		total++
		if st != stTodo {
			started++
		}
		if st == stDone || st == stSkipped {
			closed++
		}
		if st == stDone {
			done++
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	allClosed := total > 0 && closed == total && done > 0
	next := plan.Status
	switch {
	case allClosed && (plan.Status == planPlanned || plan.Status == planActive || plan.Status == planPlanning):
		next = planDone
	case !allClosed && plan.Status == planDone && total > 0:
		next = planActive
	case started > 0 && !allClosed && (plan.Status == planPlanning || plan.Status == planPlanned):
		next = planActive
	}
	if next == plan.Status {
		return nil
	}
	plan.UpdatedAt = s.now()
	plan.moveStatus(next, plan.UpdatedAt)
	if err := savePlanState(ctx, t, plan); err != nil {
		return err
	}
	return t.emit(ctx, evt{Type: "plan.updated", Project: proj, PlanID: plan.ID, Actor: by,
		Summary: fmt.Sprintf("Plan %s is now %s", plan.label(), next), Data: map[string]any{"status": next}})
}

// ReportProgress sets the status and note of one item addressed by path or ref.
func (s *Service) ReportProgress(ctx context.Context, projectRef string, in gen.ProgressReport, session string) (gen.Item, error) {
	session = agentSession(session) // what is not a session id names nobody
	var out gen.Item
	err := s.write(ctx, func(t *txn) error {
		proj, err := s.projectByRef(ctx, t, projectRef)
		if err != nil {
			return err
		}
		plan, err := s.planByRef(ctx, t, proj.ID, deref(in.Plan, ""))
		if err != nil {
			return err
		}
		it, err := s.findItem(ctx, t, plan, in.Item)
		if err != nil {
			return err
		}
		status := it.Status
		if in.Status != nil {
			status = string(*in.Status)
		}
		if err := s.setItemStatus(ctx, t, proj, plan, it, status, in.Note, actorSession(session)); err != nil {
			return err
		}
		if err := s.touchSession(ctx, t, session, proj); err != nil {
			return err
		}
		out, err = s.reloadItem(ctx, t, it.ID)
		return err
	})
	return out, err
}

// PatchItem edits one item by id.
func (s *Service) PatchItem(ctx context.Context, itemID string, in gen.ItemPatch, session string) (gen.Item, error) {
	session = agentSession(session) // what is not a session id names nobody
	var out gen.Item
	err := s.write(ctx, func(t *txn) error {
		it, err := s.itemByID(ctx, t, itemID)
		if err != nil {
			return err
		}
		plan, proj, err := s.planAndProject(ctx, t, it.PlanID)
		if err != nil {
			return err
		}
		if in.Title != nil || in.Summary != nil {
			title, summary := deref(in.Title, it.Title), deref(in.Summary, it.Summary)
			if err := validateItems([]gen.ItemInput{{Ref: it.Ref, Title: title}}, 1, ""); err != nil {
				return err
			}
			if _, err := t.ExecContext(ctx, `UPDATE items SET title = ?, summary = ?, updated_at = ? WHERE id = ?`,
				strings.TrimSpace(title), strings.TrimSpace(summary), ts(s.now()), it.ID); err != nil {
				return err
			}
			it.Title, it.Summary = strings.TrimSpace(title), strings.TrimSpace(summary)
			if err := t.emit(ctx, evt{Type: "item.updated", Project: proj, PlanID: plan.ID, ItemID: it.ID, Session: session,
				Actor: actorOf(session), Summary: it.label() + " renamed", Data: map[string]any{"path": it.Path}}); err != nil {
				return err
			}
		}
		status := it.Status
		if in.Status != nil {
			status = string(*in.Status)
		}
		if err := s.setItemStatus(ctx, t, proj, plan, it, status, in.Note, actorSession(session)); err != nil {
			return err
		}
		if err := s.touchSession(ctx, t, session, proj); err != nil {
			return err
		}
		out, err = s.reloadItem(ctx, t, it.ID)
		return err
	})
	return out, err
}

// sessionField returns the value only when it is a real session id (`agent:native`).
func sessionField(actor string) string { return agentSession(actor) }

// actorSession gives agent writes without a session header a non-empty actor, so they are
// not mistaken for system rollups.
func actorSession(session string) string {
	if session == "" {
		return unnamedAgent
	}
	return session
}

func (s *Service) reloadItem(ctx context.Context, db q, id string) (gen.Item, error) {
	it, err := s.itemByID(ctx, db, id)
	if err != nil {
		return gen.Item{}, err
	}
	all, err := s.itemsForPlan(ctx, db, it.PlanID)
	if err != nil {
		return gen.Item{}, err
	}
	plan, err := s.planByID(ctx, db, it.PlanID)
	if err != nil {
		return gen.Item{}, err
	}
	ex, err := s.extrasFor(ctx, db, it.PlanID, plan.ProjectID, all)
	if err != nil {
		return gen.Item{}, err
	}
	node := buildItem(it, ex)
	node.Children = buildItemTree(all, ex, it.ID)
	return node, nil
}
