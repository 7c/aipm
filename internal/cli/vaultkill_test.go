package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/vaultapi/vaultsite"
)

// shelf is the driver of a small service in a folder: a file for each account, and one with the
// password of its admin. It takes its time, so that whoever starts it can be killed meanwhile.
func shelf(folder string) {
	var q struct {
		Do, Account, Password string
		Login                 map[string]string
	}
	if err := json.NewDecoder(os.Stdin).Decode(&q); err != nil {
		os.Exit(9)
	}
	if q.Do == "describe" {
		fmt.Println(`{"protocol": 1, "kind": "shelf", "title": "Shelf", "address": "shelf1.example.com:7000", "connects": "In a folder", "renews": true,
			"login": [{"name": "user", "title": "Admin user", "required": true}, {"name": "password", "title": "Password", "secret": true, "required": true}],
			"rights": [{"name": "level", "title": "What it may do", "required": true, "choices": [{"value": "read", "title": "Read"}, {"value": "write", "title": "Write"}]}]}`)
		return
	}
	pause := func() { time.Sleep(time.Duration(rand.IntN(60)) * time.Millisecond) }
	is := func(err error) {
		if err != nil {
			fmt.Printf("{\"problem\": %q}\n", err)
			os.Exit(0)
		}
	}
	admin, err := os.ReadFile(filepath.Join(folder, "admin"))
	is(err)
	if string(admin) != q.Login["password"] {
		is(fmt.Errorf("the shelf does not take this login"))
	}
	pause()
	switch one := filepath.Join(folder, q.Account); q.Do {
	case "create":
		is(os.WriteFile(one, []byte(q.Password), 0o600))
	case "end":
		if err := os.Remove(one); !os.IsNotExist(err) {
			is(err)
		}
	case "renew":
		is(os.WriteFile(one+"new", []byte(q.Password), 0o600))
		is(os.Rename(one+"new", filepath.Join(folder, "admin")))
	case "list":
		out := struct {
			Accounts []map[string]string `json:"accounts"`
		}{[]map[string]string{}}
		for _, name := range onShelf(folder) {
			out.Accounts = append(out.Accounts, map[string]string{"name": name})
		}
		_ = json.NewEncoder(os.Stdout).Encode(out)
		return
	}
	pause()
	fmt.Println("{}")
}

func onShelf(folder string) (accounts []string) {
	all, _ := os.ReadDir(folder)
	for _, one := range all {
		if strings.HasPrefix(one.Name(), "aipm_") {
			accounts = append(accounts, one.Name())
		}
	}
	return accounts
}

// running is `aipm vault serve` as a program of its own.
type running struct {
	t    *testing.T
	args []string
	cmd  *exec.Cmd
	mu   sync.Mutex
	said bytes.Buffer
}

func (r *running) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.said.Write(p)
}

// start starts it and waits until it says something that has the form of what is looked for.
func (r *running) start(want ...string) (found []string) {
	r.t.Helper()
	r.mu.Lock()
	r.said.Reset()
	r.mu.Unlock()
	r.cmd = exec.Command(os.Args[0], r.args...)
	r.cmd.Env = append(os.Environ(), "AIPM_TEST_PROGRAM=1")
	r.cmd.Stdout, r.cmd.Stderr, r.cmd.WaitDelay = r, r, time.Second
	if err := r.cmd.Start(); err != nil {
		r.t.Fatal(err)
	}
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		r.mu.Lock()
		said := r.said.String()
		r.mu.Unlock()
		found = nil
		for _, one := range want {
			if m := regexp.MustCompile(one).FindStringSubmatch(said); m != nil {
				found = append(found, m[1])
			}
		}
		if len(found) == len(want) {
			return found
		}
		if time.Now().After(end) {
			r.t.Fatalf("it does not start:\n%s", said)
		}
	}
}

func (r *running) kill() {
	_ = r.cmd.Process.Kill()
	_ = r.cmd.Wait()
}

// The vault can lose its power at any moment: while it makes an account, removes one, gives its admin a
// new password or writes its file. After each start it still knows every account that is there, and the
// password; in the end nothing is left at the service.
func TestTheVaultIsKilledAtAnyMoment(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs sh")
	}
	folder, drivers := t.TempDir(), t.TempDir()
	drivers, _ = filepath.EvalSymlinks(drivers)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.Chmod(drivers, 0o700))
	must(os.WriteFile(filepath.Join(folder, "admin"), []byte("first-pass-1"), 0o600))
	must(os.WriteFile(filepath.Join(drivers, "shelf"), []byte(fmt.Sprintf("#!/bin/sh\nAIPM_TEST_SHELF='%s' exec '%s'\n", folder, os.Args[0])), 0o700))

	const listening = `listening on +(127\.0\.0\.1:\d+)`
	p := &running{t: t, args: []string{"vault", "serve", "--addr", "127.0.0.1:0", "--public-url", "https://vault.example.com", "--data", filepath.Join(t.TempDir(), "vault"), "--drivers", drivers}}
	found := p.start(listening, `code +(\S+)`)
	t.Cleanup(func() { p.kill() })
	p.mu.Lock()
	if _, problem, not := strings.Cut(p.said.String(), "not used: "); not {
		t.Fatal(problem)
	}
	p.mu.Unlock()
	site := vaultsite.Of(t, "http://"+found[0], found[1])
	service := site.Confirm("POST", "/api/v1/services", vaultgen.ServiceAdd{Name: "Shelf", Driver: "shelf", Address: "shelf1.example.com:7000",
		Login: vaultgen.Values{"user": "vault", "password": "first-pass-1"}, Ceiling: &vaultgen.Ceiling{Rights: vaultgen.Values{"level": "read"}, MaxHours: 24}}).Id
	pack := site.Confirm("POST", "/api/v1/packages", vaultgen.PackageWrite{ServiceId: service, Title: "Read the shelf", Rights: vaultgen.Values{"level": "read"}, MaxHours: 24}).Id

	// busy asks, grants, ends and changes the password until nobody answers any more.
	busy := func(done chan<- struct{}) {
		defer close(done)
		for {
			var r vaultgen.Request
			if _, err := site.Try(site.Key, "POST", "/api/v1/requests", vaultgen.Ask{Project: vaultgen.Project{Handle: "0x995", Name: "Web shop"}, PackageId: pack, Hours: 2,
				Reason: "Count what is there", Recipient: strings.Repeat("A", 42) + "E"}, &r); err != nil {
				return
			}
			var made vaultgen.Confirmed
			if _, err := site.TryConfirmed("POST", "/api/v1/requests/"+r.Id+"/approve", vaultgen.Approve{}, &made); err != nil {
				return
			}
			switch rand.IntN(3) {
			case 1:
				_, _ = site.Try("", "POST", "/api/v1/accesses/"+made.Id+"/end", nil, nil)
			case 2:
				now := true
				_, _ = site.TryConfirmed("PUT", "/api/v1/services/"+service+"/password", vaultgen.PasswordPlan{Now: &now}, nil)
			}
		}
	}
	accesses := func() (all []vaultgen.Access) {
		t.Helper()
		if status, err := site.Try("", "GET", "/api/v1/accesses", nil, &all); status != 200 || err != nil {
			t.Fatal(status, err)
		}
		return all
	}
	admins, inBetween := map[string]bool{}, 0
	for range 8 {
		done := make(chan struct{})
		go busy(done)
		time.Sleep(time.Duration(30+rand.IntN(500)) * time.Millisecond)
		p.kill()
		<-done
		admin, _ := os.ReadFile(filepath.Join(folder, "admin"))
		admins[string(admin)] = true
		site.URL = "http://" + p.start(listening)[0]
		site.SignIn()
		site.Unlock()
		there := onShelf(folder)
		all := accesses()
		for _, name := range there {
			if !slices.ContainsFunc(all, func(a vaultgen.Access) bool { return a.Account == name }) {
				t.Errorf("the vault knows nothing of %s, which is there", name)
			}
		}
		for _, a := range all {
			if a.State == vaultgen.AccessEnding || a.State == vaultgen.AccessMaking {
				inBetween++
			}
		}
	}
	t.Logf("%d accesses, %d passwords of the admin, killed in the middle of %d", len(accesses()), len(admins), inBetween)
	if status, err := site.Try("", "POST", "/api/v1/services/"+service+"/check", nil, nil); status != 200 || err != nil {
		t.Errorf("the vault does not get in any more: %d %v", status, err)
	}
	everything := true
	if status, err := site.Try("", "POST", "/api/v1/accesses/end", vaultgen.EndMany{All: &everything}, nil); status != 200 || err != nil {
		t.Fatal(status, err)
	}
	for end := time.Now().Add(90 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		all := accesses()
		open := slices.IndexFunc(all, func(a vaultgen.Access) bool {
			return a.State != vaultgen.AccessEnded && a.State != vaultgen.AccessFailed
		})
		if there := onShelf(folder); open < 0 && len(there) == 0 {
			return
		} else if time.Now().After(end) {
			t.Fatalf("still there: %v, not over: %+v", there, all[max(open, 0)])
		}
	}
}
