package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/client"
	"github.com/7c/aipm/internal/core"
	"golang.org/x/crypto/nacl/box"
)

// What a project does with the vault: ask for access, run a command with it, end it. The login comes
// sealed for a key that is made here for each ask and never leaves this machine. It goes into the
// environment of one command and nowhere else: not into a file, and not into what the agent reads.
// Only for ssh there are files, for as long as that command runs, see vaultssh.go.

const (
	vaultAskUsage     = `aipm vault ask <what> --hours N --reason "what it is for"   (aipm vault lists what can be had)`
	vaultRunUsage     = `aipm vault run V3 [--env DB_PASSWORD=password]... -- <command>   (the login is in its environment: ACCESS_USER, ACCESS_PASSWORD, ...)`
	vaultEndUsage     = `aipm vault end V3   (ends an access, or takes a request back)`
	vaultConnectUsage = `aipm vault connect https://vault.example.com   (it asks for the key, or reads it from its input; never give the key as an argument)`
)

// askKey is what this machine keeps of an ask until it is over.
type askKey struct {
	Ask     string `json:"ask"`
	Project string `json:"project"`
	Code    string `json:"code"`
	Public  string `json:"public"`
	Private string `json:"private"`
}

func (a *app) askKeyPath(id string) string {
	return filepath.Join(a.home(nil), "vault", regexp.MustCompile(`[^A-Za-z0-9_-]`).ReplaceAllString(id, "")+".json")
}

func (a *app) keepAskKey(k askKey) error {
	path := a.askKeyPath(k.Ask)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	raw, _ := json.Marshal(k)
	return os.WriteFile(path, raw, 0o600)
}

func (a *app) projectVault(ctx context.Context, flags map[string][]string) (*gen.Project, gen.ProjectVault, error) {
	var pv gen.ProjectVault
	p, err := a.lookup(ctx, flags)
	if err != nil {
		return nil, pv, err
	}
	if err := a.c.Do(ctx, "GET", "/api/v1/projects/"+p.Handle+"/vault", nil, &pv); err != nil {
		return nil, pv, err
	}
	for _, ask := range pv.Asks {
		switch ask.Status {
		case gen.AskEnded, gen.AskEnding, gen.AskDeclined, gen.AskTakenBack, gen.AskFailed:
			a.forgetAsk(ask.Id)
		}
	}
	return p, pv, nil
}

func hoursText(n int) string {
	switch {
	case n == 1:
		return "1 hour"
	case n >= 48 && n%24 == 0:
		return fmt.Sprintf("%d days", n/24)
	}
	return fmt.Sprintf("%d hours", n)
}

func leftText(t time.Time) string {
	d := time.Until(t).Truncate(time.Minute)
	switch {
	case d <= 0:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("in %dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("in %dh %dm", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("in %dd %dh", int(d.Hours())/24, int(d.Hours())%24)
}

// vaultList shows what can be asked for and what the project has.
func (a *app) vaultList(args []string) error {
	flags, pos := parse(args, "project")
	if len(pos) > 0 {
		return usageError(vaultUsage)
	}
	ctx := context.Background()
	p, pv, err := a.projectVault(ctx, flags)
	if err != nil {
		return err
	}
	if first(flags, "json") != "" {
		return printJSON(a, pv)
	}
	st, out, begun := a.look(), a.Stdout, false
	st.section(out, "VAULT", &begun)
	if !pv.Link.Connected {
		fmt.Fprintf(out, "  This AIPM server is not connected to a vault. The human can do that on its machine: %s\n", st.command("aipm vault connect https://vault.example.com"))
		if pv.Link.Problem != nil {
			fmt.Fprintf(out, "  %s\n", st.warn(*pv.Link.Problem))
		}
		return nil
	}
	state := deref(pv.Link.State)
	switch state {
	case gen.VaultOpen:
		fmt.Fprintf(out, "  %s  %s\n", deref(pv.Link.Address), st.ok("open"))
	case gen.VaultLocked:
		fmt.Fprintf(out, "  %s  %s\n", deref(pv.Link.Address), st.warn("locked: nothing is granted until the human opens it"))
	default:
		fmt.Fprintf(out, "  %s  %s\n", deref(pv.Link.Address), st.bad(deref(pv.Link.Problem)))
	}
	if len(pv.Asks) > 0 {
		st.section(out, "ACCESS OF "+p.Name+" ("+p.Handle+")", &begun)
		over := 0
		for _, ask := range pv.Asks {
			if done := ask.EndedAt != nil || ask.Status == gen.AskDeclined || ask.Status == gen.AskTakenBack; done {
				if over++; over > 5 {
					continue // --json has them all
				}
			}
			a.printAsk(st, ask)
		}
	}
	st.section(out, "CAN BE ASKED FOR", &begun)
	switch {
	case len(pv.Packages) > 0:
	case state == gen.VaultLocked:
		fmt.Fprintln(out, st.dim("  not known until the human opens the vault. Ask all the same if you need something: they see then that you wait for it"))
		fmt.Fprintln(out, "  "+st.command(`aipm vault ask "what you need" --hours 2 --reason "what it is for"`))
	default:
		fmt.Fprintln(out, st.dim("  nothing"))
	}
	for _, pack := range pv.Packages {
		fmt.Fprintf(out, "  %s  “%s” on %s, for %s at most\n", st.ref(pack.Slug), st.bold(pack.Title), pack.ServiceName, hoursText(pack.MaxHours))
		for _, line := range pack.Gives {
			fmt.Fprintf(out, "      %s\n", st.dim(line))
		}
		if pack.OfferedBy != nil {
			fmt.Fprintf(out, "      %s\n", st.dim("offered by the co-admin “"+*pack.OfferedBy+"”, an agent"))
		}
	}
	if len(pv.Packages) > 0 {
		fmt.Fprintf(out, "  %s %s\n", st.dim("ask:"), st.command(`aipm vault ask `+pv.Packages[0].Slug+` --hours 2 --reason "what it is for"`))
	}
	return nil
}

func (a *app) printAsk(st style, ask gen.VaultAsk) {
	by := deref(ask.AnsweredBy)
	coadmin := by != "" && by != "human" && by != core.Beforehand
	who := "the human"
	if coadmin {
		who = "the co-admin “" + by + "”, an agent"
	}
	var how string
	switch ask.Status {
	case gen.AskWaiting:
		how = st.warn("waits for the human") + st.dim(", asked "+ago(ask.AskedAt))
	case gen.AskPreparing:
		how = "granted by " + who + ", its account is being made"
		if ask.NeedsHuman {
			how = "granted by " + who + ", and the human makes its account by hand"
		}
	case gen.AskActive:
		how = st.ok("open") + ", ends " + leftText(*ask.EndsAt)
	case gen.AskEnding:
		how = "has ended, its account is being removed"
		if ask.NeedsHuman {
			how = "has ended, and the human removes its account by hand"
		}
	case gen.AskEnded:
		how = st.dim("has ended")
	case gen.AskDeclined:
		how = "declined by " + who
		if ask.Note != nil && coadmin {
			how += ", which says: " + strconv.Quote(*ask.Note)
		} else if ask.Note != nil {
			how += ": " + *ask.Note
		}
	case gen.AskTakenBack:
		how = st.dim("taken back")
	case gen.AskFailed:
		how = st.bad("its account could not be made")
	}
	fmt.Fprintf(a.Stdout, "  %s  “%s” on %s: %s\n", st.ref(ask.Code), st.bold(ask.PackageTitle), ask.ServiceName, how)
	if by == core.Beforehand && ask.EndedAt == nil {
		fmt.Fprintf(a.Stdout, "      %s\n", st.dim("allowed beforehand by the human"))
	}
	if ask.Problem != nil {
		fmt.Fprintf(a.Stdout, "      %s\n", st.warn(*ask.Problem))
	}
	if ask.Status == gen.AskActive {
		fmt.Fprintf(a.Stdout, "      %s\n", st.command("aipm vault run "+ask.Code+" -- <command>"))
	}
}

// vaultAsk asks for access and keeps the key that opens the login.
func (a *app) vaultAsk(args []string) error {
	flags, pos := parse(args, "project", "hours", "reason")
	hours, err := strconv.Atoi(first(flags, "hours"))
	reason := strings.TrimSpace(first(flags, "reason"))
	if len(pos) == 0 || err != nil || reason == "" {
		return usageError(vaultAskUsage)
	}
	if a.Via == "mcp-http" {
		return errors.New("the login is made for the machine that asks, and these tools run on the server's. Ask in a shell of yours: aipm vault ask")
	}
	ctx := context.Background()
	p, err := a.lookup(ctx, flags)
	if err != nil {
		return err
	}
	public, private, err := box.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	k := askKey{Public: base64.RawURLEncoding.EncodeToString(public[:]), Private: base64.RawURLEncoding.EncodeToString(private[:])}
	var ask gen.VaultAsk
	asks := "/api/v1/projects/" + p.Handle + "/vault/asks"
	if err := a.c.Do(ctx, "POST", asks, gen.VaultAskCreate{Package: strings.Join(pos, " "), Hours: hours, Reason: reason, Recipient: k.Public}, &ask); err != nil {
		return err
	}
	k.Ask, k.Project, k.Code = ask.Id, p.Handle, ask.Code
	if err := a.keepAskKey(k); err != nil {
		_ = a.c.Do(ctx, "POST", asks+"/"+ask.Id+"/end", nil, nil) // nobody could open the login
		return fmt.Errorf("the key for the login cannot be kept: %w", err)
	}
	st := a.look()
	a.done("Asked for %s on %s for %s (%s).\n", st.bold(ask.PackageTitle), ask.ServiceName, hoursText(ask.Hours), st.ref(ask.Code))
	if ask.Status != gen.AskWaiting {
		fmt.Fprintf(a.Stdout, "The human allowed this beforehand, so nobody has to answer. Its account is being made, and you are told here when it is open. If you cannot go on without it: %s\n", st.command("aipm wait"))
		return nil
	}
	fmt.Fprintf(a.Stdout, "The human answers at the vault, and you are told here. If you cannot go on without it: %s\n", st.command("aipm wait"))
	var link gen.VaultLink
	if a.c.Do(ctx, "GET", "/api/v1/vault", nil, &link) == nil && deref(link.State) == gen.VaultLocked {
		fmt.Fprintln(a.Stdout, st.warn("The vault is locked: the human has to open it first."))
	}
	return nil
}

// vaultEnd ends an access or takes a request back.
func (a *app) vaultEnd(args []string) error {
	flags, pos := parse(args, "project")
	if len(pos) != 1 {
		return usageError(vaultEndUsage)
	}
	ctx := context.Background()
	p, err := a.lookup(ctx, flags)
	if err != nil {
		return err
	}
	var ask gen.VaultAsk
	if err := a.c.Do(ctx, "POST", "/api/v1/projects/"+p.Handle+"/vault/asks/"+url.PathEscape(pos[0])+"/end", nil, &ask); err != nil {
		return err
	}
	a.forgetAsk(ask.Id)
	st, how := a.look(), "has ended"
	switch ask.Status {
	case gen.AskTakenBack:
		how = "is taken back"
	case gen.AskEnding:
		how = "has ended, and its account is being removed"
	}
	a.done("%s on %s (%s) %s.\n", st.bold(ask.PackageTitle), ask.ServiceName, st.ref(ask.Code), how)
	return nil
}

// vaultRun runs a command with the login in its environment.
func (a *app) vaultRun(args []string) error {
	pos, flags, command, _ := cutCommand(args, "project", "env")
	if len(pos) > 1 || len(command) == 0 {
		return usageError(vaultRunUsage)
	}
	ask, login, err := a.login(flags, pos)
	if err != nil {
		return err
	}
	return a.runFor(ask, login, flags["env"], func(string) []string { return command })
}

// cutCommand separates what is for aipm from the command behind the two dashes.
func cutCommand(args []string, known ...string) (pos []string, flags map[string][]string, command []string, dashes bool) {
	if i := slices.Index(args, "--"); i >= 0 {
		args, command, dashes = args[:i], args[i+1:], true
	}
	flags, pos = parse(args, known...)
	return pos, flags, command, dashes
}

// login fetches and opens the login of an access of the project.
func (a *app) login(flags map[string][]string, name []string) (gen.VaultAsk, map[string]string, error) {
	ctx := context.Background()
	p, pv, err := a.projectVault(ctx, flags)
	if err != nil {
		return gen.VaultAsk{}, nil, err
	}
	ask, err := chooseAsk(pv.Asks, name)
	if err != nil {
		return ask, nil, err
	}
	var sealed gen.VaultSealedLogin
	if err := a.c.Do(ctx, "GET", "/api/v1/projects/"+p.Handle+"/vault/asks/"+ask.Id+"/login", nil, &sealed); err != nil {
		return ask, nil, err
	}
	login, err := a.openLogin(ask, sealed.Sealed)
	return ask, login, err
}

// runFor runs a command with a login, and with its files in a folder where it needs some.
func (a *app) runFor(ask gen.VaultAsk, login map[string]string, wanted []string, command func(folder string) []string) error {
	env, secrets, err := loginEnv(login, wanted)
	if err != nil {
		return err
	}
	folder := ""
	if isForServer(login) {
		var files []string
		if folder, files, err = a.sshFiles(ask.Id, login); err != nil {
			return err
		}
		defer os.RemoveAll(folder)
		env = append(slices.DeleteFunc(env, func(v string) bool { return strings.HasPrefix(v, "ACCESS_KEY=") }), files...)
	}
	return a.runWith(command(folder), env, secrets)
}

// chooseAsk finds the access that is meant: the named one, or the only one that is open.
func chooseAsk(asks []gen.VaultAsk, name []string) (gen.VaultAsk, error) {
	var open []gen.VaultAsk
	for _, ask := range asks {
		if len(name) == 1 && (strings.EqualFold(ask.Code, name[0]) || ask.Id == name[0]) {
			return ask, nil
		}
		if ask.Status == gen.AskActive {
			open = append(open, ask)
		}
	}
	switch {
	case len(name) == 1:
		return gen.VaultAsk{}, fmt.Errorf("this project asked for nothing that is called %s: `aipm vault` lists what there is", name[0])
	case len(open) == 1:
		return open[0], nil
	case len(open) == 0:
		return gen.VaultAsk{}, errors.New("no access is open: `aipm vault` lists what can be asked for")
	}
	return gen.VaultAsk{}, errors.New("more than one access is open: say which one, such as `aipm vault run " + open[0].Code + " -- <command>`")
}

func (a *app) openLogin(ask gen.VaultAsk, sealed string) (map[string]string, error) {
	raw, err := os.ReadFile(a.askKeyPath(ask.Id))
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("access %s was asked for on another machine or by another user, and only there its login can be opened. Ask from here for one of your own: aipm vault ask", ask.Code)
	}
	var k askKey
	if err == nil {
		err = json.Unmarshal(raw, &k)
	}
	if err != nil {
		return nil, fmt.Errorf("the key for access %s cannot be read: %w", ask.Code, err)
	}
	public, err1 := base64.RawURLEncoding.DecodeString(k.Public)
	private, err2 := base64.RawURLEncoding.DecodeString(k.Private)
	text, err3 := base64.RawURLEncoding.DecodeString(sealed)
	if errors.Join(err1, err2, err3) != nil || len(public) != 32 || len(private) != 32 {
		return nil, fmt.Errorf("the key for access %s is damaged: ask anew", ask.Code)
	}
	plain, ok := box.OpenAnonymous(nil, text, (*[32]byte)(public), (*[32]byte)(private))
	login := map[string]string{}
	if !ok || json.Unmarshal(plain, &login) != nil {
		return nil, fmt.Errorf("the login of access %s was not made for this machine: ask anew", ask.Code)
	}
	return login, nil
}

var (
	notInName = regexp.MustCompile(`[^A-Z0-9]+`)
	// openPart are the parts of a login that may be printed. Whatever else there is may be a secret.
	openPart = regexp.MustCompile(`(?i)^(user|username|host|hostname|address|port|databases?|schema|hostkey)$`)
)

// loginEnv is the login as variables of an environment, and which of their values are secret.
func loginEnv(login map[string]string, wanted []string) (env, secrets []string, err error) {
	names := make([]string, 0, len(login))
	for name, value := range login {
		names = append(names, name)
		env = append(env, "ACCESS_"+strings.Trim(notInName.ReplaceAllString(strings.ToUpper(name), "_"), "_")+"="+value)
		if !openPart.MatchString(notInName.ReplaceAllString(strings.ToUpper(name), "")) {
			// Also as programs write it on their way: in an address, and for signing in over HTTP.
			secrets = append(secrets, value, url.QueryEscape(value), url.PathEscape(value), base64.StdEncoding.EncodeToString([]byte(value)),
				base64.StdEncoding.EncodeToString([]byte(login["user"]+":"+value)))
			for _, line := range strings.Split(value, "\n") { // a key is seldom printed in one piece
				if line = strings.TrimSpace(line); len(line) >= 12 && !strings.HasPrefix(line, "-----") {
					secrets = append(secrets, line)
				}
			}
		}
	}
	sort.Strings(names)
	sort.Strings(env)
	for _, w := range wanted {
		name, part, _ := strings.Cut(w, "=")
		value, ok := login[part]
		if name == "" || !ok {
			return nil, nil, fmt.Errorf("--env %s: the login has no part %q. It has %s", w, part, strings.Join(names, ", "))
		}
		env = append(env, name+"="+value)
	}
	return env, secrets, nil
}

// runWith runs a command and passes on how it ended. What it prints is masked where it would show a
// secret, except to a person at a terminal. Agents make terminals of their own, so whoever has a
// session is no person.
func (a *app) runWith(command, env, secrets []string) error {
	cmd := exec.Command(command[0], command[1:]...)
	cmd.Env, cmd.Dir, cmd.Stdin = append(os.Environ(), env...), a.Cwd, a.Stdin
	var masks []*mask
	masked := func(w io.Writer) io.Writer {
		if w == nil || a.isTerminal(w) && SessionFromEnv(a.Getenv) == "" {
			return w
		}
		m := newMask(w, secrets)
		masks = append(masks, m)
		return m
	}
	cmd.Stdout, cmd.Stderr = masked(a.Stdout), masked(a.Stderr)
	// Ctrl-C reaches the command by itself. This one stays to pass on how it ended.
	signals := make(chan os.Signal, 4)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(signals)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("%s cannot be run: %w", command[0], err)
	}
	ended := make(chan struct{})
	go func() {
		for {
			select {
			case s := <-signals:
				if s != os.Interrupt {
					_ = cmd.Process.Signal(s)
				}
			case <-ended:
				return
			}
		}
	}()
	err := cmd.Wait()
	close(ended)
	for _, m := range masks {
		m.flush()
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return exitError(max(ee.ExitCode(), 1)) // -1: a signal ended it
	}
	return err
}

// mask is a writer that replaces secrets, also those that arrive in several pieces. It holds back
// only what may be the beginning of one.
type mask struct {
	mu      sync.Mutex
	to      io.Writer
	secrets [][]byte // the longest first
	held    []byte
}

const maskedAs = "••••••"

func newMask(to io.Writer, secrets []string) *mask {
	m := &mask{to: to}
	for _, s := range secrets {
		if len(s) >= 4 { // a shorter one would tear up ordinary words
			m.secrets = append(m.secrets, []byte(s))
		}
	}
	sort.Slice(m.secrets, func(i, j int) bool { return len(m.secrets[i]) > len(m.secrets[j]) })
	return m
}

func (m *mask) Write(p []byte) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(p), m.pass(append(m.held, p...), false)
}

func (m *mask) flush() {
	m.mu.Lock()
	defer m.mu.Unlock()
	_ = m.pass(m.held, true)
}

func (m *mask) pass(text []byte, last bool) error {
	var out bytes.Buffer
	i := 0
scan:
	for i < len(text) {
		for _, s := range m.secrets {
			if bytes.HasPrefix(text[i:], s) {
				out.WriteString(maskedAs)
				i += len(s)
				continue scan
			}
			if !last && bytes.HasPrefix(s, text[i:]) {
				break scan // the rest may still come
			}
		}
		out.WriteByte(text[i])
		i++
	}
	m.held = bytes.Clone(text[i:])
	_, err := m.to.Write(out.Bytes())
	return err
}

// vaultConnect connects the AIPM server on this machine to a vault. Only the human can do that.
func (a *app) vaultConnect(args []string) error {
	flags, pos := parse(args, "data")
	if len(pos) != 1 {
		return usageError(vaultConnectUsage)
	}
	key, err := a.lineFrom("The key that the vault showed for this AIPM server: ")
	if err != nil {
		return err
	}
	c, err := a.humanClient(flags)
	if err != nil {
		return err
	}
	var link gen.VaultLink
	if err := c.Do(context.Background(), "PUT", "/api/v1/vault", gen.VaultConnect{Address: pos[0], Key: key}, &link); err != nil {
		return a.onlyHere(err)
	}
	st := a.look()
	a.done("Connected to the vault at %s.\n", st.bold(deref(link.Address)))
	fmt.Fprintf(a.Stdout, "Projects see what they can ask for with %s\n", st.command("aipm vault"))
	return nil
}

func (a *app) vaultDisconnect(args []string) error {
	flags, pos := parse(args, "data")
	if len(pos) > 0 {
		return usageError(vaultUsage)
	}
	c, err := a.humanClient(flags)
	if err != nil {
		return err
	}
	if err := c.Do(context.Background(), "DELETE", "/api/v1/vault", nil, nil); err != nil {
		return a.onlyHere(err)
	}
	a.done("Disconnected from the vault. What is open there ends there: take the key of this server away on the vault's page too.\n")
	return nil
}

// onlyHere says where a command works that is for the human alone.
func (a *app) onlyHere(err error) error {
	var refusal *client.APIError
	if errors.As(err, &refusal) && (refusal.Status == http.StatusForbidden || refusal.Status == http.StatusUnauthorized) {
		return errors.New("only the human can do this: run it on the machine of the AIPM server, as the user it runs as")
	}
	return err
}
