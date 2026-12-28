package vault

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/7c/aipm/internal/api/vaultgen"
)

// A passkey proves that the owner is there: the device signs a challenge after it has checked a
// finger, a face or a PIN. This is WebAuthn as far as the vault needs it. There is one owner, and
// nobody has to prove which make a device is, so no certificates of makers are looked at.

const challengeStays = 5 * time.Minute

// mostChallenges bounds what waits for the owner at a time.
const mostChallenges = 500

// challenge is a random number that may be signed once, for one purpose.
type challenge struct {
	purpose string // "make a passkey", or the id of a confirmation
	value   string
	until   time.Time
	browser string // the signed-in browser it is for
}

func (v *Vault) newChallenge(ctx context.Context, purpose, browser string) (vaultgen.Challenge, error) {
	c := &challenge{purpose: purpose, value: base64.RawURLEncoding.EncodeToString([]byte(random(24))), until: v.now().Add(challengeStays), browser: browser}
	id := newID("chl")
	v.mu.Lock()
	for old, one := range v.challenges {
		if v.now().After(one.until) {
			delete(v.challenges, old)
		}
	}
	if len(v.challenges) >= mostChallenges {
		v.mu.Unlock()
		return vaultgen.Challenge{}, fail(429, "too_many", "too many are waiting to be answered: try again in a few minutes")
	}
	v.challenges[id] = c
	v.mu.Unlock()
	out := vaultgen.Challenge{Id: id, Challenge: c.value, RpId: v.rpID, ExpiresAt: c.until}
	if browser != "" { // only the signed-in owner is told which passkeys there are
		credentials, err := v.credentials(ctx)
		if err != nil {
			return out, err
		}
		out.Credentials = &credentials
	}
	return out, nil
}

// signInChallenge makes the challenge of an id. Anybody may ask for one, so the vault remembers
// none of them: the id holds a random number and its end, and only the vault can say which
// challenge belongs to it.
func (v *Vault) signInChallenge(id string) string {
	mac := hmac.New(sha256.New, v.signInKey[:])
	mac.Write([]byte(id))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// signInChallengeEnds reads the end of a challenge from its id.
func signInChallengeEnds(id string) time.Time {
	seconds, err := strconv.ParseInt(id[strings.LastIndex(id, "_")+1:], 10, 64)
	if err != nil {
		return time.Time{}
	}
	return time.Unix(seconds, 0)
}

// useChallenge takes a challenge: whatever the answer is worth, it cannot be used again.
func (v *Vault) useChallenge(id, purpose, browser string) (*challenge, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	c := v.challenges[id]
	delete(v.challenges, id)
	if c == nil || c.purpose != purpose || c.browser != browser || v.now().After(c.until) {
		return nil, denied("this was used or took too long: start again")
	}
	return c, nil
}

func (v *Vault) credentials(ctx context.Context) ([]string, error) {
	rows, err := v.db.QueryContext(ctx, `SELECT credential FROM passkeys ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var one string
		if err := rows.Scan(&one); err != nil {
			return nil, err
		}
		out = append(out, one)
	}
	return out, rows.Err()
}

func (v *Vault) countPasskeys(ctx context.Context) int {
	var n int
	_ = v.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM passkeys`).Scan(&n)
	return n
}

var errPasskey = denied("this passkey was not accepted")

// checkClient checks what the browser says it signed: for which purpose, which challenge and which page.
func (v *Vault) checkClient(raw []byte, kind string, c *challenge) error {
	var said struct {
		Type, Challenge, Origin string
		CrossOrigin             bool
	}
	if json.Unmarshal(raw, &said) != nil || said.Type != kind || !same(said.Challenge, c.value) || said.Origin != v.Origin || said.CrossOrigin {
		return errPasskey
	}
	return nil
}

// Bits of the device's own statement.
const (
	flagPresent  = 1 << 0
	flagVerified = 1 << 2
	flagAttested = 1 << 6
)

// checkDevice checks the statement of the device: that it is for this vault, and that it has
// checked its owner. It returns its counter.
func (v *Vault) checkDevice(auth []byte) (uint32, error) {
	host := sha256.Sum256([]byte(v.rpID))
	if len(auth) < 37 || !same(string(auth[:32]), string(host[:])) || auth[32]&flagPresent == 0 || auth[32]&flagVerified == 0 {
		return 0, errPasskey
	}
	return binary.BigEndian.Uint32(auth[33:37]), nil
}

// verify checks the answer of a passkey to a challenge, which is used up by it.
func (v *Vault) verify(ctx context.Context, a vaultgen.Assertion, purpose, browser string) error {
	c, err := v.useChallenge(a.ChallengeId, purpose, browser)
	if err != nil {
		return err
	}
	return v.checkAnswer(ctx, a, c)
}

// checkAnswer checks that one of the owner's passkeys signed this challenge, for this page.
func (v *Vault) checkAnswer(ctx context.Context, a vaultgen.Assertion, c *challenge) error {
	var err error
	var parts [3][]byte
	for i, text := range []string{a.ClientData, a.AuthenticatorData, a.Signature} {
		if parts[i], err = base64.RawURLEncoding.DecodeString(text); err != nil {
			return errPasskey
		}
	}
	client, auth, signature := parts[0], parts[1], parts[2]
	if err := v.checkClient(client, "webauthn.get", c); err != nil {
		return err
	}
	count, err := v.checkDevice(auth)
	if err != nil {
		return err
	}
	var public []byte
	var last uint32
	err = v.db.QueryRowContext(ctx, `SELECT public_key, count FROM passkeys WHERE credential = ?`, a.CredentialId).Scan(&public, &last)
	if errors.Is(err, sql.ErrNoRows) {
		return errPasskey
	} else if err != nil {
		return err
	}
	hash := sha256.Sum256(client)
	if !signed(public, append(append([]byte(nil), auth...), hash[:]...), signature) {
		return errPasskey
	}
	if (count != 0 || last != 0) && count <= last {
		_ = v.note(ctx, v.db, Caller{}, "passkey.copy", "", "A passkey answered whose counter did not go up: somebody may have a copy of it")
		return denied("this may be a copy of your passkey: its counter did not go up")
	}
	_, err = v.db.ExecContext(ctx, `UPDATE passkeys SET count = ?, used_at = ? WHERE credential = ?`, count, ts(v.now()), a.CredentialId)
	return err
}

func signed(public, message, signature []byte) bool {
	key, err := x509.ParsePKIXPublicKey(public)
	if err != nil {
		return false
	}
	digest := sha256.Sum256(message)
	switch key := key.(type) {
	case *ecdsa.PublicKey:
		return ecdsa.VerifyASN1(key, digest[:], signature)
	case ed25519.PublicKey:
		return ed25519.Verify(key, message, signature)
	case *rsa.PublicKey:
		return rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], signature) == nil
	}
	return false
}

// strongKey says whether a public key is of a kind and size that the vault accepts.
func strongKey(public []byte) bool {
	key, err := x509.ParsePKIXPublicKey(public)
	if err != nil {
		return false
	}
	switch key := key.(type) {
	case *ecdsa.PublicKey:
		return key.Curve == elliptic.P256()
	case ed25519.PublicKey:
		return true
	case *rsa.PublicKey:
		return key.N.BitLen() >= 2048
	}
	return false
}

// StartSignIn gives anybody a challenge to sign.
func (v *Vault) StartSignIn(ctx context.Context) (vaultgen.Challenge, error) {
	if v.countPasskeys(ctx) == 0 {
		return vaultgen.Challenge{}, conflict("there is no passkey yet")
	}
	ends := v.now().Add(challengeStays).Truncate(time.Second)
	id := fmt.Sprintf("%s_%d", newID("chl"), ends.Unix())
	return vaultgen.Challenge{Id: id, Challenge: v.signInChallenge(id), RpId: v.rpID, ExpiresAt: ends}, nil
}

// SignIn signs a browser in and returns its token.
func (v *Vault) SignIn(ctx context.Context, a vaultgen.Assertion) (string, error) {
	ends := signInChallengeEnds(a.ChallengeId)
	if v.now().After(ends) {
		return "", denied("this took too long: start again")
	}
	if err := v.checkAnswer(ctx, a, &challenge{value: v.signInChallenge(a.ChallengeId)}); err != nil {
		return "", err
	}
	// Only now is it worth remembering that it was used: nobody but the owner gets this far.
	v.mu.Lock()
	_, used := v.signedIn[a.ChallengeId]
	for id, end := range v.signedIn {
		if v.now().After(end) {
			delete(v.signedIn, id)
		}
	}
	v.signedIn[a.ChallengeId] = ends
	v.mu.Unlock()
	if used {
		return "", denied("this was used already: start again")
	}
	if err := v.note(ctx, v.db, Caller{Role: vaultgen.RoleOwner}, "owner.signin", "", "A browser signed in with a passkey"); err != nil {
		return "", err
	}
	return v.newBrowser(), nil
}

// StartPasskey gives the owner a challenge for making a passkey.
func (v *Vault) StartPasskey(c Caller) (vaultgen.Challenge, error) {
	if err := onlyOwner(c); err != nil {
		return vaultgen.Challenge{}, err
	}
	return v.newChallenge(context.Background(), "make a passkey", c.browser)
}

// ListPasskeys lists the owner's passkeys, the oldest first.
func (v *Vault) ListPasskeys(ctx context.Context, c Caller) ([]vaultgen.Passkey, error) {
	if err := onlyOwner(c); err != nil {
		return nil, err
	}
	rows, err := v.db.QueryContext(ctx, `SELECT id, name, created_at, used_at FROM passkeys ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []vaultgen.Passkey{}
	for rows.Next() {
		var p vaultgen.Passkey
		var created string
		var used sql.NullString
		if err := rows.Scan(&p.Id, &p.Name, &created, &used); err != nil {
			return nil, err
		}
		p.CreatedAt, p.UsedAt = parseTS(created), timePtr(used)
		out = append(out, p)
	}
	return out, rows.Err()
}

// AddPasskey adds a passkey. The first one needs no confirmation: there is nothing yet to confirm
// it with, and only the browser that set the vault up is signed in then.
func (v *Vault) AddPasskey(ctx context.Context, c Caller, in vaultgen.PasskeyAdd) (vaultgen.Done, error) {
	if err := onlyOwner(c); err != nil {
		return vaultgen.Done{}, err
	}
	name, err := title("the name of the passkey", in.Name, 60)
	if err != nil {
		return vaultgen.Done{}, err
	}
	chl, err := v.useChallenge(in.ChallengeId, "make a passkey", c.browser)
	if err != nil {
		return vaultgen.Done{}, err
	}
	client, err1 := base64.RawURLEncoding.DecodeString(in.ClientData)
	auth, err2 := base64.RawURLEncoding.DecodeString(in.AuthenticatorData)
	public, err3 := base64.RawURLEncoding.DecodeString(in.PublicKey)
	id, err4 := base64.RawURLEncoding.DecodeString(in.CredentialId)
	if errors.Join(err1, err2, err3, err4) != nil || len(id) == 0 || len(id) > 1023 || !strongKey(public) {
		return vaultgen.Done{}, invalid("this device gave no passkey that the vault can use")
	}
	if err := v.checkClient(client, "webauthn.create", chl); err != nil {
		return vaultgen.Done{}, err
	}
	count, err := v.checkDevice(auth)
	if err != nil {
		return vaultgen.Done{}, err
	}
	if auth[32]&flagAttested == 0 || len(auth) < 55+len(id) || int(binary.BigEndian.Uint16(auth[53:55])) != len(id) || string(auth[55:55+len(id)]) != string(id) {
		return vaultgen.Done{}, errPasskey
	}
	add := &operation{
		name: "AddPasskey", summary: fmt.Sprintf("Add the passkey “%s”. It can then confirm everything here.", name),
		run: func(ctx context.Context, by Caller) (vaultgen.Done, error) {
			done := vaultgen.Done{Id: newID("pky")}
			return done, v.tx(ctx, func(t *sql.Tx) error {
				if _, err := t.ExecContext(ctx, `INSERT INTO passkeys (id, credential, public_key, name, count, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
					done.Id, in.CredentialId, public, name, count, ts(v.now())); err != nil {
					return conflict("this passkey is there already")
				}
				return v.note(ctx, t, by, "passkey.add", "", "Passkey “%s” added", name)
			})
		},
	}
	if v.countPasskeys(ctx) == 0 {
		return add.run(ctx, c)
	}
	return v.perform(ctx, c, add)
}

// RemovePasskey removes one that is not the last.
func (v *Vault) RemovePasskey(ctx context.Context, c Caller, id string) (vaultgen.Done, error) {
	if err := onlyOwner(c); err != nil {
		return vaultgen.Done{}, err
	}
	var name string
	if err := v.db.QueryRowContext(ctx, `SELECT name FROM passkeys WHERE id = ?`, id).Scan(&name); err != nil {
		return vaultgen.Done{}, notFound("there is no such passkey")
	}
	if v.countPasskeys(ctx) < 2 {
		return vaultgen.Done{}, conflict("this is the last passkey: add another one first, or nobody could confirm anything any more")
	}
	return v.perform(ctx, c, &operation{
		name: "RemovePasskey", summary: fmt.Sprintf("Remove the passkey “%s”. It can then no longer sign in or confirm.", name),
		run: func(ctx context.Context, by Caller) (vaultgen.Done, error) {
			return vaultgen.Done{Id: id}, v.tx(ctx, func(t *sql.Tx) error {
				if _, err := t.ExecContext(ctx, `DELETE FROM passkeys WHERE id = ? AND (SELECT COUNT(*) FROM passkeys) > 1`, id); err != nil {
					return err
				}
				return v.note(ctx, t, by, "passkey.remove", "", "Passkey “%s” removed", name)
			})
		},
	})
}
