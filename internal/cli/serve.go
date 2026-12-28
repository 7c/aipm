package cli

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	apispec "github.com/7c/aipm/api"
	"github.com/7c/aipm/internal/audit"
	"github.com/7c/aipm/internal/core"
	"github.com/7c/aipm/internal/httpapi"
	"github.com/7c/aipm/internal/webui"
)

// AuditRetentionDays is how long audit files are kept.
const AuditRetentionDays = 7

const serveUsage = "aipm serve [--addr HOST:PORT] [--data DIR] [--logs DIR] [--tls-cert C.pem --tls-key K.pem] [--auth] [--plain-http] [--public-url URL]"

func (a *app) home(flags map[string][]string) string {
	if v := first(flags, "data"); v != "" {
		return v
	}
	if v := a.Getenv("AIPM_HOME"); v != "" {
		return v
	}
	dir := a.userHome()
	if dir == "" {
		dir = a.Cwd
	}
	return filepath.Join(dir, ".aipm")
}

// userHome is the home folder of whoever runs the command, empty when there is none.
func (a *app) userHome() string {
	for _, name := range []string{"HOME", "USERPROFILE"} {
		if dir := a.Getenv(name); dir != "" {
			return dir
		}
	}
	dir, _ := os.UserHomeDir()
	return dir
}

// adminToken reads the admin token, creating it on first use.
func adminToken(dataDir string) (string, error) {
	path := filepath.Join(dataDir, "token")
	if b, err := os.ReadFile(path); err == nil && len(strings.TrimSpace(string(b))) >= 16 {
		return strings.TrimSpace(string(b)), nil
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return "", err
	}
	var raw [24]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	token := hex.EncodeToString(raw[:])
	return token, os.WriteFile(path, []byte(token+"\n"), 0o600)
}

// standingAnswerTick is how often the server looks for standing answers that are due.
const standingAnswerTick = 15 * time.Second

func (a *app) cmdServe(args []string) error {
	flags, pos := parse(args, "addr", "data", "logs", "dev-origin", "tls-cert", "tls-key", "public-url")
	if len(pos) > 0 {
		// A stray word is usually a flag value in the wrong place, such as `--plain-http false`:
		// ignoring it would run the server differently from what was asked for.
		return usageError(fmt.Sprintf("%s   (%q is not a flag; an on/off flag is written --plain-http or --plain-http=false)", serveUsage, pos[0]))
	}
	addr := first(flags, "addr")
	if addr == "" {
		addr = a.Getenv("AIPM_ADDR")
	}
	if addr == "" {
		addr = strings.TrimPrefix(DefaultURL, "http://")
	}
	a.publicURLFromEnv(flags)
	cfg, err := planServe(addr, flags)
	if err != nil {
		return err
	}
	logsDir := first(flags, "logs")
	if logsDir == "" {
		logsDir = a.Getenv("AIPM_LOGS")
	}
	if logsDir == "" {
		logsDir = filepath.Join(a.Cwd, "logs")
	}
	dataDir := a.home(flags)

	svc, err := core.Open(core.Options{DataDir: dataDir, Version: a.Version})
	if err != nil {
		return err
	}
	defer svc.Close()
	lg, err := audit.New(logsDir, AuditRetentionDays, nil)
	if err != nil {
		return fmt.Errorf("audit log directory %s: %w", logsDir, err)
	}
	defer lg.Close()
	token, err := adminToken(dataDir)
	if err != nil {
		return err
	}
	ctx, stop := a.untilSignal(os.Interrupt, syscall.SIGTERM)
	defer stop()
	if cfg.Auth {
		// Agents on this machine keep working without any setup.
		if _, err := EnsureLocalAgentToken(ctx, svc, dataDir); err != nil {
			return fmt.Errorf("prepare the token for local agents: %w", err)
		}
	}
	// The tools served at /mcp call the API of this same server, in process.
	var root http.Handler
	srv := httpapi.New(svc, lg, httpapi.Options{
		Loopback: !cfg.Auth, Auth: cfg.Auth, DevOrigins: flags["dev-origin"], UI: webui.Dist(), Spec: apispec.YAML, AdminToken: token, PublicURL: cfg.PublicURL,
		Extra: func(mux *http.ServeMux) { MountMCP(mux, a.Version, func() http.Handler { return root }) },
	})
	root = srv.Handler()

	go srv.AuditEvents(ctx)
	go svc.RunVault(ctx)
	go func() {
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		for {
			select {
			case <-tick.C:
				_ = svc.Reap(ctx)
				_ = lg.Prune()
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() {
		// Standing answers are due to the minute; a few seconds late is fine.
		tick := time.NewTicker(standingAnswerTick)
		defer tick.Stop()
		for {
			select {
			case <-tick.C:
				if _, err := svc.ApplyStandingAnswers(ctx); err != nil && ctx.Err() == nil {
					lg.Write("server", map[string]any{"event": "standing_answers_failed", "error": err.Error()})
				}
			case <-ctx.Done():
				return
			}
		}
	}()

	hs := &http.Server{Handler: root, ReadHeaderTimeout: 10 * time.Second}
	if cfg.Cert != "" {
		pair, err := tls.LoadX509KeyPair(cfg.Cert, cfg.Key)
		if err != nil {
			return fmt.Errorf("cannot use the certificate %s with the key %s: %w", cfg.Cert, cfg.Key, err)
		}
		hs.TLSConfig = &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12}
	}
	listeners, twinWarning, err := listenAll(addr)
	if err != nil {
		return err
	}
	lg.Write("server", map[string]any{"event": "start", "addr": addr, "version": a.Version, "data": dataDir, "ui": webui.Dist() != nil,
		"auth": cfg.Auth, "public_url": cfg.PublicURL, "tls": cfg.Cert != "", "listeners": listenerAddrs(listeners), "plain_local": cfg.Cert != ""})
	st := a.look()
	started := false
	self := cfg.selfURL()
	fmt.Fprintf(a.Stdout, "%s %s\n", st.heading("AIPM"), a.Version)
	st.section(a.Stdout, "SERVER", &started)
	fmt.Fprintf(a.Stdout, "  web UI and API   %s\n  API contract     %s\n", st.ref(self), st.ref(self+"/api/docs"))
	if cfg.Auth {
		st.section(a.Stdout, "REMOTE MODE", &started)
		fmt.Fprintf(a.Stdout, "  listening on     %s %s\n", addr,
			st.dim(map[bool]string{true: "(TLS; plain HTTP only from this machine)", false: "(plain HTTP)"}[cfg.Cert != ""]))
		if len(listeners) > 1 {
			fmt.Fprintf(a.Stdout, "  and on           %s %s\n", listeners[1].Addr(), st.dim("(for agents on this machine)"))
		}
		// Where a machine elsewhere reaches the server, when the server was told.
		address := cfg.PublicURL
		if address != "" {
			fmt.Fprintf(a.Stdout, "  public address   %s\n", st.ref(address))
		} else {
			address = "<address>"
		}
		if twinWarning != "" {
			fmt.Fprintf(a.Stdout, "  %s\n", st.warn("warning: "+twinWarning))
		}
		fmt.Fprintf(a.Stdout, "  everyone needs credentials\n")
		fmt.Fprintf(a.Stdout, "  your first browser: run here          %s %s\n", st.command(a.loginCommand(addr, dataDir)), st.dim("(prints a link that signs it in)"))
		fmt.Fprintf(a.Stdout, "  a machine elsewhere: run there        %s %s\n", st.command("aipm connect "+address), st.dim("(you approve it in AIPM)"))
		fmt.Fprintf(a.Stdout, "  agents on this machine use            %s %s\n", localAgentTokenPath(dataDir), st.dim("(by themselves)"))
		fmt.Fprintf(a.Stdout, "  the admin token is in                 %s %s\n", filepath.Join(dataDir, "token"), st.dim("(signs in too; keep it to yourself)"))
		for _, w := range cfg.Warnings {
			fmt.Fprintf(a.Stdout, "  %s\n", st.warn("warning: "+w))
		}
	}
	st.section(a.Stdout, "STORAGE", &started)
	fmt.Fprintf(a.Stdout, "  data             %s\n  audit logs       %s %s\n", dataDir, logsDir,
		st.dim(fmt.Sprintf("(JSON lines for machines, kept %d days)", AuditRetentionDays)))
	st.section(a.Stdout, "ACTIVITY", &started)
	go func() {
		for ctx.Err() == nil {
			ch, cancel := svc.Bus().Subscribe()
			for ev := range ch {
				fmt.Fprintln(a.Stdout, "  "+formatEvent(ev, st))
			}
			cancel()
		}
	}()

	errc := make(chan error, 2*len(listeners))
	for _, ln := range listeners {
		if hs.TLSConfig != nil {
			mixed := serveMixed(hs, ln, hs.TLSConfig, isLoopbackAddr)
			go func() { errc <- <-mixed }()
		} else {
			go func() { errc <- hs.Serve(ln) }()
		}
	}
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	lg.Write("server", map[string]any{"event": "stop"})
	shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = hs.Shutdown(shutdown)
	return nil
}
