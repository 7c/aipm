package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
)

// The command's own packages: what a machine runs is in them, and what it installs.
var agentsSideDirs = []string{".", "../../cmd/aipm", "../client", "../integrations"}

// startsTheServerItself are the files of the command that start the board's server and set it up
// as a service: a change there is the board's, and no machine has to update for it.
var startsTheServerItself = map[string]bool{"serve.go": true, "service.go": true}

// embedded finds the lines by which a Go file carries files inside it, also where one stands
// further in, in a list of variables.
var embedded = regexp.MustCompile(`(?m)^[ \t]*//go:embed[ \t]+(.+)$`)

// carried are the files that a Go file in dir carries inside it, as those lines say: a file, a
// pattern of names, or a folder with what is in it (without what begins with a dot or an
// underscore, unless the line says all). What a line says in a way that this does not read is an
// error, and so is a name that finds no file: a file that the fingerprint misses would be a
// change that no machine is told of.
func carried(dir string, src []byte) ([]string, error) {
	var out []string
	for _, m := range embedded.FindAllSubmatch(src, -1) {
		for _, pattern := range strings.Fields(string(m[1])) {
			if strings.ContainsAny(pattern, "\"`") {
				return nil, fmt.Errorf("//go:embed %s: a name in quotes is not read here, write it without them", pattern)
			}
			all := strings.HasPrefix(pattern, "all:")
			found, err := filepath.Glob(filepath.Join(dir, strings.TrimPrefix(pattern, "all:")))
			if err != nil {
				return nil, err
			}
			if len(found) == 0 {
				return nil, fmt.Errorf("//go:embed %s names no file in %s", pattern, dir)
			}
			for _, top := range found {
				err := filepath.WalkDir(top, func(path string, d fs.DirEntry, err error) error {
					if err != nil {
						return err
					}
					if name := d.Name(); path != top && !all && (strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")) {
						if d.IsDir() {
							return filepath.SkipDir
						}
						return nil
					}
					if !d.IsDir() {
						out = append(out, path)
					}
					return nil
				})
				if err != nil {
					return nil, err
				}
			}
		}
	}
	return out, nil
}

// agentsSideFiles are the files of the command that a machine gets something from: the Go files
// of its packages, without the start of the server, and the files that those carry inside them.
func agentsSideFiles(t *testing.T) []string {
	t.Helper()
	var files []string
	for _, dir := range agentsSideDirs {
		for _, path := range ownGoFiles(t, dir) {
			files = append(files, path)
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			inside, err := carried(dir, src)
			if err != nil {
				t.Fatalf("%s: %v", path, err)
			}
			files = append(files, inside...)
		}
	}
	sort.Strings(files)
	return slices.Compact(files)
}

// ownGoFiles are the Go files of one of the command's packages that a machine runs for its agents.
func ownGoFiles(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	for _, path := range goFiles(t, dir) {
		if dir != "." || !startsTheServerItself[filepath.Base(path)] {
			out = append(out, path)
		}
	}
	return out
}

// goFiles are the Go files of a directory that are no tests, in the order of their names.
func goFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if name := e.Name(); !e.IsDir() && strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") {
			out = append(out, filepath.Join(dir, name))
		}
	}
	sort.Strings(out)
	return out
}

// borrowed is what the command runs of a package that is mostly the server's: the declarations
// that the command's own packages name, with all that those name in the same package, as their
// source reads. A rule of the server that the hook pipe or a tool calls on the machine is the
// machine's too; the rest of the package is not. skip are the names by which the command starts
// the server itself, which no agent's machine does for its agents.
func borrowed(t *testing.T, importPath, dir string, skip map[string]bool) string {
	t.Helper()
	fset := token.NewFileSet()
	// What the command's own packages name of it, and every method they call by its name.
	used, called := map[string]bool{}, map[string]bool{}
	for _, own := range agentsSideDirs {
		for _, path := range ownGoFiles(t, own) {
			file, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			alias := ""
			for _, imp := range file.Imports {
				if strings.Trim(imp.Path.Value, `"`) != importPath {
					continue
				}
				alias = filepath.Base(importPath)
				if imp.Name != nil {
					alias = imp.Name.Name
				}
			}
			ast.Inspect(file, func(n ast.Node) bool {
				if sel, ok := n.(*ast.SelectorExpr); ok {
					called[sel.Sel.Name] = true
					if x, ok := sel.X.(*ast.Ident); ok && alias != "" && x.Name == alias {
						used[sel.Sel.Name] = true
					}
				}
				return true
			})
		}
	}
	// The package's declarations, each by its name with its source and the names it uses itself.
	type declared struct {
		text  string
		names []string
	}
	decls, methods := map[string]declared{}, map[string][]declared{}
	namesIn := func(n ast.Node) []string {
		seen := map[string]bool{}
		ast.Inspect(n, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok {
				seen[id.Name] = true
			}
			return true
		})
		out := make([]string, 0, len(seen))
		for name := range seen {
			out = append(out, name)
		}
		return out
	}
	for _, path := range goFiles(t, dir) {
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		file, err := parser.ParseFile(fset, path, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		text := func(n ast.Node) string {
			return string(src[fset.Position(n.Pos()).Offset:fset.Position(n.End()).Offset])
		}
		for _, d := range file.Decls {
			switch d := d.(type) {
			case *ast.FuncDecl:
				it := declared{text(d), namesIn(d)}
				if d.Recv == nil {
					decls[d.Name.Name] = it
					continue
				}
				// A method belongs to its type, and counts where the command calls one of that name.
				if !called[d.Name.Name] || len(d.Recv.List) == 0 {
					continue
				}
				recv := d.Recv.List[0].Type
				if star, ok := recv.(*ast.StarExpr); ok {
					recv = star.X
				}
				if id, ok := recv.(*ast.Ident); ok {
					methods[id.Name] = append(methods[id.Name], it)
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					switch spec := spec.(type) {
					case *ast.TypeSpec:
						decls[spec.Name.Name] = declared{text(spec), namesIn(spec)}
					case *ast.ValueSpec:
						// In a group a value may count from the one before it: the whole group says what it is.
						it := declared{text(spec), namesIn(spec)}
						if d.Lparen.IsValid() && d.Tok == token.CONST {
							it = declared{text(d), namesIn(spec)}
						}
						for _, name := range spec.Names {
							decls[name.Name] = it
						}
					}
				}
			}
		}
	}
	// From what the command names, to all that those name.
	seen, queue := map[string]bool{}, []string{}
	for name := range used {
		queue = append(queue, name)
	}
	var parts []string
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		it, known := decls[name]
		if seen[name] || skip[name] || !known {
			continue
		}
		seen[name] = true
		parts = append(parts, name+"\x00"+it.text)
		next := it.names
		for _, m := range methods[name] {
			parts = append(parts, name+"\x00method\x00"+m.text)
			next = append(next, m.names...)
		}
		queue = append(queue, next...)
	}
	sort.Strings(parts)
	return strings.Join(parts, "\n")
}

// agentsSide is a fingerprint of what the aipm on a machine gives agents: the command itself (its
// commands, its hook pipe, its tools), what it runs of the server's packages, the tools as an
// agent reads them, with the words that come into their descriptions from elsewhere, and the
// files that the command installs into an agent. While it stays the same, a machine has nothing to update for its agents, whatever else
// a new version brings.
//
// It reads the sources, so it is a test and no part of the command: a build has no sources.
func agentsSide(t *testing.T) string {
	t.Helper()
	sum := sha256.New()
	// The command and what it installs: its Go files, and the files that it carries inside it
	// (the skill, what a co-admin agent is told). No tests, which are no part of what a machine
	// gets; no file that only happens to lie there, such as one a file manager leaves; and not the
	// start of the server itself, which no machine does for its agents. Line ends as git may have
	// written them on another system are one kind.
	for _, path := range agentsSideFiles(t) {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(sum, "%s\x00%x\n", filepath.ToSlash(path), sha256.Sum256(bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n"))))
	}
	// What the command runs of the server's packages: the rules that the hook pipe and the tools
	// call on the machine, the shapes of what it sends and reads, and how versions are compared.
	// By declaration, so that what only the server does with the same packages is not in it.
	fmt.Fprintf(sum, "core\x00%s\n", borrowed(t, "github.com/7c/aipm/internal/core", "../core", map[string]bool{"Open": true, "Options": true, "Service": true}))
	fmt.Fprintf(sum, "gen\x00%s\n", borrowed(t, "github.com/7c/aipm/internal/api/gen", "../api/gen", nil))
	raw, err := os.ReadFile("../ver/ver.go")
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(sum, "ver\x00%x\n", sha256.Sum256(bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n"))))
	// The tools as an agent reads them: what they are called, what they say, what they take.
	home := t.TempDir()
	cs := connectMCPWith(t, home, map[string]string{"AIPM_URL": "http://127.0.0.1:1", "HOME": home, "USER": "tester"})
	fmt.Fprintf(sum, "instructions\x00%s\n", cs.InitializeResult().Instructions)
	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var said []string
	for _, tool := range tools.Tools {
		schema, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		said = append(said, tool.Name+"\x00"+tool.Description+"\x00"+string(schema))
	}
	sort.Strings(said)
	fmt.Fprintf(sum, "tools\x00%s\n", strings.Join(said, "\n"))
	return fmt.Sprintf("%x", sum.Sum(nil))
}

// TestAgentsSidePrinted writes the fingerprint where it is asked to: make bump keeps it with the
// version that went out.
func TestAgentsSidePrinted(t *testing.T) {
	out := os.Getenv("AIPM_AGENTS_SIDE_OUT")
	if out == "" {
		t.Skip("only where the fingerprint is asked for")
	}
	if err := os.WriteFile(out, []byte(agentsSide(t)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}
