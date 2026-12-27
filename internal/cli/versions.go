package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/client"
	"github.com/7c/aipm/internal/integrations"
)

const versionUsage = "aipm version [--json]    (aipm --version prints one line, for scripts)"

// sourcePackage is what `go install` gets a command from.
const sourcePackage = "github.com/7c/aipm/cmd/aipm"

// ---- what a version says ----

type versionKind int

const (
	unnumbered versionKind = iota // built by hand, or a word that is no version
	released                      // 0.2.0
	tried                         // 0.2.0-rc.1
	onTheWay                      // 0.2.0-dev+1a2b3c4, what make builds between two versions
	between                       // 0.1.1-0.20260102030405-0123456789ab, what `go install …@main` builds
)

// aVersion is a version taken apart.
type aVersion struct {
	raw    string
	kind   versionKind
	number [3]int
	try    string // rc.1
	commit string
	at     string // when the commit was made, as 20060102150405
	// changed says that files differed from the commit.
	changed bool
}

var (
	versionForm = regexp.MustCompile(`^v?(\d{1,9})\.(\d{1,9})\.(\d{1,9})(?:-([0-9A-Za-z.-]+))?(?:\+([0-9A-Za-z.-]+))?$`)
	betweenForm = regexp.MustCompile(`^((?:(.+)\.)?0\.)?(\d{14})-([0-9a-f]{12})$`)
)

func readVersion(raw string) aVersion {
	v := aVersion{raw: raw}
	m := versionForm.FindStringSubmatch(raw)
	if m == nil {
		return v
	}
	for i := range v.number {
		v.number[i], _ = strconv.Atoi(m[i+1])
	}
	before, after := m[4], m[5]
	v.changed = after == "dirty" || strings.HasSuffix(after, ".changed")
	if b := betweenForm.FindStringSubmatch(before); b != nil {
		v.kind, v.try, v.at, v.commit = between, b[2], b[3], b[4]
		return v
	}
	switch before {
	case "":
		v.kind = released
	case "dev":
		v.kind, v.commit = onTheWay, strings.TrimSuffix(after, ".changed")
	default:
		v.kind, v.try = tried, before
	}
	return v
}

func (v aVersion) num() string { return fmt.Sprintf("%d.%d.%d", v.number[0], v.number[1], v.number[2]) }

// base is the version a commit between two versions comes after; ok is false when there was none.
func (v aVersion) base() (number [3]int, ok bool) {
	number = v.number
	if v.try != "" || number[2] == 0 {
		return number, false
	}
	number[2]--
	return number, true
}

// words says what the number does not say by itself; nothing for a plain version.
func (v aVersion) words() string {
	out, commit := "", ""
	if v.commit != "" {
		commit = ": commit " + v.commit[:min(7, len(v.commit))]
	}
	switch v.kind {
	case unnumbered:
		return "built by hand, without a number"
	case tried:
		out = "a try of " + v.num()
	case onTheWay:
		out = "on the way to " + v.num() + commit
	case between:
		out = "before the first version"
		if base, ok := v.base(); ok {
			out = "after " + aVersion{number: base}.num()
		} else if v.try != "" {
			out = "after " + v.num() + "-" + v.try
		}
		if at, err := time.Parse("20060102150405", v.at); err == nil {
			commit += " of " + at.Format("2006-01-02")
		}
		out += commit
	}
	if v.changed {
		out = strings.TrimSpace(out + " with changes")
	}
	return out
}

// ---- which one is newer ----

// comparison is how one version stands to another.
type comparison int

const (
	unclear   comparison = iota // one of them has no number
	different                   // not the same, and nobody can say which is newer
	same
	older
	newer
)

func (c comparison) String() string {
	return [...]string{"unclear", "different", "same", "older", "newer"}[c]
}

// toThis puts the comparison with this command in words.
func (c comparison) toThis() string {
	switch c {
	case same:
		return "the same as this command"
	case older:
		return "older than this command"
	case newer:
		return "newer than this command"
	case different:
		return "another build than this command"
	}
	return "without a number to compare"
}

// compareVersions says how a stands to b. Older and newer are only said when they are certain:
// who is told to update and is not better off after it goes round in circles.
func compareVersions(a, b string) comparison {
	x, y := readVersion(a), readVersion(b)
	if x.kind == unnumbered || y.kind == unnumbered {
		return unclear
	}
	sameCommit := len(x.commit) >= 7 && len(y.commit) >= 7 && x.commit[:7] == y.commit[:7]
	if x.raw == y.raw || sameCommit && !x.changed && !y.changed {
		return same
	}
	order := 0
	switch {
	case x.kind == onTheWay && y.kind == onTheWay:
		order = compareNumbers(x.number, y.number)
	case x.kind == onTheWay:
		order = orderOnTheWay(x, y)
	case y.kind == onTheWay:
		order = -orderOnTheWay(y, x)
	default:
		order = compareNumbers(x.number, y.number)
		if order == 0 {
			order = compareSameNumber(x, y)
		}
	}
	switch {
	case order < 0:
		return older
	case order > 0:
		return newer
	}
	return different
}

func compareNumbers(a, b [3]int) int {
	for i := range a {
		if a[i] != b[i] {
			return a[i] - b[i]
		}
	}
	return 0
}

// orderOnTheWay places a build on the way to a version, which came after every version before
// that one, beside any other kind. 0 is for when that is not enough to know.
func orderOnTheWay(dev, other aVersion) int {
	order := compareNumbers(dev.number, other.number)
	if other.kind == released && order == 0 {
		return -1
	}
	if base, ok := other.base(); other.kind == between && ok {
		// The commit came after base; whether before or after this build only base can tell.
		if compareNumbers(base, dev.number) >= 0 {
			return -1
		}
		return 0
	}
	if other.kind == between && order > 0 {
		return 0
	}
	return order
}

// compareSameNumber orders what leads to one number: commits, then tries, then the version.
func compareSameNumber(a, b aVersion) int {
	rank := func(v aVersion) int {
		switch {
		case v.kind == released:
			return 2
		case v.try != "":
			return 1
		}
		return 0
	}
	if rank(a) != rank(b) {
		return rank(a) - rank(b)
	}
	if a.kind == between && b.kind == between && a.try == b.try {
		return strings.Compare(a.at, b.at)
	}
	return 0
}

// ---- asking around ----

// askTimeout is how long another program may take to say something about itself.
var askTimeout = 10 * time.Second // a variable for the tests

// ask runs a program that only looks, and returns what it says on stdout.
func (a *app) ask(name string, args ...string) (string, error) {
	if a.RunCommand != nil {
		return a.RunCommand(name, args...)
	}
	ctx, cancel := context.WithTimeout(context.Background(), askTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

var numberForm = regexp.MustCompile(`^v?\d+(\.\d+)+\S*$`)

// programVersion asks a program for its version: "2.1.323 (Claude Code)", "codex-cli 0.167.0".
// It is empty when the program does not say.
func (a *app) programVersion(path string) string {
	said, err := a.ask(path, "--version")
	if err != nil {
		return ""
	}
	for _, word := range strings.Fields(said) {
		if numberForm.MatchString(word) {
			return strings.TrimPrefix(word, "v")
		}
	}
	return ""
}

// theServer is what the server at the address the commands use says about itself.
type theServer struct {
	URL      string `json:"url"`
	Answers  bool   `json:"answers"`
	Version  string `json:"version,omitempty"`
	Compared string `json:"compared,omitempty"`
}

func (a *app) askServer() theServer {
	server := theServer{URL: a.c.Base}
	var health gen.Health
	c := client.Client{Base: a.c.Base, Via: "cli", HTTP: a.httpc(3 * time.Second)}
	if err := c.Do(context.Background(), "GET", "/api/v1/health", nil, &health); err == nil && health.Version != "" {
		server.Answers, server.Version, server.Compared = true, health.Version, compareVersions(health.Version, a.Version).String()
	}
	return server
}

func (a *app) local(server theServer) bool { return isLoopbackHost(hostOf(server.URL)) }

// anotherAipm is what typing "aipm" starts when that is not this command: the path, empty when
// nothing is found, and its version, empty when it does not say. ok is true when all is well.
func (a *app) anotherAipm() (path, version string, ok bool) {
	lookPath := a.LookPath
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	path, err := lookPath("aipm")
	if err != nil {
		return "", "", false
	}
	this, err := a.executable()
	if err != nil {
		return path, "", true
	}
	if x, errX := os.Stat(path); errX == nil {
		if y, errY := os.Stat(this); errY == nil && os.SameFile(x, y) {
			return path, "", true
		}
	}
	if said, err := a.ask(path, "--version"); err == nil {
		if name, v, _ := strings.Cut(said, " "); name == "aipm" {
			version = strings.TrimSpace(v)
		}
	}
	return path, version, path == this || version == a.Version
}

// whatIsSetUp is what AIPM put into an agent. Nothing in SetUp means that nobody can say.
type whatIsSetUp struct {
	SetUp    *bool  `json:"set_up,omitempty"`
	Enabled  *bool  `json:"enabled,omitempty"`
	Version  string `json:"version,omitempty"`
	Compared string `json:"compared,omitempty"`
	// byHand says that the human wrote a part of it, which AIPM never replaces.
	byHand bool
}

func (w whatIsSetUp) is() bool  { return w.SetUp != nil && *w.SetUp }
func (w whatIsSetUp) off() bool { return w.Enabled != nil && !*w.Enabled }

// claudeSetUp asks Claude Code which version of the plugin it uses.
func (a *app) claudeSetUp(program string) whatIsSetUp {
	said, err := a.ask(program, "plugin", "list", "--json")
	if err != nil {
		return whatIsSetUp{}
	}
	var plugins []struct {
		ID, Version   string
		FolderVersion string // of the folder the plugin is read from, when it is read from one
		Enabled       *bool
	}
	if json.Unmarshal([]byte(said), &plugins) != nil {
		return whatIsSetUp{}
	}
	yes, no := true, false
	found := whatIsSetUp{SetUp: &no}
	for _, p := range plugins {
		if p.ID != integrations.PluginName+"@"+integrations.MarketplaceName || found.is() && !found.off() {
			continue
		}
		found = whatIsSetUp{SetUp: &yes, Enabled: p.Enabled, Version: p.Version}
		if p.FolderVersion != "" {
			found.Version = p.FolderVersion
		}
	}
	return found
}

// codexSetUp reads from the files of Codex what AIPM put there.
func (a *app) codexSetUp() whatIsSetUp {
	p := a.codexPaths()
	hooks, errH := readOrEmpty(p.hooks)
	config, errC := readOrEmpty(p.config)
	if errH != nil || errC != nil {
		return whatIsSetUp{}
	}
	setUp, version, ours := integrations.CodexSetUp(hooks, string(config))
	return whatIsSetUp{SetUp: &setUp, Version: version, byHand: !ours}
}

// anAgent is an agent as it is on this machine.
type anAgent struct {
	Agent   string       `json:"agent"`
	Found   bool         `json:"found"`
	Program string       `json:"program,omitempty"`
	Version string       `json:"version,omitempty"`
	Aipm    *whatIsSetUp `json:"aipm,omitempty"`
	name    string
	parts   string // what AIPM puts into it
}

// ---- showing it ----

// versionRow is one thing with a version: a line, and what belongs to it below.
type versionRow struct {
	name, version, remark string
	details               []string
}

// unknownVersion stands where a program did not say its version.
const unknownVersion = "version not known"

func (a *app) showVersions(rows []versionRow) {
	st := a.look()
	for _, r := range rows {
		version := st.bold(r.version)
		if r.version == "" {
			version = st.dim(unknownVersion)
		}
		if r.remark != "" {
			version += ", " + r.remark
		}
		fmt.Fprintf(a.Stdout, "  %-11s  %s\n", r.name, version)
		for _, d := range r.details {
			if d != "" {
				fmt.Fprintf(a.Stdout, "%15s%s\n", "", d)
			}
		}
	}
}

func (a *app) thisRow() versionRow {
	st := a.look()
	path, _ := a.executable()
	return versionRow{name: "this aipm", version: a.Version, details: []string{st.dim(readVersion(a.Version).words()), st.dim(path)}}
}

// compared says how something else stands to this command, in the colour of how good that is.
func (a *app) compared(version string) string {
	st, c := a.look(), compareVersions(version, a.Version)
	switch c {
	case same:
		return st.ok(c.toThis())
	case older, newer:
		return st.warn(c.toThis())
	}
	return c.toThis()
}

func (a *app) serverRow(server theServer) versionRow {
	st := a.look()
	if !server.Answers {
		return versionRow{name: "server", version: "not answering", details: []string{st.ref(server.URL)}}
	}
	return versionRow{name: "server", version: server.Version, remark: a.compared(server.Version),
		details: []string{st.dim(readVersion(server.Version).words()), st.ref(server.URL)}}
}

// serverAdvice says what to do about a server that is out of step, if anything can be done.
func (a *app) serverAdvice(server theServer) string {
	local := a.local(server)
	if !server.Answers {
		if local {
			return "No AIPM server answers at " + server.URL + ". If it is to run on this machine, start it with: aipm service install"
		}
		return ""
	}
	if server.Version == a.Version {
		return ""
	}
	switch c := compareVersions(server.Version, a.Version); {
	case c == newer:
		v, at := readVersion(server.Version), ""
		switch v.kind {
		case released, tried:
			at = "v" + strings.TrimPrefix(server.Version, "v")
		case between:
			at = v.commit
		}
		if at == "" || v.changed {
			return "" // a build of its own, which nobody else can get
		}
		return "The server is newer than this command. Get its version with: go install " + sourcePackage + "@" + at + "\nand then set up your agents again."
	case local && (c == older || c == different):
		return "The server on this machine still runs " + server.Version + ". Restart the server if you have just updated aipm."
	case c == older:
		return "The server runs the older " + server.Version + ". Update aipm on its machine too, and restart it there."
	}
	return ""
}

func (a *app) pathAdvice() string {
	path, version, ok := a.anotherAipm()
	this, _ := a.executable()
	switch {
	case ok:
		return ""
	case path == "":
		return "aipm is not on the PATH. Hooks and tools work, but an agent that types an aipm command finds nothing: add " + filepath.Dir(this) + " to the PATH."
	case version == "":
		return "Typing aipm starts another program: " + path
	}
	return "Typing aipm starts another one, version " + version + ": " + path + "\nUpdate that one too, or remove it."
}

func (a *app) showAdvice(advice ...string) {
	st, started := a.look(), false
	for _, text := range advice {
		if text == "" {
			continue
		}
		if !started {
			fmt.Fprintln(a.Stdout)
			st.section(a.Stdout, "WHAT TO DO", &started)
		}
		fmt.Fprintf(a.Stdout, "  %s\n", st.prose(strings.ReplaceAll(text, "\n", "\n  ")))
	}
}

// writtenBefore says what became of the version an agent was set up with before.
func (a *app) writtenBefore(setUp bool, before string) string {
	switch {
	case !setUp:
		return "new here"
	case before == "":
		return "updated from an earlier version"
	case before == a.Version:
		return "as before"
	case compareVersions(a.Version, before) == newer:
		return "updated from " + before
	}
	return "before it was " + before
}

// installed shows what runs and what is installed now, after an agent was set up.
func (a *app) showInstalled(agent, path, part, remark string) {
	var server theServer
	var version, advice string
	inParallel(func() { server = a.askServer() }, func() { advice = a.pathAdvice() }, func() {
		if path != "" {
			version = a.programVersion(path)
		}
	})
	program := versionRow{name: agent, version: version, details: []string{a.look().dim(path)}}
	if path == "" {
		program.version = "not found on this machine"
		if dir := a.antigravityApp(); agent == "Antigravity" && dir != "" {
			program.version, program.details = onlyTheApp, []string{a.look().dim(dir)}
		}
	}
	fmt.Fprintln(a.Stdout)
	a.look().section(a.Stdout, "VERSIONS", new(bool))
	a.showVersions([]versionRow{a.thisRow(), {name: part, version: a.Version, remark: remark}, program, a.serverRow(server)})
	a.showAdvice(a.serverAdvice(server), advice)
	fmt.Fprintln(a.Stdout)
}

func inParallel(steps ...func()) {
	var wg sync.WaitGroup
	for _, step := range steps {
		wg.Add(1)
		go func() {
			defer wg.Done()
			step()
		}()
	}
	wg.Wait()
}

// ---- aipm version ----

func (a *app) cmdVersion(args []string) error {
	flags, pos := parse(args)
	if len(pos) != 0 {
		return usageError(versionUsage)
	}
	agents := []*anAgent{{Agent: "claude", name: "Claude Code", parts: "plugin"}, {Agent: "codex", name: "Codex", parts: "hooks and tools"},
		{Agent: "antigravity", name: "Antigravity", parts: "plugin"}}
	var server theServer
	var onPath string
	steps := []func(){func() { server = a.askServer() }, func() { onPath = a.pathAdvice() }}
	for _, ag := range agents {
		path, _, err := a.findAgent(ag.Agent)
		ag.Found, ag.Program = err == nil, path
		if dir := a.antigravityApp(); err != nil && ag.Agent == "antigravity" && dir != "" {
			ag.Found, ag.Program, ag.Version, path = true, dir, onlyTheApp, ""
		}
		if !ag.Found {
			continue
		}
		steps = append(steps, func() {
			if path != "" {
				ag.Version = a.programVersion(path)
			}
		}, func() {
			setUp := a.codexSetUp
			switch ag.Agent {
			case "claude":
				setUp = func() whatIsSetUp { return a.claudeSetUp(path) }
			case "antigravity":
				setUp = func() whatIsSetUp { return a.antigravitySetUp(path) }
			}
			w := setUp()
			if w.is() && w.Version != "" {
				w.Compared = compareVersions(w.Version, a.Version).String()
			}
			ag.Aipm = &w
		})
	}
	inParallel(steps...)

	exe, _ := a.executable()
	if first(flags, "json") != "" {
		enc := json.NewEncoder(a.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(map[string]any{"version": a.Version, "executable": exe, "server": server, "agents": agents})
	}

	st := a.look()
	fmt.Fprintln(a.Stdout, st.heading("aipm"), a.Version)
	for _, d := range []string{readVersion(a.Version).words(), exe} {
		if d != "" {
			fmt.Fprintln(a.Stdout, "  "+st.dim(d))
		}
	}
	started := true
	st.section(a.Stdout, "SERVER", &started)
	if row := a.serverRow(server); true {
		line := st.bold(row.version)
		if row.remark != "" {
			line += ", " + row.remark
		}
		fmt.Fprintln(a.Stdout, "  "+line)
		for _, d := range row.details {
			if d != "" {
				fmt.Fprintln(a.Stdout, "  "+d)
			}
		}
	}
	st.section(a.Stdout, "AGENTS ON THIS MACHINE", &started)
	advice := []string{a.serverAdvice(server)}
	var rows []versionRow
	for _, ag := range agents {
		if !ag.Found {
			continue
		}
		line, todo := a.setUpLine(ag)
		rows = append(rows, versionRow{name: ag.name, version: ag.Version, details: []string{st.dim(ag.Program), line}})
		advice = append(advice, todo)
	}
	if len(rows) == 0 {
		fmt.Fprintln(a.Stdout, "  None of Claude Code, Codex and Antigravity was found.")
	}
	a.showVersions(rows)
	a.showAdvice(append(advice, onPath)...)
	return nil
}

// setUpLine says which version of AIPM an agent is set up with, and what to do about it.
func (a *app) setUpLine(ag *anAgent) (line, advice string) {
	st, w, install := a.look(), ag.Aipm, "aipm install "+ag.Agent
	what := "AIPM " + ag.parts
	switch {
	case w.SetUp == nil:
		return ag.name + " did not say whether AIPM is set up in it", ""
	case !w.is():
		return "AIPM is not set up: " + st.command(install), ""
	case w.off():
		on := "claude plugin enable " + integrations.PluginName + "@" + integrations.MarketplaceName
		if ag.Agent == "antigravity" {
			on = a.antigravityOn()
		}
		return what + " " + w.Version + ", " + st.warn("switched off"),
			"AIPM is switched off in " + ag.name + ", so its sessions report nothing. Switch it on with: " + on
	case w.Version == "" && w.byHand:
		return what + ", " + unknownVersion, ""
	case w.Version == "":
		line = what + " of " + st.warn("an earlier version")
	case w.Version == a.Version:
		return what + " " + w.Version + ", " + st.ok(same.toThis()), ""
	default:
		line = what + " " + w.Version + ", " + a.compared(w.Version)
		if compareVersions(w.Version, a.Version) == newer {
			return line, "" // this command would put an older one in its place
		}
	}
	return line, "What " + ag.name + " has of AIPM was written by another version. Renew it with: " + install
}
