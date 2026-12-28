package driver

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"embed"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/crypto/ssh"
)

// SSH makes users on Linux servers. Each access gets one of its own, with a key that the server
// itself stops taking when the time is up, so nobody shares a login and an end is an end.
type SSH struct{}

func (SSH) Kind() string    { return "ssh" }
func (SSH) Title() string   { return "Linux server (SSH)" }
func (SSH) Example() string { return "web1.example.com" }

func (SSH) LoginFields() []Field {
	return []Field{
		{Name: "user", Title: "Admin user", Help: "root when you leave this empty, or a user that may do everything with sudo without a password"},
		{Name: "host_key", Title: "Host key of the server", Help: "Its SHA-256 fingerprint. Leave it empty the first time: the vault then connects to nothing and says which one it was shown"},
	}
}

func (SSH) RightsFields() []Field {
	return []Field{
		{Name: "groups", Title: "Groups", Help: "Groups of the server that the user is put into, with commas in between, such as: adm, www-data"},
		{Name: "become", Title: "May act as", Help: "Users whose rights it gets with sudo, with commas in between, such as: deploy"},
		{Name: "commands", Title: "Commands as root", Long: true,
			Help: "One in a line, with its whole path and all arguments, such as: /usr/bin/systemctl restart nginx. Nothing that opens a shell, an editor or a pager"},
	}
}

func (d SSH) CeilingFields() []Field {
	out := d.RightsFields()
	out[0].Help = "Those that a package may use, with commas in between. Whoever is in docker, lxd, sudo or wheel is as good as root"
	out[1].Help = "Those that a package may use, with commas in between. root means everything"
	out[2].Help = "Those that a package may use, one in a line, exactly as they are to be run"
	return out
}

func (SSH) Address(a string) (string, error) {
	return hostPort(a, "22", "web1.example.com or web1.example.com:2222")
}

var (
	unixName   = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
	sshAccount = accountOf // both allow 32 characters
	// A command of sudo's rules, without anything that has a meaning there.
	sshCommand = regexp.MustCompile(`^/[A-Za-z0-9_./+-]+( [A-Za-z0-9_./:=,@%+-]+)*$`)
)

// asRootGroups are groups whose members can become root.
var asRootGroups = []string{"root", "sudo", "wheel", "admin", "docker", "lxd", "incus", "incus-admin", "libvirt", "disk", "shadow"}

func unixNames(list, what string) ([]string, error) {
	var out []string
	for _, name := range strings.Split(list, ",") {
		name = strings.TrimSpace(name)
		if name == "" || slices.Contains(out, name) {
			continue
		}
		if !unixName.MatchString(name) || strings.HasPrefix(name, Prefix) {
			return nil, fmt.Errorf("%q cannot be the name of a %s", name, what)
		}
		out = append(out, name)
	}
	return out, nil
}

func sshCommands(text string) ([]string, error) {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || slices.Contains(out, line) {
			continue
		}
		if len(line) > 500 || !sshCommand.MatchString(line) {
			return nil, fmt.Errorf("%q cannot be allowed as a command: it needs its whole path, such as /usr/bin/systemctl restart nginx, one space between its parts, and none of the characters that a shell or sudo reads in a way of its own", OneLine(line))
		}
		out = append(out, line)
	}
	return out, nil
}

func (d SSH) Rights(v Values) (Values, error) {
	in, err := Fill(d.RightsFields(), v)
	if err != nil {
		return nil, err
	}
	out := Values{}
	put := func(name, between string, list []string, err2 error) {
		if err = errors.Join(err, err2); len(list) > 0 {
			out[name] = strings.Join(list, between)
		}
	}
	groups, err1 := unixNames(in["groups"], "group")
	put("groups", ", ", groups, err1)
	become, err2 := unixNames(in["become"], "user")
	put("become", ", ", become, err2)
	commands, err3 := sshCommands(in["commands"])
	put("commands", "\n", commands, err3)
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (d SSH) Ceiling(v Values) (Values, error) { return d.Rights(v) }

// parts are the entries of one right.
func parts(v Values, name string) []string {
	if v[name] == "" {
		return nil
	}
	if name == "commands" {
		return strings.Split(v[name], "\n")
	}
	return strings.Split(v[name], ", ")
}

func (SSH) Within(rights, ceiling Values) error {
	for name, what := range map[string]string{"groups": "the group", "become": "acting as", "commands": "the command"} {
		for _, one := range parts(rights, name) {
			if !slices.Contains(parts(ceiling, name), one) {
				return fmt.Errorf("%s %s is not allowed there", what, one)
			}
		}
	}
	return nil
}

func listed(all []string) string {
	if n := len(all); n > 1 {
		return strings.Join(all[:n-1], ", ") + " and " + all[n-1]
	}
	return strings.Join(all, "")
}

func (SSH) Gives(v Values) []string {
	groups, become, commands := parts(v, "groups"), parts(v, "become"), parts(v, "commands")
	first := "A user of its own"
	switch len(groups) {
	case 0:
		if len(become)+len(commands) == 0 {
			first += ", without special rights"
		}
	case 1:
		first += ", in the group " + groups[0]
	default:
		first += ", in the groups " + listed(groups)
	}
	out := []string{first}
	for _, g := range groups {
		if slices.Contains(asRootGroups, g) {
			out = append(out, g+" is as good as root")
		}
	}
	if slices.Contains(become, "root") {
		out = append(out, "Everything, as root. It could leave a way back in that nobody notices")
	} else if len(become) > 0 {
		out = append(out, "Everything that "+listed(become)+" may do")
	}
	if len(commands) > 0 {
		out = append(out, "As root it may run exactly: "+strings.Join(commands, "; "))
	}
	return out
}

/* ---- who is who ---- */

// Key is the vault's own key for one server, made from what only the vault has. The line lets it in.
func (SSH) NewPassword(Values) (Values, error)          { return nil, ErrNoPassword }
func (SSH) Renew(context.Context, Target, Values) error { return ErrNoPassword }

func (SSH) Key(seed []byte) (Values, string) {
	key := ed25519.NewKeyFromSeed(seed)
	public, err := ssh.NewPublicKey(key.Public())
	if err != nil {
		return nil, ""
	}
	return Values{"key": base64.StdEncoding.EncodeToString(seed)}, "restrict " + publicLine(public) + " aipm-vault"
}

func publicLine(k ssh.PublicKey) string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k)))
}

var sshPrint = regexp.MustCompile(`(?:^|\s)(SHA256:[A-Za-z0-9+/]{43})(?:=?$|=?\s)`)

// knownHost is the fingerprint in what was entered: itself, a line of ssh-keygen -l, or a key.
func knownHost(text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", nil
	}
	if m := sshPrint.FindStringSubmatch(text); m != nil {
		return m[1], nil
	}
	if key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(text)); err == nil {
		return ssh.FingerprintSHA256(key), nil
	}
	return "", errors.New("the host key is neither a fingerprint, such as SHA256:…, nor a key, such as ssh-ed25519 AAAA…")
}

func (d SSH) Login(v Values) (Values, error) {
	out, err := Fill(d.LoginFields(), v)
	if err != nil {
		return nil, err
	}
	if out["user"] == "" {
		out["user"] = "root"
	}
	if !unixName.MatchString(out["user"]) || strings.HasPrefix(out["user"], Prefix) {
		return nil, fmt.Errorf("%q cannot be the admin user", OneLine(out["user"]))
	}
	_, err = knownHost(out["host_key"])
	return out, err
}

func (SSH) Connects(v Values) string {
	print, err := knownHost(v["host_key"])
	if err != nil || print == "" {
		return "Not usable: its host key is not known"
	}
	return "The vault signs in as " + v["user"] + " with a key of its own, and only at the server with the host key " + print
}

/* ---- on the server ---- */

//go:embed ssh/*.sh
var sshScripts embed.FS

// quote makes one word for a shell of any text.
func quote(text string) string { return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'" }

func script(name string, set ...string) string {
	var b strings.Builder
	for i := 0; i < len(set); i += 2 {
		b.WriteString(set[i] + "=" + quote(set[i+1]) + "\n")
	}
	for _, part := range []string{"head", name} {
		text, _ := sshScripts.ReadFile("ssh/" + part + ".sh")
		b.Write(text)
	}
	return b.String()
}

// sshDial connects as a user, after it has seen that the server is the right one. It returns the
// server's key too.
func sshDial(ctx context.Context, address, user string, key ed25519.PrivateKey, known string) (*ssh.Client, ssh.PublicKey, error) {
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		return nil, nil, err
	}
	var shown ssh.PublicKey
	var stranger error
	config := &ssh.ClientConfig{
		User: user, Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)}, ClientVersion: "SSH-2.0-AIPM-Vault",
		HostKeyAlgorithms: []string{ssh.KeyAlgoED25519, ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521, ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256},
		HostKeyCallback: func(_ string, _ net.Addr, k ssh.PublicKey) error {
			shown = k
			if print := ssh.FingerprintSHA256(k); print != known {
				why := "you have not entered its host key yet"
				if known != "" {
					why = "its host key is another one than you entered"
				}
				stranger = fmt.Errorf("the server is not known to be the right one: %s. It showed the %s key %s . Compare that at the server itself, with: ssh-keygen -lf /etc/ssh/ssh_host_%s_key.pub . Only if it is the same, enter it as the host key", why, keyKind(k), print, keyKind(k))
			}
			return stranger
		},
	}
	for try := 1; ; try++ {
		conn, err := dialBounded(ctx, "tcp", address)
		if err != nil {
			return nil, nil, err
		}
		if end, ok := ctx.Deadline(); ok {
			_ = conn.SetDeadline(end)
		}
		c, chans, reqs, err := ssh.NewClientConn(conn, address, config)
		if err == nil {
			return ssh.NewClient(c, chans, reqs), shown, nil
		}
		conn.Close()
		switch {
		case stranger != nil:
			return nil, nil, stranger
		case shown != nil && strings.Contains(err.Error(), "unable to authenticate"):
			return nil, nil, errNotLetIn
		case shown != nil || !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET):
			return nil, nil, err
		case try == 6:
			return nil, nil, fmt.Errorf("the server hangs up before it says who it is. That is what it does while too many others are at its door who do not sign in (MaxStartups in its sshd_config), or when it does not want this address: %w", err)
		}
		select { // some it lets in all the same, by chance
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
}

var errNotLetIn = errors.New("the server does not let this key in")

func keyKind(k ssh.PublicKey) string {
	switch t := k.Type(); {
	case t == ssh.KeyAlgoED25519:
		return "ed25519"
	case strings.HasPrefix(t, "ecdsa"):
		return "ecdsa"
	default:
		return "rsa"
	}
}

// admin connects as the admin user.
func (d SSH) admin(ctx context.Context, t Target) (*ssh.Client, ssh.PublicKey, error) {
	seed, err := base64.StdEncoding.DecodeString(t.Login["key"])
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, nil, errors.New("the vault has no key for this server")
	}
	known, err := knownHost(t.Login["host_key"])
	if err != nil {
		return nil, nil, err
	}
	c, shown, err := sshDial(ctx, t.Address, t.Login["user"], ed25519.NewKeyFromSeed(seed), known)
	if errors.Is(err, errNotLetIn) {
		_, line := d.Key(seed)
		err = fmt.Errorf("the server does not let the vault in as %s yet. Add this line to ~%s/.ssh/authorized_keys there: %s", t.Login["user"], t.Login["user"], line)
	}
	return c, shown, err
}

// run runs a script as root and returns what it says, line by line.
func (d SSH) run(ctx context.Context, c *ssh.Client, user, text string) ([]string, error) {
	command := "sh -s"
	if user != "root" {
		command = "sudo -n sh -s"
	}
	said, complained, err := sshRun(c, command, text)
	if err != nil {
		var ended *ssh.ExitError
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case !errors.As(err, &ended):
			return nil, err
		case complained == "":
			return nil, errors.New("the server refused it without saying why")
		}
		return nil, errors.New("the server says: " + complained)
	}
	var out []string
	for _, line := range strings.Split(said, "\n") {
		if line, ok := strings.CutPrefix(line, "aipm: "); ok { // a login shell may talk too
			out = append(out, line)
		}
	}
	return out, nil
}

// sshRun runs one command. What it says is bounded, and what it complains about is made one line.
func sshRun(c *ssh.Client, command, input string) (said, complained string, err error) {
	s, err := c.NewSession()
	if err != nil {
		return "", "", err
	}
	defer s.Close()
	out, bad := &limited{left: 1 << 20}, &limited{left: 1 << 20}
	stdout, err := s.StdoutPipe()
	if err != nil {
		return "", "", err
	}
	stderr, err := s.StderrPipe()
	if err != nil {
		return "", "", err
	}
	s.Stdin = strings.NewReader(input)
	if err := s.Start(command); err != nil {
		return "", "", err
	}
	copied := make(chan error, 2)
	for from, to := range map[io.Reader]*limited{stdout: out, stderr: bad} {
		go func() {
			_, err := io.Copy(to, from)
			if err != nil {
				c.Close() // it would go on, and nobody listens
			}
			copied <- err
		}()
	}
	if err := errors.Join(<-copied, <-copied); err != nil && (out.left < 0 || bad.left < 0) {
		return "", "", errors.New("the server sent more than it can have to say")
	}
	err = s.Wait()
	complained = OneLine(string(bytes.TrimSpace(bad.Bytes())))
	if len(complained) > 300 {
		complained = strings.ToValidUTF8(complained[:300], "") + "…"
	}
	return string(out.Bytes()), complained, err
}

func did(lines []string, err error, what string) error {
	if err == nil && !slices.Contains(lines, what) {
		err = errors.New("the server did not say that it is done")
	}
	return err
}

func (d SSH) do(ctx context.Context, t Target, name, want string, set ...string) ([]string, error) {
	c, _, err := d.admin(ctx, t)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	lines, err := d.run(ctx, c, t.Login["user"], script(name, set...))
	return lines, did(lines, err, want)
}

func (d SSH) Check(ctx context.Context, t Target) error {
	_, err := d.do(ctx, t, "check", "ready")
	return err
}

// sudoRules is what sudo reads about one user.
func sudoRules(account string, rights Values) string {
	var out []string
	if become := parts(rights, "become"); slices.Contains(become, "root") {
		out = append(out, account+" ALL=(ALL:ALL) NOPASSWD: ALL")
	} else if len(become) > 0 {
		out = append(out, account+" ALL=("+strings.Join(become, ",")+") NOPASSWD: ALL")
	}
	for _, command := range parts(rights, "commands") {
		path, arguments, some := strings.Cut(command, " ")
		if !some {
			arguments = `""` // none at all: without this sudo would take any
		}
		out = append(out, account+" ALL=(root) NOPASSWD: "+path+" "+strings.NewReplacer(":", `\:`, "=", `\=`, ",", `\,`).Replace(arguments))
	}
	return strings.Join(out, "\n")
}

func (d SSH) Create(ctx context.Context, t Target, account string, rights Values, until time.Time) (Values, error) {
	if err := ours(account); err != nil {
		return nil, err
	}
	rights, err := d.Rights(rights)
	if err != nil {
		return nil, err
	}
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	key, err := ssh.NewPublicKey(public)
	if err != nil {
		return nil, err
	}
	c, server, err := d.admin(ctx, t)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	latest, err := latestThere(ctx, c)
	if err != nil {
		return nil, err
	}
	lines, err := d.run(ctx, c, t.Login["user"], script("make", "user", account, "until", strconv.FormatInt(until.Unix(), 10), "latest", strconv.FormatInt(latest, 10),
		"groups", strings.Join(parts(rights, "groups"), " "), "others", strings.Join(parts(rights, "become"), " "),
		"rules", sudoRules(account, rights), "key", publicLine(key)+" "+account))
	if err := did(lines, err, "made"); err != nil {
		return nil, err
	}
	// Whether it gets in is up to more than the vault has written.
	own, _, err := sshDial(ctx, t.Address, account, private, ssh.FingerprintSHA256(server))
	if err != nil {
		if errors.Is(err, errNotLetIn) {
			err = errors.New("the server does not let the new user in. Its sshd may allow only some users or groups (AllowUsers, AllowGroups), or be older than OpenSSH 7.7")
		}
		return nil, err
	}
	defer own.Close()
	if sudoRules(account, rights) != "" {
		// What it starts as somebody else has another number. Only this one tells later whose it was.
		said, _, err := sshRun(own, `echo "$(cat /proc/self/loginuid) $(id -u)"`, "")
		if by, number, _ := strings.Cut(strings.TrimSpace(said), " "); err != nil || by == "" || by != number {
			return nil, errors.New("the server does not remember who signed in, so nobody could find and stop what the user starts as somebody else. Its sshd needs UsePAM yes, and pam_loginuid in /etc/pam.d/sshd")
		}
	}
	block, err := ssh.MarshalPrivateKey(private, account)
	if err != nil {
		return nil, err
	}
	host, port, _ := net.SplitHostPort(t.Address)
	return Values{"host": host, "port": port, "user": account, "key": string(pem.EncodeToMemory(block)), "host_key": publicLine(server)}, nil
}

// latestThere is when the vault gives up, by the clock of the server.
func latestThere(ctx context.Context, c *ssh.Client) (int64, error) {
	said, _, err := sshRun(c, "date +%s", "")
	if err != nil {
		return 0, err
	}
	now, err := strconv.ParseInt(strings.TrimSpace(said), 10, 64)
	if err != nil {
		return 0, errors.New("the server does not say what time it is there")
	}
	left := time.Minute
	if end, ok := ctx.Deadline(); ok {
		left = time.Until(end)
	}
	return now + int64(left/time.Second), nil
}

func (d SSH) End(ctx context.Context, t Target, account string, _ Values) error {
	if err := ours(account); err != nil {
		return err
	}
	_, err := d.do(ctx, t, "end", "gone", "user", account)
	return err
}

func (d SSH) List(ctx context.Context, t Target) ([]Account, error) {
	lines, err := d.do(ctx, t, "list", "listed")
	if err != nil {
		return nil, err
	}
	var out []Account
	for _, line := range lines {
		name, open, _ := strings.Cut(line, " ")
		if sshAccount.MatchString(name) {
			n, _ := strconv.Atoi(open)
			out = append(out, Account{Name: name, Connections: max(n, 0)})
		}
	}
	return out, nil
}
