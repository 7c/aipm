// Package vaultsite runs a whole vault for tests: set up, open, with its owner signed in.
package vaultsite

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"sync/atomic"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/audit"
	"github.com/7c/aipm/internal/vault"
	"github.com/7c/aipm/internal/vault/driver"
	"github.com/7c/aipm/internal/vault/vaulttest"
	"github.com/7c/aipm/internal/vaultapi"
)

const (
	origin = "https://vault.example.com"
	phrase = "correct horse battery staple"
)

// Site is a vault behind its real HTTP server. URL is where programs reach it.
type Site struct {
	URL    string
	Key    string // of the AIPM server "Office", which the owner let in
	t      testing.TB
	srv    *httptest.Server
	start  func() *vault.Vault
	stop   func()
	cookie *http.Cookie
	phone  *vaulttest.Passkey
}

// New starts a vault in which the owner let in one AIPM server.
func New(t testing.TB, drivers ...driver.Driver) *Site {
	t.Helper()
	dir, logs := t.TempDir(), t.TempDir()
	var now atomic.Pointer[http.Handler]
	s := &Site{t: t, phone: vaulttest.NewPasskey("vault.example.com", origin),
		srv: httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { (*now.Load()).ServeHTTP(w, r) }))}
	s.URL = s.srv.URL
	s.start = func() *vault.Vault {
		v, err := vault.Open(vault.Options{Dir: dir, Origin: origin, Version: "test", FastKDF: true})
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range drivers {
			v.AddDriver(d)
		}
		lg, err := audit.New(logs, 7, nil)
		if err != nil {
			t.Fatal(err)
		}
		server := vaultapi.New(v, lg, vaultapi.Options{Every: 20 * time.Millisecond})
		handler := server.Handler()
		now.Store(&handler)
		ctx, stop := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { server.Run(ctx); close(done) }()
		s.stop = func() { stop(); <-done; lg.Close(); v.Close() }
		return v
	}
	v := s.start()
	t.Cleanup(func() { s.srv.Close(); s.stop() })
	s.setUp(v.SetupCode())
	return s
}

// Of is a vault that runs as a program of its own, for https://vault.example.com and new as yet. The
// code is the one that its terminal shows.
func Of(t testing.TB, address, code string) *Site {
	t.Helper()
	s := &Site{t: t, URL: address, phone: vaulttest.NewPasskey("vault.example.com", origin)}
	s.setUp(code)
	return s
}

func (s *Site) setUp(code string) {
	s.t.Helper()
	s.owner(204, "POST", "/api/v1/setup", vaultgen.Setup{Code: code, Passphrase: phrase}, nil)
	var c vaultgen.Challenge
	s.owner(200, "POST", "/api/v1/passkeys/challenge", nil, &c)
	s.owner(201, "POST", "/api/v1/passkeys", s.phone.Create("Phone", c), nil)
	s.Key = s.LetIn("Office")
}

// Try sends what a program with a key sends, or without one what the owner's browser sends. Unlike all
// else here it takes every answer, also none.
func (s *Site) Try(key, method, path string, body, out any) (status int, err error) {
	raw, _ := json.Marshal(body)
	r, err := http.NewRequest(method, s.URL+path, bytes.NewReader(raw))
	if err != nil {
		return 0, err
	}
	r.Host = "vault.example.com"
	r.Header.Set("Content-Type", "application/json")
	if key != "" {
		r.Header.Set("Authorization", "Bearer "+key)
	} else {
		r.Header.Set("Origin", origin)
		r.AddCookie(s.cookie)
	}
	res, err := http.DefaultTransport.RoundTrip(r)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	if raw, err = io.ReadAll(res.Body); err == nil && out != nil {
		_ = json.Unmarshal(raw, out)
	}
	return res.StatusCode, err
}

// TryConfirmed does the same with what needs a passkey.
func (s *Site) TryConfirmed(method, path string, body, out any) (status int, err error) {
	var c vaultgen.Confirmation
	if status, err = s.Try("", method, path, body, &c); err != nil || status != 428 {
		return status, err
	}
	return s.Try("", "POST", "/api/v1/confirmations/"+c.Id, s.phone.Sign(c.Challenge), out)
}

// owner sends what the owner's browser sends.
func (s *Site) owner(status int, method, path string, body, out any) {
	s.t.Helper()
	var in io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		in = bytes.NewReader(raw)
	}
	r, err := http.NewRequest(method, s.URL+path, in)
	if err != nil {
		s.t.Fatal(err)
	}
	r.Host = "vault.example.com"
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", origin)
	if s.cookie != nil {
		r.AddCookie(s.cookie)
	}
	res, err := http.DefaultTransport.RoundTrip(r)
	if err != nil {
		s.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if res.StatusCode != status {
		s.t.Fatalf("the owner's %s %s: %d, want %d: %s", method, path, res.StatusCode, status, raw)
	}
	for _, c := range res.Cookies() {
		s.cookie = c
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			s.t.Fatalf("%s %s: %v in %s", method, path, err, raw)
		}
	}
}

// Confirm does what needs a passkey, and gives the id and the key that came of it.
func (s *Site) Confirm(method, path string, body any) vaultgen.Confirmed {
	s.t.Helper()
	var c vaultgen.Confirmation
	s.owner(428, method, path, body, &c)
	var done vaultgen.Confirmed
	s.owner(200, "POST", "/api/v1/confirmations/"+c.Id, s.phone.Sign(c.Challenge), &done)
	return done
}

// LetIn lets in an AIPM server and gives its key.
func (s *Site) LetIn(name string) string {
	s.t.Helper()
	return *s.Confirm("POST", "/api/v1/clients", vaultgen.ClientAdd{Name: name}).Key
}

// Offer adds a service whose accounts are made by hand, with one package, and gives the ids of both.
func (s *Site) Offer(service, title string, hours int) (serviceID, packageID string) {
	s.t.Helper()
	serviceID = s.Confirm("POST", "/api/v1/services", vaultgen.ServiceAdd{Name: service, Driver: "by_hand", Address: "https://stats.example.com", Login: vaultgen.Values{},
		Ceiling: &vaultgen.Ceiling{Rights: vaultgen.Values{}, MaxHours: hours}}).Id
	packageID = s.Confirm("POST", "/api/v1/packages", vaultgen.PackageWrite{ServiceId: serviceID, Title: title, Rights: vaultgen.Values{"what": "Read access"}, MaxHours: hours}).Id
	return serviceID, packageID
}

// OfferServer adds a Linux server whose host key the owner takes from the refusal, as the page has them
// do it, with one package. The vault has to be let in there first, with the line of ServerKey.
func (s *Site) OfferServer(service, address, title string, rights vaultgen.Values, hours int) {
	s.t.Helper()
	add := vaultgen.ServiceAdd{Name: service, Driver: "ssh", Address: address, Login: vaultgen.Values{}, Ceiling: &vaultgen.Ceiling{Rights: rights, MaxHours: hours}}
	var refusal vaultgen.Error
	s.owner(400, "POST", "/api/v1/services", add, &refusal)
	add.Login["host_key"] = regexp.MustCompile(`SHA256:[A-Za-z0-9+/]{43}`).FindString(refusal.Error.Message)
	id := s.Confirm("POST", "/api/v1/services", add).Id
	s.Confirm("POST", "/api/v1/packages", vaultgen.PackageWrite{ServiceId: id, Title: title, Rights: rights, MaxHours: hours})
}

// Itself is a kind of service whose accounts the vault makes and removes, as at a database. Give it to New.
type Itself struct{ driver.Manual }

func (Itself) Kind() string { return "itself" }
func (Itself) Create(_ context.Context, _ driver.Target, account string, _ driver.Values, _ time.Time) (driver.Values, error) {
	return driver.Values{"user": account, "password": "made-for-" + account}, nil
}
func (Itself) End(context.Context, driver.Target, string, driver.Values) error { return nil }

// Always offers a package on such a service, and lets a project of "Office" have it from now on
// without asking: for two hours at most, twice a day. It gives the id of the standing approval.
func (s *Site) Always(service, title, handle, name string) string {
	s.t.Helper()
	at := s.Confirm("POST", "/api/v1/services", vaultgen.ServiceAdd{Name: service, Driver: "itself", Address: "db1.example.com", Login: vaultgen.Values{},
		Ceiling: &vaultgen.Ceiling{Rights: vaultgen.Values{}, MaxHours: 24}}).Id
	pack := s.Confirm("POST", "/api/v1/packages", vaultgen.PackageWrite{ServiceId: at, Title: title, Rights: vaultgen.Values{"what": "Read access"}, MaxHours: 24}).Id
	return s.Confirm("POST", "/api/v1/standing", vaultgen.StandingAdd{ClientId: s.client("Office"), Project: vaultgen.Project{Handle: handle, Name: name}, PackageId: pack, MaxHours: 2, PerDay: 2, Days: 30}).Id
}

// AskAgain takes a standing approval back, and what it granted with it.
func (s *Site) AskAgain(standing string) {
	s.t.Helper()
	s.owner(200, "DELETE", "/api/v1/standing/"+standing+"?end_accesses=true", nil, nil)
}

// ServerKey is the line that lets the vault in at a server.
func (s *Site) ServerKey(address string) string {
	s.t.Helper()
	var key vaultgen.ServiceKey
	s.owner(200, "GET", "/api/v1/drivers/ssh/key?address="+url.QueryEscape(address), nil, &key)
	return key.LetIn
}

// Approve says yes to a request, for as long as it asked for, and gives the id of the access.
func (s *Site) Approve(request string) string {
	s.t.Helper()
	return s.Confirm("POST", "/api/v1/requests/"+request+"/approve", vaultgen.Approve{}).Id
}

// Decline says no to a request.
func (s *Site) Decline(request, why string) {
	s.t.Helper()
	s.owner(200, "POST", "/api/v1/requests/"+request+"/decline", vaultgen.Decline{Note: &why}, nil)
}

// MakeByHand hands over the login of an account that the owner made.
func (s *Site) MakeByHand(access string, login vaultgen.Values) {
	s.t.Helper()
	s.owner(200, "PUT", "/api/v1/accesses/"+access+"/login", vaultgen.LoginByHand{Login: login}, nil)
}

// End ends an access as the owner, and says that the account is removed.
func (s *Site) End(access string) {
	s.t.Helper()
	s.owner(200, "POST", "/api/v1/accesses/"+access+"/end", nil, nil)
}

// Removed says that the account made by hand is gone.
func (s *Site) Removed(access string) {
	s.t.Helper()
	s.owner(200, "POST", "/api/v1/accesses/"+access+"/removed", nil, nil)
}

// CoAdmin lets in a co-admin that may approve requests of every project, and gives its key.
func (s *Site) CoAdmin(name string, hours int) string {
	s.t.Helper()
	return s.CoAdminWith(name, vaultgen.CoadminRights{Grant: &vaultgen.GrantRight{Clients: []string{"*"}, Projects: []string{"*"}, Services: []string{"*"}, MaxHours: hours, PerDay: 10}})
}

// CoAdminWith lets in a co-admin with these rights, and gives its key.
func (s *Site) CoAdminWith(name string, rights vaultgen.CoadminRights) string {
	s.t.Helper()
	return *s.Confirm("POST", "/api/v1/coadmins", vaultgen.CoadminWrite{Name: name, Rights: rights}).Key
}

// Restart stops the vault and starts it again: it knows nothing before Unlock.
func (s *Site) Restart() {
	s.t.Helper()
	s.stop()
	s.start()
	s.SignIn()
}

// SignIn signs the owner in at a vault that was started again.
func (s *Site) SignIn() {
	s.t.Helper()
	s.cookie = nil
	var c vaultgen.Challenge
	s.owner(200, "POST", "/api/v1/signin/challenge", nil, &c)
	s.owner(204, "POST", "/api/v1/signin", s.phone.Sign(c), nil)
}

// Unlock opens the vault with its passphrase.
func (s *Site) Unlock() {
	s.t.Helper()
	s.owner(204, "POST", "/api/v1/unlock", vaultgen.Unlock{Passphrase: phrase}, nil)
}

// Lock locks the vault, and Down takes its server away.
func (s *Site) Lock() { s.t.Helper(); s.owner(204, "POST", "/api/v1/lock", nil, nil) }
func (s *Site) Down() { s.srv.Close() }

// client finds the id of an AIPM server by its name.
func (s *Site) client(name string) string {
	s.t.Helper()
	var all []vaultgen.ClientInfo
	s.owner(200, "GET", "/api/v1/clients", nil, &all)
	for _, c := range all {
		if c.Name == name {
			return c.Id
		}
	}
	s.t.Fatalf("no AIPM server %q was let in", name)
	return ""
}

// RemoveClient takes the key of an AIPM server away, by its name.
func (s *Site) RemoveClient(name string) {
	s.t.Helper()
	s.owner(200, "DELETE", "/api/v1/clients/"+s.client(name), nil, nil)
}

// As sends what a program with a key sends.
func (s *Site) As(key string, status int, method, path string, body any) {
	s.t.Helper()
	raw, _ := json.Marshal(body)
	r, err := http.NewRequest(method, s.URL+path, bytes.NewReader(raw))
	if err != nil {
		s.t.Fatal(err)
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+key)
	res, err := http.DefaultTransport.RoundTrip(r)
	if err != nil {
		s.t.Fatal(err)
	}
	defer res.Body.Close()
	if raw, _ := io.ReadAll(res.Body); res.StatusCode != status {
		s.t.Fatalf("%s %s: %d, want %d: %s", method, path, res.StatusCode, status, raw)
	}
}
