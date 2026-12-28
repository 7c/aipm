package vault

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/vault/vaulttest"
)

var ctx = context.Background()

const (
	origin = "https://vault.example.com"
	phrase = "correct horse battery staple"
)

type clock struct{ t time.Time }

func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

// fixture is a vault that is set up, with the owner signed in and one passkey.
type fixture struct {
	t     *testing.T
	v     *Vault
	dir   string
	clock *clock
	key   *vaulttest.Passkey
	owner Caller
	fake  *fakeDriver
	token string // of the owner's browser
}

func open(t *testing.T, dir string, c *clock, fake *fakeDriver) *Vault {
	t.Helper()
	v, err := Open(Options{Dir: dir, Origin: origin, Version: "test", Now: func() time.Time { return c.t }, FastKDF: true})
	if err != nil {
		t.Fatal(err)
	}
	v.AddDriver(fake)
	t.Cleanup(func() { v.Close() })
	return v
}

func fresh(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{t: t, dir: t.TempDir(), clock: &clock{time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)}, fake: newFake()}
	f.v = open(t, f.dir, f.clock, f.fake)
	f.key = vaulttest.NewPasskey("vault.example.com", origin)
	return f
}

func setUp(t *testing.T) *fixture {
	t.Helper()
	f := fresh(t)
	token, err := f.v.SetUp(ctx, f.v.SetupCode(), phrase)
	if err != nil {
		t.Fatal(err)
	}
	f.owner = f.v.Browser(token)
	c, err := f.v.StartPasskey(f.owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.v.AddPasskey(ctx, f.owner, f.key.Create("Phone", c)); err != nil {
		t.Fatal(err)
	}
	f.token, f.owner = token, f.v.Browser(token)
	return f
}

// confirmation is what the owner is asked to confirm; the operation must not have happened.
func (f *fixture) confirmation(err error) vaultgen.Confirmation {
	f.t.Helper()
	var ask *NeedsConfirmation
	if !errors.As(err, &ask) {
		f.t.Fatalf("the owner should be asked to confirm, got %v", err)
	}
	return ask.Confirmation
}

// confirmed does an operation as the owner, confirming it.
func (f *fixture) confirmed(_ vaultgen.Done, err error) vaultgen.Confirmed {
	f.t.Helper()
	c := f.confirmation(err)
	out, err := f.v.Confirm(ctx, f.owner, c.Id, f.key.Sign(c.Challenge))
	if err != nil {
		f.t.Fatalf("confirming %q: %v", c.Summary, err)
	}
	return out
}

func refused(t *testing.T, what string, err error, status int, says string) {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) || e.Status != status || !strings.Contains(e.Message, says) {
		t.Errorf("%s: want %d with %q, got %v", what, status, says, err)
	}
}

func TestSetUpNeedsTheCodeFromTheTerminalAndAGoodPassphrase(t *testing.T) {
	f := fresh(t)
	if got := f.v.State(ctx); got.State != vaultgen.StateNew || got.Passkeys {
		t.Fatalf("a new vault: %+v", got)
	}
	_, err := f.v.SetUp(ctx, "wrong-code", phrase)
	refused(t, "a wrong code", err, 403, "code")
	_, err = f.v.SetUp(ctx, f.v.SetupCode(), "too short")
	refused(t, "a short passphrase", err, 400, "12")
	refused(t, "unlocking a new vault", f.v.Unlock(ctx, Caller{}, phrase), 409, "set up")
	token, err := f.v.SetUp(ctx, f.v.SetupCode(), phrase)
	if err != nil {
		t.Fatal(err)
	}
	if c := f.v.Browser(token); c.Role != vaultgen.RoleOwner {
		t.Fatalf("the browser that set it up is signed in: %+v", c)
	}
	if c := f.v.Browser("something else"); c.Role != vaultgen.RoleNone {
		t.Fatalf("no other one is: %+v", c)
	}
	_, err = f.v.SetUp(ctx, f.v.SetupCode(), phrase)
	refused(t, "a second time", err, 409, "set up already")
	if f.v.SetupCode() != "" {
		t.Error("the code is used up")
	}
}

func TestTheVaultIsLockedAfterEveryStart(t *testing.T) {
	f := setUp(t)
	if _, err := f.v.seal("x", []byte("s3cret-login")); err != nil {
		t.Fatal(err)
	}
	f.v.Close()
	again := open(t, f.dir, f.clock, f.fake)
	if got := again.State(ctx); got.State != vaultgen.StateLocked || !got.Passkeys || got.Opened {
		t.Fatalf("after a start: %+v", got)
	}
	if again.SetupCode() != "" {
		t.Error("there is nothing to set up any more")
	}
	_, err := again.seal("x", []byte("y"))
	refused(t, "sealing while locked", err, 423, "locked")
	refused(t, "a wrong passphrase", again.Unlock(ctx, Caller{}, "correct horse battery stable"), 403, "passphrase")
	if err := again.Unlock(ctx, Caller{}, phrase); err == nil {
		t.Fatal("after a wrong one it takes a moment before the next try")
	} else {
		refused(t, "too soon", err, 429, "moment")
	}
	f.clock.advance(5 * time.Second)
	if err := again.Unlock(ctx, Caller{}, phrase); err != nil {
		t.Fatal(err)
	}
	if got := again.State(ctx).State; got != vaultgen.StateOpen {
		t.Fatalf("open: %s", got)
	}
}

func TestWhatIsSealedCannotBeReadOrMoved(t *testing.T) {
	f := setUp(t)
	sealed, err := f.v.seal("service:a", []byte("the-admin-password"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("admin")) {
		t.Fatal("it is not sealed")
	}
	if got, err := f.v.unseal("service:a", sealed); err != nil || string(got) != "the-admin-password" {
		t.Fatalf("unseal: %q %v", got, err)
	}
	if _, err := f.v.unseal("service:b", sealed); err == nil {
		t.Error("a secret put into another row must not open there")
	}
	if err := f.v.Lock(ctx, f.owner); err != nil {
		t.Fatal(err)
	}
	_, err = f.v.unseal("service:a", sealed)
	refused(t, "while locked", err, 423, "locked")
	refused(t, "locking as nobody", f.v.Lock(ctx, Caller{}), 403, "owner")
	// Neither the passphrase nor the key is in any file.
	files, _ := filepath.Glob(filepath.Join(f.dir, "*"))
	for _, name := range files {
		raw, _ := os.ReadFile(name)
		if bytes.Contains(raw, []byte(phrase)) || bytes.Contains(raw, []byte("the-admin-password")) {
			t.Errorf("%s holds a secret", name)
		}
		if info, _ := os.Stat(name); info.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s can be read by others: %v", name, info.Mode())
		}
	}
}

func TestSigningInWithAPasskey(t *testing.T) {
	f := setUp(t)
	sign := func(change func(*vaulttest.Passkey)) (string, error) {
		c, err := f.v.StartSignIn(ctx)
		if err != nil || c.Credentials != nil {
			t.Fatalf("%v, and anybody may ask, so this is told nobody: %v", err, c.Credentials)
		}
		key := *f.key
		if change != nil {
			change(&key)
		}
		return f.v.SignIn(ctx, key.Sign(c))
	}
	token, err := sign(nil)
	if err != nil || f.v.Browser(token).Role != vaultgen.RoleOwner {
		t.Fatalf("sign in: %v", err)
	}
	for name, change := range map[string]func(*vaulttest.Passkey){
		"from another page":               func(k *vaulttest.Passkey) { k.Origin = "https://vault.example.com.evil.example" },
		"for another host":                func(k *vaulttest.Passkey) { k.RPID = "example.com" },
		"nobody was checked":              func(k *vaulttest.Passkey) { k.Verified = false },
		"nobody was there":                func(k *vaulttest.Passkey) { k.Absent = true },
		"on a page inside another one":    func(k *vaulttest.Passkey) { k.Framed = true },
		"an answer to something else":     func(k *vaulttest.Passkey) { k.Kind = "webauthn.create" },
		"a passkey the vault has not got": func(k *vaulttest.Passkey) { *k = *vaulttest.NewPasskey(k.RPID, k.Origin) },
		"its id with another key": func(k *vaulttest.Passkey) {
			other := vaulttest.NewPasskey(k.RPID, k.Origin)
			other.ID = k.ID
			*k = *other
		},
	} {
		_, err := sign(change)
		refused(t, name, err, 403, "passkey")
	}
	// A challenge works once, and not for long.
	c, _ := f.v.StartSignIn(ctx)
	answer := f.key.Sign(c)
	if _, err := f.v.SignIn(ctx, answer); err != nil {
		t.Fatal(err)
	}
	_, err = f.v.SignIn(ctx, answer)
	refused(t, "the same answer again", err, 403, "again")
	c, _ = f.v.StartSignIn(ctx)
	f.clock.advance(6 * time.Minute)
	_, err = f.v.SignIn(ctx, f.key.Sign(c))
	refused(t, "too late", err, 403, "again")
	// A challenge for signing in is not one for making a passkey, and the other way round.
	c, _ = f.v.StartPasskey(f.owner)
	_, err = f.v.SignIn(ctx, f.key.Sign(c))
	refused(t, "a challenge for something else", err, 403, "again")

	// Counting devices: a copy of one shows by a number that does not go up.
	f.key.Count = 7
	if _, err := sign(nil); err != nil {
		t.Fatal(err)
	}
	_, err = sign(nil)
	refused(t, "a copied device", err, 403, "copy")

	f.v.SignOut(token)
	if f.v.Browser(token).Role != vaultgen.RoleNone {
		t.Error("signed out")
	}
	token, _ = sign(func(k *vaulttest.Passkey) { k.Count = 8 })
	f.clock.advance(13 * time.Hour)
	if f.v.Browser(token).Role != vaultgen.RoleNone {
		t.Error("a browser is signed out after half a day")
	}
}

func TestAConfirmationDoesExactlyWhatWasShownAndOnce(t *testing.T) {
	f := setUp(t)
	second := vaulttest.NewPasskey("vault.example.com", origin)
	c, _ := f.v.StartPasskey(f.owner)
	_, err := f.v.AddPasskey(ctx, f.owner, second.Create("Laptop", c))
	ask := f.confirmation(err)
	if ask.Summary != "Add the passkey “Laptop”. It can then confirm everything here." {
		t.Errorf("summary: %q", ask.Summary)
	}
	if keys, _ := f.v.ListPasskeys(ctx, f.owner); len(keys) != 1 {
		t.Fatalf("nothing has happened yet: %+v", keys)
	}
	// The new one cannot confirm itself.
	_, err = f.v.Confirm(ctx, f.owner, ask.Id, second.Sign(ask.Challenge))
	refused(t, "confirmed with the new passkey", err, 403, "passkey")

	c, _ = f.v.StartPasskey(f.owner)
	_, err = f.v.AddPasskey(ctx, f.owner, second.Create("Laptop", c))
	ask = f.confirmation(err)
	other := f.owner
	other.browser = "another browser"
	_, err = f.v.Confirm(ctx, other, ask.Id, f.key.Sign(ask.Challenge))
	refused(t, "from another browser", err, 404, "confirm")
	_, err = f.v.Confirm(ctx, Caller{Role: vaultgen.RoleCoadmin}, ask.Id, f.key.Sign(ask.Challenge))
	refused(t, "by a co-admin", err, 403, "owner")

	// The challenge of one confirmation does not confirm another one.
	keys, _ := f.v.ListPasskeys(ctx, f.owner)
	c, _ = f.v.StartPasskey(f.owner)
	_, err = f.v.AddPasskey(ctx, f.owner, second.Create("Laptop", c))
	first := f.confirmation(err)
	c, _ = f.v.StartPasskey(f.owner)
	third := vaulttest.NewPasskey("vault.example.com", origin)
	_, err = f.v.AddPasskey(ctx, f.owner, third.Create("Tablet", c))
	next := f.confirmation(err)
	_, err = f.v.Confirm(ctx, f.owner, first.Id, f.key.Sign(next.Challenge))
	refused(t, "with the challenge of another one", err, 403, "again")

	done := f.confirmed(f.v.AddPasskey(ctx, f.owner, func() vaultgen.PasskeyAdd {
		c, _ := f.v.StartPasskey(f.owner)
		return second.Create("Laptop", c)
	}()))
	if done.Operation != "AddPasskey" || done.Id == "" {
		t.Fatalf("done: %+v", done)
	}
	if keys, _ = f.v.ListPasskeys(ctx, f.owner); len(keys) != 2 {
		t.Fatalf("two passkeys: %+v", keys)
	}

	f.confirmed(f.v.RemovePasskey(ctx, f.owner, keys[0].Id))
	left, _ := f.v.ListPasskeys(ctx, f.owner)
	_, err = f.v.RemovePasskey(ctx, f.owner, left[0].Id)
	refused(t, "removing the last one", err, 409, "last")
}

func TestOnlyTheOwnerHandlesPasskeys(t *testing.T) {
	f := setUp(t)
	for _, c := range []Caller{{}, {Role: vaultgen.RoleCoadmin, Name: "Night shift"}, {Role: vaultgen.RoleClient}} {
		_, err := f.v.StartPasskey(c)
		refused(t, "a challenge", err, 403, "owner")
		_, err = f.v.ListPasskeys(ctx, c)
		refused(t, "the list", err, 403, "owner")
		_, err = f.v.AddPasskey(ctx, c, vaultgen.PasskeyAdd{})
		refused(t, "adding", err, 403, "owner")
	}
}
