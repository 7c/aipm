package cli

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/7c/aipm/internal/api/gen"
)

func TestAIPMConfIsReadLikeAPlainFile(t *testing.T) {
	c, err := ParseConf(strings.NewReader("# AIPM: this directory is the project Shop (0x1a2).\n\n project =  prj_abc123 \nhandle=0x1a2\nname = Shop: the store\ncolour = blue\n"))
	if err != nil || c.Project != "prj_abc123" || c.Handle != "0x1a2" || c.Name != "Shop: the store" {
		t.Fatalf("parse: %+v %v", c, err)
	}
	for _, bad := range []string{"", "# only a comment\n", "handle = 0x1a2\n", "project\n", "project = has space\n"} {
		if _, err := ParseConf(strings.NewReader(bad)); err == nil {
			t.Errorf("%q should be refused", bad)
		}
	}
}

func TestAIPMConfIsFoundInTheNearestDirectoryAbove(t *testing.T) {
	base := t.TempDir()
	repo, deep, inner := filepath.Join(base, "repo"), filepath.Join(base, "repo", "a", "b"), filepath.Join(base, "repo", "a", "inner")
	for _, d := range []string{deep, inner} {
		os.MkdirAll(d, 0o755)
	}
	if c, err := FindConf(deep); c != nil || err != nil {
		t.Fatalf("no file anywhere: %+v %v", c, err)
	}
	if err := WriteConf(repo, Conf{Project: "prj_outer", Handle: "0x111", Name: "Outer"}); err != nil {
		t.Fatal(err)
	}
	WriteConf(inner, Conf{Project: "prj_inner", Handle: "0x222", Name: "Inner"})
	if c, err := FindConf(deep); err != nil || c == nil || c.Project != "prj_outer" || c.Dir != repo {
		t.Fatalf("found from below: %+v %v", c, err)
	}
	if c, _ := FindConf(inner); c == nil || c.Project != "prj_inner" {
		t.Fatalf("the nearest file wins: %+v", c)
	}
	if got := ProjectRoot(deep); got != repo {
		t.Fatalf("the directory of AIPM.conf is the project root, got %s", got)
	}

	raw, _ := os.ReadFile(filepath.Join(repo, ConfName))
	text := string(raw)
	if !strings.Contains(text, "project = prj_outer") || !strings.Contains(text, "Outer (0x111)") || !strings.Contains(text, "Commit") ||
		strings.Contains(strings.ToLower(text), "token") {
		t.Fatalf("the file should name the project, say to commit it, and hold no token:\n%s", text)
	}
	os.WriteFile(filepath.Join(inner, ConfName), []byte("nonsense\n"), 0o644)
	if _, err := FindConf(inner); err == nil || !strings.Contains(err.Error(), inner) {
		t.Fatalf("a broken file is an error that says where it is: %v", err)
	}
}

func projectByID(t *testing.T, f *fixture, id string) gen.ProjectDetail {
	t.Helper()
	d, err := f.svc.GetProject(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func readConf(t *testing.T, dir string) Conf {
	t.Helper()
	c, err := FindConf(dir)
	if err != nil || c == nil {
		t.Fatalf("no AIPM.conf in %s: %v", dir, err)
	}
	return *c
}

func TestARegisteredProjectSurvivesAMoveAndARename(t *testing.T) {
	f := newFixture(t)
	code, out, errOut := f.run("", "project", "--name", "Shop")
	if code != 0 || !strings.Contains(out, ConfName) {
		t.Fatalf("project should say it wrote AIPM.conf: %d %q %q", code, out, errOut)
	}
	conf := readConf(t, f.dir)
	before := projectByID(t, f, conf.Project)

	// The folder moves and is renamed.
	moved := filepath.Join(t.TempDir(), "store")
	if err := os.Rename(f.dir, moved); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut = f.runIn(filepath.Join(moved, "api"), "", "status"); code != 0 || !strings.Contains(out, "Shop") {
		t.Fatalf("status after the move: %d %q %q", code, out, errOut)
	}
	if got := projectByID(t, f, conf.Project); got.Project.Path != before.Project.Path {
		t.Fatalf("status must not move the project: %s", got.Project.Path)
	}

	// A hook in the new place puts the session in the project.
	start := `{"hook_event_name":"SessionStart","session_id":"fresh","cwd":"` + filepath.Join(moved, "api") + `"}`
	if code, out, _ = f.runIn(moved, start, "hook", "claude"); code != 0 {
		t.Fatalf("hook after the move: %d %q", code, out)
	}
	sessions, _ := f.svc.ListSessions(context.Background(), conf.Project, false)
	if !hasSession(sessions, "claude:fresh") {
		t.Fatalf("the session in the moved directory should belong to the project: %+v", sessions)
	}

	// Registering again moves the location and says from where.
	if code, out, errOut = f.runIn(moved, "", "project"); code != 0 || !strings.Contains(out, "Moved here from") || !strings.Contains(out, before.Project.Path) {
		t.Fatalf("project after the move: %d %q %q", code, out, errOut)
	}
	if got := projectByID(t, f, conf.Project); got.Project.Path != moved || got.Project.Handle != before.Project.Handle {
		t.Fatalf("location should follow the project: %+v", got.Project)
	}
}

func TestADirectoryMovedBeforeItHadAIPMConfIsClaimedByHandle(t *testing.T) {
	f := newFixture(t)
	f.run("", "project", "--name", "Shop")
	conf := readConf(t, f.dir)
	os.Remove(filepath.Join(f.dir, ConfName)) // registered by an older AIPM
	moved := filepath.Join(t.TempDir(), "shop")
	os.Rename(f.dir, moved)

	code, out, errOut := f.runIn(moved, "", "item", "M1", "done")
	if code != 1 || !strings.Contains(errOut, "--project") {
		t.Fatalf("an unknown directory should point at --project: %d %q %q", code, out, errOut)
	}
	if code, out, errOut = f.runIn(moved, "", "project", "--project", conf.Handle); code != 0 || !strings.Contains(out, "Moved here from") {
		t.Fatalf("project --project: %d %q %q", code, out, errOut)
	}
	if got := readConf(t, moved); got.Project != conf.Project {
		t.Fatalf("AIPM.conf should name the claimed project: %+v", got)
	}
	if projects, _ := f.svc.ListProjects(context.Background(), false); len(projects) != 1 {
		t.Fatalf("claiming must not register a second project: %d", len(projects))
	}
}

func TestAnAIPMConfNamingAnUnknownProjectSaysHowToGoOn(t *testing.T) {
	f := newFixture(t)
	WriteConf(f.dir, Conf{Project: "prj_elsewhere", Handle: "0xfff", Name: "Elsewhere"})
	code, _, errOut := f.run("", "status")
	if code != 1 || !strings.Contains(errOut, "prj_elsewhere") || !strings.Contains(errOut, "--new") || !strings.Contains(errOut, "--project") {
		t.Fatalf("status with an unknown id: %d %q", code, errOut)
	}
	start := `{"hook_event_name":"SessionStart","session_id":"abc","cwd":"` + f.dir + `"}`
	if code, _, errOut = f.run(start, "hook", "claude"); code != 0 || errOut != "" {
		t.Fatalf("a hook must never fail over it: %d %q", code, errOut)
	}
	if code, out, errOut := f.run("", "project", "--new", "--name", "Shop"); code != 0 || readConf(t, f.dir).Project == "prj_elsewhere" {
		t.Fatalf("project --new should register here and rewrite AIPM.conf: %d %q %q", code, out, errOut)
	}
}

func TestACopyBecomesAProjectOfItsOwnWithNew(t *testing.T) {
	f := newFixture(t)
	f.run("", "project", "--name", "Shop")
	original := readConf(t, f.dir)
	copied := filepath.Join(t.TempDir(), "shop-copy")
	os.MkdirAll(copied, 0o755)
	raw, _ := os.ReadFile(filepath.Join(f.dir, ConfName))
	os.WriteFile(filepath.Join(copied, ConfName), raw, 0o644)

	code, out, errOut := f.runIn(copied, "", "project", "--new", "--name", "Shop copy")
	if code != 0 || !strings.Contains(out, "Shop copy") {
		t.Fatalf("project --new: %d %q %q", code, out, errOut)
	}
	if mine := readConf(t, copied); mine.Project == original.Project || mine.Name != "Shop copy" {
		t.Fatalf("the copy should have its own id: %+v", mine)
	}
	if got := projectByID(t, f, original.Project); got.Project.Path != f.dir {
		t.Fatalf("the original stays where it is: %s", got.Project.Path)
	}
	if code, _, errOut = f.runIn(copied, "", "project", "--new", "--project", original.Handle); code != 1 || !strings.Contains(errOut, "not both") {
		t.Fatalf("--new with --project: %d %q", code, errOut)
	}
}

func hasSession(all []gen.Session, id string) bool {
	for _, s := range all {
		if s.Id == id {
			return true
		}
	}
	return false
}

func TestAnOlderServerThatIgnoresTheIDLeavesAIPMConfAlone(t *testing.T) {
	// A server from before AIPM.conf ignores `project` and registers a new project.
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"created":true,"project":{"id":"prj_stray","handle":"0x5aa","name":"shop","location":"o@h:/x","path":"/x",` +
			`"user":"o","host":"h","stacks":[],"sessions":[],"attention":"empty","archived":false,"description":"","progress":{"done":0,"total":0},` +
			`"open_decisions":0,"created_at":"2026-11-20T10:00:00Z","updated_at":"2026-11-20T10:00:00Z","last_activity_at":"2026-11-20T10:00:00Z"}}`))
	}))
	defer old.Close()
	dir := t.TempDir()
	WriteConf(dir, Conf{Project: "prj_real", Handle: "0x1aa", Name: "Shop"})
	var out, errb bytes.Buffer
	env := map[string]string{"AIPM_URL": old.URL, "USER": "tester"}
	code := Run(Env{Args: []string{"project"}, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errb, Cwd: dir,
		Getenv: func(k string) string { return env[k] }, Version: "test", LookPath: nowhere})
	if code != 1 || !strings.Contains(errb.String(), "older") {
		t.Fatalf("an answer for another project must be an error that names the likely cause: %d %q %q", code, out.String(), errb.String())
	}
	if got := readConf(t, dir); got.Project != "prj_real" {
		t.Fatalf("AIPM.conf was overwritten with %s", got.Project)
	}
}
