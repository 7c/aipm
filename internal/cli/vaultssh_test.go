package cli

import (
	"crypto/ed25519"
	"encoding/pem"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/vault/driver"
	"github.com/7c/aipm/internal/vaultapi/vaultsite"
	"golang.org/x/crypto/ssh"
)

// serverLogin is a login as the vault makes it on a Linux server.
func serverLogin(t *testing.T) vaultgen.Values {
	t.Helper()
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(private, "")
	if err != nil {
		t.Fatal(err)
	}
	server, err := ssh.NewPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	return vaultgen.Values{"host": "web1.example.com", "port": "2222", "user": "aipm_web_shop_abcd2345", "key": string(pem.EncodeToMemory(block)),
		"host_key": strings.TrimSpace(string(ssh.MarshalAuthorizedKey(server)))}
}

func openedWith(t *testing.T, login vaultgen.Values) (*fixture, *vaultsite.Site) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs sh")
	}
	f, site := withVault(t)
	f.ok("vault", "ask", "look-at-the-numbers", "--hours", "2", "--reason", "Look at the log")
	site.MakeByHand(site.Approve(f.asks()[0].Id), login)
	return f, site
}

func (f *fixture) runFolders() []string {
	found, _ := filepath.Glob(filepath.Join(f.home, ".aipm", "vault", "*-run*"))
	return found
}

func TestALoginForAServerComesAsFiles(t *testing.T) {
	login := serverLogin(t)
	f, _ := openedWith(t, login)
	out := f.ok("vault", "run", "V1", "--", "sh", "-c", `
		echo "key in the environment: [$ACCESS_KEY]"
		echo "$ACCESS_USER@$ACCESS_HOST:$ACCESS_PORT"
		ls -l "$ACCESS_KEY_FILE" | cut -c1-10
		ls -ld "$(dirname "$ACCESS_KEY_FILE")" | cut -c1-10
		cat "$ACCESS_KEY_FILE"
		echo "git: $GIT_SSH_COMMAND"; echo "rsync: $RSYNC_RSH"
		cp "$ACCESS_SSH_CONFIG" config.seen; cp "$(dirname "$ACCESS_KEY_FILE")/known_hosts" known.seen
		dirname "$ACCESS_KEY_FILE" > folder.seen`)
	contains(t, out, "key in the environment: []", "aipm_web_shop_abcd2345@web1.example.com:2222", "-rw-------", "drwx------", "git: ssh -F '", "rsync: ssh -F '")
	for _, line := range strings.Split(login["key"], "\n") {
		if len(line) > 8 && !strings.HasPrefix(line, "-----") && strings.Contains(out, line) {
			t.Errorf("a line of the key reaches the agent: %s", line)
		}
	}
	read := func(name string) string {
		raw, err := os.ReadFile(filepath.Join(f.dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	folder := strings.TrimSpace(read("folder.seen"))
	if _, err := os.Stat(folder); !os.IsNotExist(err) || len(f.runFolders()) != 0 {
		t.Errorf("the files stay in %s: %v", folder, err)
	}
	if known := read("known.seen"); known != "access "+login["host_key"]+"\n" {
		t.Errorf("the server is known by its key: %q", known)
	}
	// What the program itself makes of it.
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Skip("there is no ssh here")
	}
	got, err := exec.Command("ssh", "-F", filepath.Join(f.dir, "config.seen"), "-G", "access").CombinedOutput()
	if err != nil {
		t.Fatalf("%v %s", err, got)
	}
	contains(t, "\n"+string(got), "\nhostname web1.example.com\n", "\nport 2222\n", "\nuser aipm_web_shop_abcd2345\n", "\nidentitiesonly yes\n", "\nstricthostkeychecking true\n",
		"\nhostkeyalias access\n", "\nbatchmode yes\n", "\nidentityfile "+folder+"/key\n", "\nuserknownhostsfile "+folder+"/known_hosts\n")
	// The name of the server means the same, for git and rsync.
	got, _ = exec.Command("ssh", "-F", filepath.Join(f.dir, "config.seen"), "-G", "web1.example.com").CombinedOutput()
	contains(t, string(got), "port 2222", "hostkeyalias access")
}

func TestTheKeyFileIsTheKey(t *testing.T) {
	login := serverLogin(t)
	f, _ := openedWith(t, login)
	if code, out, errOut := f.run(login["key"], "vault", "run", "V1", "--", "sh", "-c", `cmp - "$ACCESS_KEY_FILE" && echo same`); code != 0 || out != "same\n" {
		t.Errorf("%d %q %q", code, out, errOut)
	}
	// Whoever asks for the key by its name gets it, as with every other part.
	if code, out, errOut := f.run(login["key"], "vault", "run", "V1", "--env", "DEPLOY_KEY=key", "--", "sh", "-c", `printf %s "$DEPLOY_KEY" | cmp - "$ACCESS_KEY_FILE" && echo same`); code != 0 || out != "same\n" {
		t.Errorf("%d %q %q", code, out, errOut)
	}
}

func TestASessionOnTheServer(t *testing.T) {
	f, _ := openedWith(t, serverLogin(t))
	bin := t.TempDir()
	script := "#!/bin/sh\necho \"$1 $(test -f \"$2\" && echo a-file)\"; shift 2; for a; do echo \"[$a]\"; done; exit 5\n"
	if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for args, want := range map[string]string{
		"vault ssh V1 -- systemctl status nginx": "-F a-file\n[access]\n[systemctl]\n[status]\n[nginx]\n",
		"vault ssh":                              "-F a-file\n[access]\n",
		"vault ssh -- uptime":                    "-F a-file\n[access]\n[uptime]\n",
	} {
		if code, out, errOut := f.run("", strings.Fields(args)...); code != 5 || out != want {
			t.Errorf("aipm %s: %d %q %q", args, code, out, errOut)
		}
	}
	f.refused("aipm vault ssh", "vault", "ssh", "V1", "uptime")
	if left := f.runFolders(); len(left) != 0 {
		t.Errorf("files stay: %v", left)
	}
}

func TestWhatIsNoLoginForAServer(t *testing.T) {
	f, _ := openedWith(t, vaultgen.Values{"user": "guest", "password": "hunter22"})
	f.refused("aipm vault run", "vault", "ssh", "V1")
	for name, change := range map[string]vaultgen.Values{
		"a user with a second line": {"user": "guest\nProxyCommand touch /tmp/x"},
		"a host that is an option":  {"host": "-oProxyCommand=x"},
		"a port in words":           {"port": "22 # x"},
		"a key nobody can read":     {"host_key": "SHA256:abc"},
	} {
		login := serverLogin(t)
		for k, v := range change {
			login[k] = v
		}
		f, _ := openedWith(t, login)
		if code, out, errOut := f.run("", "vault", "run", "V1", "--", "true"); code == 0 || !strings.Contains(errOut, "cannot be used for ssh") {
			t.Errorf("%s: %d %q %q", name, code, out, errOut)
		}
		if left := f.runFolders(); len(left) != 0 {
			t.Errorf("%s: files stay: %v", name, left)
		}
	}
}

// A program that was killed leaves its files. They go with the access.
func TestFilesOfARunThatWasKilled(t *testing.T) {
	f, _ := openedWith(t, serverLogin(t))
	left := filepath.Join(f.home, ".aipm", "vault", f.asks()[0].Id+"-run123")
	if err := os.MkdirAll(left, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(left, "key"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.ok("vault")
	if len(f.runFolders()) != 1 {
		t.Error("another run may still need them")
	}
	f.ok("vault", "end", "V1")
	if len(f.runFolders()) != 0 {
		t.Error("they stay for ever")
	}
}

// TestOnRealServers goes the whole way on the servers of scripts/test-ssh.sh: the vault is let in, an
// agent asks, works there with ssh and scp, and ends it.
func TestOnRealServers(t *testing.T) {
	list := os.Getenv("AIPM_TEST_SSH")
	if list == "" {
		t.Skip("no test server: run make test-ssh")
	}
	for _, address := range strings.Split(list, ",") {
		t.Run(address, func(t *testing.T) {
			host, port, _ := net.SplitHostPort(address)
			root := func(script string) (string, error) {
				out, err := exec.Command("ssh", "-i", os.Getenv("AIPM_TEST_SSH_KEY"), "-p", port, "-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null",
					"-o", "LogLevel=ERROR", "-o", "BatchMode=yes", "root@"+host, script).CombinedOutput()
				return strings.TrimSpace(string(out)), err
			}
			f, site := newFixture(t), vaultsite.New(t, driver.SSH{})
			if out, err := root("echo '" + site.ServerKey(address) + "' >> ~/.ssh/authorized_keys"); err != nil {
				t.Fatal(err, out)
			}
			site.OfferServer("Web server", address, "Restart the web server", vaultgen.Values{"commands": "/usr/bin/id -u", "become": "deploy"}, 4)
			if _, err := f.svc.ConnectVault(t.Context(), gen.VaultConnect{Address: site.URL, Key: site.Key}); err != nil {
				t.Fatal(err)
			}
			f.ok("project", "--name", "Web shop")
			f.ok("vault", "ask", "restart-the-web-server", "--hours", "1", "--reason", "It hangs")
			site.Approve(f.asks()[0].Id)

			user := strings.TrimSpace(f.ok("vault", "ssh", "V1", "--", "id", "-un"))
			if !strings.HasPrefix(user, "aipm_web_shop_") {
				t.Fatalf("signed in as %q", user)
			}
			for script, want := range map[string]string{
				"sudo -n /usr/bin/id -u":        "0",
				"sudo -n -u deploy /bin/id -un": "deploy",
			} {
				if out := strings.TrimSpace(f.ok("vault", "ssh", "--", script)); out != want {
					t.Errorf("%s: %q", script, out)
				}
			}
			if code, out, _ := f.run("", "vault", "ssh", "--", "sudo -n /usr/bin/cat /etc/shadow"); code == 0 {
				t.Errorf("more than was granted: %s", out)
			}
			f.ok("vault", "run", "V1", "--", "sh", "-c", `echo "from here" > note && scp -qF "$ACCESS_SSH_CONFIG" note access: && eval "$GIT_SSH_COMMAND $ACCESS_HOST cat note"`)
			if out := f.ok("vault", "ssh", "V1", "--", "cat note"); out != "from here\n" {
				t.Errorf("the file there: %q", out)
			}
			f.ok("vault", "ssh", "V1", "--", "nohup sleep 300 >/dev/null 2>&1 &")
			f.ok("vault", "end", "V1")
			if out, err := root("getent passwd " + user + " || pgrep -a sleep || ls -d /home/" + user); err == nil {
				t.Errorf("something is left: %s", out)
			}
			f.refused("ended", "vault", "ssh", "V1")
		})
	}
}
