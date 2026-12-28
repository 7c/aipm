package vault

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/vault/driver"
)

// An account at a service is written down before it is made, and forgotten only after somebody saw
// that it is gone. So whatever happens in between, a crash or a service that is down, the vault knows
// of every account that may exist and keeps trying to remove it.
//
// The list of them is in the register: what is removed, where and when comes from there and never
// from the file. The file's table of accesses shows it to people, and keeps what is over. Whoever
// changes an access there only has it ended.

// account is one that the vault made, or may have made, or that the owner made for it.
type account struct {
	Name        string               `json:"name"` // at the service
	Service     string               `json:"service"`
	Kind        string               `json:"kind"` // of the service
	Client      string               `json:"client"`
	Project     string               `json:"project"`
	ProjectName string               `json:"project_name"`
	Coadmin     string               `json:"coadmin,omitempty"` // whose grant it was, if not the owner's
	Rights      string               `json:"rights"`
	Ends        time.Time            `json:"ends"`
	State       vaultgen.AccessState `json:"state"`
	Made        bool                 `json:"made"` // it is there for certain; else a failure left that open
	EndedBy     string               `json:"ended_by,omitempty"`
	Problem     string               `json:"problem,omitempty"`
	Missing     bool                 `json:"missing,omitempty"` // the log says that the file has lost it
	Tries       int                  `json:"tries,omitempty"`
	NextTry     time.Time            `json:"next_try,omitzero"`
}

// open says whether an access has not begun to end.
func (a account) open() bool {
	return a.State == vaultgen.AccessMaking || a.State == vaultgen.AccessByHand || a.State == vaultgen.AccessActive
}

func isOver(state string) bool {
	return state == string(vaultgen.AccessEnded) || state == string(vaultgen.AccessFailed)
}

// byTheFile is what the file says of an account. It counts only until the vault was opened: then the
// register says which accounts there are.
func (a *accessRow) byTheFile() account {
	return account{Name: a.account, Service: a.serviceID, Kind: a.kind, Client: a.clientID, Project: a.project, ProjectName: a.projectName, Coadmin: a.grantedByKey,
		Rights: a.rawRights, Ends: parseTS(a.ends), State: vaultgen.AccessState(a.state), EndedBy: a.endedBy.String, Problem: a.problem.String}
}

func accountsInFile(ctx context.Context, q querier) (map[string]account, error) {
	rows, err := accessesIn(ctx, q, `WHERE a.state NOT IN ('ended', 'failed')`)
	out := map[string]account{}
	for _, a := range rows {
		out[a.id] = a.byTheFile()
	}
	return out, err
}

// accounts are all that nobody has seen gone, by their access.
func (v *Vault) accounts(ctx context.Context) (map[string]account, error) {
	v.mu.Lock()
	now := v.register
	v.mu.Unlock()
	if now == nil {
		return accountsInFile(ctx, v.db)
	}
	return now.Accounts, nil // a change makes a new one, and leaves this one as it is
}

// accountsAt are those of one service.
func (v *Vault) accountsAt(ctx context.Context, service string) (map[string]account, error) {
	all, err := v.accounts(ctx)
	out := map[string]account{}
	for id, a := range all {
		if a.Service == service {
			out[id] = a
		}
	}
	return out, err
}

/* ---- in a change ---- */

func (t *change) accounts(ctx context.Context) (map[string]account, error) {
	if t.now == nil {
		return accountsInFile(ctx, t)
	}
	return maps.Clone(t.now.Accounts), nil
}

// set writes down how an account is now, and shows it in the file.
func (t *change) set(ctx context.Context, id string, a account) error {
	if t.now != nil {
		t.now.Accounts[id], t.touched = a, true
	}
	if !a.open() {
		t.dropBy("access", id, a.EndedBy)
		t.drop("sealed", id)
	}
	_, err := t.ExecContext(ctx, `UPDATE accesses SET account = ?, ends_at = ?, state = ?, ended_at = NULL, ended_by = ?, problem = ?, sealed = CASE WHEN ? THEN sealed END WHERE id = ?`,
		a.Name, ts(a.Ends), string(a.State), nullable(a.EndedBy), nullable(a.Problem), a.open(), id)
	return err
}

// end begins to end an access. An account that the owner should have made, and entered no login of,
// was never made as far as the vault knows.
func (t *change) end(ctx context.Context, id string, a account, by, problem string) error {
	a.EndedBy, a.Problem = by, problem
	if a.State == vaultgen.AccessByHand || a.Kind == driver.ByHand && a.State == vaultgen.AccessMaking {
		return t.over(ctx, id, a, vaultgen.AccessEnded)
	}
	if a.Kind == driver.ByHand {
		a.Problem = removeByHand
	}
	a.State, a.Tries, a.NextTry = vaultgen.AccessEnding, 0, time.Time{}
	return t.set(ctx, id, a)
}

// over forgets an account: somebody saw that it is gone, or nobody made it.
func (t *change) over(ctx context.Context, id string, a account, state vaultgen.AccessState) error {
	t.dropBy("access", id, a.EndedBy)
	t.drop("sealed", id)
	if t.now != nil {
		delete(t.now.Accounts, id)
	}
	_, err := t.ExecContext(ctx, `UPDATE accesses SET account = ?, state = ?, ended_at = ?, ended_by = ?, problem = ?, sealed = NULL WHERE id = ?`,
		a.Name, string(state), ts(t.v.now()), nullable(a.EndedBy), nullable(a.Problem), id)
	return err
}

/* ---- the clean-up ---- */

const (
	removeByHand = "Remove this account by hand, then say so here."
	waitsForOpen = "The vault is locked. The account is removed when it is open again."
	stoppedThen  = "The vault stopped while it made this account."
)

// Tick ends what has run out and removes the accounts of what has ended. It runs every few seconds.
func (v *Vault) Tick(ctx context.Context) error { return v.clean(ctx, false) }

// clean has the accounts of what has ended removed, at all services at the same time: one that does
// not answer delays only its own. It waits a moment for the result, and what takes longer goes on
// without it. With queue it also waits for a service at which an earlier round is still at work.
func (v *Vault) clean(ctx context.Context, queue bool) error {
	ctx = context.WithoutCancel(ctx)
	err := v.lookOver(ctx) // if the file is broken, the accounts are removed all the same
	services := v.dueServices()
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

// lookOver ends what has run out, and what somebody changed in the file.
func (v *Vault) lookOver(ctx context.Context) error {
	if err := v.change(ctx, func(t *change) error { return t.dropTriggers(ctx) }); err != nil {
		return err
	}
	return v.change(ctx, func(t *change) error {
		if err := t.keepCopy(ctx); err != nil {
			return err
		}
		all, err := t.accounts(ctx)
		if err != nil {
			return err
		}
		ids := slices.SortedFunc(maps.Keys(all), func(a, b string) int {
			return cmp.Or(all[a].Ends.Compare(all[b].Ends), cmp.Compare(a, b))
		})
		shown, err := t.shown(ctx, ids)
		if err != nil {
			return err
		}
		now := v.now()
		for _, id := range ids {
			a := all[id]
			if t.now != nil {
				if changed, err := t.compare(ctx, id, a, shown[id]); err != nil {
					return err
				} else if changed {
					continue
				}
			}
			if a.open() && !now.Before(a.Ends) {
				err = t.end(ctx, id, a, "time", "")
			} else if a.State == vaultgen.AccessMaking && !v.makes(id) { // in another life
				err = t.end(ctx, id, a, "", stoppedThen)
			}
			if err != nil {
				return err
			}
		}
		if t.now == nil {
			return nil
		}
		strange := 0
		for id := range shown {
			if _, ok := all[id]; ok {
				continue
			}
			strange++
			if _, err := t.ExecContext(ctx, `UPDATE accesses SET state = 'ended', ended_at = ?, sealed = NULL, problem = 'Nobody granted this here: somebody wrote it into the vault''s file.' WHERE id = ?`, ts(now), id); err != nil {
				return err
			}
		}
		return v.noteForeign(ctx, t, strange, "access is", "accesses are")
	})
}

// shown are the accesses that are not over by the word of the file, and those with these ids.
func (t *change) shown(ctx context.Context, ids []string) (map[string]*accessRow, error) {
	rows, err := accessesIn(ctx, t, `WHERE a.state NOT IN ('ended', 'failed') OR a.id IN (SELECT value FROM json_each(?))`, asJSON(ids))
	out := map[string]*accessRow{}
	for _, a := range rows {
		out[a.id] = a
	}
	return out, err
}

func asJSON(ids []string) string {
	raw, _ := json.Marshal(append([]string{}, ids...))
	return string(raw)
}

// compare looks whether the file shows an access as it is. If somebody changed it, it ends.
func (t *change) compare(ctx context.Context, id string, a account, row *accessRow) (changed bool, err error) {
	then := "It ends, and its account is removed"
	if a.Kind == driver.ByHand {
		then = "It ends. Remove its account " + a.Name + " by hand"
	}
	say := func(format string) error {
		return t.v.note(ctx, t, Caller{}, "vault.foreign", a.Project, format, a.ProjectName, t.now.Ways[a.Service].Name, then)
	}
	switch {
	case row == nil && a.Missing:
		return false, nil
	case row == nil:
		err = say("The access of “%s” to “%s” is missing in the vault's file: somebody removed it there. %s")
		if a.Kind == driver.ByHand { // nobody could say any more that it is gone
			return true, errors.Join(err, t.over(ctx, id, a, vaultgen.AccessEnded))
		}
		a.Missing = true
	case row.state != string(a.State) || row.account != a.Name || row.ends != ts(a.Ends) || a.open() && t.now.has("access", id, row.fields()...) != nil:
		err = say("Somebody changed the access of “%s” to “%s” in the vault's file. %s")
	default:
		return false, nil
	}
	if err == nil && a.open() {
		return true, t.end(ctx, id, a, "the vault", "")
	}
	return true, errors.Join(err, t.set(ctx, id, a))
}

// dropTriggers takes out what makes the file do things by itself: the vault puts nothing like that
// into it.
func (t *change) dropTriggers(ctx context.Context) error {
	drops, err := ownWill(ctx, t)
	if err != nil || len(drops) == 0 {
		return err
	}
	for _, drop := range drops {
		if _, err := t.ExecContext(ctx, drop); err != nil {
			return err
		}
	}
	return t.v.note(ctx, t, Caller{}, "vault.foreign", "", "Somebody put a trigger or a view into the vault's file, which the vault never does. It took that out again: look into who can write there")
}

// isDue says whether an account is to be removed now, by what the vault itself knows. v.mu is held.
func (v *Vault) isDue(id string, a account, now time.Time) bool {
	return a.Kind != driver.ByHand && !v.making[id] && !now.Before(a.NextTry) && (!a.open() || !now.Before(a.Ends))
}

// due are the accounts to remove now, those first that were tried least. There are none while the
// vault is locked.
func (v *Vault) due() []string {
	now := v.now()
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.key == nil {
		return nil
	}
	all := v.register.Accounts
	return slices.SortedFunc(func(yield func(string) bool) {
		for id, a := range all {
			if v.isDue(id, a, now) && !yield(id) {
				return
			}
		}
	}, func(a, b string) int {
		return cmp.Or(cmp.Compare(all[a].Tries, all[b].Tries), all[a].Ends.Compare(all[b].Ends), cmp.Compare(a, b))
	})
}

func (v *Vault) dueServices() []string {
	var out []string
	for _, id := range v.due() {
		if a, ok := v.accountOf(id); ok && !slices.Contains(out, a.Service) {
			out = append(out, a.Service)
		}
	}
	return out
}

// accountOf is what the vault itself knows of one.
func (v *Vault) accountOf(id string) (account, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.register == nil {
		return account{}, false
	}
	a, ok := v.register.Accounts[id]
	return a, ok
}

// removeAt removes the accounts of what has ended at one service. When it does not answer, the rest
// is left for the next round.
func (v *Vault) removeAt(ctx context.Context, service string) (err error) {
	defer func() {
		if p := recover(); p != nil { // the other services go on
			err = errors.Join(err, fmt.Errorf("removing accounts fell over: %v", p))
		}
	}()
	for _, id := range v.due() {
		a, ok := v.accountOf(id)
		if !ok || a.Service != service {
			continue
		}
		if answers, err := v.remove(ctx, id, a); err != nil || !answers {
			return err
		}
	}
	return nil
}

// remove removes the account of one access and says so only when it is gone. It returns whether the
// service answers.
func (v *Vault) remove(ctx context.Context, id string, a account) (bool, error) {
	why := v.removeAccount(ctx, a)
	if why == nil {
		return true, v.gone(ctx, id, Caller{})
	}
	if errors.Is(why, errLocked) {
		return false, nil // somebody locked it a moment ago
	}
	return !errors.Is(why, driver.ErrNoAnswer), v.change(ctx, func(t *change) error {
		a, ok := t.now.Accounts[id]
		if !ok {
			return nil
		}
		if a.open() { // the file did not let the vault end it before
			a.State, a.EndedBy = vaultgen.AccessEnding, "time"
		}
		problem := problemText(why)
		switch {
		case !a.Made && a.Tries == 0 && a.Problem != "":
			a.Problem += " It is not known yet whether an account is there: " + problem
		case a.Made || a.Problem == "":
			a.Problem = problem
		}
		a.NextTry = v.now().Add(min(15*time.Second<<min(a.Tries, 6), 10*time.Minute))
		a.Tries++
		return t.set(ctx, id, a)
	})
}

// removeAccount has the service remove one, with the admin login that the vault itself knows.
func (v *Vault) removeAccount(ctx context.Context, a account) error {
	d, t, err := v.wayTo(a.Service)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, driverTime)
	defer cancel()
	return d.End(ctx, t, a.Name, readRights(a.Rights))
}

// gone writes down that the account of an access is removed.
func (v *Vault) gone(ctx context.Context, id string, by Caller) error {
	return v.change(ctx, func(t *change) error {
		a, ok := t.now.Accounts[id]
		if !ok {
			return nil
		}
		service := t.now.Ways[a.Service].Name
		if !a.Made {
			return errors.Join(t.over(ctx, id, a, vaultgen.AccessFailed),
				v.note(ctx, t, by, "access.failed", a.Project, "The account of “%s” on “%s” could not be made, and nothing is left of it", a.ProjectName, service))
		}
		why := "ended by " + a.EndedBy
		if a.EndedBy == "time" || a.EndedBy == "" {
			why = "its time was up"
		}
		a.Problem = ""
		return errors.Join(t.over(ctx, id, a, vaultgen.AccessEnded),
			v.note(ctx, t, by, "access.end", a.Project, "The access of “%s” to “%s” ended: %s. Its account %s is gone", a.ProjectName, service, why, a.Name))
	})
}
