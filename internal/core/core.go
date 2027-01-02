// Package core holds AIPM's storage and business rules. REST handlers, MCP tools and
// agent hooks are all thin layers over Service.
package core

import (
	"context"
	"crypto/rand"
	"database/sql"
	_ "embed"
	"encoding/base32"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/integrations"
	"github.com/7c/aipm/internal/vaultlink"
	"github.com/7c/aipm/internal/ver"
)

//go:embed schema.sql
var schemaSQL string

// Error is a failure with an HTTP status and a stable code.
type Error struct {
	Status  int
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Message }

func errBad(format string, a ...any) *Error {
	return &Error{http.StatusBadRequest, "bad_request", fmt.Sprintf(format, a...)}
}
func errNotFound(format string, a ...any) *Error {
	return &Error{http.StatusNotFound, "not_found", fmt.Sprintf(format, a...)}
}
func errConflict(format string, a ...any) *Error {
	return &Error{http.StatusConflict, "conflict", fmt.Sprintf(format, a...)}
}

// Forbidden is returned when a human-only action is attempted by an agent.
func Forbidden(msg string) *Error { return &Error{http.StatusForbidden, "forbidden", msg} }

// Unauthorized is returned when credentials are missing or wrong.
func Unauthorized(msg string) *Error { return &Error{http.StatusUnauthorized, "unauthorized", msg} }

// Service is the single entry point to AIPM state.
type Service struct {
	Version string
	// Published is the newest version that was out before this one. A server on the way to its
	// next version asks machines to have this one, since that is what there is to install.
	Published string
	// AgentsSince is the oldest version that gives agents what this build gives them, and
	// PublishedAgentsSince the same for Published: a machine on that version misses nothing.
	AgentsSince, PublishedAgentsSince string
	DataDir                           string
	Host                              string // name of the machine the server runs on

	db  *sql.DB
	bus *Bus
	now func() time.Time

	// HookWait is how long one idle-waiter poll is held open; Linger is how long a session
	// stays "listening" between two polls.
	HookWait time.Duration
	Linger   time.Duration

	mu          sync.Mutex
	waiters     map[string]map[*waiter]struct{} // project id -> connected waiters
	listenCount map[string]int                  // session id -> connected waiters
	announced   map[string]bool                 // session id -> reported as listening
	linger      map[string]*time.Timer          // session id -> pending "stopped listening" timer

	// credsChanged is closed, and replaced, each time a credential stops being valid.
	credsMu      sync.Mutex
	credsChanged chan struct{}

	pairings pairings

	vault     *vaultlink.Link
	vaultSync sync.Mutex // one look at the vault at a time, and nothing is asked or connected meanwhile
	// vaultLost are the public keys of asks whose answer never came. If the vault has them, they are
	// taken back at the next look. Held under vaultSync.
	vaultLost []string

	// Exec starts an external command for wake and queue delivery, and LookPath finds the
	// agent CLIs; both are replaceable in tests.
	Exec     func(dir string, logPath string, name string, args ...string) error
	LookPath func(name string) (string, error)
	// Output runs a command that answers at once and returns what it prints.
	Output func(ctx context.Context, name string, args ...string) (string, error)

	agyAsked time.Time // when agy last said which conversations are open; only Reap uses it
}

// Options configure Open.
type Options struct {
	DataDir string
	Version string
	Now     func() time.Time
}

// Open opens (and if needed creates) the database in opts.DataDir.
func Open(opts Options) (*Service, error) {
	if opts.DataDir == "" {
		return nil, fmt.Errorf("data dir is required")
	}
	if err := os.MkdirAll(opts.DataDir, 0o700); err != nil {
		return nil, err
	}
	dsn := "file:" + filepath.Join(opts.DataDir, "aipm.db") +
		"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// One connection serializes all access, which keeps SQLite simple and correct here.
	db.SetMaxOpenConns(1)
	err = migrate(db)
	if err == nil {
		_, err = db.Exec(browserIDsSQL + planRepairSQL + sameFormSQL(timesWrittenShort))
	}
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("prepare database: %w", err)
	}
	host, _ := os.Hostname()
	s := &Service{
		Version:     opts.Version,
		Published:   ver.Published,
		AgentsSince: ver.AgentsSince, PublishedAgentsSince: ver.PublishedAgentsSince,
		DataDir:      opts.DataDir,
		Host:         normalizeHost(host),
		db:           db,
		bus:          newBus(),
		now:          opts.Now,
		HookWait:     50 * time.Second,
		Linger:       3 * time.Second,
		waiters:      map[string]map[*waiter]struct{}{},
		listenCount:  map[string]int{},
		announced:    map[string]bool{},
		linger:       map[string]*time.Timer{},
		Exec:         execDetached,
		LookPath:     findAgent,
		Output:       runForOutput,
		credsChanged: make(chan struct{}),
		vault:        vaultlink.Open(opts.DataDir),
	}
	s.pairings.init()
	if s.now == nil {
		s.now = func() time.Time { return time.Now().UTC() }
	}
	return s, nil
}

// findAgent finds the program of an agent, also where only an editor has it.
func findAgent(name string) (string, error) {
	home, _ := os.UserHomeDir()
	return integrations.FindAgent(name, home, exec.LookPath)
}

// Close releases the database.
func (s *Service) Close() error { return s.db.Close() }

// Bus exposes the live event bus.
func (s *Service) Bus() *Bus { return s.bus }

// q is satisfied by *sql.DB and *sql.Tx.
type q interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// txn is a write transaction that also collects events to publish after commit.
type txn struct {
	*sql.Tx
	s      *Service
	events []gen.Event
	after  []func()
}

// write runs fn in a transaction. Events emitted through t.emit are published only if the
// transaction commits; t.after callbacks run after that.
func (s *Service) write(ctx context.Context, fn func(t *txn) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	t := &txn{Tx: tx, s: s}
	if err := fn(t); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, ev := range t.events {
		s.bus.Publish(ev)
	}
	for _, f := range t.after {
		f()
	}
	return nil
}

func newID(prefix string) string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return prefix + "_" + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b[:]))
}

// stored is how a time is written into the database: in UTC and always with nine digits behind
// the second. The database compares and sorts times as text, and only text of one length sorts as
// the moments do: with the zeros at the end cut off, "...00.04Z" came after "...00.049Z".
const stored = "2006-01-02T15:04:05.000000000Z07:00"

func ts(t time.Time) string { return t.UTC().Format(stored) }

func parseTS(v string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, v)
	if err != nil {
		return time.Time{}
	}
	return t
}

// tsOrNull is a time as stored, or NULL.
func tsOrNull(t *time.Time) any {
	if t == nil {
		return nil
	}
	return ts(*t)
}

func parseTSPtr(v sql.NullString) *time.Time {
	if !v.Valid || v.String == "" {
		return nil
	}
	t := parseTS(v.String)
	return &t
}

func strPtr(v sql.NullString) *string {
	if !v.Valid {
		return nil
	}
	s := v.String
	return &s
}

func nullStr(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

func ptr[T any](v T) *T { return &v }

func deref[T any](p *T, def T) T {
	if p == nil {
		return def
	}
	return *p
}

// normalizeHost is the one form machine names are stored and compared in: lower case, without
// the ".local" suffix macOS adds.
func normalizeHost(h string) string {
	h = strings.ToLower(strings.TrimSpace(h))
	h = strings.TrimSuffix(h, ".local")
	if h == "" {
		return "localhost"
	}
	return h
}

func shortHost(h string) string { return normalizeHost(h) }

// isBad reports whether err says that what was sent makes no sense.
func isBad(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == http.StatusBadRequest
}

// isNotFound reports whether err is the not-found failure of a lookup.
func isNotFound(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == http.StatusNotFound
}
