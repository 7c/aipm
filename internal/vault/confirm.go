package vault

import (
	"context"

	"github.com/7c/aipm/internal/api/vaultgen"
)

// operation is something that hands out power, checked and ready to be done. Everything it needs is
// in it, so what is confirmed is what is done.
type operation struct {
	name    string
	summary string // one sentence for the owner, in the vault's words
	details []vaultgen.Detail
	// within says whether a co-admin with these rights may do it. Without it no co-admin may.
	within func(ctx context.Context, by Caller) error
	run    func(ctx context.Context, by Caller) (vaultgen.Done, error)
}

// NeedsConfirmation is the answer to the owner: nothing has happened yet.
type NeedsConfirmation struct{ vaultgen.Confirmation }

func (*NeedsConfirmation) Error() string { return "this has to be confirmed with a passkey" }

type waiting struct {
	op      *operation
	browser string
}

// perform does an operation for a co-admin that may do it, and asks the owner to confirm it.
func (v *Vault) perform(ctx context.Context, c Caller, op *operation) (vaultgen.Done, error) {
	switch {
	case c.owner():
		// Only an open vault can write down what is confirmed, so that it is still valid after a start.
		if _, err := v.dataKey(); err != nil {
			return vaultgen.Done{}, err
		}
		id := newID("cnf")
		chl, err := v.newChallenge(ctx, id, c.browser)
		if err != nil {
			return vaultgen.Done{}, err
		}
		v.mu.Lock()
		for old := range v.confirmations {
			if !v.challengeOf(old) {
				delete(v.confirmations, old)
			}
		}
		v.confirmations[id] = waiting{op, c.browser}
		v.mu.Unlock()
		details := op.details
		if details == nil {
			details = []vaultgen.Detail{}
		}
		return vaultgen.Done{}, &NeedsConfirmation{vaultgen.Confirmation{Id: id, Operation: op.name, Summary: op.summary, Details: details, Challenge: chl}}
	case c.Role == vaultgen.RoleCoadmin && op.within != nil:
		if err := v.sameKey(ctx, v.db, c); err != nil {
			return vaultgen.Done{}, err
		}
		if err := op.within(ctx, c); err != nil {
			return vaultgen.Done{}, err
		}
		return op.run(ctx, c)
	}
	return vaultgen.Done{}, denied("only the owner of the vault can do this")
}

// challengeOf says whether the challenge of a confirmation still waits; v.mu is held.
func (v *Vault) challengeOf(confirmation string) bool {
	for _, c := range v.challenges {
		if c.purpose == confirmation && !v.now().After(c.until) {
			return true
		}
	}
	return false
}

// Confirm does the operation that was shown, when a passkey has signed its challenge.
func (v *Vault) Confirm(ctx context.Context, c Caller, id string, a vaultgen.Assertion) (vaultgen.Confirmed, error) {
	if err := onlyOwner(c); err != nil {
		return vaultgen.Confirmed{}, err
	}
	v.mu.Lock()
	w, ok := v.confirmations[id]
	v.mu.Unlock()
	if !ok || w.browser != c.browser {
		return vaultgen.Confirmed{}, notFound("there is nothing to confirm here any more: start again")
	}
	passkey, err := v.verify(ctx, a, id, c.browser)
	if err != nil {
		return vaultgen.Confirmed{}, err
	}
	v.answered(c.browser, passkey)
	v.mu.Lock()
	delete(v.confirmations, id)
	v.mu.Unlock()
	done, err := w.op.run(ctx, c)
	if err != nil {
		return vaultgen.Confirmed{}, err
	}
	return vaultgen.Confirmed{Operation: w.op.name, Id: done.Id, Key: done.Key}, nil
}
