package vault

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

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
}

var errDown = errors.New("not reachable")

func newFake() *fakeDriver { return &fakeDriver{accounts: map[string]string{}} }

func (f *fakeDriver) Kind() string {
	if f.kind != "" {
		return f.kind
	}
	return "fake"
}
func (*fakeDriver) Title() string { return "Fake" }
func (*fakeDriver) LoginFields() []driver.Field {
	return []driver.Field{{Name: "user", Title: "User", Required: true}, {Name: "password", Title: "Password", Secret: true, Required: true}, {Name: "way", Title: "Way", Long: true}}
}
func (f *fakeDriver) Login(v driver.Values) (driver.Values, error) {
	return driver.Fill(f.LoginFields(), v)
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
	if t.Login["password"] != "admin-pass" {
		return errors.New("access denied")
	}
	return nil
}

func (f *fakeDriver) Create(_ context.Context, t driver.Target, account string, rights driver.Values) (driver.Values, error) {
	if f.onCreate != nil {
		f.onCreate()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "create "+account)
	if f.down != nil {
		return nil, f.down
	}
	f.accounts[account] = rights["level"]
	return driver.Values{"user": account, "password": "made-for-" + account, "address": t.Address}, nil
}

func (f *fakeDriver) End(_ context.Context, _ driver.Target, account string, _ driver.Values) error {
	f.mu.Lock()
	stall := f.stall
	f.mu.Unlock()
	if stall != nil {
		<-stall
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "end "+account)
	if f.down != nil {
		return f.down
	}
	delete(f.accounts, account)
	return nil
}

func (f *fakeDriver) List(context.Context, driver.Target) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for name := range f.accounts {
		if strings.HasPrefix(name, driver.Prefix) {
			out = append(out, name)
		}
	}
	return out, f.down
}

func (f *fakeDriver) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.accounts)
}
