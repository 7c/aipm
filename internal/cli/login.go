package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/client"
)

// Signing in the first browser: `aipm login`, on the server's own machine.
//
// Whoever can read the server's data directory is the human's equal already, so the command
// takes the admin token from there and has the server make a link that signs one browser in,
// once. That spares the human from copying the token itself to a phone.

const loginUsage = "aipm login [--json] [--data DIR]   (on the server: prints a link that signs one browser in, once)"

// loginBase is the server on this machine. AIPM_URL may say that it listens on another port,
// but never that it is somewhere else.
func loginBase(aipmURL string) string {
	if base, err := cleanURL(aipmURL); err == nil && isLoopbackHost(hostOf(base)) {
		return base
	}
	return DefaultURL
}

// savedElsewhere is the server saved by `aipm connect` when base leads to it, also by
// another name for this machine: through an SSH tunnel a server elsewhere has a loopback
// address. The admin token of this machine is nothing for it.
func savedElsewhere(home, base string) (string, bool) {
	rc, ok := loadRemote(home)
	if home == "" || !ok {
		return "", false
	}
	x, errX := url.Parse(rc.URL)
	y, errY := url.Parse(base)
	tunnel := errX == nil && errY == nil && isLoopbackHost(x.Hostname()) && isLoopbackHost(y.Hostname()) && x.Port() == y.Port()
	return rc.URL, tunnel || sameServer(rc.URL, base)
}

// adminTokenIn reads the admin token of the server that runs on this machine, without making
// one.
func adminTokenIn(dataDir string) string {
	raw, err := os.ReadFile(filepath.Join(dataDir, "token"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

// plainWord is text a shell takes as one word as it stands.
var plainWord = regexp.MustCompile(`^[A-Za-z0-9_./+:@%,=-]+$`)

// shellWord writes text so that a shell takes it as one word.
func shellWord(text string) string {
	if plainWord.MatchString(text) {
		return text
	}
	return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'"
}

// loginCommand is what to type on this machine for a server started with addr and dataDir,
// in any shell. The directory is always named: a server cannot know the home directory, or
// the AIPM_HOME, of whoever reads the line. Where "aipm" alone finds nothing, as with a server
// run from its checkout, the line names the binary.
// Plain HTTP on loopback always answers, also with TLS on (listen.go).
func (a *app) loginCommand(addr, dataDir string) string {
	if !filepath.IsAbs(dataDir) {
		dataDir = filepath.Join(a.Cwd, dataDir)
	}
	lookPath := a.LookPath
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	program := "aipm"
	if _, err := lookPath(program); err != nil {
		if exe, err := a.executable(); err == nil {
			program = shellWord(exe)
		}
	}
	cmd := program + " login --data " + shellWord(dataDir)
	host, port, _ := net.SplitHostPort(addr)
	if !isLoopbackHost(host) {
		host = "127.0.0.1"
	}
	if base := "http://" + net.JoinHostPort(host, port); base != DefaultURL {
		cmd = "AIPM_URL=" + base + " " + cmd
	}
	return cmd
}

func (a *app) cmdLogin(args []string) error {
	flags, pos := parse(args, "data")
	if len(pos) > 0 {
		return usageError(fmt.Sprintf("%s\n       to link this machine to a server elsewhere: aipm connect %s", loginUsage, pos[0]))
	}
	base, dir := loginBase(a.Getenv("AIPM_URL")), a.home(flags)
	const rightPlace = "aipm login runs on the server, as the user AIPM runs as; to link this machine to a server: aipm connect <address>"
	if saved, yes := savedElsewhere(homeFromEnv(a.Getenv), base); yes {
		return fmt.Errorf("%s\nThis machine is linked to %s already, and its own admin token is not sent there. "+
			"If that server does run here, undo the link first: aipm disconnect", rightPlace, saved)
	}
	admin := adminTokenIn(dir)
	if admin == "" {
		return fmt.Errorf("%s\nNo admin token can be read in %s. If the server keeps its data elsewhere, say where with --data", rightPlace, dir)
	}
	hc := a.httpc(callTimeout)
	hc.CheckRedirect = noRedirects
	// Something else may use the port: the admin token goes to an AIPM server only.
	if to, err := askHealth(hc, base); err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			return fmt.Errorf("%s\nNo AIPM server answers at %s (%w). Start it with `aipm serve`, "+
				"or name its port: AIPM_URL=http://127.0.0.1:PORT aipm login", rightPlace, base, ue.Err)
		}
		return err
	} else if to != nil {
		return fmt.Errorf("%s leads on to %s instead of answering", base, to)
	}
	ctx := context.Background()
	c := client.Client{Base: base, Via: "cli", HTTP: hc}
	var me gen.Me
	if err := c.Do(ctx, "GET", "/api/v1/me", nil, &me); err != nil {
		return err
	}
	if !me.AuthRequired {
		return fmt.Errorf("this server asks for no credentials, so nobody needs to sign in. Open %s", base)
	}
	c.Token = admin
	var link gen.LoginLink
	if err := c.Do(ctx, "POST", "/api/v1/login-links", nil, &link); err != nil {
		var refusal *client.APIError
		if errors.As(err, &refusal) {
			switch refusal.Status {
			case http.StatusUnauthorized, http.StatusForbidden:
				return fmt.Errorf("the server at %s does not accept the admin token in %s. Name the data directory it runs with: aipm login --data DIR", base, dir)
			case http.StatusNotFound:
				return fmt.Errorf("the server at %s is an older version without sign-in links. Restart it with this version, or sign in with the admin token in %s",
					base, filepath.Join(dir, "token"))
			}
		}
		return err
	}
	if first(flags, "json") != "" {
		return json.NewEncoder(a.Stdout).Encode(link)
	}
	a.showLoginLink(link)
	return nil
}

func (a *app) showLoginLink(link gen.LoginLink) {
	st, started := a.look(), false
	left := time.Duration(link.ExpiresIn) * time.Second
	st.section(a.Stdout, "SIGN A BROWSER IN", &started)
	fmt.Fprintf(a.Stdout, "  Open this link in the browser you want to use AIPM in:\n\n  %s\n\n", st.ref(link.Url))
	fmt.Fprintf(a.Stdout, "  It works once, until %s (%s). Whoever opens it acts as you, so keep it to yourself.\n",
		time.Now().Add(left).Format("15:04"), untilText(left))
	u, err := url.Parse(link.Url)
	if err != nil || !isLoopbackHost(u.Hostname()) {
		return
	}
	st.section(a.Stdout, "FROM ANOTHER DEVICE", &started)
	fmt.Fprintf(a.Stdout, "  This link opens on this machine only. Elsewhere, put the address you reach AIPM by in place of\n  %s\n", st.ref(u.Scheme+"://"+u.Host))
	fmt.Fprintln(a.Stdout, "  To get the right link at once, start the server with --public-url https://<address> (or AIPM_PUBLIC_URL).")
}
