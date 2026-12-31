package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/core"
)

var theHuman = core.Caller{Human: true}

func securityList(t *testing.T, f *fixture) []gen.SecurityFinding {
	t.Helper()
	list, err := f.svc.ListSecurity(context.Background(), theHuman)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// itIsNew is what a report says of being new: where its agent looked.
const itIsNew = "New: no CVE, advisory or issue names it, and their main branch still has it."

// An agent reports with the command, gets a code, and has nothing to read back.
func TestTheCommandReportsAFinding(t *testing.T) {
	f := newFixture(t)
	if code, _, errOut := f.run("", "project", "--name", "Shop"); code != 0 {
		t.Fatal(errOut)
	}
	report := []string{"security", "report", "The parser runs code from a crafted archive", "--severity", "high", "--kind", "package", "--ecosystem", "npm", "--name", "tarsplit",
		"--version", "2.4.1", "--stack", "node=22.3.0", "--stack", "Debian=12.8", "--details", "Unpacking an archive with a long path writes outside the folder.\n\n" + itIsNew,
		"--advisory", "https://advisories.example.com/tarsplit-9", "--advisory", "https://nvd.example.org/vuln/detail/CVE-2026-0001", "--link", "https://registry.example.org/package/tarsplit"}
	code, out, errOut := f.run("", report...)
	if code != 0 {
		t.Fatalf("a report: %d %s", code, errOut)
	}
	want(t, "a report", out, "SECURITY", "Reported", `"The parser runs code from a crafted archive" (S1)`, "high", "package tarsplit 2.4.1",
		"Only the human reads the Security list", `aipm security answer S1 "..."`)

	_, out, _ = f.run("", report...)
	want(t, "the same report again", out, "was reported before", "(S1)", "not added again")
	_, out, _ = f.run("", append(report, "--json")...)
	var receipt gen.SecurityReceipt
	if err := json.Unmarshal([]byte(out), &receipt); err != nil || receipt.Code != "S1" || !receipt.Again {
		t.Fatalf("for a machine: %q %v", out, err)
	}

	// Long details come from a file.
	f.write(t, "finding.md", "The admin page answers without a login.\n\n- seen on the test host\n\n"+itIsNew+"\n")
	code, out, errOut = f.run("", "security", "report", "The admin page answers without a login", "--severity", "critical", "--kind", "service", "--name", "Acme Mail",
		"--version", "seen 2026-11-19", "--stack", "curl=8.5.0", "--details-file", "finding.md", "--reference", "ACME-SA-17")
	if code != 0 {
		t.Fatalf("a report with its details in a file: %d %s", code, errOut)
	}
	want(t, "the second report", out, "(S2)", "critical", "service Acme Mail")

	// What says too little is refused with every point, and a part of the stack is name=version.
	code, _, errOut = f.run("", "security", "report", "Something is off", "--severity", "urgent", "--kind", "package", "--name", "tarsplit", "--version", "2.4.1", "--details", "It is off.")
	if code == 0 {
		t.Fatal("a report without a stack and with a severity nobody knows was taken")
	}
	want(t, "the refusal", errOut, "not in the format for security reports", `"urgent" is no severity`, "it names no part of the stack", "The format: ")
	if code, _, errOut = f.run("", append(report, "--stack", "linux 6.8")...); code != 2 || !strings.Contains(errOut, "name=version") {
		t.Fatalf("a part of the stack that is no name=version: %d %s", code, errOut)
	}
	if code, _, errOut = f.run("", "security", "report", "--severity", "high"); code != 2 || !strings.Contains(errOut, "aipm security report") {
		t.Fatalf("a report without a title: %d %s", code, errOut)
	}

	// There is nothing to read.
	for _, args := range [][]string{{"security"}, {"security", "list"}, {"security", "show", "S1"}, {"security", "S1"}} {
		code, out, errOut := f.run("", args...)
		if code != 2 || strings.Contains(out+errOut, "tarsplit") || !strings.Contains(errOut, "Only the human reads the Security list") {
			t.Errorf("aipm %s: %d %q %q", strings.Join(args, " "), code, out, errOut)
		}
	}

	list := securityList(t, f)
	if len(list) != 2 || list[1].Code != "S1" || list[1].Times != 3 || len(list[1].Stack) != 2 || list[1].Stack[1] != (gen.StackPart{Name: "Debian", Version: "12.8"}) {
		t.Fatalf("the human's list: %+v", list)
	}
	if s2 := list[0]; s2.Kind != gen.SecurityService || !strings.Contains(s2.Details, "- seen on the test host") || s2.Reference == nil || s2.ReportedBy == "" {
		t.Fatalf("the report with its details from a file: %+v", s2)
	}
	// The registry, the advisories and the links that the command was given.
	if s1 := list[1]; deref(s1.Ecosystem) != "npm" || s1.NameKey != "npm:tarsplit" || len(s1.Advisories) != 2 || s1.Advisories[1] != "https://nvd.example.org/vuln/detail/CVE-2026-0001" ||
		len(s1.Links) != 1 || s1.Links[0] != "https://registry.example.org/package/tarsplit" {
		t.Fatalf("what the report is about, and its addresses: %+v", s1)
	}
	// The command says what a report is: only what is new, and how a package is named.
	_, _, usage := f.run("", "security")
	want(t, "what the command says of itself", usage, "--ecosystem", "--advisory", "--link", "Only what is new", `a paragraph that begins "New:"`, "What is known is not reported")

	// The human asks back, the agent gets the question and answers on the code.
	if _, err := f.svc.AskSecurity(context.Background(), "S1", gen.SecurityQuestion{Text: "Does it need a login to reach?"}, theHuman); err != nil {
		t.Fatal(err)
	}
	_, out, _ = f.run("", "inbox")
	want(t, "the inbox", out, "Does it need a login to reach?", "(S1)", "aipm security answer S1")
	code, out, errOut = f.run("", "security", "answer", "S1", "No login: the upload form is open.")
	if code != 0 {
		t.Fatalf("the answer: %d %s", code, errOut)
	}
	want(t, "the answer", out, "Your words are on the finding", "(S1)", "The human reads them")
	if code, _, errOut = f.run("", "security", "answer", "S9", "Nothing."); code == 0 || !strings.Contains(errOut, "this project reported no finding S9") {
		t.Fatalf("an answer on a finding that is not there: %d %s", code, errOut)
	}
	// Words where the code belongs, as when a title is pasted there, are not sent anywhere.
	before := len(securityList(t, f)[1].Words)
	if code, _, errOut = f.run("", "security", "answer", "The parser runs code from a crafted archive", "No login."); code == 0 ||
		!strings.Contains(errOut, "is not the code of a finding") || !strings.Contains(errOut, "S3") {
		t.Fatalf("an answer on words instead of a code: %d %s", code, errOut)
	}
	if now := len(securityList(t, f)[1].Words); now != before {
		t.Fatalf("it was taken as an answer all the same: %d words, were %d", now, before)
	}
	if code, _, errOut = f.run("", "security", "answer", "S1"); code != 2 || !strings.Contains(errOut, "aipm security answer") {
		t.Fatalf("an answer without words: %d %s", code, errOut)
	}
	if s1 := securityList(t, f)[1]; len(s1.Words) != 2 || s1.Words[1].Human || !strings.Contains(s1.Words[1].Text, "upload form") {
		t.Fatalf("the exchange: %+v", s1.Words)
	}
	if _, out, _ = f.run("", "inbox"); strings.Contains(out, "Does it need a login") {
		t.Fatalf("the question is still in the inbox after its answer:\n%s", out)
	}
}

// The same through the tools, which say what belongs in a report and that it cannot be read back.
func TestMCPReportsAFinding(t *testing.T) {
	f := newFixture(t)
	cs := connectMCP(t, f, f.dir)
	opening := cs.InitializeResult().Instructions
	want(t, "the opening", opening, "security_report", "third party")
	if len(opening) > 4000 {
		t.Errorf("the opening has %d characters: clients cut it at 4000", len(opening))
	}
	tools, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	says := map[string][]string{
		"security_report": {"third party", "package", "docker image", "not for a weakness in the project's own code", "Only the human reads", "at most 4,000", "never the secret itself", "refused"},
		"security_answer": {"the human asked", "something new", "at most 2,000"},
	}
	for _, tool := range tools.Tools {
		for _, part := range says[tool.Name] {
			if !strings.Contains(tool.Description, part) {
				t.Errorf("%s does not say %q: %s", tool.Name, part, tool.Description)
			}
		}
		delete(says, tool.Name)
	}
	if len(says) > 0 {
		t.Fatalf("tools that are not there: %v", says)
	}

	if _, isErr := call(t, cs, "project_open", map[string]any{"name": "Shop"}); isErr {
		t.Fatal("project_open failed")
	}
	report := map[string]any{"title": "The parser runs code from a crafted archive", "severity": "high", "kind": "package", "name": "tarsplit", "version": "2.4.1",
		"stack":   []map[string]any{{"name": "node", "version": "22.3.0"}, {"name": "glibc", "version": "2.36=deb12"}},
		"details": "Unpacking an archive with a long path writes outside the folder."}
	// The tool holds a report to being new and to a name in its standard form, and says how.
	text, isErr := call(t, cs, "security_report", report)
	if !isErr || !strings.Contains(text, "do not say that it is new") || !strings.Contains(text, "does not say which registry") || strings.Contains(text, "aipm ") {
		t.Fatalf("a report that does not say it is new, about a package without its registry: %v %q", isErr, text)
	}
	report["details"] = report["details"].(string) + "\n\n" + itIsNew
	report["ecosystem"], report["advisories"], report["links"] = "npm", []string{"https://advisories.example.com/tarsplit-9"}, []string{"https://registry.example.org/package/tarsplit"}
	text, isErr = call(t, cs, "security_report", report)
	if isErr || !strings.Contains(text, "(S1)") || !strings.Contains(text, "security_answer") || strings.Contains(text, "aipm ") {
		t.Fatalf("a report through the tools: %v %q", isErr, text)
	}
	if got := securityList(t, f)[0]; deref(got.Ecosystem) != "npm" || len(got.Advisories) != 1 || len(got.Links) != 1 {
		t.Fatalf("what the tool passed on: %+v", got)
	}
	report["stack"], report["severity"] = []map[string]any{}, "urgent"
	text, isErr = call(t, cs, "security_report", report)
	if !isErr || !strings.Contains(text, "not in the format for security reports") || !strings.Contains(text, "it names no part of the stack") || strings.Contains(text, "aipm ") {
		t.Fatalf("a report that says too little: %v %q", isErr, text)
	}
	if list := securityList(t, f); len(list) != 1 || len(list[0].Stack) != 2 || list[0].Stack[1].Version != "2.36=deb12" || !strings.HasPrefix(list[0].ReportedBy, "claude:") {
		t.Fatalf("the human's list: %+v", list)
	}

	if _, err := f.svc.AskSecurity(context.Background(), "S1", gen.SecurityQuestion{Text: "Does it need a login to reach?"}, theHuman); err != nil {
		t.Fatal(err)
	}
	text, _ = call(t, cs, "inbox_check", nil)
	want(t, "the inbox", text, "Does it need a login to reach?", "security_answer")
	text, isErr = call(t, cs, "security_answer", map[string]any{"finding": "S1", "text": "No login: the upload form is open."})
	if isErr || !strings.Contains(text, "(S1)") || strings.Contains(text, "aipm ") {
		t.Fatalf("the answer through the tools: %v %q", isErr, text)
	}
	if words := securityList(t, f)[0].Words; len(words) != 2 || !strings.Contains(words[1].Text, "upload form") {
		t.Fatalf("the exchange: %+v", words)
	}
	text, isErr = call(t, cs, "security_answer", map[string]any{"finding": `Security finding "The parser runs code from a crafted archive" (S1)`, "text": "No login."})
	if !isErr || !strings.Contains(text, "is not the code of a finding") || strings.Contains(text, "aipm ") {
		t.Fatalf("an answer on a pasted reference instead of a code: %v %q", isErr, text)
	}
}

// Every hook call says which AIPM the agent works with: the command, and the files that were
// installed into the agent. The server tells a session whose side is older.
func TestAHookSaysWhichAIPMItIs(t *testing.T) {
	f := newFixture(t)
	if code, _, errOut := f.run("", "project", "--name", "Shop"); code != 0 {
		t.Fatal(errOut)
	}
	plugin := filepath.Join(t.TempDir(), "aipm")
	if err := os.MkdirAll(filepath.Join(plugin, ".claude-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plugin, ".claude-plugin", "plugin.json"), []byte(`{"name":"aipm","version":"0.10.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"AIPM_URL": f.url, "USER": "tester", "HOME": f.home, "CLAUDE_PLUGIN_ROOT": plugin}
	start := `{"hook_event_name":"SessionStart","session_id":"v1","cwd":"` + f.dir + `"}`
	if code, _, errOut := f.runAs(f.dir, start, env, "hook", "claude"); code != 0 {
		t.Fatal(errOut)
	}
	sessions, err := f.svc.ListSessions(context.Background(), "", true)
	if err != nil || len(sessions) == 0 {
		t.Fatalf("%+v %v", sessions, err)
	}
	var got *gen.Session
	for i := range sessions {
		if sessions[i].Id == "claude:v1" {
			got = &sessions[i]
		}
	}
	if got == nil || got.Tools == nil || *got.Tools != "test" || got.Plugin == nil || *got.Plugin != "0.10.0" {
		t.Fatalf("what the server knows of the session's AIPM: %+v", got)
	}

	// Without a word of where the plugin is, the command says its own version alone. A plugin
	// file that is no JSON does not stand in the hook's way.
	delete(env, "CLAUDE_PLUGIN_ROOT")
	if code, _, errOut := f.runAs(f.dir, strings.Replace(start, `"v1"`, `"v2"`, 1), env, "hook", "claude"); code != 0 {
		t.Fatal(errOut)
	}
	os.WriteFile(filepath.Join(plugin, ".claude-plugin", "plugin.json"), []byte(`not json`), 0o644)
	env["CLAUDE_PLUGIN_ROOT"] = plugin
	if code, out, errOut := f.runAs(f.dir, strings.Replace(start, `"v1"`, `"v3"`, 1), env, "hook", "claude"); code != 0 || !strings.Contains(out, "Shop") {
		t.Fatalf("a plugin file that cannot be read: %d %q %q", code, out, errOut)
	}
	sessions, _ = f.svc.ListSessions(context.Background(), "", true)
	for _, sess := range sessions {
		if (sess.Id == "claude:v2" || sess.Id == "claude:v3") && (sess.Tools == nil || *sess.Tools != "test" || sess.Plugin != nil) {
			t.Errorf("%s: %+v", sess.Id, sess)
		}
	}
}

// An agent can ask whether the AIPM it works with is as new as the server.
func TestMCPSaysWhichVersionItIs(t *testing.T) {
	f := newFixture(t)
	cs := connectMCP(t, f, f.dir)
	tools, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, tool := range tools.Tools {
		if tool.Name == "version" {
			found = true
			want(t, "the tool", tool.Description, "as new as the server", "the files it installed into your agent", "Updating is the human's job", "never do it by yourself", "do not offer to do it")
		}
	}
	if !found {
		t.Fatal("there is no version tool")
	}
	text, isErr := call(t, cs, "version", nil)
	if isErr {
		t.Fatalf("asking for the version: %q", text)
	}
	want(t, "the answer", text, "aipm test", "SERVER", "AGENTS ON THIS MACHINE")
}
