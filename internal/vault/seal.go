package vault

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"time"

	"github.com/7c/aipm/internal/api/vaultgen"
	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/chacha20poly1305"
)

// kdfParams say how hard it is to try a passphrase. They are kept with the vault, so that they can
// be raised later without shutting anybody out.
type kdfParams struct {
	Time    uint32 `json:"time"`
	Memory  uint32 `json:"memory_kib"`
	Threads uint8  `json:"threads"`
}

var (
	slowKDF = kdfParams{Time: 3, Memory: 128 * 1024, Threads: 4}
	fastKDF = kdfParams{Time: 1, Memory: 64, Threads: 1}
)

const shortestPassphrase = 12

// SetupCode is what the terminal shows for a new vault, empty once it is set up.
func (v *Vault) SetupCode() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.setupCode
}

func (v *Vault) isNew(ctx context.Context) bool {
	var n int
	return v.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM vault`).Scan(&n) == nil && n == 0
}

// SetUp chooses the passphrase of a new vault and returns the token of the browser that did it.
func (v *Vault) SetUp(ctx context.Context, code, passphrase string) (string, error) {
	if !v.isNew(ctx) {
		return "", conflict("this vault is set up already")
	}
	// Nobody has to wait after a wrong one: whoever reaches a new vault could keep its owner out like
	// that. There are a million million codes, and only as long as it takes to set the vault up.
	if want := v.SetupCode(); want == "" || !same(code, want) {
		return "", denied("this is not the code that the vault shows in its terminal")
	}
	if len([]rune(passphrase)) < shortestPassphrase {
		return "", invalid("the passphrase needs at least %d characters; a few words that nobody would guess are best", shortestPassphrase)
	}
	key, salt := new([32]byte), make([]byte, 16)
	if _, err := rand.Read(key[:]); err != nil {
		return "", err
	}
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	sealed, err := sealWith(derive(passphrase, salt, v.kdf), "vault", key[:])
	if err != nil {
		return "", err
	}
	epoch, err := sealEpoch(key[:], 1)
	if err != nil {
		return "", err
	}
	params, _ := json.Marshal(v.kdf)
	if err := v.tx(ctx, func(t *sql.Tx) error {
		if _, err := t.ExecContext(ctx, `INSERT INTO vault (id, kdf, salt, sealed_key, epoch, created_at) VALUES (1, ?, ?, ?, ?, ?)`,
			string(params), salt, sealed, epoch, ts(v.now())); err != nil {
			return err
		}
		return v.note(ctx, t, Caller{Role: vaultgen.RoleOwner}, "vault.setup", "", "The vault was set up")
	}); err != nil {
		return "", err
	}
	v.mu.Lock()
	v.key, v.epoch, v.setupCode = key, 1, ""
	v.mu.Unlock()
	return v.newBrowser(""), nil
}

// mayTry slows down whoever guesses: each wrong passphrase makes the next try wait longer. Each
// passkey of the owner is counted on its own, and everybody who is not signed in together.
func (v *Vault) mayTry(who string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.now().Before(v.wrong[who].notBefore) {
		return fail(429, "too_soon", "that was wrong a moment ago: wait a few seconds and try again")
	}
	return nil
}

func (v *Vault) tried(who string, right bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if right {
		clear(v.wrong)
		return
	}
	n := v.wrong[who].n + 1
	v.wrong[who] = guesses{n, v.now().Add(min(time.Duration(1<<min(n, 6))*time.Second, 30*time.Second))}
}

// Unlock opens the vault. Whoever knows the passphrase may do it; it signs nobody in. The owner,
// signed in with a passkey, never has to wait for what others have tried.
func (v *Vault) Unlock(ctx context.Context, c Caller, passphrase string) error {
	who := ""
	if c.owner() {
		who = "passkey " + c.passkey
		v.trying.Lock()
	} else if !v.trying.TryLock() {
		return fail(429, "too_soon", "somebody is trying a passphrase right now: wait a few seconds and try again")
	}
	defer v.trying.Unlock()
	var params string
	var salt, sealed, sealedEpoch []byte
	err := v.db.QueryRowContext(ctx, `SELECT kdf, salt, sealed_key, epoch FROM vault`).Scan(&params, &salt, &sealed, &sealedEpoch)
	if errors.Is(err, sql.ErrNoRows) {
		return conflict("this vault has to be set up first")
	} else if err != nil {
		return err
	}
	if err := v.mayTry(who); err != nil {
		return err
	}
	var kdf kdfParams
	if err := json.Unmarshal([]byte(params), &kdf); err != nil {
		return err
	}
	raw, err := openWith(derive(passphrase, salt, kdf), "vault", sealed)
	if err != nil || len(raw) != 32 {
		v.tried(who, false)
		_ = v.note(ctx, v.db, Caller{}, "vault.unlock_failed", "", "Somebody tried to open the vault with a wrong passphrase")
		return denied("this is not the passphrase")
	}
	v.tried(who, true)
	epoch, err := openWith(raw, "epoch", sealedEpoch)
	if err != nil || len(epoch) != 8 {
		return conflict("somebody changed the vault's file: use a copy from before")
	}
	v.mu.Lock()
	was, now := v.key != nil, binary.BigEndian.Uint64(epoch)
	old := now < v.epoch
	if !was && !old { // when it is open, what the memory says counts, and not the file
		v.key, v.epoch = (*[32]byte)(raw), now
	}
	v.mu.Unlock()
	if was {
		return nil
	} else if old {
		return conflict("the vault's file is an old copy, from before something was taken away. Put the newest one back")
	}
	if err := v.lookOver(ctx); err != nil {
		v.forget() // it does not stay open with what it could not look over
		return err
	}
	return v.note(ctx, v.db, Caller{}, "vault.unlock", "", "The vault was opened with its passphrase")
}

// Lock forgets the key at once.
func (v *Vault) Lock(ctx context.Context, c Caller) error {
	if err := onlyOwner(c); err != nil {
		return err
	}
	v.forget()
	return v.note(ctx, v.db, c, "vault.lock", "", "The vault was locked")
}

func (v *Vault) forget() {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.key != nil {
		clear(v.key[:])
		v.key = nil
	}
	clear(v.challenges)
	clear(v.confirmations)
}

func (v *Vault) dataKey() ([]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.key == nil {
		return nil, errLocked
	}
	return append([]byte(nil), v.key[:]...), nil
}

// seal encrypts a secret for one place: it opens only with the same label.
func (v *Vault) seal(label string, secret []byte) ([]byte, error) {
	key, err := v.dataKey()
	if err != nil {
		return nil, err
	}
	defer clear(key)
	return sealWith(key, label, secret)
}

func (v *Vault) unseal(label string, sealed []byte) ([]byte, error) {
	key, err := v.dataKey()
	if err != nil {
		return nil, err
	}
	defer clear(key)
	return openWith(key, label, sealed)
}

func derive(passphrase string, salt []byte, p kdfParams) []byte {
	return argon2.IDKey([]byte(passphrase), salt, p.Time, p.Memory, p.Threads, chacha20poly1305.KeySize)
}

func sealWith(key []byte, label string, secret []byte) ([]byte, error) {
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize(), aead.NonceSize()+len(secret)+aead.Overhead())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return aead.Seal(nonce, nonce, secret, []byte(label)), nil
}

func openWith(key []byte, label string, sealed []byte) ([]byte, error) {
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, err
	}
	if len(sealed) < aead.NonceSize() {
		return nil, errors.New("this is no sealed secret")
	}
	return aead.Open(nil, sealed[:aead.NonceSize()], sealed[aead.NonceSize():], []byte(label))
}
