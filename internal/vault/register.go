package vault

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"

	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/vault/driver"
)

// Whoever can write the vault's file could add a passkey, a key or a ceiling of their own to it, or
// bring back one that was taken away. So the file is not asked what is valid. The register is the
// list of that: an entry of the file counts only while the register has it, with the same contents.
//
// Once the vault was opened, the register is in its memory and only the vault changes it, whatever
// happens to the file. The file has a sealed copy for the next start. So only an old copy of the
// whole file, put back while the vault does not run, cannot be told apart from here.
//
// In the register are the owner's passkeys, the keys of co-admins and AIPM servers, services,
// packages, requests that wait, accesses until they end, and their accounts until they are gone.
type register map[string][32]byte

func entryOf(kind, id string) string { return kind + "/" + id }

// hashOf is a hash over parts, each with its length, so that nothing moves from one into the next.
func hashOf(parts ...string) [32]byte {
	h := sha256.New()
	for _, p := range parts {
		_ = binary.Write(h, binary.BigEndian, uint64(len(p)))
		h.Write([]byte(p))
	}
	return [32]byte(h.Sum(nil))
}

func (r register) has(kind, id string, fields ...string) error {
	if is, ok := r[entryOf(kind, id)]; !ok || is != hashOf(fields...) {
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
	switch {
	case v.register != nil:
		return v.register.has(kind, id, fields...)
	case v.dropped[entryOf(kind, id)]:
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

/* ---- changing it ---- */

// change is a transaction in which entries become valid, or stop being so.
type change struct {
	*sql.Tx
	v   *Vault
	key []byte // of the vault, if it was open at the beginning: locking it in the middle changes nothing
	in  register
	out map[string]bool
}

// open is for what only an open vault does: nobody else can write the new register into the file.
func (t *change) open() error {
	if t.key == nil {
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

// keep does it also while the vault is locked. Until it is opened only its memory knows: when it
// stops before that, the entry does not count any more.
func (t *change) keep(kind, id string, fields ...string) error {
	if t.key == nil && !t.v.knows() {
		return errLocked
	}
	t.in[entryOf(kind, id)] = hashOf(fields...)
	return nil
}

// drop takes an entry out, with what depends on it: an access has a login, and an account an access.
func (t *change) drop(kind, id string) {
	t.out[entryOf(kind, id)] = true
	switch kind {
	case "account":
		t.drop("access", id)
	case "access":
		t.drop("sealed", id)
	}
}

// dropAll runs a statement that says which entries it changed, with RETURNING id. They stop being
// valid, whatever the file says about them afterwards. It returns how many they are.
func (t *change) dropAll(ctx context.Context, kind, statement string, args ...any) (int, error) {
	rows, err := t.QueryContext(ctx, statement, args...)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	n := 0
	for ; rows.Next(); n++ {
		var id string
		if err := rows.Scan(&id); err != nil {
			return 0, err
		}
		t.drop(kind, id)
	}
	return n, rows.Err()
}

// ending runs a statement that ends accesses, with RETURNING id, state. Their accounts stay in the
// register until somebody saw that they are gone. Only where the owner should have made one by hand,
// and entered no login, there is none. It returns how many accesses they are.
func (t *change) ending(ctx context.Context, statement string, args ...any) (int, error) {
	rows, err := t.QueryContext(ctx, statement, args...)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	n := 0
	for ; rows.Next(); n++ {
		var id, state string
		if err := rows.Scan(&id, &state); err != nil {
			return 0, err
		}
		t.drop("access", id)
		if state == string(vaultgen.AccessEnded) && !t.v.has("sealed", id) {
			t.drop("account", id)
		}
	}
	return n, rows.Err()
}

// has says whether something is in the register, whatever the file says of it.
func (v *Vault) has(kind, id string) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	_, ok := v.register[entryOf(kind, id)]
	return ok
}

// accounts are the accesses whose accounts nobody has seen gone yet.
func (v *Vault) accounts() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	var out []string
	for name := range v.register {
		if id, ok := strings.CutPrefix(name, "account/"); ok {
			out = append(out, id)
		}
	}
	return out
}

func (v *Vault) knows() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.register != nil
}

// change runs fn in a transaction and then changes the register with it: both or none. It goes on
// when the caller hangs up, since half of it would be worse.
func (v *Vault) change(ctx context.Context, fn func(t *change) error) error {
	ctx = context.WithoutCancel(ctx)
	v.changing.Lock()
	defer v.changing.Unlock()
	tx, err := v.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	t := &change{Tx: tx, v: v, in: register{}, out: map[string]bool{}}
	if t.key, err = v.dataKey(); err != nil && !errors.Is(err, errLocked) {
		return errors.Join(err, ignoreDone(tx.Rollback()))
	}
	defer clear(t.key)
	err = fn(t)
	if err == nil {
		err = v.enter(ctx, t)
	}
	if err != nil {
		return errors.Join(err, ignoreDone(tx.Rollback()))
	}
	return nil
}

// enter ends a change: the register goes into the file, then into the memory.
func (v *Vault) enter(ctx context.Context, t *change) error {
	if len(t.in)+len(t.out) == 0 {
		return t.Commit()
	}
	v.mu.Lock()
	was, wasDropped, version := v.register, v.dropped, v.version+1
	v.mu.Unlock()
	next, dropped := maps.Clone(was), maps.Clone(wasDropped)
	for name := range t.out {
		if next == nil {
			dropped[name] = true // for when the vault is opened and knows the rest
		}
		delete(next, name)
	}
	maps.Copy(next, t.in)
	if t.key != nil {
		if err := writeRegister(ctx, t.Tx, t.key, version, next); err != nil {
			return err
		}
	}
	// Whoever reads the file waits for the end of this transaction, and finds the new register then.
	v.takes(next, dropped, version)
	if err := t.Commit(); err != nil {
		v.takes(was, wasDropped, version)
		return err
	}
	if t.key != nil {
		v.mu.Lock()
		v.inFile = version
		v.mu.Unlock()
	}
	return nil
}

func (v *Vault) takes(r register, dropped map[string]bool, version uint64) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.register, v.dropped, v.version = r, dropped, version
	v.turn++
}

/* ---- the copy in the file ---- */

type sealedRegister struct {
	Version uint64            `json:"version"`
	Entries map[string][]byte `json:"entries"`
}

func sealRegister(key []byte, version uint64, r register) ([]byte, error) {
	out := sealedRegister{version, make(map[string][]byte, len(r))}
	for name, hash := range r {
		out.Entries[name] = hash[:]
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	return sealWith(key, "register", raw)
}

func openRegister(key, sealed []byte) (uint64, register, error) {
	raw, err := openWith(key, "register", sealed)
	if err != nil {
		return 0, nil, err
	}
	var in sealedRegister
	if err := json.Unmarshal(raw, &in); err != nil {
		return 0, nil, err
	}
	out := register{}
	for name, hash := range in.Entries {
		if len(hash) != 32 {
			return 0, nil, errors.New("the register is damaged")
		}
		out[name] = [32]byte(hash)
	}
	return in.Version, out, nil
}

func writeRegister(ctx context.Context, t *sql.Tx, key []byte, version uint64, r register) error {
	sealed, err := sealRegister(key, version, r)
	if err != nil {
		return err
	}
	if _, err := t.ExecContext(ctx, `UPDATE vault SET register = ?`, sealed); err != nil {
		return err
	}
	var there []byte
	if err := t.QueryRowContext(ctx, `SELECT register FROM vault`).Scan(&there); err != nil {
		return err
	}
	if !bytes.Equal(there, sealed) {
		return errors.New("the vault's file does not keep what is written into it: look into who can write there")
	}
	return nil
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
func (v *Vault) takeUp(ctx context.Context, key []byte, version uint64, fromFile register) error {
	ctx = context.WithoutCancel(ctx)
	v.changing.Lock()
	defer v.changing.Unlock()
	if err := noTriggers(v.db); err != nil {
		return err
	}
	v.mu.Lock()
	next, last := maps.Clone(v.register), v.version
	dropped, asked := maps.Clone(v.dropped), maps.Clone(v.asked)
	v.mu.Unlock()
	if next == nil {
		next = fromFile
	}
	for name := range dropped { // taken away before anybody could look into the register
		delete(next, name)
	}
	good := map[string]bool{"": true} // the browser that set the vault up has no passkey yet
	version = max(version, last) + 1
	err := v.tx(ctx, func(t *sql.Tx) error {
		passkeys, err := v.passkeys(ctx, t)
		if err != nil {
			return err
		}
		if err := takenIn(ctx, t, next); err != nil {
			return err
		}
		strange := 0
		for _, p := range passkeys {
			if next.has("passkey", p.Id, p.fields()...) == nil {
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
			if next.has("key", k.id, k.fields()...) != nil {
				strange++
			}
		}
		if err := v.noteForeign(ctx, t, strange, "key is", "keys are"); err != nil {
			return err
		}
		for id, one := range asked {
			if why := v.askedRightly(ctx, t, next, one); why != "" {
				if _, err := t.ExecContext(ctx, `UPDATE requests SET status = 'declined', answered_at = ?, answered_by = ?, note = ? WHERE id = ? AND status = 'waiting'`,
					ts(v.now()), Caller{}.said(), why, id); err != nil {
					return err
				}
				continue
			}
			next[entryOf("request", id)] = hashOf(one.r.fields()...)
		}
		return writeRegister(ctx, t, key, version, next)
	})
	if err != nil {
		return err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.key, v.register, v.version, v.inFile = (*[32]byte)(bytes.Clone(key)), next, version, version
	v.dropped, v.asked = map[string]bool{}, map[string]askedMeanwhile{}
	v.turn++
	for hash, b := range v.browsers {
		if !good[b.passkey] {
			delete(v.browsers, hash)
		}
	}
	return nil
}

// takenIn takes out of a register what was taken away while the vault was locked, before it stopped:
// only the file's other tables say so. An access that is over there, though its account may still be
// there, stays: runOut looks after it.
func takenIn(ctx context.Context, q querier, r register) error {
	rows, err := q.QueryContext(ctx, `SELECT 'key', id FROM keys WHERE removed_at IS NOT NULL
		UNION ALL SELECT 'package', id FROM packages WHERE removed_at IS NOT NULL
		UNION ALL SELECT 'request', id FROM requests WHERE status <> 'waiting'
		UNION ALL SELECT 'access', id FROM accesses WHERE state = 'ending'
		UNION ALL SELECT 'account', a.id FROM accesses a JOIN services s ON s.id = a.service_id WHERE a.state = 'ended' AND s.driver = ?`, driver.ByHand)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, id string
		if err := rows.Scan(&kind, &id); err != nil {
			return err
		}
		_, login := r[entryOf("sealed", id)]
		if kind == "account" && login {
			continue // the owner made this one
		}
		delete(r, entryOf(kind, id))
		if kind == "access" || kind == "account" {
			delete(r, entryOf("access", id))
			delete(r, entryOf("sealed", id))
		}
	}
	return rows.Err()
}

func (v *Vault) noteForeign(ctx context.Context, t *sql.Tx, n int, one, many string) error {
	if n == 0 {
		return nil
	}
	return v.note(ctx, t, Caller{}, "vault.foreign", "", "%s in the vault's file that nobody added here. Somebody changed that file. They do not work", counted(n, one, many))
}

// askedRightly says why a request that came while the vault could not tell does not count: only a key
// of the vault asks, and only for what is offered.
func (v *Vault) askedRightly(ctx context.Context, t *sql.Tx, r register, one askedMeanwhile) string {
	k, err := v.anyKey(ctx, t, kindClient, one.by.ID)
	if err != nil || r.has("key", k.id, k.fields()...) != nil || k.entry() != one.by.entry {
		return "It came while the vault was locked, and not with a key that the vault made."
	}
	p, err := v.packIn(ctx, t, one.r.packageID)
	if err != nil || r.has("package", p.id, p.fields()...) != nil || p.rawRights != one.r.rawRights || p.title != one.r.packageTitle || p.serviceID != one.r.serviceID || p.by != one.r.offeredBy {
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
