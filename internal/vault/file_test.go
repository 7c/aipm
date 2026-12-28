package vault

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/vault/driver"
	"github.com/7c/aipm/internal/vault/vaulttest"
)

// Whoever can write the vault's file changes nothing of what is valid, whatever they write there and
// when. Six looks at the vault have found ways to do that while it still worked with a database. Now
// it works from its memory, and its file opens as the vault wrote it, or not at all.

func (f *fixture) path() string { return filepath.Join(f.dir, fileName) }

func (f *fixture) read() []byte {
	f.t.Helper()
	raw, err := os.ReadFile(f.path())
	if err != nil {
		f.t.Fatal(err)
	}
	return raw
}

func (f *fixture) write(raw []byte) {
	f.t.Helper()
	if err := os.WriteFile(f.path(), raw, 0o600); err != nil {
		f.t.Fatal(err)
	}
}

// full is a vault that has something of everything.
func full(t *testing.T) *shop {
	s := newShop(t)
	s.stands(s.lasting())
	night := s.coadmin(everything())
	r := s.ask(48)
	if _, err := s.v.Approve(ctx, night, s.ask(5).Id, approveAll); err != nil {
		t.Fatal(err)
	}
	if _, err := s.v.EndAccess(ctx, s.owner, s.granted(6).Id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.v.Decline(ctx, s.owner, r.Id, ptr("not today")); err != nil {
		t.Fatal(err)
	}
	s.ask(47)
	return s
}

func TestEverythingIsThereAfterAStart(t *testing.T) {
	s := full(t)
	s.clock.advance(time.Minute)
	if _, ok := s.v.Key(ctx, s.aipmKey); !ok { // when it was used last is worth no writing, but is kept
		t.Fatal("the key")
	}
	was, _ := json.Marshal(s.v.state)
	entries := s.v.state.Entries
	s.restarted()
	s.unlock()
	now := s.v.state.clone()
	now.Log, now.Entries = now.Log[:entries], entries // it goes on with the sign-in and the opening
	now.Passkeys = map[string]passkey{}
	for id, p := range s.v.state.Passkeys {
		p.Used = s.v.now()
		now.Passkeys[id] = p
	}
	is, _ := json.Marshal(now)
	var a, b map[string]any
	_, _ = json.Unmarshal(was, &a), json.Unmarshal(is, &b)
	for name := range a {
		if v := reflect.ValueOf(a[name]); (v.Kind() == reflect.Map || v.Kind() == reflect.Slice) && v.Len() == 0 {
			t.Errorf("this vault has none of the %s to compare", name)
		}
		if name != "passkeys" && !reflect.DeepEqual(a[name], b[name]) {
			t.Errorf("%s were\n%v\nand are\n%v", name, a[name], b[name])
		}
	}
}

func TestTheFileSaysNothingToWhoeverReadsIt(t *testing.T) {
	s := full(t)
	raw := s.read()
	line, sealed, ok := bytes.Cut(raw, []byte("\n"))
	if !ok || len(sealed) < 2000 {
		t.Fatalf("%d bytes after the first line", len(sealed))
	}
	for _, word := range []string{phrase, "admin-pass", "vault", "Web shop", "0x995", "Main database", "db1.example.com", "Night shift", s.aipmKey, "Phone"} {
		if bytes.Contains(sealed, []byte(word)) || word != "vault" && bytes.Contains(line, []byte(word)) {
			t.Errorf("%q stands there", word)
		}
	}
	if info, err := os.Stat(s.path()); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("who may read it: %v %v", info.Mode(), err)
	}
}

// opensNot starts a vault with a file and says why it does not open with the owner's passphrase.
func (s *shop) opensNot(what string, raw []byte) {
	s.t.Helper()
	dir := s.t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, fileName), raw, 0o600); err != nil {
		s.t.Fatal(err)
	}
	v, err := Open(Options{Dir: dir, Origin: origin, Now: func() time.Time { return s.clock.t }, FastKDF: true})
	if err != nil {
		if !strings.Contains(err.Error(), "copy from before") {
			s.t.Errorf("%s: it does not start: %v", what, err)
		}
		return
	}
	defer v.Close()
	if err := v.Unlock(ctx, Caller{}, phrase); err == nil {
		s.t.Errorf("%s: it opens", what)
	}
	if v.Opened() || v.State(ctx).State != vaultgen.StateLocked {
		s.t.Errorf("%s: it is %+v", what, v.State(ctx))
	}
	if now, err := os.ReadFile(filepath.Join(dir, fileName)); err != nil || !bytes.Equal(now, raw) {
		s.t.Errorf("%s: the file was changed: it may be all that the owner has", what)
	}
}

func TestOnlyTheFileThatTheVaultWroteOpens(t *testing.T) {
	s := full(t)
	raw := s.read()
	line := bytes.IndexByte(raw, '\n')
	step := max(1, len(raw)/400)
	for i := 0; i < len(raw); i += step {
		changed := bytes.Clone(raw)
		changed[i] ^= 1
		s.opensNot("another byte "+string(rune('0'+i%10)), changed)
	}
	s.opensNot("nothing", nil)
	s.opensNot("half of it", raw[:len(raw)/2])
	s.opensNot("only its first line", raw[:line+1])
	s.opensNot("more after it", append(bytes.Clone(raw), 'x'))
	s.opensNot("text", []byte("hello\nworld"))

	other := full(t) // it has the same passphrase
	theirs := other.read()
	s.opensNot("another vault's line before it", append(bytes.Clone(theirs[:bytes.IndexByte(theirs, '\n')]), raw[line:]...))
	was := s.read()
	s.clock.advance(time.Second)
	s.coadmin(vaultgen.CoadminRights{Offer: true})
	now := s.read()
	s.opensNot("the line of now before what was", append(bytes.Clone(now[:bytes.IndexByte(now, '\n')]), was[bytes.IndexByte(was, '\n'):]...))
}

// header is the first line of the file, to be changed.
func (f *fixture) headerWith(change func(h *header)) []byte {
	f.t.Helper()
	line, sealed, _ := bytes.Cut(f.read(), []byte("\n"))
	var h header
	if err := json.Unmarshal(line, &h); err != nil {
		f.t.Fatal(err)
	}
	change(&h)
	line, _ = json.Marshal(h)
	return append(append(line, '\n'), sealed...)
}

func doorOf(p *vaulttest.Passkey) door {
	made := p.Create("x", vaultgen.Challenge{Challenge: "x"})
	public, _ := base64.RawURLEncoding.DecodeString(made.PublicKey)
	return door{ID: "pky_evil", Credential: made.CredentialId, Public: public}
}

func TestAPasskeyOfSomebodyElseInTheFile(t *testing.T) {
	s := newShop(t)
	thief := vaulttest.NewPasskey("vault.example.com", origin)
	s.v.Close()
	s.write(s.headerWith(func(h *header) { h.Doors = append(h.Doors, doorOf(thief)) }))
	s.v = open(t, s.dir, s.clock, s.fake)
	c, _ := s.v.StartSignIn(ctx)
	token, err := s.v.SignIn(ctx, thief.Sign(c))
	if err != nil {
		t.Fatalf("before it was opened it cannot tell: %v", err)
	}
	in := s.v.Browser(token)
	for what, err := range map[string]error{
		"the log":         func() error { _, err := s.v.Log(ctx, in, 0, 0); return err }(),
		"the services":    func() error { _, err := s.v.ListServices(ctx, in); return err }(),
		"the passkeys":    func() error { _, err := s.v.ListPasskeys(ctx, in); return err }(),
		"another passkey": func() error { _, err := s.v.StartPasskey(in); return err }(),
		"a key":           func() error { _, err := s.v.AddClient(ctx, in, vaultgen.ClientAdd{Name: "Mine"}); return err }(),
		"locking it":      s.v.Lock(ctx, in),
	} {
		refused(t, what, err, 423, "not opened since it was started")
	}
	refused(t, "with the owner's passphrase", s.v.Unlock(ctx, in, phrase), 409, "copy from before")
	if s.v.Opened() {
		t.Error("it is open")
	}
}

// Somebody makes a whole file of their own: the owner's passphrase does not open that one, and theirs
// opens a vault without anything in it that would be worth it.
func TestAFileOfSomebodyElse(t *testing.T) {
	s, thief := full(t), fresh(t)
	if _, err := thief.v.SetUp(ctx, thief.v.SetupCode(), "a passphrase of their own"); err != nil {
		t.Fatal(err)
	}
	theirs := thief.read()
	s.opensNot("a file of their own", theirs)

	// While the vault runs, locked or not, their file is not even looked at.
	for _, locked := range []bool{false, true} {
		if locked {
			s.lock()
		}
		s.write(theirs)
		if err := s.v.Unlock(ctx, Caller{}, "a passphrase of their own"); err == nil {
			t.Errorf("locked %v: it opens with their passphrase", locked)
		}
		s.clock.advance(time.Minute)
		s.unlock()
		s.tick()
		if bytes.Equal(s.read(), theirs) {
			t.Error("their file is still there")
		}
	}
	s.restarted()
	s.write(theirs)
	if err := s.v.Unlock(ctx, Caller{}, "a passphrase of their own"); err == nil {
		t.Error("after a start: it opens with their passphrase")
	}
	s.clock.advance(time.Minute)
	s.unlock()
	if len(s.v.state.Services) != 1 {
		t.Error("it has not read its own file")
	}
}

func TestNumbersInTheFileDoNotStopTheMachine(t *testing.T) {
	s := newShop(t)
	for _, kdf := range []kdfParams{{}, {Time: 1 << 30, Memory: 64, Threads: 1}, {Time: 1, Memory: 1 << 31, Threads: 1}, {Time: 1, Memory: 64, Threads: 255}, {Time: 1, Memory: 64}} {
		began := time.Now()
		s.opensNot("other numbers", s.headerWith(func(h *header) { h.KDF = kdf }))
		if took := time.Since(began); took > time.Second {
			t.Errorf("%+v takes %s", kdf, took)
		}
	}
	for _, p := range []kdfParams{slowKDF, fastKDF} {
		if !p.sane() {
			t.Errorf("its own: %+v", p)
		}
	}
}

func TestANewerFile(t *testing.T) {
	s := newShop(t)
	raw := s.headerWith(func(h *header) { h.Format++ })
	s.v.Close()
	s.write(raw)
	if _, err := Open(Options{Dir: s.dir, Origin: origin, FastKDF: true}); err == nil || !strings.Contains(err.Error(), "newer version") {
		t.Errorf("what the terminal says: %v", err)
	}
}

// What somebody does to the file while the vault runs is without any effect, and is undone.
func TestTheFileWhileTheVaultRuns(t *testing.T) {
	for when, before := range map[string]func(s *shop){"open": func(*shop) {}, "locked": (*shop).lock, "just started": (*shop).restarted} {
		for what, meddle := range map[string]func(s *shop, old []byte){
			"an older one":  func(s *shop, old []byte) { s.write(old) },
			"garbage":       func(s *shop, _ []byte) { s.write([]byte("garbage")) },
			"another inode": func(s *shop, old []byte) { os.WriteFile(s.path()+"2", old, 0o600); os.Rename(s.path()+"2", s.path()) },
			"nothing":       func(s *shop, _ []byte) { os.Remove(s.path()) },
		} {
			for then, wait := range map[string]func(s *shop){"after a round": (*shop).tick, "when it stops": func(*shop) {}} {
				t.Run(when+", "+what+", "+then, func(t *testing.T) {
					s := newShop(t)
					added := s.confirmed(s.v.AddCoadmin(ctx, s.owner, vaultgen.CoadminWrite{Name: "Night shift", Rights: everything()}))
					a, old := s.granted(5), s.read()
					if _, err := s.v.RemoveCoadmin(ctx, s.owner, added.Id, false); err != nil {
						t.Fatal(err)
					}
					before(s)
					meddle(s, old)
					wait(s)
					s.restarted()
					s.unlock()
					s.worksNot(*added.Key)("after the next start")
					if got := s.access(a.Id); got.State != vaultgen.AccessActive {
						t.Errorf("the access: %+v", got)
					}
					if n := s.says("Somebody changed or removed the vault's file"); then == "after a round" && when != "just started" && n != 1 {
						t.Errorf("the log says it %d times", n)
					}
				})
			}
		}
	}
}

func TestTheLogIsNotFilledWithTheSameWarning(t *testing.T) {
	s := newShop(t)
	for range 20 {
		s.write([]byte("garbage"))
		s.tick()
		if len(s.read()) < 100 {
			t.Fatal("the vault has not written its file again")
		}
		s.clock.advance(time.Minute)
	}
	if n := s.says("Somebody changed or removed"); n != 1 {
		t.Errorf("it stands there %d times", n)
	}
	s.clock.advance(time.Hour)
	s.write([]byte("garbage"))
	s.tick()
	if n := s.says("Somebody changed or removed"); n != 2 {
		t.Errorf("an hour later it stands there %d times", n)
	}
	s.lock()
	for range 20 {
		_ = s.v.Unlock(ctx, Caller{}, "a wrong passphrase")
		s.clock.advance(time.Minute)
	}
	if n := s.says("wrong passphrase"); n != 1 {
		t.Errorf("wrong passphrases stand there %d times", n)
	}
}

// blocked keeps the vault from writing its file, and gives a way back.
func (s *shop) blocked() (back func()) {
	s.t.Helper()
	if err := errors.Join(os.Remove(s.path()), os.MkdirAll(filepath.Join(s.path(), "x"), 0o700)); err != nil {
		s.t.Fatal(err)
	}
	return func() {
		if err := os.RemoveAll(s.path()); err != nil {
			s.t.Fatal(err)
		}
	}
}

// A vault that cannot write goes on with what takes power away, and hands out nothing new.
func TestAVaultThatCannotWriteItsFile(t *testing.T) {
	s := newShop(t)
	added := s.confirmed(s.v.AddCoadmin(ctx, s.owner, vaultgen.CoadminWrite{Name: "Night shift", Rights: everything()}))
	night, r := s.let(added), s.ask(5)
	accounts := []vaultgen.Access{s.granted(1), s.granted(1), s.granted(1), s.granted(9)}
	last := s.read()
	if me, _ := s.v.Me(ctx, s.owner); me.Problem != nil {
		t.Errorf("nothing is wrong yet: %s", *me.Problem)
	}
	back := s.blocked()
	_, err := s.v.Approve(ctx, night, r.Id, approveAll)
	refused(t, "granting something", err, 500, "cannot write its file")
	if got, _ := s.v.GetRequest(ctx, s.owner, r.Id); got.Status != vaultgen.RequestWaiting || s.fake.count() != 4 {
		t.Errorf("it was granted all the same: %+v", got)
	}
	_, err = s.v.Ask(ctx, s.aipm, vaultgen.Ask{Project: vaultgen.Project{Handle: "0x995", Name: "Web shop"}, PackageId: s.pack, Hours: 1, Reason: "x", Recipient: s.prog.key()})
	refused(t, "asking for something", err, 500, "cannot write its file")

	s.clock.advance(2 * time.Hour)
	for range 3 {
		_ = s.v.Tick(ctx)
	}
	for i, a := range accounts {
		if want := i == 3; s.has(a.Account) != want {
			t.Errorf("account %d is there: %v", i+1, !want)
		}
	}
	if _, err := s.v.EndAccess(ctx, s.owner, accounts[3].Id); err != nil || s.has(accounts[3].Account) {
		t.Errorf("ending one: %v", err)
	}
	if _, err := s.v.RemoveCoadmin(ctx, s.owner, added.Id, false); err != nil {
		t.Errorf("taking a key away: %v", err)
	}
	s.worksNot(*added.Key)("at once")
	if me, _ := s.v.Me(ctx, s.owner); me.Problem == nil {
		t.Error("the owner does not read that something is wrong")
	}
	if n := s.says("The vault cannot write its file"); n != 1 {
		t.Errorf("the log says it %d times", n)
	}
	if half, _ := filepath.Glob(filepath.Join(s.dir, "vault-*.new")); len(half) != 0 {
		t.Errorf("what could not be written is left there: %v", half)
	}
	back()
	s.write(last) // as with a full disk: the file is still as it was written last
	s.tick()
	if me, _ := s.v.Me(ctx, s.owner); me.Problem != nil {
		t.Errorf("it is over, and the owner reads %s", *me.Problem)
	}
	s.everywhere(s.worksNot(*added.Key))
	if n := s.says("Somebody changed or removed"); n != 0 {
		t.Error("nobody changed the file: the vault could not write it")
	}
}

func TestAStartWithoutAFileThatCanBeWritten(t *testing.T) {
	s := newShop(t)
	a := s.granted(1)
	s.restarted()
	back := s.blocked()
	s.clock.advance(2 * time.Hour)
	s.unlock()
	_ = s.v.Tick(ctx)
	if s.has(a.Account) {
		t.Error("the account is still there")
	}
	if me, _ := s.v.Me(ctx, s.owner); me.Problem == nil {
		t.Error("the owner does not read that something is wrong")
	}
	back()
	s.tick()
	s.restarted()
	s.unlock()
	if got := s.access(a.Id); got.State != vaultgen.AccessEnded {
		t.Errorf("%+v", got)
	}
}

// The vault cannot tell an older file from the last one when it starts. Its owner can.
func TestTheOwnerSeesWhenTheFileWasWritten(t *testing.T) {
	s := newShop(t)
	s.v.Close()
	old, when := s.read(), s.v.header.Saved
	s.clock.advance(72 * time.Hour)
	s.v = open(t, s.dir, s.clock, s.fake)
	s.restarted()
	s.unlock()
	s.coadmin(vaultgen.CoadminRights{Offer: true})
	s.v.Close()
	s.write(old)
	s.restarted()
	if me, err := s.v.Me(ctx, s.owner); err != nil || me.SavedAt == nil || !me.SavedAt.Equal(when) {
		t.Errorf("before the passphrase: %+v %v", me, err)
	}
	if me, _ := s.v.Me(ctx, Caller{Role: vaultgen.RoleNone}); me.SavedAt != nil {
		t.Error("anybody reads it")
	}
	s.unlock()
	if s.says("last written on 2026-12-28 at 09:00 UTC") != 1 {
		t.Error("the log does not say it")
	}
}

func TestOneVaultForAFolder(t *testing.T) {
	s := newShop(t)
	if _, err := Open(Options{Dir: s.dir, Origin: origin, FastKDF: true}); !errors.Is(err, errNotAlone) {
		t.Errorf("a second one: %v", err)
	}
	s.v.Close()
	s.v = open(t, s.dir, s.clock, s.fake)
}

func TestAStopWhileTheFileIsWritten(t *testing.T) {
	s := newShop(t)
	s.v.Close()
	half := filepath.Join(s.dir, "vault-123.new")
	if err := os.WriteFile(half, s.read()[:200], 0o600); err != nil {
		t.Fatal(err)
	}
	s.v = open(t, s.dir, s.clock, s.fake)
	if _, err := os.Stat(half); err == nil {
		t.Error("half a file stays there")
	}
	if err := s.v.Unlock(ctx, Caller{}, phrase); err != nil {
		t.Error(err)
	}
}

func TestAFileThatComesWhileANewVaultWaits(t *testing.T) {
	s, f := newShop(t), fresh(t)
	raw := s.read()
	f.write(raw)
	_, err := f.v.SetUp(ctx, f.v.SetupCode(), phrase)
	refused(t, "setting it up", err, 409, "start it again")
	if !bytes.Equal(f.read(), raw) {
		t.Error("the file that somebody brought back is overwritten")
	}
}

// A vault that has stopped writes nothing any more: another one may work with its file by then.
func TestAStoppedVaultLeavesTheFileAlone(t *testing.T) {
	s := newShop(t)
	a, old := s.granted(5), s.v
	s.v.Close()
	s.v = open(t, s.dir, s.clock, s.fake)
	if err := s.v.Unlock(ctx, Caller{}, phrase); err != nil {
		t.Fatal(err)
	}
	now := s.read()
	_ = old.hold(func(t *change) error { t.note(Caller{}, "late", "", "An account was made late"); return nil })
	_, _ = old.EndAccess(ctx, s.aipm, a.Id)
	_, _, _ = old.Tick(ctx), old.Close(), old.Close()
	if !bytes.Equal(s.read(), now) {
		t.Error("the file was written by the one that had stopped")
	}
	if !s.has(a.Account) {
		t.Error("it ended something there")
	}

	s.v.Close() // and one that was never opened
	old = open(t, s.dir, s.clock, s.fake)
	old.Close()
	s.restarted()
	s.unlock()
	now = s.read()
	_, _ = old.Tick(ctx), old.Close()
	if !bytes.Equal(s.read(), now) {
		t.Error("the one that was never opened has put its old file back")
	}
}

/* ---- before the vault was opened ---- */

func TestBeforeTheVaultWasOpenedItKnowsNothing(t *testing.T) {
	s := newShop(t)
	a, r := s.granted(5), s.ask(1)
	s.restarted()
	if _, ok := s.v.Key(ctx, s.aipmKey); ok || s.v.Opened() {
		t.Error("a key works")
	}
	for what, c := range map[string]Caller{"the server": s.aipm, "the owner": s.owner} {
		_, err := s.v.EndAccess(ctx, c, a.Id)
		refused(t, "ending an access: "+what, err, 423, "not opened")
		_, err = s.v.Decline(ctx, c, r.Id, nil)
		refused(t, "answering: "+what, err, 423, "not opened")
		_, err = s.v.ListPackages(ctx, c)
		refused(t, "what is offered: "+what, err, 423, "not opened")
	}
	_, err := s.v.ListDrivers(s.owner)
	refused(t, "what it can do", err, 423, "not opened")
	_, err = s.v.AddClient(ctx, s.owner, vaultgen.ClientAdd{Name: "Another one"})
	refused(t, "letting somebody in", err, 423, "not opened")
	if err := s.v.Tick(ctx); err != nil {
		t.Errorf("a round: %v", err)
	}
	if me, err := s.v.Me(ctx, s.owner); err != nil || me.Role != vaultgen.RoleOwner {
		t.Errorf("the owner is signed in: %+v %v", me, err)
	}
	s.unlock()
	if _, ok := s.v.Key(ctx, s.aipmKey); !ok {
		t.Error("then the key does not work")
	}
	if s.says("A browser signed in with a passkey") != 1 {
		t.Error("the log does not have what happened before")
	}
}

func TestACopiedPasskeyBeforeTheVaultWasOpened(t *testing.T) {
	s := newShop(t)
	in := func() error {
		c, _ := s.v.StartSignIn(ctx)
		_, err := s.v.SignIn(ctx, s.key.Sign(c))
		return err
	}
	s.key.Count = 7
	if err := in(); err != nil {
		t.Fatal(err)
	}
	s.key.Count = 9
	s.restarted() // signs in
	s.key.Count = 8
	refused(t, "a copy of it", in(), 403, "copy")
	s.unlock()
	s.key.Count = 9
	refused(t, "and after it was opened", in(), 403, "copy")
	s.key.Count = 10
	if err := in(); err != nil {
		t.Error(err)
	}
	if s.says("may have a copy") != 2 {
		t.Error("the log does not say it")
	}
}

// What is written into the log before the vault was opened reaches the audit log once.
func TestTheLinesOfThisRun(t *testing.T) {
	s := newShop(t)
	if got, _ := s.v.EntriesAfter(ctx, 0); len(got) == 0 || got[0].Action != "vault.setup" {
		t.Errorf("the first run: %s", logText(got))
	}
	s.restarted()
	if got, err := s.v.EntriesAfter(ctx, s.v.LastEntry(ctx)); err != nil || len(got) != 0 {
		t.Errorf("before it was opened: %s %v", logText(got), err)
	}
	last := s.v.LastEntry(ctx)
	s.unlock()
	got, _ := s.v.EntriesAfter(ctx, last)
	if len(got) != 2 || got[0].Action != "owner.signin" || got[1].Action != "vault.unlock" {
		t.Errorf("then: %s", logText(got))
	}
	if more, _ := s.v.EntriesAfter(ctx, got[1].Seq); len(more) != 0 {
		t.Errorf("once: %s", logText(more))
	}
}

/* ---- how much is kept ---- */

func TestWhatIsForgottenFirst(t *testing.T) {
	s := newShop(t)
	kept, waits := s.granted(5), s.ask(3)
	if _, err := s.v.EndAccess(ctx, s.owner, kept.Id); err != nil {
		t.Fatal(err)
	}
	if err := s.v.hold(func(t *change) error { // somebody asks, and takes it back, all day long
		one := t.Requests[waits.Id]
		one.Status, one.Access = vaultgen.RequestDeclined, ""
		for range mostOver + mostOver/10 {
			one.ID, one.Nr = newID("req"), t.nr()
			t.Requests[one.ID] = one
		}
		for range mostEntries + mostEntries/10 {
			t.note(s.aipm, "request.ask", "0x995", "“Web shop” asks")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	now := s.v.state
	if len(now.Requests) != mostOver || len(now.Log) > mostEntries+mostEntries/10 {
		t.Errorf("%d requests and %d lines are kept", len(now.Requests), len(now.Log))
	}
	if _, ok := now.Accesses[kept.Id]; !ok || now.Requests[waits.Id].Status != vaultgen.RequestWaiting {
		t.Error("what somebody got, or what still waits, is forgotten for it")
	}
	if now.Log[0].Action != "vault.setup" {
		t.Errorf("other lines are pushed out: %+v", now.Log[0])
	}
	for i := 1; i < len(now.Log); i++ {
		if now.Log[i].Seq <= now.Log[i-1].Seq {
			t.Fatal("the lines are not in their order")
		}
	}
	if info, err := os.Stat(s.path()); err != nil || info.Size() > 8<<20 {
		t.Errorf("the file has %d bytes: %v", info.Size(), err)
	}
}

/* ---- in the middle of a change ---- */

type fallsOverComparing struct{ *fakeDriver }

func (fallsOverComparing) Within(driver.Values, driver.Values) error { panic("oh") }

// Something falls over inside a change: the vault goes on, and nothing of the change is there.
func TestAChangeThatFallsOver(t *testing.T) {
	s := newShop(t)
	s.v.AddDriver(fallsOverComparing{s.fake})
	func() {
		defer func() { _ = recover() }() // as the server does for each request
		_, _ = s.v.Ask(ctx, s.aipm, vaultgen.Ask{Project: vaultgen.Project{Handle: "0x995", Name: "Web shop"}, PackageId: s.pack, Hours: 1, Reason: "x", Recipient: s.prog.key()})
	}()
	s.v.AddDriver(s.fake)
	done := make(chan struct{})
	go func() { s.ask(2); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("nothing goes on")
	}
	if all, _ := s.v.ListRequests(ctx, s.owner, "", ""); len(all) != 1 {
		t.Errorf("%+v", all)
	}
}

// Whoever can write into the vault's folder must not stop it with what stands in the place of its file.
func TestWhatElseStandsInPlaceOfTheFile(t *testing.T) {
	s := newShop(t)
	for name, put := range map[string]func() error{
		"a named pipe":              func() error { return pipe(s.path()) },
		"a file of eight terabytes": func() error { return errors.Join(os.WriteFile(s.path(), nil, 0o600), os.Truncate(s.path(), 8<<40)) },
		"a link":                    func() error { return os.Symlink("/dev/zero", s.path()) },
	} {
		a := s.granted(5)
		// First nothing else happens, so that the vault looks at what is there. Then an access ends.
		for _, wait := range []time.Duration{time.Minute, 6 * time.Hour} {
			if err := os.Remove(s.path()); err != nil {
				t.Fatal(err)
			}
			if err := put(); err != nil {
				t.Skip(err)
			}
			done := make(chan bool)
			go func() {
				s.clock.advance(wait)
				s.tick()
				close(done)
			}()
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Fatalf("%s stops the vault", name)
			}
			if is, err := os.Lstat(s.path()); err != nil || !is.Mode().IsRegular() || is.Size() > 1<<20 {
				t.Errorf("%s: the vault has not written its file again: %v %v", name, is, err)
			}
		}
		if s.access(a.Id).State != vaultgen.AccessEnded {
			t.Errorf("%s: the access goes on", name)
		}
	}
	// And at the start.
	s.v.Close()
	if err := errors.Join(os.Remove(s.path()), pipe(s.path())); err != nil {
		t.Skip(err)
	}
	if _, err := Open(Options{Dir: s.dir, Origin: origin}); err == nil {
		t.Error("it starts as if it were new")
	}
}

// The vault looks at its file every few seconds. When it is as it was left, nothing is written and
// nobody is accused.
func TestItsOwnFileIsLeftAlone(t *testing.T) {
	s := newShop(t)
	s.granted(5)
	before, err := os.Stat(s.path())
	if err != nil {
		t.Fatal(err)
	}
	for range 5 {
		s.clock.advance(2 * time.Minute)
		s.tick()
	}
	after, err := os.Stat(s.path())
	if err != nil || !os.SameFile(before, after) || s.says("Somebody changed") != 0 {
		t.Errorf("it was written again: %v %v", err, after)
	}
}
