package vault

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/7c/aipm/internal/plainfile"
	"github.com/7c/aipm/internal/vault/driver"
)

// The vault's file is one line that everybody who gets hold of it can read, and after it all that the
// vault knows, sealed. The line says how the passphrase opens the vault, and which passkeys sign in
// before that. The seal covers it too, so with another line nothing opens. The file is read once, when
// the vault starts. From then on what is in there does not count, and the vault writes its own again
// when it finds something else.
//
// What nobody can tell from here is an older file, put there while the vault does not run. So the
// owner is shown when something was last changed.

const (
	fileName = "vault.sealed"
	mostFile = 256 << 20 // far more than what the vault keeps
)

var errClosed = errors.New("this vault has stopped")

type header struct {
	Format int       `json:"aipm_vault"`
	KDF    kdfParams `json:"kdf"`
	Salt   []byte    `json:"salt"`
	Key    []byte    `json:"key"` // the data key, sealed with the passphrase
	Doors  []door    `json:"doors"`
	Saved  time.Time `json:"saved"`
}

// door is a passkey that signs in before the vault was opened. Whoever comes in like that can do
// nothing but type the passphrase.
type door struct {
	ID         string `json:"id"`
	Credential string `json:"credential"`
	Public     []byte `json:"public"`
	Count      uint32 `json:"count"`
}

func doorsOf(s *state) (out []door) {
	for _, p := range sorted(s.Passkeys, func(p passkey) int64 { return p.Nr }, nil) {
		out = append(out, door{p.ID, p.Credential, p.Public, p.Count})
	}
	return out
}

const fileFormat = 1

// fileKey seals the file and opens no admin login. It stays in memory while the vault is locked, so
// that what is taken away then is written down too.
func fileKey(data []byte) []byte { return macOf(data, "aipm vault file") }

func sealState(key []byte, h header, s *state) ([]byte, error) {
	line, err := json.Marshal(h)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	sealed, err := sealWith(key, "file "+string(line), raw)
	if err != nil {
		return nil, err
	}
	return append(append(line, '\n'), sealed...), nil
}

var errFile = errors.New("this is not as the vault wrote it: use a copy from before")

func readHeader(raw []byte) (h header, err error) {
	line, _, ok := bytes.Cut(raw, []byte("\n"))
	if !ok || json.Unmarshal(line, &h) != nil || h.Format < 1 || !h.KDF.sane() {
		return h, errFile
	}
	if h.Format > fileFormat {
		return h, errors.New("a newer version of aipm wrote it: start that one")
	}
	return h, nil
}

func openState(key, raw []byte) (*state, error) {
	line, sealed, _ := bytes.Cut(raw, []byte("\n"))
	plain, err := openWith(key, "file "+string(line), sealed)
	if err != nil {
		return nil, errFile
	}
	defer clear(plain)
	out := newState()
	return out, json.Unmarshal(plain, out)
}

// save writes a state into the file: all of it, or the file stays as it is. v.changing is held.
func (v *Vault) save(next *state) error {
	if v.closed {
		return errClosed
	}
	h := v.header
	h.Saved, h.Doors = v.now(), doorsOf(next)
	raw, err := sealState(v.fileKey, h, next)
	if err != nil {
		return err
	}
	if err := replaceFile(v.path, raw); err != nil {
		return err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.header, v.inFile, v.fileSize = h, sha256.Sum256(raw), int64(len(raw))
	return nil
}

// replaceFile puts a new file in the place of the old one, so that there is always a whole one.
func replaceFile(path string, raw []byte) (err error) {
	f, err := os.CreateTemp(filepath.Dir(path), "vault-*.new") // for nobody else to read
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(f.Name())
		}
	}()
	_, err = f.Write(raw)
	if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return err
	}
	if dir, err := os.Open(filepath.Dir(path)); err == nil {
		_ = dir.Sync() // not every system can
		_ = dir.Close()
	}
	return nil
}

// keep looks whether the file is as the vault wrote it, and writes it again if it is not, or if it
// could not be written before.
func (v *Vault) keep() error {
	v.changing.Lock()
	foreign, err := v.keepFile()
	v.changing.Unlock()
	switch {
	case err != nil && v.rarely("no file"):
		v.say(Caller{}, "vault.unsaved", "The vault cannot write its file: %v. It works without it, but what was changed since then would be lost if it stopped now", err)
	case foreign && v.rarely("the file"):
		v.say(Caller{}, "vault.foreign", "Somebody changed or removed the vault's file while the vault was running. That changed nothing here, and the vault has written it again: look into who can write there")
	}
	return err
}

// keepFile does it, and says whether somebody else was there. v.changing is held.
func (v *Vault) keepFile() (foreign bool, err error) {
	if v.closed {
		return false, errClosed
	}
	v.mu.Lock()
	now, first, unsaved, want, size := v.state, v.first, v.unsaved, v.inFile, v.fileSize
	v.mu.Unlock()
	if now == nil && first == nil {
		return false, nil // a new vault
	}
	there, err := plainfile.Read(v.path, size)
	if err == nil && unsaved == nil && sha256.Sum256(there) == want {
		return false, nil
	}
	if now == nil {
		return true, replaceFile(v.path, first)
	}
	err = v.save(now)
	v.mu.Lock()
	defer v.mu.Unlock()
	v.unsaved = err
	return unsaved == nil, err
}

// say writes a line into the log. Before the vault was opened it is kept for then.
func (v *Vault) say(by Caller, action, format string, args ...any) {
	err := v.hold(func(t *change) error { t.note(by, action, "", format, args...); return nil })
	if errors.Is(err, ErrNotOpened) {
		t := &change{state: newState(), at: v.now()}
		t.note(by, action, "", format, args...)
		v.mu.Lock()
		defer v.mu.Unlock()
		v.early = append(v.early, t.Log...)
	}
}

// readFile reads what the last run has left; nothing for a new vault.
func (v *Vault) readFile() error {
	half, _ := filepath.Glob(filepath.Join(filepath.Dir(v.path), "vault-*.new"))
	for _, one := range half { // the vault stopped while it wrote this
		_ = os.Remove(one)
	}
	raw, err := plainfile.Read(v.path, mostFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if v.header, err = readHeader(raw); err != nil {
		return err
	}
	v.first, v.inFile, v.fileSize = raw, sha256.Sum256(raw), int64(len(raw))
	return nil
}

// problem says why what the vault knows is not in its file.
func (v *Vault) problem() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.unsaved == nil {
		return ""
	}
	return driver.OneLine(v.unsaved.Error())
}
