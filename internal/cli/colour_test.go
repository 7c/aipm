package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/vaultapi/vaultsite"
)

var always = map[string]string{"AIPM_COLOR": "always"}

// painted says whether a word stands in the output with a colour of its own.
func painted(out, word string) bool {
	return regexp.MustCompile(`\x1b\[[0-9;]+m` + regexp.QuoteMeta(word) + `\x1b\[0m`).MatchString(out)
}

func TestHelpIsColouredForAPersonAndPlainWhenCaptured(t *testing.T) {
	f := newFixture(t)
	for _, args := range [][]string{nil, {"help"}, {"-h"}, {"--help"}, {"status", "--help"}} {
		if code, out, _ := f.run("", args...); code != 0 || out != usage {
			t.Errorf("aipm %v captured should be the help as it is written: %d %q", args, code, out)
		}
		code, out, _ := f.runWith(always, args...)
		if code != 0 || stripANSI(out) != usage {
			t.Fatalf("aipm %v in colour should say the same: %d\n%s", args, code, stripANSI(out))
		}
		for _, word := range []string{
			"Server", "On another machine than the server", "For agents", "Integration", "Item statuses:", "Environment:", // headings
			"aipm serve", "aipm token add", "list", "aipm mcp", "aipm project rename", // commands
			"--addr", "--json", "-m", // flags
			"127.0.0.1:7717", "<address>", `"New name"`, "key=Label", "<claude|codex|antigravity>", // what is filled in
			"in_progress", "blocked", "AIPM_TOKEN",
		} {
			if !painted(out, word) {
				t.Errorf("aipm %v should paint %q", args, word)
			}
		}
	}
}

// What a command does is there to be read: it stays in the colour of the terminal.
func TestExplanationsAreLeftAlone(t *testing.T) {
	st := style{on: true}
	for text, want := range map[string]string{
		"  aipm ack <id>   what it does":           "  " + st.command("aipm ack <id>") + "   what it does",
		`aipm serve [--auth]   ("a   b" is wrong)`: st.command("aipm serve [--auth]") + `   ("a   b" is wrong)`, // what was typed has a gap too
		"aipm login [--json]   once\n       to link this machine: aipm connect shop": st.command("aipm login [--json]") + "   once\n" +
			"       to link this machine: " + st.command("aipm connect shop"),
	} {
		if got := st.usage(text); got != want {
			t.Errorf("%s\n got %q\nwant %q", text, got, want)
		}
	}
}

// In a sentence only what is to be typed is painted, and neither the rest of the sentence nor
// a name in quotes that looks like a command.
func TestCommandsInASentence(t *testing.T) {
	st := style{on: true}
	connect := st.command("aipm connect https://a.example")
	for text, want := range map[string]string{
		"was it revoked? Ask again: aipm connect https://a.example":                    "was it revoked? Ask again: " + connect,
		"ask: aipm connect https://a.example (or there: aipm token add x); then go on": "ask: " + connect + " (or there: " + st.command("aipm token add x") + "); then go on",
		"Run `aipm wait` or open `AIPM.conf`.":                                         "Run `" + st.command("aipm wait") + "` or open `" + st.ref("AIPM.conf") + "`.",
		"Add one with: aipm todo add \"title\"":                                        "Add one with: " + st.command(`aipm todo add "title"`),
		`item "M9" not found in plan "Docs: aipm help in colour" (PL1)`:                `item "M9" not found in plan "Docs: aipm help in colour" (PL1)`,
		`"a \"b: aipm c" is not a date: use YYYY-MM-DD`:                                `"a \"b: aipm c" is not a date: use YYYY-MM-DD`,
		"name its port: AIPM_URL=http://127.0.0.1:1 aipm login":                        "name its port: " + st.command("AIPM_URL=http://127.0.0.1:1 aipm login"),
		"nothing to type: the aipm command and `code` (see: the help)":                 "nothing to type: the aipm command and `" + st.ref("code") + "` (see: the help)",
	} {
		if got := st.prose(text); got != want {
			t.Errorf("%s\n got %q\nwant %q", text, got, want)
		}
	}
}

// The colours are laid over the text: they never change, drop or add a letter of it.
func TestPaintingChangesNoLetter(t *testing.T) {
	texts := []string{usage, "", " ", "aipm", "aipm ", "  aipm", "[", "<", `"`, "`", "``", "`a", "--", "-", "a  b", "\n\n", "aipm item <path", `aipm say "open`,
		"aipm ask `x` <ä ö> [--ü]…", "Environment:", "Item statuses:", "Item statuses: nonsense, done",
		renameUsage, installUsage, loginUsage, connectUsage, serveUsage, serviceUsage, todoUsage, vaultUsage,
		"[AIPM] The human answered decision D1 for project \"Shop\" (0x1).\nQuestion: a?\nAnswer: b\n\nMessage id: msg_1. Act on it."}
	rnd := rand.New(rand.NewSource(7))
	pieces := []string{"aipm", " ", "  ", "   ", "\n", "[", "]", "<", ">", "|", " | ", "...", "--flag", "-m", `"`, "`", "word", "WORD", "0x12", "a/b", "é", "=", ":", "(", ")", "\t", "[AIPM]", "Answer:"}
	for i := 0; i < 3000; i++ {
		var b strings.Builder
		for n := rnd.Intn(14); n >= 0; n-- {
			b.WriteString(pieces[rnd.Intn(len(pieces))])
		}
		texts = append(texts, b.String())
	}
	on, off := style{on: true}, style{}
	for name, paint := range map[string]func(style, string) string{"help": style.help, "usage": style.usage, "command": style.command, "prose": style.prose,
		"answer": func(s style, t string) string {
			return s.message(gen.Message{Text: t, Body: t[len(t)/2:], DecisionId: ptr("d"), ItemTitle: ptr("x")})
		},
		"note": func(s style, t string) string { return s.message(gen.Message{Text: t}) }} {
		for _, text := range texts {
			if got := paint(off, text); got != text {
				t.Fatalf("%s without colour must return the text: %q became %q", name, text, got)
			}
			if got := stripANSI(paint(on, text)); got != text {
				t.Fatalf("%s changed the text: %q became %q", name, text, got)
			}
		}
	}
}

func TestWhatACommandLineIsMadeOf(t *testing.T) {
	st := style{on: true}
	cmd, flag, value := func(v string) string { return st.paint(v, cBold, cCyan) }, func(v string) string { return st.paint(v, cGreen) }, func(v string) string { return st.paint(v, cYellow) }
	for text, want := range map[string]string{
		"aipm token add <name>":            cmd("aipm token add") + " " + value("<name>"),
		"aipm item M2/P1 done":             cmd("aipm item") + " " + value("M2/P1") + " " + value("done"),
		"aipm project rename \"New name\"": cmd("aipm project rename") + " " + value(`"New name"`),
		"aipm item <path> [status]":        cmd("aipm item") + " " + value("<path>") + " " + st.dim("[") + value("status") + st.dim("]"),
		"aipm ack <id>...":                 cmd("aipm ack") + " " + value("<id>") + st.dim("..."),
		"aipm wait [--timeout SECONDS]":    cmd("aipm wait") + " " + st.dim("[") + flag("--timeout") + " " + value("SECONDS") + st.dim("]"),
		"aipm token [add <name> | list]":   cmd("aipm token") + " " + st.dim("[") + cmd("add") + " " + value("<name>") + " " + st.dim("|") + " " + cmd("list") + st.dim("]"),
		"aipm item P1 in_progress|done -m x": cmd("aipm item") + " " + value("P1") + " " + value("in_progress") + st.dim("|") + value("done") + " " +
			flag("-m") + " " + value("x"),
		"AIPM_URL=http://127.0.0.1:1 /opt/aipm login --data x": value("AIPM_URL=http://127.0.0.1:1") + " " + cmd("/opt/aipm login") + " " + flag("--data") + " " + value("x"),
		"claude plugin marketplace add /opt/aipm":              cmd("claude plugin marketplace add") + " " + value("/opt/aipm"),
		"aipm plan -f plan.json|-":                             cmd("aipm plan") + " " + flag("-f") + " " + value("plan.json") + st.dim("|") + value("-"),
		"aipm connect https://a.example --auth":                cmd("aipm connect") + " " + value("https://a.example") + " " + flag("--auth"),
	} {
		if got := st.command(text); got != want {
			t.Errorf("%s\n got %q\nwant %q", text, got, want)
		}
	}
}

// Each stream is judged by itself: what goes to a file stays plain although the other one is
// a terminal.
func TestErrorsAreColouredOnlyWhereTheyAreSeen(t *testing.T) {
	f := newFixture(t)
	cases := map[string]struct {
		args  []string
		code  int
		paint []string
	}{
		"a command that does not exist": {[]string{"frobnicate"}, 2, []string{"aipm:", "aipm serve", "--addr"}},
		"something is missing":          {[]string{"item"}, 2, []string{"usage:", "aipm item", "<path>", "--plan"}},
		"a usage of several lines":      {[]string{"todo", "add"}, 2, []string{"usage:", "aipm todo add", "--every"}},
		"something goes wrong":          {[]string{"plan", "-f", "nothing.json"}, 1, []string{"aipm:"}},
		"a command to type in an error": {[]string{"item", "M1", "done"}, 1, []string{"aipm:", "aipm project"}},
	}
	for name, c := range cases {
		dir := f.dir
		if strings.Contains(name, "usage") || strings.Contains(name, "goes wrong") {
			f.run("", "project", "--name", "Shop")
		} else {
			f.dir = filepath.Join(t.TempDir(), "unknown")
			os.MkdirAll(filepath.Join(f.dir, ".git"), 0o755)
		}
		code, _, plain := f.run("", c.args...)
		if code != c.code || strings.Contains(plain, "\x1b[") {
			t.Errorf("%s, captured: %d %q", name, code, plain)
		}
		_, _, coloured := f.runWith(always, c.args...)
		if stripANSI(coloured) != plain {
			t.Errorf("%s: colour changes the text\n%q\n%q", name, stripANSI(coloured), plain)
		}
		for _, word := range c.paint {
			if !painted(coloured, word) {
				t.Errorf("%s should paint %q: %q", name, word, coloured)
			}
		}
		f.dir = dir
	}

	// /dev/null is a character device, as a terminal is.
	terminal, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer terminal.Close()
	env := map[string]string{"TERM": "xterm", "AIPM_URL": f.url}
	getenv := func(k string) string { return env[k] }
	if !newStyle(getenv, terminal).on {
		t.Fatal("a terminal should get colour")
	}
	remote := newRemoteFixture(t)
	for _, args := range [][]string{{"frobnicate"}, {"item"}, {"connect", remote.url}} {
		var captured bytes.Buffer
		env["AIPM_HOME"], env["AIPM_TOKEN"] = t.TempDir(), "aipm_agt_not-for-this-server"
		signals := make(chan os.Signal, 1)
		signals <- os.Interrupt
		Run(Env{Args: args, Stdout: terminal, Stderr: &captured, Cwd: f.dir, Getenv: getenv, Version: "test", Signals: signals,
			Hostname: func() (string, error) { return "mac", nil }, PairRetry: time.Millisecond, StdinWait: time.Millisecond})
		if captured.Len() == 0 || strings.Contains(captured.String(), "\x1b[") {
			t.Errorf("aipm %v: errors that go to a file must be plain text: %q", args, captured.String())
		}
	}
}

// What differs from one run to the next, so that two runs can be compared.
var changing = []struct {
	re *regexp.Regexp
	by string
}{
	{regexp.MustCompile(`(127\.0\.0\.1|localhost):\d+`), "ADDRESS"},
	{regexp.MustCompile(`0x[0-9a-f]+`), "HANDLE"},
	{regexp.MustCompile(`\b(req|srv|acc|pkg)_[0-9a-f]+`), "${1}_ID"},
	{regexp.MustCompile(`/[^\s']*/(TestEveryCommand[^/\s']*)/\d+`), "DIR"},
	{regexp.MustCompile(`\b(msg|tok|agt|prj|plan|pic)_[0-9a-zA-Z]+`), "ID"},
	{regexp.MustCompile(`aipm_[a-z_]*[0-9a-f]{16,}`), "SECRET"},
	{regexp.MustCompile(`\b20\d\d-\d\d-\d\d\b`), "DAY"}, // the second run may begin after midnight
	{regexp.MustCompile(`\d\d:\d\d(:\d\d)?`), "TIME"},
	{regexp.MustCompile(`\b[0-9a-f]{6,}\b`), "ID"},
	{regexp.MustCompile(`[A-Z2-9]{4}-[A-Z2-9]{4}`), "CODE"},
	{regexp.MustCompile(` +`), " "}, // the event lines of the server are padded after the handle
}

// The two runs are made one after the other, by the real clock: when midnight lay between them,
// "added 2027-01-01" in the first was "added 2027-01-02" in the second, and the test failed once
// in a long while.
func TestTwoRunsAroundMidnightSayTheSame(t *testing.T) {
	before, after := " ☐ Update the dependencies (T1) every week · added 2027-01-01 23:59", " ☐ Update the dependencies (T1) every week · added 2027-01-02 00:00"
	if steady(before) != steady(after) {
		t.Errorf("%q and %q", steady(before), steady(after))
	}
	if got := steady("version 2027.1 of 12 things, 0x1f2e"); got != "version 2027.1 of 12 things, HANDLE" {
		t.Errorf("what is no day stays: %q", got)
	}
}

func steady(out string) string {
	for _, c := range changing {
		out = c.re.ReplaceAllString(out, c.by)
	}
	return out
}

type printedStep struct{ name, out string }

// everyCommand runs every command that prints something for a person, in the ways that print
// something different, and returns what each printed.
func everyCommand(t *testing.T, colour string) []printedStep {
	t.Helper()
	var steps []printedStep
	keep := func(name string, code, want int, out, errOut string) {
		t.Helper()
		if code != want {
			t.Fatalf("%s: exit %d, want %d: %s%s", name, code, want, out, errOut)
		}
		steps = append(steps, printedStep{name, out + errOut})
	}
	f := newFixture(t)
	on := map[string]string{"AIPM_COLOR": colour}
	run := func(want int, args ...string) string {
		t.Helper()
		code, out, errOut := f.runWith(on, args...)
		keep(strings.Join(args, " "), code, want, out, errOut)
		return out
	}
	file := func(name, text string) string {
		path := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}

	run(0, "help")
	run(0, "version")
	run(0, "open")
	run(1, "status") // not registered
	run(0, "project", "--name", "Shop")
	run(0, "project", "--name", "Another", "--stack", "go")
	run(0, "project", "rename", "Corner shop")
	run(0, "project", "rename", "Corner shop")
	run(0, "status") // no plan yet
	plan := file("plan.json", `{"title":"Stripe migration","goal":"Move billing","items":[{"ref":"M1","title":"Schema changes","status":"done"},
		{"ref":"M2","title":"Refund flow","children":[{"ref":"P1","title":"Refund endpoint"}]}]}`)
	run(0, "plan", "-f", plan)
	run(0, "plan", "-f", plan, "--revise", "PL1")
	run(0, "item", "M2/P1", "in_progress", "-m", "started")
	run(0, "item", "M2/P1", "-m", "a note only")
	run(0, "ground") // no server yet
	run(0, "line")
	run(0, "line", "install")
	run(0, "line", "install") // there already
	run(0, "line", "uninstall")
	run(0, "line", "uninstall") // not there
	if _, err := f.svc.HandleHook(context.Background(), "claude", gen.HookRequest{Native: map[string]any{"hook_event_name": "PreToolUse", "session_id": "abc", "cwd": f.dir},
		Ctx: gen.HookContext{Cwd: f.dir, Root: &f.dir, Servers: &[]gen.ServerReached{{Name: "db1.example.com"}}}}); err != nil {
		t.Fatal(err)
	}
	run(0, "ground")
	run(0, "ground", "db1.example.com")
	run(0, "rules") // there are none yet
	saveHouseRules(t, f, rule("", "Commit after every tested step", "Small ones.", 0, gen.Everyone), rule("", "Use the task list", "", 0, gen.Agents, "codex"))
	run(0, "rules")
	run(0, "rules", "sync") // on the board only
	f.keepRules(t, gen.RulesKeptRepository)
	run(0, "rules", "sync")
	run(0, "status") // with house rules
	run(0, "rules", "sync")
	run(1, "rules", "install", "codex") // not there
	if err := os.MkdirAll(filepath.Join(f.home, ".codex"), 0o755); err != nil {
		t.Fatal(err)
	}
	run(0, "rules", "install", "codex")
	run(0, "rules", "install", "codex")
	run(0, "rules", "uninstall")
	run(0, "rules", "uninstall", "codex")
	run(0, "resolve", "P1")
	run(0, "resolve", "nothing like it")
	run(0, "inbox")
	run(3, "wait", "--timeout", "1")
	run(0, "ask", "Keep v1?", "--item", "M2", "--option", "keep=Keep", "--option", "drop=Drop", "--recommend", "drop")
	ctx := context.Background()
	projects, err := f.svc.ListProjects(ctx, false)
	if err != nil || len(projects) != 1 {
		t.Fatalf("projects: %v %v", projects, err)
	}
	if _, err := f.svc.AnswerDecision(ctx, projects[0].Handle+"/D1", gen.DecisionAnswer{Option: ptr("drop"), Text: ptr("go on")}); err != nil {
		t.Fatal(err)
	}
	run(0, "wait", "--timeout", "5")
	inbox := run(0, "inbox")
	run(0, "status")
	id := regexp.MustCompile(`msg_\w+`).FindString(stripANSI(inbox))
	run(0, "ack", id)
	pic, err := f.svc.AddPicture(ctx, projects[0].Handle, bytes.NewReader(onePixel))
	if err != nil {
		t.Fatal(err)
	}
	run(0, "picture", pic.Id)
	run(1, "picture", "pic_nothere")
	run(0, "ask", "Which limit?", "--option", "day=Per day")
	run(0, "ask", "Which colour?")
	run(0, "close", "D2", "--option", "day", "--answer", "but stop at 300")
	run(0, "close", "D3", "--not-needed")
	run(0, "todo")
	run(0, "todo", "add", "Update the dependencies", "--every", "weekly")
	run(0, "todo", "add", "Give me the staging key", "--for", "system", "--meta", "file=README.md")
	run(0, "todo")
	run(0, "todo", "done", "T1")
	run(0, "todo", "reopen", "T1")
	run(0, "todo", "edit", "T2", "--title", "Hand over the staging key")
	run(0, "todo", "done", "T2")
	run(0, "todo", "rm", "T1")
	run(0, "todo", "--all")
	run(0, "todo", "sync", "-f", file("todos.json", `{"todos":[{"ref":"a","title":"Write the notes"}]}`))
	run(0, "vault")
	site := vaultsite.New(t)
	site.Offer("Statistics", "Look at the numbers", 48)
	if _, err := f.svc.ConnectVault(ctx, gen.VaultConnect{Address: site.URL, Key: site.Key}); err != nil {
		t.Fatal(err)
	}
	run(0, "vault", "ask", "look-at-the-numbers", "--hours", "2", "--reason", "Compare November")
	run(0, "vault", "ask", "look-at-the-numbers", "--hours", "2", "--reason", "Compare November")
	asked, err := f.svc.ProjectVault(ctx, projects[0].Handle)
	if err != nil || len(asked.Asks) != 2 {
		t.Fatalf("%+v %v", asked, err)
	}
	site.MakeByHand(site.Approve(asked.Asks[1].Id), vaultgen.Values{"user": "guest"})
	run(0, "vault")
	run(0, "vault", "admin", "guide")
	if code, _, errOut := f.run(site.CoAdminWith("Night shift", mayGrant(4, 1))+"\n", "vault", "admin", "connect", site.URL); code != 0 {
		t.Fatal(errOut)
	}
	run(0, "vault", "admin")
	run(0, "vault", "admin", "services")
	run(0, "vault", "admin", "wait")
	run(3, "vault", "admin", "wait", "--timeout", "1")
	run(0, "vault", "end", "V1")
	run(0, "vault", "end", "V2")
	run(0, "vault")
	run(2, "vault", "run", "V1")
	run(0, "security", "report", "The parser runs code from a crafted archive", "--severity", "high", "--kind", "package", "--ecosystem", "npm", "--name", "tarsplit", "--version", "2.4.1",
		"--stack", "node=22.3.0", "--details", "Unpacking an archive with a long path writes outside the folder.\n\n"+itIsNew)
	run(0, "security", "report", "The parser runs code from a crafted archive", "--severity", "high", "--kind", "package", "--ecosystem", "npm", "--name", "tarsplit", "--version", "2.4.1",
		"--stack", "node=22.3.0", "--details", "Unpacking an archive with a long path writes outside the folder.\n\n"+itIsNew)
	run(0, "security", "answer", "S1", "Version 2.4.2 has it too.")
	run(2, "security")
	run(0, "feedback")
	run(0, "feedback", "add", "The install command says done although nothing was written", "--kind", "bug", "--about", "tool", "--name", "plugkit", "--impact", "slowing",
		"--benefit", itHelpsOthers, "--body", "## What happened\n\n`plugkit install` printed **done** and left the folder empty.", "--version", "3.2.0", "--stack", "node=22.3.0", "--label", "install")
	run(0, "feedback")
	run(0, "feedback", "edit", "F1", "--impact", "blocking")
	run(0, "feedback", "reply", "F1", "It was 3.2.0, on node 22.")
	run(0, "feedback", "show", "F1")
	run(0, "feedback", "rm", "F1")
	run(2, "feedback", "frobnicate")
	f.dir = filepath.Join(t.TempDir(), "elsewhere")
	if err := os.MkdirAll(filepath.Join(f.dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	run(0, "status") // another project than the ones there are

	// The server's machine, and one elsewhere.
	r := newRemoteFixture(t)
	server := func(want int, args ...string) string {
		t.Helper()
		env := r.onServer()
		env["AIPM_COLOR"] = colour
		code, out, errOut := r.run(env, "", args...)
		keep(strings.Join(args, " "), code, want, out, errOut)
		return out
	}
	server(0, "login")
	server(0, "token")
	server(0, "token", "list")
	made := stripANSI(server(0, "token", "add", "build", "server"))
	token := regexp.MustCompile(`--token (\S+)`).FindStringSubmatch(made)
	if token == nil {
		t.Fatalf("no token in %q", made)
	}
	server(0, "token", "list")
	elsewhere := func(name string, want int, set func(*machine), args ...string) {
		t.Helper()
		m := r.machine(args...)
		m.env["AIPM_COLOR"] = colour
		if strings.HasSuffix(args[0], "install") {
			m.e.LookPath = installed
		}
		if set != nil {
			set(m)
		}
		m.start()
		if name == "connect with a code" {
			r.approve()
		}
		m.ends(want)
		keep(name, want, want, m.out.String(), m.err.String())
	}
	elsewhere("connect, not connected", 0, nil, "connect")
	elsewhere("disconnect, not connected", 0, nil, "disconnect")
	elsewhere("connect with a token", 0, nil, "connect", r.url, "--token", token[1])
	elsewhere("connect, connected", 0, nil, "connect")
	elsewhere("disconnect", 0, nil, "disconnect")
	elsewhere("connect with a code", 0, nil, "connect", r.url)
	list, err := r.svc.ListAgentTokens(ctx)
	if err != nil || len(list) == 0 {
		t.Fatalf("tokens: %v %v", list, err)
	}
	server(0, "token", "revoke", list[0].Id)

	for _, args := range [][]string{{"install", "claude", "--print"}, {"install", "claude"}, {"uninstall", "claude"}, {"install", "codex", "--print"}, {"install", "codex"}, {"uninstall", "codex"},
		{"install", "available", "--print"}, {"install", "available"}, {"uninstall", "claude"}, {"uninstall", "codex"},
		{"service", "status"}, {"service", "install"}, {"service", "status"}, {"service", "uninstall"}} {
		want := 0
		if args[0] == "service" && args[1] == "status" && len(steps) > 0 && !strings.HasPrefix(steps[len(steps)-1].name, "service") {
			want = 1 // nothing installed yet
		}
		elsewhere(strings.Join(args, " "), want, func(m *machine) {
			m.e.GOOS, m.e.HealthWait = "linux", time.Millisecond
			m.env["AIPM_URL"] = "http://127.0.0.1:1"
		}, args...)
	}
	// What runs and what is installed: all well, and all out of step.
	for _, version := range []string{"0.2.0", "0.1.0"} {
		url := aServer(t, version)
		for _, args := range [][]string{{"version"}, {"service", "install"}, {"service", "status"}, {"service", "uninstall"}} {
			elsewhere(strings.Join(args, " ")+", server "+version, 0, func(m *machine) {
				m.e.GOOS, m.e.HealthWait, m.e.Version, m.env["AIPM_URL"] = "linux", time.Millisecond, "0.2.0", url
				m.e.LookPath = installed
				m.runner.says = map[string]string{"/usr/bin/claude --version": "2.1.323 (Claude Code)", "/usr/bin/aipm --version": "aipm " + version,
					"/usr/bin/claude plugin list --json": strings.ReplaceAll(pluginList, "VERSION", version)}
				if args[0] == "service" {
					m.e.Args = append(args, "--addr", strings.TrimPrefix(url, "http://"))
				}
			}, args...)
		}
	}
	elsewhere("install claude, no Claude Code there", 1, func(m *machine) {
		m.e.LookPath = func(string) (string, error) { return "", errors.New("not found") }
	}, "install", "claude")
	elsewhere("uninstall claude, not installed", 0, func(m *machine) {
		m.runner.fail = map[string]string{"claude plugin uninstall": "not found in installed plugins", "claude plugin marketplace": "Marketplace 'aipm-local' not found"}
	}, "uninstall", "claude")

	m := r.machine("serve", "--addr", freeAddr(t), "--data", t.TempDir(), "--logs", t.TempDir(), "--auth")
	m.env["AIPM_COLOR"] = colour
	m.start()
	eventually(t, "the server's banner", func() bool { return strings.Contains(m.out.String(), "ACTIVITY") })
	m.signals <- os.Interrupt
	m.ends(0)
	keep("serve", 0, 0, m.out.String(), "")

	m = r.machine("vault", "serve", "--addr", freeAddr(t), "--data", t.TempDir(), "--logs", t.TempDir())
	m.env["AIPM_COLOR"] = colour
	m.start()
	eventually(t, "the vault's banner", func() bool { return strings.Contains(m.out.String(), "ACTIVITY") })
	m.signals <- os.Interrupt
	m.ends(0)
	keep("vault serve", 0, 0, m.out.String(), "")
	return steps
}

// installed is a machine that has every agent.
func installed(name string) (string, error) { return "/usr/bin/" + name, nil }

func TestEveryCommandIsColouredAndSaysTheSame(t *testing.T) {
	coloured, plain := everyCommand(t, "always"), everyCommand(t, "never")
	if len(coloured) != len(plain) {
		t.Fatalf("%d steps in colour, %d without", len(coloured), len(plain))
	}
	ran := map[string]bool{}
	for i, step := range coloured {
		cmd, _, _ := strings.Cut(strings.ReplaceAll(step.name, ",", " "), " ")
		ran[cmd] = true
		if strings.Contains(plain[i].out, "\x1b[") {
			t.Errorf("aipm %s without colour has colour codes: %q", step.name, plain[i].out)
		}
		if !strings.Contains(step.out, "\x1b[") && step.name != "open" { // open: see TestTheAddressIsAValue
			t.Errorf("aipm %s has no colour:\n%s", step.name, step.out)
		}
		if a, b := steady(stripANSI(step.out)), steady(plain[i].out); a != b {
			t.Errorf("aipm %s says something else in colour:\n%s\n--- without:\n%s", step.name, a, b)
		}
	}
	// A command that is added to the help has to be added here as well.
	quiet := map[string]bool{"hook": true, "mcp": true, "say": true} // for machines, or silent
	var missing []string
	for _, m := range regexp.MustCompile(`(?m)^  aipm (\w+)`).FindAllStringSubmatch(usage, -1) {
		if !ran[m[1]] && !quiet[m[1]] {
			missing = append(missing, m[1])
		}
	}
	if sort.Strings(missing); len(missing) > 0 {
		t.Errorf("these commands of the help are not looked at: %v", missing)
	}
}

// All that `aipm open` prints is one value, for open "$(aipm open)": it is coloured on a screen,
// and never when a shell takes it, also when that shell asks for colour everywhere.
func TestTheAddressIsAValue(t *testing.T) {
	for _, env := range []map[string]string{always, {"CLICOLOR_FORCE": "1"}} {
		env["AIPM_URL"] = "http://127.0.0.1:7999"
		var out bytes.Buffer
		e := Env{Args: []string{"open"}, Stdout: &out, Stderr: &out, Cwd: t.TempDir(), Getenv: func(k string) string { return env[k] }}
		if code := Run(e); code != 0 || out.String() != "http://127.0.0.1:7999/\n" {
			t.Errorf("captured: %d %q", code, out.String())
		}
		out.Reset()
		e.IsTerminal = func(stream any) bool { return stream == any(&out) }
		if code := Run(e); code != 0 || !painted(out.String(), "http://127.0.0.1:7999/") {
			t.Errorf("on a screen: %d %q", code, out.String())
		}
		delete(env, "AIPM_URL")
	}
}

func TestWhoGetsColour(t *testing.T) {
	terminal, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer terminal.Close()
	for _, c := range []struct {
		env      map[string]string
		terminal bool
		want     bool
	}{
		{map[string]string{"TERM": "xterm"}, true, true},
		{map[string]string{"TERM": "dumb"}, true, false},
		{map[string]string{"TERM": "xterm", "NO_COLOR": "1"}, true, false},
		{map[string]string{"TERM": "xterm", "AIPM_COLOR": "never"}, true, false},
		{map[string]string{"TERM": "xterm"}, false, false},
		{map[string]string{"CLICOLOR_FORCE": "1"}, false, true},
		{map[string]string{"CLICOLOR_FORCE": "0"}, false, false},
		{map[string]string{"CLICOLOR_FORCE": "1", "NO_COLOR": "1"}, false, false},
		{map[string]string{"AIPM_COLOR": "always", "NO_COLOR": "1"}, false, true},
	} {
		var out io.Writer = &bytes.Buffer{}
		if c.terminal {
			out = terminal
		}
		if got := newStyle(func(k string) string { return c.env[k] }, out).on; got != c.want {
			t.Errorf("%v, terminal %v: colour %v", c.env, c.terminal, got)
		}
	}
}

// A painted piece inside another one ends the colour of both, so they stand side by side.
func TestAnOverdueTodoIsDimToTheEnd(t *testing.T) {
	st, past := style{on: true}, time.Now().Add(-50*time.Hour)
	got := todoLine(st, gen.Todo{Title: "Call", Code: "T1", State: gen.TodoStateOpen, DueAt: &past, Metadata: map[string]string{"file": "a.md"}})
	if want := st.warn("due "+past.Local().Format("2006-01-02")+", 2d overdue") + st.dim(" · ") + st.dim("file=a.md"); !strings.HasSuffix(got, want) {
		t.Fatalf("got %q\nwant at the end %q", got, want)
	}
}

// What is meant for a program stays free of colour codes whatever the environment says: one
// in a JSON document, a service definition or the context of an agent breaks it.
func TestWhatMachinesReadIsNeverColoured(t *testing.T) {
	for _, env := range []map[string]string{always, {"CLICOLOR_FORCE": "1"}} {
		f := newFixture(t)
		seedShop(t, f)
		f.run("", "todo", "add", "Update the dependencies")
		for _, args := range [][]string{{"status", "--json"}, {"todo", "--json"}} {
			if code, out, _ := f.runWith(env, args...); code != 0 || strings.Contains(out, "\x1b") || strings.Contains(out, "u001b") {
				t.Errorf("aipm %v: %d %q", args, code, out)
			}
		}
		r := newRemoteFixture(t)
		for _, args := range [][]string{{"login", "--json"}, {"token", "list", "--json"}, {"token", "add", "ci", "--json"}} {
			on := r.onServer()
			for k, v := range env {
				on[k] = v
			}
			if code, out, _ := r.run(on, "", args...); code != 0 || strings.Contains(out, "\x1b") || strings.Contains(out, "u001b") {
				t.Errorf("aipm %v: %d %q", args, code, out)
			}
		}
		m := r.machine("service", "print")
		m.e.GOOS = "linux"
		for k, v := range env {
			m.env[k] = v
		}
		m.start().ends(0)
		if strings.Contains(m.out.String(), "\x1b") || !strings.Contains(m.out.String(), "[Service]") {
			t.Errorf("service print: %q", m.out)
		}

		// A hook's reply is the context of an agent, and the files are read by other programs.
		clean := func(what, text, must string) {
			t.Helper()
			if strings.Contains(text, "\x1b") || strings.Contains(text, "u001b") || !strings.Contains(text, must) {
				t.Errorf("%s: %q", what, text)
			}
		}
		read := func(path string) string {
			t.Helper()
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			return string(raw)
		}
		in := map[string]string{"AIPM_URL": f.url, "USER": "tester"}
		for k, v := range env {
			in[k] = v
		}
		for _, agent := range []string{"claude", "codex"} {
			var out bytes.Buffer
			payload := `{"hook_event_name":"SessionStart","session_id":"s-` + agent + `","cwd":"` + f.dir + `","source":"startup"}`
			Run(Env{Args: []string{"hook", agent}, Stdin: strings.NewReader(payload), Stdout: &out, Stderr: &out, Cwd: f.dir, Getenv: func(k string) string { return in[k] }})
			clean("hook "+agent, out.String(), "[AIPM]")
		}
		f.runWith(env, "project", "rename", "Corner: aipm shop")
		clean("AIPM.conf", read(filepath.Join(f.dir, ConfName)), "Corner: aipm shop")
		for _, args := range [][]string{{"install", "claude"}, {"install", "codex"}, {"install", "codex", "--print"}} {
			m := r.machine(args...)
			for k, v := range env {
				m.env[k] = v
			}
			m.e.LookPath = installed
			m.start().ends(0)
			if len(args) == 3 { // the headings are for a person, the files between them are shown as they are
				clean("install codex --print", strings.Join(strings.Split(m.out.String(), "\n")[1:8], "\n"), `"hooks"`)
				if config := read(filepath.Join(r.home, ".codex", "config.toml")); !strings.Contains(m.out.String(), "\n"+strings.TrimSpace(config)) {
					t.Errorf("install codex --print should show the config as it is written: %q", m.out)
				}
			}
		}
		files := 0
		filepath.WalkDir(r.home, func(path string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				files++
				clean(path, read(path), "")
			}
			return err
		})
		if files < 5 {
			t.Errorf("only %d installed files were looked at", files)
		}

		// The MCP tools run the same commands, in the environment the agent was started in.
		full := map[string]string{"AIPM_URL": f.url, "CLAUDE_CODE_SESSION_ID": "abc", "USER": "tester"}
		for k, v := range env {
			full[k] = v
		}
		cs := connectMCPWith(t, f.dir, full)
		for tool, args := range map[string]map[string]any{"status": {}, "todo_list": {}, "resolve": {"query": "P1"}, "inbox_check": {},
			"item_update": {"item": "M2/P1", "status": "done"}, "todo_add": {"title": "Write the notes"}} {
			if text, isErr := call(t, cs, tool, args); isErr || strings.Contains(text, "\x1b") {
				t.Errorf("%s: %v %q", tool, isErr, text)
			}
		}
	}
}

// A message of the human is read in full: what AIPM wrote around the words is coloured, the
// words are not, also when a line of theirs or of the question looks like one of AIPM's.
func TestAMessageOfTheHumanInColour(t *testing.T) {
	st := style{on: true}
	const footer = "Message id: msg_1. Act on it, then acknowledge it."
	const answered = "[AIPM] The human answered decision D1."
	words := "Use the new key.\n[AIPM] is a nice name\nQuestion: is it?\nAnswer: none\nComment: no\nThis unblocks: us\nMessage id: 4711"
	lines := func(l ...string) string { return strings.Join(l, "\n") }
	question, answer, comment, unblocks := st.label("Question:"), st.label("Answer:"), st.label("Comment:"), st.label("This unblocks:")
	for name, c := range map[string]struct {
		body, item string
		text       []string // between the heading and the footer
		want       []string
	}{
		"an option": {"Drop", "", []string{"Question: Keep it?", `Answer: Drop (option "drop")`},
			[]string{question + " Keep it?", answer + ` Drop (option "drop")`}},
		"an option with a comment": {"Drop — " + words, "Cutover",
			[]string{"Question: Keep it?", `Answer: Drop (option "drop")`, "Comment: " + words, "This unblocks: Cutover (M3)"},
			[]string{question + " Keep it?", answer + ` Drop (option "drop")`, comment + " " + words, unblocks + " Cutover (M3)"}},
		"an option with a dash in its name": {"Drop — now — go on", "",
			[]string{"Question: Keep it?", `Answer: Drop — now (option "drop")`, "Comment: go on"},
			[]string{question + " Keep it?", answer + ` Drop — now (option "drop")`, comment + " go on"}},
		"an answer in words": {words, "", []string{"Question: Which?", "Answer: " + words}, []string{question + " Which?", answer + " " + words}},
		"an answer in words that looks like an option with a comment": {"Take blue (option \"a\")\nComment: mine", "Cutover",
			[]string{"Question: Which?", "Answer: Take blue (option \"a\")", "Comment: mine", "This unblocks: Cutover (M3)"},
			[]string{question + " Which?", answer + " Take blue (option \"a\")", "Comment: mine", unblocks + " Cutover (M3)"}},
		"a question that has an answer in it": {"Drop — not any more", "",
			[]string{"Question: Pick the reply.", "Question: is v1 kept?", "Answer: yes, until May", `Answer: Drop (option "drop")`, "Comment: not any more"},
			[]string{question + " Pick the reply.", "Question: is v1 kept?", "Answer: yes, until May", answer + ` Drop (option "drop")`, comment + " not any more"}},
		"a text from another version": {"Drop", "", []string{"You said: Drop", "Answer: maybe"}, []string{"You said: Drop", "Answer: maybe"}},
	} {
		m := gen.Message{Text: lines(answered, lines(c.text...), footer), Body: c.body, DecisionId: ptr("dec_1")}
		if c.item != "" {
			m.ItemTitle = &c.item
		}
		if got, want := st.message(m), lines(st.heading(answered), lines(c.want...), st.dim(footer)); got != want {
			t.Errorf("%s\n got %q\nwant %q", name, got, want)
		}
	}
	note := gen.Message{Text: lines("[AIPM] Note from the human, about Cutover (M3):", words, footer), Body: words, ItemTitle: ptr("Cutover")}
	if got, want := st.message(note), lines(st.heading("[AIPM] Note from the human, about Cutover (M3):"), words, st.dim(footer)); got != want {
		t.Errorf("a note\n got %q\nwant %q", got, want)
	}
}

// Nobody reads an error of many kilobytes for its colours, and finding the commands in one
// took minutes.
func TestALongTextIsNotSearchedForCommands(t *testing.T) {
	st := style{on: true}
	for _, piece := range []string{`: A="x"`, ": aipm word ", "`aipm x` "} {
		long := strings.Repeat(piece, 200_000)
		if st.prose(long) != long || st.command(long) != long || st.usage("aipm "+long) != "aipm "+long {
			t.Errorf("a long text of %q should stay as it is", piece)
		}
	}
}
