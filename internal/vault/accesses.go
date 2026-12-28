package vault

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base32"
	"errors"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/vault/driver"
)

// An access is written down before its account is made and marked as ended only after its account
// was seen to be gone. So whatever happens in between, a crash or a service that is down, the vault
// knows of every account that may exist and keeps trying to remove it.

type accessRow struct {
	id, requestID, clientID, project, projectName, packageTitle string
	serviceID, service, kind, recipient, offeredBy              string
	rights                                                      driver.Values
	account, state, grantedBy, grantedByKey, created, ends      string
	ended, endedBy, problem, sealed                             sql.NullString
	made                                                        bool
	tries                                                       int
	nextTry                                                     string
	rawRights                                                   string // as the file has them
	foreign                                                     bool   // it is open, and does not count
}

// fields are what was granted, with all of the request that it relies on. They never change.
func (a *accessRow) fields() []string {
	return []string{a.requestID, a.clientID, a.project, a.projectName, a.packageTitle, a.serviceID, a.recipient, a.offeredBy, a.rawRights,
		a.account, a.grantedBy, a.grantedByKey, a.created, a.ends}
}

// open says whether an access has not begun to end. Only then it is in the register.
func (a *accessRow) open() bool {
	switch vaultgen.AccessState(a.state) {
	case vaultgen.AccessMaking, vaultgen.AccessByHand, vaultgen.AccessActive:
		return true
	}
	return false
}

const accessQuery = `SELECT a.id, a.request_id, r.client_id, r.project, r.project_name, r.package_title, a.service_id, s.name, s.driver, r.recipient, r.offered_by, r.rights,
	a.account, a.state, a.granted_by, a.granted_by_key, a.created_at, a.ends_at, a.ended_at, a.ended_by, a.problem, a.sealed, a.made, a.tries, a.next_try
	FROM accesses a JOIN requests r ON r.id = a.request_id JOIN services s ON s.id = a.service_id `

func scanAccess(rows *sql.Rows) (*accessRow, error) {
	var a accessRow
	if err := rows.Scan(&a.id, &a.requestID, &a.clientID, &a.project, &a.projectName, &a.packageTitle, &a.serviceID, &a.service, &a.kind, &a.recipient, &a.offeredBy, &a.rawRights,
		&a.account, &a.state, &a.grantedBy, &a.grantedByKey, &a.created, &a.ends, &a.ended, &a.endedBy, &a.problem, &a.sealed, &a.made, &a.tries, &a.nextTry); err != nil {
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
	return vaultgen.Access{NeedsOwner: state == vaultgen.AccessByHand || state == vaultgen.AccessEnding && a.kind == driver.ByHand,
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

// accesses reads some and marks those that are open and do not count.
func (v *Vault) accesses(ctx context.Context, where string, args ...any) (all []*accessRow, err error) {
	err = v.steady(func() (err error) {
		all, err = accessesIn(ctx, v.db, where, args...)
		for _, a := range all {
			a.foreign = a.open() && errors.Is(v.valid("access", a.id, a.fields()...), errForeign)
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
		where += ` AND a.state NOT IN ('ended', 'failed')`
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

// begin writes an access down, before anything is made. The limits of a co-admin are checked here,
// one grant after the other. What it returns is what was confirmed, and make works with that: the
// file is not asked again what was granted, and for whom.
func (v *Vault) begin(ctx context.Context, by Caller, r *requestRow, hours int, allowed func() error) (*accessRow, error) {
	v.granting.Lock()
	defer v.granting.Unlock()
	if err := allowed(); err != nil {
		return nil, err
	}
	now := v.now()
	a := &accessRow{id: newID("acc"), requestID: r.id, clientID: r.clientID, project: r.project, projectName: r.projectName, packageTitle: r.packageTitle,
		serviceID: r.serviceID, service: r.service, kind: r.kind, recipient: r.recipient, offeredBy: r.offeredBy, rights: r.rights, rawRights: r.rawRights,
		account: accountName(r.projectName), state: string(vaultgen.AccessMaking), grantedBy: by.said(), created: ts(now), ends: ts(now.Add(time.Duration(hours) * time.Hour))}
	if by.Role == vaultgen.RoleCoadmin {
		if err := v.mayGrant(ctx, by, r, hours); err != nil {
			return nil, err
		}
		a.grantedByKey = by.ID
	}
	v.isMaking(a.id, true)
	err := v.change(ctx, func(t *change) error {
		if _, err := v.rightKey(ctx, t, kindClient, r.clientID); err != nil { // it may be gone by now
			return err
		}
		if v.believed(r) != nil {
			return conflict("this request was answered meanwhile")
		}
		t.drop("request", r.id)
		if err := errors.Join(t.put("access", a.id, a.fields()...), t.put("account", a.id, a.fields()...)); err != nil {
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
	} else if a.grantedByKey != "" {
		v.countGrant(a.grantedByKey)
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
		_, err := v.db.ExecContext(ctx, `UPDATE accesses SET state = 'by_hand' WHERE id = ? AND state = 'making'`, a.id)
		return err
	}
	sealed, failed := v.create(ctx, a)
	if failed == nil {
		ready := false
		if err := v.change(ctx, func(t *change) error {
			if v.valid("access", a.id, a.fields()...) == nil { // nobody has ended it meanwhile
				res, err := t.ExecContext(ctx, `UPDATE accesses SET state = 'active', made = 1, sealed = ? WHERE id = ? AND state = 'making'`, sealed, a.id)
				if err != nil {
					return err
				}
				if n, _ := res.RowsAffected(); n == 1 {
					ready = true
					return t.keep("sealed", a.id, sealed)
				}
			}
			_, err := t.ending(ctx, `UPDATE accesses SET state = 'ending', made = 1, next_try = '' WHERE id = ? AND state IN ('making', 'ending') RETURNING id, state`, a.id)
			return errors.Join(err, t.keep("account", a.id, a.fields()...)) // it is there now, whatever was said meanwhile
		}); err != nil {
			return err
		}
		if ready {
			return nil
		}
		failed = conflict("this access was ended while its account was being made")
	} else {
		// It may be there all the same: a lost answer looks like a failure.
		if err := v.change(ctx, func(t *change) error {
			_, err := t.ending(ctx, `UPDATE accesses SET state = 'ending', problem = ?, next_try = '' WHERE id = ? AND state IN ('making', 'ending') RETURNING id, state`, problemText(failed), a.id)
			return err
		}); err != nil {
			return err
		}
		failed = fail(502, "service", "%s did not make the account: %s", a.service, problemText(failed))
	}
	v.isMaking(a.id, false)
	_ = v.Tick(ctx)
	return failed
}

// create asks the driver for the account and seals its login for whoever asked.
func (v *Vault) create(ctx context.Context, a *accessRow) (string, error) {
	s, err := v.service(ctx, a.serviceID)
	if err != nil {
		return "", err
	}
	d, err := v.driver(s.kind)
	if err != nil {
		return "", err
	}
	t, err := v.target(s)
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

const (
	removeByHand = "Remove this account by hand, then say so here."
	waitsForOpen = "The vault is locked. The account is removed when it is open again."
)

// Tick ends what has run out and removes the accounts of what has ended. It runs every few seconds.
func (v *Vault) Tick(ctx context.Context) error { return v.clean(ctx, false) }

// clean has the accounts of what has ended removed, at all services at the same time: one that does
// not answer delays only its own. It waits a moment for the result, and what takes longer goes on
// without it. With queue it also waits for a service at which an earlier round is still at work.
func (v *Vault) clean(ctx context.Context, queue bool) error {
	services, err := v.runOut(ctx)
	if err != nil {
		return err
	}
	ctx = context.WithoutCancel(ctx)
	done := make(chan error, len(services))
	for _, id := range services {
		turn := v.turnAt(id)
		if !queue && !turn.TryLock() {
			done <- nil
			continue
		}
		go func() {
			if queue {
				turn.Lock()
			}
			err := v.removeAt(ctx, id)
			turn.Unlock() // first, so that whoever waits for the result can begin the next round
			done <- err
		}()
	}
	enough := time.After(v.patience)
	for range services {
		select {
		case one := <-done:
			err = errors.Join(err, one)
		case <-enough:
			return err
		}
	}
	return err
}

// turnAt gives the lock of a service: one round at a time works on its accounts.
func (v *Vault) turnAt(service string) *sync.Mutex {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.turns[service] == nil {
		v.turns[service] = &sync.Mutex{}
	}
	return v.turns[service]
}

// runOut ends what has run out, and names the services with accounts to remove.
func (v *Vault) runOut(ctx context.Context) ([]string, error) {
	now := ts(v.now())
	if err := v.change(ctx, func(t *change) error {
		// An account that nobody entered a login for was never made, as far as the vault knows.
		if _, err := t.ending(ctx, `UPDATE accesses SET state = 'ended', ended_at = ?, ended_by = 'time' WHERE state = 'by_hand' AND ends_at <= ? RETURNING id, state`, now, now); err != nil {
			return err
		}
		if _, err := t.ending(ctx, `UPDATE accesses SET state = 'ending', ended_by = 'time', sealed = NULL WHERE state = 'active' AND ends_at <= ? RETURNING id, state`, now); err != nil {
			return err
		}
		all, err := accessesIn(ctx, t, `WHERE a.state IN ('making', 'by_hand', 'active', 'ending')`)
		if err != nil {
			return err
		}
		seen := map[string]bool{}
		for _, a := range all {
			if seen[a.id] = true; !a.open() {
				continue
			}
			if errors.Is(v.valid("access", a.id, a.fields()...), errForeign) {
				if _, err := endIn(ctx, t, now, "the vault", `a.id = ?`, a.id); err != nil {
					return err
				}
				if err := v.note(ctx, t, Caller{}, "vault.foreign", a.project, "Somebody changed the access of “%s” to “%s” in the vault's file, so it ends", a.projectName, a.service); err != nil {
					return err
				}
			} else if a.state == string(vaultgen.AccessMaking) && !v.makes(a.id) {
				// Being made, but not by this process: it stopped in the middle.
				if _, err := t.ending(ctx, `UPDATE accesses SET state = 'ending', problem = 'The vault stopped while it made this account.', next_try = '' WHERE id = ? RETURNING id, state`, a.id); err != nil {
					return err
				}
			}
		}
		for _, id := range v.accounts() {
			if !seen[id] && !t.out[entryOf("account", id)] {
				if err := v.bringBack(ctx, t, id); err != nil {
					return err
				}
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	rows, err := v.db.QueryContext(ctx, `SELECT DISTINCT service_id FROM accesses WHERE state = 'ending' AND next_try <= ?`, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// bringBack is for an access that is over in the file, or not there any more, and whose account the
// vault has not removed. As long as the file still says which account that is, it is removed now.
func (v *Vault) bringBack(ctx context.Context, t *change, id string) error {
	found, err := accessesIn(ctx, t, `WHERE a.id = ?`, id)
	if err != nil {
		return err
	}
	if len(found) == 0 || v.valid("account", id, found[0].fields()...) != nil {
		t.drop("account", id)
		return v.note(ctx, t, Caller{}, "vault.foreign", "", "An access is missing in the vault's file: somebody removed or changed it there. Its account may be left. The check of a service shows it")
	}
	a := found[0]
	if _, err := t.ending(ctx, `UPDATE accesses SET state = 'ending', made = 1, sealed = NULL, ended_at = NULL, next_try = '' WHERE id = ? RETURNING id, state`, id); err != nil {
		return err
	}
	return v.note(ctx, t, Caller{}, "vault.foreign", a.project, "The vault's file said that the access of “%s” to “%s” is over, and the vault had not ended it. It ends now", a.projectName, a.service)
}

// removeAt removes the accounts of what has ended at one service. When it does not answer, the rest
// is left for the next round.
func (v *Vault) removeAt(ctx context.Context, service string) error {
	all, err := accessesIn(ctx, v.db, `WHERE a.state = 'ending' AND a.service_id = ? AND a.next_try <= ? ORDER BY a.tries, a.ends_at, a.rowid`, service, ts(v.now()))
	if err != nil {
		return err
	}
	for _, a := range all {
		if v.makes(a.id) {
			continue // make has it removed, as soon as it knows more
		}
		if answers, err := v.remove(ctx, a); err != nil || !answers {
			return err
		}
	}
	return nil
}

// remove removes the account of one access and says so only when it is gone. It returns whether the
// service answers.
func (v *Vault) remove(ctx context.Context, a *accessRow) (bool, error) {
	say := func(problem string, next time.Time, tries int) (bool, error) {
		_, err := v.db.ExecContext(ctx, `UPDATE accesses SET problem = ?, next_try = ?, tries = ? WHERE id = ? AND state = 'ending'`, problem, ts(next), tries, a.id)
		return true, err
	}
	if a.kind == driver.ByHand {
		return say(removeByHand, v.now().Add(time.Hour), a.tries)
	}
	why := v.end(ctx, a)
	if errors.Is(why, errLocked) {
		if !a.made && a.problem.String != "" {
			return true, nil // why it failed is worth more than that the vault is locked
		}
		return say(waitsForOpen, v.now(), a.tries)
	}
	if why != nil {
		wait := min(15*time.Second<<min(a.tries, 6), 10*time.Minute)
		problem := problemText(why)
		if !a.made && a.tries == 0 && a.problem.String != "" {
			problem = a.problem.String + " It is not known yet whether an account is there: " + problem
		} else if !a.made && a.tries > 0 {
			problem = a.problem.String
		}
		_, err := say(problem, v.now().Add(wait), a.tries+1)
		return !errors.Is(why, driver.ErrNoAnswer), err
	}
	return true, v.gone(ctx, a, Caller{})
}

// gone writes down that the account of an access is removed.
func (v *Vault) gone(ctx context.Context, a *accessRow, by Caller) error {
	return v.change(ctx, func(t *change) error {
		t.drop("account", a.id)
		if v.has("account", a.id) && errors.Is(v.valid("account", a.id, a.fields()...), errForeign) {
			problem := "Somebody changed this access in the vault's file, so another account may be left. The check of the service shows it."
			if _, err := t.ExecContext(ctx, `UPDATE accesses SET state = 'ended', problem = ?, ended_at = ?, sealed = NULL WHERE id = ?`, problem, ts(v.now()), a.id); err != nil {
				return err
			}
			return v.note(ctx, t, by, "vault.foreign", a.project, "The access of “%s” to “%s” ended. Somebody had changed it in the vault's file, so another account may be left. The check of the service shows it", a.projectName, a.service)
		}
		state, problem := "ended", any(nil)
		if !a.made {
			state, problem = "failed", a.problem
		}
		if _, err := t.ExecContext(ctx, `UPDATE accesses SET state = ?, problem = ?, ended_at = ?, sealed = NULL WHERE id = ?`, state, problem, ts(v.now()), a.id); err != nil {
			return err
		}
		if !a.made {
			return v.note(ctx, t, by, "access.failed", a.project, "The account of “%s” on “%s” could not be made, and nothing is left of it", a.projectName, a.service)
		}
		why := "ended by " + a.endedBy.String
		if a.endedBy.String == "time" || a.endedBy.String == "" {
			why = "its time was up"
		}
		return v.note(ctx, t, by, "access.end", a.project, "The access of “%s” to “%s” ended: %s. Its account %s is gone", a.projectName, a.service, why, a.account)
	})
}

func (v *Vault) end(ctx context.Context, a *accessRow) error {
	var s *serviceRow
	err := v.steady(func() (err error) {
		if s, err = v.anyService(ctx, a.serviceID); err == nil {
			err = v.valid("login", s.id, s.way()...)
		}
		return err
	})
	if errors.Is(err, errForeign) {
		return conflict("somebody changed the admin login of “%s” in the vault's file, and the vault does not use that one. Remove the account there yourself, then the service here", s.name)
	} else if err != nil {
		return err
	}
	d, err := v.driver(s.kind)
	if err != nil {
		return err
	}
	t, err := v.target(s)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), driverTime)
	defer cancel()
	return d.End(ctx, t, a.account, a.rights)
}

// EndAccess ends one now. Whoever may see it may end it: that takes power away.
func (v *Vault) EndAccess(ctx context.Context, c Caller, id string) (vaultgen.Access, error) {
	a, err := v.access(ctx, c, id)
	if err != nil {
		return vaultgen.Access{}, err
	}
	if _, err := v.endWhere(ctx, c, `a.id = ?`, a.id); err != nil {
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
	var where []string
	var args []any
	for column, value := range map[string]*string{`r.project = ?`: in.Project, `a.service_id = ?`: in.Service, `a.granted_by_key = ?`: in.Coadmin} {
		if value != nil && *value != "" {
			where, args = append(where, column), append(args, *value)
		}
	}
	if deref(in.All, false) {
		where = append(where, `1 = 1`)
	}
	if len(where) != 1 {
		return vaultgen.Ended{}, invalid("say what should end: a project, a service, what a co-admin granted, or all")
	}
	n, err := v.endWhere(ctx, c, where[0], args...)
	return vaultgen.Ended{Count: n}, err
}

// endWhere marks accesses as ending and removes their accounts at once, as far as that works now.
func (v *Vault) endWhere(ctx context.Context, by Caller, where string, args ...any) (int, error) {
	n := 0
	err := v.change(ctx, func(t *change) (err error) {
		n, err = endIn(ctx, t, ts(v.now()), by.said(), where, args...)
		return err
	})
	if err != nil || n == 0 {
		return 0, err
	}
	return n, v.clean(ctx, true)
}

// endIn marks open accesses as ending. An account by hand that has no login yet was never made, as
// far as the vault knows.
func endIn(ctx context.Context, t *change, now, by, where string, args ...any) (int, error) {
	return t.ending(ctx, `UPDATE accesses SET
		state = CASE state WHEN 'by_hand' THEN 'ended' ELSE 'ending' END,
		ended_at = CASE state WHEN 'by_hand' THEN ? END, ended_by = ?, sealed = NULL, next_try = ''
		WHERE state IN ('making', 'by_hand', 'active') AND id IN (SELECT a.id FROM accesses a JOIN requests r ON r.id = a.request_id WHERE `+where+`) RETURNING id, state`,
		append([]any{now, by}, args...)...)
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
		if v.valid("access", a.id, a.fields()...) != nil {
			return conflict("this access does not wait for a login")
		}
		if err := t.put("sealed", a.id, sealed); err != nil {
			return err
		}
		res, err := t.ExecContext(ctx, `UPDATE accesses SET state = 'active', made = 1, sealed = ? WHERE id = ? AND state = 'by_hand'`, sealed, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return conflict("this access does not wait for a login")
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
	if err := v.gone(ctx, a, c); err != nil {
		return none, err
	}
	if a, err = v.access(ctx, c, id); err != nil {
		return none, err
	}
	return v.buildAccess(a), nil
}
