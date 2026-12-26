package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// ask puts questions on the board, in projects that are made for them.
func (f *fixture) ask(project string, questions ...string) string {
	f.t.Helper()
	ctx, loc := context.Background(), "/srv/"+project
	res, err := f.svc.EnsureProject(ctx, gen.ProjectEnsure{Location: &loc, Name: &project}, "")
	if err != nil {
		f.t.Fatal(err)
	}
	for _, q := range questions {
		if _, err := f.svc.AskDecision(ctx, res.Project.Handle, gen.DecisionCreate{Question: q}, "claude:x"); err != nil {
			f.t.Fatal(err)
		}
	}
	return res.Project.Handle
}

func TestTheLineSaysWhatWaitsAcrossProjects(t *testing.T) {
	f := newFixture(t)
	line := func(stdin string, args ...string) string {
		t.Helper()
		code, out, errOut := f.runWith(map[string]string{"AIPM_COLOR": "never"}, append([]string{"line"}, args...)...)
		if stdin != "" {
			code, out, errOut = f.runIn(t.TempDir(), stdin, append([]string{"line"}, args...)...)
			out = stripANSI(out)
		}
		if code != 0 || errOut != "" || strings.Count(out, "\n") != 1 {
			t.Fatalf("line: %d %q %q", code, out, errOut)
		}
		return strings.TrimSuffix(out, "\n")
	}
	if got := line(""); got != "AIPM nothing needs you" {
		t.Errorf("nothing: %q", got)
	}
	f.ask("Blog", "Which photo?")
	if got := line(""); got != "AIPM 1 needs you · Blog 1" {
		t.Errorf("one: %q", got)
	}
	f.ask("Shop front", "Keep it?", "Ship on Friday?", "Which bank?")
	f.ask("Docs", "In German too?", "Which font?")
	f.ask("Infra", "Which region?")
	if got := line(""); got != "AIPM 7 need you · Shop front 3 · Docs 2 · Blog 1 · +1" {
		t.Errorf("the three with the most, and how many more: %q", got)
	}

	// The project one works in comes first. Claude Code says on stdin where that is.
	f.run("", "project", "--name", "Here")
	conf, err := FindConf(f.dir)
	if err != nil || conf == nil {
		t.Fatal(err)
	}
	if _, err := f.svc.AskDecision(context.Background(), conf.Project, gen.DecisionCreate{Question: "Go on?"}, "claude:x"); err != nil {
		t.Fatal(err)
	}
	stdin, _ := json.Marshal(map[string]any{"session_id": "abc", "cwd": "/", "workspace": map[string]any{"current_dir": filepath.Join(f.dir, "api")}})
	if got := line(string(stdin)); got != "AIPM 8 need you · here 1 · Shop front 3 · Docs 2 · +2" {
		t.Errorf("here first: %q", got)
	}
	if got := line("not json"); !strings.HasPrefix(got, "AIPM 8 need you") {
		t.Errorf("whatever comes in: %q", got)
	}

	var n gen.Needs
	if code, out, _ := f.run("", "line", "--json"); code != 0 || json.Unmarshal([]byte(out), &n) != nil || n.Total != 8 {
		t.Errorf("for machines: %d %q", code, out)
	}
}

func TestTheLineIsColouredThoughClaudeCodeCapturesIt(t *testing.T) {
	f := newFixture(t)
	handle := f.ask("Blog", "Which photo?")
	_, out, _ := f.run("{}", "line")
	if !strings.Contains(out, "\x1b[1;33m") || !strings.Contains(out, "\x1b]8;;"+f.url+"/p/"+handle+"\x1b\\") {
		t.Errorf("amber, with links: %q", out)
	}
	if _, out, _ := f.runWith(map[string]string{"NO_COLOR": "1"}, "line"); strings.Contains(out, "\x1b") {
		t.Errorf("not where no colour is wanted: %q", out)
	}
}

// A name of a project comes from an agent. It must not draw on the terminal.
func TestTheLineTakesNoCommandsFromAName(t *testing.T) {
	// The server takes no such name any more; a line of an older one is no place to find out.
	if got := printable("Bl\x1b[31mog\n\u202e"); got != "Bl[31mog" {
		t.Errorf("%q", got)
	}
	if got := printable("A name that goes on and on for ever"); got != "A name that goes on and…" {
		t.Errorf("%q", got)
	}
}

func TestTheLineSaysWhyThereIsNoNumber(t *testing.T) {
	for status, want := range map[int]string{
		404: "AIPM server is older than this command\n", 401: "AIPM does not let this machine in: aipm connect\n", 403: "AIPM does not let this machine in: aipm connect\n", 500: "AIPM has a problem (HTTP 500)\n",
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
		f := newFixture(t)
		f.url = srv.URL
		if code, out, errOut := f.runWith(map[string]string{"NO_COLOR": "1"}, "line"); code != 0 || out != want || errOut != "" {
			t.Errorf("HTTP %d: %d %q %q, want %q", status, code, out, errOut, want)
		}
		srv.Close()
	}
}

func TestTheLineStaysQuietWhenTheServerIsAway(t *testing.T) {
	f := newFixture(t)
	f.url = "http://127.0.0.1:1"
	if code, out, errOut := f.runWith(map[string]string{"NO_COLOR": "1"}, "line"); code != 0 || out != "AIPM not reachable\n" || errOut != "" {
		t.Errorf("%d %q %q", code, out, errOut)
	}
}

func TestTheLineIsPutIntoClaudeCodeOnlyWhenAsked(t *testing.T) {
	f := newFixture(t)
	file := filepath.Join(f.home, ".claude", "settings.json")
	read := func() string {
		t.Helper()
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	write := func(text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	for command, ours := range map[string]bool{
		"'/usr/local/bin/aipm' line": true, "aipm line": true, "AIPM_URL='https://aipm.example.com' '/opt/bin/aipm' line": true,
		"~/.claude/mine.sh": false, "'/opt/bin/aipm' line | tr a b": false, "/srv/aipm/mine.sh line": false,
	} {
		if (&app{Env: Env{Getenv: os.Getenv}}).ourLine(command) != ours {
			t.Errorf("%s: ours should be %v", command, ours)
		}
	}

	// Everything else in the file stays to the letter.
	before := "{\n  \"model\": \"opus\",\n  \"env\": { \"B\": \"1\",   \"A\": \"2\" }\n}\n"
	write(before)
	if code, out, errOut := f.run("", "line", "install"); code != 0 || !strings.Contains(out, "status line") {
		t.Fatalf("install: %d %q %q", code, out, errOut)
	}
	after := read()
	if !strings.HasPrefix(after, "{\n  \"model\": \"opus\",\n  \"env\": { \"B\": \"1\",   \"A\": \"2\" },\n  \"statusLine\": {") || !strings.HasSuffix(after, "}\n") {
		t.Errorf("the rest is untouched: %s", after)
	}
	var set struct {
		StatusLine struct {
			Type, Command   string
			RefreshInterval int
		}
	}
	if err := json.Unmarshal([]byte(after), &set); err != nil || set.StatusLine.Type != "command" || !strings.HasSuffix(set.StatusLine.Command, "' line") || set.StatusLine.RefreshInterval != 60 {
		t.Errorf("status line: %+v %v", set, err)
	}
	if info, _ := os.Stat(file); info.Mode().Perm() != 0o600 {
		t.Errorf("mode: %v", info.Mode())
	}
	if code, out, _ := f.run("", "line", "install"); code != 0 || read() != after {
		t.Errorf("twice is once: %d %q", code, out)
	}
	if code, _, errOut := f.run("", "line", "uninstall"); code != 0 || read() != before {
		t.Errorf("and it goes without a trace: %d %q %s", code, errOut, read())
	}
	if code, out, _ := f.run("", "line", "uninstall"); code != 0 || !strings.Contains(out, "nothing") {
		t.Errorf("nothing to remove: %d %q", code, out)
	}

	// A line of one's own is not taken away.
	mine := `{"statusLine": {"type": "command", "command": "~/.claude/mine.sh"}, "model": "opus"}`
	write(mine)
	if code, _, errOut := f.run("", "line", "install"); code == 0 || read() != mine || !strings.Contains(errOut, "~/.claude/mine.sh") || !strings.Contains(errOut, "aipm line") {
		t.Errorf("one's own: %d %q", code, errOut)
	}
	if code, _, _ := f.run("", "line", "uninstall"); code != 0 || read() != mine {
		t.Errorf("not ours to remove: %d %s", code, read())
	}

	for text, want := range map[string]string{
		"{}":              "{\n  \"statusLine\"",
		"":                "{\n  \"statusLine\"",
		"{ \"a\": 1, }":   "{ \"a\": 1, }",
		"[\"a\"]":         "[\"a\"]",
		"// mine\n{\n}\n": "// mine\n{\n}\n",
	} {
		write(text)
		f.run("", "line", "install")
		if got := read(); !strings.HasPrefix(got, want) || (want == text && got != text) {
			t.Errorf("%q became %q", text, got)
		}
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := f.run("", "line", "install"); code != 0 || !strings.Contains(read(), "statusLine") {
		t.Errorf("no settings yet: %d %q", code, errOut)
	}
}

// A line of the human's own that ends in ours, as `aipm line install` itself advises, is theirs.
func TestTheLineLeavesAStatusLineAloneThatOnlyCallsIt(t *testing.T) {
	for command, ours := range map[string]bool{
		"~/.claude/mine.sh; /usr/local/bin/aipm line":             false,
		"bash ~/.claude/mine.sh && $HOME/go/bin/aipm line":        false,
		"~/.claude/mine.sh; '/usr/local/bin/aipm' line":           false,
		"'/srv/a b/mine.sh' ; '/usr/local/bin/aipm' line":         false,
		"$HOME/go/bin/aipm line":                                  true,
		"'/srv/a b/aipm' line":                                    true,
		"AIPM_URL='https://aipm.example.com' '/srv/aipm' line":    true,
		"AIPM_URL='https://aipm.example.com' $HOME/bin/aipm line": true,
	} {
		f := newFixture(t)
		dir := filepath.Join(f.home, ".claude")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(dir, "settings.json")
		raw, _ := json.Marshal(map[string]any{"statusLine": map[string]any{"type": "command", "command": command, "padding": 1}})
		if err := os.WriteFile(file, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		if code, out, _ := f.run("", "line", "install"); (code == 0) != ours {
			t.Errorf("install with %s: %d %s", command, code, out)
		}
		f.run("", "line", "uninstall")
		if after, _ := os.ReadFile(file); (string(after) == string(raw)) == ours {
			t.Errorf("uninstall with %s: %s", command, after)
		}
	}
}

func TestTheLineDoesNotWaitForWhatNobodySends(t *testing.T) {
	f := newFixture(t)
	f.ask("Blog", "Which photo?")
	r, w := io.Pipe()
	defer w.Close()
	done := make(chan string, 1)
	go func() {
		var out bytes.Buffer
		env := map[string]string{"AIPM_URL": f.url, "HOME": f.home}
		Run(Env{Args: []string{"line"}, Stdin: r, Stdout: &out, Stderr: &out, Cwd: f.dir, Getenv: func(k string) string { return env[k] }, Version: "test", LookPath: nowhere})
		done <- stripANSI(out.String())
	}()
	select {
	case out := <-done:
		if !strings.Contains(out, "1 needs you") {
			t.Errorf("%q", out)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("it hangs on an open pipe")
	}
}

func TestTheLineKeepsALinkThatLeadsNowhereYet(t *testing.T) {
	f := newFixture(t)
	dir := filepath.Join(f.home, ".claude")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file, target := filepath.Join(dir, "settings.json"), filepath.Join(f.home, "claude.json")
	if err := os.Symlink(target, file); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := f.run("", "line", "install"); code == 0 || !strings.Contains(errOut, "claude.json") {
		t.Errorf("it should say that the file is not there: %d %q", code, errOut)
	}
	if to, err := os.Readlink(file); err != nil || to != target {
		t.Errorf("the link stays: %q %v", to, err)
	}
}
