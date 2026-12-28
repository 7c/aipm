package vault

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/vault/driver"
)

// driverTime is how long a service may take to answer.
const driverTime = 30 * time.Second

func (v *Vault) driver(kind string) (driver.Driver, error) {
	d := v.drivers[kind]
	if d == nil {
		return nil, invalid("the vault does not know the kind of service %q", kind)
	}
	return d, nil
}

// loginLabel binds a sealed login to its service and address.
func loginLabel(id, address string) string { return "service:" + id + " at " + address }

func (v *Vault) sealLogin(id, address string, login driver.Values) ([]byte, error) {
	raw, _ := json.Marshal(login)
	defer clear(raw)
	return v.seal(loginLabel(id, address), raw)
}

// target opens the admin login of a service, for one call of its driver.
func (v *Vault) target(s service) (driver.Target, error) {
	raw, err := v.unseal(loginLabel(s.ID, s.Address), s.Login)
	if err != nil {
		return driver.Target{}, err
	}
	defer clear(raw)
	t := driver.Target{Address: s.Address}
	return t, json.Unmarshal(raw, &t.Login)
}

// wayTo gives the driver and the admin login of a service.
func (v *Vault) wayTo(id string) (driver.Driver, driver.Target, error) {
	now, err := v.knows()
	if err != nil {
		return nil, driver.Target{}, err
	}
	s, err := now.service(id)
	if err != nil {
		return nil, driver.Target{}, err
	}
	d, err := v.driver(s.Kind)
	if err != nil {
		return nil, driver.Target{}, err
	}
	t, err := v.target(s)
	return d, t, err
}

// ListDrivers lists the kinds of services.
func (v *Vault) ListDrivers(c Caller) ([]vaultgen.Driver, error) {
	if err := ownerOrCoadmin(c); err != nil {
		return nil, err
	}
	out := []vaultgen.Driver{}
	for _, kind := range v.order {
		d := v.drivers[kind]
		out = append(out, vaultgen.Driver{Kind: kind, Title: d.Title(), Example: d.Example(), OwnKey: hasOwnKey(d), Login: fields(d.LoginFields()), Rights: fields(d.RightsFields()), Ceiling: fields(d.CeilingFields())})
	}
	return out, nil
}

func fields(in []driver.Field) []vaultgen.Field {
	out := []vaultgen.Field{}
	for _, f := range in {
		one := vaultgen.Field{Name: f.Name, Title: f.Title}
		if f.Help != "" {
			one.Help = &f.Help
		}
		if f.Secret {
			one.Secret = &f.Secret
		}
		if f.Required {
			one.Required = &f.Required
		}
		if f.Long {
			one.Long = &f.Long
		}
		if len(f.Choices) > 0 {
			choices := []vaultgen.Choice{}
			for _, c := range f.Choices {
				choices = append(choices, vaultgen.Choice{Value: c.Value, Title: c.Title})
			}
			one.Choices = &choices
		}
		out = append(out, one)
	}
	return out
}

// services lists them, the oldest first.
func (s *state) services() []service {
	return sorted(s.Services, func(one service) int64 { return one.Nr }, nil)
}

// ListServices lists the services, never with a login.
func (v *Vault) ListServices(_ context.Context, c Caller) ([]vaultgen.Service, error) {
	if err := ownerOrCoadmin(c); err != nil {
		return nil, err
	}
	now, err := v.knows()
	if err != nil {
		return nil, err
	}
	open := map[string]int{}
	for _, a := range now.Accesses {
		if !a.isOver() {
			open[a.Service]++
		}
	}
	out := []vaultgen.Service{}
	for _, s := range now.services() {
		allows := []string{}
		if s.Ceiling != nil {
			allows = append(v.gives(s.Kind, driver.Values(s.Ceiling.Rights)), "For "+span(s.Ceiling.MaxHours)+" at most")
		}
		out = append(out, vaultgen.Service{Id: s.ID, Name: s.Name, Driver: s.Kind, Address: s.Address, Ceiling: s.Ceiling, Allows: allows, OpenAccesses: open[s.ID], CreatedAt: s.Created, CreatedBy: s.By})
	}
	return out, nil
}

func (s *state) nameIsFree(name, except string) error {
	for _, one := range s.Services {
		if one.Name == name && one.ID != except {
			return conflict("there is a service called %s already", name)
		}
	}
	return nil
}

// accountsAt are the accesses of a service whose accounts may be there still.
func (s *state) accountsAt(service string) []access {
	return s.accesses(func(a access) bool { return a.Service == service && !a.isOver() })
}

func checkCeiling(d driver.Driver, in vaultgen.Ceiling) (*vaultgen.Ceiling, error) {
	rights, err := d.Ceiling(driver.Values(in.Rights))
	if err != nil {
		return nil, invalid("the ceiling cannot be set: %v", err)
	}
	if in.MaxHours < 1 || in.MaxHours > 8760 {
		return nil, invalid("the ceiling needs a longest time between 1 hour and a year")
	}
	return &vaultgen.Ceiling{Rights: vaultgen.Values(rights), MaxHours: in.MaxHours}, nil
}

func ceilingDetail(d driver.Driver, c *vaultgen.Ceiling) vaultgen.Detail {
	text := "None yet, so nothing can be offered there."
	if c != nil {
		text = strings.Join(d.Gives(driver.Values(c.Rights)), "; ") + "; for " + span(c.MaxHours) + " at most"
	}
	return vaultgen.Detail{Label: "Ceiling: the most that anybody can be given", Text: text}
}

// AddService adds a service, when its admin login works.
func (v *Vault) AddService(ctx context.Context, c Caller, in vaultgen.ServiceAdd) (vaultgen.Done, error) {
	none := vaultgen.Done{}
	if c.Role == vaultgen.RoleCoadmin && !c.Rights.AddServices || ownerOrCoadmin(c) != nil {
		return none, denied("only the owner of the vault adds services, or a co-admin with that right")
	}
	if !c.owner() && in.Ceiling != nil {
		return none, denied("only the owner of the vault sets a ceiling: add the service without one")
	}
	d, err := v.driver(in.Driver)
	if err != nil {
		return none, err
	}
	name, err := title("the name of the service", in.Name, 80)
	if err != nil {
		return none, err
	}
	now, err := v.knows()
	if err != nil {
		return none, err
	}
	if err := now.nameIsFree(name, ""); err != nil {
		return none, err
	}
	address, err := d.Address(in.Address)
	if err != nil {
		return none, invalid("%v", err)
	}
	login, err := d.Login(driver.Values(in.Login))
	if err != nil {
		return none, invalid("the admin login: %v", err)
	}
	var ceiling *vaultgen.Ceiling
	if in.Ceiling != nil {
		if ceiling, err = checkCeiling(d, *in.Ceiling); err != nil {
			return none, err
		}
	}
	if _, err := v.dataKey(); err != nil {
		return none, err
	}
	if err := v.try(ctx, d, driver.Target{Address: address, Login: login}); err != nil {
		return none, err
	}
	id := newID("srv")
	sealed, err := v.sealLogin(id, address, login) // in no other form while it waits for the confirmation
	if err != nil {
		return none, err
	}
	return v.perform(ctx, c, &operation{
		name: "AddService", summary: fmt.Sprintf("Add “%s” at %s. The vault keeps its admin login and makes accounts there.", name, address),
		details: append(append([]vaultgen.Detail{{Label: "Kind", Text: d.Title()}}, connection(d, login)...), ceilingDetail(d, ceiling)),
		within:  func(Caller) error { return nil }, // its right was checked above, and is again
		run: func(_ context.Context, by Caller) (vaultgen.Done, error) {
			return vaultgen.Done{Id: id}, v.change(func(t *change) error {
				if is, err := t.again(by); err != nil {
					return err
				} else if !is.owner() && !is.Rights.AddServices {
					return denied("this co-admin may not add services any more")
				}
				if err := t.nameIsFree(name, ""); err != nil {
					return err
				}
				t.Services[id] = service{ID: id, Nr: t.nr(), Name: name, Kind: d.Kind(), Address: address, Login: sealed, Ceiling: ceiling, Created: t.at, By: by.said()}
				t.note(by, "service.add", "", "Service “%s” at %s added", name, address)
				return nil
			})
		},
	})
}

// connection says how the admin login gets to a service.
func connection(d driver.Driver, login driver.Values) []vaultgen.Detail {
	if text := d.Connects(login); text != "" {
		return []vaultgen.Detail{{Label: "The connection", Text: text}}
	}
	return nil
}

func (v *Vault) try(ctx context.Context, d driver.Driver, t driver.Target) error {
	ctx, cancel := context.WithTimeout(ctx, driverTime)
	defer cancel()
	if err := d.Check(ctx, t); err != nil {
		return invalid("this admin login cannot be used: %v", err)
	}
	return nil
}

// ChangeService changes a service. Only the owner may, since the ceiling is what holds co-admins,
// and since a changed address would send the admin login somewhere else.
func (v *Vault) ChangeService(ctx context.Context, c Caller, id string, in vaultgen.ServiceChange) (vaultgen.Done, error) {
	none := vaultgen.Done{}
	if err := onlyOwner(c); err != nil {
		return none, err
	}
	now, err := v.knows()
	if err != nil {
		return none, err
	}
	s, err := now.service(id)
	if err != nil {
		return none, err
	}
	d, err := v.driver(s.Kind)
	if err != nil {
		return none, err
	}
	// Only what is named is changed, since other changes may be confirmed before this one.
	var name string
	var ceiling *vaultgen.Ceiling
	var sealed []byte
	address := s.Address
	var details []vaultgen.Detail
	if in.Name != nil {
		text, err := title("the name of the service", *in.Name, 80)
		if err != nil {
			return none, err
		}
		if err := now.nameIsFree(text, id); err != nil {
			return none, err
		}
		name = text
		details = append(details, vaultgen.Detail{Label: "New name", Text: text})
	}
	if in.Address != nil {
		if address, err = d.Address(*in.Address); err != nil {
			return none, invalid("%v", err)
		}
		if there := now.accountsAt(id); len(there) > 0 && address != s.Address {
			return none, conflict("%d accesses are still open at %s: end them first, or their accounts would stay there", len(there), s.Address)
		}
		details = append(details, vaultgen.Detail{Label: "New address, which gets the admin login", Text: address})
	}
	if in.Login != nil {
		login, err := d.Login(driver.Values(*in.Login))
		if err != nil {
			return none, invalid("the admin login: %v", err)
		}
		if _, err := v.dataKey(); err != nil {
			return none, err
		}
		if err := v.try(ctx, d, driver.Target{Address: address, Login: login}); err != nil {
			return none, err
		}
		if sealed, err = v.sealLogin(id, address, login); err != nil {
			return none, err
		}
		details = append(append(details, vaultgen.Detail{Label: "Admin login", Text: "replaced"}), connection(d, login)...)
	} else if in.Address != nil || in.Ceiling != nil {
		// A co-admin may have added the service: the owner sees how safe its login is before more
		// is built on it.
		t, err := v.target(s)
		if err != nil {
			return none, err
		}
		details = append(details, connection(d, t.Login)...)
	}
	if in.Ceiling != nil {
		if ceiling, err = checkCeiling(d, *in.Ceiling); err != nil {
			return none, err
		}
		details = append(details, ceilingDetail(d, ceiling))
	}
	if len(details) == 0 {
		return none, invalid("say what should change")
	}
	return v.perform(ctx, c, &operation{
		name: "ChangeService", summary: fmt.Sprintf("Change “%s”.", s.Name), details: details,
		run: func(ctx context.Context, by Caller) (vaultgen.Done, error) {
			login := sealed
			if in.Login == nil && address != s.Address {
				// The stored login goes to the new address only now, after the passkey: a signed-in
				// browser alone must not be able to send it anywhere.
				t, err := v.target(s)
				if err != nil {
					return none, err
				}
				t.Address = address
				if err := v.try(ctx, d, t); err != nil {
					return none, err
				}
				if login, err = v.sealLogin(id, address, t.Login); err != nil {
					return none, err
				}
			}
			return vaultgen.Done{Id: id}, v.change(func(t *change) error {
				is, err := t.service(id)
				if err != nil {
					return err
				}
				if is.Address != s.Address || in.Login == nil && login != nil && !bytes.Equal(is.Login, s.Login) {
					return conflict("the service changed meanwhile: look at it again")
				}
				if address != is.Address {
					if len(t.accountsAt(id)) > 0 {
						return conflict("the service changed meanwhile: an account was made there. Look at it again")
					}
					t.endStanding(by, "ended, since the service has another address", func(s standing) bool { return s.Service == id })
				}
				if in.Name != nil {
					if err := t.nameIsFree(name, id); err != nil {
						return err
					}
					is.Name = name
				}
				if in.Ceiling != nil {
					is.Ceiling = ceiling
				}
				if login != nil {
					is.Login = login
				}
				is.Address = address
				t.Services[id] = is
				var what []string
				for _, one := range details {
					what = append(what, strings.ToLower(one.Label)+": "+one.Text)
				}
				t.note(by, "service.change", "", "Service “%s” changed (%s)", s.Name, strings.Join(what, "; "))
				return nil
			})
		},
	})
}

// RemoveService removes a service and forgets its admin login. With leave it does so although the
// vault could not remove every account there: the service may be gone for good.
func (v *Vault) RemoveService(ctx context.Context, c Caller, id string, leave bool) (vaultgen.Done, error) {
	none := vaultgen.Done{}
	if err := onlyOwner(c); err != nil {
		return none, err
	}
	v.lookOver() // what has run out is not open any more
	now, err := v.knows()
	if err != nil {
		return none, err
	}
	s, err := now.service(id)
	if err != nil {
		return none, err
	}
	// stay names the accounts that may be there still.
	stay := func(there []access) ([]string, error) {
		var names []string
		for _, a := range there {
			if a.open() {
				return nil, conflict("an access on “%s” is still open: end it first", s.Name)
			}
			if v.makes(a.ID) {
				return nil, conflict("an account on “%s” is being made at this moment: try again when that is over", s.Name)
			}
			names = append(names, a.Account)
		}
		slices.Sort(names)
		if len(names) > 0 && !leave {
			return names, fail(409, "accounts_left", "the vault has not been able to remove what it made on “%s”: %s. It goes on trying, and needs the admin login for that", s.Name, strings.Join(names, ", "))
		}
		return names, nil
	}
	names, err := stay(now.accountsAt(id))
	if err != nil {
		return none, err
	}
	op := &operation{name: "RemoveService", summary: fmt.Sprintf("Remove “%s” with its packages. The vault forgets its admin login.", s.Name)}
	left := strings.Join(names, ", ")
	if left != "" {
		op.summary = fmt.Sprintf("Remove “%s” with its packages, although accounts may still be there. The vault forgets its admin login and can never remove them.", s.Name)
		op.details = []vaultgen.Detail{{Label: "Remove these accounts there yourself, if it still runs", Text: left}}
	}
	op.run = func(_ context.Context, by Caller) (vaultgen.Done, error) {
		return vaultgen.Done{Id: id}, v.change(func(t *change) error {
			if _, err := t.service(id); err != nil {
				return err
			}
			there := t.accountsAt(id)
			if now, err := stay(there); err != nil {
				return err
			} else if slices.ContainsFunc(now, func(name string) bool { return !slices.Contains(names, name) }) {
				return conflict("other accounts are left there now: look at it again")
			}
			for _, a := range there {
				a.Problem = "The service was removed. The account may still be there."
				t.over(a, vaultgen.AccessEnded)
			}
			delete(t.Services, id)
			maps.DeleteFunc(t.Packages, func(_ string, p pack) bool { return p.Service == id })
			t.declineThose(by, "The service was removed.", func(r request) bool { return r.Service == id })
			t.endStanding(by, "ended with the service", func(s standing) bool { return s.Service == id })
			if left != "" {
				t.note(by, "service.remove", "", "Service “%s” removed. These accounts may still be there: %s", s.Name, left)
			} else {
				t.note(by, "service.remove", "", "Service “%s” removed", s.Name)
			}
			return nil
		})
	}
	return v.perform(ctx, c, op)
}

// CheckService tries the admin login and looks for accounts that the vault made and lost.
func (v *Vault) CheckService(ctx context.Context, c Caller, id string) (vaultgen.ServiceCheck, error) {
	out := vaultgen.ServiceCheck{Leftovers: []string{}, Connected: []vaultgen.Connected{}}
	if err := ownerOrCoadmin(c); err != nil {
		return out, err
	}
	d, t, err := v.wayTo(id)
	if err != nil {
		return out, err
	}
	ctx, cancel := context.WithTimeout(ctx, driverTime)
	defer cancel()
	if err := d.Check(ctx, t); err != nil {
		out.Message = err.Error()
		return out, nil
	}
	there, err := d.List(ctx, t)
	if err != nil {
		out.Message = err.Error()
		return out, nil
	}
	now, err := v.knows()
	if err != nil {
		return out, err
	}
	known := map[string]string{} // to the project of each
	for _, a := range now.accountsAt(id) {
		known[a.Account] = a.ProjectName
	}
	slices.SortFunc(there, func(a, b driver.Account) int { return strings.Compare(a.Name, b.Name) })
	for _, account := range there {
		connected := vaultgen.Connected{Account: account.Name, Connections: account.Connections}
		if project, ok := known[account.Name]; ok {
			connected.Project = &project
		} else {
			out.Leftovers = append(out.Leftovers, account.Name)
		}
		if account.Connections > 0 {
			out.Connected = append(out.Connected, connected)
		}
	}
	out.Ok, out.Message = true, "The admin login works."
	return out, nil
}

/* ---- packages ---- */

// ListPackages lists what can be asked for. A client sees it too: its projects choose from it.
func (v *Vault) ListPackages(_ context.Context, c Caller) ([]vaultgen.Package, error) {
	if c.Role != vaultgen.RoleClient {
		if err := ownerOrCoadmin(c); err != nil {
			return nil, err
		}
	}
	now, err := v.knows()
	if err != nil {
		return nil, err
	}
	out := []vaultgen.Package{}
	for _, p := range sorted(now.Packages, func(p pack) int64 { return p.Nr }, nil) {
		s := now.Services[p.Service]
		d, err := v.driver(s.Kind)
		if err != nil {
			continue // a driver that this version does not have
		}
		out = append(out, vaultgen.Package{Id: p.ID, ServiceId: s.ID, ServiceName: s.Name, Title: p.Title, Rights: vaultgen.Values(p.Rights),
			Gives: d.Gives(p.Rights), MaxHours: p.MaxHours, CreatedBy: p.By, ChangedAt: p.Changed})
	}
	return out, nil
}

// underCeiling says why something is more than the ceiling of its service allows now.
func underCeiling(s service, d driver.Driver, rights driver.Values, hours int) error {
	if s.Ceiling == nil {
		return conflict("“%s” has no ceiling yet: its owner has to say first what can be given there at most", s.Name)
	}
	if err := d.Within(rights, driver.Values(s.Ceiling.Rights)); err != nil {
		return conflict("this is above the ceiling of “%s”: %v", s.Name, err)
	}
	if hours > s.Ceiling.MaxHours {
		return conflict("this is above the ceiling of “%s”, which allows %s at most", s.Name, span(s.Ceiling.MaxHours))
	}
	return nil
}

func mayOffer(c Caller) error {
	if c.owner() || c.Role == vaultgen.RoleCoadmin && c.Rights.Offer {
		return nil
	}
	return denied("only the owner of the vault offers packages, or a co-admin with that right")
}

// AddPackage offers something new.
func (v *Vault) AddPackage(ctx context.Context, c Caller, in vaultgen.PackageWrite) (vaultgen.Done, error) {
	return v.writePackage(ctx, c, "", in)
}

// ChangePackage changes an offer. What was granted before stays as it is.
func (v *Vault) ChangePackage(ctx context.Context, c Caller, id string, in vaultgen.PackageWrite) (vaultgen.Done, error) {
	return v.writePackage(ctx, c, id, in)
}

func (v *Vault) writePackage(ctx context.Context, c Caller, id string, in vaultgen.PackageWrite) (vaultgen.Done, error) {
	none := vaultgen.Done{}
	if err := mayOffer(c); err != nil {
		return none, err
	}
	now, err := v.knows()
	if err != nil {
		return none, err
	}
	if id != "" {
		p, err := now.pack(id)
		if err != nil {
			return none, err
		}
		if p.Service != in.ServiceId {
			return none, invalid("a package stays with its service: offer a new one for the other service")
		}
	}
	name, err := title("the title of the package", in.Title, 100)
	if err != nil {
		return none, err
	}
	s, err := now.service(in.ServiceId)
	if err != nil {
		return none, err
	}
	d, err := v.driver(s.Kind)
	if err != nil {
		return none, err
	}
	rights, err := d.Rights(driver.Values(in.Rights))
	if err != nil {
		return none, invalid("%v", err)
	}
	if in.MaxHours < 1 {
		return none, invalid("say for how many hours it can be had at most")
	}
	if err := underCeiling(s, d, rights, in.MaxHours); err != nil {
		return none, err
	}
	op := &operation{
		name: "AddPackage", summary: fmt.Sprintf("Offer “%s” on “%s”, for %s at most.", name, s.Name, span(in.MaxHours)),
		details: []vaultgen.Detail{{Label: "It gives", Text: strings.Join(d.Gives(rights), "; ")}},
		within:  func(Caller) error { return nil }, // its right was checked above, and is again
	}
	if id != "" {
		op.name, op.summary = "ChangePackage", fmt.Sprintf("Change the package “%s” on “%s”. Requests that wait for it are declined.", name, s.Name)
	}
	op.run = func(_ context.Context, by Caller) (vaultgen.Done, error) {
		p := pack{ID: id, Service: s.ID, Title: name, Rights: rights, MaxHours: in.MaxHours, By: by.said()}
		if id == "" {
			p.ID = newID("pkg")
		}
		return vaultgen.Done{Id: p.ID}, v.change(func(t *change) error {
			is, err := t.again(by)
			if err != nil {
				return err
			}
			if err := mayOffer(is); err != nil {
				return err
			}
			at, err := t.service(p.Service)
			if err != nil {
				return err
			}
			if err := underCeiling(at, d, rights, in.MaxHours); err != nil { // it may be lower by now
				return err
			}
			p.Changed = t.at
			if id == "" {
				p.Nr = t.nr()
				t.Packages[p.ID] = p
				t.note(by, "package.add", "", "“%s” is offered on “%s”", name, at.Name)
				return nil
			}
			was, err := t.pack(id) // it may have been taken back meanwhile
			if err != nil {
				return err
			}
			p.Nr = was.Nr
			t.Packages[id] = p
			if err := t.declineFor(is, id, "The package has changed: ask again."); err != nil {
				return err
			}
			t.endStanding(by, "ended, since the package has changed", func(s standing) bool { return s.Package == id })
			t.note(by, "package.change", "", "The package “%s” on “%s” changed", name, at.Name)
			return nil
		})
	}
	return v.perform(ctx, c, op)
}

// declineFor declines what waits for a package. A co-admin that may not answer one of these requests
// may not do it in this way either.
func (t *change) declineFor(by Caller, pack, why string) error {
	its := func(r request) bool { return r.Package == pack }
	if by.Role == vaultgen.RoleCoadmin {
		for _, r := range t.waiting(its) {
			if itsBusiness(by, r) != nil {
				return conflict("a request waits for this package, and you may not answer it: it has to be answered first, or offer another package")
			}
		}
	}
	t.declineThose(by, why, its)
	return nil
}

// RemovePackage no longer offers a package. It takes power away, so nothing has to be confirmed.
func (v *Vault) RemovePackage(_ context.Context, c Caller, id string) (vaultgen.Done, error) {
	if err := mayOffer(c); err != nil {
		return vaultgen.Done{}, err
	}
	return vaultgen.Done{Id: id}, v.hold(func(t *change) error {
		is, err := t.again(c)
		if err != nil {
			return err
		}
		if err := mayOffer(is); err != nil {
			return err
		}
		p, err := t.pack(id)
		if err != nil {
			return err
		}
		delete(t.Packages, id)
		if err := t.declineFor(is, id, "The package is no longer offered."); err != nil {
			return err
		}
		t.endStanding(c, "ended, since the package is no longer offered", func(s standing) bool { return s.Package == id })
		t.note(c, "package.remove", "", "“%s” is no longer offered", p.Title)
		return nil
	})
}
