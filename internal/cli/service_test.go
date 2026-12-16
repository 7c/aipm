package cli

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func runService(t *testing.T, home, cwd, goos string, r *fakeRunner, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	env := map[string]string{"HOME": home, "AIPM_HOME": filepath.Join(home, ".aipm"), "PATH": "/opt/homebrew/bin:/usr/bin",
		"AIPM_URL": "http://127.0.0.1:1"}
	code := Run(Env{Args: append([]string{"service"}, args...), Stdout: &out, Stderr: &errb, Cwd: cwd, Version: "9.9.9",
		Getenv: func(k string) string { return env[k] }, Executable: "/opt/aipm/bin/aipm", RunCommand: r.run,
		GOOS: goos, HealthWait: 20 * time.Millisecond})
	return code, out.String(), errb.String()
}

func TestServiceInstallOnMacOS(t *testing.T) {
	home, cwd, r := t.TempDir(), filepath.Join(t.TempDir(), "R&D projects"), &fakeRunner{}
	os.MkdirAll(cwd, 0o755)
	code, out, errOut := runService(t, home, cwd, "darwin", r, "install")
	if code != 0 {
		t.Fatalf("service install: %d %q", code, errOut)
	}
	plist := filepath.Join(home, "Library", "LaunchAgents", "dev.aipm.server.plist")
	raw, err := os.ReadFile(plist)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{
		"<string>dev.aipm.server</string>",
		"<string>/opt/aipm/bin/aipm</string>\n\t\t<string>serve</string>\n\t\t<string>--addr</string>\n\t\t<string>127.0.0.1:7717</string>",
		"<string>--data</string>\n\t\t<string>" + filepath.Join(home, ".aipm") + "</string>",
		// Audit logs go to ./logs of the directory the service was installed from; & is escaped.
		"<string>--logs</string>\n\t\t<string>" + strings.ReplaceAll(filepath.Join(cwd, "logs"), "&", "&amp;") + "</string>",
		"<key>WorkingDirectory</key>\n\t<string>" + strings.ReplaceAll(cwd, "&", "&amp;") + "</string>",
		"<key>RunAtLoad</key>\n\t<true/>",
		"<key>KeepAlive</key>\n\t<true/>",
		// launchd starts with a bare PATH; the agent CLIs must be findable to wake sessions.
		"<key>PATH</key>\n\t\t<string>/opt/homebrew/bin:/usr/bin</string>",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the launch agent should contain %q:\n%s", want, text)
		}
	}
	if lint, err := exec.LookPath("plutil"); err == nil {
		if out, err := exec.Command(lint, "-lint", plist).CombinedOutput(); err != nil {
			t.Errorf("the launch agent is not a valid property list: %s", out)
		}
	}
	domain := fmt.Sprintf("gui/%d", os.Getuid())
	want := []string{"launchctl bootout " + domain + "/dev.aipm.server", "launchctl bootstrap " + domain + " " + plist}
	if strings.Join(r.calls, "\n") != strings.Join(want, "\n") {
		t.Fatalf("launchctl calls:\n%s\nwant:\n%s", strings.Join(r.calls, "\n"), strings.Join(want, "\n"))
	}
	for _, want := range []string{"http://127.0.0.1:7717", "aipm service uninstall", filepath.Join(cwd, "logs")} {
		if !strings.Contains(out, want) {
			t.Errorf("the output should mention %q:\n%s", want, out)
		}
	}
}

func TestServiceInstallAcceptsItsOwnAddressAndLogDirectory(t *testing.T) {
	home, r := t.TempDir(), &fakeRunner{}
	if code, _, errOut := runService(t, home, t.TempDir(), "darwin", r, "install", "--addr", "127.0.0.1:9000", "--logs", "/var/log/aipm"); code != 0 {
		t.Fatalf("service install: %s", errOut)
	}
	raw, _ := os.ReadFile(filepath.Join(home, "Library", "LaunchAgents", "dev.aipm.server.plist"))
	if !strings.Contains(string(raw), "<string>127.0.0.1:9000</string>") || !strings.Contains(string(raw), "<string>/var/log/aipm</string>") {
		t.Fatalf("flags should reach the service definition:\n%s", raw)
	}
}

func TestServiceInstallReportsWhenLaunchdRefuses(t *testing.T) {
	home := t.TempDir()
	r := &fakeRunner{fail: map[string]string{"launchctl bootstrap": "Bootstrap failed: 5: Input/output error"}}
	code, _, errOut := runService(t, home, t.TempDir(), "darwin", r, "install")
	if code != 1 || !strings.Contains(errOut, "Input/output error") {
		t.Fatalf("a failing launchctl should be reported with its output: %d %q", code, errOut)
	}
}

func TestServiceUninstallAndStatusOnMacOS(t *testing.T) {
	home, cwd, r := t.TempDir(), t.TempDir(), &fakeRunner{}
	plist := filepath.Join(home, "Library", "LaunchAgents", "dev.aipm.server.plist")

	if code, out, _ := runService(t, home, cwd, "darwin", r, "status"); code != 1 || !strings.Contains(out, "not installed") {
		t.Fatalf("status before install: %d %q", code, out)
	}
	runService(t, home, cwd, "darwin", r, "install")
	if code, out, _ := runService(t, home, cwd, "darwin", r, "status"); code != 0 || !strings.Contains(out, "installed") || !strings.Contains(out, plist) {
		t.Fatalf("status after install: %d %q", code, out)
	}
	r.calls = nil
	if code, out, errOut := runService(t, home, cwd, "darwin", r, "uninstall"); code != 0 || !strings.Contains(out, "removed") {
		t.Fatalf("uninstall: %d %q %q", code, out, errOut)
	}
	if _, err := os.Stat(plist); err == nil {
		t.Fatal("uninstall should remove the launch agent")
	}
	if len(r.calls) != 1 || !strings.HasPrefix(r.calls[0], "launchctl bootout ") {
		t.Fatalf("uninstall should stop the service: %v", r.calls)
	}
}

func TestServiceInstallOnLinux(t *testing.T) {
	home, cwd, r := t.TempDir(), t.TempDir(), &fakeRunner{}
	code, out, errOut := runService(t, home, cwd, "linux", r, "install")
	if code != 0 {
		t.Fatalf("service install: %s", errOut)
	}
	raw, err := os.ReadFile(filepath.Join(home, ".config", "systemd", "user", "aipm.service"))
	if err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(home, ".aipm", "server.out")
	for _, want := range []string{
		`ExecStart="/opt/aipm/bin/aipm" serve --addr "127.0.0.1:7717" --data "` + filepath.Join(home, ".aipm") + `" --logs "` + filepath.Join(cwd, "logs") + `"`,
		"WorkingDirectory=" + cwd + "\n",
		`Environment="PATH=/opt/homebrew/bin:/usr/bin"` + "\n",
		"StandardOutput=append:" + output + "\n",
		"StandardError=append:" + output + "\n",
		"Restart=always",
		"WantedBy=default.target",
	} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("the unit should contain %q:\n%s", want, raw)
		}
	}
	// Enabling starts a service but leaves one alone that runs already, with its old flags:
	// installing it again with other ones must restart it.
	want := "systemctl --user daemon-reload\nsystemctl --user enable aipm.service\nsystemctl --user restart aipm.service"
	if strings.Join(r.calls, "\n") != want {
		t.Fatalf("systemctl calls:\n%s", strings.Join(r.calls, "\n"))
	}
	// systemd does not make the directory of the output: without it the service cannot start.
	if info, err := os.Stat(filepath.Dir(output)); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("the data directory must be there before the service starts, for its owner only: %v %v", info, err)
	}
	// A user service ends with the user's last login, which nobody expects of a server.
	for _, want := range []string{output, "last login", "loginctl enable-linger"} {
		if !strings.Contains(out, want) {
			t.Errorf("the output should mention %q:\n%s", want, out)
		}
	}
	if _, out, _ := runService(t, t.TempDir(), cwd, "darwin", &fakeRunner{}, "install"); strings.Contains(out, "loginctl") {
		t.Errorf("macOS has no loginctl:\n%s", out)
	}
}

// Without a login session of its own (sudo, a container) a user has no systemd to talk to. A unit
// left behind would have "aipm service status" say that the service is installed.
func TestAFailedInstallationOnLinuxLeavesNoService(t *testing.T) {
	home := t.TempDir()
	r := &fakeRunner{fail: map[string]string{"systemctl --user daemon-reload": "Failed to connect to bus: No such file or directory"}}
	code, _, errOut := runService(t, home, t.TempDir(), "linux", r, "install")
	if code != 1 || !strings.Contains(errOut, "Failed to connect to bus") || !strings.Contains(errOut, "login session") {
		t.Fatalf("install: %d %q", code, errOut)
	}
	unit := filepath.Join(home, ".config", "systemd", "user", "aipm.service")
	if _, err := os.Stat(unit); !os.IsNotExist(err) {
		t.Fatalf("the unit is still there: %v", err)
	}
	// One that was there before keeps its own.
	writeFiles(t, filepath.Dir(unit), map[string]string{"aipm.service": "the old one"})
	runService(t, home, t.TempDir(), "linux", r, "install")
	if raw, _ := os.ReadFile(unit); string(raw) != "the old one" {
		t.Fatalf("the unit that worked before was replaced: %q", raw)
	}
}

// systemd gives % a meaning everywhere, quotes and backslashes one in a list of words, and $ one
// in arguments. A directory may have any of them in its name.
func TestTheLinuxUnitKeepsUnusualPathsAsTheyAre(t *testing.T) {
	base := t.TempDir()
	bin, cwd := filepath.Join(base, "5% off", "aipm"), filepath.Join(base, `R&D 100%h $HOME "new" a\b`)
	for _, dir := range []string{filepath.Dir(bin), cwd} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	env := map[string]string{"HOME": base, "PATH": "/my tools/100%/bin:/usr/bin"}
	// The data directory is given relative to where the command runs; a unit needs it absolute.
	if code := Run(Env{Args: []string{"service", "print", "--data", "my data"}, Stdout: &out, Stderr: &errb, Cwd: cwd,
		Getenv: func(k string) string { return env[k] }, Executable: bin, GOOS: "linux"}); code != 0 {
		t.Fatalf("service print: %d %q", code, errb.String())
	}
	raw := base + `/R&D 100%%h $HOME "new" a\b`
	arg := base + `/R&D 100%%h $$HOME \"new\" a\\b`
	for _, want := range []string{
		`ExecStart="` + base + `/5%% off/aipm" serve --addr "127.0.0.1:7717" --data "` + arg + `/my data" --logs "` + arg + `/logs"` + "\n",
		"WorkingDirectory=" + raw + "\n",
		`Environment="PATH=/my tools/100%%/bin:/usr/bin"` + "\n",
		"StandardOutput=append:" + raw + "/my data/server.out\n",
		"StandardError=append:" + raw + "/my data/server.out\n",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the unit should contain %q:\n%s", want, out.String())
		}
	}
	analyze, err := exec.LookPath("systemd-analyze")
	if err != nil {
		return
	}
	unit := filepath.Join(base, "aipm.service")
	if err := os.WriteFile(unit, out.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	// Other units of the machine may have complaints of their own.
	said, _ := exec.Command(analyze, "--user", "verify", unit).CombinedOutput()
	if strings.Contains(string(said), "aipm.service") {
		t.Errorf("systemd does not take the unit as it is: %s\n%s", said, out.String())
	}
}

func TestServicePrintWritesNothingAndOtherSystemsAreRefused(t *testing.T) {
	home, r := t.TempDir(), &fakeRunner{}
	code, out, _ := runService(t, home, t.TempDir(), "darwin", r, "print")
	if code != 0 || !strings.Contains(out, "<key>ProgramArguments</key>") || len(r.calls) != 0 {
		t.Fatalf("service print: %d %q %v", code, out, r.calls)
	}
	if _, err := os.Stat(filepath.Join(home, "Library")); err == nil {
		t.Fatal("print must not write anything")
	}
	if code, _, errOut := runService(t, home, t.TempDir(), "windows", r, "install"); code != 1 || !strings.Contains(errOut, "macOS and Linux") {
		t.Fatalf("an unsupported system should be explained: %d %q", code, errOut)
	}
	if code, _, errOut := runService(t, home, t.TempDir(), "darwin", r); code != 2 || !strings.Contains(errOut, "usage") {
		t.Fatalf("service without a verb should print usage: %d %q", code, errOut)
	}
}

// The service starts the server the way it was asked for, remote mode included: the flags
// reach the service definition, certificate paths are made absolute, and an address
// the server would refuse is refused now instead of restarting forever.
func TestServiceKeepsTheRemoteModeFlags(t *testing.T) {
	cwd := t.TempDir()

	code, out, errOut := runService(t, t.TempDir(), cwd, "darwin", &fakeRunner{}, "print", "--addr", "0.0.0.0:7717", "--plain-http", "--auth")
	if code != 0 {
		t.Fatalf("service print with --plain-http: %d %q", code, errOut)
	}
	if !strings.Contains(out, "<string>0.0.0.0:7717</string>") || !strings.Contains(out, "<string>--plain-http</string>") ||
		!strings.Contains(out, "<string>--auth</string>") {
		t.Fatalf("the launch agent must start the server with --plain-http and --auth:\n%s", out)
	}

	code, out, errOut = runService(t, t.TempDir(), cwd, "linux", &fakeRunner{}, "print", "--addr", "0.0.0.0:7717",
		"--tls-cert", "c.pem", "--tls-key", "/etc/aipm/k.pem")
	if code != 0 {
		t.Fatalf("service print with TLS: %d %q", code, errOut)
	}
	want := `--tls-cert "` + filepath.Join(cwd, "c.pem") + `" --tls-key "/etc/aipm/k.pem"`
	if !strings.Contains(out, want) {
		t.Fatalf("the unit must start the server with its certificate (%s):\n%s", want, out)
	}

	// Turned off is off.
	code, out, _ = runService(t, t.TempDir(), cwd, "darwin", &fakeRunner{}, "print", "--auth=false")
	if code != 0 || strings.Contains(out, "--auth") {
		t.Fatalf("--auth=false must not reach the service: %d\n%s", code, out)
	}

	// What the server would refuse is refused before anything is written or started.
	home, r := t.TempDir(), &fakeRunner{}
	code, _, errOut = runService(t, home, cwd, "darwin", r, "install", "--addr", "0.0.0.0:7717")
	if code != 1 || !strings.Contains(errOut, "--tls-cert") || len(r.calls) != 0 {
		t.Fatalf("an address the server refuses must be refused at install: %d %q %v", code, errOut, r.calls)
	}
	if _, err := os.Stat(filepath.Join(home, "Library", "LaunchAgents", "dev.aipm.server.plist")); err == nil {
		t.Fatal("a refused service must not be written")
	}

	// With TLS the service is reached over https.
	code, out, errOut = runService(t, t.TempDir(), cwd, "darwin", &fakeRunner{}, "install", "--addr", "0.0.0.0:7717",
		"--tls-cert", "c.pem", "--tls-key", "k.pem")
	if code != 0 || !strings.Contains(out, "https://127.0.0.1:7717") {
		t.Fatalf("install with TLS should name the https address: %d %q\n%s", code, errOut, out)
	}
}

// The public address reaches the service too, from the flag or the environment, and a wrong
// one is refused before anything is written.
func TestServiceKeepsThePublicAddress(t *testing.T) {
	code, out, errOut := runService(t, t.TempDir(), t.TempDir(), "linux", &fakeRunner{}, "print", "--auth", "--public-url", "https://AIPM.example.com/")
	if code != 0 || !strings.Contains(out, `--auth --public-url "https://aipm.example.com"`) {
		t.Fatalf("service print --public-url: %d %q\n%s", code, errOut, out)
	}

	var printed, errb bytes.Buffer
	env := map[string]string{"HOME": t.TempDir(), "AIPM_PUBLIC_URL": "https://aipm.example.com"}
	if code := Run(Env{Args: []string{"service", "print", "--auth"}, Stdout: &printed, Stderr: &errb, Cwd: t.TempDir(), GOOS: "darwin",
		Getenv: func(k string) string { return env[k] }, Executable: "/opt/aipm/bin/aipm"}); code != 0 ||
		!strings.Contains(printed.String(), "<string>--public-url</string>\n\t\t<string>https://aipm.example.com</string>") {
		t.Fatalf("service print with AIPM_PUBLIC_URL: %d %q\n%s", code, errb.String(), printed.String())
	}

	home, r := t.TempDir(), &fakeRunner{}
	code, _, errOut = runService(t, home, t.TempDir(), "linux", r, "install", "--auth", "--public-url", "nonsense")
	if code != 1 || !strings.Contains(errOut, "--public-url") || len(r.calls) != 0 {
		t.Fatalf("a wrong public address: %d %q %v", code, errOut, r.calls)
	}

	code, out, _ = runService(t, t.TempDir(), t.TempDir(), "linux", &fakeRunner{}, "install", "--auth", "--public-url", "https://aipm.example.com")
	if code != 0 || !strings.Contains(out, "https://aipm.example.com") {
		t.Fatalf("service install should name the public address: %d\n%s", code, out)
	}
}
