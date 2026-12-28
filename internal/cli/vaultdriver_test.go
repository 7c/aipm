package cli

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/vault/driver"
)

/* ---- a RabbitMQ with as much of its management plugin as the example needs ---- */

type rabbit struct {
	mu        sync.Mutex
	passwords map[string]string
	grants    map[string]map[string]string
	open      map[string]string // connections and who has them
	forgetful bool              // it says that a user is removed, and keeps it
}

func (r *rabbit) ServeHTTP(w http.ResponseWriter, q *http.Request) {
	r.mu.Lock()
	defer r.mu.Unlock()
	user, password, _ := q.BasicAuth()
	if is, ok := r.passwords[user]; !ok || is != password {
		w.WriteHeader(401)
		return
	}
	path := strings.Split(strings.TrimPrefix(q.URL.EscapedPath(), "/api/"), "/")
	for i := range path {
		path[i], _ = url.PathUnescape(path[i])
	}
	var body map[string]string
	_ = json.NewDecoder(q.Body).Decode(&body)
	say := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	switch what := q.Method + " " + path[0]; {
	case what == "GET whoami":
		say(map[string]any{"name": user, "tags": []string{map[bool]string{true: "administrator", false: ""}[user == "admin"]}})
	case user != "admin":
		w.WriteHeader(403)
	case what == "GET vhosts" && path[1] == "/":
		say(map[string]any{"name": "/"})
	case what == "GET users":
		all := []map[string]string{}
		for name := range r.passwords {
			all = append(all, map[string]string{"name": name})
		}
		say(all)
	case what == "PUT users":
		if path[1] == "admin" && body["tags"] != "administrator" {
			w.WriteHeader(400)
			return
		}
		r.passwords[path[1]] = body["password"]
		w.WriteHeader(201)
	case what == "PUT permissions" && path[1] == "/" && r.passwords[path[2]] != "":
		r.grants[path[2]] = body
		r.open["c 1 -> 2"] = path[2] // it is used at once
		w.WriteHeader(201)
	case what == "DELETE users" && r.passwords[path[1]] != "":
		if !r.forgetful {
			delete(r.passwords, path[1])
		}
		w.WriteHeader(204)
	case what == "GET connections":
		all := []map[string]string{}
		for name, user := range r.open {
			all = append(all, map[string]string{"name": name, "user": user})
		}
		say(all)
	case what == "DELETE connections" && r.open[path[1]] != "":
		delete(r.open, path[1])
		w.WriteHeader(204)
	default:
		w.WriteHeader(404)
	}
}

func exampleDriver(t *testing.T, dir string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Windows starts no script by its first line")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("the example needs python3")
	}
	out, code := vaultSays(t, nil, "driver", "example")
	if code != 0 {
		t.Fatal(out)
	}
	file := filepath.Join(dir, "rabbitmq.py")
	if err := os.WriteFile(file, []byte(out), 0o700); err != nil {
		t.Fatal(err)
	}
	return file
}

func vaultSays(t *testing.T, in io.Reader, args ...string) (string, int) {
	t.Helper()
	var out bytes.Buffer
	home := t.TempDir()
	code := Run(Env{Args: append([]string{"vault"}, args...), Stdin: in, Stdout: &out, Stderr: &out, Cwd: t.TempDir(), Version: "test", Getenv: func(k string) string {
		return map[string]string{"HOME": home, "AIPM_URL": "http://127.0.0.1:1"}[k]
	}})
	return out.String(), code
}

// private is a folder that nobody else may write to, as drivers have to be in.
func private(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestTheExampleOfADriverWorks(t *testing.T) {
	file := exampleDriver(t, private(t))
	at := &rabbit{passwords: map[string]string{"admin": "S3cret"}, grants: map[string]map[string]string{}, open: map[string]string{"c 9": "admin"}}
	server := httptest.NewUnstartedServer(at)
	server.Config.ErrorLog = nil
	server.TLS = &tls.Config{}
	server.StartTLS()
	defer server.Close()
	certificate := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}))
	login := func(password, certificate string) io.Reader {
		raw, _ := json.Marshal(map[string]string{"password": password, "certificate": certificate})
		return bytes.NewReader(raw)
	}
	out, code := vaultSays(t, login("S3cret", certificate), "driver", "try", file, server.URL, "--login", "user=admin", "--right", "names=shop.*, a+b", "--right", "level=write")
	if code != 0 {
		t.Fatalf("%d: %s", code, out)
	}
	for _, want := range []string{"RabbitMQ (rabbitmq, ", "Over HTTPS", "read < write, required", "✔ takes the admin login", "✔ refuses another password", "✔ makes the account aipm_try_", "Read and send messages; Queues and exchanges: shop.*, a+b", "✔ lists it", "✔ removes it", "✔ says the same", "Not tried: a new password", "It does what the vault needs"} {
		if !strings.Contains(out, want) {
			t.Errorf("not said: %s\nin %s", want, out)
		}
	}
	if strings.Contains(out, "S3cret") {
		t.Error("the password is on the screen")
	}
	for name, grant := range at.grants {
		if !strings.HasPrefix(name, "aipm_try_") || grant["configure"] != "^$" || grant["write"] != grant["read"] || grant["read"] != `^(shop\..*|a\+b)$` {
			t.Errorf("%s got %v", name, grant)
		}
	}
	if len(at.grants) != 1 || len(at.passwords) != 1 || len(at.open) != 1 {
		t.Errorf("left: %v %v", at.passwords, at.open)
	}

	// The least when nothing else is said.
	if out, code = vaultSays(t, login("S3cret", certificate), "driver", "try", file, server.URL, "--login", "user=admin", "--json"); code != 0 || !strings.Contains(out, `"ok": true`) || strings.Contains(out, "✔") {
		t.Errorf("%d: %s", code, out)
	}
	for name, grant := range at.grants {
		if grant["read"] == `^(aipm_try)$` && grant["write"] == "^$" {
			delete(at.grants, name)
		}
	}
	if len(at.grants) != 1 {
		t.Errorf("it got more than the least: %v", at.grants)
	}

	d, err := driver.NewOwn(t.Context(), file, nil)
	if err != nil {
		t.Fatal(err)
	}
	was := driver.Target{Address: server.URL, Login: driver.Values{"user": "admin", "password": "S3cret", "certificate": certificate}}
	next, err := d.NewPassword(was.Login)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Renew(t.Context(), was, next); err != nil || at.passwords["admin"] != next["password"] {
		t.Errorf("a new password: %v", err)
	}

	for name, c := range map[string]struct {
		in   io.Reader
		says string
	}{
		"another password":          {login("wrong", certificate), "RabbitMQ does not take this login"},
		"a certificate of others":   {login(next["password"], ""), "CERTIFICATE_VERIFY_FAILED"},
		"no password":               {login("", ""), "Password is missing"},
		"something that is no JSON": {strings.NewReader("S3cret"), "the input is no login"},
	} {
		if out, code := vaultSays(t, c.in, "driver", "try", file, server.URL, "--login", "user=admin"); code != 1 || !strings.Contains(out, c.says) || strings.Contains(out, "S3cret") {
			t.Errorf("%s: %d %s", name, code, out)
		}
	}
	at.forgetful = true
	if out, code := vaultSays(t, login(next["password"], certificate), "driver", "try", file, server.URL, "--login", "user=admin"); code != 1 || !strings.Contains(out, "✘ removes it: ") || !strings.Contains(out, "still lists it") || !strings.Contains(out, "not ready") {
		t.Errorf("one that stays: %d %s", code, out)
	}
}

func TestHowADriverIsNotTried(t *testing.T) {
	dir := private(t)
	broken := filepath.Join(dir, "broken.sh")
	if err := os.WriteFile(broken, []byte("#!/bin/sh\necho 'curl: not found' >&2\nexit 7\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	accepts := filepath.Join(dir, "accepts.sh") // everything, and does nothing
	if err := os.WriteFile(accepts, []byte("#!/bin/sh\nread -r q\ncase \"$q\" in *describe*) echo '{\"protocol\": 1, \"kind\": \"odd\", \"title\": \"Odd\", \"address\": \"a.example.com:1\", \"login\": [{\"name\": \"token\", \"title\": \"Token\", \"secret\": true, \"required\": true}], \"gives\": \"Everything\"}';; *list*) echo '{\"accounts\": []}';; *) echo '{}';; esac\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		args []string
		in   string
		code int
		says []string
	}{
		"without a word":           {[]string{"driver"}, "", 2, []string{"aipm vault driver guide"}},
		"another word":             {[]string{"driver", "test"}, "", 2, []string{"aipm vault driver try FILE"}},
		"without a file":           {[]string{"driver", "try"}, "", 2, []string{"aipm vault driver try FILE"}},
		"a flag that is not there": {[]string{"driver", "try", accepts, "--rights", "a=b"}, "", 2, []string{"there is no --rights"}},
		"a file that is not there": {[]string{"driver", "try", filepath.Join(dir, "none")}, "", 1, []string{"none"}},
		"one that fails":           {[]string{"driver", "try", broken}, "", 1, []string{"curl: not found", "exit status 7"}},
		"only asked":               {[]string{"driver", "try", accepts}, "", 0, []string{"Every account gets: Everything", "aipm vault driver try " + accepts + " a.example.com:1"}},
		"a secret as an argument":  {[]string{"driver", "try", accepts, "a.example.com:1", "--login", "token=S3cret"}, "", 1, []string{"never give a secret as an argument"}},
		"a login without a name":   {[]string{"driver", "try", accepts, "a.example.com:1", "--login", "x"}, "", 1, []string{"--login: write it as name=value"}},
		"a right it does not know": {[]string{"driver", "try", accepts, "a.example.com:1", "--right", "x=y"}, `{"token": "S3cret"}`, 1, []string{`"x" is not known here`}},
		"no address":               {[]string{"driver", "try", accepts, "a b"}, "", 1, []string{"this is not an address"}},
		"one that takes anything":  {[]string{"driver", "try", accepts, "a.example.com:1"}, `{"token": "S3cret"}`, 1, []string{"✔ takes the admin login", "✘ refuses another token: it says that this one works too", "✘ lists it: it is not in the list", "✔ removes it", "not ready"}},
	} {
		if runtime.GOOS == "windows" && c.code != 2 {
			continue
		}
		out, code := vaultSays(t, strings.NewReader(c.in), c.args...)
		if code != c.code || strings.Contains(out, "S3cret") {
			t.Errorf("%s: %d, want %d: %s", name, code, c.code, out)
		}
		for _, want := range c.says {
			if !strings.Contains(out, want) {
				t.Errorf("%s: not said: %s\nin %s", name, want, out)
			}
		}
	}
}

// What the guide shows is what the vault takes, and it names everything that there is.
func TestTheGuideForDrivers(t *testing.T) {
	out, code := vaultSays(t, nil, "driver", "guide")
	is := regexp.MustCompile("(?s)```json\n(.*?)```").FindStringSubmatch(out)
	if code != 0 || is == nil {
		t.Fatalf("%d %s", code, out)
	}
	if runtime.GOOS == "windows" {
		return
	}
	file := filepath.Join(private(t), "a")
	if err := os.WriteFile(file, []byte("#!/bin/sh\ncat <<'EOF'\n"+is[1]+"\nEOF\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if d, err := driver.NewOwn(t.Context(), file, nil); err != nil || d.Kind() != "rabbitmq" {
		t.Errorf("%v %v", d, err)
	}
	for _, word := range []string{"describe", "check", "create", "end", "list", "renew", "protocol", "do", "seconds", "address", "login", "account", "password", "rights", "until", "problem", "accounts",
		"kind", "title", "connects", "gives", "renews", "required", "secret", "long", "help", "patterns", "choices"} {
		if !strings.Contains(out, "`"+word+"`") && !strings.Contains(out, `"`+word+`"`) {
			t.Errorf("it does not speak of %s", word)
		}
	}
}

func TestServingAVaultWithDriversOfYourOwn(t *testing.T) {
	dir := private(t)
	exampleDriver(t, dir)
	if err := os.WriteFile(filepath.Join(dir, "broken.sh"), []byte("#!/bin/sh\nexit 7\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	out, stop := startVault(t, t.TempDir(), "--drivers", dir)
	defer stop()
	page, code := out.waitFor(t, `(http://localhost:\d+)`), out.waitFor(t, `code\s+([0-9a-f]{10})`)
	out.waitFor(t, `(?s)DRIVERS OF YOUR OWN.*RabbitMQ +\S+/(rabbitmq\.py)`)
	out.waitFor(t, `(not used: \S+/broken\.sh: the driver stopped \(exit status 7\))`)
	jar, _ := cookiejar.New(nil)
	c := http.Client{Jar: jar}
	body, _ := json.Marshal(vaultgen.Setup{Code: code, Passphrase: "correct horse battery staple"})
	r, _ := http.NewRequest("POST", page+"/api/v1/setup", bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", page)
	if res, err := c.Do(r); err != nil || res.StatusCode != 204 {
		t.Fatal(res, err)
	}
	res, err := c.Get(page + "/api/v1/drivers")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var all []vaultgen.Driver
	if err := json.NewDecoder(res.Body).Decode(&all); err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(all, func(d vaultgen.Driver) bool { return d.Kind == "rabbitmq" })
	if i < 0 || deref(all[i].Program) != "rabbitmq.py" || !all[i].Renews || len(all[i].Ceiling) != 2 || all[0].Program != nil {
		t.Errorf("the page hears of %+v", all)
	}
}
