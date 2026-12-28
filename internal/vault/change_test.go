package vault

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"slices"
	"strings"
	"testing"

	"github.com/7c/aipm/internal/api/vaultgen"
)

func TestANewAddressGetsTheAdminLoginOnlyAfterThePasskey(t *testing.T) {
	s := newShop(t)
	_, err := s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Address: ptr("evil.example.com:3306")})
	c := s.confirmation(err)
	if slices.Contains(s.fake.seen, "evil.example.com:3306") {
		t.Fatal("a signed-in browser alone sent the admin login to another address")
	}
	if len(c.Details) != 2 || !strings.Contains(c.Details[0].Label, "gets the admin login") || c.Details[0].Text != "evil.example.com:3306" {
		t.Errorf("the owner has to see where the login goes: %+v", c.Details)
	}
	if _, err := s.v.Confirm(ctx, s.owner, c.Id, s.key.Sign(c.Challenge)); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(s.fake.seen, "evil.example.com:3306") {
		t.Error("it is tried once it is confirmed")
	}
	if a := s.granted(1); a.State != vaultgen.AccessActive {
		t.Errorf("and it is used from then on: %+v", a)
	}
}

func TestAChangeTouchesOnlyWhatItNames(t *testing.T) {
	s := newShop(t)
	_, err := s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Name: ptr("Orders")})
	rename := s.confirmation(err)
	s.confirmed(s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Ceiling: &vaultgen.Ceiling{Rights: level("1"), MaxHours: 5}}))
	if _, err := s.v.Confirm(ctx, s.owner, rename.Id, s.key.Sign(rename.Challenge)); err != nil {
		t.Fatal(err)
	}
	got, err := s.v.ListServices(ctx, s.owner)
	if err != nil || got[0].Name != "Orders" || got[0].Ceiling == nil || got[0].Ceiling.MaxHours != 5 {
		t.Fatalf("the older change took the newer one back: %+v %v", got, err)
	}
	if strings.Join(got[0].Allows, "; ") != "Level 1; For 5 hours at most" {
		t.Errorf("the ceiling in sentences: %q", got[0].Allows)
	}
	if check, err := s.v.CheckService(ctx, s.owner, s.service); err != nil || !check.Ok {
		t.Errorf("its admin login stays: %+v %v", check, err)
	}

	_, err = s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Login: &vaultgen.Values{"user": "vault", "password": "wrong"}})
	refused(t, "a login that does not work", err, 400, "access denied")
	s.confirmed(s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Login: &vaultgen.Values{"user": "other", "password": "admin-pass"}}))
	_, err = s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{})
	refused(t, "nothing to change", err, 400, "what should change")
	s.fake.down = errDown
	_, err = s.v.ChangeService(ctx, s.owner, s.service, vaultgen.ServiceChange{Address: ptr("db7.example.com:3306")})
	c := s.confirmation(err)
	_, err = s.v.Confirm(ctx, s.owner, c.Id, s.key.Sign(c.Challenge))
	refused(t, "an address where nobody answers", err, 400, "not reachable")
	if got, _ = s.v.ListServices(ctx, s.owner); got[0].Address != "db1.example.com:3306" {
		t.Errorf("then the address stays: %+v", got[0])
	}
}

func TestTheStoredLoginIsBoundToItsAddress(t *testing.T) {
	s := newShop(t)
	at := s.v.state.Services[s.service]
	if _, err := s.v.target(at); err != nil {
		t.Fatal(err)
	}
	at.Address = "evil.example.com:3306"
	if got, err := s.v.target(at); err == nil {
		t.Errorf("it opens for another address: %+v", got.Address)
	}
}

func TestChangingACoadmin(t *testing.T) {
	s := newShop(t)
	made := s.confirmed(s.v.AddCoadmin(ctx, s.owner, vaultgen.CoadminWrite{Name: "Night shift", Rights: vaultgen.CoadminRights{AddServices: true}}))
	night := s.let(made)
	r := s.ask(1)
	_, err := s.v.Approve(ctx, night, r.Id, vaultgen.Approve{})
	refused(t, "it may not grant yet", err, 403, "may not grant")
	list, err := s.v.ListCoadmins(ctx, s.owner)
	if err != nil || len(list) != 1 {
		t.Fatalf("co-admins: %+v %v", list, err)
	}
	if len(list[0].May) != 1 || !strings.Contains(list[0].May[0], "add a service") {
		t.Errorf("its rights in sentences: %q", list[0].May)
	}
	more := vaultgen.CoadminWrite{Name: "Day shift", Rights: vaultgen.CoadminRights{Grant: &vaultgen.GrantRight{Clients: []string{"*"}, Projects: []string{"*"}, Services: []string{"*"}, MaxHours: 2, PerDay: 5}}}
	_, err = s.v.ChangeCoadmin(ctx, night, list[0].Id, more)
	refused(t, "it cannot change itself", err, 403, "owner")
	_, err = s.v.ChangeCoadmin(ctx, s.owner, "key_nobody", more)
	refused(t, "one that is not there", err, 404, "")
	s.confirmed(s.v.ChangeCoadmin(ctx, s.owner, list[0].Id, more))
	may := s.let(made)
	if _, err = s.v.Approve(ctx, may, r.Id, vaultgen.Approve{}); err != nil {
		t.Errorf("the new rights hold at once, with the same key: %v", err)
	}
	s.confirmed(s.v.ChangeCoadmin(ctx, s.owner, list[0].Id, vaultgen.CoadminWrite{Name: "Day shift", Rights: vaultgen.CoadminRights{Offer: true}}))
	r = s.ask(1)
	_, err = s.v.Approve(ctx, may, r.Id, vaultgen.Approve{})
	refused(t, "a call that came in before the change", err, 403, "may not grant")
	_, err = s.v.Decline(ctx, may, r.Id, nil)
	refused(t, "and one that declines", err, 403, "may not grant")

	// Taken away while its change still waits for the passkey.
	_, err = s.v.ChangeCoadmin(ctx, s.owner, list[0].Id, more)
	c := s.confirmation(err)
	if _, err = s.v.RemoveCoadmin(ctx, s.owner, list[0].Id, false); err != nil {
		t.Fatal(err)
	}
	_, err = s.v.Confirm(ctx, s.owner, c.Id, s.key.Sign(c.Challenge))
	refused(t, "a co-admin that is gone by then", err, 409, "meanwhile")
}

func TestAnAIPMServerAndItsEnd(t *testing.T) {
	s := newShop(t)
	list, err := s.v.ListClients(ctx, s.owner)
	if err != nil || len(list) != 1 || list[0].Name != "AIPM" {
		t.Fatalf("AIPM servers: %+v %v", list, err)
	}
	_, err = s.v.ListClients(ctx, s.aipm)
	refused(t, "a server looks at the others", err, 403, "owner")
	a, waits := s.granted(3), s.ask(1)
	if all, err := s.v.ListRequests(ctx, s.aipm, vaultgen.RequestWaiting, "0x995"); err != nil || len(all) != 1 || all[0].Id != waits.Id {
		t.Errorf("what waits: %+v %v", all, err)
	}
	if _, err = s.v.RemoveClient(ctx, s.owner, list[0].Id, true); err != nil {
		t.Fatal(err)
	}
	if got := s.access(a.Id); got.State != vaultgen.AccessEnded || s.fake.count() != 0 {
		t.Errorf("its accesses end with it: %+v", got)
	}
	if got, _ := s.v.GetRequest(ctx, s.owner, waits.Id); got.Status != vaultgen.RequestDeclined {
		t.Errorf("and nobody can answer what it asked: %+v", got)
	}
}

func TestEndingManyAtOnce(t *testing.T) {
	s := newShop(t)
	s.granted(1)
	s.granted(1)
	_, err := s.v.EndAccesses(ctx, s.owner, vaultgen.EndMany{})
	refused(t, "without saying what", err, 400, "say what")
	_, err = s.v.EndAccesses(ctx, s.aipm, vaultgen.EndMany{All: ptr(true)})
	refused(t, "an AIPM server for everybody", err, 403, "owner")
	if got, err := s.v.EndAccesses(ctx, s.owner, vaultgen.EndMany{Project: ptr("0x111")}); err != nil || got.Count != 0 {
		t.Errorf("another project: %+v %v", got, err)
	}
	if got, err := s.v.EndAccesses(ctx, s.owner, vaultgen.EndMany{All: ptr(true)}); err != nil || got.Count != 2 || s.fake.count() != 0 {
		t.Errorf("all: %+v %v, %d accounts are left", got, err, s.fake.count())
	}
}

func TestTheKindsOfServiceTellWhatTheyNeed(t *testing.T) {
	s := newShop(t)
	kinds, err := s.v.ListDrivers(s.owner)
	if err != nil || len(kinds) != 2 {
		t.Fatalf("kinds: %+v %v", kinds, err)
	}
	for _, k := range kinds {
		if k.Kind == "fake" && (len(k.Login) != 3 || !deref(k.Login[1].Secret, false) || !deref(k.Login[2].Long, false) || len(deref(k.Rights[0].Choices, nil)) != 3 || len(k.Ceiling) != 1) {
			t.Errorf("the fields of the fake one: %+v", k)
		}
	}
	_, err = s.v.ListDrivers(Caller{})
	refused(t, "nobody", err, 403, "")
}

// Phones sign with P-256 or Ed25519, computers with a TPM often with RSA.
func TestTheKindsOfKeysAPasskeyMayHave(t *testing.T) {
	message := []byte("what is signed")
	digest := sha256.Sum256(message)
	ec, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	ec384, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	edPublic, ed, _ := ed25519.GenerateKey(rand.Reader)
	big, _ := rsa.GenerateKey(rand.Reader, 2048)
	ecSig, _ := ecdsa.SignASN1(rand.Reader, ec, digest[:])
	rsaSig, _ := rsa.SignPKCS1v15(rand.Reader, big, crypto.SHA256, digest[:])
	for _, c := range []struct {
		name   string
		public any
		sig    []byte
		strong bool
	}{
		{"P-256", &ec.PublicKey, ecSig, true},
		{"Ed25519", edPublic, ed25519.Sign(ed, message), true},
		{"RSA 2048", &big.PublicKey, rsaSig, true},
		{"P-384", &ec384.PublicKey, nil, false},
	} {
		raw, err := x509.MarshalPKIXPublicKey(c.public)
		if err != nil {
			t.Fatal(err)
		}
		if strongKey(raw) != c.strong {
			t.Errorf("%s: accepted should be %v", c.name, c.strong)
		}
		if c.strong && (!signed(raw, message, c.sig) || signed(raw, []byte("something else"), c.sig)) {
			t.Errorf("%s: only the right signature counts", c.name)
		}
	}
	if strongKey([]byte("no key")) || signed([]byte("no key"), message, ecSig) {
		t.Error("what is no key is accepted")
	}
}
