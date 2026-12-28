package cli

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/client"
	"github.com/7c/aipm/internal/core"
	"github.com/7c/aipm/internal/vaultlink"
	"golang.org/x/term"
)

/* A co-admin is an agent that the owner of a vault let in with a key of its own. It speaks to the
vault itself and needs no AIPM on its machine. What it may do is decided there. */

//go:embed coadmin.md
var coadminGuide string

const vaultAdminUsage = `aipm vault admin [--json]                      what you may do, what waits, and what is open
aipm vault admin guide                         what the job is, and how to do it
aipm vault admin wait [--timeout SECONDS]      until something new waits
aipm vault admin approve <request> [--hours N]
aipm vault admin decline <request> [--note "why"]
aipm vault admin end <access>
aipm vault admin standing [--json]             what the human allowed beforehand, and is granted without you
aipm vault admin services                      what is there, what can be offered, and what is
aipm vault admin offer <service> --title "Read the orders" --hours 48 [--right level=read]...
aipm vault admin withdraw <package>
aipm vault admin add <name> --driver mysql --address db1.example.com:3306   (or postgresql, redis, ssh; the login comes as JSON on its input)
aipm vault admin key ssh web1.example.com      the line that lets the vault in at a server, before you add it
aipm vault admin check <service>               whether the vault still gets in there, and who is connected
aipm vault admin connect https://vault.example.com   (it asks for the key, or reads it from its input; never give the key as an argument)
aipm vault admin disconnect`

// adminConf is how a co-admin gets in, and which requests it was shown by waiting.
type adminConf struct {
	Address string   `json:"address"`
	Key     string   `json:"key"`
	Seen    []string `json:"seen,omitempty"`
}

type coadmin struct {
	*app
	conf adminConf
	c    *client.Client
}

func (a *app) vaultAdmin(args []string) error {
	what := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		what, args = args[0], args[1:]
	}
	switch what {
	case "guide":
		st := a.look()
		fmt.Fprint(a.Stdout, st.lines(coadminGuide, func(line string) string {
			if strings.HasPrefix(line, "#") {
				return st.heading(line)
			}
			return st.prose(line)
		}))
		return nil
	case "connect":
		return a.adminConnect(args)
	}
	type job struct {
		do    func(*coadmin, context.Context, []string) error
		flags []string
	}
	j, ok := map[string]job{"": {(*coadmin).show, []string{"json"}}, "wait": {(*coadmin).wait, []string{"timeout", "json"}},
		"approve": {(*coadmin).approve, []string{"hours"}}, "decline": {(*coadmin).decline, []string{"note"}}, "end": {(*coadmin).end, nil}, "standing": {(*coadmin).standing, []string{"json"}},
		"services": {(*coadmin).services, []string{"json"}}, "offer": {(*coadmin).offer, []string{"title", "hours", "right"}},
		"withdraw": {(*coadmin).withdraw, nil}, "key": {(*coadmin).key, []string{"json"}}, "check": {(*coadmin).check, []string{"json"}}, "add": {(*coadmin).add, []string{"driver", "address"}}, "disconnect": {(*coadmin).disconnect, nil}}[what]
	if !ok {
		return usageError(vaultAdminUsage)
	}
	// A slip such as --hour=2 must not grant the whole time that was asked for.
	given, _ := parse(args, j.flags...)
	for name := range given {
		if !slices.Contains(j.flags, name) {
			return usageError(vaultAdminUsage + "\n(there is no --" + name + " here)")
		}
	}
	m := &coadmin{app: a}
	raw, err := os.ReadFile(a.adminPath())
	if errors.Is(err, os.ErrNotExist) {
		return errors.New("no vault let you in as a co-admin here. The human makes the key on the vault's page, under Keys; then: aipm vault admin connect https://vault.example.com")
	}
	if err == nil {
		err = json.Unmarshal(raw, &m.conf)
	}
	if err != nil {
		return fmt.Errorf("%s cannot be read: %w", a.adminPath(), err)
	}
	m.c = adminClient(m.conf)
	return j.do(m, context.Background(), args)
}

func (a *app) adminPath() string { return filepath.Join(a.home(nil), "vault-admin.json") }

func adminClient(conf adminConf) *client.Client {
	return &client.Client{Base: conf.Address, Token: conf.Key, HTTP: &http.Client{Timeout: 3 * time.Minute, // making an account may take a while
		// The key is for the vault alone, wherever it would like to send somebody.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (a *app) keepAdmin(conf adminConf) error {
	raw, _ := json.Marshal(conf)
	if err := os.MkdirAll(a.home(nil), 0o700); err != nil {
		return err
	}
	return vaultlink.WritePrivate(a.adminPath(), raw)
}

// lineFrom reads one line of the input, for what must not stand among the arguments.
func (a *app) lineFrom(question string) (string, error) {
	if a.Stdin == nil {
		return "", nil
	}
	if a.isTerminal(a.Stdin) {
		fmt.Fprint(a.Stdout, question)
		if f, ok := a.Stdin.(*os.File); ok { // not shown while it is typed
			line, err := term.ReadPassword(int(f.Fd()))
			fmt.Fprintln(a.Stdout)
			return strings.TrimSpace(string(line)), err
		}
	}
	line, err := bufio.NewReader(io.LimitReader(a.Stdin, 4096)).ReadString('\n')
	if err != nil && err != io.EOF {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

func (a *app) adminConnect(args []string) error {
	_, pos := parse(args)
	if len(pos) != 1 {
		return usageError(vaultAdminUsage)
	}
	address, err := vaultlink.CleanAddress(pos[0])
	if err != nil {
		return err
	}
	key, err := a.lineFrom("The key that the vault showed for this co-admin: ")
	if err != nil {
		return err
	}
	if key == "" {
		return errors.New("the key is missing: the vault shows it once, when the human lets in a co-admin")
	}
	conf := adminConf{Address: address, Key: key}
	var me vaultgen.Me
	if err := adminClient(conf).Do(context.Background(), "GET", "/api/v1/me", nil, &me); err != nil {
		return err
	}
	if me.Role != vaultgen.RoleCoadmin {
		return errors.New("this is not the key of a co-admin: the human lets one in on the vault's page, under Keys")
	}
	if err := a.keepAdmin(conf); err != nil {
		return err
	}
	st := a.look()
	a.done("You are the co-admin %s of the vault at %s.\n", st.bold(deref(me.Name)), st.bold(address))
	for _, line := range deref(me.May) {
		fmt.Fprintf(a.Stdout, "  %s\n", line)
	}
	fmt.Fprintf(a.Stdout, "What the job is, and how to do it: %s\n", st.command("aipm vault admin guide"))
	return nil
}

func (m *coadmin) disconnect(_ context.Context, args []string) error {
	if len(args) > 0 {
		return usageError(vaultAdminUsage)
	}
	if err := os.Remove(m.adminPath()); err != nil {
		return err
	}
	m.done("The key is gone from this machine. The human takes it away for good on the vault's page.\n")
	return nil
}

func (m *coadmin) waiting(ctx context.Context) ([]vaultgen.Request, error) {
	out := []vaultgen.Request{}
	err := m.c.Do(ctx, "GET", "/api/v1/requests?status=waiting", nil, &out)
	slices.Reverse(out) // who asked first comes first
	return out, err
}

func (m *coadmin) show(ctx context.Context, args []string) error {
	flags, pos := parse(args)
	if len(pos) > 0 {
		return usageError(vaultAdminUsage)
	}
	all := struct {
		Me      vaultgen.Me        `json:"me"`
		State   vaultgen.State     `json:"state"`
		Waiting []vaultgen.Request `json:"waiting"`
		Open    []vaultgen.Access  `json:"open"`
	}{Open: []vaultgen.Access{}}
	err := m.c.Do(ctx, "GET", "/api/v1/me", nil, &all.Me)
	if err == nil {
		err = m.c.Do(ctx, "GET", "/api/v1/state", nil, &all.State)
	}
	if err == nil {
		all.Waiting, err = m.waiting(ctx)
	}
	if err == nil {
		err = m.c.Do(ctx, "GET", "/api/v1/accesses?open=true", nil, &all.Open)
	}
	if err != nil {
		return err
	}
	if first(flags, "json") != "" {
		return printJSON(m.app, all)
	}
	st, out, begun := m.look(), m.Stdout, false
	st.section(out, "VAULT", &begun)
	state := st.ok("open")
	if all.State.State != vaultgen.StateOpen {
		state = st.warn("locked: nothing can be granted until the human opens it")
	}
	fmt.Fprintf(out, "  %s  %s\n  You are the co-admin %s.\n", m.conf.Address, state, st.bold(deref(all.Me.Name)))
	for _, line := range deref(all.Me.May) {
		fmt.Fprintf(out, "  %s\n", line)
	}
	fmt.Fprintf(out, "  %s\n", st.dim(fmt.Sprintf("Granted in the last 24 hours: %d", deref(all.Me.GrantedToday))))
	st.section(out, "WAITING", &begun)
	if len(all.Waiting) == 0 {
		fmt.Fprintln(out, st.dim("  nothing"))
	}
	for _, r := range all.Waiting {
		m.printRequest(st, r)
	}
	st.section(out, "OPEN", &begun)
	if len(all.Open) == 0 {
		fmt.Fprintln(out, st.dim("  nothing"))
	}
	for _, o := range all.Open {
		how := "ends " + leftText(o.EndsAt)
		if o.State != vaultgen.AccessActive {
			how = string(o.State)
		}
		fmt.Fprintf(out, "  %s  %s (%s): “%s” on %s, %s\n", st.ref(o.Id), st.bold(o.Project.Name), o.Project.Handle, o.PackageTitle, o.ServiceName, how)
	}
	return nil
}

// printRequest shows what a project asks for. The words of its agent are quoted, so that nothing in
// them does something to the terminal or passes for words of the vault.
func (m *coadmin) printRequest(st style, r vaultgen.Request) {
	out := m.Stdout
	fmt.Fprintf(out, "  %s  %s (%s) wants “%s” on %s for %s\n", st.ref(r.Id), st.bold(r.Project.Name), r.Project.Handle, r.PackageTitle, r.ServiceName, hoursText(r.Hours))
	for _, line := range r.Gives {
		if r.GivesSaidBy != nil { // the vault only repeats it
			line = fmt.Sprintf("in the words of %s: %s", *r.GivesSaidBy, strconv.Quote(line))
		}
		fmt.Fprintf(out, "      %s\n", line)
	}
	if r.AskedFrom != nil {
		fmt.Fprintf(out, "      asked from: %s, says %s\n", *r.AskedFrom, r.ClientName)
	}
	fmt.Fprintf(out, "      its agent says: %s\n", strconv.Quote(r.Reason))
	if r.Barred != nil {
		fmt.Fprintf(out, "      %s\n", st.warn("you may not grant it: "+*r.Barred))
		return
	}
	fmt.Fprintf(out, "      %s\n", st.command("aipm vault admin approve "+r.Id+" --hours "+strconv.Itoa(r.Hours)))
}

// wait comes back when something waits that it has not shown yet. A request that the agent leaves to
// the human would end every wait otherwise.
func (m *coadmin) wait(ctx context.Context, args []string) error {
	flags, pos := parse(args, "timeout")
	seconds, err := 0, error(nil)
	if v := first(flags, "timeout"); v != "" {
		seconds, err = strconv.Atoi(v)
	}
	if len(pos) > 0 || err != nil || seconds < 0 {
		return usageError(vaultAdminUsage)
	}
	every, giveUp := m.WaitRetry, m.WaitGiveUp
	if every == 0 {
		every = 3 * time.Second
	}
	if giveUp == 0 {
		giveUp = 10 * time.Minute
	}
	began := time.Now()
	heard, locked := began, false
	for {
		list, err := m.waiting(ctx)
		var refusal *client.APIError
		switch {
		case errors.As(err, &refusal) && refusal.Status == http.StatusLocked:
			heard, locked = time.Now(), true // it was started: its human has to open it before anything can wait there
		case errors.As(err, &refusal) && refusal.Status < 500, err != nil && time.Since(heard) > giveUp:
			return err
		case err == nil:
			heard, locked = time.Now(), false
			if fresh, err := m.unseen(list); err != nil || len(fresh) > 0 {
				if err == nil && first(flags, "json") != "" {
					return printJSON(m.app, fresh)
				}
				for _, r := range fresh {
					m.printRequest(m.look(), r)
				}
				return err
			}
		}
		pause := every
		if seconds > 0 {
			left := time.Duration(seconds)*time.Second - time.Since(began)
			if left <= 0 {
				if locked {
					fmt.Fprintln(m.Stdout, m.look().warn("The vault is locked: the human has to open it first."))
				}
				fmt.Fprintln(m.Stdout, m.look().dim("Nothing new waits."))
				return exitError(3)
			}
			pause = min(every, left)
		}
		time.Sleep(pause)
	}
}

// unseen gives the requests that were not shown before, and remembers those that wait now.
func (m *coadmin) unseen(list []vaultgen.Request) ([]vaultgen.Request, error) {
	var fresh []vaultgen.Request
	seen := []string{}
	for _, r := range list {
		seen = append(seen, r.Id)
		if !slices.Contains(m.conf.Seen, r.Id) {
			fresh = append(fresh, r)
		}
	}
	if len(fresh) == 0 {
		return nil, nil
	}
	m.conf.Seen = seen
	return fresh, m.keepAdmin(m.conf)
}

func (m *coadmin) approve(ctx context.Context, args []string) error {
	flags, pos := parse(args, "hours")
	var in vaultgen.Approve
	if v := first(flags, "hours"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return usageError(vaultAdminUsage)
		}
		in.Hours = &n
	}
	if len(pos) != 1 {
		return usageError(vaultAdminUsage)
	}
	path := "/api/v1/requests/" + url.PathEscape(pos[0])
	var r vaultgen.Request
	if err := m.c.Do(ctx, "GET", path, nil, &r); err != nil {
		return err
	}
	var done vaultgen.Done
	if err := m.c.Do(ctx, "POST", path+"/approve", in, &done); err != nil {
		return err
	}
	hours := r.Hours
	if in.Hours != nil {
		hours = *in.Hours
	}
	st := m.look()
	m.done("Granted: %s (%s) gets “%s” on %s for %s (%s).\n", st.bold(r.Project.Name), r.Project.Handle, r.PackageTitle, r.ServiceName, hoursText(hours), st.ref(done.Id))
	return nil
}

func (m *coadmin) decline(ctx context.Context, args []string) error {
	flags, pos := parse(args, "note")
	if len(pos) != 1 {
		return usageError(vaultAdminUsage)
	}
	var in vaultgen.Decline
	if note := strings.TrimSpace(first(flags, "note")); note != "" {
		in.Note = &note
	}
	if err := m.c.Do(ctx, "POST", "/api/v1/requests/"+url.PathEscape(pos[0])+"/decline", in, nil); err != nil {
		return err
	}
	m.done("Declined (%s).\n", m.look().ref(pos[0]))
	return nil
}

func (m *coadmin) end(ctx context.Context, args []string) error {
	_, pos := parse(args)
	if len(pos) != 1 {
		return usageError(vaultAdminUsage)
	}
	if err := m.c.Do(ctx, "POST", "/api/v1/accesses/"+url.PathEscape(pos[0])+"/end", nil, nil); err != nil {
		return err
	}
	m.done("The access has ended, and its account is being removed (%s).\n", m.look().ref(pos[0]))
	return nil
}

// standing shows what is granted without anybody being asked. Only the human changes it.
func (m *coadmin) standing(ctx context.Context, args []string) error {
	flags, pos := parse(args)
	if len(pos) > 0 {
		return usageError(vaultAdminUsage)
	}
	all := []vaultgen.Standing{}
	if err := m.c.Do(ctx, "GET", "/api/v1/standing", nil, &all); err != nil {
		return err
	}
	if first(flags, "json") != "" {
		return printJSON(m.app, all)
	}
	st, out, begun := m.look(), m.Stdout, false
	st.section(out, "GRANTED WITHOUT ASKING", &begun)
	if len(all) == 0 {
		fmt.Fprintln(out, st.dim("  nothing"))
	}
	for _, s := range all {
		from, often := "", "once a day"
		if s.AskedFrom != nil {
			from = ", only from " + *s.AskedFrom
		}
		if s.PerDay > 1 {
			often = fmt.Sprintf("%d times a day", s.PerDay)
		}
		fmt.Fprintf(out, "  %s (%s) of %s gets “%s” on %s, for %s at most, %s%s\n", st.bold(s.Project.Name), s.Project.Handle, s.ClientName, s.PackageTitle, s.ServiceName, hoursText(s.MaxHours), often, from)
		fmt.Fprintf(out, "      %s\n", st.dim(fmt.Sprintf("granted %d in the last 24 hours, holds until %s", s.GrantedToday, s.EndsAt.Local().Format("2006-01-02"))))
		if s.Problem != nil {
			fmt.Fprintf(out, "      %s\n", st.warn("grants nothing now: "+*s.Problem))
		}
	}
	return nil
}

/* ---- offering ---- */

func (m *coadmin) catalogue(ctx context.Context) (services []vaultgen.Service, packs []vaultgen.Package, err error) {
	if err = m.c.Do(ctx, "GET", "/api/v1/services", nil, &services); err == nil {
		err = m.c.Do(ctx, "GET", "/api/v1/packages", nil, &packs)
	}
	return services, packs, err
}

func (m *coadmin) services(ctx context.Context, args []string) error {
	flags, pos := parse(args)
	if len(pos) > 0 {
		return usageError(vaultAdminUsage)
	}
	services, packs, err := m.catalogue(ctx)
	var drivers []vaultgen.Driver
	if err == nil {
		err = m.c.Do(ctx, "GET", "/api/v1/drivers", nil, &drivers)
	}
	if err != nil {
		return err
	}
	if first(flags, "json") != "" {
		return printJSON(m.app, map[string]any{"services": services, "packages": packs, "drivers": drivers})
	}
	st, out, begun := m.look(), m.Stdout, false
	st.section(out, "SERVICES", &begun)
	if len(services) == 0 {
		fmt.Fprintln(out, st.dim("  none"))
	}
	for _, s := range services {
		fmt.Fprintf(out, "  %s  %s  %s at %s\n", st.ref(s.Id), st.bold(s.Name), s.Driver, s.Address)
		if len(s.Allows) == 0 {
			fmt.Fprintf(out, "      %s\n", st.warn("no ceiling yet: the human has to set one before anything can be offered here"))
		}
		for _, line := range s.Allows {
			fmt.Fprintf(out, "      at most: %s\n", line)
		}
		for _, p := range packs {
			if p.ServiceId == s.Id {
				fmt.Fprintf(out, "      offered: %s, for %s at most: %s (%s)\n", st.bold(p.Title), hoursText(p.MaxHours), strings.Join(p.Gives, "; "), st.ref(core.Slug(p.Title)))
			}
		}
	}
	st.section(out, "WHAT A PACKAGE CAN SAY", &begun)
	for _, d := range drivers {
		fmt.Fprintf(out, "  %s  %s\n", st.ref(d.Kind), d.Title)
		for _, f := range d.Rights {
			fmt.Fprintf(out, "      %s\n", fieldText(f))
		}
		if d.OwnKey {
			fmt.Fprintf(out, "      The vault signs in there with a key of its own: %s\n", st.command("aipm vault admin key "+d.Kind+" <address>"))
		}
	}
	return nil
}

// fieldText says how a part of a package is written: --right level=read|write.
func fieldText(f vaultgen.Field) string {
	values := "…"
	if choices := deref(f.Choices); len(choices) > 0 {
		var names []string
		for _, c := range choices {
			names = append(names, c.Value)
		}
		values = strings.Join(names, "|")
	}
	text := "--right " + f.Name + "=" + values + "   " + f.Title
	if f.Help != nil {
		text += ". " + *f.Help
	}
	return text
}

func (m *coadmin) offer(ctx context.Context, args []string) error {
	flags, pos := parse(args, "title", "hours", "right")
	hours, err := strconv.Atoi(first(flags, "hours"))
	title := strings.TrimSpace(first(flags, "title"))
	if len(pos) == 0 || err != nil || title == "" {
		return usageError(vaultAdminUsage)
	}
	rights := vaultgen.Values{}
	for _, one := range flags["right"] {
		name, value, ok := strings.Cut(one, "=")
		if !ok || name == "" {
			return fmt.Errorf("--right %s: write it as name=value, such as what=… or level=read (aipm vault admin services lists the names)", one)
		}
		rights[name] = value
	}
	service, err := m.service(ctx, strings.Join(pos, " "))
	if err != nil {
		return err
	}
	if err := m.c.Do(ctx, "POST", "/api/v1/packages", vaultgen.PackageWrite{ServiceId: service.Id, Title: title, Rights: rights, MaxHours: hours}, nil); err != nil {
		return err
	}
	st := m.look()
	m.done("Offered: %s on %s, for %s at most.\n", st.bold(title), service.Name, hoursText(hours))
	return nil
}

func (m *coadmin) service(ctx context.Context, name string) (vaultgen.Service, error) {
	services, _, err := m.catalogue(ctx)
	if err != nil {
		return vaultgen.Service{}, err
	}
	var found []vaultgen.Service
	for _, s := range services {
		if s.Id == name || strings.EqualFold(s.Name, name) {
			found = append(found, s)
		}
	}
	switch len(found) {
	case 0:
		return vaultgen.Service{}, fmt.Errorf("no service is called %q: `aipm vault admin services` lists them", name)
	case 1:
		return found[0], nil
	}
	return vaultgen.Service{}, fmt.Errorf("%d services are called %q: `aipm vault admin services` lists them with their ids", len(found), name)
}

func (m *coadmin) withdraw(ctx context.Context, args []string) error {
	_, pos := parse(args)
	if len(pos) == 0 {
		return usageError(vaultAdminUsage)
	}
	_, packs, err := m.catalogue(ctx)
	if err != nil {
		return err
	}
	name := strings.Join(pos, " ")
	var found []vaultgen.Package
	for _, p := range packs {
		if p.Id == name || strings.EqualFold(p.Title, name) || core.Slug(p.Title) == name {
			found = append(found, p)
		}
	}
	switch len(found) {
	case 0:
		return fmt.Errorf("no package is called %q: `aipm vault admin services` lists them", name)
	case 1:
	default:
		return fmt.Errorf("more than one package is called %q: give its id (aipm vault admin services --json)", name)
	}
	if err := m.c.Do(ctx, "DELETE", "/api/v1/packages/"+found[0].Id, nil, nil); err != nil {
		return err
	}
	m.done("%s is no longer offered. What is open stays open until its end.\n", m.look().bold(found[0].Title))
	return nil
}

// key shows what lets the vault in at a service where it signs in with a key of its own.
func (m *coadmin) key(ctx context.Context, args []string) error {
	flags, pos := parse(args)
	if len(pos) != 2 {
		return usageError(vaultAdminUsage)
	}
	var key vaultgen.ServiceKey
	if err := m.c.Do(ctx, "GET", "/api/v1/drivers/"+url.PathEscape(pos[0])+"/key?address="+url.QueryEscape(pos[1]), nil, &key); err != nil {
		return err
	}
	if first(flags, "json") != "" {
		return printJSON(m.app, key)
	}
	st := m.look()
	fmt.Fprintf(m.Stdout, "The vault signs in at %s with a key of its own. Put this line into the file ~/.ssh/authorized_keys of the admin user there:\n\n%s\n\n", st.bold(key.Address), key.LetIn)
	fmt.Fprintf(m.Stdout, "Then add the server: %s\n", st.command(fmt.Sprintf("echo '{}' | aipm vault admin add \"Name of the server\" --driver %s --address %s", pos[0], key.Address)))
	return nil
}

// check has the vault try whether it still gets in at a service.
func (m *coadmin) check(ctx context.Context, args []string) error {
	flags, pos := parse(args)
	if len(pos) == 0 {
		return usageError(vaultAdminUsage)
	}
	service, err := m.service(ctx, strings.Join(pos, " "))
	if err != nil {
		return err
	}
	var got vaultgen.ServiceCheck
	if err := m.c.Do(ctx, "POST", "/api/v1/services/"+service.Id+"/check", nil, &got); err != nil {
		return err
	}
	if first(flags, "json") != "" {
		return printJSON(m.app, got)
	}
	sayCheck(m.Stdout, m.look(), service.Name, got)
	return nil
}

func sayCheck(out io.Writer, st style, service string, got vaultgen.ServiceCheck) {
	message := st.ok(got.Message)
	if !got.Ok {
		message = st.bad(got.Message)
	}
	fmt.Fprintf(out, "%s: %s\n", st.bold(service), message)
	for _, c := range got.Connected {
		who, times := "nobody that the vault knows", "connections"
		if c.Project != nil {
			who = *c.Project
		}
		if c.Connections == 1 {
			times = "connection"
		}
		fmt.Fprintf(out, "  connected now: %s (%s), %d %s\n", who, c.Account, c.Connections, times)
	}
	if len(got.Leftovers) > 0 {
		fmt.Fprintf(out, "  %s\n", st.warn("These accounts look like the vault's, but it does not know them: "+strings.Join(got.Leftovers, ", ")+". Tell the human."))
	}
}

func (m *coadmin) add(ctx context.Context, args []string) error {
	flags, pos := parse(args, "driver", "address")
	kind, address := first(flags, "driver"), first(flags, "address")
	if len(pos) == 0 || kind == "" || address == "" {
		return usageError(vaultAdminUsage)
	}
	if m.Stdin == nil {
		return errors.New("the login is missing: give it as JSON on the input")
	}
	if m.isTerminal(m.Stdin) {
		fmt.Fprintln(m.Stdout, `The admin login as JSON, such as {"user": "...", "password": "..."}, then Ctrl-D:`)
	}
	raw, err := io.ReadAll(io.LimitReader(m.Stdin, 64<<10))
	if err != nil {
		return err
	}
	login := vaultgen.Values{}
	if json.Unmarshal(raw, &login) != nil { // its message would show a part of the login
		return errors.New(`the input is no login: it has to be JSON, such as {"user": "...", "password": "..."}`)
	}
	name := strings.Join(pos, " ")
	if err := m.c.Do(ctx, "POST", "/api/v1/services", vaultgen.ServiceAdd{Name: name, Driver: kind, Address: address, Login: login}, nil); err != nil {
		return err
	}
	m.done("%s is in the vault. The human sets its ceiling on the vault's page; before that nothing can be offered there.\n", m.look().bold(name))
	return nil
}
