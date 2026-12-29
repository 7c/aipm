package vault

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/vault/driver"
)

// An access is an account at a service, for a while. It is written down before the account is made,
// and is over only after somebody saw that the account is gone. So whatever happens in between, a
// crash or a service that is down, the vault knows of every account that may exist and keeps trying
// to remove it.

type access struct {
	ID           string               `json:"id"`
	Nr           int64                `json:"nr"`
	Request      string               `json:"request"`
	Client       string               `json:"client"`
	Project      string               `json:"project"`
	ProjectName  string               `json:"project_name"`
	PackageTitle string               `json:"package_title"`
	Service      string               `json:"service"`
	ServiceName  string               `json:"service_name"`
	Kind         string               `json:"kind"` // of the service
	Rights       driver.Values        `json:"rights"`
	OfferedBy    string               `json:"offered_by"`
	Recipient    string               `json:"recipient"`
	Account      string               `json:"account"` // its name at the service
	GrantedBy    string               `json:"granted_by"`
	GrantedByKey string               `json:"granted_by_key,omitempty"` // the co-admin or standing approval, if not the owner
	Created      time.Time            `json:"created"`
	Ends         time.Time            `json:"ends"`
	State        vaultgen.AccessState `json:"state"`
	Made         bool                 `json:"made"` // the account is there for certain; else a failure left that open
	Sealed       string               `json:"sealed,omitempty"`
	Ended        time.Time            `json:"ended,omitzero"`
	EndedBy      string               `json:"ended_by,omitempty"`
	Problem      string               `json:"problem,omitempty"`
	Tries        int                  `json:"tries,omitempty"`
	NextTry      time.Time            `json:"next_try,omitzero"`
	Gone         time.Time            `json:"gone,omitzero"`    // since when its account is gone, and only what it passed on is not cleared up
	Look         time.Time            `json:"look,omitzero"`    // until when it is looked whether an account turns up that could not be made
	Unseen       bool                 `json:"unseen,omitempty"` // an admin login that was typed in later does not see its account
	Stays        bool                 `json:"stays,omitempty"`  // something is left there, or may be, that the owner has not seen to
	Others       []string             `json:"others"`           // what others could do there before its account was made; null when that is not known
}

// open says that it has not begun to end.
func (a access) open() bool {
	return a.State == vaultgen.AccessMaking || a.State == vaultgen.AccessByHand || a.State == vaultgen.AccessActive
}

// isOver says that its account is gone, or was never there.
func (a access) isOver() bool {
	return a.State == vaultgen.AccessEnded || a.State == vaultgen.AccessFailed
}

// looked says that its account could not be made, and is looked for all the same.
func (a access) looked() bool { return !a.Look.IsZero() }

// accesses lists those that a condition takes, the oldest first.
func (s *state) accesses(wanted func(a access) bool) []access {
	return sorted(s.Accesses, func(a access) int64 { return a.Nr }, wanted)
}

// access finds one that the caller may see: an AIPM server sees only those of its own requests.
func (s *state) access(c Caller, id string) (access, error) {
	if c.Role != vaultgen.RoleClient {
		if err := ownerOrCoadmin(c); err != nil {
			return access{}, err
		}
	}
	if a, ok := s.Accesses[id]; ok && (c.Role != vaultgen.RoleClient || a.Client == c.ID) {
		return a, nil
	}
	return access{}, notFound("there is no such access")
}

func (v *Vault) buildAccess(s *state, c Caller, a access) vaultgen.Access {
	if !v.isOpen() && a.State == vaultgen.AccessEnding && a.Kind != driver.ByHand && (a.Made || a.Problem == "") {
		a.Problem = waitsForOpen
	}
	if a.looked() {
		a.Problem = strings.TrimSpace(a.Problem + " " + stillLooks)
	}
	if c.Role == vaultgen.RoleClient && a.Problem != "" {
		a.Problem = "The vault's page says why." // the words of a service may name its admin's account
	}
	return vaultgen.Access{NeedsOwner: a.State == vaultgen.AccessByHand || a.State == vaultgen.AccessEnding && a.Kind == driver.ByHand || a.Stays && c.owner(),
		Id: a.ID, RequestId: a.Request, Project: vaultgen.Project{Handle: a.Project, Name: a.ProjectName}, ServiceName: s.nameOf(a.Service, a.ServiceName),
		PackageTitle: a.PackageTitle, Gives: v.gives(a.Kind, a.Rights), GivesSaidBy: saidBy(a.Kind, a.OfferedBy), Account: a.Account, State: a.State, GrantedBy: a.GrantedBy,
		CreatedAt: a.Created, EndsAt: a.Ends, EndedAt: someTime(a.Ended), EndedBy: someText(a.EndedBy), Problem: someText(a.Problem)}
}

// showAccess is one as the caller sees it now.
func (v *Vault) showAccess(c Caller, id string) (vaultgen.Access, error) {
	now, err := v.knows()
	if err != nil {
		return vaultgen.Access{}, err
	}
	a, err := now.access(c, id)
	if err != nil {
		return vaultgen.Access{}, err
	}
	return v.buildAccess(now, c, a), nil
}

// ListAccesses lists the newest accesses first.
func (v *Vault) ListAccesses(_ context.Context, c Caller, open bool, project string) ([]vaultgen.Access, error) {
	if c.Role != vaultgen.RoleClient {
		if err := ownerOrCoadmin(c); err != nil {
			return nil, err
		}
	}
	now, err := v.knows()
	if err != nil {
		return nil, err
	}
	found := now.accesses(func(a access) bool {
		return (!open || !a.isOver() || a.Stays && c.owner()) && (project == "" || a.Project == project) && (c.Role != vaultgen.RoleClient || a.Client == c.ID)
	})
	slices.Reverse(found)
	out := []vaultgen.Access{}
	for _, a := range found[:min(len(found), mostListed)] {
		out = append(out, v.buildAccess(now, c, a))
	}
	return out, nil
}

var notInNames = regexp.MustCompile(`[^a-z0-9]+`)

// accountName is short enough for MySQL (32 characters), says whose it is, and is never used twice.
func accountName(project string) string {
	slug := strings.Trim(notInNames.ReplaceAllString(strings.ToLower(project), "_"), "_")
	if len(slug) > 14 {
		slug = strings.Trim(slug[:14], "_")
	}
	if slug == "" {
		slug = "project"
	}
	b := make([]byte, 5)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return driver.Prefix + slug + "_" + strings.ToLower(base32.StdEncoding.EncodeToString(b))
}

/* ---- granting ---- */

// mostMaking is how many accounts are made at once at one service. Each is a connection of its own, and
// whoever ends one there needs one too.
const mostMaking = 8

// begin writes an access down, before anything is made. Everything that allows it is looked at in the
// same change, so nothing can be taken back in between. shown is the service as whoever grants this
// has seen it.
func (v *Vault) begin(by Caller, id string, hours int, shown service) (access, error) {
	a := access{ID: newID("acc")}
	v.isMaking(a.ID, true)
	err := v.change(func(t *change) error {
		r, ok := t.Requests[id]
		if !ok {
			return notFound("there is no such request")
		}
		at, _, err := v.grantable(t.state, r, hours)
		if err != nil {
			return err
		}
		if n := len(t.accesses(func(a access) bool { return a.Service == at.ID && a.State == vaultgen.AccessMaking })); n >= mostMaking {
			return fail(429, "too_many", "%s are being made on “%s” at this moment: try again when they are ready", counted(n, "account", "accounts"), at.Name)
		}
		if at.Name != shown.Name || at.Address != shown.Address {
			return conflict("the service “%s” was changed meanwhile: look at the request again", shown.Name)
		}
		switch {
		case by.standing != "":
			a.GrantedByKey, err = by.standing, t.mayStand(by.standing, r, t.at)
		case by.Role == vaultgen.RoleCoadmin:
			a.GrantedByKey, err = by.ID, t.mayGrant(by, r, hours, t.at)
		default:
			err = onlyOwner(by)
		}
		if err != nil {
			return err
		}
		if one := a.GrantedByKey; one != "" {
			t.Grants[one] = granting(t.Grants[one], t.at)
		}
		a = access{ID: a.ID, Nr: t.nr(), Request: r.ID, Client: r.Client, Project: r.Project, ProjectName: r.ProjectName, PackageTitle: r.PackageTitle, Service: r.Service, ServiceName: at.Name,
			Kind: at.Kind, Rights: r.Rights, OfferedBy: r.OfferedBy, Recipient: r.Recipient, Account: accountName(r.ProjectName), GrantedBy: by.said(), GrantedByKey: a.GrantedByKey,
			Created: t.at, Ends: t.at.Add(time.Duration(hours) * time.Hour), State: vaultgen.AccessMaking}
		t.Accesses[a.ID] = a
		r.Access = a.ID
		t.answer(r, vaultgen.RequestApproved, by.said(), "")
		t.note(by, "access.grant", r.Project, "“%s” got “%s” on “%s” for %s", r.ProjectName, r.PackageTitle, at.Name, span(hours))
		return nil
	})
	if err != nil {
		v.isMaking(a.ID, false)
	} else {
		v.isUp(a, a.Created) // from now on
	}
	return a, err
}

// isMaking says that this process is making the account of an access right now, or has finished.
func (v *Vault) isMaking(id string, yes bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if yes {
		v.making[id] = true
	} else {
		delete(v.making, id)
	}
}

func (v *Vault) makes(id string) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.making[id]
}

// make makes the account of an access that was written down. It goes on when the caller hangs up:
// half an account would be worse than one that nobody waits for. Nothing removes the account until
// this is over, or it could be made after it was looked for.
func (v *Vault) make(ctx context.Context, a access) error {
	defer v.isMaking(a.ID, false)
	if a.Kind == driver.ByHand {
		return v.hold(func(t *change) error {
			is := t.Accesses[a.ID]
			if !is.open() {
				return errNothing // it was ended meanwhile
			}
			is.State = vaultgen.AccessByHand
			t.Accesses[a.ID] = is
			return nil
		})
	}
	sealed, others, failed := v.create(context.WithoutCancel(ctx), a)
	ready := false
	if err := v.hold(func(t *change) error {
		is := t.Accesses[a.ID] // nobody has forgotten it: that needs an account that is made
		if failed != nil {     // it may be there all the same: a lost answer looks like a failure
			t.end(is, is.EndedBy, problemText(failed))
			return nil
		}
		is.Made, is.Others = true, others
		if ready = is.open(); ready { // else somebody has ended it meanwhile
			is.State, is.Sealed = vaultgen.AccessActive, sealed
		}
		t.Accesses[a.ID] = is
		return nil
	}); err != nil {
		return err
	}
	if ready {
		return nil
	}
	v.isMaking(a.ID, false)
	v.clean(ctx, false)
	if failed != nil {
		return fail(502, "service", "%s did not make the account: %s", a.ServiceName, problemText(failed))
	}
	return conflict("this access was ended while its account was being made")
}

// create asks the driver for the account and seals its login for whoever asked. It says what others
// could do there before.
func (v *Vault) create(ctx context.Context, a access) (sealed string, others []string, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("making the account fell over: %v", p)
		}
	}()
	err = v.with(ctx, a.Service, func(ctx context.Context, d driver.Driver, t driver.Target) error {
		var err error
		if others, err = v.othersAt(ctx, d, t, a); err != nil {
			return fmt.Errorf("who may do what there cannot be read: %w", err)
		}
		login, err := d.Create(ctx, t, a.Account, a.Rights, a.Ends)
		if err == nil {
			sealed, err = sealFor(a.Recipient, login)
		}
		return err
	})
	return sealed, others, err
}

func problemText(err error) string { return clipped(err.Error(), driver.Shown) }

func clipped(text string, most int) string {
	text = driver.OneLine(text)
	if len(text) > most {
		text = strings.ToValidUTF8(text[:most], "") + "…"
	}
	return text
}

// CollectLogin gives the sealed login to the AIPM server that passed the request on.
func (v *Vault) CollectLogin(_ context.Context, c Caller, id string) (vaultgen.SealedLogin, error) {
	none := vaultgen.SealedLogin{}
	if c.Role != vaultgen.RoleClient {
		return none, denied("only the program that asked can open this login, and it collects it through its AIPM server")
	}
	now, err := v.knows()
	if err != nil {
		return none, err
	}
	a, err := now.access(c, id)
	switch {
	case err != nil:
		return none, err
	case a.State == vaultgen.AccessMaking || a.State == vaultgen.AccessByHand:
		return none, fail(409, "not_ready", "the account is not ready yet")
	case a.State != vaultgen.AccessActive || v.isUp(a, v.now()) != "":
		return none, fail(409, "ended", "this access has ended")
	}
	return vaultgen.SealedLogin{Sealed: a.Sealed}, nil
}

/* ---- accounts by hand ---- */

// EnterLogin takes the login of an account that the owner made by hand.
func (v *Vault) EnterLogin(_ context.Context, c Caller, id string, login vaultgen.Values) (vaultgen.Access, error) {
	none := vaultgen.Access{}
	if err := onlyOwner(c); err != nil {
		return none, err
	}
	clean := driver.Values{}
	for name, value := range login {
		if name = strings.TrimSpace(name); name != "" && value != "" && len(name) <= 60 && len(value) <= 4096 {
			clean[name] = value
		}
	}
	if len(clean) == 0 {
		return none, invalid("the login is empty")
	}
	if err := v.change(func(t *change) error {
		a, err := t.access(c, id)
		if err != nil {
			return err
		}
		if a.State != vaultgen.AccessByHand {
			return conflict("this access does not wait for a login")
		}
		if a.Sealed, err = sealFor(a.Recipient, clean); err != nil {
			return err
		}
		a.State, a.Made = vaultgen.AccessActive, true
		t.Accesses[id] = a
		t.note(c, "access.by_hand", a.Project, "The account of “%s” on “%s” was made by hand", a.ProjectName, t.nameOf(a.Service, a.ServiceName))
		return nil
	}); err != nil {
		return none, err
	}
	return v.showAccess(c, id)
}

// MarkRemoved takes the owner's word that an account made by hand is gone, or that they saw to what
// stays of one that the vault has removed.
func (v *Vault) MarkRemoved(_ context.Context, c Caller, id string) (vaultgen.Access, error) {
	if err := onlyOwner(c); err != nil {
		return vaultgen.Access{}, err
	}
	if err := v.hold(func(t *change) error {
		a, err := t.access(c, id)
		if err != nil {
			return err
		}
		if a.Stays {
			a.Stays = false
			t.Accesses[a.ID] = a
			t.note(c, "access.seen", a.Project, "What stays of the account %s of “%s” on “%s” is seen to", a.Account, a.ProjectName, t.nameOf(a.Service, a.ServiceName))
			return nil
		}
		if a.Kind != driver.ByHand || a.State != vaultgen.AccessEnding {
			return conflict("only an account that was made by hand, and whose access has ended, is removed by hand")
		}
		t.gone(a, c, "")
		return nil
	}); err != nil {
		return vaultgen.Access{}, err
	}
	return v.showAccess(c, id)
}

/* ---- ending ---- */

const (
	removeByHand = "Remove this account by hand, then say so here."
	waitsForOpen = "The vault is locked. The account is removed when it is open again."
	stoppedThen  = "The vault stopped while it made this account."
	stillLooks   = "The vault goes on looking for a day whether the account turns up after all."
	notSeen      = "The admin login that was typed in later does not see this account. If the one before led somewhere else, the account may still be there."
)

// A service can make an account long after the vault has given up waiting for it: a lock was held, a
// standby was away, or the program that spoke to it outlived the vault. So one that could not be made
// is looked for as long as this, and as often as a clean-up is repeated.
const (
	looksFor  = 24 * time.Hour
	looksLeft = time.Hour // at least, however late the service answers again
)

// end begins to end an access. An account that the owner should have made, and entered no login of,
// was never made as far as the vault knows.
func (t *change) end(a access, by, problem string) {
	a.EndedBy, a.Problem, a.Sealed = by, problem, ""
	if a.State == vaultgen.AccessByHand || a.Kind == driver.ByHand && a.State == vaultgen.AccessMaking {
		a.Problem = "Its login was never entered here. If you have made the account all the same, remove it there."
		t.over(a, vaultgen.AccessEnded)
		t.note(Caller{}, "access.end", a.Project, "The access of “%s” to “%s” ended before its login was entered here. If its account %s was made by hand all the same, it has to be removed by hand",
			a.ProjectName, t.nameOf(a.Service, a.ServiceName), a.Account)
		return
	}
	if a.Kind == driver.ByHand {
		a.Problem = removeByHand
	}
	a.State, a.Tries, a.NextTry = vaultgen.AccessEnding, 0, time.Time{}
	t.Accesses[a.ID] = a
}

// over is for when somebody saw that an account is gone, or nobody made it.
func (t *change) over(a access, state vaultgen.AccessState) {
	a.State, a.Ended, a.Sealed, a.Others, a.Gone = state, t.at, "", nil, time.Time{}
	t.Accesses[a.ID] = a
}

// endThose ends the open accesses that a condition takes, and says how many.
func (t *change) endThose(by Caller, wanted func(a access) bool) int {
	those := t.accesses(func(a access) bool { return a.open() && wanted(a) })
	for _, a := range those {
		t.end(a, by.said(), "")
	}
	return len(those)
}

// gone writes down that the account of an access is removed, and what stays all the same.
func (t *change) gone(a access, by Caller, left string) {
	service := t.nameOf(a.Service, a.ServiceName)
	if !a.Made {
		a.Look, a.Tries, a.NextTry = a.Created.Add(looksFor), 0, t.at.Add(time.Minute)
		if least := t.at.Add(looksLeft); a.Look.Before(least) {
			a.Look = least
		}
		t.over(a, vaultgen.AccessFailed)
		t.note(by, "access.failed", a.Project, "The account of “%s” on “%s” could not be made. Nothing of it is there now, and the vault goes on looking for a day", a.ProjectName, service)
		return
	}
	why := "ended by " + a.EndedBy
	if a.EndedBy == "time" || a.EndedBy == "" {
		why = "its time was up"
	}
	is := "is gone"
	if a.Problem = left; a.Unseen {
		is, a.Problem = "is not found", strings.TrimSpace(left+" "+notSeen)
	}
	a.Stays = a.Problem != ""
	t.over(a, vaultgen.AccessEnded)
	t.note(by, "access.end", a.Project, "The access of “%s” to “%s” ended: %s. Its account %s %s", a.ProjectName, service, why, a.Account, is)
	if left != "" {
		t.note(by, "access.left", a.Project, "What stays of the access of “%s” to “%s”: %s", a.ProjectName, service, left)
	}
}

// hasLooked writes down what a look for an account has found that could not be made.
func (t *change) hasLooked(a access, there bool, why error) {
	service := t.nameOf(a.Service, a.ServiceName)
	switch {
	case there && why != nil: // now it is one like any other
		a.Made, a.Look, a.Tries = true, time.Time{}, 0
		t.end(a, a.EndedBy, problemText(why))
		t.note(Caller{}, "access.late", a.Project, "The account %s of “%s” on “%s” was there after all, and cannot be removed yet: %s", a.Account, a.ProjectName, service, problemText(why))
		return
	case there:
		t.note(Caller{}, "access.late", a.Project, "The account %s of “%s” on “%s” was there after all, and is removed. Nobody had its login", a.Account, a.ProjectName, service)
	}
	if most := t.at.Add(looksFor); a.Look.After(most) {
		a.Look = most // the clock was ahead when that was written down
	}
	if why == nil && !t.at.Before(a.Look) {
		a.Look, a.Tries, a.NextTry = time.Time{}, 0, time.Time{}
	} else {
		a.NextTry = t.at.Add(min(time.Minute<<min(a.Tries, 6), time.Hour))
		a.Tries++
	}
	t.Accesses[a.ID] = a
}

// EndAccess ends one now. Whoever may see it may end it: that takes power away.
func (v *Vault) EndAccess(ctx context.Context, c Caller, id string) (vaultgen.Access, error) {
	n := 0
	if err := v.hold(func(t *change) error {
		if _, err := t.access(c, id); err != nil {
			return err
		}
		if n = t.endThose(c, func(a access) bool { return a.ID == id }); n == 0 {
			return errNothing
		}
		return nil
	}); err != nil {
		return vaultgen.Access{}, err
	}
	if n > 0 {
		v.clean(ctx, true)
	}
	return v.showAccess(c, id)
}

// EndAccesses ends many at once, and removes their accounts as far as that works now.
func (v *Vault) EndAccesses(ctx context.Context, c Caller, in vaultgen.EndMany) (vaultgen.Ended, error) {
	if err := ownerOrCoadmin(c); err != nil {
		return vaultgen.Ended{}, err
	}
	n, wanted := 0, func(access) bool { return true }
	if deref(in.All, false) {
		n++
	}
	for _, one := range []struct {
		value *string
		of    func(a access) string
	}{
		{in.Project, func(a access) string { return a.Project }},
		{in.Service, func(a access) string { return a.Service }},
		{in.Coadmin, func(a access) string { return a.GrantedByKey }},
	} {
		if value := deref(one.value, ""); value != "" {
			n, wanted = n+1, func(a access) bool { return one.of(a) == value }
		}
	}
	if n != 1 {
		return vaultgen.Ended{}, invalid("say what should end: a project, a service, what a co-admin granted, or all")
	}
	if err := v.hold(func(t *change) error {
		if n = t.endThose(c, wanted); n == 0 {
			return errNothing
		}
		return nil
	}); err != nil {
		return vaultgen.Ended{}, err
	}
	if n > 0 {
		v.clean(ctx, true)
	}
	return vaultgen.Ended{Count: n}, nil
}

/* ---- the clean-up ---- */

// Tick ends what has run out, removes the accounts of what has ended, grants what was approved
// beforehand, changes the passwords that are due, and looks after the vault's file. It runs every few
// seconds.
func (v *Vault) Tick(ctx context.Context) error {
	v.clean(ctx, false)
	v.grantStanding(ctx)
	v.renewDue(ctx)
	return v.keep()
}

// clean has the accounts of what has ended removed, at all services at the same time: one that does
// not answer delays only its own. It waits a moment for the result, and what takes longer goes on
// without it. With queue it also waits for a service at which an earlier round is still at work.
func (v *Vault) clean(ctx context.Context, queue bool) {
	ctx = context.WithoutCancel(ctx)
	v.lookOver()
	var services []string
	for _, a := range v.due() {
		if !slices.Contains(services, a.Service) {
			services = append(services, a.Service)
		}
	}
	done := make(chan struct{}, len(services))
	for _, id := range services {
		round := &v.turnAt(id).round
		if !queue && !round.TryLock() {
			done <- struct{}{}
			continue
		}
		go func() {
			if queue {
				round.Lock()
			}
			v.removeAt(ctx, id)
			round.Unlock() // first, so that whoever waits for the result can begin the next round
			done <- struct{}{}
		}()
	}
	enough := time.After(v.patience)
	for range services {
		select {
		case <-done:
		case <-enough:
			return
		}
	}
}

func (v *Vault) turnAt(service string) *turn {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.turns[service] == nil {
		v.turns[service] = &turn{}
	}
	return v.turns[service]
}

// lookOver ends what has run out, and what the vault was making when it stopped.
func (v *Vault) lookOver() {
	_ = v.hold(func(t *change) error { // before the vault was opened it knows of nothing that could end
		v.mu.Lock()
		maps.DeleteFunc(v.until, func(id string, _ time.Time) bool { a, ok := t.Accesses[id]; return ok && !a.open() })
		v.mu.Unlock()
		n := 0
		for _, a := range t.accesses(access.open) {
			switch {
			case v.isUp(a, t.at) == wrongClock:
				t.end(a, "time", "")
				t.note(Caller{}, "vault.clock", a.Project, "The access of “%s” to “%s” ends, since %s: nobody can tell how long it has run", a.ProjectName, t.nameOf(a.Service, a.ServiceName), wrongClock)
			case v.isUp(a, t.at) != "":
				t.end(a, "time", "")
			case a.State == vaultgen.AccessMaking && !v.makes(a.ID): // in another life
				t.end(a, "", stoppedThen)
			default:
				continue
			}
			n++
		}
		if n == 0 {
			return errNothing
		}
		return nil
	})
}

// isUp says why the time of an access is over, if it is. The time of day alone does not tell: a clock
// can be put back. So from when the vault sees an access first it also measures how long that runs.
func (v *Vault) isUp(a access, at time.Time) string {
	v.mu.Lock()
	defer v.mu.Unlock()
	until, seen := v.until[a.ID]
	switch {
	case !at.Before(a.Ends) || seen && !v.steady().Before(until):
		return "its time was up"
	case seen:
		return ""
	case fromFuture(a.Created, at):
		return wrongClock
	}
	v.until[a.ID] = v.steady().Add(min(a.Ends.Sub(at), a.Ends.Sub(a.Created)))
	return ""
}

const wrongClock = "the clock of the vault's machine was wrong then, or is wrong now"

// fromFuture says that something was written down later than now. Clocks are put right by a few
// minutes all the time; more than that means that one of the two times is wrong.
func fromFuture(then, now time.Time) bool { return then.After(now.Add(10 * time.Minute)) }

// notYet says that something waits until a time that was written down. Whoever wrote it never waits
// longer than longest: a time further ahead comes from a clock that was wrong, and does not count.
func notYet(at, until time.Time, longest time.Duration) bool {
	wait := until.Sub(at)
	return wait > 0 && wait <= longest
}

// due are the accounts to remove now, those first that were tried least. There are none while the
// vault is locked.
func (v *Vault) due() []access {
	at := v.now()
	now, err := v.knows()
	if err != nil || !v.isOpen() {
		return nil
	}
	out := now.accesses(func(a access) bool {
		return (a.State == vaultgen.AccessEnding && a.Kind != driver.ByHand || a.looked()) && !notYet(at, a.NextTry, time.Hour) && !v.makes(a.ID)
	})
	slices.SortStableFunc(out, func(a, b access) int { return cmp.Or(cmp.Compare(a.Tries, b.Tries), a.Ends.Compare(b.Ends)) })
	return out
}

// removeAt removes the accounts of what has ended at one service. When it does not answer, the rest
// is left for the next round.
func (v *Vault) removeAt(ctx context.Context, service string) {
	for _, a := range v.due() {
		if a.Service == service && !v.remove(ctx, a) {
			return
		}
	}
}

// remove removes the account of one access and says so only when it is gone. It returns whether the
// service answers.
func (v *Vault) remove(ctx context.Context, a access) bool {
	there, restored, why := v.removeAccount(ctx, a)
	answers := !errors.Is(why, driver.ErrNoAnswer)
	left := driver.Left("")
	if errors.As(why, &left) { // the account is gone all the same
		why = nil
	}
	if errors.Is(why, errLocked) {
		return false // somebody locked it a moment ago
	}
	_ = v.hold(func(t *change) error {
		for _, b := range t.accountsAt(a.Service) {
			if what := restored[b.Account]; what != "" {
				t.note(Caller{}, "access.restored", b.Project, "The account %s of “%s” on “%s” could do more than the vault gave it, and no longer can: %s. That was found when the access of “%s” ended there", b.Account, b.ProjectName, t.nameOf(b.Service, b.ServiceName), clipped(what, 500), a.ProjectName)
			}
		}
		a := t.Accesses[a.ID]
		if a.looked() {
			t.hasLooked(a, there, why)
			return nil
		}
		if a.State != vaultgen.AccessEnding {
			return errNothing // the service was removed meanwhile
		}
		if open := (unsure{}); errors.As(why, &open) {
			if a.Gone.IsZero() {
				a.Gone = t.at
			}
			if !notYet(t.at, a.Gone.Add(passedOnFor), passedOnFor) {
				left, why = open.left+driver.Left(" The vault has tried for half an hour, but "+open.what+": "+problemText(open.why)+"."), nil
			}
		}
		if why == nil {
			a.Unseen = a.Unseen && !there
			t.gone(a, Caller{}, clipped(strings.TrimSpace(string(left)), 1500))
			return nil
		}
		problem := problemText(why)
		switch {
		case !a.Made && a.Tries == 0 && a.Problem != "":
			a.Problem += " It is not known yet whether an account is there: " + problem
		case a.Made || a.Problem == "":
			a.Problem = problem
		}
		a.NextTry = t.at.Add(min(15*time.Second<<min(a.Tries, 6), 10*time.Minute))
		a.Tries++
		t.Accesses[a.ID] = a
		return nil
	})
	return answers
}

// passedOnFor is how long the vault goes on trying when an account is gone, but not what it passed on.
// Somebody else at the service can keep it from that for ever, so then the owner is told.
const passedOnFor = 30 * time.Minute

// unsure is what keeps an access from being over when its account is gone.
type unsure struct {
	left driver.Left // what else stays of it
	what string
	why  error
}

func (u unsure) Error() string {
	return "its account is gone, but " + u.what + " yet: " + u.why.Error()
}
func (u unsure) Unwrap() error { return u.why }

// removeAccount has the service remove one, and takes back what it passed on. Of one that may not be
// there it says whether it was.
func (v *Vault) removeAccount(ctx context.Context, a access) (there bool, restored map[string]string, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("removing the account fell over: %v", p)
		}
	}()
	err = v.with(ctx, a.Service, func(ctx context.Context, d driver.Driver, t driver.Target) error {
		if a.looked() || a.Unseen {
			all, err := d.List(ctx, t)
			if err != nil {
				return err
			}
			there = slices.ContainsFunc(all, func(one driver.Account) bool { return one.Name == a.Account })
		}
		err := d.End(ctx, t, a.Account, a.Rights) // also when the list does not have it: it may be half made
		left := driver.Left("")
		if err != nil && !errors.As(err, &left) || !a.Made || a.Unseen && !there {
			return err
		}
		if restored, err = v.restore(ctx, d, t, a); err != nil {
			return unsure{left, "what it may have passed on to others is not taken back", err}
		}
		others, err := v.othersAt(ctx, d, t, a)
		if err != nil {
			return unsure{left, "what it may have passed on to others cannot be read", err}
		}
		if stays := strings.TrimSpace(string(left) + " " + changed(a.Others, others)); stays != "" {
			return driver.Left(stays)
		}
		return nil
	})
	return there, restored, err
}

/* ---- what accounts pass on ---- */

// restore has the service hold the vault's other accounts there to what they were given.
func (v *Vault) restore(ctx context.Context, d driver.Driver, t driver.Target, gone access) (map[string]string, error) {
	shares, ok := d.(driver.Shares)
	if !ok {
		return nil, nil
	}
	now, err := v.knows()
	if err != nil {
		return nil, err
	}
	given := map[string]driver.Values{}
	for _, a := range now.accountsAt(gone.Service) {
		if a.ID != gone.ID {
			given[a.Account] = a.Rights
		}
	}
	return shares.Restore(ctx, t, given)
}

// mostOthers is how many bytes an access keeps of what others may do there.
const mostOthers = 32 << 10

// othersAt says what accounts that are not the vault's may do in what an access is about, or nothing
// at all when accounts there cannot pass on anything.
func (v *Vault) othersAt(ctx context.Context, d driver.Driver, t driver.Target, a access) ([]string, error) {
	shares, ok := d.(driver.Shares)
	if !ok {
		return nil, nil
	}
	all, err := shares.Others(ctx, t, a.Rights)
	if all == nil || err != nil {
		return nil, err
	}
	now, err := v.knows() // after it was looked: one that was made meanwhile is the vault's too
	if err != nil {
		return nil, err
	}
	its := map[string]bool{}
	for _, one := range now.accesses(func(one access) bool { return one.Service == a.Service && (!one.isOver() || one.looked()) }) {
		its[one.Account] = true
	}
	out, size := []string{}, 0
	for _, one := range all {
		if !its[one.Account] {
			out = append(out, driver.OneLine(one.Account+": "+one.May))
			size += len(out[len(out)-1])
		}
	}
	if size > mostOthers {
		sum := sha256.Sum256([]byte(strings.Join(out, "\n")))
		return []string{manyOthers + hex.EncodeToString(sum[:])}, nil
	}
	return out, nil
}

// manyOthers begins the mark that stands for others who are too many to keep.
const manyOthers = "\n"

// changed says what others may do now, and what no longer. The service does not say who changed it.
func changed(before, now []string) string {
	if before == nil || now == nil || slices.Equal(before, now) {
		return ""
	}
	const who = "While this access was open, what other accounts may do there has changed. If it was none of you, this account did it, and it stays until somebody puts it right at the service. "
	if strings.HasPrefix(strings.Join(before, ""), manyOthers) || strings.HasPrefix(strings.Join(now, ""), manyOthers) {
		return who + "These accounts are too many to name."
	}
	missing := func(from, in []string) string {
		var out []string
		for _, one := range from {
			if !slices.Contains(in, one) {
				out = append(out, one)
			}
		}
		if len(out) > 8 {
			out = append(out[:8], fmt.Sprintf("and %d more", len(out)-8))
		}
		return strings.Join(out, "; ")
	}
	var parts []string
	if new := missing(now, before); new != "" {
		parts = append(parts, "New: "+new+".")
	}
	if gone := missing(before, now); gone != "" {
		parts = append(parts, "No longer: "+gone+".")
	}
	return who + strings.Join(parts, " ")
}
