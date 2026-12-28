package vault

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/vault/driver"
	"golang.org/x/crypto/nacl/box"
)

var projectRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`)

// How many requests of one project, and of all projects of one AIPM server, may wait at a time. An
// agent can name other projects than its own, so the first number alone holds nobody.
const (
	mostWaiting     = 20
	mostWaitingEach = 100
)

func (v *Vault) gives(kind string, rights driver.Values) []string {
	if d := v.drivers[kind]; d != nil {
		return d.Gives(rights)
	}
	return []string{}
}

func (v *Vault) buildRequest(s *state, c Caller, r request) vaultgen.Request {
	out := vaultgen.Request{Id: r.ID, Project: vaultgen.Project{Handle: r.Project, Name: r.ProjectName}, ClientId: r.Client, ClientName: r.ClientName,
		PackageId: r.Package, PackageTitle: r.PackageTitle, ServiceName: s.nameOf(r.Service, r.ServiceName), Gives: v.gives(r.Kind, r.Rights), Hours: r.Hours, Reason: r.Reason,
		Status: r.Status, AskedAt: r.Asked, AnsweredAt: someTime(r.Answered), AnsweredBy: someText(r.AnsweredBy),
		AskedFrom: someText(r.From), Recipient: r.Recipient, Note: someText(r.Note), AccessId: someText(r.Access), GivesSaidBy: saidBy(r.Kind, r.OfferedBy)}
	if c.Role == vaultgen.RoleCoadmin && r.Status == vaultgen.RequestWaiting {
		if err := s.mayGrant(c, r, 1, v.now()); err != nil { // not even for an hour
			out.Barred = someText(err.Error())
		}
	}
	if c.owner() && r.Status == vaultgen.RequestWaiting {
		out.BeyondStanding = someText(s.beyond(r, v.now()))
	}
	return out
}

// saidBy names the co-admin who wrote the words about what is given, when the vault only repeats
// them: for a service by hand there is nothing it could check them against.
func saidBy(kind, offeredBy string) *string {
	if kind != driver.ByHand || offeredBy == (Caller{Role: vaultgen.RoleOwner}).said() {
		return nil
	}
	return &offeredBy
}

// request finds one that the caller may see: an AIPM server sees only its own.
func (s *state) request(c Caller, id string) (request, error) {
	if c.Role != vaultgen.RoleClient {
		if err := ownerOrCoadmin(c); err != nil {
			return request{}, err
		}
	}
	if r, ok := s.Requests[id]; ok && (c.Role != vaultgen.RoleClient || r.Client == c.ID) {
		return r, nil
	}
	return request{}, notFound("there is no such request")
}

// requests lists those that a condition takes, the oldest first, and waiting those of them that wait.
func (s *state) requests(wanted func(r request) bool) []request {
	return sorted(s.Requests, func(r request) int64 { return r.Nr }, wanted)
}

func (s *state) waiting(wanted func(r request) bool) []request {
	return s.requests(func(r request) bool { return r.Status == vaultgen.RequestWaiting && wanted(r) })
}

// GetRequest reads one request.
func (v *Vault) GetRequest(_ context.Context, c Caller, id string) (vaultgen.Request, error) {
	now, err := v.knows()
	if err != nil {
		return vaultgen.Request{}, err
	}
	r, err := now.request(c, id)
	if err != nil {
		return vaultgen.Request{}, err
	}
	return v.buildRequest(now, c, r), nil
}

// mostListed is how many the newest are.
const mostListed = 500

// ListRequests lists those that wait first, and the newest first among them.
func (v *Vault) ListRequests(_ context.Context, c Caller, status vaultgen.RequestStatus, project string) ([]vaultgen.Request, error) {
	if c.Role != vaultgen.RoleClient {
		if err := ownerOrCoadmin(c); err != nil {
			return nil, err
		}
	}
	now, err := v.knows()
	if err != nil {
		return nil, err
	}
	found := now.requests(func(r request) bool {
		return (status == "" || r.Status == status) && (project == "" || r.Project == project) && (c.Role != vaultgen.RoleClient || r.Client == c.ID)
	})
	slices.Reverse(found)
	waits := func(r request) bool { return r.Status == vaultgen.RequestWaiting }
	over := slices.DeleteFunc(slices.Clone(found), waits)
	found = append(slices.DeleteFunc(found, func(r request) bool { return !waits(r) }), over...)
	out := []vaultgen.Request{}
	for _, r := range found[:min(len(found), mostListed)] {
		out = append(out, v.buildRequest(now, c, r))
	}
	return out, nil
}

// recipientKey reads the public key that a login is sealed for.
func recipientKey(text string) (*[32]byte, error) {
	raw, err := base64.RawURLEncoding.DecodeString(text)
	if err != nil || len(raw) != 32 || [32]byte(raw) == [32]byte{} {
		return nil, invalid("the recipient has to be a public key: 32 bytes in base64url")
	}
	return (*[32]byte)(raw), nil
}

// sealFor seals a login for the program that asked. The vault cannot open it again.
func sealFor(recipient string, login driver.Values) (string, error) {
	key, err := recipientKey(recipient)
	if err != nil {
		return "", err
	}
	raw, _ := json.Marshal(login)
	defer clear(raw)
	sealed, err := box.SealAnonymous(nil, raw, key, rand.Reader)
	return base64.RawURLEncoding.EncodeToString(sealed), err
}

// Ask is a project's wish for a package, passed on by its AIPM server.
func (v *Vault) Ask(ctx context.Context, c Caller, in vaultgen.Ask) (vaultgen.Request, error) {
	none := vaultgen.Request{}
	if c.Role != vaultgen.RoleClient {
		return none, denied("projects ask through their AIPM server")
	}
	if !projectRe.MatchString(in.Project.Handle) {
		return none, invalid("say which project asks")
	}
	name, err := title("the name of the project", in.Project.Name, 80)
	if err != nil {
		return none, err
	}
	reason, err := title("the reason", in.Reason, 500)
	if err != nil {
		return none, err
	}
	if _, err := recipientKey(in.Recipient); err != nil {
		return none, err
	}
	from := ""
	if in.AskedFrom != nil {
		if from, err = title("the name of the machine", *in.AskedFrom, 100); err != nil {
			return none, err
		}
	}
	id := newID("req")
	if err := v.accept(func(t *change) error {
		if _, err := t.again(c); err != nil {
			return err
		}
		p, err := t.pack(in.PackageId)
		if err != nil {
			return err
		}
		s, err := t.service(p.Service)
		if err != nil {
			return err
		}
		d, err := v.driver(s.Kind)
		if err != nil {
			return err
		}
		if in.Hours < 1 || in.Hours > p.MaxHours {
			return invalid("“%s” can be had for %s at most", p.Title, span(p.MaxHours))
		}
		if err := underCeiling(s, d, p.Rights, in.Hours); err != nil {
			return err
		}
		all := t.waiting(func(r request) bool { return r.Client == c.ID })
		if len(all) >= mostWaitingEach {
			return conflict("%d requests of this AIPM server wait already: some have to be answered first", len(all))
		}
		its := slices.DeleteFunc(all, func(r request) bool { return r.Project != in.Project.Handle })
		if len(its) >= mostWaiting {
			return conflict("%d requests of this project wait already: take some back first", len(its))
		}
		t.Requests[id] = request{ID: id, Nr: t.nr(), Client: c.ID, ClientName: c.Name, Project: in.Project.Handle, ProjectName: name, Package: p.ID, PackageTitle: p.Title, Service: s.ID, ServiceName: s.Name,
			Kind: s.Kind, Rights: p.Rights, Hours: in.Hours, Reason: reason, Recipient: in.Recipient, From: from, OfferedBy: p.By, Status: vaultgen.RequestWaiting, Asked: t.at}
		t.note(c, "request.ask", in.Project.Handle, "“%s” asks for “%s” on “%s” for %s", name, p.Title, s.Name, span(in.Hours))
		return nil
	}); err != nil {
		return none, err
	}
	v.grantStanding(ctx)
	return v.GetRequest(ctx, c, id)
}

// answer ends the waiting of a request.
func (t *change) answer(r request, status vaultgen.RequestStatus, by, note string) {
	r.Status, r.Answered, r.AnsweredBy, r.Note = status, t.at, by, note
	t.Requests[r.ID] = r
}

func stillWaits(r request) error {
	if r.Status != vaultgen.RequestWaiting {
		return conflict("this request is %s already", r.Status)
	}
	return nil
}

// Decline says no to a request. The AIPM server that passed it on takes it back the same way.
func (v *Vault) Decline(_ context.Context, c Caller, id string, note *string) (vaultgen.Done, error) {
	why := ""
	if note != nil && strings.TrimSpace(*note) != "" {
		var err error
		if why, err = title("the note", *note, 500); err != nil {
			return vaultgen.Done{}, err
		}
	}
	return vaultgen.Done{Id: id}, v.hold(func(t *change) error {
		r, err := t.request(c, id)
		if err != nil {
			return err
		}
		is, err := t.again(c)
		if err != nil {
			return err
		}
		if is.Role == vaultgen.RoleCoadmin {
			if err := itsBusiness(is, r); err != nil {
				return err
			}
		}
		if err := stillWaits(r); err != nil {
			return err
		}
		t.answer(r, vaultgen.RequestDeclined, c.said(), why)
		what := "The request of “%s” for “%s” was declined"
		if c.Role == vaultgen.RoleClient {
			what = "“%s” took back its request for “%s”"
		}
		t.note(c, "request.decline", r.Project, what, r.ProjectName, r.PackageTitle)
		return nil
	})
}

// declineThose declines all waiting requests that a condition takes.
func (t *change) declineThose(by Caller, why string, wanted func(r request) bool) {
	for _, r := range t.waiting(wanted) {
		t.answer(r, vaultgen.RequestDeclined, by.said(), why)
	}
}

// grantable says why nobody can grant a request now, if nobody can. What it asks for is offered as
// long as it waits: whatever changes that declines it.
func (v *Vault) grantable(s *state, r request, hours int) (service, driver.Driver, error) {
	if err := stillWaits(r); err != nil {
		return service{}, nil, err
	}
	at, err := s.service(r.Service)
	if err != nil {
		return at, nil, err
	}
	if p, err := s.pack(r.Package); err != nil || p.Service != r.Service || !maps.Equal(p.Rights, r.Rights) {
		return at, nil, conflict("“%s” is not offered any more as it was when this was asked for: ask for it again", r.PackageTitle)
	}
	if _, err := s.keyOf(vaultgen.RoleClient, r.Client); err != nil {
		return at, nil, conflict("the AIPM server “%s” was removed: nobody could collect this login", r.ClientName)
	}
	d, err := v.driver(at.Kind)
	if err != nil {
		return at, nil, err
	}
	return at, d, underCeiling(at, d, r.Rights, hours)
}

// Approve gives a project what it asked for, for as long as it asked or shorter.
func (v *Vault) Approve(ctx context.Context, c Caller, id string, in vaultgen.Approve) (vaultgen.Done, error) {
	none := vaultgen.Done{}
	if err := ownerOrCoadmin(c); err != nil {
		return none, denied("only the owner of the vault approves, or a co-admin with that right")
	}
	now, err := v.knows()
	if err != nil {
		return none, err
	}
	r, err := now.request(c, id)
	if err != nil {
		return none, err
	}
	if err := stillWaits(r); err != nil {
		return none, err
	}
	hours := deref(in.Hours, r.Hours)
	if hours < 1 || hours > r.Hours {
		return none, invalid("it asked for %s: you can give that or a shorter time", span(r.Hours))
	}
	s, d, err := v.grantable(now, r, hours)
	if err != nil {
		return none, err
	}
	// The sentence is the vault's own. What others have named, or said, stands below it.
	yes := true
	gets := vaultgen.Detail{Label: "It gets", Text: strings.Join(d.Gives(r.Rights), "; ")}
	if who := saidBy(r.Kind, r.OfferedBy); who != nil {
		gets.Label, gets.SaidByAgent = "What you are to make by hand, in the words of "+*who, &yes
	}
	details := []vaultgen.Detail{
		gets,
		{Label: "On", Text: s.Name + ", " + s.Address},
		{Label: "Project", Text: r.ProjectName + " (" + r.Project + ") of " + r.ClientName},
		{Label: "Package", Text: r.PackageTitle},
	}
	if r.From != "" {
		details = append(details, vaultgen.Detail{Label: "Asked from", Text: r.From + ", says " + r.ClientName})
	}
	return v.perform(ctx, c, &operation{
		name: "Approve", summary: fmt.Sprintf("Give a project this access for %s.", span(hours)),
		details: append(details, vaultgen.Detail{Label: "Its agent says", Text: r.Reason, SaidByAgent: &yes}),
		within:  func(by Caller) error { return now.mayGrant(by, r, hours, v.now()) }, // the early no: begin looks again
		run: func(ctx context.Context, by Caller) (vaultgen.Done, error) {
			a, err := v.begin(by, r.ID, hours, s)
			if err != nil {
				return none, err
			}
			return vaultgen.Done{Id: a.ID}, v.make(ctx, a)
		},
	})
}
