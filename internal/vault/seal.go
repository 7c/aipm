package vault

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"os"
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

// sane keeps numbers that somebody wrote into the file from taking the machine down.
func (p kdfParams) sane() bool {
	return p.Time >= 1 && p.Time <= 10 && p.Memory >= 8 && p.Memory <= 1<<20 && p.Threads >= 1 && p.Threads <= 16
}

const shortestPassphrase = 12

// SetupCode is what the terminal shows for a new vault, empty once it is set up.
func (v *Vault) SetupCode() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.setupCode
}

// isNew says that nobody has set the vault up yet.
func (v *Vault) isNew() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.state == nil && v.first == nil
}

// SetUp chooses the passphrase of a new vault and returns the token of the browser that did it.
func (v *Vault) SetUp(_ context.Context, code, passphrase string) (string, error) {
	v.changing.Lock()
	defer v.changing.Unlock()
	if !v.isNew() {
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
	if _, err := os.Lstat(v.path); err == nil {
		return "", conflict("somebody has put a vault's file into the folder of this new vault: start it again to use that one")
	}
	key, h := new([32]byte), header{Format: fileFormat, KDF: v.kdf, Salt: make([]byte, 16)}
	_, err1 := rand.Read(key[:])
	_, err2 := rand.Read(h.Salt)
	if err := errors.Join(err1, err2); err != nil {
		return "", err
	}
	var err error
	if h.Key, err = sealWith(derive(passphrase, h.Salt, v.kdf), "vault", key[:]); err != nil {
		return "", err
	}
	t := &change{state: newState(), v: v, at: v.now()}
	t.note(Caller{Role: vaultgen.RoleOwner}, "vault.setup", "", "The vault was set up")
	v.mu.Lock()
	v.header, v.fileKey = h, fileKey(key[:])
	v.mu.Unlock()
	if err := v.save(t.state); err != nil {
		return "", fail(500, "not_saved", "the vault cannot write its file: %v", err)
	}
	v.mu.Lock()
	v.key, v.state, v.setupCode = key, t.state, ""
	v.mu.Unlock()
	return v.newBrowser(""), nil
}

// longestGuess is how long somebody waits at most who has typed in many wrong passphrases.
const longestGuess = 30 * time.Second

// mayTry slows down whoever guesses: each wrong passphrase makes the next try wait longer. Each
// passkey of the owner is counted on its own, and everybody who is not signed in together.
func (v *Vault) mayTry(who string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if notYet(v.now(), v.wrong[who].notBefore, longestGuess) {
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
	v.wrong[who] = guesses{n, v.now().Add(min(time.Duration(1<<min(n, 6))*time.Second, longestGuess))}
}

// Unlock opens the vault. Whoever knows the passphrase may do it; it signs nobody in. The owner,
// signed in with a passkey, never has to wait for what others have tried.
func (v *Vault) Unlock(_ context.Context, c Caller, passphrase string) error {
	who := ""
	if c.owner() {
		who = "passkey " + c.passkey
		v.trying.Lock()
	} else if !v.trying.TryLock() {
		return fail(429, "too_soon", "somebody is trying a passphrase right now: wait a few seconds and try again")
	}
	defer v.trying.Unlock()
	if v.isNew() {
		return conflict("this vault has to be set up first")
	}
	if err := v.mayTry(who); err != nil {
		return err
	}
	v.mu.Lock()
	h := v.header // as it was when the vault started, whatever the file says by now
	v.mu.Unlock()
	key, err := openWith(derive(passphrase, h.Salt, h.KDF), "vault", h.Key)
	if err != nil || len(key) != 32 {
		v.tried(who, false)
		if v.rarely("wrong passphrase") {
			v.say(Caller{}, "vault.unlock_failed", "Somebody tried to open the vault with a wrong passphrase. This is said once an hour, however often it happens")
		}
		return denied("this is not the passphrase")
	}
	defer clear(key)
	v.tried(who, true)
	if v.isOpen() {
		return nil
	}
	return v.takeUp(key)
}

// takeUp opens the vault with its key. The first time after a start it learns what it knows from its
// file, as it was at the start.
func (v *Vault) takeUp(key []byte) (err error) {
	v.changing.Lock()
	defer v.changing.Unlock()
	v.mu.Lock()
	now, first, h, early := v.state, v.first, v.header, v.early
	v.mu.Unlock()
	starts := now == nil
	if starts {
		if now, err = openState(fileKey(key), first); err != nil {
			return conflict("the passphrase is right, but the vault's file is not as the vault wrote it: use a copy from before")
		}
	}
	t := &change{state: now.clone(), v: v, at: v.now()}
	for _, e := range early {
		t.add(e)
	}
	what := "The vault was opened with its passphrase"
	if starts {
		what += ". Its file was last written on " + h.Saved.UTC().Format("2006-01-02 at 15:04 UTC")
		for _, d := range h.Doors { // they may have answered since the start
			if p := t.Passkeys[d.ID]; d.Count > p.Count {
				p.Count = d.Count
				t.Passkeys[d.ID] = p
			}
		}
	}
	t.note(Caller{}, "vault.unlock", "", "%s", what)
	v.mu.Lock()
	if starts {
		v.began = now.Entries
	}
	v.key, v.fileKey, v.state, v.first, v.early = (*[32]byte)(bytes.Clone(key)), fileKey(key), t.state, nil, nil
	v.mu.Unlock()
	err = v.save(t.state)
	v.mu.Lock()
	defer v.mu.Unlock()
	v.unsaved = err // the owner is shown it: the vault works without its file
	return nil
}

// Lock forgets the key at once, and with it every admin login.
func (v *Vault) Lock(_ context.Context, c Caller) error {
	if err := onlyOwner(c); err != nil {
		return err
	}
	v.forget()
	v.say(c, "vault.lock", "The vault was locked")
	return nil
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
