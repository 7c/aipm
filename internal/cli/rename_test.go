package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenamingAProject(t *testing.T) {
	f := newFixture(t)
	if code, out, errOut := f.runIn(f.dir, "", "project", "--name", "Desk"); code != 0 {
		t.Fatal(out, errOut)
	}
	conf := readConf(t, f.dir)

	// Registering again keeps the name, and says how to change it.
	code, out, _ := f.runIn(f.dir, "", "project", "--name", "Shop")
	if code != 0 || !strings.Contains(out, "keeps its name") || !strings.Contains(out, "aipm project rename") || readConf(t, f.dir).Name != "Desk" {
		t.Fatalf("registering with another name: %d %s", code, out)
	}
	if _, out, _ = f.runIn(f.dir, "", "project", "--name", "Desk"); strings.Contains(out, "rename") {
		t.Errorf("nothing to say about the name it has: %s", out)
	}

	// Without quotes as well, from a folder below the root; AIPM.conf follows.
	below := filepath.Join(f.dir, "a", "b")
	os.MkdirAll(below, 0o755)
	code, out, errOut := f.runIn(below, "", "project", "rename", "Shop", "for", "shoes")
	if code != 0 || !strings.Contains(out, "Desk") || !strings.Contains(out, "Shop for shoes ("+conf.Handle+")") {
		t.Fatalf("rename: %d %s %s", code, out, errOut)
	}
	if now := readConf(t, f.dir); now.Name != "Shop for shoes" || now.Project != conf.Project || now.Handle != conf.Handle {
		t.Fatalf("AIPM.conf should have the new name and the same project: %+v", now)
	}
	if _, err := os.Stat(filepath.Join(below, ConfName)); err == nil {
		t.Error("a second AIPM.conf was written")
	}

	// Another project by its handle: this directory's file is not its file.
	f.acrossProjects()
	other := filepath.Join(t.TempDir(), "other")
	os.MkdirAll(filepath.Join(other, ".git"), 0o755)
	if code, out, errOut = f.runIn(other, "", "project", "--name", "Other"); code != 0 {
		t.Fatal(out, errOut)
	}
	if code, out, errOut = f.runIn(other, "", "project", "rename", "Shoes", "--project", conf.Handle); code != 0 || !strings.Contains(out, "Shoes ("+conf.Handle+")") {
		t.Fatalf("rename by handle: %d %s %s", code, out, errOut)
	}
	if readConf(t, other).Name != "Other" {
		t.Error("the file of another project was changed")
	}

	if code, _, errOut = f.runIn(f.dir, "", "project", "rename"); code != 2 || !strings.Contains(errOut, "aipm project rename") {
		t.Errorf("without a name: %d %s", code, errOut)
	}
	if code, _, errOut = f.runIn(f.dir, "", "project", "Shop"); code != 2 || !strings.Contains(errOut, "aipm project rename") {
		t.Errorf("a name without a word about what to do with it: %d %s", code, errOut)
	}
}

func TestMCPRenamesAProject(t *testing.T) {
	f := newFixture(t)
	cs := connectMCP(t, f, f.dir)
	if text, isErr := call(t, cs, "project_open", map[string]any{"name": "Desk"}); isErr {
		t.Fatal(text)
	}
	text, isErr := call(t, cs, "project_open", map[string]any{"name": "Shop"})
	if isErr || !strings.Contains(text, "project_rename") || strings.Contains(text, "aipm project") {
		t.Fatalf("project_open should point at the tool, in tool words: %v %q", isErr, text)
	}
	if text, isErr = call(t, cs, "project_rename", map[string]any{"name": "Shop"}); isErr || !strings.Contains(text, "Shop") || readConf(t, f.dir).Name != "Shop" {
		t.Fatalf("project_rename: %v %q", isErr, text)
	}
	if text, isErr = call(t, cs, "project_rename", map[string]any{"name": " "}); !isErr {
		t.Errorf("an empty name: %q", text)
	}
	if !strings.Contains(cs.InitializeResult().Instructions, "project_rename") {
		t.Error("the instructions should name the tool")
	}
}
