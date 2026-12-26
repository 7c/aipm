package cli

import (
	"bufio"
	"fmt"
	"net"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/core"
)

// Which servers a shell command goes to. This is read on the agent's machine, and only the names
// leave it: the command itself is nobody else's business. It is a reader for the common ways to
// call ssh, scp, sftp and rsync, not a shell: what it cannot make out it leaves out.

const (
	maxServersSent = 10
	maxCommand     = 64 << 10 // of a command, the part that is read
	maxNesting     = 5        // a command in a command in a command
	maxValues      = 10       // of a variable in a loop
	maxWord        = 4 << 10  // of one word: a longer one is no server, and doubles fast

	// unknown stands in a word for what nobody can know without running the command. A server is
	// still made out when that is not a part of its name.
	unknown = "\x00"
)

// serversIn lists the servers a command goes to, each once. home is where .ssh/config is, and
// self the name of this machine.
func serversIn(command, home, self string) []gen.ServerReached {
	if !mayReachServer(command) {
		return nil
	}
	r := &shellReader{home: home, self: self, vars: map[string][]string{}}
	r.read(strings.ReplaceAll(command[:min(len(command), maxCommand)], unknown, ""), 0, false)
	return r.found
}

// shellCommand is the command an agent is about to run in a shell, from what its hook is told; it
// is empty for every other tool.
func shellCommand(native map[string]any) string {
	object := func(v any) map[string]any { m, _ := v.(map[string]any); return m }
	if call := object(native["toolCall"]); call != nil { // Antigravity
		if call["name"] != "run_command" {
			return ""
		}
		command, _ := object(call["args"])["CommandLine"].(string)
		return command
	}
	if native["tool_name"] != "Bash" {
		return ""
	}
	switch command := object(native["tool_input"])["command"].(type) {
	case string:
		return command
	case []any: // the words, as the system takes them
		words := make([]string, len(command))
		for i, v := range command {
			word, _ := v.(string)
			words[i] = "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
		}
		return strings.Join(words, " ")
	}
	return ""
}

// mayReachServer is a quick look that most commands do not pass.
func mayReachServer(command string) bool {
	for _, tool := range []string{"ssh", "scp", "sftp", "rsync", "mosh"} {
		if strings.Contains(command, tool) {
			return true
		}
	}
	return false
}

type shellReader struct {
	home, self string
	vars       map[string][]string // what is known of the variables: a loop gives several values
	configs    map[string]*sshConfig
	found      []gen.ServerReached
	steps      int
}

// shWord is one word of a command: every value it can have.
type shWord []string

func (w shWord) one() string {
	if len(w) == 0 {
		return ""
	}
	return w[0]
}

// read goes through a command line. remote says that it runs on another machine, where the names
// of this machine's ssh configuration mean nothing.
func (r *shellReader) read(s string, depth int, remote bool) {
	if depth > maxNesting {
		return
	}
	var words []shWord
	word, open := shWord{""}, false // open: a word has begun, an empty one in quotes too
	drop := false                   // the next word is a file that is read or written
	addValues := func(values []string) {
		open = true
		if len(values) == 0 {
			values = []string{unknown}
		}
		var next shWord
		for _, before := range word {
			for _, v := range values {
				if len(next) >= maxValues {
					break
				}
				if r.steps += len(v) / 64; len(before)+len(v) > maxWord {
					before, v = unknown, "" // whatever it is, it is no name
				}
				next = append(next, before+v)
			}
		}
		word = next
	}
	add := func(text string) { addValues([]string{text}) }
	endWord := func() {
		if open && !drop {
			words = append(words, word)
		}
		if open {
			drop = false
		}
		word, open = shWord{""}, false
	}
	// addSplit adds a variable that stands outside quotes: a shell makes several words of it.
	addSplit := func(values []string) {
		if _, _, assigned := isAssignment(word.one()); assigned || len(values) != 1 {
			addValues(values)
			return
		}
		v := values[0]
		for i, part := range strings.Fields(v) {
			if i > 0 || strings.IndexAny(v, " \t\n") == 0 {
				endWord()
			}
			add(part)
		}
		if v != strings.TrimRight(v, " \t\n") {
			endWord()
		}
	}
	endCommand := func() {
		endWord()
		drop = false
		if len(words) > 0 {
			r.command(words, depth, remote)
		}
		words = nil
	}
	var heredocs []string
	for i := 0; i < len(s) && len(r.found) < maxServersSent; i++ {
		if r.steps++; r.steps > 4*maxCommand {
			return // more than any command a person or an agent writes
		}
		switch c := s[i]; c {
		case ' ', '\t', '\r':
			endWord()
		case '\n':
			endCommand()
			for _, end := range heredocs {
				i = skipHeredoc(s, i, end)
			}
			heredocs = nil
		case ';', '|', '&', '(', ')':
			endCommand()
		case '#':
			if open {
				add("#")
				continue
			}
			for i+1 < len(s) && s[i+1] != '\n' {
				i++
			}
		case '<', '>':
			if len(word) == 1 && word[0] != "" && strings.Trim(word[0], "0123456789") == "" {
				word, open = shWord{""}, false // the 2 of 2>
			}
			endWord()
			if strings.HasPrefix(s[i:], "<<<") {
				i, drop = i+2, true
				continue
			}
			if strings.HasPrefix(s[i:], "<<") {
				end, at := heredocEnd(s, i+2)
				if end != "" {
					heredocs = append(heredocs, end)
				}
				i = at - 1
				continue
			}
			if strings.HasPrefix(s[i+1:], "(") {
				continue // a command read like a file: what follows is a command
			}
			for i+1 < len(s) && (s[i+1] == '>' || s[i+1] == '&' || s[i+1] == '|') {
				i++
			}
			drop = true
		case '\'':
			end := strings.IndexByte(s[i+1:], '\'')
			if end < 0 {
				return
			}
			add(s[i+1 : i+1+end])
			i += end + 1
		case '"':
			add("")
			for i++; i < len(s) && s[i] != '"'; i++ {
				switch {
				case s[i] == '\\' && i+1 < len(s) && strings.IndexByte("\\\"$`\n", s[i+1]) >= 0:
					if i++; s[i] != '\n' {
						add(s[i : i+1])
					}
				case s[i] == '$' || s[i] == '`':
					values, at := r.expand(s, i, depth, remote)
					addValues(values)
					i = at
				default:
					end := strings.IndexAny(s[i:], "\\\"$`")
					if end < 1 {
						end = 1
					}
					add(s[i : i+end])
					i += end - 1
				}
			}
			if i >= len(s) {
				return
			}
		case '\\':
			if i++; i < len(s) && s[i] != '\n' {
				add(s[i : i+1])
			}
		case '$', '`':
			if strings.HasPrefix(s[i:], "$'") {
				continue // the quotes follow
			}
			values, at := r.expand(s, i, depth, remote)
			addSplit(values)
			i = at
		default:
			end := strings.IndexAny(s[i:], " \t\r\n;|&()#<>'\"\\$`")
			if end < 1 {
				end = len(s) - i
			}
			for _, part := range braces(s[i : i+end]) {
				addValues(part)
			}
			i += end - 1
		}
	}
	endCommand()
}

var (
	braceRe = regexp.MustCompile(`\{[^{}]*\}`)
	rangeRe = regexp.MustCompile(`^(\d{1,9})\.\.(\d{1,9})$`)
)

// braces takes a word apart where a shell makes several of it: web{1,2} and web{1..9}.
func braces(s string) [][]string {
	var out [][]string
	for {
		at := braceRe.FindStringIndex(s)
		if at == nil {
			return append(out, []string{s})
		}
		inner := s[at[0]+1 : at[1]-1]
		values := []string{s[at[0]:at[1]]}
		if m := rangeRe.FindStringSubmatch(inner); m != nil {
			from, _ := strconv.Atoi(m[1])
			to, _ := strconv.Atoi(m[2])
			width := 0
			if m[1][0] == '0' || m[2][0] == '0' {
				width = max(len(m[1]), len(m[2]))
			}
			values = nil
			for n := from; n <= to && len(values) < maxValues; n++ {
				values = append(values, fmt.Sprintf("%0*d", width, n))
			}
		} else if strings.Contains(inner, ",") {
			values = strings.SplitN(inner, ",", maxValues+1)
			values = values[:min(len(values), maxValues)]
		}
		out = append(out, []string{s[:at[0]]}, values)
		s = s[at[1]:]
	}
}

// expand reads what begins with $ or ` at i: the values it stands for, none when nobody knows, and
// where it ends.
func (r *shellReader) expand(s string, i, depth int, remote bool) ([]string, int) {
	if s[i] == '`' {
		end := strings.IndexByte(s[i+1:], '`')
		if end < 0 {
			return nil, len(s)
		}
		r.read(s[i+1:i+1+end], depth+1, remote)
		return nil, i + end + 1
	}
	rest := s[i+1:]
	switch {
	case strings.HasPrefix(rest, "("):
		end := closing(s, i+1)
		if !strings.HasPrefix(rest, "((") {
			r.read(s[i+2:end], depth+1, remote)
		}
		return nil, end
	case strings.HasPrefix(rest, "{"):
		end := strings.IndexByte(rest, '}')
		if end < 0 {
			return nil, len(s)
		}
		name, or, hasOr := strings.Cut(rest[1:end], ":-")
		values := r.vars[name]
		if values == nil && hasOr && !strings.ContainsAny(or, "$`") {
			values = []string{or}
		}
		return values, i + 1 + end
	}
	n := 0
	for n < len(rest) && (rest[n] == '_' || rest[n] >= '0' && rest[n] <= '9' || rest[n]|0x20 >= 'a' && rest[n]|0x20 <= 'z') {
		n++
	}
	if n == 0 {
		if rest == "" || strings.IndexByte(" \t\n\"'", rest[0]) >= 0 {
			return []string{"$"}, i
		}
		return nil, i + 1 // $?, $1 and the like
	}
	return r.vars[rest[:n]], i + n
}

// closing is where the bracket that opens at i closes, or the end. What stands in quotes, in a
// comment or in a text that a command reads (<<) closes nothing and opens nothing.
func closing(s string, i int) int {
	level, quoted, sum := 0, false, strings.HasPrefix(s[i:], "((")
	var heredocs []string
	for ; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\':
			i++
		case c == '"':
			quoted = !quoted
		case c == '$' && strings.HasPrefix(s[i:], "$("):
			i = closing(s, i+1)
		case quoted:
		case c == '\'':
			end := strings.IndexByte(s[i+1:], '\'')
			if end < 0 {
				return len(s)
			}
			i += end + 1
		case c == '#' && strings.IndexByte(" \t\n;&|(", s[max(i-1, 0)]) >= 0:
			end := strings.IndexByte(s[i:], '\n')
			if end < 0 {
				return len(s)
			}
			i += end - 1
		case c == '<' && !sum && strings.HasPrefix(s[i:], "<<<"):
			i += 2
		case c == '<' && !sum && strings.HasPrefix(s[i:], "<<"):
			end, at := heredocEnd(s, i+2)
			if end != "" {
				heredocs = append(heredocs, end)
			}
			i = at - 1
		case c == '\n' && len(heredocs) > 0:
			for _, end := range heredocs {
				i = skipHeredoc(s, i, end)
			}
			heredocs = nil
		case c == '(':
			level++
		case c == ')':
			if level--; level == 0 {
				return i
			}
		}
	}
	return len(s)
}

// heredocEnd reads the word after <<, which ends the text that follows, and where the word ends.
func heredocEnd(s string, i int) (string, int) {
	if i < len(s) && s[i] == '-' {
		i++
	}
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	n := i
	for n < len(s) && strings.IndexByte(" \t\n;|&<>()", s[n]) < 0 {
		n++
	}
	return strings.Trim(strings.ReplaceAll(s[i:n], "\\", ""), `'"`), n
}

// skipHeredoc is the end of the line that ends a text which begins after i.
func skipHeredoc(s string, i int, end string) int {
	for i < len(s) {
		line, _, more := strings.Cut(s[i+1:], "\n")
		i += len(line) + 1
		if !more {
			return len(s)
		}
		if strings.Trim(line, "\t\r") == end {
			return i
		}
	}
	return i
}

func isAssignment(w string) (name, value string, ok bool) {
	name, value, ok = strings.Cut(w, "=")
	if !ok || name == "" || strings.Trim(name, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_") != "" || name[0] <= '9' {
		return "", "", false
	}
	return name, value, true
}

// Programs that run another one, with those of their options that take a value: the letters, and
// the long ones.
var wrappers = map[string]struct {
	letters string
	long    []string
}{
	"sudo": {"ugpCTUDRrth", []string{"user", "group", "host", "prompt", "chdir", "chroot", "close-from", "command-timeout", "other-user", "role", "type"}},
	"doas": {"uC", nil}, "env": {"uCS", []string{"unset", "chdir"}}, "timeout": {"ks", []string{"kill-after", "signal"}},
	"nice": {"n", []string{"adjustment"}}, "ionice": {"cnp", []string{"class", "classdata", "pid"}}, "nohup": {}, "setsid": {},
	"stdbuf": {"ioe", []string{"input", "output", "error"}}, "exec": {"a", nil}, "command": {}, "builtin": {}, "time": {"fo", []string{"format", "output"}},
	"sshpass": {"pfdP", nil}, "xargs": {"nPILsadEl", []string{"arg-file", "delimiter", "max-args", "max-chars", "max-procs", "process-slot-var"}},
	"watch": {"n", []string{"interval"}}, "caffeinate": {"tw", nil}, "unbuffer": {}, "proxychains4": {"f", nil}, "torsocks": {}, "chronic": {},
}

var shells = []string{"sh", "bash", "zsh", "dash", "ksh", "ash"}

// command looks at one simple command.
func (r *shellReader) command(words []shWord, depth int, remote bool) {
	assign := func(w shWord) bool {
		name, _, ok := isAssignment(w.one())
		if !ok {
			return false
		}
		values := make([]string, 0, len(w))
		for _, v := range w {
			if _, rest, ok := strings.Cut(v, "="); ok {
				values = append(values, rest)
			}
		}
		r.vars[name] = values
		return true
	}
	for len(words) > 0 {
		w := words[0].one()
		if assign(words[0]) {
			words = words[1:]
			continue
		}
		switch w {
		case "export", "local", "readonly", "declare", "typeset":
			for _, v := range words[1:] {
				assign(v)
			}
			return
		case "do", "then", "else", "elif", "if", "while", "until", "!", "{":
			words = words[1:]
			continue
		case "for", "select":
			if len(words) > 3 && words[2].one() == "in" {
				var values []string
				for _, v := range words[3:] {
					values = append(values, v...)
				}
				r.vars[words[1].one()] = values[:min(len(values), maxValues)]
			}
			return
		}
		break
	}
	if len(words) == 0 {
		return
	}
	program := path.Base(words[0].one())
	args := words[1:]
	if takes, ok := wrappers[program]; ok {
		opts := readOptions(args, takes.letters, takes.long, false)
		if program == "timeout" && len(opts.rest) > 0 {
			opts.rest = opts.rest[1:] // how long
		}
		r.command(opts.rest, depth, remote)
		return
	}
	switch {
	case slices.Contains(shells, program):
		for i, a := range args {
			if v := a.one(); strings.HasPrefix(v, "-") && !strings.HasPrefix(v, "--") && strings.HasSuffix(v, "c") && i+1 < len(args) {
				for _, inner := range args[i+1] {
					r.read(inner, depth+1, remote)
				}
				return
			}
		}
	case program == "eval":
		r.read(joined(args), depth+1, remote)
	case program == "ssh" || program == "autossh":
		opts := readOptions(args, "BbcDEeFIiJLlmMOopPQRSWw", nil, false)
		if program == "ssh" {
			opts = readOptions(args, "BbcDEeFIiJLlmOopPQRSWw", nil, false)
		}
		if opts.has("V") || opts.has("Q") || opts.has("G") || opts.has("O") || len(opts.rest) == 0 {
			return
		}
		r.reach(opts.rest[0], opts, remote)
		if inner := joined(opts.rest[1:]); mayReachServer(inner) {
			r.read(inner, depth+1, true)
		}
	case program == "mosh" || program == "ssh-copy-id":
		opts := readOptions(args, map[string]string{"mosh": "p", "ssh-copy-id": "ipoFt"}[program], nil, false)
		if len(opts.rest) > 0 {
			r.reach(opts.rest[0], opts, remote)
		}
	case program == "sftp":
		opts := readOptions(args, "BbcDFiJloPRSsX", nil, false)
		if len(opts.rest) > 0 {
			for _, v := range opts.rest[0] {
				if host, ok := hostOfPath(v); ok {
					v = host
				}
				r.reach(shWord{v}, opts, remote)
			}
		}
	case program == "scp":
		opts := readOptions(args, "cDFiJloPSX", nil, false)
		for _, a := range opts.rest {
			r.reachPath(a, opts, remote)
		}
	case program == "rsync":
		opts := readOptions(args, "efTBM", rsyncTakes, true)
		for _, a := range opts.rest {
			r.reachPath(a, options{}, remote)
		}
	}
}

var rsyncTakes = []string{"rsh", "rsync-path", "filter", "exclude", "exclude-from", "include", "include-from", "files-from", "temp-dir", "partial-dir",
	"backup-dir", "suffix", "bwlimit", "timeout", "contimeout", "port", "address", "sockopts", "password-file", "log-file", "log-file-format", "out-format",
	"compare-dest", "copy-dest", "link-dest", "chmod", "chown", "usermap", "groupmap", "info", "debug", "max-size", "min-size", "max-delete", "block-size",
	"skip-compress", "compress-level", "compress-choice", "checksum-choice", "copy-as", "early-input", "stop-after", "stop-at", "remote-option", "modify-window", "iconv", "protocol", "outbuf"}

func joined(words []shWord) string {
	parts := make([]string, len(words))
	for i, w := range words {
		parts[i] = w.one()
	}
	return strings.Join(parts, " ")
}

// options are the options of a program, and what stands after or between them.
type options struct {
	flags map[string][]string
	rest  []shWord
}

func (o options) has(name string) bool { return len(o.flags[name]) > 0 }

// readOptions reads options as getopt does: takes are the letters that take a value, which stands
// right behind the letter or is the next word, and long the names that do. After the first word
// that is no option, programs that run another command take no more of them; for those that take
// files the options may go on.
func readOptions(args []shWord, takes string, long []string, files bool) options {
	o := options{flags: map[string][]string{}}
	for i := 0; i < len(args); i++ {
		a := args[i].one()
		switch {
		case a == "--":
			o.rest = append(o.rest, args[i+1:]...)
			return o
		case strings.HasPrefix(a, "--"):
			name, _, has := strings.Cut(a[2:], "=")
			if !has && slices.Contains(long, name) {
				i++
			}
			o.flags[name] = append(o.flags[name], "")
		case len(a) > 1 && a[0] == '-':
			for n := 1; n < len(a); n++ {
				letter := a[n : n+1]
				if !strings.Contains(takes, letter) {
					o.flags[letter] = append(o.flags[letter], "")
					continue
				}
				value := a[n+1:]
				if value == "" && i+1 < len(args) {
					i++
					value = args[i].one()
				}
				o.flags[letter] = append(o.flags[letter], value)
				break
			}
		case !files:
			o.rest = append(o.rest, args[i:]...)
			return o
		default:
			o.rest = append(o.rest, args[i])
		}
	}
	return o
}

// hostOfPath is the machine of a file on another one: user@host:path, host::module or a URL.
func hostOfPath(v string) (string, bool) {
	for _, scheme := range []string{"scp://", "sftp://", "rsync://"} {
		if rest, ok := strings.CutPrefix(v, scheme); ok {
			return hostOfURL(rest)
		}
	}
	if at := strings.IndexByte(v, '['); at >= 0 && !strings.Contains(v[:at], "/") {
		if end := strings.Index(v, "]:"); end > at {
			return v[:at] + v[at+1:end], true
		}
	}
	host, rest, ok := strings.Cut(v, ":")
	before, _, _ := strings.Cut(rest, "/")
	switch {
	case !ok || len(host) < 2 || strings.Contains(host, "/"):
		return "", false // one letter is a disk of Windows
	case !strings.Contains(host, "@") && strings.Contains(before, "@"):
		return "", false // user:password@host, which none of these programs take: that is no host
	}
	return host, true
}

// hostOfURL is [user@]host of what follows the // of an address. A password goes no further.
func hostOfURL(rest string) (string, bool) {
	place, path, _ := strings.Cut(rest, "/")
	at := strings.LastIndexByte(place, '@')
	if at < 0 {
		// An @ behind the slash: the slash was a part of the password.
		return withoutPort(place), !strings.Contains(path, "@")
	}
	user, _, _ := strings.Cut(place[:at], ":")
	return user + "@" + withoutPort(place[at+1:]), true
}

func withoutPort(host string) string {
	if at := strings.LastIndexByte(host, ':'); at >= 0 && !strings.HasSuffix(host, "]") && strings.Count(host, ":") == 1 {
		host = host[:at]
	}
	return host
}

func (r *shellReader) reachPath(w shWord, opts options, remote bool) {
	for _, v := range w {
		if host, ok := hostOfPath(v); ok {
			r.reach(shWord{host}, opts, remote)
		}
	}
}

// Hosts of repositories: what an agent does there is git's business. For all others, the user
// says it: they are reached as git@.
var gitHosts = []string{"github.com", "ssh.github.com", "bitbucket.org", "codeberg.org", "git.sr.ht", "ssh.dev.azure.com"}

// reach notes where a program goes: [user@]host, or an ssh:// address.
func (r *shellReader) reach(w shWord, opts options, remote bool) {
	for _, v := range w {
		if rest, ok := strings.CutPrefix(v, "ssh://"); ok {
			if v, ok = hostOfURL(rest); !ok {
				continue
			}
		}
		user := ""
		if l := opts.flags["l"]; len(l) > 0 {
			user = l[0]
		}
		if at := strings.LastIndexByte(v, '@'); at >= 0 {
			user, v = v[:at], v[at+1:]
		}
		if strings.Contains(v, unknown) {
			continue
		}
		called, name := v, v
		if !remote {
			host, login := r.configured(v, opts)
			if host != "" {
				name = host
			}
			if user == "" {
				user = login
			}
		}
		for _, o := range opts.flags["o"] {
			key, value, ok := strings.Cut(o, "=")
			if !ok {
				key, value, _ = strings.Cut(o, " ")
			}
			switch value = strings.TrimSpace(value); {
			case value == "":
			case strings.EqualFold(strings.TrimSpace(key), "hostname"):
				name = value
			case strings.EqualFold(strings.TrimSpace(key), "user") && user == "":
				user = value
			}
		}
		name, ok := core.ServerName(name)
		if !ok || user == "git" || slices.Contains(gitHosts, name) || (net.ParseIP(name) == nil && !remote && sameMachine(name, r.self)) {
			continue
		}
		if len(r.found) >= maxServersSent || slices.ContainsFunc(r.found, func(f gen.ServerReached) bool { return f.Name == name }) {
			continue
		}
		reached := gen.ServerReached{Name: name}
		if alias, ok := core.ServerName(called); ok && alias != name {
			reached.Called = &alias
		}
		r.found = append(r.found, reached)
	}
}

func sameMachine(name, self string) bool {
	self, ok := core.ServerName(self)
	return ok && name == self
}

// ---- ~/.ssh/config ----

// sshConfig is what an ssh configuration says of names, in its order: the first that fits counts.
type sshConfig struct {
	entries []sshEntry
}

type sshEntry struct {
	patterns   []string
	host, user string
}

func (r *shellReader) configured(name string, opts options) (host, user string) {
	if r.home == "" {
		return "", ""
	}
	file := filepath.Join(r.home, ".ssh", "config")
	if v := opts.flags["F"]; len(v) > 0 && v[0] != "" {
		file = v[0]
		if rest, ok := strings.CutPrefix(file, "~/"); ok {
			file = filepath.Join(r.home, rest)
		}
	}
	conf := r.configs[file]
	if conf == nil {
		conf = &sshConfig{}
		conf.read(file, filepath.Join(r.home, ".ssh"), 0)
		if r.configs == nil {
			r.configs = map[string]*sshConfig{}
		}
		r.configs[file] = conf
	}
	for _, e := range conf.entries {
		if (host != "" || e.host == "") && (user != "" || e.user == "") || !matchesHost(e.patterns, name) {
			continue
		}
		if host == "" && e.host != "" {
			host = strings.ReplaceAll(strings.ReplaceAll(e.host, "%%", "%"), "%h", name)
		}
		if user == "" {
			user = e.user
		}
	}
	return host, user
}

func matchesHost(patterns []string, name string) bool {
	matches := false
	for _, p := range patterns {
		not := strings.HasPrefix(p, "!")
		if ok, _ := path.Match(strings.NewReplacer("[", `\[`, `\`, `\\`).Replace(strings.TrimPrefix(p, "!")), name); ok {
			if not {
				return false
			}
			matches = true
		}
	}
	return matches
}

func (c *sshConfig) read(file, dir string, depth int) {
	f, err := os.Open(file)
	if err != nil || depth > 4 || len(c.entries) > 5000 {
		return
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() || info.Size() > 4<<20 {
		return
	}
	at := sshEntry{patterns: []string{"*"}}
	keep := func() {
		if at.host != "" || at.user != "" {
			c.entries = append(c.entries, at)
		}
	}
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		line := strings.TrimSpace(lines.Text())
		if line == "" || line[0] == '#' {
			continue
		}
		end := strings.IndexAny(line, " \t=")
		if end < 0 {
			continue
		}
		key, value := strings.ToLower(line[:end]), strings.TrimSpace(strings.TrimLeft(line[end:], " \t="))
		values := strings.Fields(strings.ReplaceAll(value, `"`, ""))
		if len(values) == 0 {
			continue
		}
		switch key {
		case "host":
			keep()
			at = sshEntry{patterns: values}
		case "match":
			keep()
			at = sshEntry{}
			if len(values) == 1 && strings.EqualFold(values[0], "all") {
				at.patterns = []string{"*"}
			}
		case "hostname":
			if at.host == "" {
				at.host = values[0]
			}
		case "user":
			if at.user == "" {
				at.user = values[0]
			}
		case "include":
			keep()
			at.host, at.user = "", ""
			for _, v := range values {
				if rest, ok := strings.CutPrefix(v, "~/"); ok {
					v = filepath.Join(filepath.Dir(dir), rest)
				} else if !filepath.IsAbs(v) {
					v = filepath.Join(dir, v)
				}
				found, _ := filepath.Glob(v)
				for _, name := range found[:min(len(found), 100)] {
					c.read(name, dir, depth+1)
				}
			}
		}
	}
	keep()
}
