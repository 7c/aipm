package vault

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/vault/driver"
)

// A standing approval is the owner's yes to requests that are still to come: of one project of one
// AIPM server, for one package as it is now, and until a day. It is confirmed with the passkey like
// an approval. A request that it does not cover in every point waits for the owner as before.

const (
	byStanding  = "standing approval" // who granted, in the log and on the page
	mostPerDay  = 100
	mostStands  = 366 // days
	closesAfter = driverTime + 10*time.Second
)

type standing struct {
	ID           string        `json:"id"`
	Nr           int64         `json:"nr"`
	Client       string        `json:"client"`
	ClientName   string        `json:"client_name"`
	Project      string        `json:"project"`
	ProjectName  string        `json:"project_name"`
	From         string        `json:"from,omitempty"` // empty when every machine may ask
	Package      string        `json:"package"`
	PackageTitle string        `json:"package_title"`
	Service      string        `json:"service"`
	Rights       driver.Values `json:"rights"`
	MaxHours     int           `json:"max_hours"`
	PerDay       int           `json:"per_day"`
	Created      time.Time     `json:"created"`
	Ends         time.Time     `json:"ends"`
}

// covers says whether a request is one of those that the owner said yes to.
func (s standing) covers(r request) bool {
	return s.Client == r.Client && s.Project == r.Project && (s.From == "" || s.From == r.From) &&
		s.Package == r.Package && s.Service == r.Service && maps.Equal(s.Rights, r.Rights) && r.Hours <= s.MaxHours
}

// stands lists them, the oldest first.
func (s *state) stands(wanted func(one standing) bool) []standing {
	return sorted(s.Standing, func(one standing) int64 { return one.Nr }, wanted)
}

// ListStanding lists those that hold.
func (v *Vault) ListStanding(_ context.Context, c Caller) ([]vaultgen.Standing, error) {
	if err := ownerOrCoadmin(c); err != nil {
		return nil, err
	}
	now, err := v.knows()
	if err != nil {
		return nil, err
	}
	out := []vaultgen.Standing{}
	for _, s := range now.stands(nil) {
		at := now.Services[s.Service] // it ends with its service
		one := vaultgen.Standing{Id: s.ID, Project: vaultgen.Project{Handle: s.Project, Name: s.ProjectName}, ClientName: s.ClientName, AskedFrom: someText(s.From),
			PackageTitle: s.PackageTitle, ServiceName: at.Name, Gives: v.gives(at.Kind, s.Rights), MaxHours: s.MaxHours, PerDay: s.PerDay,
			GrantedToday: now.grantedToday(s.ID, v.now()), CreatedAt: s.Created, EndsAt: s.Ends}
		d, err := v.driver(at.Kind)
		if err == nil {
			err = underCeiling(at, d, s.Rights, 1)
		}
		if fromFuture(s.Created, v.now()) {
			err = errClock
		}
		if err != nil { // it grants nothing now, not even for an hour
			one.Problem = someText(problemText(err))
		}
		out = append(out, one)
	}
	return out, nil
}

// times says how often a day.
func times(n int) string {
	if n == 1 {
		return "once a day at most"
	}
	return fmt.Sprintf("%d times a day at most", n)
}

// AddStanding approves from now on what a project asks for.
func (v *Vault) AddStanding(ctx context.Context, c Caller, in vaultgen.StandingAdd) (vaultgen.Done, error) {
	none := vaultgen.Done{}
	if err := onlyOwner(c); err != nil {
		return none, err
	}
	if !projectRe.MatchString(in.Project.Handle) {
		return none, invalid("say which project: a standing approval is for one")
	}
	name, err := title("the name of the project", in.Project.Name, 80)
	if err != nil {
		return none, err
	}
	from := ""
	if in.AskedFrom != nil {
		if from, err = title("the name of the machine", *in.AskedFrom, 100); err != nil {
			return none, err
		}
	}
	now, err := v.knows()
	if err != nil {
		return none, err
	}
	client, err := now.keyOf(vaultgen.RoleClient, in.ClientId)
	if err != nil {
		return none, invalid("there is no AIPM server %q", in.ClientId)
	}
	p, err := now.pack(in.PackageId)
	if err != nil {
		return none, err
	}
	s, err := now.service(p.Service)
	if err != nil {
		return none, err
	}
	d, err := v.driver(s.Kind)
	if err != nil {
		return none, err
	}
	switch {
	case s.Kind == driver.ByHand:
		return none, invalid("an account on “%s” is made by hand, so it needs you each time", s.Name)
	case in.MaxHours < 1:
		return none, invalid("say for how long an access may be granted")
	case in.MaxHours > p.MaxHours:
		return none, invalid("“%s” can be had for %s at most", p.Title, span(p.MaxHours))
	case in.PerDay < 1 || in.PerDay > mostPerDay:
		return none, invalid("say how many may be granted a day: 1 to %d", mostPerDay)
	case in.Days < 1 || in.Days > mostStands:
		return none, invalid("say for how many days this holds: 1 to %d", mostStands)
	}
	if err := underCeiling(s, d, p.Rights, in.MaxHours); err != nil {
		return none, err
	}
	asked := "any machine that “" + client.Name + "” has let in"
	if from != "" {
		asked = "only " + from + ", by what “" + client.Name + "” says"
	}
	// What it takes the place of, so that nobody has two for the same thing.
	same := func(old standing) bool {
		return old.Client == client.ID && old.Project == in.Project.Handle && old.From == from && old.Package == p.ID
	}
	instead := []vaultgen.Detail{}
	for _, old := range now.stands(same) {
		instead = append(instead, vaultgen.Detail{Label: "Instead of", Text: fmt.Sprintf("the one that is there: for %s at most, %s, until %s", span(old.MaxHours), times(old.PerDay), old.Ends.UTC().Format("2006-01-02"))})
	}
	return v.perform(ctx, c, &operation{
		name:    "AddStanding",
		summary: fmt.Sprintf("Give a project this access from now on without asking you: for %s at most, %s, and for the next %s.", span(in.MaxHours), times(in.PerDay), counted(in.Days, "day", "days")),
		details: append([]vaultgen.Detail{
			{Label: "It gets", Text: strings.Join(d.Gives(p.Rights), "; ")},
			{Label: "On", Text: s.Name + ", " + s.Address},
			{Label: "Project", Text: name + " (" + in.Project.Handle + ") of " + client.Name},
			{Label: "Package", Text: p.Title},
			{Label: "Asked from", Text: asked},
			{Label: "Keep in mind", Text: "Which project asks, and from where, only “" + client.Name + "” says. Whoever controls that server can get this access without you."},
		}, instead...),
		run: func(ctx context.Context, by Caller) (vaultgen.Done, error) {
			one := standing{ID: newID("std"), Client: client.ID, ClientName: client.Name, Project: in.Project.Handle, ProjectName: name, From: from, Package: p.ID, PackageTitle: p.Title, Service: s.ID,
				Rights: p.Rights, MaxHours: in.MaxHours, PerDay: in.PerDay}
			err := v.change(func(t *change) error {
				if _, err := t.keyOf(vaultgen.RoleClient, client.ID); err != nil {
					return conflict("the AIPM server “%s” was removed meanwhile", client.Name)
				}
				if is, err := t.pack(p.ID); err != nil {
					return err
				} else if !is.Changed.Equal(p.Changed) {
					return conflict("the package “%s” was changed meanwhile: look at it again", p.Title)
				}
				at, err := t.service(s.ID)
				if err != nil {
					return err
				}
				if at.Name != s.Name || at.Address != s.Address {
					return conflict("the service “%s” was changed meanwhile: look at it again", s.Name)
				}
				if err := underCeiling(at, d, p.Rights, in.MaxHours); err != nil {
					return err
				}
				t.endStanding(by, "was replaced by a new one", same)
				one.Nr, one.Created, one.Ends = t.nr(), t.at, t.at.AddDate(0, 0, in.Days)
				t.Standing[one.ID] = one
				t.note(by, "standing.add", one.Project, "From now on “%s” gets “%s” on “%s” without asking: for %s at most, %s, for the next %s",
					name, p.Title, s.Name, span(one.MaxHours), times(one.PerDay), counted(in.Days, "day", "days"))
				return nil
			})
			if err != nil {
				return none, err
			}
			v.grantStanding(ctx)
			return vaultgen.Done{Id: one.ID}, nil
		},
	})
}

// endStanding ends those that a condition takes: what the owner has agreed to is not there any more.
func (t *change) endStanding(by Caller, why string, wanted func(s standing) bool) int {
	those := t.stands(wanted)
	for _, s := range those {
		delete(t.Standing, s.ID)
		delete(t.Grants, s.ID)
		t.note(by, "standing.end", s.Project, "The standing approval of “%s” for “%s” on “%s” %s", s.ProjectName, s.PackageTitle, t.nameOf(s.Service, "a service that was removed"), why)
	}
	return len(those)
}

// RemoveStanding has the owner asked again each time. It takes power away, so nothing has to be
// confirmed.
func (v *Vault) RemoveStanding(ctx context.Context, c Caller, id string, endAccesses bool) (vaultgen.Done, error) {
	if err := onlyOwner(c); err != nil {
		return vaultgen.Done{}, err
	}
	err := v.hold(func(t *change) error {
		if t.endStanding(c, "was taken back", func(s standing) bool { return s.ID == id }) == 0 {
			return notFound("there is no such standing approval")
		}
		if endAccesses {
			t.endThose(c, func(a access) bool { return a.GrantedByKey == id })
		}
		return nil
	})
	if err == nil && endAccesses {
		v.clean(ctx, true)
	}
	return vaultgen.Done{Id: id}, err
}

/* ---- granting with them ---- */

var errClock = denied("%s, so nobody can tell until when this holds: put the clock right, or make a new one", wrongClock)

// mayStand says why a standing approval does not grant this now, if it does not.
func (s *state) mayStand(id string, r request, now time.Time) error {
	one, ok := s.Standing[id]
	if !ok || !one.covers(r) || !now.Before(one.Ends) {
		return denied("no standing approval covers this")
	}
	if fromFuture(one.Created, now) {
		return errClock
	}
	if s.grantedToday(id, now) >= one.PerDay {
		return denied("this standing approval grants %d a day, and has done so", one.PerDay)
	}
	return nil
}

// beyond says in what a request goes beyond the standing approval that its project has for this package.
func (s *state) beyond(r request, now time.Time) string {
	for _, one := range s.stands(func(one standing) bool {
		return one.Client == r.Client && one.Project == r.Project && one.Package == r.Package
	}) {
		switch {
		case fromFuture(one.Created, now):
			return wrongClock
		case one.From != "" && one.From != r.From:
			return "it holds only when it is asked from " + one.From
		case r.Hours > one.MaxHours:
			return "it is for " + span(one.MaxHours) + " at most"
		case s.grantedToday(one.ID, now) >= one.PerDay:
			return fmt.Sprintf("it grants %d a day, and has done so", one.PerDay)
		}
	}
	return ""
}

// grantStanding ends the standing approvals whose time is up, and grants what waits and was approved
// beforehand. What does not work waits for the owner. The accounts are made afterwards, each by
// itself, so nobody waits here for a service.
func (v *Vault) grantStanding(ctx context.Context) {
	now, err := v.knows()
	if err != nil || len(now.Standing) == 0 || !v.isOpen() {
		return
	}
	_ = v.hold(func(t *change) error {
		if t.endStanding(Caller{}, "has run out", func(s standing) bool { return !t.at.Before(s.Ends) }) == 0 {
			return errNothing
		}
		return nil
	})
	for _, r := range now.waiting(func(request) bool { return true }) {
		for _, s := range now.stands(func(s standing) bool { return s.covers(r) }) {
			if v.grantWith(ctx, s, r) == nil {
				break
			}
		}
	}
}

func (v *Vault) grantWith(ctx context.Context, s standing, r request) error {
	now, err := v.knows()
	if err != nil {
		return err
	}
	if err := now.mayStand(s.ID, r, v.now()); err != nil {
		return err
	}
	at, _, err := v.grantable(now, now.Requests[r.ID], r.Hours)
	if err != nil {
		return err
	}
	a, err := v.begin(Caller{standing: s.ID}, r.ID, r.Hours, at)
	if err != nil {
		return err
	}
	v.beside.Add(1)
	go func() {
		defer v.beside.Done()
		_ = v.make(ctx, a) // the access says why, if it could not be made
	}()
	return nil
}

// settled waits a moment for the accounts that are being made.
func (v *Vault) settled() {
	done := make(chan struct{})
	go func() { v.beside.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(closesAfter):
	}
}
