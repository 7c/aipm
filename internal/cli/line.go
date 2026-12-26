package cli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/client"
)

const lineUsage = `aipm line [--json]              what waits on you, in one line
       aipm line install|uninstall    show it as Claude Code's status line, or no more`

const (
	lineProjects = 3
	// The line is asked for after each message of the agent, and new questions come from others too.
	lineEvery    = 60 // seconds
	linePatience = 2 * time.Second
	// Claude Code writes to stdin at once. Elsewhere it may be a pipe that nobody writes to or closes.
	lineStdin = 300 * time.Millisecond
)

// cmdLine prints one line on what waits on the human across projects, for the status line of
// Claude Code or a prompt. It never fails: what it printed last would go blank.
func (a *app) cmdLine(args []string) error {
	flags, pos := parse(args)
	if len(pos) == 1 && pos[0] == "install" {
		return a.installLine()
	}
	if len(pos) == 1 && pos[0] == "uninstall" {
		return a.uninstallLine()
	}
	if len(pos) > 0 {
		return usageError(lineUsage)
	}
	here := a.lineProject()
	var n gen.Needs
	c := *a.c
	c.HTTP = a.httpc(linePatience)
	err := c.Do(context.Background(), "GET", "/api/v1/needs", nil, &n)
	if first(flags, "json") != "" {
		if err != nil {
			return err
		}
		return json.NewEncoder(a.Stdout).Encode(n)
	}
	// Claude Code captures the line and draws it, colours and links included.
	st := style{on: a.Getenv("AIPM_COLOR") != "never" && a.Getenv("NO_COLOR") == "" && a.Getenv("TERM") != "dumb"}
	if err != nil {
		fmt.Fprintln(a.Stdout, st.dim(noNumber(err)))
		return nil
	}
	fmt.Fprintln(a.Stdout, a.needsLine(n, here, st))
	return nil
}

// noNumber says in one line why there is no number.
func noNumber(err error) string {
	var e *client.APIError
	switch {
	case !errors.As(err, &e):
		return "AIPM not reachable"
	case e.Status == 404:
		return "AIPM server is older than this command"
	case e.Status == 401 || e.Status == 403:
		return "AIPM does not let this machine in: aipm connect"
	}
	return fmt.Sprintf("AIPM has a problem (HTTP %d)", e.Status)
}

// lineProject is the project one works in: Claude Code says on stdin where that is, otherwise it
// is the working directory. Empty when there is none.
func (a *app) lineProject() string {
	dir := a.Cwd
	if a.Stdin != nil && !a.isTerminal(a.Stdin) {
		told := make(chan string, 1)
		go func() {
			var in struct {
				Cwd       string `json:"cwd"`
				Workspace struct {
					CurrentDir string `json:"current_dir"`
				} `json:"workspace"`
			}
			_ = json.NewDecoder(io.LimitReader(a.Stdin, 1<<20)).Decode(&in)
			told <- cmp.Or(in.Workspace.CurrentDir, in.Cwd)
		}()
		select {
		case where := <-told:
			dir = cmp.Or(where, dir)
		case <-time.After(lineStdin):
		}
	}
	if conf, err := projectConf(dir); err == nil && conf != nil {
		return conf.Project
	}
	return ""
}

func (a *app) needsLine(n gen.Needs, here string, st style) string {
	link := func(path, text string) string {
		if !st.on {
			return text
		}
		return "\x1b]8;;" + a.uiURL(path) + "\x1b\\" + text + "\x1b]8;;\x1b\\"
	}
	name := st.dim("AIPM")
	switch n.Total {
	case 0:
		return name + " " + st.dim("nothing needs you")
	case 1:
		name += " " + link("/", st.paint("1 needs you", cBold, cYellow))
	default:
		name += " " + link("/", st.paint(fmt.Sprintf("%d need you", n.Total), cBold, cYellow))
	}
	parts := []string{name}
	projects := slices.Clone(n.Projects)
	isHere := func(p gen.ProjectNeeds) bool {
		return here != "" && (p.Id == here || strings.EqualFold(p.Handle, here))
	}
	if i := slices.IndexFunc(projects, isHere); i > 0 {
		p := projects[i]
		projects = slices.Insert(slices.Delete(projects, i, i+1), 0, p)
	}
	for i, p := range projects {
		if i == lineProjects {
			parts = append(parts, st.dim(fmt.Sprintf("+%d", len(projects)-i)))
			break
		}
		called := "here"
		if !isHere(p) {
			called = printable(p.Name)
		}
		parts = append(parts, link("/p/"+p.Handle, fmt.Sprintf("%s %d", called, p.Count)))
	}
	return strings.Join(parts, st.dim(" · "))
}

// printable is a name without what a terminal would take for a command, and not too long.
func printable(name string) string {
	name = strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, name)
	if r := []rune(name); len(r) > 24 {
		return strings.TrimSpace(string(r[:23])) + "…"
	}
	return name
}

// ---- Claude Code's settings ----

const statusLineKey = "statusLine"

var lineOfAIPM = regexp.MustCompile(`^('([^']*/)?aipm[^/']*'|([^\s'";|&]*/)?aipm[^\s/'";|&]*) line$`)
var lineURL = regexp.MustCompile(`^AIPM_URL='[^']*' `)

// ourLine recognises the command that installLine wrote, wherever the program was then. A command
// of the human's that only calls it at its end is theirs.
func (a *app) ourLine(command string) bool {
	command = lineURL.ReplaceAllString(command, "")
	bin, err := a.executable()
	return lineOfAIPM.MatchString(command) || err == nil && command == lineCommand(bin, "")
}

func lineCommand(bin, url string) string {
	command := "'" + strings.ReplaceAll(bin, "'", `'\''`) + "' line"
	if url != "" {
		command = "AIPM_URL='" + strings.ReplaceAll(url, "'", `'\''`) + "' " + command
	}
	return command
}

// claudeSettings is the file of settings of this user's Claude Code; a link is followed, so that
// it stays one.
func (a *app) claudeSettings() (string, error) {
	if a.NoCwd {
		return "", errors.New("the settings of your Claude Code are not here: run `aipm line install` on that machine")
	}
	dir := cmp.Or(a.Getenv("CLAUDE_CONFIG_DIR"), filepath.Join(a.userHome(), ".claude"))
	if !filepath.IsAbs(dir) {
		return "", errors.New("where Claude Code has its settings is not known: CLAUDE_CONFIG_DIR has to be a full path")
	}
	file := filepath.Join(dir, "settings.json")
	real, err := filepath.EvalSymlinks(file)
	if err == nil {
		return real, nil
	}
	if to, isLink := os.Readlink(file); isLink == nil {
		return "", fmt.Errorf("%s is a link to %s, and there is no such file: nothing was changed", homely(file, a.userHome()), to)
	}
	return file, nil
}

func (a *app) installLine() error {
	file, err := a.claudeSettings()
	if err != nil {
		return err
	}
	opts, err := a.integrationOptions()
	if err != nil {
		return err
	}
	text, err := readOrEmpty(file)
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(text)) == 0 {
		text = []byte("{\n}\n")
	}
	shown := homely(file, a.userHome())
	at, command, err := findStatusLine(text)
	if err != nil {
		return fmt.Errorf("%s is not plain JSON (%w): nothing was changed. Add this to it yourself: \"statusLine\": {\"type\": \"command\", \"command\": \"aipm line\"}", shown, err)
	}
	if command != nil {
		if a.ourLine(*command) {
			a.done("Claude Code shows it already (%s).\n", shown)
			return nil
		}
		return fmt.Errorf("Claude Code has a status line of your own already: %s\nTo have both, let that command also run `aipm line`; it is one line of text", *command)
	}
	value, err := lineSettings(opts.Bin, opts.URL)
	if err != nil {
		return err
	}
	if text, err = insertStatusLine(text, at, value); err != nil {
		return err
	}
	if err := keepMode(file, text); err != nil {
		return err
	}
	a.done("What waits on you is in the status line of Claude Code (%s).\n", shown)
	fmt.Fprintln(a.Stdout, a.look().prose("Open sessions show it with the next message. Take it out with `aipm line uninstall`."))
	return nil
}

func (a *app) uninstallLine() error {
	file, err := a.claudeSettings()
	if err != nil {
		return err
	}
	text, err := readOrEmpty(file)
	if err != nil {
		return err
	}
	none := func() error {
		fmt.Fprintln(a.Stdout, a.look().dim("Claude Code's status line does not come from AIPM; nothing to remove."))
		return nil
	}
	if len(bytes.TrimSpace(text)) == 0 {
		return none()
	}
	at, command, err := findStatusLine(text)
	if err != nil {
		return fmt.Errorf("%s is not plain JSON: %w", homely(file, a.userHome()), err)
	}
	if command == nil || !a.ourLine(*command) {
		return none()
	}
	if err := keepMode(file, slices.Concat(text[:at.from], text[at.to:])); err != nil {
		return err
	}
	a.done("The line is out of Claude Code's status line.\n")
	return nil
}

// lineSettings is the value of statusLine, two spaces deep as Claude Code writes its settings.
func lineSettings(bin, url string) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("  ", "  ")
	err := enc.Encode(struct {
		Type            string `json:"type"`
		Command         string `json:"command"`
		RefreshInterval int    `json:"refreshInterval"`
	}{"command", lineCommand(bin, url), lineEvery})
	return bytes.TrimSpace(b.Bytes()), err
}

// entrySpan is a part of a text. For an entry of an object it reaches from the end of what stands
// before it, comma included, to its own end.
type entrySpan struct{ from, to int }

// findStatusLine finds the entry in the settings, and its command; without one, where the last
// entry ends (from) and whether there is any (to > from). The text itself is never written anew:
// the human's spacing and order stay.
func findStatusLine(text []byte) (at entrySpan, command *string, err error) {
	dec := json.NewDecoder(bytes.NewReader(text))
	tok, err := dec.Token()
	if err != nil {
		return at, nil, err
	}
	if tok != json.Delim('{') {
		return at, nil, errors.New("it is not an object")
	}
	end, count := int(dec.InputOffset()), 0
	var found *entrySpan
	for dec.More() {
		before := end
		key, err := dec.Token()
		if err != nil {
			return at, nil, err
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return at, nil, err
		}
		end = int(dec.InputOffset())
		count++
		if key == statusLineKey {
			found = &entrySpan{before, end}
			var v struct {
				Command string `json:"command"`
			}
			_ = json.Unmarshal(value, &v)
			command = &v.Command
			if count == 1 { // the first: the comma after it goes with it
				if rest := bytes.TrimLeft(text[end:], " \t\r\n"); len(rest) > 0 && rest[0] == ',' {
					found.to = len(text) - len(rest) + 1
				}
			}
		}
	}
	if _, err := dec.Token(); err != nil {
		return at, nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return at, nil, errors.New("something follows the object")
	}
	if found != nil {
		return *found, command, nil
	}
	return entrySpan{end, end + count}, nil, nil
}

func insertStatusLine(text []byte, at entrySpan, value []byte) ([]byte, error) {
	entry := "\n  \"" + statusLineKey + "\": " + string(value)
	if at.to > at.from {
		entry = "," + entry
	}
	rest := text[at.from:]
	if !bytes.HasPrefix(bytes.TrimLeft(rest, " \t"), []byte("\n")) {
		entry += "\n"
	}
	out := slices.Concat(text[:at.from], []byte(entry), rest)
	if !json.Valid(out) {
		return nil, errors.New("the settings would not be valid any more; nothing was changed")
	}
	return out, nil
}

// keepMode replaces a file in one step and leaves it as readable as it was.
func keepMode(path string, content []byte) error {
	mode := os.FileMode(0o600)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".settings-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(content)
	if err = errors.Join(err, tmp.Chmod(mode), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
