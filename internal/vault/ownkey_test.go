package vault

import (
	"bytes"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/vault/driver"
)

// newKeyed is a shop with a second kind of service, at which the vault has a key of its own.
func newKeyed(t *testing.T) (*shop, *fakeDriver) {
	t.Helper()
	s, f := newShop(t), newFake()
	f.kind, f.keyed = "keyed", true
	s.v.AddDriver(f)
	return s, f
}

func TestWhatAMacCoversDoesNotMove(t *testing.T) {
	key := []byte("a key")
	if bytes.Equal(macOf(key, "ssh", "db1.example.com"), macOf(key, "sshdb1", ".example.com")) || bytes.Equal(macOf(key, "ssh", ""), macOf(key, "ssh")) {
		t.Error("two services have the same key")
	}
}

func TestTheVaultHasAKeyOfItsOwnForAService(t *testing.T) {
	s, f := newKeyed(t)
	kinds, err := s.v.ListDrivers(s.owner)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range kinds {
		if k.OwnKey != (k.Kind == "keyed") {
			t.Errorf("%s: own key %v", k.Kind, k.OwnKey)
		}
	}
	key, err := s.v.ServiceKey(s.owner, "keyed", "web1.example.com:22")
	if err != nil || !strings.HasPrefix(key.LetIn, "let in ") || key.Address != "web1.example.com:22" {
		t.Fatalf("%+v %v", key, err)
	}
	if again, _ := s.v.ServiceKey(s.owner, "keyed", "web1.example.com:22"); again != key {
		t.Error("it is another one each time")
	}
	if other, _ := s.v.ServiceKey(s.owner, "keyed", "web2.example.com:22"); other.LetIn == key.LetIn {
		t.Error("two services have the same one")
	}
	_, err = s.v.ServiceKey(s.owner, "fake", "db1.example.com:3306")
	refused(t, "a kind without one", err, 404, "")
	_, err = s.v.ServiceKey(s.owner, "nothing", "db1.example.com:3306")
	refused(t, "a kind there is not", err, 400, "")
	adder := s.coadmin(vaultgen.CoadminRights{AddServices: true})
	if _, err := s.v.ServiceKey(adder, "keyed", "web1.example.com:22"); err != nil {
		t.Errorf("who may add services needs it: %v", err)
	}
	_, err = s.v.ServiceKey(s.coadmin(vaultgen.CoadminRights{Offer: true}), "keyed", "web1.example.com:22")
	refused(t, "another co-admin", err, 403, "")
	_, err = s.v.ServiceKey(s.aipm, "keyed", "web1.example.com:22")
	refused(t, "an AIPM server", err, 403, "")

	// it is the one that the driver gets, and it is written down nowhere
	id := s.confirmed(s.v.AddService(ctx, s.owner, vaultgen.ServiceAdd{Name: "Web server", Driver: "keyed", Address: "web1.example.com:22",
		Login: vaultgen.Values{"user": "vault", "password": "admin-pass"}, Ceiling: &vaultgen.Ceiling{Rights: level("2"), MaxHours: 72}})).Id
	if used := f.keys["web1.example.com:22"]; !strings.HasPrefix(used, strings.TrimPrefix(key.LetIn, "let in ")) {
		t.Errorf("the driver got %q, and %q was shown", used, key.LetIn)
	}
	stored := func() driver.Values {
		target, err := s.v.target(s.v.state.Services[id])
		if err != nil {
			t.Fatal(err)
		}
		return target.Login
	}
	if v := stored(); v["key"] != "" || len(v) != 2 {
		t.Errorf("%d parts are stored", len(v))
	}
	s.confirmed(s.v.ChangeService(ctx, s.owner, id, vaultgen.ServiceChange{Address: ptr("web2.example.com:22")}))
	if a, b := f.keys["web1.example.com:22"], f.keys["web2.example.com:22"]; b == "" || a == b {
		t.Error("at its new address the service gets the old key")
	}
	if v := stored(); v["key"] != "" || len(v) != 2 {
		t.Errorf("%d parts are stored after a change", len(v))
	}

	s.pack = s.confirmed(s.v.AddPackage(ctx, s.owner, vaultgen.PackageWrite{ServiceId: id, Title: "Read the logs", Rights: level("1"), MaxHours: 48})).Id
	a := s.granted(3)
	if !f.until.Equal(a.EndsAt) || a.EndsAt.Sub(a.CreatedAt) != 3*time.Hour {
		t.Errorf("the service is told %s, and the access ends %v", f.until, a.EndsAt)
	}
	if _, err := s.v.EndAccess(ctx, s.owner, a.Id); err != nil || f.count() != 0 {
		t.Errorf("ended: %v, %d are left", err, f.count())
	}

	s.v.Lock(ctx, s.owner)
	_, err = s.v.ServiceKey(s.owner, "keyed", "web1.example.com:22")
	refused(t, "while it is locked", err, 423, "")
}

func TestWhoIsConnectedRightNow(t *testing.T) {
	s := newShop(t)
	a := s.granted(1)
	s.fake.accounts["aipm_left_over"], s.fake.accounts["aipm_quiet"] = "1", "1"
	s.fake.open = map[string]int{a.Account: 3, "aipm_left_over": 1}
	check, err := s.v.CheckService(ctx, s.owner, s.service)
	want := []vaultgen.Connected{{Account: "aipm_left_over", Connections: 1}, {Account: a.Account, Project: ptr("Web shop"), Connections: 3}}
	same := func(a, b vaultgen.Connected) bool {
		return a.Account == b.Account && a.Connections == b.Connections && deref(a.Project, "") == deref(b.Project, "")
	}
	if err != nil || !slices.EqualFunc(check.Connected, want, same) || len(check.Leftovers) != 2 {
		t.Errorf("%+v %v", check, err)
	}
}
