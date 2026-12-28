package cli

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// realHome is the home folder of whoever runs the tests, where a real AIPM may live.
var realHome, _ = os.UserHomeDir()

// No test may reach the real home folder: a test that names no AIPM_HOME would otherwise write
// into the AIPM that is installed on this machine, or talk to its server with its token.
func TestMain(m *testing.M) {
	// The vault starts its own program again for each call to a service: in these tests this one.
	if len(os.Args) == 3 && os.Args[1] == "vault" && os.Args[2] == vaultCallCmd {
		os.Exit(Run(Env{Args: os.Args[1:], Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr}))
	}
	if folder := os.Getenv("AIPM_TEST_SHELF"); folder != "" {
		shelf(folder)
		os.Exit(0)
	}
	if os.Getenv("AIPM_TEST_PROGRAM") != "" { // the whole program, for tests that kill it
		os.Exit(Run(Env{Args: os.Args[1:], Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr}))
	}
	home, err := os.MkdirTemp("", "aipm-cli-home")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	// The go command keeps its caches in the home folder; they may stay where they are.
	for _, name := range []string{"GOPATH", "GOCACHE", "GOMODCACHE"} {
		if out, err := exec.Command("go", "env", name).Output(); err == nil {
			os.Setenv(name, strings.TrimSpace(string(out)))
		}
	}
	os.Setenv("HOME", home)
	os.Setenv("USERPROFILE", home)
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}

// nowhere is a PATH without any program, noServer a network without any server: what runs on this
// machine must not change what a test sees.
func nowhere(string) (string, error) { return "", errors.New("not found") }

type noServer struct{}

func (noServer) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("connection refused")
}

func TestTheTestsStayOutOfTheRealHomeFolder(t *testing.T) {
	inside := func(path, dir string) bool {
		rel, err := filepath.Rel(dir, path)
		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}
	nothing := &app{Env: Env{Getenv: func(string) string { return "" }, Cwd: t.TempDir()}}
	if got := nothing.home(nil); inside(got, realHome) && !inside(got, os.TempDir()) {
		t.Errorf("a command without AIPM_HOME works in %s, the real one", got)
	}
	// Who is told another home folder keeps AIPM there too, not in the one of the process.
	elsewhere := t.TempDir()
	told := &app{Env: Env{Getenv: func(k string) string { return map[string]string{"HOME": elsewhere}[k] }, Cwd: t.TempDir()}}
	if got := told.home(nil); got != filepath.Join(elsewhere, ".aipm") {
		t.Errorf("with HOME=%s AIPM is kept in %s", elsewhere, got)
	}
}
