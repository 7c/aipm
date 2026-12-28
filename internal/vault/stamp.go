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

	"github.com/7c/aipm/internal/api/vaultgen"
)

// Whoever can write the vault's file could add a passkey, a key or a ceiling of their own to it and
// would only have to wait for the passphrase. So the vault stamps what gives power, with a key that
// it has only while it is open, and takes nothing for its own that has no right stamp. An old copy
// of the whole file has right stamps: that cannot be told apart from here.

// stamp marks the fields of an entry as written by this vault.
func (v *Vault) stamp(kind string, fields ...string) ([]byte, error) {
	key, err := v.dataKey()
	if err != nil {
		return nil, err
	}
	defer clear(key)
	return stampWith(key, kind, fields...), nil
}

func stampWith(key []byte, kind string, fields ...string) []byte {
	own := hmac.New(sha256.New, key)
	own.Write([]byte("aipm vault stamps"))
	mac := hmac.New(sha256.New, own.Sum(nil))
	for _, f := range append([]string{kind}, fields...) {
		_ = binary.Write(mac, binary.BigEndian, uint64(len(f)))
		mac.Write([]byte(f))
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

func passkeyFields(id, credential, name string, public []byte) []string {
	return []string{id, credential, name, hex.EncodeToString(public)}
}

func (v *Vault) isGenuine(p passkeyRow) error {
	return v.genuine(p.stamp, "passkey", passkeyFields(p.Id, p.credential, p.Name, p.public)...)
}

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

// lookOver goes through the file when the vault has just been opened: only now can it tell its own
// entries from others. Whoever signed in with a passkey that is not the owner's is signed out, and
// what was asked meanwhile gets its stamp.
func (v *Vault) lookOver(ctx context.Context) error {
	all, err := v.passkeys(ctx, v.db)
	if err != nil {
		return err
	}
	good, err := v.mine(all)
	if err != nil {
		return err
	}
	ids := map[string]bool{"": true} // the browser that set the vault up has none yet
	for _, p := range good {
		ids[p.Id] = true
	}
	v.mu.Lock()
	for hash, b := range v.browsers {
		if !ids[b.passkey] {
			delete(v.browsers, hash)
		}
	}
	asked := v.asked
	v.asked = map[string][]string{}
	v.mu.Unlock()
	if n := len(all) - len(good); n > 0 {
		if err := v.note(ctx, v.db, Caller{}, "vault.foreign", "", "%s in the vault's file that nobody added here. Somebody changed that file. They do not work", counted(n, "passkey is", "passkeys are")); err != nil {
			return err
		}
	}
	for id, fields := range asked {
		stamp, err := v.stamp("request", fields...)
		if err != nil {
			return err
		}
		if _, err := v.db.ExecContext(ctx, `UPDATE requests SET stamp = ? WHERE id = ?`, stamp, id); err != nil {
			return err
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
func (v *Vault) believed(r *requestRow) error {
	err := v.genuine(r.stamp, "request", r.fields()...)
	if errors.Is(err, errForeign) {
		return conflict("the vault cannot tell whether this request is still what was asked: it came while the vault was locked, before its last start, or somebody changed the vault's file. Decline it, and let the project ask again")
	}
	return err
}
