package vault

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/vault/driver"
)

// Whoever can write the vault's file could add a passkey, a key or a ceiling of their own to it, or
// bring back one that was taken away. So the file is not asked what is valid. The register is the
// list of that: an entry of the file counts only while the register has it, with the same contents.
//
// Once the vault was opened, the register is in its memory and only the vault changes it, whatever
// happens to the file. The file has a copy for the next start, sealed with a key of its own. That one
// opens no login, so the vault keeps it when it is locked: what is taken away then holds as well. Only
// an old copy, put into the file while the vault does not run, cannot be told apart from here.
//
// What the vault itself works with, without looking into the file, is in the register as a whole.
type register struct {
	// Valid has the hash of each entry that counts: the owner's passkeys, the keys of co-admins and
	// AIPM servers, services, packages, requests that wait, accesses that are open, and their logins.
	Valid    map[string]string      `json:"valid"`
	Accounts map[string]account     `json:"accounts"` // all that may be there, by their access: see accounts.go
	Ways     map[string]way         `json:"ways"`     // to each service, by its id
	Grants   map[string][]time.Time `json:"grants"`   // when each co-admin has granted something, for a day
}

func newRegister() *register {
	return &register{Valid: map[string]string{}, Accounts: map[string]account{}, Ways: map[string]way{}, Grants: map[string][]time.Time{}}
}

func (r *register) clone() *register {
	if r == nil {
		return nil
	}
	return &register{maps.Clone(r.Valid), maps.Clone(r.Accounts), maps.Clone(r.Ways), maps.Clone(r.Grants)}
}

func entryOf(kind, id string) string { return kind + "/" + id }

// sumOf is a hash over parts, each with its length, so that nothing moves from one into the next.
func sumOf(parts ...string) [32]byte {
	h := sha256.New()
	for _, p := range parts {
		_ = binary.Write(h, binary.BigEndian, uint64(len(p)))
		h.Write([]byte(p))
	}
	return [32]byte(h.Sum(nil))
}

func hashOf(parts ...string) string {
	sum := sumOf(parts...)
	return base64.RawStdEncoding.EncodeToString(sum[:])
}

func (r *register) has(kind, id string, fields ...string) error {
	if is, ok := r.Valid[entryOf(kind, id)]; !ok || is != hashOf(fields...) {
		return errForeign
	}
	return nil
}

var errForeign = fail(409, "foreign", "this entry was not written by the vault: somebody changed the vault's file")

// valid says why an entry of the file does not count: errForeign, or errLocked when the vault has not
// been opened since it was started, and so cannot tell.
func (v *Vault) valid(kind, id string, fields ...string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.register != nil {
		return v.register.has(kind, id, fields...)
	}
	if _, gone := v.dropped[entryOf(kind, id)]; gone {
		return errForeign
	}
	return errLocked
}

// steady reads entries and checks them, and does so once more when the register changed in between.
func (v *Vault) steady(check func() error) error {
	turn := func() uint64 {
		v.mu.Lock()
		defer v.mu.Unlock()
		return v.turn
	}
	for {
		before := turn()
		if err := check(); turn() == before {
			return err
		}
	}
}

func (v *Vault) knows() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.register != nil
}

/* ---- changing it ---- */

// change is a transaction in which entries become valid, or stop being so.
type change struct {
	*sql.Tx
	v       *Vault
	isOpen  bool              // at the beginning: locking the vault in the middle changes nothing
	seal    []byte            // the key of the copy
	now     *register         // as it becomes; nil until the vault was opened once
	dropped map[string]string // until then: what was taken away, and by whom
	touched bool
}

// open is for what only an open vault does.
func (t *change) open() error {
	if !t.isOpen {
		return errLocked
	}
	return nil
}

// put makes an entry valid with these fields, or changes one.
func (t *change) put(kind, id string, fields ...string) error {
	if err := t.open(); err != nil {
		return err
	}
	return t.keep(kind, id, fields...)
}

// keep does it also while the vault is locked, if it was open once.
func (t *change) keep(kind, id string, fields ...string) error {
	if t.now == nil {
		return errLocked
	}
	t.now.Valid[entryOf(kind, id)], t.touched = hashOf(fields...), true
	return nil
}

// drop takes an entry out, whatever the file says about it afterwards.
func (t *change) drop(kind, id string) { t.dropBy(kind, id, "") }

func (t *change) dropBy(kind, id, by string) {
	t.touched = true
	if t.now == nil {
		t.dropped[entryOf(kind, id)] = by // for when the vault is opened and knows the rest
		return
	}
	delete(t.now.Valid, entryOf(kind, id))
	switch kind {
	case "key":
		delete(t.now.Grants, id)
	case "service":
		delete(t.now.Ways, id)
	}
}

// dropAll runs a statement that says which entries it changed, with RETURNING id. They stop being
// valid.
func (t *change) dropAll(ctx context.Context, kind, statement string, args ...any) error {
	rows, err := t.QueryContext(ctx, statement, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		t.drop(kind, id)
	}
	return rows.Err()
}

// change runs fn in a transaction and changes the register with it: both or none. One change goes
// after the other. It goes on when the caller hangs up, since half of it would be worse.
func (v *Vault) change(ctx context.Context, fn func(t *change) error) error {
	v.changing.Lock()
	defer v.changing.Unlock()
	v.mu.Lock()
	t := &change{v: v, isOpen: v.key != nil, seal: v.registerKey, now: v.register.clone()}
	v.mu.Unlock()
	return t.run(ctx, fn, nil)
}

// run does fn in a transaction, and then the register is what fn has made of it, in the file and in
// the memory. If it worked, done says what else is so from now on. v.changing is held.
func (t *change) run(ctx context.Context, fn func(t *change) error, done func()) (err error) {
	ctx = context.WithoutCancel(ctx)
	v := t.v
	if t.Tx, err = v.db.BeginTx(ctx, nil); err != nil {
		return err
	}
	t.dropped = map[string]string{}
	var sealed []byte
	if err = fn(t); err == nil && t.touched && t.now != nil {
		sealed, err = t.write(ctx)
	}
	if err != nil {
		return errors.Join(err, ignoreDone(t.Rollback()))
	}
	// Whoever reads the file waits for the end of this transaction, and finds the new register then.
	v.mu.Lock()
	was, wasDropped := v.register, v.dropped
	if t.touched {
		dropped := maps.Clone(wasDropped)
		maps.Copy(dropped, t.dropped)
		v.register, v.dropped = t.now, dropped
		v.turn++
	}
	v.mu.Unlock()
	err = t.Commit()
	v.mu.Lock()
	defer v.mu.Unlock()
	switch {
	case err != nil && t.touched:
		v.register, v.dropped = was, wasDropped
		v.turn++
	case err == nil && sealed != nil:
		v.copy = sealed
	}
	if err == nil && done != nil {
		done()
	}
	return err
}

/* ---- the copy in the file ---- */

func registerKey(key []byte) []byte { return macOf(key, "aipm vault register") }

func sealRegister(key []byte, r *register) ([]byte, error) {
	raw, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	return sealWith(key, "register", raw)
}

func openRegister(key, sealed []byte) (*register, error) {
	raw, err := openWith(key, "register", sealed)
	if err != nil {
		return nil, err
	}
	out := newRegister()
	return out, json.Unmarshal(raw, out)
}

func (t *change) write(ctx context.Context) ([]byte, error) {
	sealed, err := sealRegister(t.seal, t.now)
	if err != nil {
		return nil, err
	}
	if _, err := t.ExecContext(ctx, `UPDATE vault SET register = ?`, sealed); err != nil {
		return nil, err
	}
	if there, err := t.copyThere(ctx); err != nil {
		return nil, err
	} else if !bytes.Equal(there, sealed) {
		return nil, errors.New("the vault's file does not keep what is written into it: look into who can write there")
	}
	return sealed, nil
}

func (t *change) copyThere(ctx context.Context) (sealed []byte, err error) {
	return sealed, t.QueryRowContext(ctx, `SELECT register FROM vault`).Scan(&sealed)
}

// keepCopy writes the last copy again when somebody put another one there. The vault does not need
// it while it runs, but the next start does.
func (t *change) keepCopy(ctx context.Context) error {
	t.v.mu.Lock()
	last := t.v.copy
	t.v.mu.Unlock()
	if last == nil {
		return nil // it was not opened since it was started
	}
	if there, err := t.copyThere(ctx); err != nil || bytes.Equal(there, last) {
		return err
	}
	if _, err := t.ExecContext(ctx, `UPDATE vault SET register = ?`, last); err != nil {
		return err
	}
	return t.v.note(ctx, t, Caller{}, "vault.foreign", "", "Somebody changed the list of what is valid in the vault's file. The vault wrote what is valid again: look into who can write there")
}

/* ---- opening the vault ---- */

// askedMeanwhile is a request that came before the vault was opened for the first time since its
// start, and with which key.
type askedMeanwhile struct {
	r  *requestRow
	by Caller
}

// takeUp opens the vault with its key: from now on the register is in its memory. If it was there
// already, that one counts and not the file's. Until everything is looked over, the vault stays locked.
func (v *Vault) takeUp(ctx context.Context, key []byte, fromFile *register) error {
	v.changing.Lock()
	defer v.changing.Unlock()
	if err := noTriggers(v.db); err != nil {
		return err
	}
	v.mu.Lock()
	now, dropped, asked := v.register.clone(), maps.Clone(v.dropped), maps.Clone(v.asked)
	v.mu.Unlock()
	started := now == nil
	if started {
		now = fromFile
	}
	good := map[string]bool{"": true} // the browser that set the vault up has no passkey yet
	up := &change{v: v, isOpen: true, seal: registerKey(key), now: now}
	return up.run(ctx, func(t *change) error {
		t.touched = true
		if started {
			if err := t.takenAway(ctx, dropped); err != nil {
				return err
			}
		} else if err := t.keepCopy(ctx); err != nil {
			return err
		}
		passkeys, err := v.passkeys(ctx, t)
		if err != nil {
			return err
		}
		strange := 0
		for _, p := range passkeys {
			if now.has("passkey", p.Id, p.fields()...) == nil {
				good[p.Id] = true
			} else {
				strange++
			}
		}
		if err := v.noteForeign(ctx, t, strange, "passkey is", "passkeys are"); err != nil {
			return err
		}
		keys, err := v.keysIn(ctx, t, `removed_at IS NULL`)
		if err != nil {
			return err
		}
		strange = 0
		for _, k := range keys {
			if now.has("key", k.id, k.fields()...) != nil {
				strange++
			}
		}
		if err := v.noteForeign(ctx, t, strange, "key is", "keys are"); err != nil {
			return err
		}
		for id, one := range asked {
			if why := t.askedRightly(ctx, one); why != "" {
				if _, err := t.ExecContext(ctx, `UPDATE requests SET status = 'declined', answered_at = ?, answered_by = ?, note = ? WHERE id = ? AND status = 'waiting'`,
					ts(v.now()), Caller{}.said(), why, id); err != nil {
					return err
				}
			} else if err := t.keep("request", id, one.r.fields()...); err != nil {
				return err
			}
		}
		return nil
	}, func() {
		v.key, v.registerKey, v.dropped, v.asked = (*[32]byte)(bytes.Clone(key)), up.seal, map[string]string{}, map[string]askedMeanwhile{}
		for hash, b := range v.browsers {
			if !good[b.passkey] {
				delete(v.browsers, hash)
			}
		}
	})
}

// takenAway is for the first time that the vault is opened after a start. What was taken away since
// then its memory says. When it stopped and started once more before that, only the file's other
// tables say what was taken away: they are believed in this one thing.
func (t *change) takenAway(ctx context.Context, dropped map[string]string) error {
	gone := maps.Clone(dropped)
	rows, err := t.QueryContext(ctx, `SELECT 'key/' || id, '' FROM keys WHERE removed_at IS NOT NULL
		UNION ALL SELECT 'package/' || id, '' FROM packages WHERE removed_at IS NOT NULL
		UNION ALL SELECT 'request/' || id, '' FROM requests WHERE status <> 'waiting'
		UNION ALL SELECT 'access/' || id, COALESCE(ended_by, '') FROM accesses WHERE state NOT IN ('making', 'by_hand', 'active')`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var name, by string
		if err := rows.Scan(&name, &by); err != nil {
			return err
		}
		if _, ok := gone[name]; !ok {
			gone[name] = driver.OneLine(by)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for name, by := range gone {
		kind, id, _ := strings.Cut(name, "/")
		t.drop(kind, id)
		if a, ok := t.now.Accounts[id]; ok && kind == "access" && a.open() {
			if err := t.end(ctx, id, a, by, ""); err != nil {
				return err
			}
		}
	}
	return nil
}

func (v *Vault) noteForeign(ctx context.Context, t execer, n int, one, many string) error {
	if n == 0 {
		return nil
	}
	return v.note(ctx, t, Caller{}, "vault.foreign", "", "%s in the vault's file that nobody added here. Somebody changed that file. They do not work", counted(n, one, many))
}

// askedRightly says why a request that came while the vault could not tell does not count: only a key
// of the vault asks, and only for what is offered.
func (t *change) askedRightly(ctx context.Context, one askedMeanwhile) string {
	k, err := t.v.anyKey(ctx, t, kindClient, one.by.ID)
	if err != nil || t.now.has("key", k.id, k.fields()...) != nil || k.entry() != one.by.entry {
		return "It came while the vault was locked, and not with a key that the vault made."
	}
	p, err := t.v.packIn(ctx, t, one.r.packageID)
	if err != nil || t.now.has("package", p.id, p.fields()...) != nil || !p.offers(one.r) {
		return "It came while the vault was locked, and the package is another one than the vault offers. Ask again."
	}
	return ""
}

func counted(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// foreign is a mark for a list, on an entry that does not count.
func foreign(err error) *bool {
	if !errors.Is(err, errForeign) {
		return nil
	}
	yes := true
	return &yes
}

/* ---- passkeys ---- */

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// passkeyRow is one of the owner's passkeys. Only a valid one confirms anything.
type passkeyRow struct {
	vaultgen.Passkey
	credential string
	public     []byte
	count      uint32
}

func (p passkeyRow) fields() []string {
	return []string{p.credential, p.Name, hex.EncodeToString(p.public)}
}

func (v *Vault) isMine(p passkeyRow) error { return v.valid("passkey", p.Id, p.fields()...) }

// passkeys lists what the file says, the oldest first.
func (v *Vault) passkeys(ctx context.Context, q querier) ([]passkeyRow, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, credential, public_key, name, count, created_at, used_at FROM passkeys ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []passkeyRow
	for rows.Next() {
		var p passkeyRow
		var created string
		var used sql.NullString
		if err := rows.Scan(&p.Id, &p.credential, &p.public, &p.Name, &p.count, &created, &used); err != nil {
			return nil, err
		}
		p.CreatedAt, p.UsedAt = parseTS(created), timePtr(used)
		out = append(out, p)
	}
	return out, rows.Err()
}

// mine keeps the passkeys that the owner added here.
func (v *Vault) mine(all []passkeyRow) ([]passkeyRow, error) {
	var out []passkeyRow
	for _, p := range all {
		if err := v.isMine(p); errors.Is(err, errForeign) {
			continue
		} else if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}
