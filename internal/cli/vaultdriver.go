package cli

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/7c/aipm/internal/vault/driver"
)

/* A driver of one's own is a program that the vault starts for a kind of service that it does not
know, see driver.Own. Here is what helps to write one. */

//go:embed drivers/guide.md
var driverGuide string

//go:embed drivers/rabbitmq.py
var driverExample string

const vaultDriverUsage = `aipm vault driver guide      what a driver of your own is asked, and what it answers
aipm vault driver example    one that works, for RabbitMQ, to begin with
aipm vault driver try FILE [ADDRESS] [--login user=admin]... [--right level=read]... [--json]   (it asks for the password, or reads the login as JSON from its input)`

func (a *app) vaultDriver(args []string) error {
	if len(args) == 0 {
		return usageError(vaultDriverUsage)
	}
	switch {
	case args[0] == "guide" && len(args) == 1:
		st := a.look()
		fmt.Fprint(a.Stdout, st.lines(driverGuide, func(line string) string {
			if strings.HasPrefix(line, "#") {
				return st.heading(line)
			}
			return st.prose(line)
		}))
		return nil
	case args[0] == "example" && len(args) == 1:
		_, err := io.WriteString(a.Stdout, driverExample)
		return err
	case args[0] == "try":
		return a.driverTry(args[1:])
	}
	return usageError(vaultDriverUsage)
}

// step is one thing that was tried.
type step struct {
	What    string `json:"what"`
	Ok      bool   `json:"ok"`
	Problem string `json:"problem,omitempty"`
}

// tryTime is as long as the vault waits.
const tryTime = 30 * time.Second

func (a *app) driverTry(args []string) error {
	flags, pos := parse(args, "login", "right")
	for name := range flags {
		if !slices.Contains([]string{"login", "right", "json"}, name) {
			return usageError(vaultDriverUsage + "\n(there is no --" + name + " here)")
		}
	}
	if len(pos) == 0 || len(pos) > 2 {
		return usageError(vaultDriverUsage)
	}
	// Whoever stops it in the middle would leave an account behind: the end of it is still tried.
	ctx, stop := a.untilSignal(os.Interrupt)
	defer stop()
	d, err := driver.NewOwn(ctx, pos[0], a.Stderr)
	if err != nil {
		return err
	}
	_, machine := flags["json"]
	st := a.look()
	if !machine {
		sayDriver(a.Stdout, st, d)
	}
	var steps []step
	if len(pos) == 2 {
		login, rights, address, err := a.tryWith(d, pos[1], flags)
		if err != nil {
			return err
		}
		steps = tryDriver(ctx, d, driver.Target{Address: address, Login: login}, rights, func(s step) {
			if machine {
				return
			}
			if s.Ok {
				fmt.Fprintf(a.Stdout, "  %s %s\n", st.ok("✔"), s.What)
			} else {
				fmt.Fprintf(a.Stdout, "  %s %s: %s\n", st.bad("✘"), s.What, s.Problem)
			}
		})
	}
	failed := slices.ContainsFunc(steps, func(s step) bool { return !s.Ok })
	if machine {
		enc := json.NewEncoder(a.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(map[string]any{"kind": d.Kind(), "title": d.Title(), "login": d.LoginFields(), "rights": d.RightsFields(), "ceiling": d.CeilingFields(), "steps": steps, "ok": !failed}); err != nil {
			return err
		}
	}
	switch {
	case failed:
		return errors.New("this driver is not ready")
	case machine:
	case len(pos) == 1:
		fmt.Fprintf(a.Stdout, "\nIt was only asked what it is for. To see it work, at a service that is there for trying: %s\n", st.command("aipm vault driver try "+pos[0]+" "+d.Example()))
	default:
		renews, _ := d.NewPassword(driver.Values{})
		if renews != nil {
			fmt.Fprintf(a.Stdout, "  %s\n", st.dim("Not tried: a new password for the admin account, since nobody would know it then."))
		}
		a.done("It does what the vault needs. Look at the service yourself whether an account gets what it should, and no more.\n")
	}
	return nil
}

// sayDriver shows what the vault has understood.
func sayDriver(out io.Writer, st style, d driver.Own) {
	started := false
	fmt.Fprintf(out, "%s %s\n", st.heading(d.Title()), st.dim("("+d.Kind()+", "+d.File()+")"))
	st.section(out, "THE SERVICE", &started)
	fmt.Fprintf(out, "  an address       %s\n  the connection   %s\n", d.Example(), d.Connects(nil))
	list := func(title string, fields []driver.Field) {
		st.section(out, title, &started)
		if len(fields) == 0 {
			fmt.Fprintln(out, "  nothing")
		}
		for _, f := range fields {
			more := []string{}
			for _, c := range f.Choices {
				more = append(more, c.Value)
			}
			text := strings.Join(more, " < ")
			if f.Secret {
				text = "secret"
			}
			if f.Required {
				text = strings.TrimPrefix(text+", required", ", ")
			}
			if text != "" {
				text = " " + st.dim("("+text+")")
			}
			fmt.Fprintf(out, "  %-16s %s%s\n", f.Name, f.Title, text)
		}
	}
	list("THE ADMIN LOGIN", d.LoginFields())
	list("WHAT A PACKAGE SAYS", d.RightsFields())
	list("WHAT ITS CEILING SAYS", d.CeilingFields())
	if gives := d.Gives(nil); len(gives) > 0 && gives[0] != "Nothing" {
		fmt.Fprintf(out, "  %s\n", st.dim("Every account gets: "+gives[0]))
	}
}

// tryWith gathers the admin login and the rights for a try. A secret is never an argument.
func (a *app) tryWith(d driver.Own, address string, flags map[string][]string) (login, rights driver.Values, at string, err error) {
	if at, err = d.Address(address); err != nil {
		return nil, nil, "", err
	}
	pairs := func(name string) (driver.Values, error) {
		out := driver.Values{}
		for _, one := range flags[name] {
			key, value, ok := strings.Cut(one, "=")
			if !ok || key == "" {
				return nil, fmt.Errorf("--%s: write it as name=value", name)
			}
			out[key] = value
		}
		return out, nil
	}
	if login, err = pairs("login"); err != nil {
		return nil, nil, "", err
	}
	fields := d.LoginFields()
	for _, f := range fields {
		if f.Secret && login[f.Name] != "" {
			return nil, nil, "", fmt.Errorf("--login %s: never give a secret as an argument, others can see it there. It is asked for, or read as JSON from the input", f.Name)
		}
	}
	switch {
	case a.Stdin == nil:
	case a.isTerminal(a.Stdin):
		for _, f := range fields {
			if !f.Secret || f.Long {
				continue
			}
			if login[f.Name], err = a.lineFrom(f.Title + ": "); err != nil {
				return nil, nil, "", err
			}
		}
	default:
		raw, err := io.ReadAll(io.LimitReader(a.Stdin, 64<<10))
		if err != nil {
			return nil, nil, "", err
		}
		more := driver.Values{}
		if len(strings.TrimSpace(string(raw))) > 0 && json.Unmarshal(raw, &more) != nil { // its message would show a part of the login
			return nil, nil, "", errors.New(`the input is no login: it has to be JSON, such as {"password": "..."}`)
		}
		maps.Copy(login, more)
	}
	maps.DeleteFunc(login, func(_, value string) bool { return value == "" })
	if login, err = d.Login(login); err != nil {
		return nil, nil, "", fmt.Errorf("the admin login: %w (--login name=value, or JSON on the input)", err)
	}
	if rights, err = pairs("right"); err != nil {
		return nil, nil, "", err
	}
	for _, f := range d.RightsFields() { // the least that there is
		switch {
		case rights[f.Name] != "" || !f.Required:
		case len(f.Choices) > 0:
			rights[f.Name] = f.Choices[0].Value
		default:
			rights[f.Name] = "aipm_try"
		}
	}
	rights, err = d.Rights(rights)
	return login, rights, at, err
}

// tryDriver does everything once that a vault asks for.
func tryDriver(ctx context.Context, d driver.Own, t driver.Target, rights driver.Values, say func(step)) []step {
	var all []step
	did := func(what string, do func(context.Context) error) bool {
		ctx, stop := context.WithTimeout(ctx, tryTime)
		defer stop()
		s := step{What: what}
		if err := do(ctx); err != nil {
			s.Problem = err.Error()
		} else {
			s.Ok = true
		}
		all = append(all, s)
		say(s)
		return s.Ok
	}
	if !did("takes the admin login", func(ctx context.Context) error { return d.Check(ctx, t) }) {
		return all
	}
	for _, f := range d.LoginFields() {
		if f.Secret && !f.Long && t.Login[f.Name] != "" {
			did("refuses another "+strings.ToLower(f.Title), func(ctx context.Context) error {
				wrong := driver.Target{Address: t.Address, Login: maps.Clone(t.Login)}
				wrong.Login[f.Name] = rand.Text()
				if d.Check(ctx, wrong) == nil {
					return errors.New("it says that this one works too, so a wrong login would go unnoticed")
				}
				return nil
			})
			break
		}
	}
	some := make([]byte, 5)
	_, _ = rand.Read(some)
	account := driver.Prefix + "try_" + hex.EncodeToString(some)
	there := func(ctx context.Context) (bool, error) {
		list, err := d.List(ctx, t)
		return slices.ContainsFunc(list, func(a driver.Account) bool { return a.Name == account }), err
	}
	made := did("makes the account "+account+" ("+strings.Join(d.Gives(rights), "; ")+")", func(ctx context.Context) error {
		login, err := d.Create(ctx, t, account, rights, time.Now().Add(time.Hour))
		if err == nil && len(login) < 2 {
			err = errors.New("the project would get no login")
		}
		return err
	})
	if made {
		did("lists it", func(ctx context.Context) error {
			if is, err := there(ctx); err != nil || is {
				return err
			}
			return errors.New("it is not in the list, so the vault would never notice one that stayed")
		})
	}
	ctx = context.WithoutCancel(ctx) // whatever happened: nothing is to stay there
	if gone := did("removes it", func(ctx context.Context) error { return d.End(ctx, t, account, rights) }); gone {
		did("says the same when it is gone already", func(ctx context.Context) error { return d.End(ctx, t, account, rights) })
	}
	return all
}
