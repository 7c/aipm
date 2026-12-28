package vault

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/7c/aipm/internal/api/vaultgen"
)

// The keys of co-admins and of AIPM servers. What a co-admin may do is looked up for every call, and
// once more when something is done, so a change or the end of its key counts at once.

// KeyPrefix begins every key, so that logs can leave one out that got into them.
const KeyPrefix = "aipm_vault_"

// Key says who a key belongs to. Before the vault was opened it knows none, see Opened.
func (v *Vault) Key(_ context.Context, text string) (Caller, bool) {
	now, err := v.knows()
	if err != nil || !strings.HasPrefix(text, KeyPrefix) {
		return Caller{Role: vaultgen.RoleNone}, false
	}
	hash := sha256.Sum256([]byte(text))
	for _, k := range now.Keys {
		if subtle.ConstantTimeCompare(k.Hash, hash[:]) != 1 {
			continue
		}
		if v.now().Sub(k.Used).Abs() > time.Minute {
			_ = v.mention(func(t *change) error {
				is, ok := t.Keys[k.ID]
				if !ok {
					return errNothing
				}
				is.Used = t.at
				t.Keys[k.ID] = is
				return nil
			})
		}
		return Caller{Role: k.Kind, ID: k.ID, Name: k.Name, Rights: k.Rights}, true
	}
	return Caller{Role: vaultgen.RoleNone}, false
}

// again is a caller as it is now: its key may have been changed, or taken away, since it called.
func (s *state) again(c Caller) (Caller, error) {
	if c.owner() {
		return c, onlyOwner(c)
	}
	k, err := s.keyOf(c.Role, c.ID)
	if err != nil {
		return c, denied("this key was taken away, or it is none that the vault made")
	}
	c.Name, c.Rights = k.Name, k.Rights
	return c, nil
}

func (v *Vault) newKey(by Caller, kind vaultgen.MeRole, name string, rights vaultgen.CoadminRights, action, format string) (vaultgen.Done, error) {
	text := KeyPrefix + random(32)
	hash := sha256.Sum256([]byte(text))
	id := newID("key")
	return vaultgen.Done{Id: id, Key: &text}, v.change(func(t *change) error {
		t.Keys[id] = key{ID: id, Nr: t.nr(), Kind: kind, Name: name, Hash: hash[:], Rights: rights, Created: t.at}
		t.note(by, action, "", format, name)
		return nil
	})
}

// keys lists those of a kind, the oldest first.
func (s *state) keys(kind vaultgen.MeRole) []key {
	return sorted(s.Keys, func(k key) int64 { return k.Nr }, func(k key) bool { return k.Kind == kind })
}

// removeKey takes a key away at once, and with it whatever also says. It takes power away, so nothing
// has to be confirmed.
func (v *Vault) removeKey(c Caller, kind vaultgen.MeRole, id, action, what string, also func(t *change)) (vaultgen.Done, error) {
	if err := onlyOwner(c); err != nil {
		return vaultgen.Done{}, err
	}
	return vaultgen.Done{Id: id}, v.hold(func(t *change) error {
		k, err := t.keyOf(kind, id)
		if err != nil {
			return err
		}
		delete(t.Keys, id)
		delete(t.Grants, id)
		delete(t.Grants, offersOf(id))
		t.note(c, action, "", what, k.Name)
		also(t)
		return nil
	})
}

/* ---- co-admins ---- */

// grantedToday counts what a co-admin or a standing approval has granted in the last 24 hours.
func (s *state) grantedToday(id string, now time.Time) int { return len(recent(s.Grants[id], now)) }

// recent are those of the last 24 hours, in a list of their own.
func recent(all []time.Time, now time.Time) []time.Time {
	return slices.DeleteFunc(slices.Clone(all), func(at time.Time) bool { return !at.After(now.Add(-24 * time.Hour)) })
}

// mostTimes is how many times are kept of when somebody granted something.
const mostTimes = 1000

// granting adds one more. The old ones go by their number and not by their age: when the clock runs
// ahead for a while, all of them look old.
func granting(all []time.Time, at time.Time) []time.Time {
	return append(slices.Clone(all[max(0, len(all)-mostTimes+1):]), at)
}

// mostOffers is how often a co-admin may add or change something within 24 hours. What it takes back
// is not counted.
const mostOffers = 100

func offersOf(id string) string { return "offers of " + id } // among the grants

func (s *state) mayOfferMore(by Caller, now time.Time) error {
	if by.Role == vaultgen.RoleCoadmin && len(recent(s.Grants[offersOf(by.ID)], now)) >= mostOffers {
		return denied("a co-admin may add and change %d things a day, and this one has done so", mostOffers)
	}
	return nil
}

// offers counts one more.
func (t *change) offers(by Caller) error {
	if err := t.mayOfferMore(by, t.at); err != nil || by.Role != vaultgen.RoleCoadmin {
		return err
	}
	t.Grants[offersOf(by.ID)] = granting(t.Grants[offersOf(by.ID)], t.at)
	return nil
}

// ListCoadmins lists the agents that may offer or grant.
func (v *Vault) ListCoadmins(_ context.Context, c Caller) ([]vaultgen.Coadmin, error) {
	if err := onlyOwner(c); err != nil {
		return nil, err
	}
	now, err := v.knows()
	if err != nil {
		return nil, err
	}
	out := []vaultgen.Coadmin{}
	for _, k := range now.keys(vaultgen.RoleCoadmin) {
		out = append(out, vaultgen.Coadmin{Id: k.ID, Name: k.Name, Rights: k.Rights, May: now.inSentences(k.Rights), GrantedToday: now.grantedToday(k.ID, v.now()), CreatedAt: k.Created, UsedAt: someTime(k.Used)})
	}
	return out, nil
}

// inSentences says what a co-admin may do.
func (s *state) inSentences(r vaultgen.CoadminRights) []string {
	details, err := s.checkRights(r)
	if err != nil {
		return []string{"What it was allowed is not there any more: " + err.Error()}
	}
	out := make([]string, len(details))
	for i, d := range details {
		out[i] = d.Text
	}
	return out
}

// checkRights checks what a co-admin is to be allowed, and says it in sentences.
func (s *state) checkRights(r vaultgen.CoadminRights) ([]vaultgen.Detail, error) {
	var out []vaultgen.Detail
	if r.Offer {
		out = append(out, vaultgen.Detail{Label: "Offer", Text: "It may write, change and remove packages, up to the ceiling of each service."})
	}
	if g := r.Grant; g != nil {
		if len(g.Clients) == 0 || len(g.Projects) == 0 || len(g.Services) == 0 {
			return nil, invalid("say for which AIPM servers, projects and services the co-admin may grant; * means all of them")
		}
		if g.MaxHours < 1 || g.PerDay < 1 {
			return nil, invalid("say for how many hours and how often a day the co-admin may grant")
		}
		if g.PerDay > mostTimes {
			return nil, invalid("a co-admin may grant %d a day at most", mostTimes)
		}
		projects, services, clients := "every project", "every service", "every AIPM server"
		if !slices.Contains(g.Clients, "*") {
			var names []string
			for _, id := range g.Clients {
				k, err := s.keyOf(vaultgen.RoleClient, id)
				if err != nil {
					return nil, invalid("there is no AIPM server %q", id)
				}
				names = append(names, "“"+k.Name+"”")
			}
			clients = "the AIPM server " + strings.Join(names, " or ")
		}
		if !slices.Contains(g.Projects, "*") {
			for _, p := range g.Projects {
				if !projectRe.MatchString(p) {
					return nil, invalid("%q is no project", p)
				}
			}
			projects = "the projects " + strings.Join(g.Projects, ", ")
		}
		if !slices.Contains(g.Services, "*") {
			var names []string
			for _, id := range g.Services {
				one, err := s.service(id)
				if err != nil {
					return nil, invalid("there is no service %q", id)
				}
				names = append(names, "“"+one.Name+"”")
			}
			services = strings.Join(names, ", ")
		}
		out = append(out, vaultgen.Detail{Label: "Grant", Text: fmt.Sprintf("It may approve requests of %s on %s for %s, for %s at most, and %d a day.", projects, clients, services, span(g.MaxHours), g.PerDay)})
	}
	if r.AddServices {
		out = append(out, vaultgen.Detail{Label: "Add services", Text: "It may add a service with its admin login. Nothing can be offered there before you set a ceiling."})
	}
	if len(out) == 0 {
		return nil, invalid("a co-admin needs at least one right")
	}
	return out, nil
}

// taken are words by which the vault and AIPM say who did something. Nobody else may be called that.
var taken = []string{"owner", "human", "vault", "time", "nobody", byStanding}

func keyName(what, text string) (string, error) {
	name, err := title(what, text, 60)
	if err == nil && slices.Contains(taken, strings.ToLower(name)) {
		err = invalid("“%s” means somebody else here: take another name", name)
	}
	return name, err
}

// coadminToWrite checks what a co-admin is to be called and allowed.
func (v *Vault) coadminToWrite(c Caller, in vaultgen.CoadminWrite) (name string, details []vaultgen.Detail, err error) {
	if err := onlyOwner(c); err != nil {
		return "", nil, err
	}
	now, err := v.knows()
	if err != nil {
		return "", nil, err
	}
	if name, err = keyName("the name of the co-admin", in.Name); err != nil {
		return "", nil, err
	}
	details, err = now.checkRights(in.Rights)
	return name, details, err
}

// AddCoadmin lets an agent in that may offer or grant without the owner.
func (v *Vault) AddCoadmin(ctx context.Context, c Caller, in vaultgen.CoadminWrite) (vaultgen.Done, error) {
	name, details, err := v.coadminToWrite(c, in)
	if err != nil {
		return vaultgen.Done{}, err
	}
	return v.perform(ctx, c, &operation{
		name: "AddCoadmin", summary: fmt.Sprintf("Let in the co-admin “%s”. It can then act here without you, within these limits.", name), details: details,
		run: func(_ context.Context, by Caller) (vaultgen.Done, error) {
			return v.newKey(by, vaultgen.RoleCoadmin, name, in.Rights, "coadmin.add", "Co-admin “%s” let in")
		},
	})
}

// ChangeCoadmin changes what a co-admin may do; its key stays.
func (v *Vault) ChangeCoadmin(ctx context.Context, c Caller, id string, in vaultgen.CoadminWrite) (vaultgen.Done, error) {
	name, details, err := v.coadminToWrite(c, in)
	if err != nil {
		return vaultgen.Done{}, err
	}
	if now, err := v.knows(); err != nil {
		return vaultgen.Done{}, err
	} else if _, err := now.keyOf(vaultgen.RoleCoadmin, id); err != nil {
		return vaultgen.Done{}, err
	}
	return v.perform(ctx, c, &operation{
		name: "ChangeCoadmin", summary: fmt.Sprintf("From now on the co-admin “%s” may do this without you.", name), details: details,
		run: func(_ context.Context, by Caller) (vaultgen.Done, error) {
			return vaultgen.Done{Id: id}, v.change(func(t *change) error {
				k, err := t.keyOf(vaultgen.RoleCoadmin, id)
				if err != nil {
					return conflict("the co-admin “%s” was taken away meanwhile", name)
				}
				k.Name, k.Rights = name, in.Rights
				t.Keys[id] = k
				t.note(by, "coadmin.change", "", "The rights of the co-admin “%s” changed", name)
				return nil
			})
		},
	})
}

// RemoveCoadmin takes the key of a co-admin away, and ends what it granted if that is wanted.
func (v *Vault) RemoveCoadmin(ctx context.Context, c Caller, id string, endAccesses bool) (vaultgen.Done, error) {
	done, err := v.removeKey(c, vaultgen.RoleCoadmin, id, "coadmin.remove", "The key of the co-admin “%s” was taken away", func(t *change) {
		if endAccesses {
			t.endThose(c, func(a access) bool { return a.GrantedByKey == id })
		}
	})
	if err == nil && endAccesses {
		v.clean(ctx, true)
	}
	return done, err
}

// itsBusiness says why a request is none that a co-admin answers at all.
func itsBusiness(by Caller, r request) error {
	g := by.Rights.Grant
	has := func(list []string, one string) bool { return slices.Contains(list, "*") || slices.Contains(list, one) }
	switch {
	case g == nil:
		return denied("this co-admin may not grant anything")
	case !has(g.Clients, r.Client):
		return denied("this co-admin may not answer requests of the AIPM server “%s”", r.ClientName)
	case !has(g.Projects, r.Project):
		return denied("this co-admin may not answer requests of the project %s", r.Project)
	case !has(g.Services, r.Service):
		return denied("this co-admin may not answer requests for this service")
	}
	return nil
}

// mayGrant says why a co-admin may not grant this, if it may not. It is held to its rights of now.
func (s *state) mayGrant(by Caller, r request, hours int, now time.Time) error {
	by, err := s.again(by)
	if err != nil {
		return err
	}
	if err := itsBusiness(by, r); err != nil {
		return err
	}
	g := by.Rights.Grant
	if hours > g.MaxHours {
		return denied("this co-admin may grant %s at most", span(g.MaxHours))
	}
	if s.grantedToday(by.ID, now) >= g.PerDay {
		return denied("this co-admin may grant %d a day, and has done so", g.PerDay)
	}
	return nil
}

/* ---- AIPM servers ---- */

// ListClients lists the AIPM servers that may pass on requests.
func (v *Vault) ListClients(_ context.Context, c Caller) ([]vaultgen.ClientInfo, error) {
	if err := onlyOwner(c); err != nil {
		return nil, err
	}
	now, err := v.knows()
	if err != nil {
		return nil, err
	}
	out := []vaultgen.ClientInfo{}
	for _, k := range now.keys(vaultgen.RoleClient) {
		out = append(out, vaultgen.ClientInfo{Id: k.ID, Name: k.Name, CreatedAt: k.Created, UsedAt: someTime(k.Used)})
	}
	return out, nil
}

// AddClient lets an AIPM server in.
func (v *Vault) AddClient(ctx context.Context, c Caller, in vaultgen.ClientAdd) (vaultgen.Done, error) {
	if err := onlyOwner(c); err != nil {
		return vaultgen.Done{}, err
	}
	name, err := keyName("the name of the AIPM server", in.Name)
	if err != nil {
		return vaultgen.Done{}, err
	}
	return v.perform(ctx, c, &operation{
		name: "AddClient", summary: fmt.Sprintf("Let in the AIPM server “%s”. Its projects can then ask for access. It cannot approve anything.", name),
		run: func(_ context.Context, by Caller) (vaultgen.Done, error) {
			return v.newKey(by, vaultgen.RoleClient, name, vaultgen.CoadminRights{}, "client.add", "AIPM server “%s” let in")
		},
	})
}

// RemoveClient takes the key of an AIPM server away.
func (v *Vault) RemoveClient(ctx context.Context, c Caller, id string, endAccesses bool) (vaultgen.Done, error) {
	done, err := v.removeKey(c, vaultgen.RoleClient, id, "client.remove", "The key of the AIPM server “%s” was taken away", func(t *change) {
		t.endStanding(c, "ended with it", func(s standing) bool { return s.Client == id })
		t.declineThose(c, "The AIPM server that asked was removed.", func(r request) bool { return r.Client == id })
		if endAccesses {
			t.endThose(c, func(a access) bool { return a.Client == id })
		}
	})
	if err == nil && endAccesses {
		v.clean(ctx, true)
	}
	return done, err
}

// span says a number of hours.
func span(hours int) string {
	switch {
	case hours == 1:
		return "1 hour"
	case hours >= 48 && hours%24 == 0:
		return fmt.Sprintf("%d hours (%d days)", hours, hours/24)
	}
	return fmt.Sprintf("%d hours", hours)
}
