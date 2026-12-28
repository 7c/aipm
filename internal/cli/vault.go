package cli

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	apispec "github.com/7c/aipm/api"
	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/audit"
	"github.com/7c/aipm/internal/vault"
	"github.com/7c/aipm/internal/vault/driver"
	"github.com/7c/aipm/internal/vaultapi"
	"github.com/7c/aipm/internal/webui"
)

const vaultUsage = "aipm vault   |   " + vaultAskUsage + "\n" + vaultRunUsage + "\n" + vaultEndUsage + "\n" + vaultConnectUsage + "\naipm vault disconnect\naipm vault admin   (for an agent that the human let in as a co-admin: aipm vault admin guide)\naipm vault driver   (for a kind of service that the vault does not know: aipm vault driver guide)\n" + vaultServeUsage

const vaultServeUsage = "aipm vault serve [--addr HOST:PORT] [--data DIR] [--logs DIR] [--drivers DIR] [--public-url https://HOST] [--tls-cert C.pem --tls-key K.pem] [--plain-http]"

const vaultAddr = "127.0.0.1:7718"

func (a *app) cmdVault(args []string) error {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") || args[0] == "list" {
		if len(args) > 0 && args[0] == "list" {
			args = args[1:]
		}
		return a.vaultList(args)
	}
	do, ok := map[string]func([]string) error{"serve": a.vaultServe, "ask": a.vaultAsk, "run": a.vaultRun, "ssh": a.vaultSSH, "end": a.vaultEnd,
		"connect": a.vaultConnect, "disconnect": a.vaultDisconnect, "admin": a.vaultAdmin, "driver": a.vaultDriver, vaultCallCmd: a.vaultCall}[args[0]]
	if !ok {
		return usageError(vaultUsage)
	}
	return do(args[1:])
}

// vaultCallCmd is what the vault itself starts, for one call to a service. It is in no help.
const vaultCallCmd = "service-call"

// vaultDrivers are the kinds of services that the vault can handle by itself.
func vaultDrivers() []driver.Driver {
	return []driver.Driver{driver.MySQL{}, driver.PostgreSQL{}, driver.Redis{}, driver.SSH{}}
}

// vaultCall does one call to a service for the vault that started it, and has nothing else of it.
func (a *app) vaultCall([]string) error {
	if a.isTerminal(a.Stdin) {
		return errors.New("the vault starts this itself, for one call to a service")
	}
	harden()
	staySmall()
	signal.Ignore(os.Interrupt, syscall.SIGTERM) // the vault may be told to stop: what was begun is finished
	return driver.Serve(a.Stdin, a.Stdout, vaultDrivers()...)
}

// vaultProgram starts this program again for one call. On Linux it is the one that runs, also
// after its file was replaced by another version.
func vaultProgram() (func() *exec.Cmd, error) {
	file := "/proc/self/exe"
	if _, err := os.Stat(file); err != nil {
		if file, err = os.Executable(); err != nil {
			return nil, fmt.Errorf("the vault starts itself again for each call to a service, and cannot find its own program: %w", err)
		}
	}
	return func() *exec.Cmd { return exec.Command(file, "vault", vaultCallCmd) }, nil
}

// vaultOrigin is the address of the vault's page: the one it was given, or localhost to try it.
func vaultOrigin(public string, ln net.Addr) (string, error) {
	if public == "" {
		_, port, err := net.SplitHostPort(ln.String())
		return "http://localhost:" + port, err
	}
	address, err := cleanURL(public)
	if err != nil {
		return "", fmt.Errorf("--public-url: %w", err)
	}
	if u, err := url.Parse(address); err != nil || u.Path != "" {
		return "", fmt.Errorf("--public-url: %q has a path, but the vault only works at the root of an address, such as https://vault.example.com", public)
	}
	return address, nil
}

// agentsHere names what shows that agents work on this machine, or as this user.
func (a *app) agentsHere() string {
	home := a.userHome()
	for _, dir := range []string{".claude", ".codex", ".gemini"} {
		if _, err := os.Stat(filepath.Join(home, dir)); err == nil {
			return filepath.Join(home, dir)
		}
	}
	return ""
}

func (a *app) vaultServe(args []string) error {
	flags, pos := parse(args, "addr", "data", "logs", "drivers", "tls-cert", "tls-key", "public-url")
	for name := range flags { // a slip must not start a vault that lacks something
		if !slices.Contains([]string{"addr", "data", "logs", "drivers", "tls-cert", "tls-key", "public-url", "plain-http"}, name) {
			return usageError(fmt.Sprintf("%s   (there is no --%s)", vaultServeUsage, name))
		}
	}
	if len(pos) > 0 {
		return usageError(fmt.Sprintf("%s   (%q is not a flag)", vaultServeUsage, pos[0]))
	}
	addr := first(flags, "addr")
	if addr == "" {
		addr = vaultAddr
	}
	public := first(flags, "public-url")
	delete(flags, "public-url") // checked here: planServe speaks of AIPM's own
	cfg, err := planServe(addr, flags)
	if err != nil {
		return err
	}
	host, _, _ := net.SplitHostPort(addr)
	if public == "" && (!isLoopbackHost(host) || cfg.Cert != "") {
		return errors.New("say under which address people open the vault's page with --public-url https://vault.example.com: its passkeys are bound to that address")
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("cannot listen on %s: %w", addr, err)
	}
	defer ln.Close()
	origin, err := vaultOrigin(public, ln.Addr())
	if err != nil {
		return err
	}
	dataDir := first(flags, "data")
	if dataDir == "" {
		dataDir = filepath.Join(a.userHome(), ".aipm-vault")
	}
	logsDir := first(flags, "logs")
	if logsDir == "" {
		logsDir = filepath.Join(dataDir, "logs")
	}
	harden()
	ctx, stop := a.untilSignal(os.Interrupt, syscall.SIGTERM)
	defer stop()
	var own []driver.Own
	var ownProblems []error
	if dir := first(flags, "drivers"); dir != "" {
		if own, ownProblems, err = driver.OwnDrivers(ctx, dir, vaultDrivers()...); err != nil {
			return fmt.Errorf("--drivers: %w", err)
		}
	}
	v, err := vault.Open(vault.Options{Dir: dataDir, Origin: origin, Version: a.Version})
	if err != nil {
		return err
	}
	defer v.Close()
	program, err := vaultProgram()
	if err != nil {
		return err
	}
	for _, d := range vaultDrivers() {
		v.AddDriver(driver.Apart{Driver: d, Program: program})
	}
	for _, d := range own {
		v.AddDriver(d)
	}
	lg, err := audit.New(logsDir, AuditRetentionDays, nil)
	if err != nil {
		return fmt.Errorf("audit log directory %s: %w", logsDir, err)
	}
	defer lg.Close()
	st := a.look()
	srv := vaultapi.New(v, lg, vaultapi.Options{UI: webui.Dist(), Spec: apispec.VaultYAML, Said: func(e vaultgen.LogEntry) {
		fmt.Fprintf(a.Stdout, "  %s  %s  %s\n", st.dim(e.At.Local().Format("15:04:05")), st.paint(fmt.Sprintf("%-18s", driver.OneLine(e.By)), cCyan), driver.OneLine(e.Summary))
	}})
	// Making an account may take a while, so there is more time for the answer than for the question.
	hs := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 3 * time.Minute, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 32 << 10}
	if cfg.Cert != "" {
		pair, err := tls.LoadX509KeyPair(cfg.Cert, cfg.Key)
		if err != nil {
			return fmt.Errorf("cannot use the certificate %s with the key %s: %w", cfg.Cert, cfg.Key, err)
		}
		hs.TLSConfig = &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12}
		ln = tls.NewListener(ln, hs.TLSConfig)
	}
	lg.Write("vault", map[string]any{"event": "start", "addr": addr, "version": a.Version, "data": dataDir, "origin": origin, "tls": cfg.Cert != ""})
	for _, d := range own {
		lg.Write("vault", map[string]any{"event": "driver", "kind": d.Kind(), "file": d.File()})
	}
	for _, problem := range ownProblems {
		lg.Write("vault", map[string]any{"event": "driver", "problem": problem.Error()})
	}
	go func() {
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		for {
			select {
			case <-tick.C:
				_ = lg.Prune()
			case <-ctx.Done():
				return
			}
		}
	}()

	a.sayVault(ctx, v, st, ln.Addr().String(), origin, dataDir, logsDir, cfg.Warnings, own, ownProblems)
	errc, ran := make(chan error, 1), make(chan struct{})
	go func() { srv.Run(ctx); close(ran) }()
	go func() { errc <- hs.Serve(ln) }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	stop() // whoever tells it a second time does not want to wait
	lg.Write("vault", map[string]any{"event": "stop"})
	shutdown, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	_ = hs.Shutdown(shutdown) // an account that is being made is finished first: a service has 30 seconds
	<-ran
	return nil
}

// sayVault prints how the vault runs and what the human does next.
func (a *app) sayVault(ctx context.Context, v *vault.Vault, st style, addr, origin, dataDir, logsDir string, warnings []string, own []driver.Own, ownProblems []error) {
	started := false
	fmt.Fprintf(a.Stdout, "%s %s\n", st.heading("AIPM Vault"), a.Version)
	st.section(a.Stdout, "SERVER", &started)
	fmt.Fprintf(a.Stdout, "  page             %s\n  listening on     %s\n  API contract     %s\n", st.ref(origin), addr, st.ref(origin+"/api/vault.yaml"))
	for _, w := range warnings {
		fmt.Fprintf(a.Stdout, "  %s\n", st.warn("warning: "+w))
	}
	if sign := a.agentsHere(); sign != "" {
		fmt.Fprintf(a.Stdout, "  %s\n", st.warn(fmt.Sprintf("warning: agents work here (%s). Whoever runs as this user can read what the vault has in memory: to keep admin logins from agents, give it a machine without any.", sign)))
	}
	st.section(a.Stdout, "WHAT TO DO", &started)
	switch v.State(ctx).State {
	case vaultgen.StateNew:
		fmt.Fprintf(a.Stdout, "  This vault is new. Open its page, choose a passphrase and add a passkey.\n  code             %s %s\n", st.command(v.SetupCode()), st.dim("(shows that you can see this terminal)"))
	default:
		fmt.Fprintf(a.Stdout, "  The vault is locked, as after every start. Open its page and enter the passphrase.\n")
	}
	if len(own)+len(ownProblems) > 0 {
		st.section(a.Stdout, "DRIVERS OF YOUR OWN", &started)
	}
	for _, d := range own {
		fmt.Fprintf(a.Stdout, "  %-16s %s %s\n", d.Title(), d.File(), st.dim("(it gets the admin login of every service of this kind)"))
	}
	for _, problem := range ownProblems {
		fmt.Fprintf(a.Stdout, "  %s\n", st.warn("not used: "+problem.Error()))
	}
	st.section(a.Stdout, "STORAGE", &started)
	fmt.Fprintf(a.Stdout, "  data             %s\n  audit logs       %s %s\n", dataDir, logsDir, st.dim(fmt.Sprintf("(JSON lines for machines, kept %d days)", AuditRetentionDays)))
	st.section(a.Stdout, "ACTIVITY", &started)
}
