package cli

import (
	"fmt"
	"github.com/7c/aipm/internal/ver"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The Makefile is how the human runs things by hand. These checks keep its agent targets
// pointing at the commands that do the work, without running them.

func runMake(t *testing.T, args ...string) string {
	t.Helper()
	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("make is not installed")
	}
	cmd := exec.Command("make", append([]string{"-C", filepath.Join("..", "..")}, args...)...)
	cmd.Env = makeEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("make %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

// makeEnv is the environment without what an outer `make test` adds: its flags must not leak
// into the make a test runs.
func makeEnv() (env []string) {
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); name != "MAKEFLAGS" && name != "MFLAGS" && name != "MAKELEVEL" {
			env = append(env, kv)
		}
	}
	return env
}

// writeFiles puts files into a directory, each with the folders it needs.
func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for file, text := range files {
		path := filepath.Join(dir, file)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

// makeOnABareMachine runs a target of a copy of the Makefile, with nothing around it and only the
// given commands (name to shell script) on the PATH.
func makeOnABareMachine(t *testing.T, commands map[string]string, args ...string) (string, error) {
	t.Helper()
	path, err := exec.LookPath("make")
	if err != nil {
		t.Skip("make is not installed")
	}
	makefile, err := os.ReadFile(filepath.Join("..", "..", "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	dir, bin := t.TempDir(), t.TempDir()
	writeFiles(t, dir, map[string]string{"Makefile": string(makefile)})
	for name, script := range commands {
		writeFiles(t, bin, map[string]string{name: "#!/bin/sh\n" + script + "\n"})
	}
	cmd := exec.Command(path, append([]string{"-C", dir}, args...)...)
	cmd.Env = append(makeEnv(), "PATH="+bin)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// Only macOS has `open`; a Linux desktop has xdg-open, and a server has neither.
func TestMakeOpenFindsTheProgramThatOpensABrowser(t *testing.T) {
	const url = "http://127.0.0.1:7999"
	open, xdg := `echo "by open: $1"`, `echo "by xdg-open: $1"`
	for _, tc := range []struct {
		name     string
		commands map[string]string
		says     string
	}{
		{"both", map[string]string{"open": open, "xdg-open": xdg}, "by open: " + url},
		{"only xdg-open", map[string]string{"xdg-open": xdg}, "by xdg-open: " + url},
		{"none", nil, "Open " + url + " in a browser"},
	} {
		out, err := makeOnABareMachine(t, tc.commands, "open", "ADDR=127.0.0.1:7999")
		if err != nil || !strings.Contains(out, tc.says) {
			t.Errorf("%s: make open should say %q: %v\n%s", tc.name, tc.says, err, out)
		}
	}
}

// A fresh machine does not have every tool. The target says which one is missing.
func TestMakeSaysWhichToolIsMissing(t *testing.T) {
	const nothing = "exit 0"
	withoutCompiler := `case "$2" in GOOS) echo linux ;; CGO_ENABLED) echo 0 ;; esac`
	builds := map[string]string{"go": nothing, "mkdir": nothing, "touch": nothing, "mv": nothing, "du": nothing, "cut": nothing, "date": nothing}
	with := func(more ...string) map[string]string {
		all := maps.Clone(builds)
		for _, name := range more {
			all[name] = nothing
		}
		return all
	}
	for _, tc := range []struct {
		target   string
		commands map[string]string
		says     string
	}{
		{"deps", nil, "go is missing"},
		{"deps", map[string]string{"go": nothing}, "npm is missing"},
		{"gen", nil, "go is missing"},
		{"web", nil, "npm is missing"},
		{"go-build", nil, "go is missing"},
		{"bump", nil, "node is missing"},
		{"notices", nil, "node is missing"},
		{"notices", map[string]string{"node": nothing}, "go is missing"},
		{"status", nil, "curl is missing"},
		{"status", map[string]string{"curl": nothing}, "jq is missing"},
		{"test-go", nil, "go is missing"},
		{"test-go", map[string]string{"go": withoutCompiler}, "C compiler"},
		{"start", builds, "curl is missing"},
		{"dev", builds, "npm is missing"},
		{"dev", with("npm"), "make deps"},
		{"notices", map[string]string{"node": nothing, "go": nothing}, "make deps"},
		{"test-web", nil, "npm is missing"},
		{"test-web", map[string]string{"npm": nothing}, "make deps"},
		{"test-e2e-client", nil, "node is missing"},
		{"vet", nil, "go is missing"},
		{"cover", nil, "go is missing"},
		{"audit", nil, "jq is missing"},
		{"audit-human", nil, "jq is missing"},
		{"audit-errors", nil, "jq is missing"},
	} {
		if out, err := makeOnABareMachine(t, tc.commands, tc.target); err == nil || !strings.Contains(out, tc.says) {
			t.Errorf("make %s should stop and say %q: %v\n%s", tc.target, tc.says, err, out)
		}
	}
}

// On a Mac the race detector needs no cgo, and not everybody has the compiler.
func TestMakeTestsOnAMacWithoutACompiler(t *testing.T) {
	out, err := makeOnABareMachine(t, map[string]string{"mkdir": "exit 0", "touch": "exit 0",
		"go": `case "$1 $2" in "env GOOS") echo darwin ;; "env CGO_ENABLED") echo 0 ;; *) echo "go $*" ;; esac`}, "test-go")
	if err != nil || !strings.Contains(out, "go test -race") {
		t.Errorf("make test-go: %v\n%s", err, out)
	}
}

func TestMakeTargetsInstallAndRemoveTheAgentIntegrations(t *testing.T) {
	for _, tc := range []struct{ target, runs string }{
		{"install-claude", "bin/aipm install claude"},
		{"install-codex", "bin/aipm install codex"},
		{"uninstall-claude", "bin/aipm uninstall claude"},
		{"uninstall-codex", "bin/aipm uninstall codex"},
	} {
		// -n prints what the target would run and runs nothing.
		if out := runMake(t, "-n", tc.target); !strings.Contains(out, tc.runs) {
			t.Errorf("make %s should run %q:\n%s", tc.target, tc.runs, out)
		}
	}
}

func TestMakeHelpListsTheUninstallTargets(t *testing.T) {
	help := runMake(t, "help")
	for target, agent := range map[string]string{"uninstall-claude": "Claude Code", "uninstall-codex": "Codex"} {
		found := false
		for _, line := range strings.Split(help, "\n") {
			if strings.Contains(line, target) && strings.Contains(line, agent) {
				found = true
			}
		}
		if !found {
			t.Errorf("make help should list %s and say it is about %s:\n%s", target, agent, help)
		}
	}
}

// Without an address it must not fall back to the development server's.
func TestMakeTestsAnInstalledServerOnlyByName(t *testing.T) {
	if out := runMake(t, "-n", "e2e-live", "URL=https://aipm.example.com"); !strings.Contains(out, `./e2e/live.sh "https://aipm.example.com"`) {
		t.Errorf("make e2e-live should run the live test for that address:\n%s", out)
	}
	cmd := exec.Command("make", "-C", filepath.Join("..", ".."), "-n", "e2e-live")
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "make e2e-live URL=") {
		t.Errorf("make e2e-live without an address should say how it is used: %v\n%s", err, out)
	}
}

// With cgo a Linux binary needs the C library of the machine it was built on, and does not start
// on one with an older or another one.
func TestMakeBuildsABinaryThatNeedsNoCLibrary(t *testing.T) {
	if out := runMake(t, "-n", "go-build"); !strings.Contains(out, "CGO_ENABLED=0 go build") {
		t.Errorf("make go-build should turn cgo off:\n%s", out)
	}
}

// The number stands in VERSION. A build says it plainly only when it was made from the commit
// that has the version's tag; every other build names its commit, so that two of them differ.
func TestMakeGivesTheBinaryItsVersion(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "VERSION"))
	if err != nil {
		t.Fatal(err)
	}
	number := strings.TrimSpace(string(raw))
	if !regexp.MustCompile(`^\d+\.\d+\.\d+$`).MatchString(number) {
		t.Fatalf("VERSION should hold a number such as 0.1.0: %q", raw)
	}
	out := runMake(t, "-n", "go-build")
	m := regexp.MustCompile(`-X main\.version=(\S+?)"`).FindStringSubmatch(out)
	want := regexp.MustCompile(`^` + regexp.QuoteMeta(number) + `(-dev(\+[0-9a-f]{7,}(\.changed)?)?)?$`)
	if m == nil || !want.MatchString(m[1]) {
		t.Errorf("make go-build should pass a version that starts with %s: %v", number, m)
	}
	if out := runMake(t, "-n", "go-build", "VERSION=1.2.3"); !strings.Contains(out, `-X main.version=1.2.3"`) {
		t.Errorf("make go-build VERSION=1.2.3 should pass that:\n%s", out)
	}
	// The contract and the web package carry the same number: make bump changes them together.
	for _, file := range []struct{ path, has string }{
		{"api/openapi.yaml", "\n  version: " + number + "\n"},
		{"web/package.json", `"version": "` + number + `"`},
		{"web/src/api/openapi.json", `"version":"` + number + `"`},
		{"CHANGELOG.md", "\n## " + number + "\n"},
	} {
		if raw, err := os.ReadFile(filepath.Join("..", "..", file.path)); err != nil || !strings.Contains(string(raw), file.has) {
			t.Errorf("%s should say %q: %v", file.path, strings.TrimSpace(file.has), err)
		}
	}
}

// repoCopy puts the files that carry the version into a directory of their own.
func repoCopy(t *testing.T) (dir string, read func(string) string) {
	t.Helper()
	dir = t.TempDir()
	for _, file := range []string{"VERSION", "CHANGELOG.md", "api/openapi.yaml", "web/package.json", "web/package-lock.json",
		"web/src/api/openapi.json", "scripts/version.sh", "scripts/bump.mjs", "internal/ver/published.go", "internal/ver/agents.go"} {
		raw, err := os.ReadFile(filepath.Join("..", "..", file))
		if err != nil {
			t.Fatal(err)
		}
		os.MkdirAll(filepath.Dir(filepath.Join(dir, file)), 0o755)
		if err := os.WriteFile(filepath.Join(dir, file), raw, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir, func(file string) string {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
}

func TestOnlyTheTaggedCommitIsTheVersion(t *testing.T) {
	dir, read := repoCopy(t)
	number := strings.TrimSpace(read("VERSION"))
	run := func(name string, args ...string) string {
		t.Helper()
		cmd := exec.Command(name, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CEILING_DIRECTORIES="+filepath.Dir(dir))
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", name, args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	says := func(when, want string) {
		t.Helper()
		if got := run("./scripts/version.sh"); !regexp.MustCompile("^" + want + "$").MatchString(got) {
			t.Errorf("%s: %q, want %s", when, got, want)
		}
	}
	dev := regexp.QuoteMeta(number) + `-dev`
	says("files without git", dev)
	run("git", "init", "-q")
	run("git", "add", "-A")
	run("git", "-c", "user.name=a", "-c", "user.email=a@example.com", "commit", "-qm", "one")
	says("a commit", dev+`\+[0-9a-f]{7,}`)
	run("git", "tag", "v9.9.9")
	says("a commit with the tag of another version", dev+`\+[0-9a-f]{7,}`)
	run("git", "tag", "v"+number)
	says("the commit with its tag", regexp.QuoteMeta(number))
	os.WriteFile(filepath.Join(dir, "new.txt"), []byte("x"), 0o644)
	says("the tagged commit with a change", dev+`\+[0-9a-f]{7,}\.changed`)
	// More than a pipe holds: whoever reads only the first line of it stops git half way.
	many := map[string]string{}
	for i := range 1500 {
		many[fmt.Sprintf("%0100d.txt", i)] = ""
	}
	writeFiles(t, dir, many)
	says("very many changed files", dev+`\+[0-9a-f]{7,}\.changed`)
}

func TestBumpChangesTheNumberEverywhere(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed")
	}
	dir, read := repoCopy(t)
	number := strings.TrimSpace(read("VERSION"))
	// The fingerprint of the agents' side is taken by a test of this package; here it is given.
	side := strings.Repeat("ab", 32)
	bump := func(to string) (string, error) {
		cmd := exec.Command("node", filepath.Join(dir, "scripts", "bump.mjs"), to)
		cmd.Env = append(os.Environ(), "AIPM_AGENTS_SIDE="+side)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	before := read("api/openapi.yaml")
	for _, wrong := range []string{"", "next", "v99.0.0", "0.0.1", "99.01.0", "099.0.0", "99.0.00", number} {
		if out, err := bump(wrong); err == nil || read("VERSION") != number+"\n" || read("api/openapi.yaml") != before {
			t.Errorf("bump %q should be refused and change nothing: %s", wrong, out)
		}
	}
	if out, err := bump("99.10.0"); err != nil {
		t.Fatalf("bump: %v\n%s", err, out)
	}
	for file, want := range map[string]string{"VERSION": "99.10.0\n", "api/openapi.yaml": "\n  version: 99.10.0\n", "web/package.json": `"version": "99.10.0"`,
		"web/src/api/openapi.json": `"version":"99.10.0"`, "CHANGELOG.md": "\n## 99.10.0\n\nNothing yet.\n\n## " + number + "\n"} {
		if !strings.Contains(read(file), want) {
			t.Errorf("%s should say %q", file, want)
		}
	}
	// What was out before the new one: a build on the way to 99.10.0 tells machines to have that.
	if !strings.Contains(read("internal/ver/published.go"), "\nconst Published = \""+number+"\"\n") {
		t.Errorf("internal/ver/published.go should say that %s was published before:\n%s", number, read("internal/ver/published.go"))
	}
	// And what it gave agents: since which version its agents' side is the same, as the build said
	// when it went out, and the fingerprint that the next builds are held against.
	if was := read("internal/ver/published.go"); !strings.Contains(was, "\nconst PublishedAgentsSince = \""+ver.AgentsSince+"\"\n") ||
		!strings.Contains(was, "\nconst PublishedAgentsSide = \""+side+"\"\n") {
		t.Errorf("internal/ver/published.go should say that the agents' side of %s is the same since %s, with its fingerprint:\n%s", number, ver.AgentsSince, was)
	}
	if n := strings.Count(read("web/package-lock.json"), `"version": "99.10.0"`); n != 2 {
		t.Errorf("the lock file names its own package twice, %d were changed", n)
	}
}

// The notices of the binary: what the build puts into it counts too, and so does a notice that
// stands only in the header of a file.
var buildTimeNotices = []string{
	"tailwindcss", "Tailwind Labs", // the reset and the utilities in the CSS
	"rolldown", "Evan Wallace", // the helpers around modules, some of them from esbuild
	"vite", "VoidZero Inc. and Vite contributors", "Guy Bedford", // the preload helpers
	"James Halliday", "Joyent, Inc. and other Node contributors", // the header in vfile
	"github.com/oapi-codegen/oapi-codegen/v2", // what wrote internal/api/gen
}

func TestNoticesNameWhatTheBuildPutsIn(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "THIRD_PARTY_NOTICES.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range buildTimeNotices {
		if !strings.Contains(string(raw), want) {
			t.Errorf("THIRD_PARTY_NOTICES.md should name %s; run make notices", want)
		}
	}
}

// A made-up repository, so that this runs without web/node_modules and without the Go modules.
func TestNoticesCheckFailsWhenOneIsMissing(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	script, err := os.ReadFile(filepath.Join("..", "..", "scripts", "notices.mjs"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	const header = "// Based on path-browserify.\n//\n// Copyright (c) 2013 James Halliday\n//\n// Permission is hereby granted, free of charge\n" +
		"// Based on Node.\n//\n// Copyright Joyent, Inc. and other Node contributors.\n"
	const lock = `{"packages": {
		"": {"name": "aipm-web"},
		"node_modules/vfile": {"version": "6.0.0"},
		"node_modules/tailwindcss": {"version": "4.0.0", "dev": true},
		"node_modules/rolldown": {"version": "1.0.0", "dev": true},
		"node_modules/vite": {"version": "8.0.0", "dev": true},
		"node_modules/vitest": {"version": "3.0.0", "dev": true},
		"node_modules/vitest/node_modules/vite": {"version": "7.0.0", "dev": true}
	}}`
	writeFiles(t, dir, map[string]string{
		"scripts/notices.mjs":                               string(script),
		"internal/api/gen/api.gen.go":                       "// Code generated by github.com/oapi-codegen/oapi-codegen/v2 version v2.6.0 DO NOT EDIT.\n",
		"web/package-lock.json":                             lock,
		"web/node_modules/vfile/license":                    "Copyright vfile",
		"web/node_modules/vfile/lib/minpath.browser.js":     header + "\nexport const minpath = {}\n// Not the header\n",
		"web/node_modules/tailwindcss/LICENSE":              "Copyright (c) Tailwind Labs, Inc.",
		"web/node_modules/rolldown/LICENSE":                 "Copyright rolldown",
		"web/node_modules/rolldown/THIRD-PARTY-LICENSE":     "Copyright (c) 2020 Evan Wallace",
		"web/node_modules/vite/LICENSE.md":                  "Copyright (c) 2019-present, VoidZero Inc. and Vite contributors\n\n# Licenses of bundled dependencies\n\nCopyright not in the output",
		"web/node_modules/vitest/LICENSE":                   "Copyright vitest",
		"web/node_modules/vitest/node_modules/vite/LICENSE": "Copyright old vite",
		"modules/runtime/LICENSE":                           "Copyright oapi-codegen",
		"modules/go/LICENSE":                                "Copyright Go",
		"bin/go":                                            "#!/bin/sh\ncase $1 in\nlist) echo \"github.com/oapi-codegen/runtime v1.8.0 " + dir + "/modules/runtime\" ;;\nenv) echo \"" + dir + "/modules/go\" ;;\nesac\n",
	})
	run := func(args ...string) (string, error) {
		cmd := exec.Command(node, append([]string{filepath.Join(dir, "scripts", "notices.mjs")}, args...)...)
		cmd.Env = append(os.Environ(), "PATH="+filepath.Join(dir, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"))
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := run(); err != nil {
		t.Fatalf("notices: %v\n%s", err, out)
	}
	if out, err := run("--check"); err != nil {
		t.Errorf("the file just written should pass: %v\n%s", err, out)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "THIRD_PARTY_NOTICES.md"))
	if err != nil {
		t.Fatal(err)
	}
	notices := string(raw)
	for _, not := range []string{"vitest", "old vite", "not in the output", "Not the header", "// "} {
		if strings.Contains(notices, not) {
			t.Errorf("%q should not be in the notices:\n%s", not, notices)
		}
	}
	for _, want := range buildTimeNotices {
		if !strings.Contains(notices, want) {
			t.Errorf("%q should be in the notices:\n%s", want, notices)
			continue
		}
		writeFiles(t, dir, map[string]string{"THIRD_PARTY_NOTICES.md": strings.ReplaceAll(notices, want, "")})
		if out, err := run("--check"); err == nil || !strings.Contains(out, "make notices") {
			t.Errorf("the check should fail without %q: %v\n%s", want, err, out)
		}
	}
	writeFiles(t, dir, map[string]string{"THIRD_PARTY_NOTICES.md": notices})

	// When a library changes so that a notice cannot be found where it was, it must not just go away.
	for _, tc := range []struct{ name, file, text, says string }{
		{"no header any more", "web/node_modules/vfile/lib/minpath.browser.js", "export const minpath = {}\n", "vfile/lib/minpath.browser.js"},
		{"another header", "web/node_modules/vfile/lib/minpath.browser.js", "// Paths in a browser.\n\nexport const minpath = {}\n", "vfile/lib/minpath.browser.js"},
		{"a package gone", "web/package-lock.json", strings.Replace(lock, "node_modules/tailwindcss", "node_modules/other", 1), "tailwindcss"},
		{"no generator named", "internal/api/gen/api.gen.go", "package gen\n", "internal/api/gen"},
	} {
		was, err := os.ReadFile(filepath.Join(dir, tc.file))
		if err != nil {
			t.Fatal(err)
		}
		writeFiles(t, dir, map[string]string{tc.file: tc.text})
		for _, args := range [][]string{{"--check"}, {}} {
			if out, err := run(args...); err == nil || !strings.Contains(out, tc.says) {
				t.Errorf("%s: notices %v should fail and name %s: %v\n%s", tc.name, args, tc.says, err, out)
			}
		}
		writeFiles(t, dir, map[string]string{tc.file: string(was)})
	}
}
