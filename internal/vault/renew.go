package vault

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/vault/driver"
)

// At some services the vault can change the password of its own account. Then nobody else knows it:
// neither whoever typed it in, nor the places where it was written down. What must not happen is that
// the vault locks itself out, because the answer of the service is lost. So the new login is in the
// vault's file, beside the old one, before the service hears of it. Afterwards the vault tries which
// of the two counts, and it forgets the other one only when that is certain.

const (
	mostDays = 365
	// A service may take a password long after the vault has given up waiting for its answer.
	longestOnItsWay = time.Hour
	// After failing the vault tries again, and waits longer each time, up to this.
	longestPause = 4 * time.Hour
)

var errOnItsWay = errors.New("the service has not answered whether it took the new password. The old one works, and the vault keeps both for an hour")

var errAnyPassword = errors.New("the service takes any password at the moment, so nobody could see which one counts. Have it check passwords first")

func renews(d driver.Driver) bool {
	_, err := d.NewPassword(driver.Values{})
	return !errors.Is(err, driver.ErrNoPassword)
}

// passwordState is what the page shows of it, where there is something to show.
func (v *Vault) passwordState(s service) *vaultgen.PasswordState {
	if d, err := v.driver(s.Kind); err != nil || !renews(d) && s.Every == 0 && s.Next == nil {
		return nil
	}
	return &vaultgen.PasswordState{ChangedAt: someTime(s.Changed), EveryDays: s.Every, NextAt: someTime(s.dueAt(v.now())), Problem: someText(s.Trouble)}
}

// dueAt is when the vault changes the password by itself the next time; zero is never.
func (s service) dueAt(now time.Time) time.Time {
	from := s.Planned
	if s.Changed.After(from) {
		from = s.Changed
	}
	switch {
	case s.Every == 0:
		return time.Time{}
	case fromFuture(from, now): // the clock was ahead when that was written down
		return now
	}
	return from.AddDate(0, 0, s.Every)
}

// wantsRenew says that something is to be done about the password: to change it, or to find out what
// became of an earlier change. late says that this has waited for longer than a day.
func (s service) wantsRenew(now time.Time) (yes, late bool) {
	if notYet(now, s.NextTry, longestPause) {
		return false, false
	}
	since := s.Asked
	if s.Next == nil {
		if since = s.dueAt(now); since.IsZero() || now.Before(since) {
			return false, false
		}
	}
	return true, now.Sub(since) > 24*time.Hour
}

// sameAccount says whether two logins at one server are for the same account there.
func sameAccount(d driver.Driver, a, b driver.Values) bool {
	for _, f := range d.LoginFields() {
		// What else stands in a login of the vault's own drivers is about the way to the server. What it
		// means to a program of the owner's nobody knows here.
		if !f.Secret && (f.Name == "user" || programOf(d) != nil) && a[f.Name] != b[f.Name] {
			return false
		}
	}
	return true
}

// namesakes are the other services where the vault signs in with an account of the same name: those
// at the same address, and those elsewhere.
func (v *Vault) namesakes(s *state, except string, d driver.Driver, at driver.Target) (there, elsewhere []string, err error) {
	for _, one := range s.services() {
		if one.ID == except || one.Kind != d.Kind() {
			continue
		}
		t, err := v.target(one)
		switch {
		case err != nil:
			return nil, nil, err
		case !sameAccount(d, t.Login, at.Login):
		case strings.EqualFold(t.Address, at.Address):
			there = append(there, "“"+one.Name+"”")
		default:
			elsewhere = append(elsewhere, "“"+one.Name+"” at "+one.Address)
		}
	}
	return there, elsewhere, nil
}

// shared refuses to change a password that another service of the vault needs as well.
func shared(there []string) error {
	if len(there) == 0 {
		return nil
	}
	return conflict("%s signs in there with the same account, and the vault would shut itself out of it: give each service an admin account of its own first", strings.Join(there, " and "))
}

// sharedDetail tells the owner that a login which is typed in is used for another service too.
func (v *Vault) sharedDetail(s *state, id string, d driver.Driver, at driver.Target) ([]vaultgen.Detail, error) {
	if !renews(d) {
		return nil, nil
	}
	there, _, err := v.namesakes(s, id, d, at)
	if len(there) == 0 {
		return nil, err
	}
	return []vaultgen.Detail{{Label: "The same account", Text: strings.Join(there, " and ") + " signs in there with it too. So the vault can change its password for neither of them. An admin account of its own for each is better"}}, nil
}

// named shows the name of an account that somebody typed in, who may be a co-admin.
func named(account string) string {
	account = quotes.Replace(driver.OneLine(account))
	if len(account) > 120 {
		account = strings.ToValidUTF8(account[:120], "") + "…"
	}
	return "“" + account + "”"
}

// SetPassword has the vault change the password of its account at a service, now or regularly. Only
// the owner may: whatever else signs in with that account stops working.
func (v *Vault) SetPassword(ctx context.Context, c Caller, id string, in vaultgen.PasswordPlan) (vaultgen.Done, error) {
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
	atOnce, every := deref(in.Now, false), deref(in.EveryDays, s.Every)
	switch {
	case !renews(d) && (atOnce || every > 0 || s.Every == 0): // a plan from before can still be taken back
		return none, invalid("%v", driver.ErrNoPassword)
	case every < 0 || every > mostDays:
		return none, invalid("say after how many days the password is changed again: 1 to %d, or 0 for never", mostDays)
	case !atOnce && every == s.Every:
		return none, invalid("say what should change")
	}
	t, err := v.target(s)
	if err != nil {
		return none, err
	}
	op := &operation{name: "SetPassword"}
	again := counted(every, "day", "days")
	switch {
	case !atOnce && every == 0:
		op.summary = fmt.Sprintf("No longer change the password of the vault's account on “%s” by itself. It stays as it is now.", s.Name)
	case !atOnce:
		op.summary = fmt.Sprintf("From now on change the password of the vault's account on “%s” every %s, the first time in %s.", s.Name, again, again)
	case every > 0:
		op.summary = fmt.Sprintf("Change the password of the vault's account on “%s” now, and again every %s.", s.Name, again)
	case s.Every > 0:
		op.summary = fmt.Sprintf("Change the password of the vault's account on “%s” now, and no longer by itself.", s.Name)
	default:
		op.summary = fmt.Sprintf("Change the password of the vault's account on “%s” now.", s.Name)
	}
	if atOnce || every > 0 {
		if _, err := d.NewPassword(t.Login); err != nil {
			return none, invalid("%v", err)
		}
		there, elsewhere, err := v.namesakes(now, id, d, t)
		if err = errors.Join(err, shared(there)); err != nil {
			return none, err
		}
		op.details = []vaultgen.Detail{{Label: "On", Text: s.Address}}
		if user := t.Login["user"]; user != "" {
			op.details = append(op.details, vaultgen.Detail{Label: "The account", Text: named(user)})
		}
		op.details = append(op.details, vaultgen.Detail{Label: "Keep in mind", Text: "Only the vault knows the new password. Whatever else signs in with this account stops working. In a copy of the vault's file from before, the password is an old one. " +
			"If the vault ever cannot sign in any more, set a password with your own admin account and type it in here."})
		if len(elsewhere) > 0 {
			op.details = append(op.details, vaultgen.Detail{Label: "If this is the same server, the vault is shut out there: Elsewhere it signs in with an account of this name", Text: strings.Join(elsewhere, ", ")})
		}
	}
	op.run = func(ctx context.Context, by Caller) (vaultgen.Done, error) {
		if atOnce {
			login := &v.turnAt(id).login
			login.Lock()
			defer login.Unlock()
		}
		if err := v.change(func(t2 *change) error {
			is, err := t2.service(id)
			if err != nil {
				return err
			}
			// What the owner has read counts: this place, this account, this plan.
			if at, err := v.target(is); err != nil {
				return err
			} else if is.Address != s.Address || !sameAccount(d, at.Login, t.Login) || is.Every != s.Every {
				return conflict("“%s” was changed meanwhile: look at it again", s.Name)
			}
			if is.Every == every {
				return errNothing
			}
			is.Every, is.Planned, is.Tries, is.NextTry = every, t2.at, 0, time.Time{}
			if every == 0 && is.Next == nil {
				is.Trouble = ""
			}
			t2.Services[id] = is
			if every > 0 {
				t2.note(by, "service.password_plan", "", "The vault changes its password on “%s” every %s from now on", is.Name, again)
			} else {
				t2.note(by, "service.password_plan", "", "The vault no longer changes its password on “%s” by itself", is.Name)
			}
			return nil
		}); err != nil || !atOnce {
			return vaultgen.Done{Id: id}, err
		}
		if err := v.renew(context.WithoutCancel(ctx), id, true); err != nil {
			return none, fail(502, "service", "changing the password on “%s” did not work: %s", s.Name, problemText(err))
		}
		return vaultgen.Done{Id: id}, nil
	}
	return v.perform(ctx, c, op)
}

// renewDue changes the passwords that are due, each beside everything else, and finds out what became
// of those that nobody has answered for. A service that is just being used waits for the next round,
// but not for ever: after a day the vault stands in line, and whoever comes later waits for it.
func (v *Vault) renewDue(ctx context.Context) {
	now, err := v.knows()
	if err != nil || !v.isOpen() {
		return
	}
	for _, s := range now.services() {
		yes, late := s.wantsRenew(v.now())
		if !yes {
			continue
		}
		turn := v.turnAt(s.ID)
		stands := !turn.login.TryLock()
		if stands && (!late || !turn.stands.CompareAndSwap(false, true)) {
			continue
		}
		v.beside.Add(1)
		go func() {
			defer v.beside.Done()
			if stands {
				turn.login.Lock()
				turn.stands.Store(false)
			}
			defer turn.login.Unlock()
			now, err := v.knows()
			if err != nil {
				return
			}
			s := now.Services[s.ID]
			if yes, _ := s.wantsRenew(v.now()); yes { // it may have been changed meanwhile
				_ = v.renew(context.WithoutCancel(ctx), s.ID, s.Next == nil) // the service says why, if it did not work
			}
		}()
	}
}

// settleFirst finds out which of two logins a service takes, before one of them is used.
func (v *Vault) settleFirst(ctx context.Context, id string) {
	now, err := v.knows()
	if err != nil || now.Services[id].Next == nil {
		return
	}
	login := &v.turnAt(id).login
	login.Lock()
	defer login.Unlock()
	_ = v.renew(ctx, id, false)
}

// renew brings an earlier change to its end, and with another it begins one. Its caller holds the
// login of the service.
func (v *Vault) renew(ctx context.Context, id string, another bool) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("changing the password fell over: %v", p)
		}
		v.went(id, err)
	}()
	if _, err := v.settle(ctx, id); err != nil {
		return err
	}
	now, err := v.knows()
	if err != nil {
		return err
	}
	if now.Services[id].Next != nil {
		return errOnItsWay // it could still arrive, also after another one
	}
	if !another {
		return nil
	}
	d, t, err := v.wayTo(id)
	if err != nil {
		return err
	}
	there, _, err := v.namesakes(now, id, d, t) // one may have come since the owner has decided this
	if err = errors.Join(err, shared(there)); err != nil {
		return err
	}
	next, err := d.NewPassword(t.Login)
	if err != nil {
		return err
	}
	// Else nobody could tell afterwards which one counts.
	if err := v.try(ctx, d, t); err != nil {
		return err
	}
	if v.try(ctx, d, driver.Target{Address: t.Address, Login: next}) == nil {
		return errAnyPassword
	}
	sealed, err := v.sealLogin(id, t.Address, next)
	if err != nil {
		return err
	}
	if err := v.change(func(t *change) error {
		is, err := t.service(id)
		if err != nil {
			return err
		}
		is.Next, is.Asked = sealed, t.at
		t.Services[id] = is
		return nil
	}); err != nil {
		return err // the service has heard of nothing
	}
	said := func() error {
		ctx, cancel := context.WithTimeout(ctx, driverTime)
		defer cancel()
		return d.Renew(ctx, t, next)
	}()
	if taken, err := v.settle(ctx, id); taken || err != nil {
		return err
	}
	if said != nil {
		return said
	}
	return errors.New("the service says that it took the new password, and still takes only the old one")
}

// settle tries the login that a service may have heard of, and says whether that one counts now. The
// old one stays valid until the vault has seen the new one work. The new one is forgotten when the old
// one still works, and no answer can be on its way any more.
func (v *Vault) settle(ctx context.Context, id string) (taken bool, err error) {
	d, t, err := v.wayTo(id)
	if err != nil {
		return false, err
	}
	now, err := v.knows()
	if err != nil {
		return false, err
	}
	s := now.Services[id]
	if s.Next == nil {
		return false, nil
	}
	raw, err := v.unseal(loginLabel(id, s.Address), s.Next)
	if err != nil {
		return false, err
	}
	next := driver.Target{Address: s.Address}
	err = json.Unmarshal(raw, &next.Login)
	if clear(raw); err != nil {
		return false, err
	}
	newOne := v.try(ctx, d, next)
	if newOne != nil {
		if oldOne := v.try(ctx, d, t); oldOne != nil {
			return false, fmt.Errorf("neither the old nor the new password works now: %s", strings.TrimPrefix(newOne.Error(), cannotBeUsed))
		}
	}
	return newOne == nil, v.hold(func(t *change) error {
		is, ok := t.Services[id]
		switch {
		case !ok:
			return errNothing // it was removed meanwhile
		case newOne == nil:
			is.Login, is.Changed, is.Planned = is.Next, t.at, time.Time{} // the days count from now
			t.note(Caller{}, "service.password", "", "The vault's account on “%s” has a new password, which only the vault knows", is.Name)
		case fromFuture(is.Asked, t.at): // nobody can tell how long ago that was: the hour begins now
			is.Asked = t.at
			t.Services[id] = is
			return nil
		case t.at.Before(is.Asked.Add(longestOnItsWay)):
			return errNothing
		}
		is.Next, is.Asked = nil, time.Time{}
		t.Services[id] = is
		return nil
	})
}

// went writes down how it went, and when it is tried again.
func (v *Vault) went(id string, err error) {
	if errors.Is(err, errLocked) || errors.Is(err, ErrNotOpened) {
		return // it goes on when the vault is open again
	}
	_ = v.hold(func(t *change) error {
		is, ok := t.Services[id]
		again := is.Next != nil || is.Every > 0
		switch {
		case !ok, err == nil && is.Trouble == "" && is.Tries == 0, err != nil && !again: // then whoever asked is told
			return errNothing
		case err == nil:
			is.Trouble, is.Tries, is.NextTry = "", 0, time.Time{}
		default:
			is.Trouble, is.NextTry = problemText(err), t.at.Add(min(time.Minute<<min(is.Tries, 8), longestPause))
			is.Tries++
			if v.rarely("password " + id) {
				t.note(Caller{}, "service.password_failed", "", "Changing the password of the vault's account on “%s” did not work: %s", is.Name, is.Trouble)
			}
		}
		t.Services[id] = is
		return nil
	})
}
