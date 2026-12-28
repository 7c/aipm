package vault

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base32"
	"encoding/json"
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
	account, state, grantedBy, created, ends                    string
	ended, endedBy, problem, sealed                             sql.NullString
	made                                                        bool
	tries                                                       int
	nextTry                                                     string
}

const accessQuery = `SELECT a.id, a.request_id, r.client_id, r.project, r.project_name, r.package_title, a.service_id, s.name, s.driver, r.recipient, r.offered_by, r.rights,
	a.account, a.state, a.granted_by, a.created_at, a.ends_at, a.ended_at, a.ended_by, a.problem, a.sealed, a.made, a.tries, a.next_try
	FROM accesses a JOIN requests r ON r.id = a.request_id JOIN services s ON s.id = a.service_id `

func scanAccess(sc interface{ Scan(...any) error }) (*accessRow, error) {
	var a accessRow
	var rights string
	if err := sc.Scan(&a.id, &a.requestID, &a.clientID, &a.project, &a.projectName, &a.packageTitle, &a.serviceID, &a.service, &a.kind, &a.recipient, &a.offeredBy, &rights,
		&a.account, &a.state, &a.grantedBy, &a.created, &a.ends, &a.ended, &a.endedBy, &a.problem, &a.sealed, &a.made, &a.tries, &a.nextTry); err != nil {
		return nil, err
	}
	return &a, json.Unmarshal([]byte(rights), &a.rights)
}

func (v *Vault) buildAccess(a *accessRow) vaultgen.Access {
	state := vaultgen.AccessState(a.state)
	return vaultgen.Access{NeedsOwner: state == vaultgen.AccessByHand || state == vaultgen.AccessEnding && a.kind == driver.ByHand,
		Id: a.id, RequestId: a.requestID, Project: vaultgen.Project{Handle: a.project, Name: a.projectName}, ServiceName: a.service,
		PackageTitle: a.packageTitle, Gives: v.gives(a.kind, a.rights), GivesSaidBy: saidBy(a.kind, a.offeredBy), Account: a.account, State: state, GrantedBy: a.grantedBy,
		CreatedAt: parseTS(a.created), EndsAt: parseTS(a.ends), EndedAt: timePtr(a.ended), EndedBy: textPtr(a.endedBy), Problem: textPtr(a.problem)}
}

func (v *Vault) accessesWhere(ctx context.Context, where string, args ...any) ([]*accessRow, error) {
	rows, err := v.db.QueryContext(ctx, accessQuery+where, args...)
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

// access finds one that the caller may see: an AIPM server sees only those of its own requests.
func (v *Vault) access(ctx context.Context, c Caller, id string) (*accessRow, error) {
	if c.Role != vaultgen.RoleClient {
		if err := ownerOrCoadmin(c); err != nil {
			return nil, err
		}
	}
	a, err := scanAccess(v.db.QueryRowContext(ctx, accessQuery+`WHERE a.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) || err == nil && c.Role == vaultgen.RoleClient && a.clientID != c.ID {
		return nil, notFound("there is no such access")
	}
	return a, err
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
	rows, err := v.accessesWhere(ctx, where+` ORDER BY a.created_at DESC, a.rowid DESC LIMIT 500`, args...)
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
// one grant after the other.
func (v *Vault) begin(ctx context.Context, by Caller, r *requestRow, hours int, allowed func() error) (string, error) {
	v.granting.Lock()
	defer v.granting.Unlock()
	if err := allowed(); err != nil {
		return "", err
	}
	byKey := ""
	if by.Role == vaultgen.RoleCoadmin {
		if err := v.mayGrant(ctx, by, r, hours); err != nil {
			return "", err
		}
		byKey = by.ID
	}
	id, now := newID("acc"), v.now()
	err := v.tx(ctx, func(t *sql.Tx) error {
		res, err := t.ExecContext(ctx, `UPDATE requests SET status = 'approved', answered_at = ?, answered_by = ? WHERE id = ? AND status = 'waiting'`, ts(now), by.said(), r.id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return conflict("this request was answered meanwhile")
		}
		if _, err := t.ExecContext(ctx, `INSERT INTO accesses (id, request_id, service_id, account, state, granted_by, granted_by_key, created_at, ends_at) VALUES (?, ?, ?, ?, 'making', ?, ?, ?, ?)`,
			id, r.id, r.serviceID, accountName(r.projectName), by.said(), byKey, ts(now), ts(now.Add(time.Duration(hours)*time.Hour))); err != nil {
			return err
		}
		return v.note(ctx, t, by, "access.grant", r.project, "“%s” got “%s” on “%s” for %s", r.projectName, r.packageTitle, r.service, span(hours))
	})
	return id, err
}

// make makes the account of an access that was written down. It goes on when the caller hangs up:
// half an account would be worse than one that nobody waits for.
func (v *Vault) make(ctx context.Context, id string) error {
	v.mu.Lock()
	v.making[id] = true
	v.mu.Unlock()
	defer func() {
		v.mu.Lock()
		delete(v.making, id)
		v.mu.Unlock()
	}()
	ctx = context.WithoutCancel(ctx)
	rows, err := v.accessesWhere(ctx, `WHERE a.id = ?`, id)
	if err != nil || len(rows) != 1 {
		return errors.Join(err, notFound("there is no such access"))
	}
	a := rows[0]
	if a.kind == driver.ByHand {
		_, err := v.db.ExecContext(ctx, `UPDATE accesses SET state = 'by_hand' WHERE id = ? AND state = 'making'`, id)
		return err
	}
	sealed, err := v.create(ctx, a)
	if err != nil {
		if _, e := v.db.ExecContext(ctx, `UPDATE accesses SET state = 'ending', problem = ?, next_try = '' WHERE id = ? AND state = 'making'`, problemText(err), id); e != nil {
			return e
		}
		_ = v.Tick(ctx) // it may be there all the same: a lost answer looks like a failure
		return fail(502, "service", "%s did not make the account: %s", a.service, problemText(err))
	}
	res, err := v.db.ExecContext(ctx, `UPDATE accesses SET state = 'active', made = 1, sealed = ? WHERE id = ? AND state = 'making'`, sealed, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		// It was ended while the account was being made, perhaps before the account was there.
		if _, err := v.db.ExecContext(ctx, `UPDATE accesses SET state = 'ending', made = 1, ended_at = NULL, next_try = '' WHERE id = ?`, id); err != nil {
			return err
		}
		_ = v.Tick(ctx)
		return conflict("this access was ended while its account was being made")
	}
	return nil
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
	login, err := d.Create(ctx, t, a.account, a.rights)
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
			defer turn.Unlock()
			done <- v.removeAt(ctx, id)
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
	// An account that nobody entered a login for was never made, as far as the vault knows.
	if _, err := v.db.ExecContext(ctx, `UPDATE accesses SET state = 'ended', ended_at = ?, ended_by = 'time' WHERE state = 'by_hand' AND ends_at <= ?`, now, now); err != nil {
		return nil, err
	}
	if _, err := v.db.ExecContext(ctx, `UPDATE accesses SET state = 'ending', ended_by = 'time', sealed = NULL WHERE state = 'active' AND ends_at <= ?`, now); err != nil {
		return nil, err
	}
	// Being made, but not by this process: it stopped in the middle.
	making, err := v.accessesWhere(ctx, `WHERE a.state = 'making'`)
	if err != nil {
		return nil, err
	}
	for _, a := range making {
		v.mu.Lock()
		mine := v.making[a.id]
		v.mu.Unlock()
		if !mine {
			if _, err := v.db.ExecContext(ctx, `UPDATE accesses SET state = 'ending', problem = 'The vault stopped while it made this account.', next_try = '' WHERE id = ? AND state = 'making'`, a.id); err != nil {
				return nil, err
			}
		}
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

// removeAt removes the accounts of what has ended at one service. When it does not answer, the rest
// is left for the next round.
func (v *Vault) removeAt(ctx context.Context, service string) error {
	all, err := v.accessesWhere(ctx, `WHERE a.state = 'ending' AND a.service_id = ? AND a.next_try <= ? ORDER BY a.tries, a.ends_at, a.rowid`, service, ts(v.now()))
	if err != nil {
		return err
	}
	for _, a := range all {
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
	return v.tx(ctx, func(t *sql.Tx) error {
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
	s, err := v.anyService(ctx, a.serviceID)
	if err != nil {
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
	res, err := v.db.ExecContext(ctx, `UPDATE accesses SET
		state = CASE state WHEN 'by_hand' THEN 'ended' ELSE 'ending' END,
		ended_at = CASE state WHEN 'by_hand' THEN ? END, ended_by = ?, sealed = NULL, next_try = ''
		WHERE state IN ('making', 'by_hand', 'active') AND id IN (SELECT a.id FROM accesses a JOIN requests r ON r.id = a.request_id WHERE `+where+`)`,
		append([]any{ts(v.now()), by.said()}, args...)...)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return 0, nil
	}
	return int(n), v.clean(ctx, true)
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
		if v.now().Before(parseTS(a.ends)) {
			return vaultgen.SealedLogin{Sealed: a.sealed.String}, nil
		}
	case vaultgen.AccessMaking, vaultgen.AccessByHand:
		return vaultgen.SealedLogin{}, fail(409, "not_ready", "the account is not ready yet")
	}
	return vaultgen.SealedLogin{}, fail(409, "ended", "this access has ended")
}

// ownerWhoOpened is for the word of the owner that needs no passkey. While the vault is locked it
// cannot tell the owner from somebody who wrote a passkey of their own into its file.
func (v *Vault) ownerWhoOpened(c Caller) error {
	if err := onlyOwner(c); err != nil {
		return err
	}
	_, err := v.dataKey()
	return err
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
	sealed, err := sealFor(a.recipient, clean)
	if err != nil {
		return none, err
	}
	if err := v.tx(ctx, func(t *sql.Tx) error {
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
