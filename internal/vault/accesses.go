package vault

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base32"
	"errors"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/vault/driver"
)

// The accesses as people see them: what the file says of each, with what the vault itself knows of
// its account over it, see accounts.go.

type accessRow struct {
	id, requestID, clientID, project, projectName, packageTitle string
	serviceID, service, kind, recipient, offeredBy              string
	rights                                                      driver.Values
	account, state, grantedBy, grantedByKey, created, ends      string
	ended, endedBy, problem, sealed                             sql.NullString
	made                                                        bool   // only the vault itself knows
	rawRights                                                   string // as the file has them
	foreign                                                     bool   // it is not over, and does not count
}

// fields are what was granted, with all of the request that it relies on. They never change.
func (a *accessRow) fields() []string {
	return []string{a.requestID, a.clientID, a.project, a.projectName, a.packageTitle, a.serviceID, a.recipient, a.offeredBy, a.rawRights,
		a.account, a.grantedBy, a.grantedByKey, a.created, a.ends}
}

const accessQuery = `SELECT a.id, a.request_id, r.client_id, r.project, r.project_name, r.package_title, a.service_id, s.name, s.driver, r.recipient, r.offered_by, r.rights,
	a.account, a.state, a.granted_by, a.granted_by_key, a.created_at, a.ends_at, a.ended_at, a.ended_by, a.problem, a.sealed
	FROM accesses a JOIN requests r ON r.id = a.request_id JOIN services s ON s.id = a.service_id `

func scanAccess(rows *sql.Rows) (*accessRow, error) {
	var a accessRow
	if err := rows.Scan(&a.id, &a.requestID, &a.clientID, &a.project, &a.projectName, &a.packageTitle, &a.serviceID, &a.service, &a.kind, &a.recipient, &a.offeredBy, &a.rawRights,
		&a.account, &a.state, &a.grantedBy, &a.grantedByKey, &a.created, &a.ends, &a.ended, &a.endedBy, &a.problem, &a.sealed); err != nil {
		return nil, err
	}
	a.rights = readRights(a.rawRights)
	return &a, nil
}

func (v *Vault) buildAccess(a *accessRow) vaultgen.Access {
	state, gives := vaultgen.AccessState(a.state), v.gives(a.kind, a.rights)
	if a.foreign {
		gives = []string{"Nobody can say: somebody changed this access in the vault's file. It ends in a moment"}
	}
	if !v.isOpen() && state == vaultgen.AccessEnding && a.kind != driver.ByHand && (a.made || a.problem.String == "") {
		a.problem = sql.NullString{String: waitsForOpen, Valid: true}
	}
	return vaultgen.Access{NeedsOwner: !a.foreign && (state == vaultgen.AccessByHand || state == vaultgen.AccessEnding && a.kind == driver.ByHand),
		Id: a.id, RequestId: a.requestID, Project: vaultgen.Project{Handle: a.project, Name: a.projectName}, ServiceName: a.service,
		PackageTitle: a.packageTitle, Gives: gives, GivesSaidBy: saidBy(a.kind, a.offeredBy), Account: a.account, State: state, GrantedBy: a.grantedBy,
		CreatedAt: parseTS(a.created), EndsAt: parseTS(a.ends), EndedAt: timePtr(a.ended), EndedBy: textPtr(a.endedBy), Problem: textPtr(a.problem)}
}

func accessesIn(ctx context.Context, q querier, where string, args ...any) ([]*accessRow, error) {
	rows, err := q.QueryContext(ctx, accessQuery+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*accessRow
	for rows.Next() {
		a, err := scanAccess(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// accesses reads some. Of an account that is not gone, the vault itself says how it is.
func (v *Vault) accesses(ctx context.Context, where string, args ...any) (all []*accessRow, err error) {
	err = v.steady(func() (err error) {
		all, err = accessesIn(ctx, v.db, where, args...)
		v.mu.Lock()
		defer v.mu.Unlock()
		if v.register == nil {
			return err
		}
		for _, a := range all {
			is, ok := v.register.Accounts[a.id]
			if !ok {
				a.foreign = !isOver(a.state)
				continue
			}
			a.foreign = is.open() && v.register.has("access", a.id, a.fields()...) != nil
			a.account, a.kind, a.state, a.made, a.ended = is.Name, is.Kind, string(is.State), is.Made, sql.NullString{}
			a.endedBy, a.problem = sql.NullString{String: is.EndedBy, Valid: true}, sql.NullString{String: is.Problem, Valid: true}
		}
		return err
	})
	return all, err
}

// access finds one that the caller may see: an AIPM server sees only those of its own requests.
func (v *Vault) access(ctx context.Context, c Caller, id string) (*accessRow, error) {
	if c.Role != vaultgen.RoleClient {
		if err := ownerOrCoadmin(c); err != nil {
			return nil, err
		}
	}
	found, err := v.accesses(ctx, `WHERE a.id = ?`, id)
	if err == nil && (len(found) == 0 || c.Role == vaultgen.RoleClient && found[0].clientID != c.ID) {
		err = notFound("there is no such access")
	}
	if err != nil {
		return nil, err
	}
	return found[0], nil
}

// ListAccesses lists the newest accesses first.
func (v *Vault) ListAccesses(ctx context.Context, c Caller, open bool, project string) ([]vaultgen.Access, error) {
	where, args := `WHERE (? = '' OR r.project = ?)`, []any{project, project}
	if open {
		there, err := v.accounts(ctx)
		if err != nil {
			return nil, err
		}
		where, args = where+` AND (a.state NOT IN ('ended', 'failed') OR a.id IN (SELECT value FROM json_each(?)))`, append(args, asJSON(slices.Collect(maps.Keys(there))))
	}
	if c.Role == vaultgen.RoleClient {
		where, args = where+` AND r.client_id = ?`, append(args, c.ID)
	} else if err := ownerOrCoadmin(c); err != nil {
		return nil, err
	}
	rows, err := v.accesses(ctx, where+` ORDER BY a.created_at DESC, a.rowid DESC LIMIT 500`, args...)
	if err != nil {
		return nil, err
	}
	out := []vaultgen.Access{}
	for _, a := range rows {
		one := v.buildAccess(a)
		if c.Role == vaultgen.RoleClient && one.Problem != nil {
			seen := "The vault's page says why." // the words of a service may name its admin's account
			one.Problem = &seen
		}
		out = append(out, one)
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

// begin writes an access down, before anything is made. What it returns is what was confirmed, and make
// works with that: the file is not asked again what was granted, and for whom. Everything that
// allows it is looked at in the same change, so nothing can be taken back in between.
func (v *Vault) begin(ctx context.Context, by Caller, r *requestRow, hours int, allowed func(q querier) error) (*accessRow, error) {
	now := v.now()
	ends := now.Add(time.Duration(hours) * time.Hour)
	a := &accessRow{id: newID("acc"), requestID: r.id, clientID: r.clientID, project: r.project, projectName: r.projectName, packageTitle: r.packageTitle,
		serviceID: r.serviceID, service: r.service, kind: r.kind, recipient: r.recipient, offeredBy: r.offeredBy, rights: r.rights, rawRights: r.rawRights,
		account: accountName(r.projectName), state: string(vaultgen.AccessMaking), grantedBy: by.said(), created: ts(now), ends: ts(ends)}
	if by.Role == vaultgen.RoleCoadmin {
		a.grantedByKey = by.ID
	}
	v.isMaking(a.id, true)
	err := v.change(ctx, func(t *change) error {
		if err := t.open(); err != nil {
			return err
		}
		if v.believed(r) != nil {
			return conflict("this request was answered meanwhile")
		}
		if _, err := v.rightKey(ctx, t, kindClient, r.clientID); err != nil {
			return err
		}
		if err := v.stillOffered(ctx, t, r); err != nil {
			return err
		}
		if err := allowed(t); err != nil {
			return err
		}
		if a.grantedByKey != "" {
			if err := v.mayGrant(ctx, t, by, r, hours); err != nil {
				return err
			}
			t.now.Grants[by.ID] = append(recent(t.now.Grants[by.ID], now), now)
		}
		t.drop("request", r.id)
		t.now.Accounts[a.id] = a.byTheFile()
		if err := t.put("access", a.id, a.fields()...); err != nil {
			return err
		}
		res, err := t.ExecContext(ctx, `UPDATE requests SET status = 'approved', answered_at = ?, answered_by = ? WHERE id = ? AND status = 'waiting'`, a.created, a.grantedBy, r.id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return conflict("this request was answered meanwhile")
		}
		if _, err := t.ExecContext(ctx, `INSERT INTO accesses (id, request_id, service_id, account, state, granted_by, granted_by_key, created_at, ends_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			a.id, a.requestID, a.serviceID, a.account, a.state, a.grantedBy, a.grantedByKey, a.created, a.ends); err != nil {
			return err
		}
		return v.note(ctx, t, by, "access.grant", r.project, "“%s” got “%s” on “%s” for %s", r.projectName, r.packageTitle, r.service, span(hours))
	})
	if err != nil {
		v.isMaking(a.id, false)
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
func (v *Vault) make(ctx context.Context, a *accessRow) error {
	defer v.isMaking(a.id, false)
	ctx = context.WithoutCancel(ctx)
	if a.kind == driver.ByHand {
		return v.change(ctx, func(t *change) error {
			is, ok := t.now.Accounts[a.id]
			if !ok {
				return nil // ended already
			}
			is.State = vaultgen.AccessByHand
			return t.set(ctx, a.id, is)
		})
	}
	sealed, failed := v.create(ctx, a)
	ready := false
	if err := v.change(ctx, func(t *change) error {
		is := t.now.Accounts[a.id] // nobody has forgotten it: that needs an account that is made
		if failed != nil {         // it may be there all the same: a lost answer looks like a failure
			return t.end(ctx, a.id, is, is.EndedBy, problemText(failed))
		}
		is.Made = true
		if ready = is.open(); !ready { // somebody has ended it meanwhile
			return t.set(ctx, a.id, is)
		}
		is.State = vaultgen.AccessActive
		if err := errors.Join(t.keep("sealed", a.id, sealed), t.set(ctx, a.id, is)); err != nil {
			return err
		}
		_, err := t.ExecContext(ctx, `UPDATE accesses SET sealed = ? WHERE id = ?`, sealed, a.id)
		return err
	}); err != nil {
		return err
	}
	if ready {
		return nil
	}
	v.isMaking(a.id, false)
	_ = v.Tick(ctx)
	if failed != nil {
		return fail(502, "service", "%s did not make the account: %s", a.service, problemText(failed))
	}
	return conflict("this access was ended while its account was being made")
}

// create asks the driver for the account and seals its login for whoever asked.
func (v *Vault) create(ctx context.Context, a *accessRow) (string, error) {
	d, t, err := v.wayTo(a.serviceID)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, driverTime)
	defer cancel()
	login, err := d.Create(ctx, t, a.account, a.rights, parseTS(a.ends))
	if err != nil {
		return "", err
	}
	return sealFor(a.recipient, login)
}

func problemText(err error) string {
	text := driver.OneLine(err.Error())
	if len(text) > 300 {
		text = strings.ToValidUTF8(text[:300], "") + "…"
	}
	return text
}

// EndAccess ends one now. Whoever may see it may end it: that takes power away.
func (v *Vault) EndAccess(ctx context.Context, c Caller, id string) (vaultgen.Access, error) {
	a, err := v.access(ctx, c, id)
	if err != nil {
		return vaultgen.Access{}, err
	}
	if _, err := v.endWhere(ctx, c, func(one string, _ account) bool { return one == id }); err != nil {
		return vaultgen.Access{}, err
	}
	if a, err = v.access(ctx, c, id); err != nil {
		return vaultgen.Access{}, err
	}
	return v.buildAccess(a), nil
}

// EndAccesses ends many at once.
func (v *Vault) EndAccesses(ctx context.Context, c Caller, in vaultgen.EndMany) (vaultgen.Ended, error) {
	if err := ownerOrCoadmin(c); err != nil {
		return vaultgen.Ended{}, err
	}
	n, wanted := 0, func(string, account) bool { return true }
	if deref(in.All, false) {
		n++
	}
	for _, one := range []struct {
		value *string
		of    func(a account) string
	}{
		{in.Project, func(a account) string { return a.Project }},
		{in.Service, func(a account) string { return a.Service }},
		{in.Coadmin, func(a account) string { return a.Coadmin }},
	} {
		if value := deref(one.value, ""); value != "" {
			n, wanted = n+1, func(_ string, a account) bool { return one.of(a) == value }
		}
	}
	if n != 1 {
		return vaultgen.Ended{}, invalid("say what should end: a project, a service, what a co-admin granted, or all")
	}
	n, err := v.endWhere(ctx, c, wanted)
	return vaultgen.Ended{Count: n}, err
}

// endWhere ends open accesses and removes their accounts at once, as far as that works now.
func (v *Vault) endWhere(ctx context.Context, by Caller, wanted func(id string, a account) bool) (int, error) {
	n := 0
	err := v.change(ctx, func(t *change) error {
		all, err := t.accounts(ctx)
		if err != nil {
			return err
		}
		for id, a := range all {
			if !a.open() || !wanted(id, a) {
				continue
			}
			if err := t.end(ctx, id, a, by.said(), ""); err != nil {
				return err
			}
			n++
		}
		return nil
	})
	if err != nil || n == 0 {
		return 0, err
	}
	return n, v.clean(ctx, true)
}

// CollectLogin gives the sealed login to the AIPM server that passed the request on.
func (v *Vault) CollectLogin(ctx context.Context, c Caller, id string) (vaultgen.SealedLogin, error) {
	if c.Role != vaultgen.RoleClient {
		return vaultgen.SealedLogin{}, denied("only the program that asked can open this login, and it collects it through its AIPM server")
	}
	a, err := v.access(ctx, c, id)
	if err != nil {
		return vaultgen.SealedLogin{}, err
	}
	switch vaultgen.AccessState(a.state) {
	case vaultgen.AccessActive:
		if err := v.valid("sealed", a.id, a.sealed.String); errors.Is(err, errLocked) {
			return vaultgen.SealedLogin{}, err // nobody can say yet whether it leads to the right place
		} else if a.foreign || err != nil {
			break // it ends in a moment, or has ended
		}
		if v.now().Before(parseTS(a.ends)) {
			return vaultgen.SealedLogin{Sealed: a.sealed.String}, nil
		}
	case vaultgen.AccessMaking, vaultgen.AccessByHand:
		return vaultgen.SealedLogin{}, fail(409, "not_ready", "the account is not ready yet")
	}
	return vaultgen.SealedLogin{}, fail(409, "ended", "this access has ended")
}

// ownerWhoOpened is for the word of the owner that needs no passkey. Before the vault was opened it
// cannot tell the owner from somebody who wrote a passkey of their own into its file. Such a browser
// is signed out then, also when it called before that and is slow.
func (v *Vault) ownerWhoOpened(c Caller) error {
	if err := onlyOwner(c); err != nil {
		return err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.key == nil {
		return errLocked
	}
	for _, b := range v.browsers {
		if b.id == c.browser {
			return nil
		}
	}
	return denied("this browser is not signed in any more")
}

// EnterLogin takes the login of an account that the owner made by hand.
func (v *Vault) EnterLogin(ctx context.Context, c Caller, id string, login vaultgen.Values) (vaultgen.Access, error) {
	none := vaultgen.Access{}
	if err := v.ownerWhoOpened(c); err != nil {
		return none, err
	}
	a, err := v.access(ctx, c, id)
	if err != nil {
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
	// The owner types this for the program that asked, so all of it has to be as it was granted.
	if a.foreign {
		return none, conflict("somebody changed this access in the vault's file: end it, and let the project ask again")
	}
	sealed, err := sealFor(a.recipient, clean)
	if err != nil {
		return none, err
	}
	if err := v.change(ctx, func(t *change) error {
		if err := t.open(); err != nil {
			return err
		}
		is, ok := t.now.Accounts[id]
		if !ok || is.State != vaultgen.AccessByHand {
			return conflict("this access does not wait for a login")
		}
		is.State, is.Made = vaultgen.AccessActive, true
		if err := errors.Join(t.put("sealed", id, sealed), t.set(ctx, id, is)); err != nil {
			return err
		}
		if _, err := t.ExecContext(ctx, `UPDATE accesses SET sealed = ? WHERE id = ?`, sealed, id); err != nil {
			return err
		}
		return v.note(ctx, t, c, "access.by_hand", a.project, "The account of “%s” on “%s” was made by hand", a.projectName, a.service)
	}); err != nil {
		return none, err
	}
	if a, err = v.access(ctx, c, id); err != nil {
		return none, err
	}
	return v.buildAccess(a), nil
}

// MarkRemoved takes the owner's word that an account made by hand is gone.
func (v *Vault) MarkRemoved(ctx context.Context, c Caller, id string) (vaultgen.Access, error) {
	none := vaultgen.Access{}
	if err := v.ownerWhoOpened(c); err != nil {
		return none, err
	}
	a, err := v.access(ctx, c, id)
	if err != nil {
		return none, err
	}
	if a.kind != driver.ByHand || a.state != string(vaultgen.AccessEnding) {
		return none, conflict("only an account that was made by hand, and whose access has ended, is removed by hand")
	}
	if err := v.gone(ctx, id, c); err != nil {
		return none, err
	}
	if a, err = v.access(ctx, c, id); err != nil {
		return none, err
	}
	return v.buildAccess(a), nil
}
