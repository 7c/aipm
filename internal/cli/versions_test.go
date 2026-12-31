package cli

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// What people see of a version that is no release is a long string. It is put in words.
func TestWhatAVersionSays(t *testing.T) {
	for raw, want := range map[string]string{
		"0.2.0":                               "",
		"0.2.0-dev+1a2b3c4":                   "on the way to 0.2.0: commit 1a2b3c4",
		"0.2.0-dev+1a2b3c4.changed":           "on the way to 0.2.0: commit 1a2b3c4 with changes",
		"0.2.0-dev":                           "on the way to 0.2.0",
		"0.1.1-0.20260102030405-0123456789ab": "after 0.1.0: commit 0123456 of 2026-01-02",
		"0.1.1-0.20260102030405-0123456789ab+dirty": "after 0.1.0: commit 0123456 of 2026-01-02 with changes",
		"0.0.0-20260102030405-0123456789ab":         "before the first version: commit 0123456 of 2026-01-02",
		"0.2.0-rc.1.0.20260102030405-0123456789ab":  "after 0.2.0-rc.1: commit 0123456 of 2026-01-02",
		"0.2.0-rc.1": "a try of 0.2.0",
		"dev":        "built by hand, without a number",
		"":           "built by hand, without a number",
		"test":       "built by hand, without a number",
	} {
		if got := readVersion(raw).Words(); got != want {
			t.Errorf("%q: %q, want %q", raw, got, want)
		}
	}
}

// "Older" and "newer" are only said when it is certain: who is told to update and is not better
// off after it goes round in circles.
func TestWhichVersionIsNewer(t *testing.T) {
	const january, june = "0.1.1-0.20260102030405-0123456789ab", "0.1.1-0.20260602030405-ba9876543210"
	for _, c := range []struct {
		a, b string
		want comparison
	}{
		{"0.2.0", "0.2.0", same},
		{"0.2.0", "0.1.0", newer},
		{"0.10.0", "0.9.0", newer},
		{"0.2.0", "0.2.0-dev+1a2b3c4", newer},
		{"0.2.0-dev+1a2b3c4", "0.1.0", newer},
		{"0.2.0-dev+1a2b3c4", "0.3.0", older},
		{"0.3.0-dev+1a2b3c4", "0.2.0-dev+5d6e7f8", newer},
		{"0.2.0-dev+1a2b3c4", "0.2.0-dev+1a2b3c4", same},
		{"0.2.0-dev+1a2b3c4.changed", "0.2.0-dev+1a2b3c4.changed", same},
		{"0.2.0-dev+1a2b3c4.changed", "0.2.0-dev+1a2b3c4", different},
		{"0.2.0-dev+1a2b3c4", "0.2.0-dev+5d6e7f8", different},
		{june, january, newer},
		{january, "0.1.0", newer},
		{january, "0.2.0", older},
		{january, "0.1.1", older},
		{"0.2.0-dev+1a2b3c4", january, different}, // both between 0.1.0 and 0.2.0
		{"0.1.0-dev+1a2b3c4", january, older},
		{"0.1.1-dev+0123456", january, same}, // the same commit, named twice
		{"0.2.0-rc.1", "0.2.0", older},
		{"0.2.0-rc.1", "0.1.0", newer},
		{"0.2.0-rc.1", "0.2.0-dev+1a2b3c4", different},
		{"dev", "0.2.0", unclear},
		{"dev", "dev", unclear}, // two builds without a number may be anything
		{"", "0.2.0", unclear},
	} {
		back := map[comparison]comparison{same: same, older: newer, newer: older, different: different, unclear: unclear}[c.want]
		if got := compareVersions(c.a, c.b); got != c.want {
			t.Errorf("%s against %s: %v, want %v", c.a, c.b, got, c.want)
		}
		if got := compareVersions(c.b, c.a); got != back {
			t.Errorf("%s against %s: %v, want %v", c.b, c.a, got, back)
		}
	}
}

// aServer answers like an AIPM server of this version.
func aServer(t *testing.T, version string) string { return aServerWith(t, version, "") }

// aServerWith is a server that also says which command is enough for its agents, as servers do
// since a machine counts as behind only when the agents' side changed.
func aServerWith(t *testing.T, version, enough string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api/v1/health" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		health := map[string]any{"status": "ok", "version": version, "time": time.Now()}
		if enough != "" {
			health["enough"] = enough
		}
		_ = json.NewEncoder(w).Encode(health)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

const pluginList = `[{"id":"other@somewhere","version":"1.0.0","enabled":true},{"id":"aipm@aipm-local","version":"0.0.9","enabled":true,"folderVersion":"VERSION"}]`

// aMachine is a computer with Claude Code and Codex, where this aipm has version 0.2.0.
func aMachine(t *testing.T, server string, args ...string) *machine {
	t.Helper()
	m := (&remoteFixture{t: t, home: t.TempDir(), dir: t.TempDir()}).machine(args...)
	m.e.Version, m.env["AIPM_URL"], m.env["HOME"] = "0.2.0", server, t.TempDir()
	m.e.LookPath = installed
	m.runner.says = map[string]string{"/usr/bin/claude --version": "2.1.323 (Claude Code)", "/usr/bin/codex --version": "codex-cli 0.167.0",
		"/usr/bin/aipm --version": "aipm 0.2.0", "/usr/bin/claude plugin list --json": "[]"}
	return m
}

func (m *machine) run() *machine {
	m.t.Helper()
	*m.out, *m.err = screen{}, screen{}
	m.start().ends(0)
	return m
}

func (m *machine) never(words ...string) {
	m.t.Helper()
	for _, word := range words {
		if strings.Contains(m.out.String()+m.err.String(), word) {
			m.t.Errorf("the output should not say %q:\n%s%s", word, m.out, m.err)
		}
	}
}

func TestInstallClaudeSaysTheVersions(t *testing.T) {
	m := aMachine(t, aServer(t, "0.2.0"), "install", "claude").run()
	m.says("VERSIONS\n", "this aipm    0.2.0\n", "/opt/aipm/bin/aipm\n", "plugin       0.2.0, new here\n", "Claude Code  2.1.323\n",
		"server       0.2.0, the same as this command\n", m.env["AIPM_URL"])
	m.never("updated", "WHAT TO DO")

	has := func(version string) {
		m.runner.says["/usr/bin/claude plugin list --json"] = strings.ReplaceAll(pluginList, "VERSION", version)
	}
	has("0.2.0")
	m.run().says("plugin       0.2.0, as before\n")

	m.e.Version = "0.3.0-dev+1a2b3c4"
	m.run().says("this aipm    0.3.0-dev+1a2b3c4\n", "on the way to 0.3.0: commit 1a2b3c4\n", "plugin       0.3.0-dev+1a2b3c4, updated from 0.2.0\n")

	// Going back is no update.
	m.e.Version = "0.1.0"
	has("0.3.0-dev+1a2b3c4")
	m.run().says("plugin       0.1.0, before it was 0.3.0-dev+1a2b3c4\n")

	// The files stay behind when the plugin is removed, so they do not say that it is there.
	m.runner.says["/usr/bin/claude plugin list --json"] = "[]"
	m.run().says("plugin       0.1.0, new here\n")

	// A Claude Code that does not say what it has: the files are all there is to go by.
	delete(m.runner.says, "/usr/bin/claude plugin list --json")
	m.run().says("plugin       0.1.0, as before\n")
}

func TestInstallSaysWhatIsOutOfStep(t *testing.T) {
	for name, c := range map[string]struct {
		server string
		says   []string
		never  []string
	}{
		"an older server on this machine": {"0.1.0", []string{"0.1.0, older than this command", "WHAT TO DO", "Restart the server"}, []string{"go install"}},
		"a newer server":                  {"0.3.0", []string{"0.3.0, newer than this command", "go install github.com/7c/aipm/cmd/aipm@v0.3.0", "set up your agents again"}, nil},
		"a newer server between versions": {"0.2.1-0.20260102030405-0123456789ab", []string{"newer than this command", "after 0.2.0", "go install github.com/7c/aipm/cmd/aipm@0123456789ab"}, nil},
		// What others can get is not known here, so nobody is sent anywhere.
		"a newer build of its own": {"0.3.0-dev+1a2b3c4", []string{"newer than this command", "on the way to 0.3.0"}, []string{"go install", "WHAT TO DO"}},
	} {
		t.Run(name, func(t *testing.T) {
			m := aMachine(t, aServer(t, c.server), "install", "claude").run()
			m.says(c.says...)
			m.never(c.never...)
		})
	}

	m := aMachine(t, "http://127.0.0.1:1", "install", "claude").run()
	m.says("server       not answering\n", "http://127.0.0.1:1\n", "aipm service install")

	m = aMachine(t, "https://aipm.example.invalid", "install", "claude").run()
	m.says("server       not answering\n", "https://aipm.example.invalid\n")
	m.never("aipm service install") // that would make another one, here

	// Two builds on the way to the same version: nobody knows which is newer, so nothing says so.
	m = aMachine(t, aServer(t, "0.2.0-dev+5d6e7f8"), "install", "claude")
	m.e.Version = "0.1.1-0.20260102030405-0123456789ab"
	m.run().says("another build than this command\n")
	m.never("older", "newer", "go install")
}

// Agents type "aipm". What starts then should be what was installed.
func TestInstallSaysWhenTypingAipmStartsAnother(t *testing.T) {
	m := aMachine(t, aServer(t, "0.2.0"), "install", "claude")
	m.runner.says["/usr/bin/aipm --version"] = "aipm 0.1.0"
	m.run().says("WHAT TO DO", "/usr/bin/aipm", "0.1.0")

	m = aMachine(t, aServer(t, "0.2.0"), "install", "claude")
	m.e.LookPath = func(name string) (string, error) {
		if name == "aipm" {
			return "", errors.New("not found")
		}
		return installed(name)
	}
	m.run().says("WHAT TO DO", "not on the PATH", "/opt/aipm/bin")

	// The same file under two names is one aipm.
	dir := t.TempDir()
	file, link := filepath.Join(dir, "aipm"), filepath.Join(dir, "link")
	if err := os.WriteFile(file, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	m = aMachine(t, aServer(t, "0.2.0"), "install", "claude")
	m.e.Executable = file
	m.e.LookPath = func(name string) (string, error) {
		if name == "aipm" {
			return link, nil
		}
		return installed(name)
	}
	m.runner.says[link+" --version"] = "aipm 0.1.0" // must not even be asked
	m.run().never("WHAT TO DO")
}

func TestInstallCodexSaysTheVersions(t *testing.T) {
	m := aMachine(t, aServer(t, "0.2.0"), "install", "codex").run()
	m.says("VERSIONS\n", "this aipm    0.2.0\n", "hooks+tools  0.2.0, new here\n", "Codex        0.167.0\n", "the same as this command\n")
	m.run().says("hooks+tools  0.2.0, as before\n")
	m.e.Version = "0.3.0"
	m.run().says("hooks+tools  0.3.0, updated from 0.2.0\n")

	// aipm 0.1.0 did not write down which version it was.
	config := filepath.Join(m.env["HOME"], ".codex", "config.toml")
	raw, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	var old []string
	for _, line := range strings.Split(string(raw), "\n") {
		if !strings.HasPrefix(line, "# version ") {
			old = append(old, line)
		}
	}
	if err := os.WriteFile(config, []byte(strings.Join(old, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}
	m.run().says("hooks+tools  0.3.0, updated from an earlier version\n")

	// Without Codex on the machine the files are still written; only its version is missing.
	delete(m.runner.says, "/usr/bin/codex --version")
	m.run().says("Codex        version not known\n")
}

func TestUninstallSaysWhichVersionIsGone(t *testing.T) {
	m := aMachine(t, aServer(t, "0.2.0"), "install", "claude").run()
	m.e.Version, m.e.Args = "0.3.0", []string{"uninstall", "claude"}
	m.run().says("AIPM 0.2.0 removed from Claude Code")
	m.e.Args = []string{"install", "codex"}
	m.run()
	m.e.Args = []string{"uninstall", "codex"}
	m.run().says("AIPM 0.3.0 removed from Codex")
}

func TestVersionShowsEverythingOnThisMachine(t *testing.T) {
	m := aMachine(t, aServer(t, "0.2.0"), "version").run()
	if !strings.HasPrefix(m.out.String(), "aipm 0.2.0\n") {
		t.Errorf("the first line is the version of this command:\n%s", m.out)
	}
	m.says("/opt/aipm/bin/aipm\n", "SERVER\n", "0.2.0, the same as this command\n", m.env["AIPM_URL"],
		"AGENTS ON THIS MACHINE\n", "Claude Code  2.1.323\n", "AIPM is not set up: aipm install claude\n", "Codex        0.167.0\n", "AIPM is not set up: aipm install codex\n")
	m.never("WHAT TO DO")
	if len(m.runner.calls) != 0 {
		t.Errorf("looking must change nothing: %v", m.runner.calls)
	}

	// Both are set up, with what an older aipm wrote.
	for _, agent := range []string{"claude", "codex"} {
		m.e.Version, m.e.Args = "0.1.0", []string{"install", agent}
		m.run()
	}
	m.runner.says["/usr/bin/claude plugin list --json"] = strings.ReplaceAll(pluginList, "VERSION", "0.1.0")
	m.e.Version, m.e.Args = "0.2.0", []string{"version"}
	m.run().says("AIPM plugin 0.1.0, older than this command\n", "AIPM hooks and tools 0.1.0, older than this command\n", "WHAT TO DO\n",
		"aipm install claude", "aipm install codex")

	// Set up with this version: nothing to do.
	for _, agent := range []string{"claude", "codex"} {
		m.e.Args = []string{"install", agent}
		m.run()
	}
	m.runner.says["/usr/bin/claude plugin list --json"] = strings.ReplaceAll(pluginList, "VERSION", "0.2.0")
	m.e.Args = []string{"version"}
	m.run().says("AIPM plugin 0.2.0, the same as this command\n", "AIPM hooks and tools 0.2.0, the same as this command\n")
	m.never("WHAT TO DO")

	// What a newer aipm wrote is not to be replaced by this one.
	m.e.Version = "0.1.0"
	m.run().says("AIPM plugin 0.2.0, newer than this command\n")
	m.never("aipm install claude", "aipm install codex")

	// A plugin that is switched off does nothing.
	m.e.Version = "0.2.0"
	m.runner.says["/usr/bin/claude plugin list --json"] = strings.ReplaceAll(strings.ReplaceAll(pluginList, "VERSION", "0.2.0"), `"enabled":true,"folder`, `"enabled":false,"folder`)
	m.run().says("AIPM plugin 0.2.0, switched off\n", "claude plugin enable aipm@aipm-local")
}

// What there is to do about the versions on a machine is the human's job (the human, 2026-12-30):
// an agent that asks is told so under it, and somebody who types the command is told nothing more.
func TestTheVersionCommandLeavesTheUpdateToTheHuman(t *testing.T) {
	const theirs = "All of this is the human's to do: updating AIPM is their job. Tell them; never do it by yourself, and do not offer to do it."
	m := aMachine(t, aServer(t, "0.3.0"), "version")
	m.run().says("WHAT TO DO\n", "go install github.com/7c/aipm/cmd/aipm@v0.3.0")
	m.never("the human's to do")

	// As the version tool.
	m.e.Via = "mcp"
	m.run().says("WHAT TO DO\n", "go install github.com/7c/aipm/cmd/aipm@v0.3.0", theirs)

	// Typed by an agent in its session.
	m.e.Via = ""
	m.env["CODEX_THREAD_ID"] = "t-1"
	m.run().says("WHAT TO DO\n", theirs)

	// With nothing to do, nothing is said about it.
	m = aMachine(t, aServer(t, "0.2.0"), "version")
	m.e.Via = "mcp"
	m.run().never("WHAT TO DO", "the human's to do")
}

// A server that is newer and changed only the board gives this command's agents nothing: then
// there is nothing to get, and the command says so instead of sending the human to update (the
// human, 2026-12-31: a machine counts as behind only when the agents' side changed).
func TestTheVersionCommandAsksForNoUpdateThatBringsAgentsNothing(t *testing.T) {
	// This command is 0.2.0. The server is 0.3.0 and says that 0.2.0 has all there is for agents.
	m := aMachine(t, aServerWith(t, "0.3.0", "0.2.0"), "version")
	m.e.Via = "mcp"
	m.run().says("SERVER\n", "0.3.0", "It gives agents nothing that this command lacks: for them nothing changed since 0.2.0. Nothing to update here.")
	m.never("go install github.com/7c/aipm/cmd/aipm@v0.3.0", "The server is newer than this command", "WHAT TO DO", "the human's to do")

	// It says an older command is enough too: the same.
	m = aMachine(t, aServerWith(t, "0.3.0", "0.1.0"), "version")
	m.run().never("go install github.com/7c/aipm/cmd/aipm@v0.3.0", "WHAT TO DO")

	// A server whose own version is what agents need: this command lacks something.
	m = aMachine(t, aServerWith(t, "0.3.0", "0.3.0"), "version")
	m.run().says("WHAT TO DO\n", "The server is newer than this command", "go install github.com/7c/aipm/cmd/aipm@v0.3.0")
	m.never("Nothing to update here")
	// One between the two: the same, with the server's version to get, which has it all.
	m = aMachine(t, aServerWith(t, "0.3.0", "0.2.5"), "version")
	m.run().says("go install github.com/7c/aipm/cmd/aipm@v0.3.0")

	// A server from before it said so, and one that says something that is no version: as ever.
	for _, enough := range []string{"", "soon"} {
		m = aMachine(t, aServerWith(t, "0.3.0", enough), "version")
		m.run().says("go install github.com/7c/aipm/cmd/aipm@v0.3.0")
	}
	// For a machine: what the server said is in what the command gives.
	m = aMachine(t, aServerWith(t, "0.3.0", "0.2.0"), "version", "--json")
	m.run().says(`"enough": "0.2.0"`, `"compared": "newer"`)
}

func TestVersionWithoutAgentsOrServer(t *testing.T) {
	m := aMachine(t, "http://127.0.0.1:1", "version")
	m.e.LookPath = func(string) (string, error) { return "", errors.New("not found") }
	m.run().says("aipm 0.2.0\n", "SERVER\n", "not answering\n", "http://127.0.0.1:1", "None of Claude Code, Codex and Antigravity was found")

	// Claude Code is there but says nothing of use: that is said, not guessed.
	m = aMachine(t, aServer(t, "0.2.0"), "version")
	m.runner.says = nil
	m.run().says("Claude Code  version not known\n", "Claude Code did not say whether AIPM is set up in it\n")
	m.never("aipm install claude")
}

// Scripts ask for the number only, and get one line.
func TestVersionForScripts(t *testing.T) {
	m := aMachine(t, aServer(t, "0.1.0"), "--version").run()
	if m.out.String() != "aipm 0.2.0\n" || len(m.runner.asked) != 0 {
		t.Errorf("aipm --version: %q, asked %v", m.out, m.runner.asked)
	}

	m = aMachine(t, aServer(t, "0.1.0"), "version", "--json")
	m.runner.says["/usr/bin/claude plugin list --json"] = strings.ReplaceAll(pluginList, "VERSION", "0.1.0")
	m.run()
	var got struct {
		Version, Executable string
		Server              struct {
			URL, Version, Compared string
			Answers                bool
		}
		Agents []struct {
			Agent, Program, Version string
			Found                   bool
			Aipm                    *struct {
				Version, Compared string
				SetUp             *bool `json:"set_up"`
				Enabled           *bool
			}
		}
	}
	if err := json.Unmarshal([]byte(m.out.String()), &got); err != nil {
		t.Fatalf("%v: %s", err, m.out)
	}
	if got.Version != "0.2.0" || got.Executable != "/opt/aipm/bin/aipm" || got.Server.URL != m.env["AIPM_URL"] || !got.Server.Answers ||
		got.Server.Version != "0.1.0" || got.Server.Compared != "older" || len(got.Agents) != 3 {
		t.Fatalf("aipm version --json: %s", m.out)
	}
	claude, codex := got.Agents[0], got.Agents[1]
	if claude.Agent != "claude" || !claude.Found || claude.Version != "2.1.323" || claude.Aipm == nil || claude.Aipm.SetUp == nil || !*claude.Aipm.SetUp ||
		claude.Aipm.Version != "0.1.0" || claude.Aipm.Compared != "older" {
		t.Errorf("claude: %s", m.out)
	}
	if codex.Agent != "codex" || codex.Aipm == nil || codex.Aipm.SetUp == nil || *codex.Aipm.SetUp {
		t.Errorf("codex: %s", m.out)
	}
	if ag := got.Agents[2]; ag.Agent != "antigravity" || ag.Program != "/usr/bin/agy" || ag.Aipm == nil || ag.Aipm.SetUp == nil || *ag.Aipm.SetUp {
		t.Errorf("antigravity: %s", m.out)
	}

	if code := Run(aMachine(t, "http://127.0.0.1:1", "version", "extra").e); code != 2 {
		t.Errorf("aipm version extra: exit %d, want 2", code)
	}
}

func TestConnectSaysWhichVersionTheServerHas(t *testing.T) {
	f := newRemoteFixture(t)
	m := f.machine("connect", f.url).start()
	f.approve()
	m.ends(0)
	m.says("the server runs aipm test")

	m = f.machine("connect").start()
	m.ends(0)
	m.says("version  test")
}

func TestServiceSaysWhichVersionAnswers(t *testing.T) {
	url := aServer(t, "0.1.0")
	addr := strings.TrimPrefix(url, "http://")
	m := aMachine(t, url, "service", "install", "--addr", addr)
	m.e.GOOS, m.e.HealthWait = "linux", 20*time.Millisecond
	m.run().says("The server is answering, version 0.1.0.", "This command is 0.2.0", "another aipm server")

	m.e.Args = []string{"service", "status", "--addr", addr}
	m.run().says("The server is answering at "+url+", version 0.1.0", "older than this command (0.2.0)", "systemctl --user restart aipm")
	m.e.GOOS = "darwin"
	m.e.Args = []string{"service", "install", "--addr", addr}
	m.run()
	m.e.Args = []string{"service", "status", "--addr", addr}
	m.run().says("launchctl kickstart -k gui/")

	m.e.Version = "0.1.0"
	m.run().says("version 0.1.0, the same as this command")
	m.never("restart", "kickstart")
}

// answers is a server elsewhere, as the commands see it.
type answers string

func (version answers) RoundTrip(r *http.Request) (*http.Response, error) {
	res := httptest.NewRecorder()
	res.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(res).Encode(map[string]any{"status": "ok", "version": string(version), "time": time.Now()})
	return res.Result(), nil
}

func TestAnOlderServerElsewhere(t *testing.T) {
	m := aMachine(t, "https://aipm.example.com", "version")
	m.e.Transport = answers("0.1.0")
	m.run().says("0.1.0, older than this command\n", "https://aipm.example.com\n", "Update aipm on its machine too")
	m.never("on this machine still runs")

	// Another build there is nobody's mistake.
	m.e.Version, m.e.Transport = "0.2.0-dev+1a2b3c4", answers("0.2.0-dev+5d6e7f8")
	m.runner.says["/usr/bin/aipm --version"] = "aipm 0.2.0-dev+1a2b3c4"
	m.run().says("another build than this command\n")
	m.never("WHAT TO DO")
}

// An entry the human wrote into config.toml stays as it is, so no version is ever written there,
// and nobody is asked to renew it for ever.
func TestVersionOfCodexSetUpByHand(t *testing.T) {
	m := aMachine(t, aServer(t, "0.2.0"), "install", "codex")
	config := filepath.Join(m.env["HOME"], ".codex", "config.toml")
	if err := writeFile(config, []byte("[mcp_servers.aipm]\ncommand = \"aipm\"\nargs = [\"mcp\"]\n")); err != nil {
		t.Fatal(err)
	}
	m.run()
	m.e.Args = []string{"version"}
	m.run().says("AIPM hooks and tools, version not known\n")
	m.never("WHAT TO DO")
}

// Who connects and then sets up an agent sees the server that was connected to, not the one
// the commands used before.
func TestSettingUpAfterConnectingNamesTheNewServer(t *testing.T) {
	f := newRemoteFixture(t)
	m := f.machine("connect", f.url)
	m.env["HOME"] = t.TempDir()
	m.e.LookPath = installed
	m.e.Stdin = strings.NewReader("y\nn\n")
	m.e.IsTerminal, m.e.ForgetTyped = func(any) bool { return true }, func(any) {}
	m.start()
	f.approve()
	m.ends(0)
	m.says("VERSIONS\n", "server       test, ", f.url)
	m.never("not answering", DefaultURL)
}

func TestAskingAProgram(t *testing.T) {
	script := filepath.Join(t.TempDir(), "agent")
	write := func(text string) {
		if err := os.WriteFile(script, []byte("#!/bin/sh\n"+text+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	a := newApp(Env{Getenv: func(string) string { return "" }})
	write("echo 'update available: 3.0.0' >&2; echo 'agent-cli v2.1.0-beta.1'")
	if got := a.programVersion(script); got != "2.1.0-beta.1" {
		t.Errorf("the version is what it says on stdout: %q", got)
	}
	write("echo 'no such option'")
	if got := a.programVersion(script); got != "" {
		t.Errorf("a program that does not say: %q", got)
	}

	// One that never ends is not waited for, and neither is what it started.
	old := askTimeout
	askTimeout = 100 * time.Millisecond
	defer func() { askTimeout = old }()
	write("sleep 30 & sleep 30")
	began := time.Now()
	if got := a.programVersion(script); got != "" || time.Since(began) > 10*time.Second {
		t.Errorf("a program that hangs: %q after %s", got, time.Since(began))
	}
}
