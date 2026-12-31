package cli

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/7c/aipm/internal/ver"
)

// A machine counts as behind only when a newer version gives its agents something (the human,
// 2026-12-31). So a build says since which version its agents' side is the same (ver.AgentsSince),
// and this holds it to the truth: while the agents' side is as the version that was out before
// has it, the two say the same; from the first change on, a machine needs the version on the way.
//
// It fails once for each version that changes the agents' side, at the first such change, and
// says what to write. Whoever sees it fail has changed what machines get: that is its use.
func TestTheAgentsSideSaysSinceWhenItIsTheSame(t *testing.T) {
	side := agentsSide(t)
	number, err := os.ReadFile("../../VERSION")
	if err != nil {
		t.Fatal(err)
	}
	onTheWay := strings.TrimSpace(string(number))
	switch same := side == ver.PublishedAgentsSide; {
	case same && ver.AgentsSince != ver.PublishedAgentsSince:
		t.Errorf("the agents' side is as %s has it, whose own is the same since %s, and ver.AgentsSince says %q: write %q there (internal/ver/agents.go). No machine has anything to update for this build",
			ver.Published, ver.PublishedAgentsSince, ver.AgentsSince, ver.PublishedAgentsSince)
	case !same && ver.AgentsSince != onTheWay:
		t.Errorf("what the aipm on a machine gives agents is no longer what %s gives them (its command, its tools as agents read them, or the files it installs changed), and ver.AgentsSince says %q: "+
			"write %q there (internal/ver/agents.go), the version on the way. Every machine will be told to update when it is out", ver.Published, ver.AgentsSince, onTheWay)
	}
	// It is the same twice: nothing in it depends on the time or the place.
	if again := agentsSide(t); again != side {
		t.Errorf("the fingerprint of the agents' side is %s once and %s the next time", side, again)
	}
}

// The fingerprint has what the command runs of the server's packages, by declaration: a rule
// that the hook pipe calls on the machine is the machine's too, and what only the server does
// with the same package is not. Without this a change to such a rule left the fingerprint as
// it was, and machines that lacked it counted as up to date.
func TestTheFingerprintHasWhatTheCommandRunsOfTheServersRules(t *testing.T) {
	startsTheServer := map[string]bool{"Open": true, "Options": true, "Service": true}
	rules := borrowed(t, "github.com/7c/aipm/internal/core", "../core", startsTheServer)
	for _, want := range []string{"SlimHook\x00func SlimHook(", "Stamp\x00func Stamp(", "WithWhy\x00func WithWhy(", "RecurrenceWords\x00func RecurrenceWords(", "SecurityFormat\x00func SecurityFormat(",
		// And what those use themselves, without being named by the command.
		"withWhy\x00func withWhy(", "whyOf\x00func whyOf(", "LookFirst\x00"} {
		if !strings.Contains(rules, want) {
			t.Errorf("the fingerprint does not have %q of the server's rules", strings.ReplaceAll(want, "\x00", ": "))
		}
	}
	for _, not := range []string{"Open\x00func Open(", "migrations\x00", "func (s *Service)", "searchWords", "ParseSearch\x00"} {
		if strings.Contains(rules, not) {
			t.Errorf("the fingerprint has %q, which only the server runs", strings.ReplaceAll(not, "\x00", ": "))
		}
	}
	shapes := borrowed(t, "github.com/7c/aipm/internal/api/gen", "../api/gen", nil)
	for _, want := range []string{"HookContext\x00HookContext struct", "SecurityReport\x00SecurityReport struct", "StackPart\x00StackPart struct"} {
		if !strings.Contains(shapes, want) {
			t.Errorf("the fingerprint does not have the shape %q, which the command sends", strings.ReplaceAll(want, "\x00", ": "))
		}
	}
	for _, not := range []string{"SearchResult\x00", "VersionMap\x00", "SecurityToken\x00"} {
		if strings.Contains(shapes, not) {
			t.Errorf("the fingerprint has the shape %q, which the command neither sends nor reads", strings.TrimSuffix(not, "\x00"))
		}
	}
}

// The fingerprint takes the command's Go files and what they carry inside them, and nothing that
// only lies beside them. A second look before 0.16.0 put a file that a file manager leaves into
// the folder of the skill, and changed a comment in the start of the server: both moved the
// fingerprint, so one machine would have differed from the next, and a version that changed
// only the board would have called every machine behind.
func TestTheFingerprintTakesOnlyWhatAMachineGets(t *testing.T) {
	files := agentsSideFiles(t)
	has := func(name string) bool { return slices.Contains(files, filepath.FromSlash(name)) }
	for _, want := range []string{"mcp.go", "todo.go", "security.go", "versions.go", "vaultask.go", "coadmin.md", "drivers/guide.md", "../integrations/files/SKILL.md", "../integrations/files/logo.svg",
		"../integrations/integrations.go", "../client/client.go", "../../cmd/aipm/main.go"} {
		if !has(want) {
			t.Errorf("the fingerprint does not take %s", want)
		}
	}
	for _, not := range []string{"serve.go", "service.go", "mcp_test.go", "agentside_test.go"} {
		if has(not) {
			t.Errorf("the fingerprint takes %s", not)
		}
	}
	carried := map[string]bool{}
	for _, path := range files {
		if !strings.HasSuffix(path, ".go") {
			carried[filepath.ToSlash(path)] = true
		}
		if base := filepath.Base(path); strings.HasPrefix(base, ".") || strings.HasSuffix(base, "_test.go") {
			t.Errorf("the fingerprint takes %s", path)
		}
	}
	// Each file that is no Go file is one that a Go file names to carry.
	if len(carried) < 4 || len(carried) > 12 {
		t.Errorf("the files that the command carries inside it: %v", carried)
	}
}

// What the files that start the server declare is used by them alone, but for the two commands
// themselves: a third look before 0.16.0 found where the command keeps its data, whose home it
// reads and which system it runs on declared there, and used by what every machine runs. A
// change of one of them moved no fingerprint.
func TestTheStartOfTheServerHoldsNothingThatAMachineRuns(t *testing.T) {
	fset := token.NewFileSet()
	parse := func(path string) *ast.File {
		t.Helper()
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		return file
	}
	var files []*ast.File
	types := map[string]bool{}
	for name := range startsTheServerItself {
		file := parse(name)
		files = append(files, file)
		for _, decl := range file.Decls {
			if gd, ok := decl.(*ast.GenDecl); ok {
				for _, spec := range gd.Specs {
					if ts, ok := spec.(*ast.TypeSpec); ok {
						types[ts.Name.Name] = true
					}
				}
			}
		}
	}
	declared := map[string]bool{}
	for _, file := range files {
		for _, decl := range file.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				// A method of a type that is declared there is reached through that type alone.
				if d.Recv != nil && len(d.Recv.List) == 1 {
					recv := d.Recv.List[0].Type
					if star, ok := recv.(*ast.StarExpr); ok {
						recv = star.X
					}
					if id, ok := recv.(*ast.Ident); ok && types[id.Name] {
						continue
					}
				}
				declared[d.Name.Name] = true
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					switch s := spec.(type) {
					case *ast.TypeSpec:
						declared[s.Name.Name] = true
					case *ast.ValueSpec:
						for _, name := range s.Names {
							declared[name.Name] = true
						}
					}
				}
			}
		}
	}
	// The two commands are named where commands are told apart: what they do is the server's.
	for _, entry := range []string{"cmdServe", "cmdService"} {
		if !declared[entry] {
			t.Errorf("%s is not declared where the server is started", entry)
		}
		delete(declared, entry)
	}
	if len(declared) < 8 {
		t.Fatalf("what the start of the server declares: %v", declared)
	}
	for _, path := range ownGoFiles(t, ".") {
		ast.Inspect(parse(path), func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && declared[id.Name] {
				t.Errorf("%s uses %s, which is declared where the server is started: the fingerprint does not see a change of it", path, id.Name)
				delete(declared, id.Name)
			}
			return true
		})
	}
}

// Every way in which a Go file carries files inside it is read, or said not to be: a file that
// the fingerprint misses is a change that no machine is told of.
func TestTheFingerprintReadsEveryWayAFileIsCarried(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{"one.txt": "1", "two.md": "2", "kept/three.txt": "3", "kept/deep/four.txt": "4", "kept/.hidden": "5", "kept/_draft.txt": "6", "kept/_parts/seven.txt": "7"} {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	names := func(src string) []string {
		t.Helper()
		got, err := carried(dir, []byte(src))
		if err != nil {
			t.Fatal(err)
		}
		for i, path := range got {
			rel, _ := filepath.Rel(dir, path)
			got[i] = filepath.ToSlash(rel)
		}
		sort.Strings(got)
		return got
	}
	for src, want := range map[string][]string{
		"//go:embed one.txt\nvar one string\n":                                                 {"one.txt"},
		"//go:embed one.txt two.md\nvar both embed.FS\n":                                       {"one.txt", "two.md"},
		"//go:embed *.txt\nvar some embed.FS\n":                                                {"one.txt"},
		"var (\n\t//go:embed one.txt\n\tone string\n\n\t//go:embed\ttwo.md\n\ttwo string\n)\n": {"one.txt", "two.md"},
		"//go:embed kept\nvar dir embed.FS\n":                                                  {"kept/deep/four.txt", "kept/three.txt"},
		"//go:embed all:kept\nvar dir embed.FS\n":                                              {"kept/.hidden", "kept/_draft.txt", "kept/_parts/seven.txt", "kept/deep/four.txt", "kept/three.txt"},
		"// a line that only talks of //go:embed one.txt\nvar x string\n":                      nil,
	} {
		if got := names(src); !slices.Equal(got, want) {
			t.Errorf("%q carries %v, want %v", src, got, want)
		}
	}
	for src, says := range map[string]string{
		"//go:embed \"one.txt\"\nvar one string\n": "in quotes",
		"//go:embed `one.txt`\nvar one string\n":   "in quotes",
		"//go:embed gone.txt\nvar gone string\n":   "names no file",
	} {
		if _, err := carried(dir, []byte(src)); err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("%q: %v, want an error that says %q", src, err, says)
		}
	}
}
