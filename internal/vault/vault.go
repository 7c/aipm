// Package vault keeps the admin logins of databases and servers and makes small, temporary
// accounts for projects. No agent ever sees an admin login.
//
// Four things hold it together. The logins are sealed with a key that is only in memory, and only
// while the vault is open (seal.go). What the vault knows is in its memory too, and its file is no
// more than a sealed copy for the next start (state.go, file.go). What hands out power is confirmed
// by the owner with a passkey, and the vault then does exactly what it had shown (confirm.go). And a
// co-admin, an agent that may offer or grant without the owner, is held to limits that only the owner
// sets (rights.go).
package vault

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/vault/driver"
)

// Error is an answer for the caller, with the HTTP status that says the same.
type Error struct {
	Status        int
	Code, Message string
}

func (e *Error) Error() string { return e.Message }

func fail(status int, code, format string, args ...any) *Error {
	return &Error{status, code, fmt.Sprintf(format, args...)}
}

func invalid(format string, args ...any) *Error  { return fail(400, "bad_request", format, args...) }
func denied(format string, args ...any) *Error   { return fail(403, "forbidden", format, args...) }
func notFound(format string, args ...any) *Error { return fail(404, "not_found", format, args...) }
func conflict(format string, args ...any) *Error { return fail(409, "conflict", format, args...) }

// ErrNotOpened is the answer to nearly everything between a start of the vault and its first opening.
var ErrNotOpened = fail(423, "locked", "the vault was not opened since it was started, and knows nothing until then: its owner has to open it with the passphrase")

var (
	errLocked   = fail(423, "locked", "the vault is locked: its owner has to open it with the passphrase")
	errNotAlone = errors.New("another aipm vault serve works with this folder already")
)

// Caller is who asks for something.
type Caller struct {
	Role   vaultgen.MeRole
	ID     string // of the key of a co-admin or client
	Name   string
	Rights vaultgen.CoadminRights
	// browser is the signed-in browser of the owner, passkey the one that answered in it last.
	browser, passkey string
	// early is a browser that signed in before the vault was opened: it may only open it.
	early bool
	// standing is the approval of the owner by which the vault itself grants something.
	standing string
}

func (c Caller) owner() bool { return c.Role == vaultgen.RoleOwner }

// Said names the caller for the log of the machine.
func (c Caller) Said() string { return c.said() }

// said names the caller in the log and on the page.
func (c Caller) said() string {
	if c.standing != "" {
		return byStanding
	}
	switch c.Role {
	case vaultgen.RoleOwner:
		return "owner"
	case vaultgen.RoleCoadmin:
		return c.Name + " (co-admin)"
	case vaultgen.RoleClient:
		return c.Name
	}
	return "nobody"
}

func onlyOwner(c Caller) error {
	if !c.owner() {
		return denied("only the owner of the vault can do this")
	}
	if c.early {
		return ErrNotOpened
	}
	return nil
}

// ownerOrCoadmin lets in those who may see the vault from the inside.
func ownerOrCoadmin(c Caller) error {
	if !c.owner() && c.Role != vaultgen.RoleCoadmin {
		return denied("this is for the owner of the vault and its co-admins")
	}
	if c.early {
		return ErrNotOpened
	}
	return nil
}

// Options configure Open.
type Options struct {
	Dir     string // its own folder, for nobody else to read
	Origin  string // the address of its page, https://vault.example.com: passkeys are bound to it
	Version string
	Now     func() time.Time
	// FastKDF makes the passphrase cheap to try, for tests.
	FastKDF bool
}

// Vault is the service behind the API.
type Vault struct {
	Version string
	Origin  string
	rpID    string
	now     func() time.Time // the time of day, without the reading that stands still while a machine sleeps
	steady  func() time.Time // for how long something took: nobody can put it back
	kdf     kdfParams
	drivers map[string]driver.Driver
	order   []string // the kinds, as they were added
	path    string   // of its file
	lock    *os.File // keeps a second vault out of the folder

	mu     sync.Mutex
	key    *[32]byte // the data key; nil while the vault is locked
	state  *state    // what it knows; nil until it was opened. A change makes a new one
	header header    // of its file
	inFile [32]byte  // a hash of the file as the vault wrote or read it last
	// fileSize is how long it was then: of anything longer nobody has to read more.
	fileSize int64
	first    []byte // the file as it was at the start, until the vault is opened
	// fileKey seals the file, and nothing else. It stays when the vault is locked.
	fileKey    []byte
	unsaved    error                // why the last change is not in the file
	began      int64                // how long the log was when it was opened
	early      []vaultgen.LogEntry  // what was to be said before the vault was opened
	said       map[string]time.Time // when it said what it does not say each time
	setupCode  string
	wrong      map[string]guesses // passphrases that were wrong, by who tried them
	challenges map[string]*challenge
	signInKey  [32]byte             // makes the challenges for signing in, new after every start
	signedIn   map[string]time.Time // those that were used, until they end
	browsers   map[[32]byte]browser
	// confirmations are operations that wait for the owner's passkey.
	confirmations map[string]waiting
	making        map[string]bool      // accesses whose account this process is making
	trials        map[string]bool      // co-admins that are trying a login right now
	until         map[string]time.Time // when an access is over by the steady clock, since it was seen first
	beside        sync.WaitGroup       // what goes on although nobody waits for it: accounts and passwords

	// changing lets one change happen at a time.
	changing sync.Mutex
	closed   bool // with changing: its file is none of its business any more
	// trying lets one passphrase be tried at a time: each try takes 128 MB on purpose.
	trying sync.Mutex
	// turns keep things at one service from getting into each other's way.
	turns map[string]*turn
	// patience is how long whoever ends something waits for the services.
	patience time.Duration
}

type browser struct {
	id      string
	passkey string // the one that answered in it last
	since   time.Time
}

// guesses are wrong passphrases, one after the other.
type guesses struct {
	n         int
	notBefore time.Time
}

// turn is what goes on at one service.
type turn struct {
	round sync.Mutex   // one round of the clean-up at a time works on its accounts
	login sync.RWMutex // whoever uses the admin login, and whoever changes it
	// stands says that somebody waits in line to change it.
	stands atomic.Bool
}

// Open opens the vault in its folder; it is locked, or new.
func Open(o Options) (*Vault, error) {
	address, err := url.Parse(o.Origin)
	if err != nil || address.Host == "" || address.Path != "" || (address.Scheme != "https" && !(address.Scheme == "http" && address.Hostname() == "localhost")) {
		return nil, fmt.Errorf("the address of the vault's page must be https://host, or http://localhost:port to try it: %q", o.Origin)
	}
	if err := os.MkdirAll(o.Dir, 0o700); err != nil {
		return nil, err
	}
	lock, err := alone(filepath.Join(o.Dir, "vault.lock"))
	if err != nil {
		return nil, fmt.Errorf("the vault's folder %s: %w", o.Dir, err)
	}
	v := &Vault{Version: o.Version, Origin: address.Scheme + "://" + address.Host, rpID: address.Hostname(), kdf: slowKDF, path: filepath.Join(o.Dir, fileName), lock: lock,
		drivers: map[string]driver.Driver{}, challenges: map[string]*challenge{}, browsers: map[[32]byte]browser{}, confirmations: map[string]waiting{}, making: map[string]bool{}, until: map[string]time.Time{}, steady: time.Now, signedIn: map[string]time.Time{},
		wrong: map[string]guesses{}, said: map[string]time.Time{}, trials: map[string]bool{}, turns: map[string]*turn{}, patience: 5 * time.Second}
	if err := v.readFile(); err != nil {
		lock.Close()
		return nil, fmt.Errorf("the vault's file %s: %w", v.path, err)
	}
	if _, err := rand.Read(v.signInKey[:]); err != nil {
		return nil, err
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	v.now = func() time.Time { return o.Now().Round(0) }
	if o.FastKDF {
		v.kdf = fastKDF
	}
	v.AddDriver(driver.Manual{})
	if v.isNew() {
		v.setupCode = random(5)
	}
	return v, nil
}

// AddDriver makes a kind of service known.
func (v *Vault) AddDriver(d driver.Driver) {
	if v.drivers[d.Kind()] == nil {
		v.order = append(v.order, d.Kind())
	}
	v.drivers[d.Kind()] = keyed{Driver: d, v: v}
}

// Close locks the vault. Its file has what it knows for the next start.
// Afterwards another one may work with that file, so this one writes nothing any more.
func (v *Vault) Close() error {
	v.settled()
	v.forget()
	v.changing.Lock()
	defer v.changing.Unlock()
	if v.closed {
		return nil
	}
	_, err := v.keepFile()
	v.closed = true
	return errors.Join(err, v.lock.Close())
}

// State says how the vault is, to anybody.
func (v *Vault) State(context.Context) vaultgen.State {
	out := vaultgen.State{State: vaultgen.StateLocked, Version: v.Version, Passkeys: len(v.doors()) > 0, Opened: v.Opened()}
	switch {
	case v.isOpen():
		out.State = vaultgen.StateOpen
	case v.isNew():
		out.State = vaultgen.StateNew
	}
	return out
}

func (v *Vault) isOpen() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.key != nil
}

// Opened says whether the vault was opened since it was started. It knows nobody before that.
func (v *Vault) Opened() bool {
	_, err := v.knows()
	return err == nil
}

// Me says who the caller is.
func (v *Vault) Me(_ context.Context, c Caller) (vaultgen.Me, error) {
	out := vaultgen.Me{Role: c.Role}
	if out.Role == "" {
		out.Role = vaultgen.RoleNone
	}
	if c.Name != "" {
		out.Name = &c.Name
	}
	if c.owner() {
		v.mu.Lock()
		saved := v.header.Saved
		v.mu.Unlock()
		out.SavedAt, out.Problem = someTime(saved), someText(v.problem())
	}
	if c.Role == vaultgen.RoleCoadmin {
		now, err := v.knows()
		if err != nil {
			return out, err
		}
		n, may := now.grantedToday(c.ID, v.now()), now.inSentences(c.Rights)
		out.Rights, out.May, out.GrantedToday = &c.Rights, &may, &n
	}
	return out, nil
}

/* ---- signed-in browsers: they are only in memory, so a start signs everybody out ---- */

// browserStays is how long a browser stays signed in. Signing in only shows things: what hands out
// power asks for the passkey each time.
const browserStays = 12 * time.Hour

// isOver is so as well when the clock was put back: nobody can tell then how long it has been.
func (b browser) isOver(now time.Time) bool {
	return now.Sub(b.since) > browserStays || b.since.Sub(now) > time.Minute
}

// newBrowser signs one in: nothing when the passkey was removed while it answered.
func (v *Vault) newBrowser(passkey string) string {
	token := random(32)
	v.mu.Lock()
	defer v.mu.Unlock()
	if passkey != "" && !v.counts(passkey) {
		return ""
	}
	for hash, b := range v.browsers {
		if b.isOver(v.now()) {
			delete(v.browsers, hash)
		}
	}
	v.browsers[sha256.Sum256([]byte(token))] = browser{id: random(8), passkey: passkey, since: v.now()}
	return token
}

// Browser says who a browser with this token is.
func (v *Vault) Browser(token string) Caller {
	v.mu.Lock()
	defer v.mu.Unlock()
	b, ok := v.browsers[sha256.Sum256([]byte(token))]
	if !ok || b.isOver(v.now()) {
		return Caller{Role: vaultgen.RoleNone}
	}
	return Caller{Role: vaultgen.RoleOwner, browser: b.id, passkey: b.passkey, early: v.state == nil}
}

// answered remembers which passkey answered in a browser: when that one is removed, whoever holds
// it is signed out.
func (v *Vault) answered(id, passkey string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	for hash, b := range v.browsers {
		if b.id == id && !v.counts(passkey) { // it was removed while it answered
			delete(v.browsers, hash)
		} else if b.id == id {
			b.passkey = passkey
			v.browsers[hash] = b
		}
	}
}

// signOutAll forgets the browsers in which a passkey answered.
func (v *Vault) signOutAll(passkey string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	for hash, b := range v.browsers {
		if b.passkey == passkey {
			delete(v.browsers, hash)
		}
	}
}

// SignOut forgets a browser.
func (v *Vault) SignOut(token string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	delete(v.browsers, sha256.Sum256([]byte(token)))
}

/* ---- small things ---- */

func random(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err) // without randomness nothing here is safe
	}
	return hex.EncodeToString(b)
}

func newID(prefix string) string { return prefix + "_" + random(8) }

func same(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// someTime and someText leave out what there is not.
func someTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	t = t.UTC()
	return &t
}

func someText(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func counted(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func deref[T any](p *T, or T) T {
	if p == nil {
		return or
	}
	return *p
}

// quotes would let a name end the quotes around it, and go on as if the vault spoke.
var quotes = strings.NewReplacer("“", "'", "”", "'", "„", "'", "«", "'", "»", "'", `"`, "'")

// title makes a name fit for one line of a page and a log, whoever wrote it.
func title(what, text string, most int) (string, error) {
	text = quotes.Replace(driver.OneLine(text))
	if text == "" {
		return "", invalid("%s is missing", what)
	}
	if len([]rune(text)) > most {
		return "", invalid("%s is longer than %d characters", what, most)
	}
	return text, nil
}

// LastEntry is the number of the newest line of the log.
func (v *Vault) LastEntry(context.Context) int64 {
	now, err := v.knows()
	if err != nil {
		return 0
	}
	return now.Entries
}

// EntriesAfter lists what was written after an entry and since the vault was opened, oldest first,
// for the audit log.
func (v *Vault) EntriesAfter(_ context.Context, after int64) ([]vaultgen.LogEntry, error) {
	now, err := v.knows()
	if err != nil {
		return nil, nil // there is nothing yet
	}
	v.mu.Lock()
	began := v.began
	v.mu.Unlock()
	return now.Log[now.upTo(max(after, began)+1):], nil
}

// upTo says how many lines of the log come before one.
func (s *state) upTo(seq int64) int {
	return sort.Search(len(s.Log), func(i int) bool { return s.Log[i].Seq >= seq })
}

// Log lists what happened, newest first.
func (v *Vault) Log(_ context.Context, c Caller, before int64, limit int) ([]vaultgen.LogEntry, error) {
	if err := ownerOrCoadmin(c); err != nil {
		return nil, err
	}
	now, err := v.knows()
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	end := len(now.Log)
	if before > 0 {
		end = now.upTo(before)
	}
	out := append([]vaultgen.LogEntry{}, now.Log[max(0, end-limit):end]...)
	slices.Reverse(out)
	return out, nil
}
