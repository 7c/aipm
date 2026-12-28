package vault

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/vault/driver"
)

// The vault works from its memory alone. Its file is a sealed copy of that for the next start, see
// file.go, and is not asked while the vault runs. So whoever can write the file changes nothing of
// what is valid, and there is no case in which the two have to be compared.

// state is everything that the vault knows. Nobody changes one that others can see: a change makes a
// new one, and what is in it stays as it is too.
type state struct {
	Passkeys map[string]passkey     `json:"passkeys"`
	Keys     map[string]key         `json:"keys"` // of co-admins and AIPM servers
	Services map[string]service     `json:"services"`
	Packages map[string]pack        `json:"packages"`
	Standing map[string]standing    `json:"standing"`
	Requests map[string]request     `json:"requests"`
	Accesses map[string]access      `json:"accesses"`
	Log      []vaultgen.LogEntry    `json:"log"`
	Entries  int64                  `json:"entries"` // of the log so far
	Made     int64                  `json:"made"`    // counts what is made, for the order
	Grants   map[string][]time.Time `json:"grants"`  // when each co-admin and standing approval has granted something, for a day
}

type passkey struct {
	ID         string    `json:"id"`
	Nr         int64     `json:"nr"`
	Credential string    `json:"credential"`
	Public     []byte    `json:"public"`
	Name       string    `json:"name"`
	Count      uint32    `json:"count"`
	Created    time.Time `json:"created"`
	Used       time.Time `json:"used,omitzero"`
}

type key struct {
	ID      string                 `json:"id"`
	Nr      int64                  `json:"nr"`
	Kind    vaultgen.MeRole        `json:"kind"` // co-admin or client
	Name    string                 `json:"name"`
	Hash    []byte                 `json:"hash"` // the key itself is shown once and kept nowhere
	Rights  vaultgen.CoadminRights `json:"rights"`
	Created time.Time              `json:"created"`
	Used    time.Time              `json:"used,omitzero"`
}

type service struct {
	ID      string            `json:"id"`
	Nr      int64             `json:"nr"`
	Name    string            `json:"name"`
	Kind    string            `json:"kind"` // of its driver
	Address string            `json:"address"`
	Login   []byte            `json:"login"` // sealed for this address, see sealLogin
	Ceiling *vaultgen.Ceiling `json:"ceiling,omitempty"`
	Created time.Time         `json:"created"`
	By      string            `json:"by"`
	// What follows is about the password of the vault's account there, see renew.go.
	Every   int       `json:"every,omitempty"`   // the days after which the vault changes it again; 0 is never
	Planned time.Time `json:"planned,omitzero"`  // when the owner decided that, unless it was changed since: the days count from then
	Changed time.Time `json:"changed,omitzero"`  // when the vault changed it last; never, when somebody typed it in
	Next    []byte    `json:"next,omitempty"`    // a login that the service may have heard of already, sealed like Login
	Asked   time.Time `json:"asked,omitzero"`    // when it was told
	Trouble string    `json:"trouble,omitempty"` // why it was not changed
	Tries   int       `json:"tries,omitempty"`   // how often since it last was
	NextTry time.Time `json:"next_try,omitzero"`
}

type pack struct {
	ID       string        `json:"id"`
	Nr       int64         `json:"nr"`
	Service  string        `json:"service"`
	Title    string        `json:"title"`
	Rights   driver.Values `json:"rights"`
	MaxHours int           `json:"max_hours"`
	By       string        `json:"by"`
	Changed  time.Time     `json:"changed"`
}

// request keeps what was asked for as it was then: that is what is approved.
type request struct {
	ID           string                 `json:"id"`
	Nr           int64                  `json:"nr"`
	Client       string                 `json:"client"`
	ClientName   string                 `json:"client_name"`
	Project      string                 `json:"project"`
	ProjectName  string                 `json:"project_name"`
	Package      string                 `json:"package"`
	PackageTitle string                 `json:"package_title"`
	Service      string                 `json:"service"`
	ServiceName  string                 `json:"service_name"`
	Kind         string                 `json:"kind"` // of the service
	Rights       driver.Values          `json:"rights"`
	Hours        int                    `json:"hours"`
	Reason       string                 `json:"reason"`
	Recipient    string                 `json:"recipient"`
	From         string                 `json:"from,omitempty"` // the machine, by what the AIPM server says
	OfferedBy    string                 `json:"offered_by"`
	Status       vaultgen.RequestStatus `json:"status"`
	Asked        time.Time              `json:"asked"`
	Answered     time.Time              `json:"answered,omitzero"`
	AnsweredBy   string                 `json:"answered_by,omitempty"`
	Note         string                 `json:"note,omitempty"`
	Access       string                 `json:"access,omitempty"`
}

func newState() *state {
	return &state{Passkeys: map[string]passkey{}, Keys: map[string]key{}, Services: map[string]service{}, Packages: map[string]pack{}, Standing: map[string]standing{},
		Requests: map[string]request{}, Accesses: map[string]access{}, Grants: map[string][]time.Time{}}
}

func (s *state) clone() *state {
	return &state{Passkeys: maps.Clone(s.Passkeys), Keys: maps.Clone(s.Keys), Services: maps.Clone(s.Services), Packages: maps.Clone(s.Packages), Standing: maps.Clone(s.Standing),
		Requests: maps.Clone(s.Requests), Accesses: maps.Clone(s.Accesses), Log: s.Log, Entries: s.Entries, Made: s.Made, Grants: maps.Clone(s.Grants)}
}

// sorted lists what a condition takes, in the order in which it was made.
func sorted[T any](all map[string]T, nr func(T) int64, wanted func(T) bool) []T {
	var out []T
	for _, one := range all {
		if wanted == nil || wanted(one) {
			out = append(out, one)
		}
	}
	slices.SortFunc(out, func(a, b T) int { return cmp.Compare(nr(a), nr(b)) })
	return out
}

func (s *state) service(id string) (service, error) {
	if one, ok := s.Services[id]; ok {
		return one, nil
	}
	return service{}, notFound("there is no such service")
}

func (s *state) pack(id string) (pack, error) {
	if one, ok := s.Packages[id]; ok {
		return one, nil
	}
	return pack{}, notFound("there is no such package")
}

func (s *state) keyOf(kind vaultgen.MeRole, id string) (key, error) {
	if one, ok := s.Keys[id]; ok && one.Kind == kind {
		return one, nil
	}
	return key{}, notFound("there is no such key")
}

// nameOf is what a service is called now, or was called when it was there.
func (s *state) nameOf(service, then string) string {
	if one, ok := s.Services[service]; ok {
		return one.Name
	}
	return then
}

/* ---- reading and changing it ---- */

// knows gives what the vault knows now. Before it was opened for the first time since its start it
// knows nothing.
func (v *Vault) knows() (*state, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.state == nil {
		return nil, ErrNotOpened
	}
	return v.state, nil
}

// change is a new state on its way.
type change struct {
	*state
	v      *Vault
	at     time.Time
	isOpen bool // at the beginning: locking the vault in the middle changes nothing
}

// open is for what only an open vault does.
func (t *change) open() error {
	if !t.isOpen {
		return errLocked
	}
	return nil
}

func (t *change) nr() int64 {
	t.Made++
	return t.Made
}

// note writes one line of the log. The sentence is the vault's, never an agent's.
func (t *change) note(by Caller, action, project, format string, args ...any) {
	who := by.said()
	if by.Role == "" && by.standing == "" {
		who = "vault"
	}
	t.add(vaultgen.LogEntry{At: t.at, By: who, Action: action, Summary: fmt.Sprintf(format, args...), Project: someText(project)})
}

func (t *change) add(e vaultgen.LogEntry) {
	t.Entries++
	e.Seq = t.Entries
	if over := len(t.Log) - mostEntries; over >= mostEntries/10 {
		// Any project can ask and take back as often as it likes, and a co-admin can offer something each
		// day. That pushes out nothing of who got what.
		t.Log = slices.Clone(t.Log)
		for _, first := range []string{"request.", "package."} {
			t.Log = slices.DeleteFunc(t.Log, func(e vaultgen.LogEntry) bool {
				if over <= 0 || !strings.HasPrefix(e.Action, first) {
					return false
				}
				over--
				return true
			})
		}
		t.Log = t.Log[max(0, len(t.Log)-mostEntries):]
	}
	t.Log = append(t.Log, e)
}

// How much of what is over the vault remembers: all of it is written again with every change.
const (
	mostEntries = 10_000 // of the log
	mostOver    = 2_000  // requests
)

// tidy forgets the oldest requests that are over, those first that nothing came of.
func (t *change) tidy() {
	if len(t.Requests) <= mostOver+mostOver/10 {
		return
	}
	old := sorted(t.Requests, func(r request) int64 { return r.Nr }, func(r request) bool {
		a, ok := t.Accesses[r.Access]
		return r.Status != vaultgen.RequestWaiting && (!ok || a.isOver() && !a.looked() && !a.Stays)
	})
	slices.SortStableFunc(old, func(a, b request) int { return cmp.Compare(min(len(a.Access), 1), min(len(b.Access), 1)) })
	for _, r := range old[:max(0, min(len(old), len(t.Requests)-mostOver))] {
		delete(t.Requests, r.ID)
		delete(t.Accesses, r.Access)
	}
}

// errNothing ends a change that has nothing to do.
var errNothing = errors.New("nothing to change")

// change makes something new valid, and only an open vault does that. It is so once it is in the file
// too, and otherwise not at all. One change goes after the other.
func (v *Vault) change(fn func(t *change) error) error {
	return v.accept(func(t *change) error {
		if err := t.open(); err != nil {
			return err
		}
		return fn(t)
	})
}

// accept is for what hands out nothing: a locked vault takes it too.
func (v *Vault) accept(fn func(t *change) error) error {
	return v.become(fn, func(next *state) error {
		if err := v.save(next); err != nil {
			return fail(500, "not_saved", "nothing was changed, since the vault cannot write its file: %v", err)
		}
		v.show(next)
		v.mu.Lock()
		defer v.mu.Unlock()
		v.unsaved = nil
		return nil
	})
}

// hold is for what is so whatever the file takes: something was taken away, or an account was made or
// is gone. The file gets it as soon as it can be written.
func (v *Vault) hold(fn func(t *change) error) error {
	return v.become(fn, func(next *state) error {
		v.show(next)
		err := v.save(next)
		v.mu.Lock()
		defer v.mu.Unlock()
		v.unsaved = err
		return nil
	})
}

// mention is for what is not worth writing the file: it goes there with the next change.
func (v *Vault) mention(fn func(t *change) error) error {
	return v.become(fn, func(next *state) error { v.show(next); return nil })
}

func (v *Vault) become(fn func(t *change) error, done func(next *state) error) error {
	v.changing.Lock()
	defer v.changing.Unlock()
	v.mu.Lock()
	if v.state == nil {
		v.mu.Unlock()
		return ErrNotOpened
	}
	t := &change{state: v.state.clone(), v: v, at: v.now(), isOpen: v.key != nil}
	v.mu.Unlock()
	if err := fn(t); errors.Is(err, errNothing) {
		return nil
	} else if err != nil {
		return err
	}
	t.tidy()
	return done(t.state)
}

func (v *Vault) show(next *state) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.state = next
}

// rarely says yes once an hour for the same thing, so that nobody fills the log with it.
func (v *Vault) rarely(what string) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if last, ok := v.said[what]; ok && v.now().Sub(last).Abs() < time.Hour {
		return false
	}
	v.said[what] = v.now()
	return true
}
