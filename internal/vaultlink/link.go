// Package vaultlink is AIPM's side of the way to a vault: where it is, the key this server was let
// in with, and the few things a server may do there. It cannot approve anything.
package vaultlink

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/vault/driver"
)

const (
	fileName   = "vault.json"
	patience   = 10 * time.Second
	mostAnswer = 4 << 20
	// stateFor is how long the vault's state counts before it is asked again.
	stateFor = 5 * time.Second
)

// Error is why something did not work, with the status that AIPM's API answers with.
type Error struct {
	Status  int
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Message }

func bad(format string, a ...any) *Error {
	return &Error{http.StatusBadRequest, "bad_request", fmt.Sprintf(format, a...)}
}
func unreachable(format string, a ...any) *Error {
	return &Error{http.StatusServiceUnavailable, "vault_unreachable", fmt.Sprintf(format, a...)}
}

type config struct {
	Address string `json:"address"`
	Key     string `json:"key"`
}

// Link is the way to one vault, or to none yet.
type Link struct {
	path string
	http *http.Client

	mu   sync.Mutex
	conf config
	// problem is why the file with the vault could not be read.
	problem string
	seen    struct {
		state   gen.VaultState
		problem string
		at      time.Time
	}
}

// Open reads which vault this server is connected to, from its data directory. A file that cannot be
// read leaves it without one, and Problem says why.
func Open(dir string) *Link {
	l := &Link{path: filepath.Join(dir, fileName), http: &http.Client{Timeout: patience,
		// The key is for the vault alone, wherever it would like to send somebody.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	raw, err := os.ReadFile(l.path)
	if errors.Is(err, os.ErrNotExist) {
		return l
	}
	if err == nil {
		err = json.Unmarshal(raw, &l.conf)
	}
	if err != nil {
		l.conf, l.problem = config{}, fmt.Sprintf("%s cannot be read (%v). Connect the vault again.", l.path, err)
	}
	return l
}

// Problem is why the vault that was connected is not known any more.
func (l *Link) Problem() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.problem
}

func (l *Link) now() config {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.conf
}

// Address is where the vault is, or nothing while there is none.
func (l *Link) Address() string { return l.now().Address }

// CleanAddress makes the address of a vault of what a person typed. The key goes there with every call, so
// it has to be https, except on this machine.
func CleanAddress(raw string) (string, error) {
	text := strings.TrimSpace(raw)
	if !strings.Contains(text, "://") {
		text = "https://" + text
	}
	u, err := url.Parse(text)
	if err != nil || u.Hostname() == "" || u.User != nil || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", bad("this is not the address of a vault, such as https://vault.example.com")
	}
	ip := net.ParseIP(u.Hostname())
	here := u.Hostname() == "localhost" || ip != nil && ip.IsLoopback()
	if u.Scheme != "https" && !(u.Scheme == "http" && here) {
		return "", bad("the address of the vault has to begin with https://, because the key goes there")
	}
	return u.Scheme + "://" + strings.ToLower(u.Host), nil
}

// Connect tries a key at a vault and keeps both when it is let in.
func (l *Link) Connect(ctx context.Context, address, key string) error {
	address, err := CleanAddress(address)
	if err != nil {
		return err
	}
	conf := config{Address: address, Key: strings.TrimSpace(key)}
	if conf.Key == "" || strings.ContainsAny(conf.Key, " \r\n\t") {
		return bad("the key of this server is missing: the vault shows it once, when you let in an AIPM server")
	}
	var me vaultgen.Me
	if err := l.call(ctx, conf, "GET", "/api/v1/me", nil, &me); err != nil {
		if e := (*Error)(nil); errors.As(err, &e) && e.Status == http.StatusUnauthorized {
			return bad("the vault does not know this key")
		}
		return err
	}
	switch me.Role {
	case vaultgen.RoleClient:
	case vaultgen.RoleCoadmin, vaultgen.RoleOwner:
		return bad("this is not the key of an AIPM server: let one in on the vault's page, under Keys")
	default:
		return unreachable("what answers at %s is no vault", address)
	}
	raw, _ := json.Marshal(conf)
	if err := WritePrivate(l.path, raw); err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.conf, l.problem, l.seen.at = conf, "", time.Time{}
	return nil
}

// WritePrivate writes a file that only this user can read, whole or not at all.
func WritePrivate(path string, raw []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".vault-*") // made with 0600
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(raw)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// Forget drops the vault and its key.
func (l *Link) Forget() error {
	if err := os.Remove(l.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.conf, l.problem, l.seen.at = config{}, "", time.Time{}
	return nil
}

// State says how the vault is, and what is wrong if something is.
func (l *Link) State(ctx context.Context) (gen.VaultState, string) {
	l.mu.Lock()
	conf, seen := l.conf, l.seen
	l.mu.Unlock()
	if time.Since(seen.at) < stateFor {
		return seen.state, seen.problem
	}
	seen.state, seen.problem = l.look(ctx, conf)
	if ctx.Err() != nil {
		return seen.state, seen.problem // that says something about the caller and nothing about the vault
	}
	seen.at = time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.conf == conf {
		l.seen = seen
	}
	return seen.state, seen.problem
}

func (l *Link) look(ctx context.Context, conf config) (gen.VaultState, string) {
	var state vaultgen.State
	var me vaultgen.Me
	err := l.call(ctx, conf, "GET", "/api/v1/me", nil, &me)
	if err == nil {
		err = l.call(ctx, conf, "GET", "/api/v1/state", nil, &state)
	}
	var e *Error
	switch {
	case errors.As(err, &e) && e.Status == http.StatusUnauthorized, err == nil && me.Role != vaultgen.RoleClient:
		return gen.VaultRefused, "The vault does not know the key of this server any more. Let it in again on the vault's page and connect it with the new key."
	case errors.As(err, &e) && e.Status == http.StatusLocked: // it was not opened since it was started
		return gen.VaultLocked, ""
	case err != nil:
		return gen.VaultUnreachable, err.Error()
	case state.State == vaultgen.StateOpen:
		return gen.VaultOpen, ""
	}
	return gen.VaultLocked, ""
}

// call asks the vault. An answer that says something else than what was seen of it a moment ago counts.
func (l *Link) call(ctx context.Context, conf config, method, path string, in, out any) error {
	err := l.send(ctx, conf, method, path, in, out)
	var e *Error
	if errors.As(err, &e) && (e.Status == http.StatusLocked || e.Status == http.StatusUnauthorized || e.Status == http.StatusServiceUnavailable) {
		l.mu.Lock()
		l.seen.at = time.Time{}
		l.mu.Unlock()
	}
	return err
}

// send sends one request with the key and reads the answer.
func (l *Link) send(ctx context.Context, conf config, method, path string, in, out any) error {
	if conf.Address == "" {
		return &Error{http.StatusConflict, "no_vault", "this AIPM server is not connected to a vault"}
	}
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	r, err := http.NewRequestWithContext(ctx, method, conf.Address+path, body)
	if err != nil {
		return err
	}
	r.Header.Set("Authorization", "Bearer "+conf.Key)
	if in != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	res, err := l.http.Do(r)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err
		}
		return unreachable("the vault at %s cannot be reached: %v", conf.Address, err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, mostAnswer))
	if err != nil {
		return unreachable("the vault at %s cannot be reached: %v", conf.Address, err)
	}
	raw = tamed(raw, conf.Key)
	if res.StatusCode/100 == 2 && (out == nil || json.Unmarshal(raw, out) == nil) {
		return nil
	}
	var e struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	if res.StatusCode/100 == 2 || res.StatusCode/100 == 3 || json.Unmarshal(raw, &e) != nil || e.Error.Message == "" {
		return unreachable("what answers at %s is no vault (%s %s: %d)", conf.Address, method, path, res.StatusCode)
	}
	return &Error{res.StatusCode, e.Error.Code, e.Error.Message}
}

// longest is how long a text from the vault may be, in characters: more than any it takes itself.
const longest = 1000

// tamed makes what a vault says fit to be shown, to people and to agents: each text on one line, of
// a length that fits, and without the key. Only a sealed login is passed on as it is.
func tamed(raw []byte, key string) []byte {
	var v any
	in := json.NewDecoder(bytes.NewReader(raw))
	in.UseNumber()
	if in.Decode(&v) != nil {
		return raw // whoever reads it says that this is no vault
	}
	var tame func(v any) any
	tame = func(v any) any {
		switch v := v.(type) {
		case string:
			text := []rune(driver.OneLine(strings.ReplaceAll(v, key, "…")))
			if len(text) > longest {
				return string(text[:longest]) + "…"
			}
			return string(text)
		case []any:
			for i := range v {
				v[i] = tame(v[i])
			}
		case map[string]any:
			for name := range v {
				if name != "sealed" {
					v[name] = tame(v[name])
				}
			}
		}
		return v
	}
	out, err := json.Marshal(tame(v))
	if err != nil {
		return raw
	}
	return out
}

// Packages lists what can be asked for.
func (l *Link) Packages(ctx context.Context) ([]vaultgen.Package, error) {
	out := []vaultgen.Package{}
	return out, l.call(ctx, l.now(), "GET", "/api/v1/packages", nil, &out)
}

// Ask passes on what a project asks for.
func (l *Link) Ask(ctx context.Context, in vaultgen.Ask) (vaultgen.Request, error) {
	var out vaultgen.Request
	return out, l.call(ctx, l.now(), "POST", "/api/v1/requests", in, &out)
}

// TakeBack withdraws a request that still waits.
func (l *Link) TakeBack(ctx context.Context, request string) error {
	return l.call(ctx, l.now(), "POST", "/api/v1/requests/"+url.PathEscape(request)+"/decline", vaultgen.Decline{}, nil)
}

// Request reads one request.
func (l *Link) Request(ctx context.Context, id string) (vaultgen.Request, error) {
	var out vaultgen.Request
	return out, l.call(ctx, l.now(), "GET", "/api/v1/requests/"+url.PathEscape(id), nil, &out)
}

// All reads the newest requests of this server and the accesses that came of them.
func (l *Link) All(ctx context.Context) ([]vaultgen.Request, []vaultgen.Access, error) {
	var requests []vaultgen.Request
	var accesses []vaultgen.Access
	conf := l.now()
	err := l.call(ctx, conf, "GET", "/api/v1/requests", nil, &requests)
	if err == nil {
		err = l.call(ctx, conf, "GET", "/api/v1/accesses", nil, &accesses)
	}
	return requests, accesses, err
}

// Login collects the login of an access, sealed for the program that asked.
func (l *Link) Login(ctx context.Context, access string) (string, error) {
	var out vaultgen.SealedLogin
	err := l.call(ctx, l.now(), "GET", "/api/v1/accesses/"+url.PathEscape(access)+"/login", nil, &out)
	return out.Sealed, err
}

// End ends an access now.
func (l *Link) End(ctx context.Context, access string) error {
	return l.call(ctx, l.now(), "POST", "/api/v1/accesses/"+url.PathEscape(access)+"/end", nil, nil)
}
