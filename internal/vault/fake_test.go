package vault

import (
	"cmp"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/7c/aipm/internal/vault/driver"
)

// fakeDriver is a service in memory. Its rights are a number, its ceiling the highest one.
type fakeDriver struct {
	mu       sync.Mutex
	accounts map[string]string // name to rights
	down     error
	// stall holds every end back until it is closed.
	stall chan struct{}
	kind  string
	// onCreate runs in the middle of making an account.
	onCreate func()
	calls    []string
	seen     []string // the addresses that were given an admin login
	keyed    bool     // it has no password: the vault signs in with a key of its own
	keys     map[string]string
	until    time.Time
	open     map[string]int // connections of each account
	stuck    []string       // accounts that it cannot remove
	ended    driver.Values  // the admin login with which one was removed last
	pass     string         // the password of the admin, admin-pass at first
	// onRenew runs instead of taking a new password at once; take does that.
	onRenew func(take func()) error
	made    int    // passwords
	left    string // what stays of an account that is gone
}

var errDown = errors.New("not reachable")

func newFake() *fakeDriver { return &fakeDriver{accounts: map[string]string{}} }

func (f *fakeDriver) Kind() string {
	if f.kind != "" {
		return f.kind
	}
	return "fake"
}
func (*fakeDriver) Title() string   { return "Fake" }
func (*fakeDriver) Example() string { return "db1.example.com:3306" }
func (*fakeDriver) LoginFields() []driver.Field {
	return []driver.Field{{Name: "user", Title: "User", Required: true}, {Name: "password", Title: "Password", Secret: true, Required: true}, {Name: "way", Title: "Way", Long: true}}
}
func (f *fakeDriver) Login(v driver.Values) (driver.Values, error) {
	return driver.Fill(f.LoginFields(), v)
}
func (f *fakeDriver) Key(seed []byte) (driver.Values, string) {
	if !f.keyed {
		return nil, ""
	}
	return driver.Values{"key": hex.EncodeToString(seed)}, "let in " + hex.EncodeToString(seed[:4])
}
func (f *fakeDriver) NewPassword(v driver.Values) (driver.Values, error) {
	switch {
	case f.keyed:
		return nil, driver.ErrNoPassword
	case v["user"] == "root":
		return nil, errors.New("root is the account of the server itself")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.made++
	out := maps.Clone(v)
	if out != nil {
		out["password"] = fmt.Sprintf("made-%d", f.made)
	}
	return out, nil
}

func (f *fakeDriver) Renew(ctx context.Context, t driver.Target, next driver.Values) error {
	take := func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.pass = next["password"]
	}
	f.mu.Lock()
	f.calls = append(f.calls, "renew")
	err := errors.Join(ctx.Err(), f.down, f.takes(t))
	f.mu.Unlock()
	if err != nil {
		return err
	}
	if f.onRenew != nil {
		return f.onRenew(take)
	}
	take()
	return nil
}

func (*fakeDriver) Connects(v driver.Values) string { return "By way of " + v["way"] }
func (*fakeDriver) RightsFields() []driver.Field {
	return []driver.Field{{Name: "level", Title: "Level", Required: true, Choices: []driver.Choice{{Value: "1", Title: "Little"}, {Value: "2", Title: "Much"}, {Value: "3", Title: "All"}}}}
}
func (f *fakeDriver) CeilingFields() []driver.Field  { return f.RightsFields() }
func (*fakeDriver) Address(a string) (string, error) { return a, nil }
func (f *fakeDriver) Rights(v driver.Values) (driver.Values, error) {
	return driver.Fill(f.RightsFields(), v)
}
func (f *fakeDriver) Ceiling(v driver.Values) (driver.Values, error) { return f.Rights(v) }
func (*fakeDriver) Within(r, c driver.Values) error {
	if r["level"] > c["level"] {
		return fmt.Errorf("level %s is more than %s", r["level"], c["level"])
	}
	return nil
}
func (*fakeDriver) Gives(v driver.Values) []string { return []string{"Level " + v["level"]} }

func (f *fakeDriver) Check(_ context.Context, t driver.Target) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seen = append(f.seen, t.Address)
	if f.down != nil {
		return f.down
	}
	return f.takes(t)
}

// takes checks the password of the admin, and the vault's own key: it is always the same one for an address.
func (f *fakeDriver) takes(t driver.Target) error {
	if pass, ok := t.Login["password"]; ok && pass != cmp.Or(f.pass, "admin-pass") {
		return errors.New("access denied")
	}
	switch key := t.Login["key"]; {
	case !f.keyed && key != "":
		return errors.New("a key that nobody asked for")
	case !f.keyed:
		return nil
	case len(key) != 64:
		return errors.New("no key")
	case f.keys[t.Address] == "":
		if f.keys == nil {
			f.keys = map[string]string{}
		}
		f.keys[t.Address] = key
	case f.keys[t.Address] != key:
		return errors.New("another key than before")
	}
	return nil
}

func (f *fakeDriver) Create(ctx context.Context, t driver.Target, account string, rights driver.Values, until time.Time) (driver.Values, error) {
	if f.onCreate != nil {
		f.onCreate()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "create "+account)
	if err := errors.Join(ctx.Err(), f.down); err != nil {
		return nil, err
	}
	if err := f.takes(t); err != nil {
		return nil, err
	}
	f.until = until
	f.accounts[account] = rights["level"]
	return driver.Values{"user": account, "password": "made-for-" + account, "address": t.Address}, nil
}

func (f *fakeDriver) End(ctx context.Context, t driver.Target, account string, _ driver.Values) error {
	f.mu.Lock()
	stall := f.stall
	f.mu.Unlock()
	if stall != nil {
		<-stall
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "end "+account)
	if err := errors.Join(ctx.Err(), f.down); err != nil {
		return err
	}
	if err := f.takes(t); err != nil {
		return err
	}
	if slices.Contains(f.stuck, account) {
		return errors.New("this one holds on")
	}
	f.ended = t.Login
	delete(f.accounts, account)
	if f.left != "" {
		return fmt.Errorf("at the service: %w", driver.Left(f.left))
	}
	return nil
}

func (f *fakeDriver) List(_ context.Context, t driver.Target) ([]driver.Account, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []driver.Account
	for name := range f.accounts {
		if strings.HasPrefix(name, driver.Prefix) {
			out = append(out, driver.Account{Name: name, Connections: f.open[name]})
		}
	}
	return out, errors.Join(f.down, f.takes(t))
}

func (f *fakeDriver) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.accounts)
}
