// Package cli implements the aipm command line: the server, the commands agents use to
// report and wait, and the hook pipe that agent hooks call.
package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/client"
	"github.com/7c/aipm/internal/core"
)

// DefaultURL is where the server listens unless configured otherwise.
const DefaultURL = "http://127.0.0.1:7717"

// Env is everything a command needs from the outside world, so commands are testable.
type Env struct {
	Args    []string
	Stdin   io.Reader
	Stdout  io.Writer
	Stderr  io.Writer
	Getenv  func(string) string
	Cwd     string
	Version string

	// NoCwd says there is no meaningful working directory (MCP over HTTP): the project must be named.
	NoCwd bool
	// Opened is the project these tools opened earlier, for when their folder is none itself.
	Opened string
	// Via labels requests in the audit log ("cli" unless set).
	Via string

	// Executable is the path written into installed hooks; RunCommand runs external tools.
	// Both default to the real thing and are replaced in tests.
	Executable string
	RunCommand func(name string, args ...string) (string, error)

	// Agent says which agent the MCP tools serve ("claude", "codex" or "antigravity"), for finding their session.
	Agent string

	// GOOS picks the kind of background service; HealthWait is how long to wait for a started
	// server. Both have real defaults and are set in tests.
	GOOS       string
	HealthWait time.Duration

	// WaitRetry and WaitGiveUp control the hook waiter when the server is unreachable.
	WaitRetry  time.Duration
	WaitGiveUp time.Duration

	// What `aipm connect` needs to know about this machine and the person at it. All have real
	// defaults and are set in tests: whether a stream is a terminal, what delivers the signals
	// that stop a command, the machine's name, and where programs are found.
	IsTerminal func(stream any) bool
	Signals    <-chan os.Signal
	Hostname   func() (string, error)
	LookPath   func(program string) (string, error)
	// ShortPath is another name of a file, without spaces, where Windows keeps one.
	ShortPath func(path string) string
	// ForgetTyped drops what was typed into a terminal and not read yet.
	ForgetTyped func(stream any)
	// PairRetry is the time between tries while the server does not answer; StdinWait is how
	// long a pipe may take to deliver a token.
	PairRetry time.Duration
	StdinWait time.Duration

	// Transport carries the API calls; nil is the network. The server's own MCP endpoint
	// sets it to answer its tools in process.
	Transport http.RoundTripper
}

const usage = `aipm — project management between agent sessions and one human

Server
  aipm serve [--addr 127.0.0.1:7717] [--data DIR] [--logs DIR]   run the server and web UI
  aipm serve --addr 0.0.0.0:7717 --tls-cert C.pem --tls-key K.pem  let other machines reach it: everyone needs credentials
             [--auth] [--plain-http]                             ask for credentials locally too; plain HTTP behind a TLS proxy or VPN
             [--public-url https://aipm.example.com]             the address people reach it by, when a proxy stands in front
  aipm service <install|uninstall|status|print>                  keep the server running in the background, across logins
  aipm open                                                      print the web UI address
  aipm login [--json]                                            print a link that signs one browser in, once
  aipm token                                                     print where the admin token is stored (whoever has it is the human)
  aipm token add <name> | list | revoke <id>                     agent tokens by hand; usually a machine asks with aipm connect

The vault: admin logins of databases and servers, and small, temporary accounts for projects
  aipm vault serve [--addr 127.0.0.1:7718] [--data DIR] [--logs DIR]  run it, on a machine where no agents work
             --public-url https://vault.example.com              the address of its page: its passkeys are bound to it
             [--tls-cert C.pem --tls-key K.pem] [--plain-http]   its own certificate, or a TLS proxy in front
  aipm vault connect https://vault.example.com                   on the AIPM server: let projects ask that vault (it wants the key the vault showed)
  aipm vault disconnect                                          forget the vault
  aipm vault driver guide                                        teach the vault another kind of service: a program of your own (serve --drivers DIR)
  aipm vault admin [guide]                                       for an agent that you let in as a co-admin: grant and offer within its limits

On another machine than the server
  aipm connect <address> [--name N] [--ca CERT.pem]              ask to be let in: it shows a code, you approve it in AIPM
  aipm connect <address> --token TOKEN                           the same with a token made by hand
  aipm connect                                                   show the saved connection
  aipm disconnect                                                forget it

For agents (run inside the project directory)
  aipm project [--name N] [--stack S]... [--location L]          register this directory; --stack names its dominant stacks (1 to 3)
  aipm project rename "New name" [--project 0x995]               give a project another name
  aipm status                                                    where the project stands (plans, items, open decisions)
  aipm plan -f plan.json|- [--revise PL1]                        submit a plan, or revise an existing one
  aipm plan archive|keep|restore PL1                             a finished plan: archive it when it is no longer relevant, or keep it
  aipm item <path> [status] [-m note]                            report on a module or phase, for example: aipm item M2/P1 done
  aipm ask "question" [--item PATH] [--option key=Label]... [--recommend key] [--context TEXT]
  aipm close D1 --answer "what they said"                        the human answered in the chat: record it, so the question stops waiting
  aipm close D1 --not-needed                                     take a question back that needs no answer any more
  aipm wait [--timeout SECONDS]                                  block until the human answers or sends a note
  aipm inbox                                                     show messages from the human not yet acknowledged
  aipm ack <message id>... [-m "what you did"]                   acknowledge messages you acted on; the human reads your line beside theirs
  aipm picture <id> [-o FILE]                                    save a picture that the human sent with a message, and say where it is
  aipm say "text"                                                one line on what you are doing now
  aipm todo sync                                                 mirror the project's TODO.md, the main copy of its todo list, on the board
  aipm todo [add "title" | done T3 | reopen T3 | rm T3]          the todo list on the board
  aipm rules [sync]                                              the house rules that hold here; sync writes them into the repository, where the human wants that
  aipm ground [server]                                           who else works on a server, before you change something there
  aipm vault                                                     what can be asked for: access to databases and servers, for a limited time
  aipm vault ask <what> --hours N --reason "what it is for"      ask for it; the human answers at the vault, and you are told
  aipm vault run V3 [--env NAME=part]... -- <command>            run a command with the login in its environment (ACCESS_USER, ACCESS_PASSWORD, ...)
  aipm vault ssh V3 [-- <command>]                               a session on a server that you have access to, or one command there
  aipm vault end V3                                              end an access as soon as you are done, or take a request back
  aipm security report "finding" --severity high --kind package --name N --version V --stack name=version... --details TEXT
                                                                 a security problem in something of a third party, for the human's Security list
  aipm security answer S3 "..."                                  answer what the human asks about a finding, or add what is new; nobody but the human reads the list
  aipm feedback [show F3 | add "title" ... | edit F3 ... | reply F3 "..." | rm F3]
                                                                 what would make a skill, a tool, a service or a server that this project uses better for later work: handed in to the human, not about the project itself
  aipm resolve <text>                                            look up a ref such as "P8-9 of M20", or a reference pasted from the board
  Keep personal data and credentials out of everything you send; say where a secret is kept instead.

Integration
  aipm hook <claude|codex|antigravity> [--wait]                  hook pipe (reads the hook payload on stdin)
  aipm mcp                                                       MCP server on stdio
  aipm install <claude|codex|antigravity> [--print]              install hooks, MCP entry and skill for an agent
  aipm install available [--print]                               the same for every agent that is on this machine
  aipm uninstall <claude|codex|antigravity>                      remove them again
  aipm line [--json]                                             what waits on you across projects, in one line
  aipm line install|uninstall                                    show that line as Claude Code's status line, or no more
  aipm rules install|uninstall [claude|codex|antigravity]        house rules in the agent's own file of instructions, for work outside of projects
  aipm version [--json]                                          what is installed here and what runs, and whether it fits together
  aipm --version                                                 this command's version only, for scripts

Item statuses: todo, in_progress, waiting_decision, blocked, review, done, skipped
Environment: AIPM_URL (default ` + DefaultURL + `), AIPM_TOKEN, AIPM_CA, AIPM_PROJECT, AIPM_SESSION, AIPM_HOME, AIPM_LOGS,
             AIPM_PUBLIC_URL, AIPM_COLOR (always or never; otherwise colour is for terminals only, and NO_COLOR switches it off)
`

type app struct {
	Env
	c         *client.Client
	transport http.RoundTripper
	// warning is something wrong with the connection settings, said once on stderr.
	warning string
	// several says that one command sets up several agents: what is the same for all is said once.
	several bool
}

// newApp fills in defaults and creates the API client for an environment.
func newApp(e Env) *app {
	if e.Getenv == nil {
		e.Getenv = os.Getenv
	}
	if e.Cwd == "" && !e.NoCwd {
		e.Cwd, _ = os.Getwd()
	}
	via := e.Via
	if via == "" {
		via = "cli"
	}
	conn := resolveConnection(e)
	a := &app{Env: e, transport: conn.transport, warning: conn.warning}
	a.c = &client.Client{Base: conn.base, Token: conn.token, Session: SessionFromEnv(e.Getenv), Via: via, Home: a.homeHere(), HTTP: a.httpc(30 * time.Second)}
	return a
}

// Run executes one command and returns the process exit code.
func Run(e Env) int {
	if e.Getenv == nil {
		e.Getenv = os.Getenv
	}
	st, errSt := newStyle(e.Getenv, e.Stdout), newStyle(e.Getenv, e.Stderr)
	if len(e.Args) == 0 {
		fmt.Fprint(e.Stdout, st.help(usage))
		return 0
	}
	cmd, args := e.Args[0], e.Args[1:]
	if cmd == "hook" {
		// On Windows the address cannot stand in front of the command, as a variable.
		if flags, _ := parse(args, "url"); first(flags, "url") != "" {
			getenv := e.Getenv
			e.Getenv = func(k string) string {
				if k == "AIPM_URL" {
					return first(flags, "url")
				}
				return getenv(k)
			}
		}
	}
	a := newApp(e)
	commands := map[string]func([]string) error{
		"project": a.cmdProject, "status": a.cmdStatus, "plan": a.cmdPlan, "item": a.cmdItem, "ask": a.cmdAsk,
		"wait": a.cmdWait, "inbox": a.cmdInbox, "ack": a.cmdAck, "say": a.cmdSay, "resolve": a.cmdResolve,
		"open": a.cmdOpen, "token": a.cmdToken, "serve": a.cmdServe, "mcp": a.cmdMCP, "install": a.cmdInstall,
		"uninstall": a.cmdUninstall, "service": a.cmdService, "connect": a.cmdConnect, "disconnect": a.cmdDisconnect, "login": a.cmdLogin,
		"todo": a.cmdTodo, "todos": a.cmdTodo, "close": a.cmdClose, "version": a.cmdVersion,
		"ground": a.cmdGround, "rules": a.cmdRules, "line": a.cmdLine, "vault": a.cmdVault, "picture": a.cmdPicture,
		"security": a.cmdSecurity, "feedback": a.cmdFeedback,
	}
	switch cmd {
	case "help", "-h", "--help":
		fmt.Fprint(e.Stdout, st.help(usage))
		return 0
	case "--version": // one line, for scripts; `aipm version` tells more
		fmt.Fprintln(e.Stdout, st.heading("aipm"), e.Version)
		return 0
	}
	if wantsHelp(args) {
		fmt.Fprint(e.Stdout, st.help(usage))
		return 0
	}
	if cmd == "hook" {
		return a.cmdHook(args) // an agent reads what it prints, so not even a warning
	}
	if a.warning != "" && e.Stderr != nil {
		fmt.Fprintf(e.Stderr, "%s %s\n", errSt.label("aipm:"), errSt.prose(a.warning))
	}
	run, ok := commands[cmd]
	if !ok {
		fmt.Fprintf(e.Stderr, "%s unknown command %q\n\n%s", errSt.failed("aipm:"), cmd, errSt.help(usage))
		return 2
	}
	err := run(args)
	var ue usageError
	var ee exitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &ue):
		fmt.Fprintf(e.Stderr, "%s %s\n", errSt.label("usage:"), errSt.usage(string(ue)))
		return 2
	case errors.As(err, &ee):
		return int(ee)
	default:
		fmt.Fprintf(e.Stderr, "%s %s\n", errSt.failed("aipm:"), errSt.prose(err.Error()))
		return 1
	}
}

// wantsHelp: asking what a command does must not do it. `aipm login --help` would make a link, and
// `aipm service install --help` a service. What comes after -- belongs to another command.
func wantsHelp(args []string) bool {
	if end := slices.Index(args, "--"); end >= 0 {
		args = args[:end]
	}
	return slices.Contains(args, "-h") || slices.Contains(args, "--help")
}

type usageError string

func (u usageError) Error() string { return string(u) }

type exitError int

func (e exitError) Error() string { return "exit " + strconv.Itoa(int(e)) }

// parse splits arguments into flags and positionals, in any order. Flags named in
// valueFlags take a value; any other flag is a boolean. What comes after "--" is no flag, and
// neither is an argument whose name would hold a space: a title may begin with a dash
// ("--force is ignored"), and no flag is called so.
func parse(args []string, valueFlags ...string) (map[string][]string, []string) {
	flags, pos, _ := parseAll(args, valueFlags...)
	return flags, pos
}

// parseStrict is parse for a command that stores what its flags say: a flag that takes a value
// and was given none is an error there. Said as the last word ("--version"), it would be stored
// as the value "true"; said before another flag ("--version --json"), as that flag. A value that
// does begin with dashes is said with "=", or is more than one word.
func parseStrict(args []string, valueFlags ...string) (map[string][]string, []string, error) {
	flags, pos, missing := parseAll(args, valueFlags...)
	if len(missing) > 0 {
		name, took, _ := strings.Cut(missing[0], "\x00")
		if took != "" {
			return nil, nil, usageError(fmt.Sprintf("--%s needs a value, and %s stands behind it: say the value there, or leave the flag out. If %s is the value: --%s=%s", name, took, took, name, took))
		}
		return nil, nil, usageError("--" + name + " needs a value: say it behind the flag, or leave the flag out")
	}
	return flags, pos, nil
}

// aFlag is how a flag is written when it stands alone: two dashes and a name, with a value
// behind "=" or without. "--force is ignored" is words, and so are "--" and "-1".
var aFlag = regexp.MustCompile(`^--[A-Za-z][A-Za-z0-9-]*(=.*)?$`)

// parseAll does the work of both, and names the flags that take a value and got none: said
// last, by their name; with a flag in the place of the value, by their name, a zero byte and
// that flag.
func parseAll(args []string, valueFlags ...string) (map[string][]string, []string, []string) {
	takes := map[string]bool{}
	for _, f := range valueFlags {
		takes[f] = true
	}
	flags, pos, missing := map[string][]string{}, []string{}, []string(nil)
	words := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" && !words {
			words = true
			continue
		}
		name, value, hasValue := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		if words || !strings.HasPrefix(arg, "-") || arg == "-" || strings.ContainsAny(name, " \t\n") {
			pos = append(pos, arg)
			continue
		}
		switch {
		case hasValue:
		case takes[name] && i+1 < len(args):
			i++
			value = args[i]
			if aFlag.MatchString(value) {
				// Taken as the value, as it always was, and named for a command that asks.
				missing = append(missing, name+"\x00"+value)
			}
		case takes[name]:
			// Said last, with nothing behind it: it counts as set, as it always did, and is
			// named for a command that asks (parseStrict).
			value = "true"
			missing = append(missing, name)
		default:
			value = "true"
		}
		flags[name] = append(flags[name], value)
	}
	return flags, pos, missing
}

func first(flags map[string][]string, name string) string {
	if v := flags[name]; len(v) > 0 {
		return v[len(v)-1]
	}
	return ""
}

// onOff reads an on/off flag. Given alone (--name) or as --name=true it is on; --name=false
// is off, as is leaving it out. Anything else is an error rather than a guess, because some
// of these flags weaken the server's safety (--plain-http).
func onOff(flags map[string][]string, name string) (bool, error) {
	switch v := first(flags, name); strings.ToLower(v) {
	case "true", "1", "yes", "on":
		return true, nil
	case "", "false", "0", "no", "off":
		return false, nil
	default:
		return false, fmt.Errorf("--%s is on or off: write --%s or --%s=false, not --%s=%s", name, name, name, name, v)
	}
}

// FindRoot returns the project root for a directory: the nearest ancestor holding a .git
// entry (a repository or worktree root), or the directory itself.
func FindRoot(dir string) string {
	dir = filepath.Clean(dir)
	for cur := dir; ; cur = filepath.Dir(cur) {
		if _, err := os.Stat(filepath.Join(cur, ".git")); err == nil {
			return cur
		}
		if cur == filepath.Dir(cur) {
			return dir
		}
	}
}

// SessionFromEnv derives the calling agent session from the environment an agent gives
// its tools.
func SessionFromEnv(getenv func(string) string) string {
	switch {
	case getenv("AIPM_SESSION") != "":
		return getenv("AIPM_SESSION")
	case getenv("CLAUDE_CODE_SESSION_ID") != "":
		return "claude:" + getenv("CLAUDE_CODE_SESSION_ID")
	case getenv("CODEX_THREAD_ID") != "":
		return "codex:" + getenv("CODEX_THREAD_ID")
	case getenv("ANTIGRAVITY_CONVERSATION_ID") != "":
		return "antigravity:" + getenv("ANTIGRAVITY_CONVERSATION_ID")
	}
	return ""
}

func (a *app) who() (userName, host string) {
	userName = a.Getenv("USER")
	if userName == "" {
		if u, err := user.Current(); err == nil {
			userName = u.Username
		}
	}
	host, _ = os.Hostname()
	return userName, host
}

// homeHere says where this command works, for the server to keep it to its own project: the project
// AIPM_PROJECT or the nearest AIPM.conf names, else the folder. It is empty when none is known.
func (a *app) homeHere() string {
	if ref := strings.TrimSpace(a.Getenv("AIPM_PROJECT")); ref != "" {
		return url.PathEscape(ref)
	}
	if !a.NoCwd {
		if conf, err := projectConf(a.Cwd); err == nil && conf != nil {
			return conf.Project
		}
	}
	if a.Opened != "" {
		return a.Opened
	}
	if a.NoCwd {
		return "none" // to say nothing is what the commands from before this rule do
	}
	root := FindRoot(a.Cwd)
	userName, host := a.who()
	return url.PathEscape(userName) + "@" + url.PathEscape(host) + ":" + (&url.URL{Path: cmp.Or(mainWorktree(root), root)}).EscapedPath()
}

func (a *app) uiURL(path string) string { return strings.TrimRight(a.c.Base, "/") + path }

var errNotRegistered = errors.New("this directory is not registered in AIPM; run `aipm project` to register it, " +
	"or `aipm project --project <handle>` if it is a registered project that moved here")

var errNoDirectory = errors.New("no working directory is known here: name the project (its handle, for example 0x995), or register one with a location")

// lookup finds the project for the current directory without creating it.
func (a *app) lookup(ctx context.Context, flags map[string][]string) (*gen.Project, error) {
	ref := first(flags, "project")
	if ref == "" {
		ref = a.Getenv("AIPM_PROJECT")
	}
	if ref != "" {
		var d gen.ProjectDetail
		if err := a.c.Do(ctx, "GET", "/api/v1/projects/"+url.PathEscape(ref), nil, &d); err != nil {
			return nil, err
		}
		return &d.Project, nil
	}
	if a.Opened != "" {
		if conf, err := a.confHere(); err != nil || conf == nil {
			return a.lookup(ctx, map[string][]string{"project": {a.Opened}})
		}
	}
	return a.lookupHere(ctx)
}

func (a *app) confHere() (*Conf, error) {
	if a.NoCwd {
		return nil, nil
	}
	return projectConf(a.Cwd)
}

// lookupHere finds the project the working directory belongs to, whatever project was named.
func (a *app) lookupHere(ctx context.Context) (*gen.Project, error) {
	if a.NoCwd {
		return nil, errNoDirectory
	}
	conf, err := projectConf(a.Cwd)
	if err != nil {
		return nil, err
	}
	if conf != nil {
		var d gen.ProjectDetail
		if err := a.c.Do(ctx, "GET", "/api/v1/projects/"+url.PathEscape(conf.Project), nil, &d); err != nil {
			return nil, confError(conf, err)
		}
		return &d.Project, nil
	}
	root := FindRoot(a.Cwd)
	root = cmp.Or(mainWorktree(root), root)
	userName, host := a.who()
	var res gen.ProjectEnsureResult
	if err := a.c.Do(ctx, "POST", "/api/v1/projects/ensure",
		gen.ProjectEnsure{Path: &root, User: &userName, Host: &host, Create: ptr(false)}, &res); err != nil {
		return nil, err
	}
	if res.Project == nil {
		return nil, errNotRegistered
	}
	return res.Project, nil
}

func ptr[T any](v T) *T { return &v }

const renameUsage = `aipm project rename "New name" [--project 0x995]`

func (a *app) cmdProject(args []string) error {
	if len(args) > 0 && args[0] == "rename" {
		flags, pos := parse(args[1:], "project")
		return a.renameProject(strings.Join(pos, " "), flags)
	}
	flags, pos := parse(args, "name", "description", "location", "project", "stack", "stacks")
	if len(pos) > 0 {
		return usageError(fmt.Sprintf("aipm project [--name \"Name\"] [--stack S]...   (registers this directory; %q is not a flag)\n       %s",
			strings.Join(pos, " "), renameUsage))
	}
	ctx := context.Background()
	in, conf, err := a.projectRequest(flags)
	if err != nil {
		return err
	}
	var res gen.ProjectEnsureResult
	if err := a.c.Do(ctx, "POST", "/api/v1/projects/ensure", in, &res); err != nil {
		if in.Project != nil && conf != nil && *in.Project == conf.Project {
			return confError(conf, err)
		}
		return err
	}
	p := res.Project
	if in.Project != nil && (res.Created || (p.Id != *in.Project && !strings.EqualFold(p.Handle, *in.Project))) {
		// A server from before AIPM.conf ignores `project` and registers another project.
		return fmt.Errorf("asked for project %s, but the server answered with %s (%s): it is probably an older AIPM "+
			"that does not know AIPM.conf; restart it with the new binary. %s was left as it was", *in.Project, p.Name, p.Handle, ConfName)
	}
	a.Opened = p.Id
	state := "already registered"
	if res.Created {
		state = "registered"
	}
	st := a.look()
	a.done("Project %s at %s — %s.\n", st.named(p.Name, p.Handle), p.Location, state)
	if res.MovedFrom != nil {
		fmt.Fprintf(a.Stdout, "Moved here from %s.\n", *res.MovedFrom)
	}
	if in.Location == nil {
		if err := a.keepConf(conf, p); err != nil {
			return err
		}
	}
	if in.Name != nil && !res.Created && *in.Name != p.Name {
		// Agents register again in every session, each with a name of its own.
		fmt.Fprintln(a.Stdout, st.prose("It keeps its name; to change it, use `aipm project rename \"New name\"`."))
	}
	if len(p.Stacks) > 0 {
		fmt.Fprintf(a.Stdout, "Stacks: %s\n", st.ref(strings.Join(p.Stacks, ", ")))
	} else {
		fmt.Fprintln(a.Stdout, "No stack tags yet: add the one to three dominant stacks with --stack (for example --stack go --stack react).")
	}
	fmt.Fprintf(a.Stdout, "The human follows it at %s\n", st.ref(a.uiURL("/p/"+p.Handle)))
	return nil
}

// renameProject gives the project another name, and AIPM.conf with it when that is the file of
// this project. Copies of the file elsewhere keep the old name, which nothing reads.
func (a *app) renameProject(name string, flags map[string][]string) error {
	if strings.TrimSpace(name) == "" {
		return usageError(renameUsage)
	}
	ctx := context.Background()
	before, err := a.lookup(ctx, flags)
	if err != nil {
		return err
	}
	var p gen.Project
	if err := a.c.Do(ctx, "POST", "/api/v1/projects/"+before.Handle+"/rename", gen.ProjectRename{Name: name}, &p); err != nil {
		return err
	}
	if p.Name == before.Name {
		a.done("Project %s has that name already.\n", a.look().named(p.Name, p.Handle))
	} else {
		a.done("Project %s is now called %s.\n", before.Name, a.look().named(p.Name, p.Handle))
	}
	if a.NoCwd {
		return nil
	}
	if conf, err := FindConf(a.Cwd); err == nil && conf != nil && conf.Project == p.Id {
		return a.keepConf(conf, &p)
	}
	return nil
}

// projectRequest builds the registration for `aipm project`. The directory's project is the one
// its AIPM.conf names, unless --project claims it for another or --new makes it a new one.
func (a *app) projectRequest(flags map[string][]string) (gen.ProjectEnsure, *Conf, error) {
	claim, fresh := first(flags, "project"), first(flags, "new") != ""
	if claim != "" && fresh {
		return gen.ProjectEnsure{}, nil, errors.New("give either --project (claim this directory for an existing project) or --new (a new project), not both")
	}
	var in gen.ProjectEnsure
	var conf *Conf
	if loc := first(flags, "location"); loc != "" {
		in = gen.ProjectEnsure{Location: &loc}
	} else if a.NoCwd {
		return in, nil, errNoDirectory
	} else {
		var err error
		if conf, err = FindConf(a.Cwd); err != nil {
			return in, nil, err
		}
		root := FindRoot(a.Cwd)
		main := mainWorktree(root)
		if conf != nil {
			root = conf.Dir
		}
		// To open the project in a worktree is no move. Claimed or new, this folder itself is meant.
		if main != "" && !fresh && claim == "" {
			if conf, err = projectConf(a.Cwd); err != nil {
				return in, nil, err
			}
			there, err := FindConf(main)
			switch {
			case err != nil:
				return in, nil, err
			case conf == nil:
				root = main
			case there != nil && there.Project == conf.Project:
				root = there.Dir
			}
		}
		userName, host := a.who()
		in = gen.ProjectEnsure{Path: &root, User: &userName, Host: &host}
	}
	switch {
	case fresh:
		in.New = ptr(true)
	case claim != "":
		in.Project = &claim
	case conf != nil:
		in.Project = &conf.Project
	}
	if v := first(flags, "name"); v != "" {
		in.Name = &v
	}
	if v := first(flags, "description"); v != "" {
		in.Description = &v
	}
	// --stack go --stack react, or --stacks go,react: the dominant stacks only.
	stacks := append([]string{}, flags["stack"]...)
	for _, list := range flags["stacks"] {
		for _, tag := range strings.Split(list, ",") {
			if strings.TrimSpace(tag) != "" {
				stacks = append(stacks, tag)
			}
		}
	}
	if len(stacks) > 0 {
		in.Stacks = &stacks
	}
	return in, conf, nil
}

// keepConf writes AIPM.conf at the project root when it is missing or names another project.
func (a *app) keepConf(conf *Conf, p *gen.Project) error {
	if conf != nil && conf.Project == p.Id && conf.Handle == p.Handle && conf.Name == p.Name {
		return nil
	}
	dir := p.Path
	if conf != nil {
		dir = conf.Dir
	}
	if err := WriteConf(dir, Conf{Project: p.Id, Handle: p.Handle, Name: p.Name}); err != nil {
		return fmt.Errorf("could not write %s in %s: %w", ConfName, dir, err)
	}
	fmt.Fprintf(a.Stdout, "Wrote %s in %s. Commit it: it holds no secrets, and it keeps the project found after a move or a rename.\n",
		a.look().bold(ConfName), dir)
	return nil
}

// confError explains an AIPM.conf that names a project the server does not know.
func confError(conf *Conf, err error) error {
	var ae *client.APIError
	if !errors.As(err, &ae) || ae.Status != 404 {
		return err
	}
	return fmt.Errorf("%s in %s names the project %s, which this AIPM server does not know. "+
		"Run `aipm project --new` to register this directory as a new project, "+
		"or `aipm project --project <handle>` to point it at a project the server knows", ConfName, conf.Dir, conf.Project)
}

// planShape is what a plan file looks like.
const planShape = `{"title": "...", "goal": "...", "document": "markdown", "items": [{"ref": "M1", "title": "Human title", "summary": "...", "children": [{"ref": "P1", "title": "..."}]}]}`

func (a *app) cmdPlan(args []string) error {
	flags, pos := parse(args, "f", "file", "revise", "project")
	if len(pos) > 0 {
		return a.planState(flags, pos)
	}
	file := first(flags, "f")
	if file == "" {
		file = first(flags, "file")
	}
	if file == "" {
		return usageError("aipm plan -f plan.json|- [--revise PL1]\nplan.json: " + planShape)
	}
	var in gen.PlanCreate
	if err := a.readJSONFile(file, "the plan", planShape, &in); err != nil {
		return err
	}
	return a.submitPlan(flags, in)
}

const planStateUsage = "aipm plan archive|keep|restore PL1   archive a finished plan that is no longer relevant, " +
	"keep one that still is (you are asked again in 14 days), or restore an archived one"

// planState archives, keeps or restores a finished plan. Agents decide this themselves 14 days
// after a plan was finished (the human, 2026-12-23).
func (a *app) planState(flags map[string][]string, pos []string) error {
	var patch gen.PlanPatch
	switch pos[0] {
	case "archive":
		patch.Archived = ptr(true)
	case "restore":
		patch.Archived = ptr(false)
	case "keep":
		patch.Kept = ptr(true)
	default:
		return usageError("aipm plan -f plan.json|- [--revise PL1], or " + planStateUsage)
	}
	if len(pos) != 2 {
		return usageError(planStateUsage)
	}
	ctx := context.Background()
	p, err := a.lookup(ctx, flags)
	if err != nil {
		return err
	}
	plan, err := a.planByCode(ctx, p.Handle, pos[1])
	if err != nil {
		return err
	}
	wasArchived := plan.ArchivedAt != nil
	if err := a.c.Do(ctx, "PATCH", "/api/v1/plans/"+plan.Id, patch, &plan); err != nil {
		return err
	}
	if first(flags, "json") != "" {
		return printJSON(a, plan)
	}
	st, tool := a.look(), strings.HasPrefix(a.Via, "mcp")
	name := st.named(plan.Title, plan.Code)
	switch {
	case pos[0] == "archive" && wasArchived:
		a.done("Plan %s was archived already.\n", name)
	case pos[0] == "restore" && !wasArchived:
		a.done("Plan %s is not archived: there is nothing to restore.\n", name)
	case pos[0] == "archive":
		undo := st.command("aipm plan restore " + plan.Code)
		if tool {
			undo = "plan_archive with action restore"
		}
		a.done("Plan %s is archived. It is no longer the current plan, and %s brings it back.\n", name, undo)
	case pos[0] == "restore":
		a.done("Plan %s is restored.\n", name)
	default:
		a.done("Plan %s is kept: agents are asked again in 14 days whether it is still relevant.\n", name)
	}
	return nil
}

// planByCode finds a plan of a project by its code or id.
func (a *app) planByCode(ctx context.Context, handle, code string) (gen.Plan, error) {
	var plans []gen.Plan
	if err := a.c.Do(ctx, "GET", "/api/v1/projects/"+handle+"/plans", nil, &plans); err != nil {
		return gen.Plan{}, err
	}
	for _, pl := range plans {
		if strings.EqualFold(pl.Code, code) || pl.Id == code {
			return pl, nil
		}
	}
	return gen.Plan{}, fmt.Errorf("plan %q not found in project %s", code, handle)
}

// submitPlan creates a plan, or with the revise flag updates an existing one in place.
func (a *app) submitPlan(flags map[string][]string, in gen.PlanCreate) error {
	plainStatuses(in.Items)
	ctx := context.Background()
	p, err := a.lookup(ctx, flags)
	if err != nil {
		return err
	}
	st := a.look()
	var plan gen.Plan
	if code := first(flags, "revise"); code != "" {
		var plans []gen.Plan
		if err := a.c.Do(ctx, "GET", "/api/v1/projects/"+p.Handle+"/plans", nil, &plans); err != nil {
			return err
		}
		for _, pl := range plans {
			if strings.EqualFold(pl.Code, code) || pl.Id == code {
				plan = pl
			}
		}
		if plan.Id == "" {
			return fmt.Errorf("plan %q not found in project %s", code, p.Handle)
		}
		if in.Items != nil {
			if err := a.c.Do(ctx, "PUT", "/api/v1/plans/"+plan.Id+"/items", gen.ItemsSync{Items: *in.Items}, &plan); err != nil {
				return err
			}
		}
		if in.Document != nil && strings.TrimSpace(*in.Document) != "" {
			if err := a.c.Do(ctx, "PUT", "/api/v1/plans/"+plan.Id+"/document", gen.PlanDocumentPut{Document: *in.Document}, nil); err != nil {
				return err
			}
		}
		patch := gen.PlanPatch{Goal: in.Goal}
		if strings.TrimSpace(in.Title) != "" {
			patch.Title = &in.Title
		}
		if err := a.c.Do(ctx, "PATCH", "/api/v1/plans/"+plan.Id, patch, &plan); err != nil {
			return err
		}
		a.done("Plan %s revised: %d modules.\n", st.named(strconv.Quote(plan.Title), plan.Code), len(plan.Items))
	} else {
		if err := a.c.Do(ctx, "POST", "/api/v1/projects/"+p.Handle+"/plans", in, &plan); err != nil {
			return err
		}
		a.done("Plan %s submitted: %d modules.\n", st.named(strconv.Quote(plan.Title), plan.Code), len(plan.Items))
	}
	fmt.Fprintf(a.Stdout, "The human follows it at %s\nReport progress with: %s\n", st.ref(a.uiURL("/p/"+p.Handle+"?plan="+plan.Code)),
		st.command(`aipm item <path> in_progress|done -m "note"`))
	return nil
}

func (a *app) cmdItem(args []string) error {
	flags, pos := parse(args, "m", "note", "plan", "project")
	if len(pos) < 1 {
		return usageError("aipm item <path> [status] [-m note] [--plan PL2]   statuses: todo, in_progress, waiting_decision, blocked, review, done, skipped; without --plan the current plan")
	}
	in := gen.ProgressReport{Item: pos[0]}
	if len(pos) > 1 {
		if in.Status = itemStatus(pos[1]); in.Status == nil {
			return usageError("aipm item <path> [status] [-m note]   the status is empty")
		}
	}
	note := first(flags, "m")
	if note == "" {
		note = first(flags, "note")
	}
	if note != "" {
		in.Note = &note
	}
	if v := first(flags, "plan"); v != "" {
		in.Plan = &v
	}
	if in.Status == nil && in.Note == nil {
		return usageError("aipm item <path> [status] [-m note]   give a status, a note, or both")
	}
	ctx := context.Background()
	p, err := a.lookup(ctx, flags)
	if err != nil {
		return err
	}
	var item gen.Item
	if err := a.c.Do(ctx, "POST", "/api/v1/projects/"+p.Handle+"/progress", in, &item); err != nil {
		return err
	}
	st := a.look()
	a.done("%s is now %s.\n", st.named(item.Title, item.Ref), st.status(string(item.Status)))
	// An item that waits on the human must say what for, or the board has nothing they can act on.
	if item.Status == gen.ItemStatusWaitingDecision && len(item.OpenDecisions) == 0 && (item.TodosForYou == nil || len(*item.TodosForYou) == 0) {
		fmt.Fprintln(a.Stdout, waitHint(st, item, deref(in.Plan), strings.HasPrefix(a.Via, "mcp")))
	}
	return nil
}

// waitHint tells an agent whose item waits on the human without saying what for how to say it,
// in the words of the tools when a tool asked.
func waitHint(st style, item gen.Item, plan string, tool bool) string {
	head := st.warn("Nothing on the board says what the human should do for " + item.Title + " (" + item.Ref + ").")
	tail := " They can also reply about it on the board, and that reaches you as a note."
	if tool {
		ask := "decision_ask with item " + item.Path
		if plan != "" {
			ask += " and plan " + plan
		}
		return head + " Ask them with " + ask + `, or name the code of their todo in the note ("Waiting for your look at the site (T5)").` + tail
	}
	ask := `aipm ask "…" --item ` + item.Path
	if plan != "" {
		ask += " --plan " + plan
	}
	return head + " Ask them with `" + ask + "`, or name the code of their todo in the note (-m \"Waiting for your look at the site (T5)\")." + tail
}

// itemStatus reads the status of a module or phase as an agent says it: as the API has it, or
// with the words that status output uses for beginning it or not.
func itemStatus(s string) *gen.ItemStatus {
	st := gen.ItemStatus(strings.NewReplacer("-", "_", " ", "_").Replace(strings.ToLower(strings.TrimSpace(s))))
	switch st {
	case "":
		return nil
	case "working", "started", "start":
		st = gen.ItemStatusInProgress
	case "not_started":
		st = gen.ItemStatusTodo
	}
	return &st
}

// plainStatuses does the same for the items of a plan, in place.
func plainStatuses(items *[]gen.ItemInput) {
	if items == nil {
		return
	}
	for i := range *items {
		it := &(*items)[i]
		if it.Status != nil {
			it.Status = itemStatus(string(*it.Status))
		}
		plainStatuses(it.Children)
	}
}

func statusWord(s string) string {
	switch s {
	case "todo":
		return "not started"
	case "in_progress":
		return "working"
	case "waiting_decision":
		return "waiting on the human"
	case "review":
		return "in review"
	}
	return s
}

const askUsage = `aipm ask "question" [--item PATH] [--option key=Label]... [--recommend key] [--context TEXT] [--no-text] [--non-blocking]
aipm ask ["question"] --revise D4 --changed "what is different" [--option key=Label]... [--recommend key] [--context TEXT]   an open question in its next version; give only what changes`

func (a *app) cmdAsk(args []string) error {
	flags, pos := parse(args, "item", "option", "recommend", "context", "plan", "project", "revise", "changed")
	revise := strings.TrimSpace(first(flags, "revise"))
	if len(pos) > 1 || (revise == "" && (len(pos) != 1 || strings.TrimSpace(pos[0]) == "")) {
		return usageError(askUsage)
	}
	in := gen.DecisionCreate{}
	if len(pos) == 1 {
		in.Question = pos[0]
	}
	var options []gen.DecisionOption
	for _, o := range flags["option"] {
		key, label, ok := strings.Cut(o, "=")
		if !ok {
			key, label = "", o
		}
		opt := gen.DecisionOption{Key: strings.TrimSpace(key), Label: strings.TrimSpace(label)}
		if rec := first(flags, "recommend"); rec != "" && strings.EqualFold(rec, opt.Key) {
			opt.Recommended = ptr(true)
		}
		options = append(options, opt)
	}
	if len(options) > 0 {
		in.Options = &options
	}
	for name, target := range map[string]**string{"item": &in.Item, "context": &in.Context, "plan": &in.Plan} {
		if v := first(flags, name); v != "" {
			*target = &v
		}
	}
	if first(flags, "no-text") != "" {
		in.AllowText = ptr(false)
	}
	if first(flags, "non-blocking") != "" {
		in.Blocking = ptr(false)
	}
	if revise != "" {
		return a.reviseDecision(flags, revise, first(flags, "changed"), in)
	}
	return a.askDecision(flags, in)
}

// reviseDecision replaces an open question by its next version: what is given replaces what was
// there. The question keeps its code.
func (a *app) reviseDecision(flags map[string][]string, code, changed string, to gen.DecisionCreate) error {
	ctx := context.Background()
	p, err := a.lookup(ctx, flags)
	if err != nil {
		return err
	}
	var asked []gen.Decision
	if err := a.c.Do(ctx, "GET", "/api/v1/projects/"+p.Handle+"/decisions", nil, &asked); err != nil {
		return err
	}
	st, id := a.look(), ""
	for _, d := range asked {
		if strings.EqualFold(d.Code, code) {
			id = d.Id
		}
	}
	if id == "" {
		return fmt.Errorf("project %s has no question %s; aipm status lists the open ones", st.named(p.Name, p.Handle), code)
	}
	in := gen.DecisionRevise{WhatChanged: changed, Context: to.Context, Options: to.Options, AllowText: to.AllowText}
	if strings.TrimSpace(to.Question) != "" {
		in.Question = &to.Question
	}
	var d gen.Decision
	if err := a.c.Do(ctx, "POST", "/api/v1/decisions/"+id+"/revise", in, &d); err != nil {
		return err
	}
	a.done("%s is version %d now.\n", st.named(d.Question, d.Code), d.Version)
	if r := d.Revision; r != nil && r.AnsweredIn != nil && *r.AnsweredIn == d.Version {
		fmt.Fprintf(a.Stdout, "It answers what the human asked: %s\n", st.prose(r.Text))
	}
	fmt.Fprintf(a.Stdout, "The human answers at %s\n", st.ref(a.uiURL("/p/"+p.Handle+"/decisions?d="+d.Code)))
	fmt.Fprintln(a.Stdout, st.prose("Run `aipm wait` (in the background if you can) to be told when the answer arrives."))
	return nil
}

// askDecision raises a decision for the human.
func (a *app) askDecision(flags map[string][]string, in gen.DecisionCreate) error {
	ctx := context.Background()
	p, err := a.lookup(ctx, flags)
	if err != nil {
		return err
	}
	var d gen.Decision
	if err := a.c.Do(ctx, "POST", "/api/v1/projects/"+p.Handle+"/decisions", in, &d); err != nil {
		return err
	}
	st := a.look()
	if d.AnsweredBy != nil && *d.AnsweredBy == gen.AnsweredByStandingAnswer {
		a.done("Decision %s asked and answered at once by the human's standing answer: %s (your recommendation).\n"+
			"The answer is in your inbox; act on it and acknowledge it.\n", st.warn(d.Code), st.bold(answerLabel(d)))
		return nil
	}
	a.done("Decision %s asked: %s\nThe human answers at %s\n", st.warn(d.Code), st.bold(d.Question), st.ref(a.uiURL("/p/"+p.Handle+"/decisions?d="+d.Code)))
	if b := d.AskedBefore; b != nil {
		fmt.Fprintf(a.Stdout, "The human answered this before, in nearly the same words: %s, on %s: %s\n%s\n", st.warn(b.Code), b.AnsweredAt.Local().Format("2006-01-02 15:04"), st.bold(b.Answer),
			st.prose("If that answer was meant for this too, close this question with `aipm close <code> --not-needed`. An approval holds only for what it was given for: if this is another case, leave the question open."))
	}
	if d.AutoAnswerAt != nil {
		fmt.Fprintf(a.Stdout, "If the human does not answer within %s, their standing answer takes your recommendation.\n",
			untilText(time.Until(*d.AutoAnswerAt)))
	}
	fmt.Fprintln(a.Stdout, st.prose("Run `aipm wait` (in the background if you can) to be told when the answer arrives."))
	return nil
}

// answerLabel is the label of the option a decision was answered with.
func answerLabel(d gen.Decision) string {
	for _, o := range d.Options {
		if d.AnswerOption != nil && o.Key == *d.AnswerOption {
			return o.Label
		}
	}
	return deref(d.AnswerText)
}

// untilText says a wait in whole minutes: "10 minutes", "1 minute", "less than a minute".
func untilText(d time.Duration) string {
	minutes := int((d + 30*time.Second) / time.Minute)
	switch {
	case minutes < 1:
		return "less than a minute"
	case minutes == 1:
		return "1 minute"
	default:
		return fmt.Sprintf("%d minutes", minutes)
	}
}

func (a *app) cmdInbox(args []string) error {
	flags, _ := parse(args, "project")
	ctx := context.Background()
	p, err := a.lookup(ctx, flags)
	if err != nil {
		return err
	}
	var inbox gen.Inbox
	if err := a.c.Do(ctx, "GET", "/api/v1/projects/"+p.Handle+"/inbox?via=pull", nil, &inbox); err != nil {
		return err
	}
	if len(inbox.Messages) == 0 {
		fmt.Fprintln(a.Stdout, a.look().dim("No messages from the human."))
		return nil
	}
	fmt.Fprintln(a.Stdout, a.inboxWords(inbox))
	return nil
}

func (a *app) cmdWait(args []string) error {
	flags, _ := parse(args, "timeout", "project")
	total := 0 // seconds; 0 means wait as long as it takes
	if v := first(flags, "timeout"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return usageError("aipm wait [--timeout SECONDS]")
		}
		total = n
	}
	ctx := context.Background()
	p, err := a.lookup(ctx, flags)
	if err != nil {
		return err
	}
	long := *a.c
	long.HTTP = a.httpc(90 * time.Second)
	retry, giveUp := a.WaitRetry, a.WaitGiveUp
	if retry == 0 {
		retry = 2 * time.Second
	}
	if giveUp == 0 {
		giveUp = 10 * time.Minute
	}
	var downSince time.Time
	deadline := time.Now().Add(time.Duration(total) * time.Second)
	for {
		poll := 50
		if total > 0 {
			left := int(time.Until(deadline).Seconds() + 0.999)
			if left <= 0 {
				fmt.Fprintln(a.Stdout, a.look().dim("No message from the human yet."))
				return exitError(3)
			}
			if left < poll {
				poll = left
			}
		}
		var inbox gen.Inbox
		if err := long.Do(ctx, "GET", fmt.Sprintf("/api/v1/projects/%s/inbox?wait=%d&via=wait", p.Handle, poll), nil, &inbox); err != nil {
			// A server that is being restarted must not end the wait: keep trying for a while.
			var apiErr *client.APIError
			if errors.As(err, &apiErr) {
				return err
			}
			if downSince.IsZero() {
				downSince = time.Now()
			}
			if time.Since(downSince) > giveUp {
				return err
			}
			time.Sleep(retry)
			continue
		}
		downSince = time.Time{}
		if len(inbox.Messages) > 0 {
			fmt.Fprintln(a.Stdout, a.inboxWords(inbox))
			return nil
		}
	}
}

func (a *app) cmdAck(args []string) error {
	flags, pos := parse(args, "project", "m")
	if len(pos) == 0 {
		return usageError(`aipm ack <message id>... [-m "what you did with it"]`)
	}
	ctx := context.Background()
	p, err := a.lookup(ctx, flags)
	if err != nil {
		return err
	}
	var inbox gen.Inbox
	if err := a.c.Do(ctx, "POST", "/api/v1/projects/"+p.Handle+"/inbox/ack", gen.InboxAck{Ids: pos, Reply: strOrNil(first(flags, "m"))}, &inbox); err != nil {
		return err
	}
	a.done("Acknowledged %d message(s). %d still pending.\n", len(pos), len(inbox.Messages))
	return nil
}

func (a *app) cmdSay(args []string) error {
	flags, pos := parse(args, "project")
	if len(pos) == 0 {
		return usageError(`aipm say "what you are doing now"`)
	}
	ctx := context.Background()
	p, err := a.lookup(ctx, flags)
	if err != nil {
		return err
	}
	return a.c.Do(ctx, "POST", "/api/v1/projects/"+p.Handle+"/activity", gen.ActivityReport{Text: strings.Join(pos, " ")}, nil)
}

func (a *app) cmdResolve(args []string) error {
	flags, pos := parse(args, "project")
	if len(pos) == 0 {
		return usageError(`aipm resolve <text>   for example: aipm resolve "P8-9 of M20"`)
	}
	q := url.Values{"q": {strings.Join(pos, " ")}}
	if v := first(flags, "project"); v != "" {
		q.Set("project", v)
	}
	var res gen.ResolveResult
	if err := a.c.Do(context.Background(), "GET", "/api/v1/resolve?"+q.Encode(), nil, &res); err != nil {
		return err
	}
	st := a.look()
	if len(res.Matches) == 0 {
		fmt.Fprintln(a.Stdout, st.dim("Nothing matches."))
		return nil
	}
	for _, m := range res.Matches {
		line := fmt.Sprintf("%s  %s  %s in %s", st.ref(m.Address), st.bold(m.Title), st.dim(fmt.Sprintf("[%s]", m.Kind)), m.ProjectName)
		if m.Status != nil {
			line += " — " + st.status(*m.Status)
		}
		fmt.Fprintln(a.Stdout, line)
	}
	return nil
}

func (a *app) cmdOpen(args []string) error {
	// All of it is one value, for open "$(aipm open)": a shell gets it without colour, also
	// one that asks for colour everywhere.
	address := a.uiURL("/")
	if a.isTerminal(a.Stdout) {
		address = a.look().ref(address)
	}
	fmt.Fprintln(a.Stdout, address)
	return nil
}

// cmdHook is the pipe agent hooks call. It forwards the native payload to the server and
// does what the server says. It must never disturb the agent: every failure exits 0 silently.
// Antigravity reads what a hook prints as JSON, strictly: there it prints {} instead of nothing.
// installedInto says which aipm wrote the files that an agent uses now: the plugin that Claude
// Code runs the hook from, what stands in the files of Codex. Empty when nothing says so; a
// hook never fails over it.
func (a *app) installedInto(agent string) string {
	switch agent {
	case "claude":
		root := a.Getenv("CLAUDE_PLUGIN_ROOT")
		if root == "" {
			return ""
		}
		// The folder the plugin runs from, whatever Claude Code calls it in its own store.
		raw, err := os.ReadFile(filepath.Join(root, ".claude-plugin", "plugin.json"))
		var manifest struct{ Version string }
		if err != nil || json.Unmarshal(raw, &manifest) != nil {
			return ""
		}
		return manifest.Version
	case "codex":
		return a.codexSetUp().Version
	}
	return ""
}

func (a *app) cmdHook(args []string) (code int) {
	flags, pos := parse(args, "url")
	if len(pos) != 1 {
		return 0
	}
	ag := pos[0] == "antigravity"
	nothing := "{}" // what Antigravity reads when there is nothing to say
	quiet := func() int {
		if ag {
			fmt.Fprint(a.Stdout, nothing)
		}
		return 0
	}
	defer func() {
		// Go ends a program that fails with 2, which tells an agent that its command is refused.
		if recover() != nil {
			code = quiet()
		}
	}()
	if a.isTerminal(a.Stdin) {
		// No agent does this: somebody typed it, and would wait for an event that never comes.
		fmt.Fprintf(a.Stderr, "%s\n", a.errLook().prose(fmt.Sprintf("aipm hook is for the agent itself, which sends it an event on stdin. "+
			"To connect an agent, run: aipm install %s", pos[0])))
		return 1
	}
	raw, err := io.ReadAll(io.LimitReader(a.Stdin, 8<<20))
	if err != nil {
		return quiet()
	}
	native := map[string]any{}
	if json.Unmarshal(raw, &native) != nil {
		return quiet()
	}
	userName, host := a.who()
	patience := 4 * time.Second
	var servers *[]gen.ServerReached
	if native["hook_event_name"] == "PreToolUse" || native["hookEventName"] == "PreToolUse" {
		nothing = core.AllowAntigravity
		// Before a shell command. AIPM hears of the few that go to a server, and only its name.
		found := serversIn(shellCommand(native), a.userHome(), host)
		if len(found) == 0 {
			return quiet()
		}
		servers, patience = &found, 2*time.Second // the command waits
	}
	cwd, _ := native["cwd"].(string)
	if cwd == "" && ag {
		// Antigravity runs its hooks in the plugin's folder: only the workspace says where the agent is.
		if paths, _ := native["workspacePaths"].([]any); len(paths) > 0 {
			cwd, _ = paths[0].(string)
		}
		if cwd == "" {
			return quiet()
		}
	}
	cwd = cmp.Or(a.folderSaid(cwd), a.Cwd)
	root := FindRoot(cwd)
	slim, _ := core.SlimHook(native) // prompts, replies and command output stay on this machine
	req := gen.HookRequest{Native: slim, Ctx: gen.HookContext{Cwd: cwd, Root: &root, User: &userName, Host: &host, Servers: servers}}
	// The nearest AIPM.conf says which project this is, wherever the directory is now. A file
	// that cannot be read must not stand in the agent's way: the location decides then.
	if conf, err := projectConf(cwd); err == nil && conf != nil {
		req.Ctx.Project = &conf.Project
		if near, err := FindConf(cwd); err == nil && near != nil && near.Dir == conf.Dir {
			req.Ctx.Root = &conf.Dir
		}
	}
	// Which AIPM the agent works with here: this command, and the files it once put into the
	// agent. The server tells a session whose side is older than its own.
	if a.Version != "" {
		req.Ctx.Tools = &a.Version
	}
	if files := a.installedInto(pos[0]); files != "" {
		req.Ctx.Plugin = &files
	}
	if native["hook_event_name"] == "SessionStart" || native["hookEventName"] == "SessionStart" {
		// What this agent reads by itself need not be told to it again.
		files := rulesFilesSeen(*req.Ctx.Root, cwd, pos[0], a.userHome(), a.Getenv)
		req.Ctx.RulesFiles = &files
	}
	// Claude Code tells its hooks whether somebody is at the keyboard. Other agents do not, and
	// a Claude variable inherited from a parent shell says nothing about them.
	if pos[0] == "claude" {
		switch a.Getenv("CLAUDE_CODE_SESSION_ATTENDED") {
		case "0":
			req.Ctx.Attended = ptr(false)
		case "1":
			req.Ctx.Attended = ptr(true)
		}
	}
	c := *a.c
	c.Via = "hook"
	c.Session = ""
	path := "/api/v1/hooks/" + url.PathEscape(pos[0])

	if first(flags, "wait") == "" {
		c.HTTP = a.httpc(patience)
		var res gen.HookResponse
		if c.Do(context.Background(), "POST", path, req, &res) != nil {
			return quiet()
		}
		if ag && strings.TrimSpace(res.Stdout) == "" {
			return quiet()
		}
		fmt.Fprint(a.Stdout, res.Stdout)
		fmt.Fprint(a.Stderr, res.Stderr)
		return res.ExitCode
	}

	// Idle waiter: long-poll until the server has something for this session.
	req.Ctx.Mode = ptr(gen.Wait)
	c.HTTP = a.httpc(100 * time.Second)
	retry, giveUp := a.WaitRetry, a.WaitGiveUp
	if retry == 0 {
		retry = 5 * time.Second
	}
	if giveUp == 0 {
		giveUp = 10 * time.Minute
	}
	var downSince time.Time
	for {
		var res gen.HookResponse
		if err := c.Do(context.Background(), "POST", path, req, &res); err != nil {
			var apiErr *client.APIError
			if errors.As(err, &apiErr) {
				return 0
			}
			if downSince.IsZero() {
				downSince = time.Now()
			}
			if time.Since(downSince) > giveUp {
				return 0
			}
			time.Sleep(retry)
			continue
		}
		downSince = time.Time{}
		if res.Retry {
			continue
		}
		fmt.Fprint(a.Stdout, res.Stdout)
		fmt.Fprint(a.Stderr, res.Stderr)
		return res.ExitCode
	}
}
