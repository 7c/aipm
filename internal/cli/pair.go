package cli

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/mattn/go-isatty"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/client"
)

// Linking this machine to a server elsewhere: `aipm connect <address>`.
//
// With a token at hand the token is checked and saved. Without one this machine asks to be
// let in: the server answers with a short code to show and a long secret to keep, the human
// compares the code and approves in a browser that is signed in, and this machine collects a
// token of its own with the secret. The server's side is core/pairing.go.

const connectUsage = "aipm connect <address> [--name NAME] [--ca CERT.pem]   (shows a code; you approve it in AIPM)\n" +
	"       aipm connect <address> --token TOKEN                    (with a token made by hand; it can also be piped in)\n" +
	"       aipm connect <address> </dev/null                       (in a script that a shell reads from stdin, so that no line of it is lost)"

const (
	// defaultPairRetry is the time between tries when the server does not answer.
	defaultPairRetry = 2 * time.Second
	// defaultStdinWait is how long a pipe may take to deliver a token before this machine
	// asks to be let in. Agents often run commands with a pipe nobody ever writes to.
	defaultStdinWait = time.Second

	callTimeout    = 10 * time.Second
	collectWait    = 25 // seconds the server holds one call open
	collectTimeout = 60 * time.Second
	withdrawWait   = 3 * time.Second
	verifyTries    = 5
	maxMachineName = 60   // characters, as the server has it
	maxPipedLine   = 4096 // bytes that are kept
)

// ---- what a command needs to know about the person in front of it ----

// isTerminal reports whether there is a person at the other end of a stream. /dev/null has
// the file mode of a terminal, so the mode is not what is looked at.
func (a *app) isTerminal(stream any) bool {
	if a.IsTerminal != nil {
		return a.IsTerminal(stream)
	}
	f, ok := stream.(*os.File)
	return ok && f != nil && (isatty.IsTerminal(f.Fd()) || isatty.IsCygwinTerminal(f.Fd()))
}

// interrupted is the signal that ended a command before it was done.
type interrupted struct{ os.Signal }

func (i interrupted) Error() string { return "stopped: " + i.String() }

// exit is the code a shell expects from a command that a signal ended.
func (i interrupted) exit() error {
	if n, ok := i.Signal.(syscall.Signal); ok {
		return exitError(128 + int(n))
	}
	return exitError(1)
}

// untilSignal returns a context that ends, with the signal as its cause, when one of sigs
// arrives. After stop a signal does what it always does.
func (a *app) untilSignal(sigs ...os.Signal) (ctx context.Context, stop func()) {
	ctx, cancel := context.WithCancelCause(context.Background())
	arrived, release := a.Signals, func() {}
	if arrived == nil {
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, sigs...)
		arrived, release = ch, func() { signal.Stop(ch) }
	}
	go func() {
		select {
		case sig := <-arrived:
			cancel(interrupted{sig})
		case <-ctx.Done():
		}
	}()
	return ctx, func() { release(); cancel(nil) }
}

// heeded leaves out the signals this process was started to ignore, as nohup does with the
// one for a closed terminal.
func heeded(sigs ...os.Signal) []os.Signal {
	var out []os.Signal
	for _, sig := range sigs {
		if !signal.Ignored(sig) {
			out = append(out, sig)
		}
	}
	return out
}

// pause waits, unless the context ends first.
func pause(ctx context.Context, d time.Duration) {
	if d <= 0 {
		return
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
	}
}

// ---- the address, and what answers there ----

var schemeRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*://`)

// connectAddress makes a server address of what a person types, or copies from a browser:
// https unless http:// is written on purpose, and nothing after the host.
func connectAddress(raw string) (string, error) {
	text := strings.TrimSpace(raw)
	if strings.Contains(text, ":") && net.ParseIP(text) != nil {
		text = "[" + text + "]" // an IPv6 address on its own
	}
	if !schemeRe.MatchString(text) {
		text = "https://" + text
	}
	wrong := fmt.Errorf("%q is not a server address such as aipm.example.com or http://100.64.0.7:7717", raw)
	u, err := url.Parse(text)
	if err != nil || u.Hostname() == "" || strings.HasSuffix(u.Host, ":") {
		return "", wrong
	}
	base, err := cleanURL(u.Scheme + "://" + u.Host)
	if err != nil {
		return "", wrong
	}
	if strings.HasPrefix(base, "https:") {
		return strings.TrimSuffix(base, ":443"), nil
	}
	return strings.TrimSuffix(base, ":80"), nil
}

func hostOf(base string) string {
	if u, err := url.Parse(base); err == nil {
		return u.Hostname()
	}
	return ""
}

// askHealth looks whether an AIPM server answers at base, without sending it anything. It
// does not follow a redirect but returns where it leads.
func askHealth(hc *http.Client, base string) (redirect *url.URL, err error) {
	res, err := hc.Get(base + "/api/v1/health")
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if err != nil {
		return nil, &url.Error{Op: "Get", URL: base, Err: err}
	}
	if to, err := res.Location(); err == nil && res.StatusCode/100 == 3 {
		return to, nil
	}
	// Many servers have a health page that says "ok"; only AIPM's says all three.
	var health struct {
		Status  string
		Version *string
		Time    *time.Time
	}
	if res.StatusCode == 200 && json.Unmarshal(body, &health) == nil && health.Status == "ok" && health.Version != nil && health.Time != nil {
		return nil, nil
	}
	var refusal gen.Error
	switch {
	case res.StatusCode >= 500:
		return nil, fmt.Errorf("%s answers, but the AIPM server behind it does not (HTTP %d). Is it running?", base, res.StatusCode)
	case json.Unmarshal(body, &refusal) == nil && refusal.Error.Message != "":
		return nil, fmt.Errorf("%s answered with HTTP %d: %s", base, res.StatusCode, refusal.Error.Message)
	case res.StatusCode == 400 && strings.HasPrefix(base, "http:") && strings.Contains(strings.ToUpper(string(body)), "HTTPS"):
		return nil, fmt.Errorf("%s speaks HTTPS: aipm connect https%s", base, strings.TrimPrefix(base, "http"))
	}
	return nil, fmt.Errorf("%s answers, but it is not an AIPM server (HTTP %d)", base, res.StatusCode)
}

// noRedirects is for calls that carry a secret or may only go to the server that was named.
func noRedirects(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// unreachable says in words why no answer came from base. Other errors stay as they are.
func unreachable(base string, err error) error {
	var ue *url.Error
	if !errors.As(err, &ue) {
		return err
	}
	var cert *tls.CertificateVerificationError
	var name x509.HostnameError
	switch {
	case errors.Is(err, http.ErrSchemeMismatch):
		return fmt.Errorf("%s speaks plain HTTP, so what is sent there can be read on the way. If the network is private (a VPN), say so on purpose: "+
			"aipm connect http%s", base, strings.TrimPrefix(base, "https"))
	case errors.As(err, &name):
		return fmt.Errorf("the certificate of %s does not name this address, so it could be anybody's. If it is your own certificate, make one that has the address as subjectAltName (%v)",
			base, name)
	case errors.As(err, &cert):
		return fmt.Errorf("this machine does not trust the certificate of %s: %v. If it is your own certificate, copy it to this machine and add --ca CERT.pem",
			base, cert.Err)
	}
	return fmt.Errorf("Cannot reach %s from this machine. Is it on the same network or VPN? (%w)", base, ue.Err)
}

// ---- aipm connect <address> ----

// linking is one run of `aipm connect <address>`.
type linking struct {
	*app
	st    style // of what goes to stdout
	errSt style // of warnings, on stderr
	home  string
	name  string // given with --name
	ca    string // given with --ca or AIPM_CA
	// fromEnv says that the token comes from AIPM_TOKEN: nobody typed it, so it must be named.
	fromEnv bool

	// to is the connection being made; what is checked is exactly what is saved.
	to        remoteConfig
	transport http.RoundTripper
	// old is the connection saved before, if there is one.
	old    remoteConfig
	hasOld bool
}

// connectTo links this machine to the server at an address.
func (a *app) connectTo(address, home string, flags map[string][]string) error {
	token := first(flags, "token")
	// --token "$TOKEN" in a script where TOKEN is not set (without the quotes, parse makes it
	// "true"). Nobody is there to approve a code, so it is not taken for a wish to be asked.
	if _, given := flags["token"]; given && (strings.TrimSpace(token) == "" || token == "true") {
		return usageError(connectUsage + "\n       --token is empty; leave it out to be let in with a code")
	}
	base, err := connectAddress(address)
	if err != nil {
		return err
	}
	l := &linking{app: a, st: a.look(), errSt: a.errLook(), home: home, name: first(flags, "name"), ca: first(flags, "ca")}
	if l.ca == "" {
		l.ca = a.Getenv("AIPM_CA")
	}
	if l.ca != "" && !filepath.IsAbs(l.ca) {
		l.ca = filepath.Join(a.Cwd, l.ca)
	}
	l.old, l.hasOld = loadRemote(home)
	// The server is looked at before a token is sent anywhere.
	if err := l.find(base); err != nil {
		return err
	}
	if strings.HasPrefix(l.to.URL, "http://") && !isLoopbackHost(hostOf(l.to.URL)) {
		fmt.Fprintln(a.Stderr, l.errSt.warn("warning: this address is plain HTTP; the token travels in clear text unless the network is private"))
	}
	if env := a.Getenv("AIPM_TOKEN"); token == "" && env != "" {
		if l.envIsForThisServer() {
			token, l.fromEnv = env, true
		} else {
			fmt.Fprintln(a.Stderr, l.errSt.warn(fmt.Sprintf("AIPM_TOKEN is ignored: it belongs to the server in AIPM_URL, %s", a.Getenv("AIPM_URL"))))
		}
	}
	var late <-chan piped
	if token == "" {
		token, late = l.pipedToken()
	}
	if token != "" {
		return l.withToken(token)
	}
	return l.withoutToken(late)
}

// envIsForThisServer reports whether AIPM_TOKEN may go to the server being linked. It belongs
// to the server AIPM_URL names; without AIPM_URL it counts like --token.
func (l *linking) envIsForThisServer() bool {
	env := l.Getenv("AIPM_URL")
	if env == "" {
		return true
	}
	base, err := connectAddress(env) // as l.to.URL was made, so :443 and the like do not matter
	return err == nil && sameServer(base, l.to.URL)
}

// use makes base the server to link to. A certificate that was trusted for the same server
// before stays trusted, as long as its file is there.
func (l *linking) use(base string) error {
	l.to, l.transport = remoteConfig{URL: base, CA: l.ca}, l.Transport
	if l.to.CA == "" && l.hadLink() {
		l.to.CA = l.old.CA
	}
	if l.to.CA == "" {
		return nil
	}
	t, err := caTransport(l.to.CA)
	if err != nil && l.ca == "" {
		// Nobody named the file this time, and the server may not need it any more.
		fmt.Fprintln(l.Stderr, l.errSt.warn("the certificate file saved for this server cannot be used; going on without it"))
		l.to.CA = ""
		return nil
	}
	if err != nil {
		return fmt.Errorf("cannot use the certificate file %s: %w", l.to.CA, err)
	}
	l.transport = t
	return nil
}

// hadLink reports whether this machine was linked to the same server before.
func (l *linking) hadLink() bool { return l.hasOld && sameServer(l.old.URL, l.to.URL) }

func (l *linking) client(token string, patience time.Duration) *client.Client {
	return &client.Client{Base: l.to.URL, Token: token, Via: "cli",
		HTTP: &http.Client{Timeout: patience, Transport: l.transport, CheckRedirect: noRedirects}}
}

// find makes sure an AIPM server answers at the address. A redirect to https on the same
// host is what a proxy does with plain HTTP, and is taken; any other is somewhere else.
func (l *linking) find(base string) error {
	for hops := 0; ; hops++ {
		if err := l.use(base); err != nil {
			return err
		}
		to, err := askHealth(l.client("", callTimeout).HTTP, base)
		if err != nil {
			return unreachable(base, err)
		}
		if to == nil {
			return nil
		}
		next, err := connectAddress(to.Scheme + "://" + to.Host)
		if err != nil || to.Scheme != "https" || hostOf(next) != hostOf(base) || next == base || hops == 3 {
			return fmt.Errorf("%s leads on to %s instead of answering. If AIPM is at another address, connect to that one", base, to)
		}
		fmt.Fprintf(l.Stdout, "%s leads to %s; using that.\n", base, l.st.ref(next))
		base = next
	}
}

// call sends one request. What AIPM itself refuses comes back as its *client.APIError.
func (l *linking) call(ctx context.Context, method, path, token string, body, out any) error {
	err := l.client(token, callTimeout).Do(ctx, method, path, body, out)
	var refusal *client.APIError
	var ue *url.Error
	if err == nil || errors.As(err, &refusal) || errors.As(err, &ue) {
		return unreachable(l.to.URL, err)
	}
	return fmt.Errorf("%s did not answer the way an AIPM server does: %w", l.to.URL, err)
}

// me asks the server who this machine is with a token, or without one.
func (l *linking) me(token string) (gen.Me, error) {
	var me gen.Me
	err := l.call(context.Background(), "GET", "/api/v1/me", token, nil, &me)
	if err == nil && me.Role == "" {
		err = fmt.Errorf("%s did not say who this machine is", l.to.URL)
	}
	return me, err
}

// ---- with a token ----

var tokenForm = regexp.MustCompile(`^[A-Za-z0-9_-]{16,}$`)

// looksLikeToken keeps what is no token from being sent as one: the answer "y" meant for a
// question, or the rest of a script a shell reads from the same stdin.
func looksLikeToken(line string) bool { return tokenForm.MatchString(line) }

// piped is the first line on stdin: a token, or what to say about a line that is none.
type piped struct{ token, warning string }

// readPiped reads the first line and not one byte more: the rest may be the script of the
// shell that runs this command. A file gets a line back that is no token; a pipe cannot.
func readPiped(stdin io.Reader) piped {
	file, _ := stdin.(*os.File)
	var start int64
	if file != nil {
		info, err := file.Stat()
		if err == nil && info.Mode().IsRegular() {
			start, err = file.Seek(0, io.SeekCurrent)
		}
		if err != nil || !info.Mode().IsRegular() {
			file = nil
		}
	}
	var read []byte
	for one := make([]byte, 1); ; {
		if _, err := io.ReadFull(stdin, one); err != nil || one[0] == '\n' {
			break
		}
		if len(read) < maxPipedLine { // a longer one is no token, but the shell must not get its tail
			read = append(read, one[0])
		}
	}
	line := strings.TrimSpace(string(read))
	if looksLikeToken(line) {
		return piped{token: line}
	}
	givenBack := false
	if file != nil {
		_, err := file.Seek(start, io.SeekStart)
		givenBack = err == nil
	}
	switch {
	case line == "":
		return piped{}
	case givenBack:
		return piped{warning: "the first line on stdin is not a token, so it is left alone"}
	}
	return piped{warning: "the first line on stdin is not a token, and it is used up now. If it was the next line of a script, " +
		"that line will not run; write in the script: aipm connect ... </dev/null"}
}

// pipedToken looks for a token on stdin. A terminal is a person, who gets a code instead;
// whose keyboard is for the questions at the end. Anything else is read in the
// background: if nothing has come after a moment there is no token yet, and the channel
// delivers the line that may still come.
func (l *linking) pipedToken() (token string, late <-chan piped) {
	if l.Stdin == nil || l.isTerminal(l.Stdin) {
		return "", nil
	}
	wait := l.StdinWait
	if wait == 0 {
		wait = defaultStdinWait
	}
	lines := make(chan piped, 1)
	go func() { lines <- readPiped(l.Stdin) }()
	select {
	case line := <-lines:
		l.warnOf(line)
		return line.token, nil
	case <-time.After(wait):
		return "", lines
	}
}

// warnOf says what became of a line on stdin that is no token.
func (l *linking) warnOf(line piped) {
	if line.warning != "" {
		fmt.Fprintln(l.Stderr, l.errSt.warn(line.warning))
	}
}

func (l *linking) withToken(token string) error {
	me, err := l.me(token)
	if err != nil {
		return err
	}
	if me.Role == gen.MeRoleNone && l.fromEnv {
		return fmt.Errorf("the server at %s does not accept the token in AIPM_TOKEN. Take it out of the environment (unset AIPM_TOKEN) "+
			"and run the command again: aipm connect %s", l.to.URL, l.to.URL)
	}
	if me.Role == gen.MeRoleNone {
		return fmt.Errorf("the server at %s does not accept this token. Ask for one that it does: aipm connect %s (or make one there: aipm token add <name>)",
			l.to.URL, l.to.URL)
	}
	l.to.Token = token
	if err := saveRemote(l.home, l.to); err != nil {
		return err
	}
	who := describeMe(l.st, me, l.to.URL)
	if l.fromEnv && me.Role == gen.MeRoleHuman {
		// As long as AIPM_TOKEN is set, connecting again would only save it again.
		who = l.st.warn("with the admin token in AIPM_TOKEN, which is yours alone; unset AIPM_TOKEN, then let this machine ask for its own: aipm connect " + l.to.URL)
	}
	// A token often comes from a script, so nothing is asked.
	return l.connected("Connected to", who, false)
}

// ---- without a token ----

// tokenArrived is a token that came in on stdin while this machine already waited for the
// human.
type tokenArrived string

func (tokenArrived) Error() string { return "a token came in" }

func (l *linking) withoutToken(late <-chan piped) error {
	saved := ""
	if l.hadLink() {
		saved = l.old.Token
	}
	me, err := l.me(saved)
	if err != nil {
		return err
	}
	if stillGood := l.hadLink() && me.Role == gen.MeRoleAgent; stillGood || !me.AuthRequired {
		word := "Connected to"
		if stillGood {
			word, l.to.Token = "Already connected to", saved
		} else {
			me = gen.Me{Role: gen.MeRoleAgent} // the server asks nobody for credentials, so none are saved
		}
		if l.to != l.old {
			if err := saveRemote(l.home, l.to); err != nil {
				return err
			}
		}
		return l.connected(word, describeMe(l.st, me, l.to.URL), true)
	}
	if saved != "" && me.Role == gen.MeRoleNone {
		fmt.Fprintln(l.Stdout, l.st.warn("The token saved for this server is no longer accepted. Asking for a new one."))
	}
	if err := checkWritable(l.home); err != nil {
		return fmt.Errorf("cannot write in the AIPM directory, so there is no place for the token: %w", err)
	}
	ctx, stop := l.untilSignal(heeded(os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)...)
	defer stop()
	got, err := l.askToBeLetIn(ctx, late)
	stop()
	var token tokenArrived
	var sig interrupted
	switch {
	case errors.As(err, &token):
		return l.withToken(string(token))
	case errors.As(err, &sig):
		return sig.exit()
	case err != nil:
		return err
	}
	return l.keep(got)
}

// checkWritable makes sure the connection can be saved before the human is asked for it.
func checkWritable(home string) error {
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(home, "remote-*.tmp")
	if err != nil {
		return err
	}
	f.Close()
	return os.Remove(f.Name())
}

// machineName is what this machine calls itself when no name is given: its host name without
// the domain, which says nothing to the human.
func machineName(host string) string {
	if net.ParseIP(host) == nil {
		host, _, _ = strings.Cut(host, ".")
	}
	name := []rune(strings.TrimSpace(host))
	if len(name) == 0 {
		return "unnamed machine"
	}
	return string(name[:min(len(name), maxMachineName)])
}

// askToBeLetIn makes a request, shows its code and waits for the human. However it ends
// without a token, the request does not stay behind on the human's screen.
func (l *linking) askToBeLetIn(ctx context.Context, late <-chan piped) (gen.PairingOutcome, error) {
	name := l.name
	if name == "" {
		hostname := l.Hostname
		if hostname == nil {
			hostname = os.Hostname
		}
		host, _ := hostname()
		name = machineName(host)
	}
	// Stopped now, the command still hears the answer: without the secret in it the request that the
	// server has by then could not be withdrawn.
	hearing, enough := context.WithCancel(context.WithoutCancel(ctx))
	defer enough()
	defer context.AfterFunc(ctx, func() { time.AfterFunc(withdrawWait, enough) })()
	var asked gen.PairingAsked
	err := l.call(hearing, "POST", "/api/v1/pairings", "", gen.PairingCreate{Kind: gen.PairingAgent, Name: &name}, &asked)
	var refusal *client.APIError
	switch {
	case errors.As(err, &refusal) && (refusal.Status == 401 || refusal.Status == 404):
		return gen.PairingOutcome{}, fmt.Errorf("the AIPM server at %s is an older version that cannot be asked this way. "+
			"Update it, or make a token there with `aipm token add <name>` and run: aipm connect %s --token TOKEN", l.to.URL, l.to.URL)
	case err != nil && ctx.Err() != nil:
		return gen.PairingOutcome{}, context.Cause(ctx)
	case err != nil:
		return gen.PairingOutcome{}, err
	case asked.Code == "" || asked.Secret == "":
		return gen.PairingOutcome{}, fmt.Errorf("%s did not answer the request with a code", l.to.URL)
	}
	// The code's time is counted here, from now: the clocks of two machines may differ.
	until := time.Now().Add(time.Duration(asked.ExpiresIn) * time.Second)
	if ctx.Err() == nil {
		l.showCode(asked, until)
	}

	waiting, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	go func() {
		select {
		case line := <-late:
			if line.token != "" {
				cancel(tokenArrived(line.token))
			}
			l.warnOf(line)
		case <-waiting.Done():
		}
	}()
	out, over, err := l.await(waiting, asked.Secret, until)
	if err == nil || over {
		return out, err
	}
	// First the server, then words: after a closed terminal there may be nobody to tell.
	unused, lost := l.withdraw(asked.Secret)
	text := "The request is withdrawn; nothing was saved."
	switch {
	case lost != nil:
		text = "The server could not be told; do not approve the request, it ends by itself at " + until.Format("15:04") + "."
	case unused != "":
		text = fmt.Sprintf("The request was approved at the same moment, so there is an agent token %q now that nobody uses. Revoke it in AIPM (Agent tokens).", unused)
	}
	var sig interrupted
	var token tokenArrived
	if errors.As(err, &sig) {
		fmt.Fprintf(l.Stdout, "\n%s %s\n", l.st.warn("Stopped."), text)
	} else if errors.As(err, &token) {
		fmt.Fprintf(l.Stdout, "\nA token came in on stdin, so that one is used. %s\n", strings.Replace(text, "; nothing was saved", "", 1))
	}
	return out, err
}

// showCode prints everything the human needs, in one piece: an agent that runs this command
// passes on what it has read so far.
func (l *linking) showCode(asked gen.PairingAsked, until time.Time) {
	var b strings.Builder
	started := false
	l.st.section(&b, "ASKING TO BE LET IN", &started)
	fmt.Fprintf(&b, "  server   %s\n  as       %s\n", l.st.ref(l.to.URL), l.st.bold(asked.Name))
	l.st.section(&b, "APPROVE IT IN AIPM", &started)
	fmt.Fprintf(&b, "  Open %s in a browser that is signed in. A card there shows this code:\n\n", l.st.ref(l.to.URL))
	fmt.Fprintf(&b, "      %s\n\n", l.st.paint(asked.Code, cBold, cYellow))
	fmt.Fprintln(&b, "  Approve only the card that shows this code.")
	fmt.Fprintf(&b, "  %s\n", l.st.dim("No browser signed in yet? On the server run: aipm login"))
	l.st.section(&b, "WAITING FOR YOU", &started)
	fmt.Fprintf(&b, "  until %s (%s). Ctrl-C stops and withdraws the request.\n", until.Format("15:04"), untilText(time.Until(until)))
	fmt.Fprint(l.Stdout, b.String())
}

func (l *linking) retry() time.Duration {
	if l.PairRetry > 0 {
		return l.PairRetry
	}
	return defaultPairRetry
}

// await asks until the human has answered or the code has run out. over says that the server
// has no open request any more, so there is nothing to withdraw.
//
// Only an answer of AIPM itself counts. A server that restarts, a proxy that has nobody
// behind it and a network that comes and goes are waited out: asking again after a lost
// answer gives the same token, and a server that was restarted says that it knows nothing.
func (l *linking) await(ctx context.Context, secret string, until time.Time) (out gen.PairingOutcome, over bool, err error) {
	c := l.client("", collectTimeout)
	call, cancel := context.WithDeadline(ctx, until.Add(5*time.Second))
	defer cancel()
	silent := false
	for {
		began := time.Now()
		if !began.Before(until) {
			if silent {
				return out, true, fmt.Errorf("%s stopped answering, and the code has run out. Try again when it is back", l.to.URL)
			}
			return out, true, errors.New("the code has run out before it was approved. Run the command again for a new one")
		}
		out = gen.PairingOutcome{}
		err := c.Do(call, "POST", "/api/v1/pairings/collect", gen.PairingCollect{Secret: secret, Wait: ptr(collectWait)}, &out)
		var refusal *client.APIError
		answered, next := err == nil, l.retry()
		switch {
		case answered && out.State == gen.PairingApproved && deref(out.Token) != "":
			return out, true, nil // also when a signal came at the same moment: the token is made
		case ctx.Err() != nil:
			return out, false, context.Cause(ctx)
		case answered && out.State == gen.PairingRefused:
			return out, true, errors.New("the request was refused in AIPM; nothing was saved")
		case answered && out.State == gen.PairingWaiting:
			next = l.retry()/2 - time.Since(began) // the server held the call open, or should have
			silent = false
		case errors.As(err, &refusal) && refusal.Status == 404 && refusal.Code == "not_found":
			return out, true, errors.New("The server no longer knows this request (the code ran out, or the server was restarted). Run the command again for a new code")
		case errors.As(err, &refusal) && refusal.Status < 500 && refusal.Status != 404 && refusal.Status != http.StatusTooManyRequests:
			return out, false, refusal
		default:
			if !silent {
				fmt.Fprintln(l.Stderr, l.errSt.warn("The server does not answer right now; still trying."))
			}
			silent = true
		}
		pause(ctx, min(next, time.Until(until)))
	}
}

// withdraw tells the server that nobody waits any more. It has its own short patience: the
// context of the command is over by now. A request whose token was handed over already, in an
// answer that never arrived, cannot be withdrawn; unused is the name of that token.
func (l *linking) withdraw(secret string) (unused string, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), withdrawWait)
	defer cancel()
	c := l.client("", withdrawWait)
	if err := c.Do(ctx, "POST", "/api/v1/pairings/cancel", gen.PairingCancel{Secret: secret}, nil); err != nil {
		return "", err
	}
	var out gen.PairingOutcome
	if c.Do(ctx, "POST", "/api/v1/pairings/collect", gen.PairingCollect{Secret: secret}, &out) == nil && out.State == gen.PairingApproved {
		unused = deref(out.Name)
	}
	return unused, nil
}

// keep saves the token at once, and checks it only then: the next answer may get lost.
func (l *linking) keep(got gen.PairingOutcome) error {
	l.to.Token = deref(got.Token)
	if err := saveRemote(l.home, l.to); err != nil {
		return fmt.Errorf("the server let this machine in, but the token cannot be saved: %w. Revoke %q in AIPM (Agent tokens) and connect again", err, deref(got.Name))
	}
	var me gen.Me
	var err error
	for try := 0; try < verifyTries; try++ {
		if try > 0 {
			time.Sleep(l.retry())
		}
		if me, err = l.me(l.to.Token); err == nil {
			break
		}
	}
	fmt.Fprintln(l.Stdout)
	switch {
	case err != nil:
		fmt.Fprintln(l.Stderr, l.errSt.warn("The token is saved, but the server did not answer when it was tried. Look again with: aipm connect"))
		return l.connected("Let in by", "as agent token "+l.st.bold(deref(got.Name)), true)
	case me.Role == gen.MeRoleNone:
		return fmt.Errorf("the token is saved, but %s does not accept it; was it revoked just now? Ask again: aipm connect %s", l.to.URL, l.to.URL)
	}
	return l.connected("Connected to", describeMe(l.st, me, l.to.URL), true)
}

// ---- connected ----

// connected says how things stand now and goes on to the agents of this machine.
func (l *linking) connected(how, who string, mayAsk bool) error {
	fmt.Fprintf(l.Stdout, "%s %s %s %s\n", l.st.ok("✔"), how, l.st.ref(l.to.URL), who)
	other, token := l.Getenv("AIPM_URL"), l.Getenv("AIPM_TOKEN")
	otherServer, otherToken := other != "" && !sameServer(other, l.to.URL), token != "" && token != l.to.Token
	wins := ""
	switch {
	case otherServer && otherToken:
		wins = fmt.Sprintf("AIPM_URL is set to %s here, with AIPM_TOKEN, and wins over the saved connection: commands, hooks and tools still go there. Unset both", other)
	case otherServer:
		wins = fmt.Sprintf("AIPM_URL is set to %s here and wins over the saved connection: commands, hooks and tools still go there. Unset it", other)
	case otherToken:
		wins = "AIPM_TOKEN is set here and wins over the saved token: commands, hooks and tools still use that one. Unset it"
	}
	if wins != "" {
		fmt.Fprintf(l.Stdout, "Saved in %s.\n", remotePath(l.home))
		fmt.Fprintln(l.Stdout, l.st.warn(wins+", then set up your agents with: aipm install claude, aipm install codex, aipm install antigravity"))
		return nil
	}
	fmt.Fprintf(l.Stdout, "Saved in %s. Every aipm command, hook and tool on this machine now reports there.\n", remotePath(l.home))
	// The same goes for what this command does from here on.
	l.app.transport = l.transport
	l.app.c = &client.Client{Base: l.to.URL, Token: l.to.Token, Session: l.c.Session, Via: l.c.Via, HTTP: l.httpc(30 * time.Second)}
	if server := l.askServer(); server.Answers {
		fmt.Fprintf(l.Stdout, "The server runs aipm %s, %s (%s).\n", l.st.bold(server.Version), l.compared(server.Version), l.Version)
	}
	l.setUpAgents(mayAsk)
	return nil
}

// setUpAgents offers to connect the agents installed on this machine. Without a person at
// both ends it only says how.
func (l *linking) setUpAgents(mayAsk bool) {
	type agent struct {
		program, name string
		install       func(map[string][]string) error
	}
	all := []agent{{"claude", "Claude Code", l.installClaude}, {"codex", "Codex", l.installCodex}, {"antigravity", "Antigravity", l.installAntigravity}}
	var found []agent
	for _, ag := range all {
		if _, err := l.agentProgram(ag.program); err == nil {
			found = append(found, ag)
		}
	}
	fmt.Fprintln(l.Stdout)
	l.st.section(l.Stdout, "SET UP YOUR AGENTS", new(bool))
	if len(found) == 0 {
		fmt.Fprintln(l.Stdout, "  None of Claude Code, Codex and Antigravity was found on this machine. Once one is installed:")
		found = all
	} else if mayAsk && l.isTerminal(l.Stdin) && l.isTerminal(l.Stdout) {
		// A key pressed while waiting is no answer to a question nobody had seen.
		if l.ForgetTyped != nil {
			l.ForgetTyped(l.Stdin)
		} else {
			forgetTyped(l.Stdin)
		}
		typed := bufio.NewReader(l.Stdin)
		for _, ag := range found {
			fmt.Fprintf(l.Stdout, "  Set up %s to report here? [Y/n] ", l.st.bold(ag.name))
			if !saysYes(typed) {
				fmt.Fprintf(l.Stdout, "  Not now. Later: %s\n", l.st.command("aipm install "+ag.program))
			} else if err := ag.install(nil); err != nil {
				fmt.Fprintf(l.Stderr, "%s %s\n  %s is not set up. Try again with: %s\n", l.errSt.failed("aipm:"), l.errSt.prose(err.Error()),
					ag.name, l.errSt.command("aipm install "+ag.program))
			}
		}
		return
	} else {
		fmt.Fprintln(l.Stdout, "  So that their sessions report here, run:")
	}
	for _, ag := range found {
		fmt.Fprintf(l.Stdout, "  %s\n", l.st.command("aipm install "+ag.program))
	}
}

// saysYes reads the answer to a [Y/n] question. Only a line that was really entered empty
// takes the default; when the input ends, nobody said yes.
func saysYes(typed *bufio.Reader) bool {
	line, err := typed.ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true
	case "":
		return err == nil
	}
	return false
}
