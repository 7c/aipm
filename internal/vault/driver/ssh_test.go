package driver

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestAddressesOfServers(t *testing.T) {
	for in, want := range map[string]string{"web1.example.com": "web1.example.com:22", " 192.0.2.7:2222 ": "192.0.2.7:2222", "2001:db8::7": "[2001:db8::7]:22"} {
		if got, err := (SSH{}).Address(in); err != nil || got != want {
			t.Errorf("%q: %q %v, want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "root@web1.example.com", "ssh://web1.example.com", "web1 -oProxyCommand=x", "-oProxyCommand=x", "web1:0"} {
		if got, err := (SSH{}).Address(in); err == nil {
			t.Errorf("%q is taken as %q", in, got)
		}
	}
}

func TestRightsOnAServer(t *testing.T) {
	d := SSH{}
	got, err := d.Rights(Values{"groups": " adm , www-data,adm ", "become": "deploy", "commands": " /usr/bin/systemctl restart nginx \n\n/usr/bin/id\n"})
	if err != nil || got["groups"] != "adm, www-data" || got["become"] != "deploy" || got["commands"] != "/usr/bin/systemctl restart nginx\n/usr/bin/id" {
		t.Fatalf("%v %v", got, err)
	}
	if got, err := d.Rights(nil); err != nil || len(got) != 0 {
		t.Errorf("a user without special rights: %v %v", got, err)
	}
	for name, in := range map[string]Values{
		"a group with an option":      {"groups": "-G root"},
		"a quote":                     {"groups": "adm'; id"},
		"a user of the vault":         {"become": "aipm_web_shop_abcdefgh"},
		"everybody":                   {"become": "ALL"},
		"a number for a user":         {"become": "#0"},
		"a command without its place": {"commands": "systemctl restart nginx"},
		"any argument":                {"commands": "/usr/bin/tail *"},
		"a rule of its own":           {"commands": "/usr/bin/id, ALL"},
		"a pipe":                      {"commands": "/usr/bin/id | sh"},
		"a second line in a command":  {"commands": "/usr/bin/id\r%x ALL=ALL"},
		"a backslash":                 {"commands": `/usr/bin/id \`},
		"something else":              {"key": "x"},
	} {
		if got, err := d.Rights(in); err == nil {
			t.Errorf("%s: taken as %v", name, got)
		}
	}
}

func TestTheCeilingOnAServer(t *testing.T) {
	d := SSH{}
	ceiling, err := d.Ceiling(Values{"groups": "adm, www-data", "become": "deploy", "commands": "/usr/bin/systemctl restart nginx"})
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		rights Values
		within bool
	}{
		"nothing special":               {nil, true},
		"some of it":                    {Values{"groups": "adm"}, true},
		"all of it":                     {ceiling, true},
		"another group":                 {Values{"groups": "adm, docker"}, false},
		"another user":                  {Values{"become": "root"}, false},
		"another command":               {Values{"commands": "/usr/bin/systemctl restart ssh"}, false},
		"the same with any argument":    {Values{"commands": "/usr/bin/systemctl"}, false},
		"the beginning of what may be ": {Values{"commands": "/usr/bin/systemctl restart"}, false},
	} {
		rights, err := d.Rights(c.rights)
		if err != nil {
			t.Fatal(name, err)
		}
		if err := d.Within(rights, ceiling); (err == nil) != c.within {
			t.Errorf("%s: %v", name, err)
		}
	}
	if d.Within(Values{"groups": "adm"}, Values{}) == nil {
		t.Error("an empty ceiling allows a group")
	}
}

func TestWhatRightsOnAServerGive(t *testing.T) {
	for want, v := range map[string]Values{
		"A user of its own, without special rights":                             nil,
		"A user of its own, in the group adm":                                   {"groups": "adm"},
		"in the groups adm and docker; docker is as good as root":               {"groups": "adm, docker"},
		"Everything that deploy may do":                                         {"become": "deploy"},
		"Everything, as root. It could leave a way back in that nobody notices": {"become": "root"},
		"As root it may run exactly: /usr/bin/systemctl restart nginx":          {"commands": "/usr/bin/systemctl restart nginx"},
	} {
		if got := strings.Join(SSH{}.Gives(v), "; "); !strings.Contains(got, want) {
			t.Errorf("%v gives %q, want %q in it", v, got, want)
		}
	}
}

// Nobody types a key in: the vault has one of its own for each server, always the same.
func TestTheVaultsOwnKeyForAServer(t *testing.T) {
	seed := func(b byte) []byte { return slices.Repeat([]byte{b}, 32) }
	login, line := SSH{}.Key(seed(1))
	if len(login) != 1 || login["key"] == "" || !strings.HasPrefix(line, "restrict ssh-ed25519 AAAA") || !strings.HasSuffix(line, " aipm-vault") {
		t.Fatalf("%d parts, %q", len(login), line)
	}
	if _, again := (SSH{}).Key(seed(1)); again != line {
		t.Error("the same server gets another key")
	}
	if _, other := (SSH{}).Key(seed(2)); other == line {
		t.Error("two servers have the same key")
	}
	if strings.Contains(line, login["key"]) {
		t.Error("the line has the secret in it")
	}
	if login, line := (MySQL{}).Key(seed(1)); login != nil || line != "" {
		t.Error("a password of MySQL is typed in")
	}
	if _, err := (SSH{}).Login(Values{"key": "x"}); err == nil {
		t.Error("a key can be typed in")
	}
}

func TestTheAdminLoginOfAServer(t *testing.T) {
	_, key := hostKey(t)
	print := ssh.FingerprintSHA256(key)
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
	for _, text := range []string{print, "256 " + print + " root@web1 (ED25519)", line, line + " root@web1", "web1.example.com " + line} {
		if got, err := (SSH{}).Login(Values{"host_key": text}); err != nil || got["user"] != "root" {
			t.Errorf("%q: %v %v", text, got, err)
		} else if says := (SSH{}).Connects(got); !strings.Contains(says, print) || !strings.Contains(says, "as root") {
			t.Errorf("%q: the owner reads %q", text, says)
		}
	}
	for name, v := range map[string]Values{"no host key": {"host_key": "web1"}, "an old fingerprint": {"host_key": "MD5:16:27:ac:a5:76:28:2d:36:63:1b:56:4d:eb:df:a6:48"}, "an option as user": {"user": "-l root"}, "a user of the vault": {"user": "aipm_x"}} {
		if _, err := (SSH{}).Login(v); err == nil {
			t.Errorf("%s is taken", name)
		}
	}
}

/* ---- a server in the wrong hands ---- */

func hostKey(t *testing.T) (ssh.Signer, ssh.PublicKey) {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	return s, s.PublicKey()
}

// sshServer is a server that notes who wants to sign in, and answers each command as it is told.
type sshServer struct {
	address string
	key     ssh.PublicKey
	mu      sync.Mutex
	tried   []string
	inputs  []string
}

func (s *sshServer) seen() ([]string, []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.tried), slices.Clone(s.inputs)
}

// settingsOf makes empty settings of the kind that a server takes.
func settingsOf[Settings any](func(net.Conn, *Settings) (*ssh.ServerConn, <-chan ssh.NewChannel, <-chan *ssh.Request, error)) *Settings {
	return new(Settings)
}

func serveSSH(t *testing.T, letIn bool, answer func(script string, out ssh.Channel) (exit uint32)) *sshServer {
	t.Helper()
	signer, public := hostKey(t)
	s := &sshServer{key: public}
	config := settingsOf(ssh.NewServerConn)
	config.PublicKeyCallback = func(c ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.tried = append(s.tried, c.User()+" "+ssh.FingerprintSHA256(key))
		if !letIn {
			return nil, errors.New("no")
		}
		return nil, nil
	}
	config.AddHostKey(signer)
	s.address = listen(t, func(c net.Conn) {
		_, chans, reqs, err := ssh.NewServerConn(c, config)
		if err != nil {
			return
		}
		go ssh.DiscardRequests(reqs)
		for ch := range chans {
			channel, requests, err := ch.Accept()
			if err != nil {
				return
			}
			for r := range requests {
				_ = r.Reply(r.Type == "exec", nil)
				if r.Type == "exec" {
					in, _ := io.ReadAll(channel)
					s.mu.Lock()
					s.inputs = append(s.inputs, string(in))
					s.mu.Unlock()
					exit := answer(string(in), channel)
					_, _ = channel.SendRequest("exit-status", false, ssh.Marshal(struct{ N uint32 }{exit}))
					channel.Close()
				}
			}
		}
	})
	return s
}

func (s *sshServer) target(login Values) Target {
	own, _ := SSH{}.Key(slices.Repeat([]byte{7}, 32))
	out := Values{"user": "root", "key": own["key"]}
	for k, v := range login {
		out[k] = v
	}
	return Target{Address: s.address, Login: out}
}

func ready(string, ssh.Channel) uint32 { return 0 }

func TestAServerThatIsNotKnownIsToldNothing(t *testing.T) {
	_, other := hostKey(t)
	for name, known := range map[string]string{"none entered": "", "another one": ssh.FingerprintSHA256(other)} {
		s := serveSSH(t, true, ready)
		err := apart(SSH{}).Check(bg, s.target(Values{"host_key": known}))
		if err == nil || !strings.Contains(err.Error(), ssh.FingerprintSHA256(s.key)) || !strings.Contains(err.Error(), "ssh-keygen -lf") {
			t.Errorf("%s: %v", name, err)
		}
		if tried, inputs := s.seen(); len(tried)+len(inputs) > 0 {
			t.Errorf("%s: it was told %v %v", name, tried, inputs)
		}
	}
}

func TestAServerThatDoesNotLetTheVaultIn(t *testing.T) {
	s := serveSSH(t, false, ready)
	err := apart(SSH{}).Check(bg, s.target(Values{"host_key": ssh.FingerprintSHA256(s.key)}))
	_, line := SSH{}.Key(slices.Repeat([]byte{7}, 32))
	if err == nil || !strings.Contains(err.Error(), line) || !strings.Contains(err.Error(), "authorized_keys") {
		t.Errorf("it does not say what to do: %v", err)
	}
}

// A server takes only so many connections at once of people who have not signed in yet, and hangs up on
// some of the next ones, by chance, before it says anything.
func TestAServerWithTooManyAtItsDoor(t *testing.T) {
	s := serveSSH(t, true, func(_ string, c ssh.Channel) uint32 { io.WriteString(c, "aipm: aipm_shop 2\naipm: listed\n"); return 0 })
	door := func(turnsAway int32) (Target, *atomic.Int32) {
		var n atomic.Int32
		target := s.target(Values{"host_key": ssh.FingerprintSHA256(s.key)})
		target.Address = listen(t, func(c net.Conn) {
			if n.Add(1) <= turnsAway {
				return
			}
			on, err := net.Dial("tcp", s.address)
			if err != nil {
				return
			}
			defer on.Close()
			go func() { _, _ = io.Copy(on, c); on.Close() }()
			_, _ = io.Copy(c, on)
		})
		return target, &n
	}
	target, _ := door(3)
	if got, err := apart(SSH{}).List(bg, target); err != nil || len(got) != 1 {
		t.Errorf("it gives up at once: %v %v", got, err)
	}
	target, tried := door(1000)
	if err := apart(SSH{}).End(bg, target, "aipm_shop", nil); err == nil || !strings.Contains(err.Error(), "MaxStartups") {
		t.Errorf("it does not say what is wrong: %v", err)
	}
	if n := tried.Load(); n > 10 {
		t.Errorf("it knocks %d times", n)
	}
}

func TestAHostileServer(t *testing.T) {
	for name, c := range map[string]struct {
		answer func(string, ssh.Channel) uint32
		want   string
	}{
		"says nothing":          {ready, "did not say"},
		"says something else":   {func(_ string, c ssh.Channel) uint32 { io.WriteString(c, "hello\n"); return 0 }, "did not say"},
		"says no in odd words":  {func(_ string, c ssh.Channel) uint32 { io.WriteString(c.Stderr(), "go\x1b[2J away\n"); return 1 }, "the server says: go [2J away"},
		"says no without words": {func(string, ssh.Channel) uint32 { return 3 }, "without saying why"},
		"never stops talking": {func(_ string, c ssh.Channel) uint32 {
			for b := []byte(strings.Repeat("aipm: aipm_x 1\n", 1000)); ; {
				if _, err := c.Write(b); err != nil {
					return 0
				}
			}
		}, "more than it can have to say"},
	} {
		s := serveSSH(t, true, c.answer)
		began := time.Now()
		target := s.target(Values{"host_key": ssh.FingerprintSHA256(s.key)})
		if err := apart(SSH{}).End(bg, target, "aipm_shop", nil); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: an account has ended: %v", name, err)
		}
		if took := time.Since(began); took > 15*time.Second {
			t.Errorf("%s: it took %s", name, took)
		}
	}
	s := serveSSH(t, true, func(_ string, c ssh.Channel) uint32 {
		io.WriteString(c, "noise of a login shell\naipm: aipm_shop 2\naipm: root 1\naipm: aipm_x'y 1\naipm: aipm_odd x\naipm: aipm_two 0\naipm: listed\n")
		return 0
	})
	got, err := apart(SSH{}).List(bg, s.target(Values{"host_key": ssh.FingerprintSHA256(s.key)}))
	if err != nil || !slices.Equal(got, []Account{{"aipm_shop", 2}, {"aipm_odd", 0}, {"aipm_two", 0}}) {
		t.Errorf("%v %v", got, err)
	}
}

// Whatever reaches the shell of a server is quoted, and most of it cannot even be said.
func TestWhatReachesTheShell(t *testing.T) {
	odd := `a'b"c$(id)` + "`id`\\ \n;x"
	out, err := exec.Command("sh", "-c", "x="+quote(odd)+`; printf %s "$x"`).Output()
	if err != nil || string(out) != odd {
		t.Errorf("%q %v", out, err)
	}
	s := serveSSH(t, true, ready)
	target := s.target(Values{"host_key": ssh.FingerprintSHA256(s.key)})
	for _, account := range []string{"root", "aipm_x; id", "aipm_X", "aipm_", "", "aipm_" + strings.Repeat("x", 28)} {
		if err := (SSH{}).End(bg, target, account, nil); err == nil || !strings.Contains(err.Error(), "not an account of the vault") {
			t.Errorf("%q: %v", account, err)
		}
		if _, err := (SSH{}).Create(bg, target, account, nil, time.Now().Add(time.Hour)); err == nil || !strings.Contains(err.Error(), "not an account of the vault") {
			t.Errorf("%q: %v", account, err)
		}
	}
	if tried, _ := s.seen(); len(tried) > 0 {
		t.Error("the server was asked all the same")
	}
}

/* ---- real servers ---- */

// sshServers are those that AIPM_TEST_SSH names. AIPM_TEST_SSH_KEY is a file with a key that root
// has there; scripts/test-ssh.sh makes both.
func sshServers(t *testing.T) []Target {
	t.Helper()
	list := os.Getenv("AIPM_TEST_SSH")
	if list == "" {
		t.Skip("no test server: run make test-ssh")
	}
	var out []Target
	for _, address := range strings.Split(list, ",") {
		out = append(out, Target{Address: address, Login: Values{"user": "root"}})
	}
	return out
}

// asRoot runs something on a test server with the key of these tests, not with the vault's.
func asRoot(t *testing.T, address, script string) string {
	t.Helper()
	return as(t, address, "root", os.Getenv("AIPM_TEST_SSH_KEY"), script)
}

func as(t *testing.T, address, user, key, script string) string {
	t.Helper()
	out, err := asAny(address, user, key, script)
	if err != nil {
		t.Fatalf("%s as %s: %v: %s", script, user, err, out)
	}
	return out
}

func asAny(address, user, key, script string) (string, error) {
	host, port, _ := net.SplitHostPort(address)
	out, err := exec.Command("ssh", "-i", key, "-p", port, "-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null", "-o", "LogLevel=ERROR",
		"-o", "BatchMode=yes", "-o", "IdentitiesOnly=yes", user+"@"+host, script).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func onEachServer(t *testing.T, fn func(t *testing.T, target Target)) {
	for i, target := range sshServers(t) {
		t.Run(target.Address, func(t *testing.T) {
			t.Parallel()
			own, line := SSH{}.Key(slices.Repeat([]byte{byte(i + 1)}, 32))
			target.Login["key"] = own["key"]
			asRoot(t, target.Address, "grep -qxF "+quote(line)+" ~/.ssh/authorized_keys || echo "+quote(line)+" >> ~/.ssh/authorized_keys")
			err := apart(SSH{}).Check(bg, target)
			if err == nil || !strings.Contains(err.Error(), "SHA256:") {
				t.Fatalf("a server that is not known: %v", err)
			}
			for _, word := range strings.Fields(err.Error()) {
				if strings.HasPrefix(word, "SHA256:") {
					target.Login["host_key"] = strings.TrimRight(word, ".")
				}
			}
			fn(t, target)
		})
	}
}

func seedOf(t *testing.T, target Target) []byte {
	t.Helper()
	seed, err := base64.StdEncoding.DecodeString(target.Login["key"])
	if err != nil {
		t.Fatal(err)
	}
	return seed
}

// enter writes the key of a login into a file for ssh.
func enter(t *testing.T, login Values) string {
	t.Helper()
	file := t.TempDir() + "/key"
	if err := os.WriteFile(file, []byte(login["key"]), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestAUserOnARealServer(t *testing.T) {
	onEachServer(t, func(t *testing.T, target Target) {
		d, account := apart(SSH{}), "aipm_shop_live0001"
		_ = d.End(bg, target, account, nil)
		if err := d.Check(bg, target); err != nil {
			t.Fatal(err)
		}
		rights, err := SSH{}.Rights(Values{"groups": "adm", "become": "deploy", "commands": "/usr/bin/id\n/usr/bin/head -n 1 /etc/shadow\n/usr/bin/printf a:b=c,d"})
		if err != nil {
			t.Fatal(err)
		}
		login, err := d.Create(bg, target, account, rights, time.Now().Add(2*time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		if login["user"] != account || login["host"]+":"+login["port"] != target.Address || !strings.HasPrefix(login["host_key"], "ssh-ed25519 AAAA") || len(login) != 5 {
			t.Errorf("the login has %d parts, for %s at %s:%s, %s", len(login), login["user"], login["host"], login["port"], login["host_key"])
		}
		key := enter(t, login)
		for script, want := range map[string]string{
			"id -un":                     account,
			"id -nG":                     account + " adm",
			"sudo -n -u deploy id -un":   "deploy",
			"sudo -n id | cut -c1-5":     "uid=0",
			"sudo -n printf a:b=c,d":     "a:b=c,d",
			"stat -c %a ~":               "700",
			"cat /proc/self/loginuid":    as(t, target.Address, account, key, "id -u"),
			"echo hidden | cat; id -gn ": "hidden\n" + account,
		} {
			if got := as(t, target.Address, account, key, script); got != want {
				t.Errorf("%s: %q, want %q", script, got, want)
			}
		}
		for _, script := range []string{"sudo -n id -u", "sudo -n head -n 2 /etc/shadow", "sudo -n sh -c id", "cat /etc/shadow", "sudo -n -u nobody id"} {
			if out, err := asAny(target.Address, account, key, script); err == nil {
				t.Errorf("it may do more than it was given: %s: %s", script, out)
			}
		}
		if _, err := d.Create(bg, target, account, rights, time.Now().Add(time.Hour)); err == nil || !strings.Contains(err.Error(), "already") {
			t.Errorf("made twice: %v", err)
		}

		// what it leaves running and lying around, and a connection that is still open
		as(t, target.Address, account, key, `echo '* * * * * true' | crontab -; date > /tmp/left-$(id -un); touch /run/lock/left-$(id -un) 2>/dev/null; mkdir -p "a b"; ln -s /etc etc
			for i in 1 2 3; do setsid sleep 901 >/dev/null 2>&1 & done; sudo -n -u deploy setsid sleep 902 >/dev/null 2>&1 & sleep 0.3`)
		t.Log("a mount in its home folder:", asRoot(t, target.Address, `mount -t tmpfs none "$(getent passwd `+account+` | cut -d: -f6)/a b" 2>/dev/null; grep -c `+account+` /proc/mounts || true`))
		host, port, _ := net.SplitHostPort(target.Address)
		open := exec.Command("ssh", "-i", key, "-p", port, "-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null", account+"@"+host, "echo in; sleep 60")
		said, _ := open.StdoutPipe()
		if err := open.Start(); err != nil {
			t.Fatal(err)
		}
		_, _ = said.Read(make([]byte, 2))
		if there, err := d.List(bg, target); err != nil || !slices.Contains(there, Account{account, 1}) {
			t.Errorf("one connection is open: %v %v", there, err)
		}
		if err := d.End(bg, target, account, rights); err != nil {
			t.Fatal(err)
		}
		if err := open.Wait(); err == nil {
			t.Error("the open connection was not cut")
		}
		if out, err := asAny(target.Address, account, key, "id"); err == nil {
			t.Errorf("it still gets in: %s", out)
		}
		left := asRoot(t, target.Address, `getent passwd `+account+`; getent group `+account+`; ls -d /home/`+account+` /etc/sudoers.d/`+account+` /tmp/left-`+account+` /run/lock/left-`+account+` /var/spool/cron/*/`+account+` /var/spool/cron/`+account+` 2>/dev/null
			ps -eo stat=,args= | grep '[s]leep 90[12]' | grep -v '^Z'; grep `+account+` /proc/mounts; ls -d /etc/ssh`)
		if left != "/etc/ssh" {
			t.Errorf("left over: %s", left)
		}
		if err := d.End(bg, target, account, rights); err != nil {
			t.Errorf("ended twice: %v", err)
		}
		if there, err := d.List(bg, target); err != nil || slices.ContainsFunc(there, func(a Account) bool { return a.Name == account }) {
			t.Errorf("%v %v", there, err)
		}
	})
}

// bring puts a program of testdata onto a server, as somebody brings along one of their own.
func bring(t *testing.T, address, account, key, name, to string) {
	t.Helper()
	file := t.TempDir() + "/" + name
	build := exec.Command("go", "build", "-o", file, "./testdata/"+name)
	build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	raw, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	host, port, _ := net.SplitHostPort(address)
	c := exec.Command("ssh", "-i", key, "-p", port, "-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null", "-o", "LogLevel=ERROR", "-o", "BatchMode=yes",
		account+"@"+host, "umask 022; cat > "+to+" && chmod 755 "+to)
	c.Stdin = raw
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
}

// Nothing goes on after the end, however well it hides.
func TestWhatHidesOnAServerEndsToo(t *testing.T) {
	onEachServer(t, func(t *testing.T, target Target) {
		for _, how := range []string{"ghost", "comet"} {
			for _, as_ := range []string{"itself", "deploy"} {
				d, account, rights := apart(SSH{}), "aipm_"+how+"_"+as_, Values(nil)
				_ = d.End(bg, target, account, nil)
				start := ""
				if as_ == "deploy" {
					rights, start = Values{"become": "deploy"}, "sudo -n -u deploy "
				}
				login, err := d.Create(bg, target, account, rights, soon())
				if err != nil {
					t.Fatal(err)
				}
				key, program, seen := enter(t, login), "/tmp/hides-"+how+"-"+as_, "/tmp/seen-"+how+"-"+as_
				bring(t, target.Address, account, key, "hides", program)
				asRoot(t, target.Address, "chown root: "+program) // so that it is not deleted with the user
				as(t, target.Address, account, key, start+"setsid "+program+" "+how+" "+seen+" >/dev/null 2>&1 </dev/null & sleep 1")
				lines := func() string { return asRoot(t, target.Address, "wc -l < "+seen+" 2>/dev/null || echo 0") }
				if first := lines(); first == "0" || first == lines() {
					t.Fatalf("%s as %s does not run (%s)", how, as_, first)
				}
				asRoot(t, target.Address, "chown root: "+seen)
				if as_ == "deploy" {
					asRoot(t, target.Address, "chown deploy: "+seen)
				}
				asRoot(t, target.Address, "chmod 666 "+seen)
				began := time.Now()
				if err := d.End(bg, target, account, rights); err != nil {
					t.Errorf("%s as %s: %v", how, as_, err)
				}
				t.Logf("%s as %s ended after %s", how, as_, time.Since(began).Round(time.Millisecond))
				before := lines()
				time.Sleep(700 * time.Millisecond)
				if after := lines(); after != before {
					t.Errorf("%s as %s goes on after the end: %s lines, then %s", how, as_, before, after)
				}
				asRoot(t, target.Address, "chmod 000 "+program+"; pkill -9 -f '^"+program+"'; rm -f "+program+" "+seen+"; true")
			}
		}
	})
}

// What somebody starts with sudo is found by who signed in. Where Linux does not remember that,
// nobody could end it.
func TestAServerThatForgetsWhoSignedIn(t *testing.T) {
	onEachServer(t, func(t *testing.T, target Target) {
		d, account := apart(SSH{}), "aipm_shop_live0004"
		pam := func(value string) {
			asRoot(t, target.Address, `sed -i '/^UsePAM/d' /etc/ssh/sshd_config; rm -f /etc/ssh/sshd_config.d/*.conf; echo 'UsePAM `+value+`' >> /etc/ssh/sshd_config; kill -HUP 1; sleep 0.5`)
			time.Sleep(300 * time.Millisecond)
		}
		pam("no")
		defer pam("yes")
		for _, rights := range []Values{{"become": "deploy"}, {"commands": "/usr/bin/id"}} {
			if _, err := d.Create(bg, target, account, rights, soon()); err == nil || !strings.Contains(err.Error(), "pam_loginuid") {
				t.Errorf("%v: %v", rights, err)
			}
			if err := d.End(bg, target, account, rights); err != nil {
				t.Errorf("cleaning up: %v", err)
			}
		}
		if _, err := d.Create(bg, target, account, nil, soon()); err != nil {
			t.Errorf("without sudo it does not matter: %v", err)
		}
		if err := d.End(bg, target, account, nil); err != nil {
			t.Error(err)
		}
	})
}

// The vault has given up on a slow server, and the server goes on making the user all the same.
func TestAUserThatIsMadeTooLate(t *testing.T) {
	onEachServer(t, func(t *testing.T, target Target) {
		d, account := apart(SSH{}), "aipm_shop_live0005"
		asRoot(t, target.Address, `cp -p /usr/sbin/groupadd /usr/sbin/groupadd.real; printf '#!/bin/sh\nsleep 4\nexec /usr/sbin/groupadd.real "$@"\n' >/usr/sbin/groupadd.new; chmod 755 /usr/sbin/groupadd.new; mv /usr/sbin/groupadd.new /usr/sbin/groupadd`)
		defer asRoot(t, target.Address, `mv /usr/sbin/groupadd.real /usr/sbin/groupadd`)
		ctx, stop := context.WithTimeout(bg, 2*time.Second)
		defer stop()
		if _, err := d.Create(ctx, target, account, nil, soon()); !errors.Is(err, ErrNoAnswer) {
			t.Errorf("%v", err)
		}
		// Whoever can read a file can lock it, and so keep the vault from ending them.
		if mode := asRoot(t, target.Address, "stat -c %U:%a /run/"+account+".lock"); mode != "root:600" {
			t.Errorf("the lock is for %s", mode)
		}
		if err := d.End(bg, target, account, nil); err != nil {
			t.Logf("the vault tries again later: %v", err)
			if err := d.End(bg, target, account, nil); err != nil {
				t.Error(err)
			}
		}
		time.Sleep(4 * time.Second)
		if there, err := d.List(bg, target); err != nil || slices.Contains(accountNames(there), account) {
			t.Errorf("it was made after the end: %v %v", there, err)
		}
		if left := asRoot(t, target.Address, "ls -d /run/aipm* 2>/dev/null; true"); left != "" {
			t.Errorf("left over: %s", left)
		}
		_ = d.End(bg, target, account, nil)
	})
}

// The server itself keeps the end, also while the vault is not there.
func TestAKeyRunsOutByItself(t *testing.T) {
	onEachServer(t, func(t *testing.T, target Target) {
		d, account := apart(SSH{}), "aipm_shop_live0002"
		_ = d.End(bg, target, account, nil)
		defer d.End(bg, target, account, nil)
		until := time.Now().Add(6 * time.Second)
		login, err := d.Create(bg, target, account, nil, until)
		if err != nil {
			t.Fatal(err)
		}
		key := enter(t, login)
		if out, err := asAny(target.Address, account, key, "id -nG"); err != nil || out != account {
			t.Fatalf("%s %v", out, err)
		}
		time.Sleep(time.Until(until.Add(1500 * time.Millisecond)))
		if out, err := asAny(target.Address, account, key, "id"); err == nil {
			t.Errorf("after its time it still gets in: %s", out)
		}
	})
}

func TestWhatAServerDoesNotHave(t *testing.T) {
	onEachServer(t, func(t *testing.T, target Target) {
		d, account := apart(SSH{}), "aipm_shop_live0003"
		for name, rights := range map[string]Values{"group": {"groups": "not_there"}, "user": {"become": "not_there"}} {
			if _, err := d.Create(bg, target, account, rights, time.Now().Add(time.Hour)); err == nil || !strings.Contains(err.Error(), "there is no "+name+" not_there") {
				t.Errorf("%s: %v", name, err)
			}
			if err := d.End(bg, target, account, rights); err != nil {
				t.Errorf("cleaning up: %v", err)
			}
		}
		// a user of the system that happens to have such a name is not the vault's to remove
		asRoot(t, target.Address, "getent passwd aipm_backup >/dev/null || useradd -r aipm_backup")
		defer asRoot(t, target.Address, "userdel aipm_backup")
		if err := d.End(bg, target, "aipm_backup", nil); err == nil || !strings.Contains(err.Error(), "user of the system") {
			t.Errorf("%v", err)
		}
		if got := asRoot(t, target.Address, "getent passwd aipm_backup | cut -d: -f1"); got != "aipm_backup" {
			t.Errorf("it is gone: %q", got)
		}
	})
}

// An admin user that is not root does it with sudo.
func TestAnAdminUserWithSudo(t *testing.T) {
	onEachServer(t, func(t *testing.T, target Target) {
		_, line := SSH{}.Key(seedOf(t, target))
		asRoot(t, target.Address, `getent passwd keeper >/dev/null || useradd -m -p '*' keeper; mkdir -p ~keeper/.ssh; echo `+quote(line)+` > ~keeper/.ssh/authorized_keys; chown -R keeper: ~keeper/.ssh; chmod 700 ~keeper/.ssh; rm -f /etc/sudoers.d/keeper`)
		target.Login["user"] = "keeper"
		d := apart(SSH{})
		if err := d.Check(bg, target); err == nil || !strings.Contains(err.Error(), "sudo") {
			t.Errorf("without sudo: %v", err)
		}
		asRoot(t, target.Address, `echo 'keeper ALL=(ALL:ALL) NOPASSWD: ALL' > /etc/sudoers.d/keeper; chmod 440 /etc/sudoers.d/keeper`)
		defer asRoot(t, target.Address, "rm -f /etc/sudoers.d/keeper; userdel -r keeper 2>/dev/null; true")
		account := "aipm_shop_live0004"
		if _, err := d.Create(bg, target, account, nil, time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		if err := d.End(bg, target, account, nil); err != nil {
			t.Fatal(err)
		}
	})
}

// A server that is slow once: the vault has given up, and looked, before the script begins there.
func TestAUserThatIsNotBegunTooLate(t *testing.T) {
	onEachServer(t, func(t *testing.T, target Target) {
		d, account := apart(SSH{}), "aipm_shop_live0031"
		// The script waits right before it begins with the user.
		asRoot(t, target.Address, `cp -p /usr/bin/flock /usr/bin/flock.real; printf '#!/bin/sh\n/usr/bin/flock.real "$@"; is=$?\nsleep 5\nexit $is\n' >/usr/bin/flock.new; chmod 755 /usr/bin/flock.new; mv /usr/bin/flock.new /usr/bin/flock`)
		ctx, stop := context.WithTimeout(bg, 3*time.Second)
		defer stop()
		_, err := d.Create(ctx, target, account, nil, soon())
		asRoot(t, target.Address, `mv /usr/bin/flock.real /usr/bin/flock`)
		if !errors.Is(err, ErrNoAnswer) {
			t.Errorf("%v", err)
		}
		time.Sleep(6 * time.Second)
		if there := asRoot(t, target.Address, "getent passwd "+account+" || echo nobody"); there != "nobody" {
			t.Errorf("it was made after the vault gave up: %s", there)
		}
		_ = d.End(bg, target, account, nil)
	})
}
