package vault

import (
	"encoding/base64"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/nacl/box"

	"github.com/7c/aipm/internal/api/vaultgen"
)

func (r recipient) opens(sealed string) bool {
	raw, _ := base64.RawURLEncoding.DecodeString(sealed)
	_, ok := box.OpenAnonymous(nil, raw, r.public, r.private)
	return ok
}

func (s *shop) byHand() {
	s.t.Helper()
	hand := s.confirmed(s.v.AddService(ctx, s.owner, vaultgen.ServiceAdd{Name: "Statistics", Driver: "by_hand", Address: "https://stats.example.com", Ceiling: &vaultgen.Ceiling{Rights: vaultgen.Values{}, MaxHours: 9}})).Id
	s.pack = s.confirmed(s.v.AddPackage(ctx, s.owner, vaultgen.PackageWrite{ServiceId: hand, Title: "Numbers", Rights: vaultgen.Values{"what": "Read"}, MaxHours: 9})).Id
}

func logText(all []vaultgen.LogEntry) string {
	var out []string
	for _, e := range all {
		out = append(out, e.Summary)
	}
	return strings.Join(out, "\n")
}

func (s *shop) lock() {
	s.t.Helper()
	if err := s.v.Lock(ctx, s.owner); err != nil {
		s.t.Fatal(err)
	}
}

func (s *shop) unlock() {
	s.t.Helper()
	if err := s.v.Unlock(ctx, s.owner, phrase); err != nil {
		s.t.Fatal(err)
	}
	if s.owner.early { // it could do nothing else so far
		s.owner = s.v.Browser(s.token)
	}
}

// everywhere checks something now, after the vault was opened again, and after the next start.
func (s *shop) everywhere(check func(when string)) {
	s.t.Helper()
	check("at once")
	s.lock()
	check("while it is locked")
	s.unlock()
	check("after it was opened again")
	s.restarted()
	s.unlock()
	check("after the next start")
}

func (s *shop) worksNot(key string) func(when string) {
	return func(when string) {
		s.t.Helper()
		if _, ok := s.v.Key(ctx, key); ok {
			s.t.Errorf("%s: a key that was taken away works", when)
		}
	}
}

func everything() vaultgen.CoadminRights {
	all := []string{"*"}
	return vaultgen.CoadminRights{Grant: &vaultgen.GrantRight{Clients: all, Projects: all, Services: all, MaxHours: 5, PerDay: 999}}
}

func (s *shop) has(account string) bool {
	s.fake.mu.Lock()
	defer s.fake.mu.Unlock()
	_, there := s.fake.accounts[account]
	return there
}

// says looks for words in the log, and counts them.
func (s *shop) says(words string) int {
	s.t.Helper()
	log, err := s.v.Log(ctx, s.owner, 0, 200)
	if err != nil {
		s.t.Fatal(err)
	}
	return strings.Count(logText(log), words)
}

// rounds lets hours go by in which the vault cleans up.
func (s *shop) rounds() {
	for range 5 {
		if err := s.v.Tick(ctx); err != nil {
			s.t.Logf("a round: %v", err)
		}
		s.clock.advance(3 * time.Hour)
	}
}

// holdsOn says which accounts the service cannot remove just now.
func (s *shop) holdsOn(accounts ...string) {
	s.fake.mu.Lock()
	defer s.fake.mu.Unlock()
	s.fake.stuck = accounts
}

// sealedFor is the login of an access as the vault keeps it.
func (s *shop) sealedFor(access string) string { return s.v.state.Accesses[access].Sealed }

// snapshot is everything that the vault knows.
func (s *shop) snapshot() []byte {
	raw, err := json.Marshal(s.v.state)
	if err != nil {
		s.t.Fatal(err)
	}
	return raw
}

// maps are all lists of a state, and there is something in each.
func (s *state) maps(t *testing.T) (out []reflect.Value) {
	all := reflect.ValueOf(s).Elem()
	for i := range all.NumField() {
		if of := all.Field(i); of.Kind() == reflect.Map {
			if of.Len() == 0 {
				t.Errorf("there are none of the %s", all.Type().Field(i).Name)
			}
			out = append(out, of)
		}
	}
	return out
}
