package cli

import (
	"context"
	"crypto/tls"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/client"
)

const (
	serviceLabel = "dev.aipm.server"
	serviceUnit  = "aipm.service"
	serviceUsage = "aipm service <install|uninstall|status|print> [--addr HOST:PORT] [--data DIR] [--logs DIR] " +
		"[--tls-cert C.pem --tls-key K.pem] [--auth] [--plain-http] [--public-url URL]"
)

// serviceSpec is everything the background service is started with.
type serviceSpec struct {
	bin, addr, dataDir, logsDir, workDir, path string
	// remote are the remote-mode flags of `aipm serve` (--tls-cert and --tls-key with
	// absolute paths, --auth, --plain-http, --public-url), in that order.
	remote []string
}

func (s serviceSpec) serveArgs() []string {
	return append([]string{s.bin, "serve", "--addr", s.addr, "--data", s.dataDir, "--logs", s.logsDir}, s.remote...)
}

// remoteServeFlags are the remote-mode flags the service passes on to `aipm serve`. Paths
// are made absolute against dir, so they do not depend on where the service manager starts.
func remoteServeFlags(cfg serveConfig, flags map[string][]string, dir string) []string {
	abs := func(p string) string {
		if filepath.IsAbs(p) {
			return p
		}
		return filepath.Join(dir, p)
	}
	var out []string
	if cfg.Cert != "" {
		out = append(out, "--tls-cert", abs(cfg.Cert), "--tls-key", abs(cfg.Key))
	}
	for _, name := range []string{"auth", "plain-http"} {
		if on, _ := onOff(flags, name); on { // planServe has refused values that are neither
			out = append(out, "--"+name)
		}
	}
	if cfg.PublicURL != "" {
		out = append(out, "--public-url", cfg.PublicURL)
	}
	return out
}

func xmlText(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// output is the file that takes what the server prints.
func (s serviceSpec) output() string { return filepath.Join(s.dataDir, "server.out") }

// launchAgent renders the macOS launch agent that keeps the server running.
func (s serviceSpec) launchAgent() string {
	args := s.serveArgs()
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + serviceLabel + `</string>
	<key>ProgramArguments</key>
	<array>
`)
	for _, a := range args {
		b.WriteString("\t\t<string>" + xmlText(a) + "</string>\n")
	}
	b.WriteString(`	</array>
	<key>WorkingDirectory</key>
	<string>` + xmlText(s.workDir) + `</string>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<true/>
	<key>ThrottleInterval</key>
	<integer>5</integer>
	<key>EnvironmentVariables</key>
	<dict>
		<key>PATH</key>
		<string>` + xmlText(s.path) + `</string>
	</dict>
	<key>StandardOutPath</key>
	<string>` + xmlText(s.output()) + `</string>
	<key>StandardErrorPath</key>
	<string>` + xmlText(s.output()) + `</string>
</dict>
</plist>
`)
	return b.String()
}

// unitPath writes a path for a unit setting that takes the rest of the line as it is. Quotes
// would become part of the path; only % has a meaning there.
func unitPath(v string) string { return strings.ReplaceAll(v, "%", "%%") }

// unitWord writes one word of a unit setting that takes a list of words.
func unitWord(v string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`).Replace(v) + `"`
}

// systemdUnit renders the Linux user unit that keeps the server running.
func (s serviceSpec) systemdUnit() string {
	// Flags as they are, everything else (the binary, values) quoted.
	words := s.serveArgs()
	for i, w := range words {
		if i != 1 && !strings.HasPrefix(w, "--") {
			words[i] = unitWord(w)
		}
		if i > 1 {
			words[i] = strings.ReplaceAll(words[i], "$", "$$") // a variable in arguments, not in the program's path
		}
	}
	return `[Unit]
Description=AIPM, project management between agent sessions and one human
After=network.target

[Service]
ExecStart=` + strings.Join(words, " ") + `
WorkingDirectory=` + unitPath(s.workDir) + `
Environment=` + unitWord("PATH="+s.path) + `
StandardOutput=append:` + unitPath(s.output()) + `
StandardError=append:` + unitPath(s.output()) + `
Restart=always
RestartSec=5

[Install]
WantedBy=default.target
`
}

// cmdService installs, removes or inspects the background service that keeps the server
// running across logins: a launch agent on macOS, a systemd user unit on Linux.
func (a *app) cmdService(args []string) error {
	flags, pos := parse(args, "addr", "data", "logs", "tls-cert", "tls-key", "public-url")
	if len(pos) != 1 {
		return usageError(serviceUsage)
	}
	goos := a.goos()
	home := a.userHome()
	var file string
	switch goos {
	case "darwin":
		file = filepath.Join(home, "Library", "LaunchAgents", serviceLabel+".plist")
	case "linux":
		file = filepath.Join(home, ".config", "systemd", "user", serviceUnit)
	default:
		return errors.New("the background service is supported on macOS and Linux; on other systems run `aipm serve` yourself")
	}
	bin, err := a.executable()
	if err != nil {
		return err
	}
	spec := serviceSpec{bin: bin, addr: first(flags, "addr"), dataDir: a.home(flags), logsDir: first(flags, "logs"),
		workDir: a.Cwd, path: a.Getenv("PATH")}
	if !filepath.IsAbs(spec.dataDir) { // the file for the output is named by its whole path
		spec.dataDir = filepath.Join(a.Cwd, spec.dataDir)
	}
	if spec.addr == "" {
		spec.addr = strings.TrimPrefix(DefaultURL, "http://")
	}
	if spec.logsDir == "" {
		spec.logsDir = filepath.Join(a.Cwd, "logs")
	}
	if spec.path == "" {
		spec.path = "/usr/local/bin:/usr/bin:/bin"
	}
	// A service the server would refuse to run would only be restarted forever.
	url := "http://" + spec.addr
	a.publicURLFromEnv(flags)
	cfg, err := planServe(spec.addr, flags)
	switch {
	case err == nil:
		spec.remote, url = remoteServeFlags(cfg, flags, a.Cwd), cfg.selfURL()
	case pos[0] == "install" || pos[0] == "print":
		return err
	}
	content := spec.launchAgent()
	if goos == "linux" {
		content = spec.systemdUnit()
	}
	domain := fmt.Sprintf("gui/%d", os.Getuid())
	st := a.look()

	switch pos[0] {
	case "print":
		fmt.Fprint(a.Stdout, content)
		return nil

	case "install":
		// The output goes to a file in there before the server runs and could make it.
		if err := os.MkdirAll(spec.dataDir, 0o700); err != nil {
			return err
		}
		before, _ := os.ReadFile(file)
		if err := writeFile(file, []byte(content)); err != nil {
			return err
		}
		if goos == "darwin" {
			_, _ = a.runCommand("launchctl", "bootout", domain+"/"+serviceLabel) // not loaded yet is fine
			if out, err := a.runCommand("launchctl", "bootstrap", domain, file); err != nil {
				return fmt.Errorf("launchctl could not start the service: %s", out)
			}
		} else {
			// Restart, not start: a server that runs already would go on with its old flags.
			for _, step := range [][]string{{"--user", "daemon-reload"}, {"--user", "enable", serviceUnit}, {"--user", "restart", serviceUnit}} {
				if out, err := a.runCommand("systemctl", step...); err != nil {
					if step[1] != "daemon-reload" {
						return fmt.Errorf("systemctl %s failed: %s", strings.Join(step, " "), out)
					}
					// There is no systemd to talk to, so nothing is installed. The file would say it is.
					if before != nil {
						_ = writeFile(file, before)
					} else {
						_ = os.Remove(file)
					}
					return fmt.Errorf("systemctl --user daemon-reload failed: %s. A service of yours needs a login session of yours (a desktop or ssh, not sudo or su). Nothing was installed", out)
				}
			}
		}
		a.done("AIPM is installed as a background service and starts at every login.\n")
		fmt.Fprintf(a.Stdout, "  address      %s\n  definition   %s\n  data         %s\n  audit logs   %s\n  output       %s\n",
			st.ref(url), file, spec.dataDir, spec.logsDir, spec.output())
		if cfg.PublicURL != "" {
			fmt.Fprintf(a.Stdout, "  public       %s\n", st.ref(cfg.PublicURL))
		}
		const another = "If another aipm server is using the address, stop it; the service keeps retrying."
		if version, ok := a.healthy(url); !ok {
			fmt.Fprintln(a.Stdout, st.warn("  The server is not answering yet. "+another))
		} else if fmt.Fprintln(a.Stdout, st.ok("  The server is answering, version "+version+".")); version != a.Version {
			fmt.Fprintln(a.Stdout, st.warn("  This command is "+a.Version+", so that is not the server it has just started. "+another))
		}
		if goos == "linux" {
			fmt.Fprintln(a.Stdout, st.prose("Linux stops it when your last login on this machine ends. To keep it running, run `loginctl enable-linger` once."))
		}
		fmt.Fprintln(a.Stdout, st.prose("Remove it with: aipm service uninstall"))
		return nil

	case "uninstall":
		if goos == "darwin" {
			_, _ = a.runCommand("launchctl", "bootout", domain+"/"+serviceLabel)
		} else {
			_, _ = a.runCommand("systemctl", "--user", "disable", "--now", serviceUnit)
		}
		if err := os.Remove(file); err != nil && !os.IsNotExist(err) {
			return err
		}
		a.done("The background service is removed. Your data in %s is untouched.\n", spec.dataDir)
		return nil

	case "status":
		if _, err := os.Stat(file); err != nil {
			fmt.Fprintln(a.Stdout, st.warn("The background service is not installed.")+st.prose(" Install it with: aipm service install"))
			return exitError(1)
		}
		fmt.Fprintf(a.Stdout, "The background service is installed: %s\n", file)
		if version, ok := a.healthy(url); ok && version == a.Version {
			fmt.Fprintf(a.Stdout, "%s, version %s, %s\n", st.ok("The server is answering at "+url), version, a.compared(version))
		} else if ok {
			fmt.Fprintf(a.Stdout, "%s, version %s, %s (%s)\n", st.ok("The server is answering at "+url), version, a.compared(version), a.Version)
			restart := "systemctl --user restart " + strings.TrimSuffix(serviceUnit, ".service")
			if goos == "darwin" {
				restart = "launchctl kickstart -k " + domain + "/" + serviceLabel
			}
			fmt.Fprintln(a.Stdout, st.prose("If you have just updated aipm, restart the service with:")+" "+st.command(restart))
		} else {
			fmt.Fprintln(a.Stdout, st.warn("The server is not answering at "+url))
		}
		return nil
	}
	return usageError(serviceUsage)
}

// healthy waits briefly for the server to answer, and says which version it is.
func (a *app) healthy(url string) (version string, ok bool) {
	wait := a.HealthWait
	if wait == 0 {
		wait = 5 * time.Second
	}
	hc := &http.Client{Timeout: time.Second}
	if strings.HasPrefix(url, "https://") {
		// Only asks whether the server answers, and sends no credentials: the certificate need
		// not name 127.0.0.1 for that.
		t := http.DefaultTransport.(*http.Transport).Clone()
		t.TLSClientConfig = &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}
		hc.Transport = t
	}
	c := client.Client{Base: url, HTTP: hc}
	deadline := time.Now().Add(wait)
	for {
		var health gen.Health
		if c.Do(context.Background(), "GET", "/api/v1/health", nil, &health) == nil {
			return health.Version, true
		}
		if time.Now().After(deadline) {
			return "", false
		}
		time.Sleep(wait / 10)
	}
}

// goos is the system this runs on, as Go names it.
func (a *app) goos() string {
	if a.GOOS != "" {
		return a.GOOS
	}
	return runtime.GOOS
}
