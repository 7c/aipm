package vault

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"

	"github.com/7c/aipm/internal/api/vaultgen"
)

// Whoever can write the vault's file could add a passkey, a key or a ceiling of their own to it and
// would only have to wait for the passphrase. So the vault stamps what gives power, with a key that
// it has only while it is open, and takes nothing for its own that has no right stamp. What it has
// checked it keeps in memory until it has done it, and does not read it again.
//
// The stamps belong to an epoch, and with everything that is taken away a new one begins: a line
// from an old copy of the file is worthless then. Only an old copy of the whole file, put back while
// the vault does not run, cannot be told apart from here.

// marks are what stamps are made with.
func (v *Vault) marks() (key []byte, epoch uint64, err error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.key == nil {
		return nil, 0, errLocked
	}
	return append([]byte(nil), v.key[:]...), v.epoch, nil
}

// stamp marks the fields of an entry as written by this vault. It is made in the transaction that
// writes them, or an epoch could begin in between.
func (v *Vault) stamp(kind string, fields ...string) ([]byte, error) {
	key, epoch, err := v.marks()
	if err != nil {
		return nil, err
	}
	defer clear(key)
	return stampAt(key, epoch, kind, fields...), nil
}

func stampAt(key []byte, epoch uint64, kind string, fields ...string) []byte {
	own := macOf(key, "aipm vault stamps", strconv.FormatUint(epoch, 10))
	return macOf(own, append([]string{kind}, fields...)...)
}

// macOf is a MAC over parts, each with its length, so that nothing moves from one into the next.
func macOf(key []byte, parts ...string) []byte {
	mac := hmac.New(sha256.New, key)
	for _, p := range parts {
		_ = binary.Write(mac, binary.BigEndian, uint64(len(p)))
		mac.Write([]byte(p))
	}
	return mac.Sum(nil)
}

var errForeign = fail(409, "foreign", "this entry was not written by the vault: somebody changed the vault's file")

// genuine says why the fields of an entry cannot be believed: errForeign, or errLocked while the
// vault cannot tell.
func (v *Vault) genuine(stamp []byte, kind string, fields ...string) error {
	want, err := v.stamp(kind, fields...)
	if err != nil {
		return err
	}
	if !hmac.Equal(stamp, want) {
		return errForeign
	}
	return nil
}

// steady reads entries and checks them, and does so once more when an epoch began in between.
func (v *Vault) steady(check func() error) error {
	for {
		before := v.epochNow()
		if err := check(); v.epochNow() == before {
			return err
		}
	}
}

/* ---- epochs ---- */

func (v *Vault) epochNow() uint64 {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.epoch
}

func (v *Vault) setEpoch(epoch uint64) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.epoch = epoch
}

func sealEpoch(key []byte, epoch uint64) ([]byte, error) {
	return sealWith(key, "epoch", binary.BigEndian.AppendUint64(nil, epoch))
}

// takeAway is a transaction that takes something away, or lowers it. Everything else gets a new
// stamp in it, and what was taken away has only an old one. While the vault is locked that waits
// until it is opened.
func (v *Vault) takeAway(ctx context.Context, fn func(t *sql.Tx) error) error {
	begun, before := false, uint64(0)
	err := v.tx(ctx, func(t *sql.Tx) error {
		if err := fn(t); err != nil {
			return err
		}
		key, epoch, err := v.marks()
		if errors.Is(err, errLocked) {
			return nil
		} else if err != nil {
			return err
		}
		defer clear(key)
		if err := v.restamp(ctx, t, key, epoch, epoch+1); err != nil {
			return err
		}
		// Nobody reads before this transaction is over, and then the new stamps are there.
		begun, before = true, epoch
		v.setEpoch(epoch + 1)
		return nil
	})
	if err != nil && begun {
		v.setEpoch(before)
	}
	return err
}

type stamped struct {
	table, id, kind string
	stamp           []byte
	fields          []string
}

// restamp gives what is right in one epoch the stamp of the next. What was not right stays so.
func (v *Vault) restamp(ctx context.Context, t *sql.Tx, key []byte, from, to uint64) error {
	var all []stamped
	passkeys, err := v.passkeys(ctx, t)
	if err != nil {
		return err
	}
	for _, p := range passkeys {
		all = append(all, stamped{"passkeys", p.Id, "passkey", p.stamp, p.fields()})
	}
	keys, err := v.keysIn(ctx, t, `removed_at IS NULL`)
	if err != nil {
		return err
	}
	for _, k := range keys {
		all = append(all, stamped{"keys", k.id, "key", k.stamp, k.fields()})
	}
	services, err := servicesIn(ctx, t, `removed_at IS NULL`)
	if err != nil {
		return err
	}
	for _, s := range services {
		all = append(all, stamped{"services", s.id, "service", s.stamp, s.fields()})
	}
	requests, err := requestsIn(ctx, t, `WHERE r.status = 'waiting' OR a.state NOT IN ('ended', 'failed')`)
	if err != nil {
		return err
	}
	for _, r := range requests {
		all = append(all, stamped{"requests", r.id, "request", r.stamp, r.fields()})
	}
	accesses, err := accessesIn(ctx, t, `WHERE a.state NOT IN ('ended', 'failed')`)
	if err != nil {
		return err
	}
	for _, a := range accesses {
		all = append(all, stamped{"accesses", a.id, "access", a.stamp, a.fields()})
	}
	for _, one := range all {
		if !hmac.Equal(one.stamp, stampAt(key, from, one.kind, one.fields...)) {
			continue
		}
		if _, err := t.ExecContext(ctx, `UPDATE `+one.table+` SET stamp = ? WHERE id = ?`, stampAt(key, to, one.kind, one.fields...), one.id); err != nil {
			return err
		}
	}
	sealed, err := sealEpoch(key, to)
	if err != nil {
		return err
	}
	_, err = t.ExecContext(ctx, `UPDATE vault SET epoch = ?`, sealed)
	return err
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// passkeyRow is one of the owner's passkeys. Only one that is known to be genuine confirms anything.
type passkeyRow struct {
	vaultgen.Passkey
	credential    string
	public, stamp []byte
	count         uint32
}

func (p passkeyRow) fields() []string {
	return []string{p.Id, p.credential, p.Name, hex.EncodeToString(p.public)}
}

func (v *Vault) isGenuine(p passkeyRow) error { return v.genuine(p.stamp, "passkey", p.fields()...) }

// passkeys lists what the file says, the oldest first.
func (v *Vault) passkeys(ctx context.Context, q querier) ([]passkeyRow, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, credential, public_key, name, count, created_at, used_at, stamp FROM passkeys ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []passkeyRow
	for rows.Next() {
		var p passkeyRow
		var created string
		var used sql.NullString
		if err := rows.Scan(&p.Id, &p.credential, &p.public, &p.Name, &p.count, &created, &used, &p.stamp); err != nil {
			return nil, err
		}
		p.CreatedAt, p.UsedAt = parseTS(created), timePtr(used)
		out = append(out, p)
	}
	return out, rows.Err()
}

// mine keeps the passkeys that the owner added here. The vault has to be open.
func (v *Vault) mine(all []passkeyRow) ([]passkeyRow, error) {
	var out []passkeyRow
	for _, p := range all {
		if err := v.isGenuine(p); errors.Is(err, errForeign) {
			continue
		} else if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// askedMeanwhile is a request that came while the vault was locked, and with which key.
type askedMeanwhile struct {
	fields []string
	by     Caller
}

// lookOver goes through the file when the vault has just been opened: only now can it tell its own
// entries from others. Whoever signed in with a passkey that is not the owner's is signed out, and
// what was asked meanwhile gets its stamp, if a key of the vault asked for it.
func (v *Vault) lookOver(ctx context.Context) error {
	if err := noTriggers(v.db); err != nil {
		return err
	}
	var asked map[string]askedMeanwhile
	var taken []string
	good := map[string]bool{"": true} // the browser that set the vault up has no passkey yet
	err := v.takeAway(ctx, func(t *sql.Tx) error {
		v.mu.Lock() // whoever wrote before this transaction is in these, and whoever writes after it finds the vault open
		asked, taken = maps.Clone(v.asked), slices.Clone(v.taken)
		v.mu.Unlock()
		for _, id := range taken { // away while it was locked, and not to come back
			if _, err := t.ExecContext(ctx, `UPDATE keys SET removed_at = COALESCE(removed_at, ?), stamp = x'' WHERE id = ?`, ts(v.now()), id); err != nil {
				return err
			}
		}
		passkeys, err := v.passkeys(ctx, t)
		if err != nil {
			return err
		}
		mine, err := v.mine(passkeys)
		if err != nil {
			return err
		}
		for _, p := range mine {
			good[p.Id] = true
		}
		keys, err := v.keysIn(ctx, t, `removed_at IS NULL`)
		if err != nil {
			return err
		}
		strange := 0
		for _, k := range keys {
			if v.isGenuineKey(k) != nil {
				strange++
			}
		}
		foreign := func(n int, one, many string) error {
			if n == 0 {
				return nil
			}
			return v.note(ctx, t, Caller{}, "vault.foreign", "", "%s in the vault's file that nobody added here. Somebody changed that file. They do not work", counted(n, one, many))
		}
		if err := errors.Join(foreign(len(passkeys)-len(mine), "passkey is", "passkeys are"), foreign(strange, "key is", "keys are")); err != nil {
			return err
		}
		for id, r := range asked {
			if err := v.sameKey(ctx, t, r.by); err != nil {
				if _, err := t.ExecContext(ctx, `UPDATE requests SET status = 'declined', answered_at = ?, answered_by = ?, note = 'It came while the vault was locked, and not with a key that the vault made.' WHERE id = ? AND status = 'waiting'`,
					ts(v.now()), Caller{}.said(), id); err != nil {
					return err
				}
				continue
			}
			stamp, err := v.stamp("request", r.fields...)
			if err != nil {
				return err
			}
			if _, err := t.ExecContext(ctx, `UPDATE requests SET stamp = ? WHERE id = ?`, stamp, id); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	maps.DeleteFunc(v.asked, func(id string, _ askedMeanwhile) bool { return asked[id].fields != nil })
	v.taken = v.taken[len(taken):]
	for hash, b := range v.browsers {
		if !good[b.passkey] {
			delete(v.browsers, hash)
		}
	}
	return nil
}

func counted(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// believed says whether a request is still what was asked: above all for whom its login is sealed.
func (v *Vault) believed(ctx context.Context, r *requestRow) error {
	err := v.steady(func() error { return v.stillStamped(ctx, "requests", r.id, "request", r.fields()) })
	if errors.Is(err, errForeign) {
		return conflict("the vault cannot tell whether this request is still what was asked: it came while the vault was locked, before its last start, or somebody changed the vault's file. Decline it, and let the project ask again")
	}
	return err
}

// stillStamped compares what was read before with the stamp that the file has now.
func (v *Vault) stillStamped(ctx context.Context, table, id, kind string, fields []string) error {
	var stamp []byte
	if err := v.db.QueryRowContext(ctx, `SELECT stamp FROM `+table+` WHERE id = ?`, id).Scan(&stamp); err != nil {
		return err
	}
	return v.genuine(stamp, kind, fields...)
}
