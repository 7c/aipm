package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/vault/driver"
)

// shared is output that is read while the program still writes.
type shared struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *shared) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *shared) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// waitFor returns what the first group of pattern matches in the output, once it is there.
func (s *shared) waitFor(t *testing.T, pattern string) string {
	t.Helper()
	re := regexp.MustCompile(pattern)
	for range 200 {
		if m := re.FindStringSubmatch(s.String()); m != nil {
			return m[len(m)-1]
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("no %s in:\n%s", pattern, s)
	return ""
}

func startVault(t *testing.T, home string, args ...string) (*shared, func()) {
	t.Helper()
	out, signals, done := &shared{}, make(chan os.Signal, 1), make(chan int, 1)
	go func() {
		done <- Run(Env{Args: append([]string{"vault", "serve", "--addr", "127.0.0.1:0"}, args...), Stdout: out, Stderr: out, Cwd: t.TempDir(), Version: "test", Signals: signals,
			Getenv: func(k string) string { return map[string]string{"HOME": home}[k] }})
	}()
	var once sync.Once
	stop := func() {
		once.Do(func() {
			signals <- os.Interrupt
			select {
			case code := <-done:
				if code != 0 {
					t.Errorf("it ended with %d: %s", code, out)
				}
			case <-time.After(10 * time.Second):
				t.Error("it does not stop")
			}
		})
	}
	t.Cleanup(stop)
	return out, stop
}

func vaultState(t *testing.T, address string) vaultgen.State {
	t.Helper()
	res, err := http.Get(address + "/api/v1/state")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out vaultgen.State
	raw, _ := io.ReadAll(res.Body)
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	return out
}

func TestServingAVault(t *testing.T) {
	home := t.TempDir()
	out, stop := startVault(t, home)
	page := out.waitFor(t, `(http://localhost:\d+)`)
	code := out.waitFor(t, `code\s+([0-9a-f]{10})`)
	if s := vaultState(t, page); s.State != vaultgen.StateNew || s.Version != "test" {
		t.Fatalf("a new vault: %+v", s)
	}
	body, _ := json.Marshal(vaultgen.Setup{Code: code, Passphrase: "correct horse battery staple"})
	r, _ := http.NewRequest("POST", page+"/api/v1/setup", bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", page)
	res, err := http.DefaultClient.Do(r)
	if err != nil || res.StatusCode != 204 {
		t.Fatalf("setting it up with the code from the terminal: %v %v", res, err)
	}
	res.Body.Close()
	if s := vaultState(t, page); s.State != vaultgen.StateOpen {
		t.Errorf("then it is open: %+v", s)
	}
	out.waitFor(t, `(The vault was set up)`)
	dir := filepath.Join(home, ".aipm-vault")
	if info, err := os.Stat(dir); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
		t.Errorf("its folder is for nobody else: %v %v", info, err)
	}
	if logs, _ := filepath.Glob(filepath.Join(dir, "logs", "audit-*.jsonl")); len(logs) == 0 {
		t.Error("it writes audit logs")
	}
	stop()

	again, stop := startVault(t, home)
	defer stop()
	again.waitFor(t, `(locked)`)
	if strings.Contains(again.String(), "code ") {
		t.Errorf("a vault that is set up has no code: %s", again)
	}
}

func TestAVaultWarnsWhereAgentsWork(t *testing.T) {
	home := t.TempDir()
	quiet, stop := startVault(t, home)
	quiet.waitFor(t, `(http://localhost:\d+)`)
	stop()
	if strings.Contains(quiet.String(), "warning") {
		t.Errorf("nothing to warn about: %s", quiet)
	}
	if err := os.Mkdir(filepath.Join(home, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	loud, stop := startVault(t, home)
	defer stop()
	loud.waitFor(t, `(warning: agents work here)`)
}

func TestHowAVaultIsNotServed(t *testing.T) {
	for _, c := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"open"}, 2, "aipm vault serve"},
		{[]string{"serve", "now"}, 2, `"now"`},
		{[]string{"serve", "--addr", "127.0.0.1:0", "--driver", "/x"}, 2, "there is no --driver)"},
		{[]string{"serve", "--addr", "127.0.0.1:0", "--drivers", "/nowhere/at/all"}, 1, "--drivers: "},
		{[]string{"serve", "--addr", "0.0.0.0:0"}, 1, "--tls-cert"},
		{[]string{"serve", "--addr", "0.0.0.0:0", "--plain-http"}, 1, "--public-url"},
		{[]string{"serve", "--addr", "127.0.0.1:0", "--public-url", "http://vault.example.com"}, 1, "https"},
		{[]string{"serve", "--addr", "127.0.0.1:0", "--public-url", "https://vault.example.com/vault"}, 1, "path"},
	} {
		var out, errb bytes.Buffer
		home := t.TempDir()
		code := Run(Env{Args: append([]string{"vault"}, c.args...), Stdout: &out, Stderr: &errb, Cwd: t.TempDir(), Version: "test",
			Getenv: func(k string) string { return map[string]string{"HOME": home}[k] }})
		if code != c.code || !strings.Contains(errb.String(), c.want) {
			t.Errorf("%v: %d %q, want %d with %s", c.args, code, errb.String(), c.code, c.want)
		}
		if _, err := os.Stat(filepath.Join(home, ".aipm-vault")); err == nil {
			t.Errorf("%v: it made its folder all the same", c.args)
		}
	}
}

// Whatever a database answers, the vault goes on: a program of its own speaks to it, for one call.
func TestAHostileDatabaseDoesNotStopTheVault(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = c.Write([]byte{2, 0, 0, 0, 10, 0}) // a greeting that ends where it begins
			c.Close()
		}
	}()
	program, err := vaultProgram()
	if err != nil {
		t.Fatal(err)
	}
	target := driver.Target{Address: ln.Addr().String(), Login: driver.Values{"user": "vaultadmin", "password": "S3cret-Admin-Pass", "tls": "unchecked"}}
	kinds := []string{}
	for _, one := range vaultDrivers() {
		kinds = append(kinds, one.Kind())
		if address, err := one.Address(one.Example()); err != nil || address == "" {
			t.Errorf("%s: its own example is no address: %v", one.Kind(), err)
		}
		if one.Kind() == "ssh" {
			continue // it takes no login, see vaultssh_test.go
		}
		d := driver.Apart{Driver: one, Program: program}
		for range 2 {
			if err := d.Check(context.Background(), target); err == nil || strings.Contains(err.Error(), "S3cret") || strings.Contains(err.Error(), "does not know") {
				t.Errorf("%s: what the vault hears: %v", one.Kind(), err)
			} else if one.Kind() == "mysql" && !strings.Contains(err.Error(), "cannot be understood") {
				t.Errorf("what the vault hears: %v", err)
			}
		}
	}
	if got := strings.Join(kinds, " "); got != "mysql postgresql redis ssh" {
		t.Errorf("the vault knows %s", got)
	}
	// Nobody else starts it.
	c := exec.Command(os.Args[0], "vault", vaultCallCmd)
	c.Stdin = strings.NewReader("what is this")
	if said, err := c.CombinedOutput(); err == nil || !strings.Contains(string(said), "started by the vault") {
		t.Errorf("by hand: %v %s", err, said)
	}
	if strings.Contains(vaultUsage, vaultCallCmd) {
		t.Error("it is in the help, where it only confuses")
	}
}
