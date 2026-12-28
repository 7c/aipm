// Package vault keeps the admin logins of databases and servers and makes small, temporary
// accounts for projects. No agent ever sees an admin login.
//
// Three things hold it together. The logins are sealed with a key that is only in memory, and only
// while the vault is open (seal.go). What hands out power is confirmed by the owner with a passkey,
// and the vault then does exactly what it had shown (confirm.go). And a co-admin, an agent that may
// offer or grant without the owner, is held to limits that only the owner sets (rights.go).
package vault

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/vault/driver"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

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

var errLocked = fail(423, "locked", "the vault is locked: its owner has to open it with the passphrase")

// Caller is who asks for something.
type Caller struct {
	Role   vaultgen.MeRole
	ID     string // of the key of a co-admin or client
	Name   string
	Rights vaultgen.CoadminRights
	// browser is the signed-in browser of the owner, passkey the one that answered in it last.
	browser, passkey string
	// entry is a hash of all that the file said about the key when the call came in.
	entry string
}

func (c Caller) owner() bool { return c.Role == vaultgen.RoleOwner }

// Said names the caller for the log of the machine.
func (c Caller) Said() string { return c.said() }

// said names the caller in the log and on the page.
func (c Caller) said() string {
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
	return nil
}

// ownerOrCoadmin lets in those who may see the vault from the inside.
func ownerOrCoadmin(c Caller) error {
	if !c.owner() && c.Role != vaultgen.RoleCoadmin {
		return denied("this is for the owner of the vault and its co-admins")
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
	db      *sql.DB
	now     func() time.Time
	kdf     kdfParams
	drivers map[string]driver.Driver
	order   []string // the kinds, as they were added

	mu       sync.Mutex
	key      *[32]byte // the data key; nil while the vault is locked
	register *register // what is valid, see register.go; nil until the vault was opened once. A change makes a new one
	copy     []byte    // of the register, sealed, as the vault wrote it into the file last
	// registerKey seals that copy, and nothing else. It stays when the vault is locked.
	registerKey []byte
	turn        uint64 // counts how often the register changed in here
	setupCode   string
	wrong       map[string]guesses        // passphrases that were wrong, by who tried them
	asked       map[string]askedMeanwhile // requests that came before that
	dropped     map[string]string         // what was taken away before that, and by whom
	challenges  map[string]*challenge
	signInKey   [32]byte             // makes the challenges for signing in, new after every start
	signedIn    map[string]time.Time // those that were used, until they end
	browsers    map[[32]byte]browser
	// confirmations are operations that wait for the owner's passkey.
	confirmations map[string]waiting
	making        map[string]bool // accesses whose account this process is making

	// changing lets one change of the register happen at a time.
	changing sync.Mutex
	// trying lets one passphrase be tried at a time: each try takes 128 MB on purpose.
	trying sync.Mutex
	// turns keep two rounds of the clean-up from working on the accounts of one service.
	turns map[string]*sync.Mutex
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

// Open opens the vault in its folder; it is locked, or new.
func Open(o Options) (*Vault, error) {
	address, err := url.Parse(o.Origin)
	if err != nil || address.Host == "" || address.Path != "" || (address.Scheme != "https" && !(address.Scheme == "http" && address.Hostname() == "localhost")) {
		return nil, fmt.Errorf("the address of the vault's page must be https://host, or http://localhost:port to try it: %q", o.Origin)
	}
	if err := os.MkdirAll(o.Dir, 0o700); err != nil {
		return nil, err
	}
	file := filepath.Join(o.Dir, "vault.db")
	// SQLite gives its other files the rights of this one.
	if f, err := os.OpenFile(file, os.O_CREATE|os.O_RDWR, 0o600); err != nil {
		return nil, err
	} else {
		f.Close()
	}
	db, err := sql.Open("sqlite", "file:"+file+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=synchronous(FULL)&_pragma=secure_delete(1)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := prepare(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("the vault's database %s: %w", file, err)
	}
	v := &Vault{Version: o.Version, Origin: address.Scheme + "://" + address.Host, rpID: address.Hostname(), db: db, now: o.Now, kdf: slowKDF,
		drivers: map[string]driver.Driver{}, challenges: map[string]*challenge{}, browsers: map[[32]byte]browser{}, confirmations: map[string]waiting{}, making: map[string]bool{}, signedIn: map[string]time.Time{},
		wrong: map[string]guesses{}, asked: map[string]askedMeanwhile{}, dropped: map[string]string{}, turns: map[string]*sync.Mutex{}, patience: 5 * time.Second}
	if _, err := rand.Read(v.signInKey[:]); err != nil {
		return nil, err
	}
	if v.now == nil {
		v.now = func() time.Time { return time.Now().UTC() }
	}
	if o.FastKDF {
		v.kdf = fastKDF
	}
	v.AddDriver(driver.Manual{})
	if v.isNew(context.Background()) {
		v.setupCode = random(5)
	}
	return v, nil
}

// schemaVersion is raised when what the tables hold changes.
const schemaVersion = 4

func prepare(db *sql.DB) error {
	var version, tables, used int
	if err := db.QueryRow(`SELECT (SELECT user_version FROM pragma_user_version), (SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'vault')`).Scan(&version, &tables); err != nil {
		return err
	}
	if version > schemaVersion {
		return errors.New("a newer version of aipm wrote it: start that one")
	}
	if version < schemaVersion && tables > 0 {
		if err := db.QueryRow(`SELECT COUNT(*) FROM vault`).Scan(&used); err != nil {
			return err
		}
		if used > 0 {
			return errors.New("it is from before the first release of the vault, which cannot use it: end what is open there with the version that made it, then move the folder away and set the vault up again")
		}
		for _, name := range []string{"log", "accesses", "requests", "packages", "services", "keys", "passkeys", "vault"} { // all empty
			if _, err := db.Exec(`DROP TABLE IF EXISTS ` + name); err != nil {
				return err
			}
		}
	}
	if _, err := db.Exec(schema + fmt.Sprintf(`PRAGMA user_version = %d;`, schemaVersion)); err != nil {
		return err
	}
	return noTriggers(db)
}

// noTriggers refuses a file that does things by itself: the vault puts nothing like that into it.
func noTriggers(db *sql.DB) error {
	if found, err := ownWill(context.Background(), db); err != nil {
		return err
	} else if len(found) > 0 {
		return errors.New("somebody put a trigger or a view into it, which the vault never does: look into who can write there, and use a copy from before")
	}
	return nil
}

// ownWill gives the statements that take the triggers and views out of a file.
func ownWill(ctx context.Context, q querier) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT 'DROP ' || type || ' "' || replace(name, '"', '""') || '"' FROM sqlite_master WHERE type IN ('trigger', 'view')`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var one string
		if err := rows.Scan(&one); err != nil {
			return nil, err
		}
		out = append(out, one)
	}
	return out, rows.Err()
}

// AddDriver makes a kind of service known.
func (v *Vault) AddDriver(d driver.Driver) {
	if v.drivers[d.Kind()] == nil {
		v.order = append(v.order, d.Kind())
	}
	v.drivers[d.Kind()] = keyed{Driver: d, v: v}
}

// Close locks the vault and closes its database, which has what is valid for the next start.
func (v *Vault) Close() error {
	_ = v.change(context.Background(), func(t *change) error { return t.keepCopy(context.Background()) })
	v.forget()
	return v.db.Close()
}

// State says how the vault is, to anybody.
func (v *Vault) State(ctx context.Context) vaultgen.State {
	n, err := v.countPasskeys(ctx)
	out := vaultgen.State{State: vaultgen.StateLocked, Version: v.Version, Passkeys: n > 0 || err != nil, Opened: v.knows()}
	switch {
	case v.isOpen():
		out.State = vaultgen.StateOpen
	case v.isNew(ctx):
		out.State = vaultgen.StateNew
	}
	return out
}

func (v *Vault) isOpen() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.key != nil
}

// Me says who the caller is.
func (v *Vault) Me(ctx context.Context, c Caller) (vaultgen.Me, error) {
	out := vaultgen.Me{Role: c.Role}
	if out.Role == "" {
		out.Role = vaultgen.RoleNone
	}
	if c.Name != "" {
		out.Name = &c.Name
	}
	if c.Role == vaultgen.RoleCoadmin {
		n, err := v.grantedToday(ctx, v.db, c.ID)
		if err != nil {
			return out, err
		}
		may := v.inSentences(ctx, c.Rights)
		out.Rights, out.May, out.GrantedToday = &c.Rights, &may, &n
	}
	return out, nil
}

/* ---- signed-in browsers: they are only in memory, so a start signs everybody out ---- */

// browserStays is how long a browser stays signed in. Signing in only shows things: what hands out
// power asks for the passkey each time.
const browserStays = 12 * time.Hour

func (v *Vault) newBrowser(passkey string) string {
	token := random(32)
	v.mu.Lock()
	defer v.mu.Unlock()
	for hash, b := range v.browsers {
		if v.now().Sub(b.since) > browserStays {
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
	if !ok || v.now().Sub(b.since) > browserStays {
		return Caller{Role: vaultgen.RoleNone}
	}
	return Caller{Role: vaultgen.RoleOwner, browser: b.id, passkey: b.passkey}
}

// answered remembers which passkey answered in a browser: when that one is removed, whoever holds
// it is signed out.
func (v *Vault) answered(id, passkey string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	for hash, b := range v.browsers {
		if b.id == id {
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

func ts(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

func parseTS(s string) time.Time {
	t, _ := time.Parse(time.RFC3339, s)
	return t
}

func timePtr(s sql.NullString) *time.Time {
	if !s.Valid || s.String == "" {
		return nil
	}
	t := parseTS(s.String)
	return &t
}

func textPtr(s sql.NullString) *string {
	if !s.Valid || s.String == "" {
		return nil
	}
	return &s.String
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

// tx runs fn in a transaction.
func (v *Vault) tx(ctx context.Context, fn func(t *sql.Tx) error) error {
	t, err := v.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(t); err != nil {
		return errors.Join(err, ignoreDone(t.Rollback()))
	}
	return t.Commit()
}

func ignoreDone(err error) error {
	if errors.Is(err, sql.ErrTxDone) {
		return nil
	}
	return err
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// note writes one line of the log. The sentence is the vault's, never an agent's.
func (v *Vault) note(ctx context.Context, db execer, by Caller, action, project, format string, args ...any) error {
	who := by.said()
	if by.Role == "" {
		who = "vault"
	}
	_, err := db.ExecContext(ctx, `INSERT INTO log (at, by, action, summary, project) VALUES (?, ?, ?, ?, ?)`,
		ts(v.now()), who, action, fmt.Sprintf(format, args...), project)
	return err
}

// LastEntry is the number of the newest line of the log.
func (v *Vault) LastEntry(ctx context.Context) int64 {
	var n int64
	_ = v.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), 0) FROM log`).Scan(&n)
	return n
}

// EntriesAfter lists what was written after an entry, oldest first, for the audit log.
func (v *Vault) EntriesAfter(ctx context.Context, after int64) ([]vaultgen.LogEntry, error) {
	return v.entries(ctx, `WHERE seq > ? ORDER BY seq LIMIT 1000`, after)
}

// Log lists what happened, newest first.
func (v *Vault) Log(ctx context.Context, c Caller, before int64, limit int) ([]vaultgen.LogEntry, error) {
	if err := ownerOrCoadmin(c); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if before <= 0 {
		before = 1 << 62
	}
	return v.entries(ctx, `WHERE seq < ? ORDER BY seq DESC LIMIT ?`, before, limit)
}

func (v *Vault) entries(ctx context.Context, where string, args ...any) ([]vaultgen.LogEntry, error) {
	rows, err := v.db.QueryContext(ctx, `SELECT seq, at, by, action, summary, project FROM log `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []vaultgen.LogEntry{}
	for rows.Next() {
		var e vaultgen.LogEntry
		var at, project string
		if err := rows.Scan(&e.Seq, &at, &e.By, &e.Action, &e.Summary, &project); err != nil {
			return nil, err
		}
		e.At = parseTS(at)
		if project != "" {
			e.Project = &project
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
