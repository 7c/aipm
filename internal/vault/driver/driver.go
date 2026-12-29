// Package driver has what the vault knows about each kind of service. Every driver does the same
// few things, so that the page, the approval and the log are the same for all of them.
package driver

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Prefix begins the name of every account that the vault makes. A driver touches no other one.
const Prefix = "aipm_"

// ByHand is the kind of a service whose accounts a person makes and removes.
const ByHand = "by_hand"

// Values are the values of a driver's fields.
type Values map[string]string

// Shown is how much the vault shows of what a driver says went wrong, counted after OneLine. What somebody
// has to do belongs into that, so a driver says it before anything that can be long.
const Shown = 300

// OneLine makes a text fit for one line of a page, a log or a terminal, whoever wrote it: without
// control characters, also those that begin a command of a terminal, without what turns the direction
// of writing, and without what nobody can see. A sentence has to read as it is, and two names that
// look the same have to be the same.
func OneLine(text string) string {
	return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		switch {
		case unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == 0x2800: // the last is a blank that is no space
			return ' '
		case unicode.In(r, unicode.Cf, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector):
			return -1
		}
		return r
	}, text)), " ")
}

// Choice is one value a field may have.
type Choice struct{ Value, Title string }

// Field is something to fill in: a part of the admin login, or of what a package gives.
type Field struct {
	Name, Title, Help string
	Secret, Required  bool
	Long              bool // a text of several lines
	Choices           []Choice
}

// Target is a service with its admin login.
type Target struct {
	Address string
	Login   Values
}

// Account is an account that the vault made at a service.
type Account struct {
	Name string
	// Connections is how many it has open now.
	Connections int
}

// Driver knows one kind of service.
type Driver interface {
	Kind() string
	Title() string
	// Example is an address as Address takes it.
	Example() string
	LoginFields() []Field
	RightsFields() []Field
	CeilingFields() []Field

	// Address checks an address and gives it in one form.
	Address(string) (string, error)
	// Login checks the fields of an admin login, without asking the service.
	Login(Values) (Values, error)
	// Connects says how the admin login gets to the service, and who could read it on the way;
	// nothing when none is sent.
	Connects(Values) string
	// Key makes the admin login from a secret of the vault, for services at which nobody types one
	// in, and says what lets it in there. Others have none.
	Key(seed []byte) (login Values, letIn string)
	// NewPassword gives a login with a password that nobody else knows, for whoever asks Renew for it
	// then. It says why, when the account of this login should keep its own; ErrNoPassword when none
	// can be changed here at all.
	NewPassword(login Values) (Values, error)
	// Rights checks what a package is to give, and Ceiling the most that packages may give.
	Rights(Values) (Values, error)
	Ceiling(Values) (Values, error)
	// Within says why rights are more than a ceiling allows.
	Within(rights, ceiling Values) error
	// Gives says in sentences what rights or a ceiling give.
	Gives(Values) []string

	// Check tries the admin login, and whether it can do what the vault needs.
	Check(context.Context, Target) error
	// Renew has the account that signs in take the password of another login.
	Renew(ctx context.Context, t Target, next Values) error
	// Create makes the account and returns the login for whoever asked. A service that can end it by
	// itself is told until when it is.
	Create(ctx context.Context, t Target, account string, rights Values, until time.Time) (Values, error)
	// End cuts the account's connections, removes it, and returns nil only when it has seen that
	// it is gone, or Left when something else of it stays. An account that is not there has ended.
	End(ctx context.Context, t Target, account string, rights Values) error
	// List names the accounts there that begin with Prefix.
	List(context.Context, Target) ([]Account, error)
}

// Shares is what a driver has when accounts at its kind of service may come by a way to pass on what
// they may do: that would outlive them. The vault looks at it after one has ended.
type Shares interface {
	// Others says what accounts may do in what these rights are about.
	Others(ctx context.Context, t Target, rights Values) ([]Right, error)
	// Restore takes from accounts of the vault what they have beyond the rights that they were given. It
	// says of each what that was.
	Restore(ctx context.Context, t Target, given map[string]Values) (map[string]string, error)
}

// Right is what one account may do, in words.
type Right struct{ Account, May string }

// Left is what End says of an account that is gone, when something stays that the vault cannot clear away.
type Left string

func (l Left) Error() string { return string(l) }

// ErrNoPassword is that the vault cannot change a password at this kind of service.
var ErrNoPassword = errors.New("the vault cannot change a password at this kind of service")

// newPassword gives a login another password, unless its account is one that the server itself comes
// with: whoever runs the server needs that one when nothing else works any more.
func newPassword(login Values, server ...string) (Values, error) {
	if user := login["user"]; slices.Contains(server, strings.ToLower(user)) {
		return nil, fmt.Errorf("the vault signs in there as %s, the account of the server itself. Give the vault an admin account of its own first: nobody else would know the password of this one any more", user)
	}
	secret, err := password()
	if err != nil {
		return nil, err
	}
	out := maps.Clone(login)
	out["password"] = secret
	return out, nil
}

// ownPassword is one that password has made: it can stand in a statement as it is.
var ownPassword = regexp.MustCompile(`^[A-Za-z0-9]{28}_Aa1$`)

func passwordOf(next Values) (string, error) {
	if !ownPassword.MatchString(next["password"]) {
		return "", errors.New("this is no password that the vault has made")
	}
	return next["password"], nil
}

// Fill checks values against the fields: nothing missing, nothing unknown, and only choices that
// there are. It returns them without the spaces around them and without the empty ones.
func Fill(fields []Field, in Values) (Values, error) {
	out := Values{}
	for name := range in {
		if !slices.ContainsFunc(fields, func(f Field) bool { return f.Name == name }) {
			return nil, fmt.Errorf("%q is not known here", name)
		}
	}
	for _, f := range fields {
		value := in[f.Name]
		if !f.Secret { // a password may begin with a space
			value = strings.TrimSpace(value)
		}
		if value == "" {
			if f.Required {
				return nil, fmt.Errorf("%s is missing", f.Title)
			}
			continue
		}
		if len(f.Choices) > 0 && !slices.ContainsFunc(f.Choices, func(c Choice) bool { return c.Value == value }) {
			return nil, fmt.Errorf("%s cannot be %q", f.Title, value)
		}
		most := 4096
		if f.Long {
			most = 32 << 10
		}
		if len(value) > most || strings.ContainsRune(value, 0) {
			return nil, fmt.Errorf("%s is not usable", f.Title)
		}
		out[f.Name] = value
	}
	return out, nil
}

var hostName = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._-]{0,251}[A-Za-z0-9])?$`)

// hostPort checks the address of a service in a network, and adds the usual port when it has none.
func hostPort(a, usual, such string) (string, error) {
	a = strings.TrimSpace(a)
	// It is not repeated: who pastes a whole connection string pastes a password.
	wrong := errors.New("this is not an address: write it as " + such + ", without a user or a password")
	host, port := a, usual
	if ip, err := netip.ParseAddr(a); err == nil && ip.Zone() == "" {
		return net.JoinHostPort(ip.String(), port), nil
	}
	if strings.Contains(a, ":") {
		var err error
		if host, port, err = net.SplitHostPort(a); err != nil {
			return "", wrong
		}
	}
	if ip, err := netip.ParseAddr(host); (err != nil || ip.Zone() != "") && !hostName.MatchString(host) {
		return "", wrong
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return "", wrong
	}
	return net.JoinHostPort(host, port), nil
}

// Manual is for everything without a driver of its own: a person makes the account and removes it,
// and the vault keeps the time.
type Manual struct{}

var errManual = errors.New("accounts of this service are made and removed by hand")

func (Manual) Kind() string    { return ByHand }
func (Manual) Title() string   { return "By hand" }
func (Manual) Example() string { return "https://stats.example.com" }

func (Manual) LoginFields() []Field { return nil }

func (Manual) RightsFields() []Field {
	return []Field{{Name: "what", Title: "What the project gets", Required: true,
		Help: "In your words, such as: read access to the statistics. You make the account yourself, and the vault reminds you to remove it"}}
}

func (Manual) CeilingFields() []Field { return nil }

func (Manual) Login(v Values) (Values, error) { return Fill(nil, v) }
func (Manual) Connects(Values) string         { return "" }

func (Manual) Address(a string) (string, error) {
	a = OneLine(a)
	if a == "" || len(a) > 200 {
		return "", errors.New("say where the service is, such as https://stats.example.com")
	}
	return a, nil
}

func (m Manual) Rights(v Values) (Values, error) {
	out, err := Fill(m.RightsFields(), Values{"what": OneLine(v["what"])})
	if err == nil && len(out["what"]) > 300 {
		err = errors.New("What the project gets is longer than 300 characters")
	}
	return out, err
}

// Ceiling of a service by hand is only a time: a person makes each account and sees what it is for.
func (Manual) Ceiling(v Values) (Values, error) { return Fill(nil, v) }

func (Manual) Within(Values, Values) error { return nil }

func (Manual) Gives(v Values) []string {
	if v["what"] == "" {
		return []string{"Whatever you make by hand"}
	}
	return []string{v["what"]}
}

func (Manual) Check(context.Context, Target) error { return nil }
func (Manual) Key([]byte) (Values, string)         { return nil, "" }
func (Manual) NewPassword(Values) (Values, error)  { return nil, ErrNoPassword }
func (Manual) Renew(context.Context, Target, Values) error {
	return ErrNoPassword
}
func (Manual) Create(context.Context, Target, string, Values, time.Time) (Values, error) {
	return nil, errManual
}
func (Manual) End(context.Context, Target, string, Values) error { return errManual }
func (Manual) List(context.Context, Target) ([]Account, error)   { return nil, nil }
