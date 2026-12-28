package vault

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/vault/driver"
)

// driverTime is how long a service may take to answer.
const driverTime = 30 * time.Second

type serviceRow struct {
	id, name, kind, address, created, by string
	login                                []byte
	ceiling                              *vaultgen.Ceiling
	rawCeiling                           sql.NullString // as the file has it
}

const serviceCols = `id, name, driver, address, login, ceiling, created_at, created_by`

// fields are what somebody relies on who grants something there.
func (s *serviceRow) fields() []string {
	return []string{s.name, s.kind, s.address, s.by, s.rawCeiling.String, string(s.login)}
}

// way is how the vault gets to a service. The register has it as a whole, so that accounts are removed
// there whatever somebody makes of the service in the file.
type way struct {
	Name    string `json:"name"` // for people
	Kind    string `json:"kind"`
	Address string `json:"address"`
	Login   []byte `json:"login"` // sealed for this address
}

func (s *serviceRow) way() way { return way{s.name, s.kind, s.address, s.login} }

func (s *serviceRow) set(c *vaultgen.Ceiling) {
	text, some := ceilingJSON(c).(string)
	s.ceiling, s.rawCeiling = c, sql.NullString{String: text, Valid: some}
}

// put makes a service valid as it is now.
func (t *change) putService(s *serviceRow) error {
	if err := t.put("service", s.id, s.fields()...); err != nil {
		return err
	}
	t.now.Ways[s.id] = s.way()
	return nil
}

func servicesIn(ctx context.Context, q querier, where string, args ...any) ([]*serviceRow, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+serviceCols+` FROM services WHERE `+where+` ORDER BY created_at, rowid`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*serviceRow
	for rows.Next() {
		s, err := scanService(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func scanService(rows *sql.Rows) (*serviceRow, error) {
	var s serviceRow
	if err := rows.Scan(&s.id, &s.name, &s.kind, &s.address, &s.login, &s.rawCeiling, &s.created, &s.by); err != nil {
		return nil, err
	}
	if s.rawCeiling.Valid {
		if s.ceiling = new(vaultgen.Ceiling); json.Unmarshal([]byte(s.rawCeiling.String), s.ceiling) != nil {
			s.ceiling = nil // it does not count then
		}
	}
	return &s, nil
}

// service finds one that was not removed, and that counts.
func (v *Vault) service(ctx context.Context, id string) (*serviceRow, error) {
	return v.rightService(ctx, v.db, id)
}

func (v *Vault) rightService(ctx context.Context, q querier, id string) (*serviceRow, error) {
	var s *serviceRow
	err := v.steady(func() (err error) {
		if s, err = anyServiceIn(ctx, q, id); err == nil {
			err = v.valid("service", s.id, s.fields()...)
		}
		return err
	})
	if errors.Is(err, errForeign) {
		return nil, conflict("somebody changed the service “%s” in the vault's file: remove it and add it again", s.name)
	} else if err != nil && !errors.Is(err, errLocked) {
		return nil, err
	}
	return s, nil
}

// anyService finds one whatever it says.
func (v *Vault) anyService(ctx context.Context, id string) (*serviceRow, error) {
	return anyServiceIn(ctx, v.db, id)
}

func anyServiceIn(ctx context.Context, q querier, id string) (*serviceRow, error) {
	found, err := servicesIn(ctx, q, `id = ? AND removed_at IS NULL`, id)
	if err == nil && len(found) == 0 {
		err = notFound("there is no such service")
	}
	if err != nil {
		return nil, err
	}
	return found[0], nil
}

func (v *Vault) driver(kind string) (driver.Driver, error) {
	d := v.drivers[kind]
	if d == nil {
		return nil, invalid("the vault does not know the kind of service %q", kind)
	}
	return d, nil
}

// loginLabel binds a sealed login to its service and address: whoever changes the address in the
// file has nothing that opens.
func loginLabel(id, address string) string { return "service:" + id + " at " + address }

func (v *Vault) sealLogin(id, address string, login driver.Values) ([]byte, error) {
	raw, _ := json.Marshal(login)
	defer clear(raw)
	return v.seal(loginLabel(id, address), raw)
}

// target opens the admin login of a service, for one call of its driver.
func (v *Vault) target(id string, w way) (driver.Target, error) {
	raw, err := v.unseal(loginLabel(id, w.Address), w.Login)
	if err != nil {
		return driver.Target{}, err
	}
	defer clear(raw)
	t := driver.Target{Address: w.Address}
	return t, json.Unmarshal(raw, &t.Login)
}

// wayTo gives the driver and the admin login of a service, as the vault itself knows them.
func (v *Vault) wayTo(service string) (driver.Driver, driver.Target, error) {
	v.mu.Lock()
	w, ok := way{}, false
	if v.register != nil {
		w, ok = v.register.Ways[service]
	}
	v.mu.Unlock()
	if !ok {
		return nil, driver.Target{}, notFound("the vault has no admin login for this service")
	}
	d, err := v.driver(w.Kind)
	if err != nil {
		return nil, driver.Target{}, err
	}
	t, err := v.target(service, w)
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

// ListServices lists the services, never with a login.
func (v *Vault) ListServices(ctx context.Context, c Caller) ([]vaultgen.Service, error) {
	if err := ownerOrCoadmin(c); err != nil {
		return nil, err
	}
	var all []*serviceRow
	strange := map[string]bool{}
	if err := v.steady(func() (err error) {
		all, err = servicesIn(ctx, v.db, `removed_at IS NULL`)
		clear(strange)
		for _, s := range all {
			strange[s.id] = errors.Is(v.valid("service", s.id, s.fields()...), errForeign)
		}
		return err
	}); err != nil {
		return nil, err
	}
	there, err := v.accounts(ctx)
	if err != nil {
		return nil, err
	}
	open := map[string]int{}
	for _, a := range there {
		open[a.Service]++
	}
	out := []vaultgen.Service{}
	for _, s := range all {
		allows := []string{}
		if strange[s.id] {
			s.ceiling, allows = nil, []string{"Nothing: somebody changed this service in the vault's file. Remove it and add it again"}
		}
		if s.ceiling != nil {
			allows = append(v.gives(s.kind, driver.Values(s.ceiling.Rights)), "For "+span(s.ceiling.MaxHours)+" at most")
		}
		out = append(out, vaultgen.Service{Id: s.id, Name: s.name, Driver: s.kind, Address: s.address, Ceiling: s.ceiling, Allows: allows, OpenAccesses: open[s.id], CreatedAt: parseTS(s.created), CreatedBy: s.by})
	}
	return out, nil
}

func (v *Vault) nameIsFree(ctx context.Context, name, except string) error {
	var n int
	if err := v.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM services WHERE name = ? AND id != ? AND removed_at IS NULL`, name, except).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return conflict("there is a service called %s already", name)
	}
	return nil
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
	if err := v.nameIsFree(ctx, name, ""); err != nil {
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
		within:  func(context.Context, Caller) error { return nil }, // its right was checked above
		run: func(ctx context.Context, by Caller) (vaultgen.Done, error) {
			if err := v.nameIsFree(ctx, name, ""); err != nil {
				return none, err
			}
			row := &serviceRow{id: id, name: name, kind: d.Kind(), address: address, by: by.said(), login: sealed}
			row.set(ceiling)
			return vaultgen.Done{Id: id}, v.change(ctx, func(t *change) error {
				if err := t.putService(row); err != nil {
					return err
				}
				if _, err := t.ExecContext(ctx, `INSERT INTO services (id, name, driver, address, login, ceiling, created_at, created_by) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
					id, name, d.Kind(), address, sealed, row.rawCeiling, ts(v.now()), by.said()); err != nil {
					return err
				}
				return v.note(ctx, t, by, "service.add", "", "Service “%s” at %s added", name, address)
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

func ceilingJSON(c *vaultgen.Ceiling) any {
	if c == nil {
		return nil
	}
	raw, _ := json.Marshal(c)
	return string(raw)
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
	s, err := v.service(ctx, id)
	if err != nil {
		return none, err
	}
	d, err := v.driver(s.kind)
	if err != nil {
		return none, err
	}
	// Only what is named is changed, since other changes may be confirmed before this one.
	var name string
	var ceiling *vaultgen.Ceiling
	var sealed []byte
	address := s.address
	var details []vaultgen.Detail
	if in.Name != nil {
		text, err := title("the name of the service", *in.Name, 80)
		if err != nil {
			return none, err
		}
		if err := v.nameIsFree(ctx, text, id); err != nil {
			return none, err
		}
		name = text
		details = append(details, vaultgen.Detail{Label: "New name", Text: text})
	}
	if in.Address != nil {
		if address, err = d.Address(*in.Address); err != nil {
			return none, invalid("%v", err)
		}
		if there, err := v.accountsAt(ctx, id); err != nil {
			return none, err
		} else if len(there) > 0 && address != s.address {
			return none, conflict("%d accesses are still open at %s: end them first, or their accounts would stay there", len(there), s.address)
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
		t, err := v.target(id, s.way())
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
		name: "ChangeService", summary: fmt.Sprintf("Change “%s”.", s.name), details: details,
		run: func(ctx context.Context, by Caller) (vaultgen.Done, error) {
			now, err := v.service(ctx, id)
			if err != nil {
				return none, err
			}
			if now.address != s.address {
				return none, conflict("the service changed meanwhile: look at it again")
			}
			next := *now
			next.address = address
			if in.Name != nil {
				next.name = name
			}
			if in.Ceiling != nil {
				next.set(ceiling)
			}
			if in.Login != nil {
				next.login = sealed
			} else if in.Address != nil {
				// The stored login goes to the new address only now, after the passkey: a signed-in
				// browser alone must not be able to send it anywhere.
				t, err := v.target(id, now.way())
				if err != nil {
					return none, err
				}
				t.Address = address
				if err := v.try(ctx, d, t); err != nil {
					return none, err
				}
				if next.login, err = v.sealLogin(id, address, t.Login); err != nil {
					return none, err
				}
			}
			return vaultgen.Done{Id: id}, v.change(ctx, func(t *change) error {
				is, err := v.rightService(ctx, t, id)
				if err != nil {
					return err
				}
				if !slices.Equal(is.fields(), now.fields()) {
					return conflict("the service changed meanwhile: look at it again")
				}
				if err := t.putService(&next); err != nil {
					return err
				}
				for _, a := range t.now.Accounts {
					if a.Service == id && now.address != address {
						return conflict("the service changed meanwhile: an account was made there. Look at it again")
					}
				}
				if _, err := t.ExecContext(ctx, `UPDATE services SET name = ?, address = ?, login = ?, ceiling = ? WHERE id = ?`, next.name, address, next.login, next.rawCeiling, id); err != nil {
					return err
				}
				var what []string
				for _, one := range details {
					what = append(what, strings.ToLower(one.Label)+": "+one.Text)
				}
				return v.note(ctx, t, by, "service.change", "", "Service “%s” changed (%s)", s.name, strings.Join(what, "; "))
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
	s, err := v.anyService(ctx, id)
	if err != nil {
		return none, err
	}
	// stay names the accounts that may be there still.
	stay := func(there map[string]account) ([]string, error) {
		var names []string
		for one, a := range there {
			if a.open() {
				return nil, conflict("an access on “%s” is still open: end it first", s.name)
			}
			if v.makes(one) {
				return nil, conflict("an account on “%s” is being made at this moment: try again when that is over", s.name)
			}
			names = append(names, a.Name)
		}
		slices.Sort(names)
		if len(names) > 0 && !leave {
			return names, fail(409, "accounts_left", "the vault has not been able to remove what it made on “%s”: %s. It goes on trying, and needs the admin login for that", s.name, strings.Join(names, ", "))
		}
		return names, nil
	}
	_ = v.lookOver(ctx) // what has run out is not open any more
	there, err := v.accountsAt(ctx, id)
	if err != nil {
		return none, err
	}
	names, err := stay(there)
	if err != nil {
		return none, err
	}
	op := &operation{name: "RemoveService", summary: fmt.Sprintf("Remove “%s” with its packages. The vault forgets its admin login.", s.name)}
	left := strings.Join(names, ", ")
	if left != "" {
		op.summary = fmt.Sprintf("Remove “%s” with its packages, although accounts may still be there. The vault forgets its admin login and can never remove them.", s.name)
		op.details = []vaultgen.Detail{{Label: "Remove these accounts there yourself, if it still runs", Text: left}}
	}
	op.run = func(ctx context.Context, by Caller) (vaultgen.Done, error) {
		return vaultgen.Done{Id: id}, v.change(ctx, func(t *change) error {
			if err := t.open(); err != nil {
				return err
			}
			there := maps.Clone(t.now.Accounts)
			maps.DeleteFunc(there, func(_ string, a account) bool { return a.Service != id })
			if now, err := stay(there); err != nil {
				return err
			} else if slices.ContainsFunc(now, func(name string) bool { return !slices.Contains(names, name) }) {
				return conflict("other accounts are left there now: look at it again")
			}
			t.drop("service", id)
			for one, a := range there {
				a.Problem = "The service was removed. The account may still be there."
				if err := t.over(ctx, one, a, vaultgen.AccessEnded); err != nil {
					return err
				}
			}
			if _, err := t.ExecContext(ctx, `UPDATE services SET removed_at = ?, login = x'' WHERE id = ?`, ts(v.now()), id); err != nil {
				return err
			}
			if err := t.dropAll(ctx, "package", `UPDATE packages SET removed_at = ? WHERE service_id = ? AND removed_at IS NULL RETURNING id`, ts(v.now()), id); err != nil {
				return err
			}
			if err := v.declineWhere(ctx, t, by, "The service was removed.", `service_id = ?`, id); err != nil {
				return err
			}
			if left != "" {
				return v.note(ctx, t, by, "service.remove", "", "Service “%s” removed. These accounts may still be there: %s", s.name, left)
			}
			return v.note(ctx, t, by, "service.remove", "", "Service “%s” removed", s.name)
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
	s, err := v.service(ctx, id)
	if err != nil {
		return out, err
	}
	d, err := v.driver(s.kind)
	if err != nil {
		return out, err
	}
	t, err := v.target(id, s.way())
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
	accounts, err := v.accountsAt(ctx, id)
	if err != nil {
		return out, err
	}
	known := map[string]string{} // to the project of each
	for _, a := range accounts {
		known[a.Name] = a.ProjectName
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

type packageRow struct {
	id, serviceID, title string
	rights               driver.Values
	maxHours             int
	by, changed          string
	rawRights            string // as the file has them
}

// fields are what is offered.
func (p *packageRow) fields() []string {
	return []string{p.serviceID, p.title, p.rawRights, strconv.Itoa(p.maxHours), p.by}
}

// offers says whether a request asks for just what the package gives now.
func (p *packageRow) offers(r *requestRow) bool {
	return p.serviceID == r.serviceID && p.title == r.packageTitle && p.rawRights == r.rawRights && p.by == r.offeredBy && r.hours <= p.maxHours
}

const packageCols = `id, service_id, title, rights, max_hours, created_by, changed_at`

func packagesIn(ctx context.Context, q querier, where string, args ...any) ([]*packageRow, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+packageCols+` FROM packages WHERE removed_at IS NULL AND `+where+` ORDER BY rowid`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*packageRow
	for rows.Next() {
		var p packageRow
		if err := rows.Scan(&p.id, &p.serviceID, &p.title, &p.rawRights, &p.maxHours, &p.by, &p.changed); err != nil {
			return nil, err
		}
		p.rights = readRights(p.rawRights)
		out = append(out, &p)
	}
	return out, rows.Err()
}

// packIn finds a package, whatever it says.
func (v *Vault) packIn(ctx context.Context, q querier, id string) (*packageRow, error) {
	found, err := packagesIn(ctx, q, `id = ?`, id)
	if err == nil && len(found) == 0 {
		err = notFound("there is no such package")
	}
	if err != nil {
		return nil, err
	}
	return found[0], nil
}

// pack finds one that counts.
func (v *Vault) pack(ctx context.Context, id string) (*packageRow, error) {
	return v.rightPack(ctx, v.db, id)
}

func (v *Vault) rightPack(ctx context.Context, q querier, id string) (*packageRow, error) {
	var p *packageRow
	err := v.steady(func() (err error) {
		if p, err = v.packIn(ctx, q, id); err == nil {
			err = v.valid("package", p.id, p.fields()...)
		}
		return err
	})
	if errors.Is(err, errForeign) {
		return nil, conflict("somebody changed the package “%s” in the vault's file: remove it and offer it again", p.title)
	} else if err != nil && !errors.Is(err, errLocked) {
		return nil, err
	}
	return p, nil
}

// stillOffered looks at a request once more in the change that answers it, or that writes it down:
// what it asks for may have been taken back a moment ago.
func (v *Vault) stillOffered(ctx context.Context, t *change, r *requestRow) error {
	p, err := v.rightPack(ctx, t, r.packageID)
	if e := (*Error)(nil); err != nil && !errors.As(err, &e) {
		return err
	}
	if err != nil || !p.offers(r) {
		return conflict("“%s” is not offered any more as it was when this was asked for: ask for it again", r.packageTitle)
	}
	return nil
}

// ListPackages lists what can be asked for. A client sees it too: its projects choose from it.
func (v *Vault) ListPackages(ctx context.Context, c Caller) ([]vaultgen.Package, error) {
	if c.Role != vaultgen.RoleClient {
		if err := ownerOrCoadmin(c); err != nil {
			return nil, err
		}
	}
	var packs []*packageRow
	strange := map[string]bool{}
	if err := v.steady(func() (err error) {
		packs, err = packagesIn(ctx, v.db, `1 = 1`)
		clear(strange)
		for _, p := range packs {
			strange[p.id] = errors.Is(v.valid("package", p.id, p.fields()...), errForeign)
		}
		return err
	}); err != nil {
		return nil, err
	}
	out := []vaultgen.Package{}
	for _, p := range packs {
		s, err := v.service(ctx, p.serviceID)
		if e := (*Error)(nil); errors.As(err, &e) {
			continue // nothing can be asked for there: the list of services says why
		} else if err != nil {
			return nil, err
		}
		d, err := v.driver(s.kind)
		if err != nil {
			continue // a driver that this version does not have
		}
		gives := d.Gives(p.rights)
		if strange[p.id] {
			if c.Role == vaultgen.RoleClient {
				continue
			}
			gives = []string{"Nothing: somebody changed this package in the vault's file. Remove it and offer it again"}
		}
		out = append(out, vaultgen.Package{Id: p.id, ServiceId: s.id, ServiceName: s.name, Title: p.title, Rights: vaultgen.Values(p.rights),
			Gives: gives, MaxHours: p.maxHours, CreatedBy: p.by, ChangedAt: parseTS(p.changed)})
	}
	return out, nil
}

// underCeiling says why something is more than the ceiling of its service allows now.
func underCeiling(s *serviceRow, d driver.Driver, rights driver.Values, hours int) error {
	if s.ceiling == nil {
		return conflict("“%s” has no ceiling yet: its owner has to say first what can be given there at most", s.name)
	}
	if err := d.Within(rights, driver.Values(s.ceiling.Rights)); err != nil {
		return conflict("this is above the ceiling of “%s”: %v", s.name, err)
	}
	if hours > s.ceiling.MaxHours {
		return conflict("this is above the ceiling of “%s”, which allows %s at most", s.name, span(s.ceiling.MaxHours))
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
	if id != "" {
		p, err := v.pack(ctx, id)
		if err != nil {
			return none, err
		}
		if p.serviceID != in.ServiceId {
			return none, invalid("a package stays with its service: offer a new one for the other service")
		}
	}
	name, err := title("the title of the package", in.Title, 100)
	if err != nil {
		return none, err
	}
	s, err := v.service(ctx, in.ServiceId)
	if err != nil {
		return none, err
	}
	d, err := v.driver(s.kind)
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
	raw, _ := json.Marshal(rights)
	op := &operation{
		name: "AddPackage", summary: fmt.Sprintf("Offer “%s” on “%s”, for %s at most.", name, s.name, span(in.MaxHours)),
		details: []vaultgen.Detail{{Label: "It gives", Text: strings.Join(d.Gives(rights), "; ")}},
		within:  func(context.Context, Caller) error { return nil }, // its right was checked above
	}
	if id != "" {
		op.name, op.summary = "ChangePackage", fmt.Sprintf("Change the package “%s” on “%s”. Requests that wait for it are declined.", name, s.name)
	}
	op.run = func(ctx context.Context, by Caller) (vaultgen.Done, error) {
		done := vaultgen.Done{Id: id}
		if id == "" {
			done.Id = newID("pkg")
		}
		p := &packageRow{id: done.Id, serviceID: s.id, title: name, rawRights: string(raw), maxHours: in.MaxHours, by: by.said()}
		err := v.change(ctx, func(t *change) error {
			if by.Role == vaultgen.RoleCoadmin {
				if err := v.sameKey(ctx, t, by); err != nil {
					return err
				}
			}
			if id != "" { // it may have been taken back meanwhile
				if _, err := v.rightPack(ctx, t, id); err != nil {
					return err
				}
			}
			at, err := v.rightService(ctx, t, s.id)
			if err != nil {
				return err
			}
			if err := underCeiling(at, d, rights, in.MaxHours); err != nil {
				return err
			}
			if err := t.put("package", p.id, p.fields()...); err != nil {
				return err
			}
			if id == "" {
				if _, err := t.ExecContext(ctx, `INSERT INTO packages (id, service_id, title, rights, max_hours, created_by, changed_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
					done.Id, s.id, name, string(raw), in.MaxHours, by.said(), ts(v.now())); err != nil {
					return err
				}
				return v.note(ctx, t, by, "package.add", "", "“%s” is offered on “%s”", name, s.name)
			}
			if _, err := t.ExecContext(ctx, `UPDATE packages SET title = ?, rights = ?, max_hours = ?, created_by = ?, changed_at = ? WHERE id = ?`,
				name, string(raw), in.MaxHours, by.said(), ts(v.now()), id); err != nil {
				return err
			}
			if err := v.declineFor(ctx, t, by, id, "The package has changed: ask again."); err != nil {
				return err
			}
			return v.note(ctx, t, by, "package.change", "", "The package “%s” on “%s” changed", name, s.name)
		})
		return done, err
	}
	return v.perform(ctx, c, op)
}

// declineFor declines what waits for a package. A co-admin that may not answer one of these requests
// may not do it in this way either.
func (v *Vault) declineFor(ctx context.Context, t *change, by Caller, pack, why string) error {
	if by.Role == vaultgen.RoleCoadmin {
		if err := v.sameKey(ctx, t, by); err != nil {
			return err
		}
		waiting, err := requestsIn(ctx, t, `WHERE r.package_id = ? AND r.status = 'waiting'`, pack)
		if err != nil {
			return err
		}
		for _, r := range waiting {
			if by.Rights.Grant == nil || itsBusiness(by.Rights.Grant, r) != nil {
				return conflict("a request waits for this package, and you may not answer it: it has to be answered first, or offer another package")
			}
		}
	}
	return v.declineWhere(ctx, t, by, why, `package_id = ?`, pack)
}

// RemovePackage no longer offers a package. It takes power away, so nothing has to be confirmed.
func (v *Vault) RemovePackage(ctx context.Context, c Caller, id string) (vaultgen.Done, error) {
	if err := mayOffer(c); err != nil {
		return vaultgen.Done{}, err
	}
	p, err := v.packIn(ctx, v.db, id)
	if err != nil {
		return vaultgen.Done{}, err
	}
	return vaultgen.Done{Id: id}, v.change(ctx, func(t *change) error {
		t.drop("package", id)
		if _, err := t.ExecContext(ctx, `UPDATE packages SET removed_at = ? WHERE id = ?`, ts(v.now()), id); err != nil {
			return err
		}
		if err := v.declineFor(ctx, t, c, id, "The package is no longer offered."); err != nil {
			return err
		}
		return v.note(ctx, t, c, "package.remove", "", "“%s” is no longer offered", p.title)
	})
}
