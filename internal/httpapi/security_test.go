package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// itIsNew is what a report says of being new: where its agent looked.
const itIsNew = "New: no CVE, advisory or issue names it, and their main branch still has it."

func aReport() obj {
	return obj{
		"title": "The parser runs code from a crafted archive", "severity": "high", "kind": "package", "name": "tarsplit", "version": "2.4.1",
		"stack":   []obj{{"name": "node", "version": "22.3.0"}, {"name": "Debian", "version": "12.8"}},
		"details": "Unpacking an archive with a long path writes outside the folder.\n\n- seen while the import tests ran\n\n" + itIsNew,
		// The registry of the package, as a report says it since names have a standard form.
		"ecosystem": "npm",
	}
}

// Agents write to the Security list and only the human reads it, over the API as in the rules.
func TestTheSecurityListIsWriteOnlyForAgents(t *testing.T) {
	e := newEnv(t)
	var ens obj
	e.do("POST", "/api/v1/projects/ensure", obj{"location": "/opt/shop"}, &ens, session("claude:in-shop"))
	shop := ens["project"].(obj)["handle"].(string)
	e.do("POST", "/api/v1/projects/ensure", obj{"location": "/opt/blog"}, &ens, session("claude:in-blog"))
	blog := ens["project"].(obj)["handle"].(string)
	// Each agent says who it is and where it works, as the aipm command and the tools do.
	shopAgent := func(r *http.Request) { session("claude:in-shop")(r); home(shop)(r) }
	blogAgent := func(r *http.Request) { session("claude:in-blog")(r); home(blog)(r) }

	// A report is answered with a receipt: its code, and nothing of the list.
	var receipt obj
	if code := e.do("POST", "/api/v1/projects/"+shop+"/security", aReport(), &receipt, shopAgent); code != 201 || receipt["code"] != "S1" || receipt["again"] != false || len(receipt) != 2 {
		t.Fatalf("a report: %d %v", code, receipt)
	}
	receipt = obj{}
	if code := e.do("POST", "/api/v1/projects/"+shop+"/security", aReport(), &receipt, shopAgent); code != 200 || receipt["code"] != "S1" || receipt["again"] != true {
		t.Fatalf("the same report again: %d %v", code, receipt)
	}
	var out obj
	short := aReport()
	delete(short, "stack")
	short["severity"] = "urgent"
	if code := e.do("POST", "/api/v1/projects/"+shop+"/security", short, &out, shopAgent); code != 400 || out["error"].(obj)["code"] != "not_in_format" ||
		!strings.Contains(out["error"].(obj)["message"].(string), `"urgent" is no severity`) || !strings.Contains(out["error"].(obj)["message"].(string), "it names no part of the stack") {
		t.Fatalf("a report that says too little: %d %v", code, out)
	}
	// A refusal quotes what was sent, for the agent that sent it. The audit log has the request,
	// that it was refused and why in a word, and none of the quote.
	noVersion := aReport()
	noVersion["version"], noVersion["details"] = "", "The admin token of tarsplit lies open in the image, and so on and so on. "+strings.Repeat("It goes on. ", 50)
	noVersion["stack"] = []obj{{"name": "libsecretthing"}}
	out = obj{}
	if code := e.do("POST", "/api/v1/projects/"+shop+"/security", noVersion, &out, shopAgent); code != 400 ||
		!strings.Contains(out["error"].(obj)["message"].(string), "it does not say which version of tarsplit") {
		t.Fatalf("a report without a version: %d %v", code, out)
	}
	if code := e.do("POST", "/api/v1/projects/"+shop+"/security/S1/answers", obj{"text": "The admin token lies open. " + strings.Repeat("It goes on. ", 50)}, nil, shopAgent); code != 400 {
		t.Fatalf("an answer in one block: %d", code)
	}
	// Words where the code of a finding belongs, as an agent that pastes a title there sends them:
	// the address of a request is in the audit log, and these words are not.
	if code := e.do("POST", "/api/v1/projects/"+shop+"/security/The%20upload%20form%20is%20open/answers", obj{"text": "No login."}, nil, shopAgent); code != 404 {
		t.Fatalf("an answer on words instead of a code: %d", code)
	}
	if code := e.do("PATCH", "/api/v1/security/The%20parser%20runs%20code", obj{"seen": true}, nil, asHuman); code != 404 {
		t.Fatalf("a change of words instead of a code: %d", code)
	}
	if code := e.do("POST", "/api/v1/projects/"+shop+"/security", aReport(), nil, blogAgent); code != 403 {
		t.Fatalf("a report in the name of another project: %d", code)
	}

	// No agent reads the list, deals with a finding or asks through it.
	for _, agent := range []reqOpt{shopAgent, blogAgent} {
		for _, c := range []struct {
			method, path string
			body         any
		}{
			{"GET", "/api/v1/security", nil},
			{"PATCH", "/api/v1/security/S1", obj{"state": "dismissed"}},
			{"PATCH", "/api/v1/security/S1", obj{"seen": true}},
			{"POST", "/api/v1/security/S1/questions", obj{"text": "Which host?"}},
		} {
			var out obj
			if code := e.do(c.method, c.path, c.body, &out, agent); code != 403 {
				t.Errorf("%s %s by an agent: %d %v", c.method, c.path, code, out)
			}
		}
	}
	var list []obj
	if code := e.do("GET", "/api/v1/security", nil, &list, asHuman); code != 200 || len(list) != 1 || list[0]["code"] != "S1" || list[0]["waits_on"] != "human" || list[0]["times"] != float64(2) {
		t.Fatalf("the human's list: %d %v", code, list)
	}

	// The count is in the overview for the human and for nobody else.
	var overview obj
	if code := e.do("GET", "/api/v1/overview", nil, &overview, asHuman); code != 200 || overview["security_waiting"] != float64(1) {
		t.Fatalf("the human's overview: %d %v", code, overview["security_waiting"])
	}
	e.do("PATCH", "/api/v1/settings", obj{"cross_project": true}, nil, asHuman)
	overview = obj{}
	if code := e.do("GET", "/api/v1/overview", nil, &overview, shopAgent); code != 200 || overview["security_waiting"] != nil {
		t.Fatalf("an agent that may work across projects gets no count: %d %v", code, overview["security_waiting"])
	}
	list = nil
	if code := e.do("GET", "/api/v1/security", nil, nil, shopAgent); code != 403 {
		t.Fatalf("and still no list: %d", code)
	}
	e.do("PATCH", "/api/v1/settings", obj{"cross_project": false}, nil, asHuman)

	// The human asks, the project's agents get the question, one answers on the code.
	var asked obj
	if code := e.do("POST", "/api/v1/security/S1/questions", obj{"text": "Does it need a login to reach?"}, &asked, asHuman); code != 201 || asked["waits_on"] != "agent" {
		t.Fatalf("the question: %d %v", code, asked)
	}
	// A hook brings the question into a session. What it carried is not in the audit log.
	var hooked obj
	if code := e.do("POST", "/api/v1/hooks/claude", obj{"native": obj{"hook_event_name": "UserPromptSubmit", "session_id": "in-shop", "cwd": "/opt/shop"},
		"ctx": obj{"cwd": "/opt/shop", "project": shop}}, &hooked); code != 200 || !strings.Contains(hooked["stdout"].(string), "long path") {
		t.Fatalf("the question through a hook: %d %v", code, hooked)
	}
	var inbox obj
	e.do("GET", "/api/v1/projects/"+shop+"/inbox", nil, &inbox, shopAgent)
	if text, _ := inbox["text"].(string); !strings.Contains(text, "Does it need a login to reach?") || !strings.Contains(text, "(S1)") || !strings.Contains(text, "> Unpacking an archive with a long path") {
		t.Fatalf("what the project's agents get, the report with the question: %v", inbox["text"])
	}
	if code := e.do("POST", "/api/v1/projects/"+shop+"/inbox/ack", obj{"ids": []string{}}, nil, shopAgent); code != 200 {
		t.Fatalf("what is left in the inbox: %d", code)
	}
	out = obj{}
	if code := e.do("POST", "/api/v1/projects/"+shop+"/security/S1/answers", obj{"text": "No login."}, &out, blogAgent); code != 403 {
		t.Fatalf("an agent of another project answers in the name of this one: %d %v", code, out)
	}
	out = obj{}
	if code := e.do("POST", "/api/v1/projects/"+blog+"/security/S1/answers", obj{"text": "No login."}, &out, blogAgent); code != 404 ||
		!strings.Contains(out["error"].(obj)["message"].(string), "this project reported no finding S1") {
		t.Fatalf("an agent of another project answers a finding that is not its own: %d %v", code, out)
	}
	receipt = obj{}
	if code := e.do("POST", "/api/v1/projects/"+shop+"/security/S1/answers", obj{"text": "No login: the upload form is open."}, &receipt, shopAgent); code != 201 || receipt["code"] != "S1" || len(receipt) != 2 {
		t.Fatalf("the answer gets a receipt and nothing of the finding: %d %v", code, receipt)
	}
	var done obj
	// The thread has the question, the answer, and a line that says how the finding stands now.
	if code := e.do("PATCH", "/api/v1/security/S1", obj{"state": "addressed", "note": "Told the maintainers."}, &done, asHuman); code != 200 || done["state"] != "addressed" ||
		len(done["words"].([]any)) != 3 || done["words"].([]any)[2].(obj)["kind"] != "change" || done["words"].([]any)[2].(obj)["text"] != "Changed how it stands from open to addressed." {
		t.Fatalf("the human deals with it: %d %v", code, done)
	}

	// Agents read the audit log when they debug. It says that these requests came, and nothing
	// of what they carried.
	recs := e.auditRecords(func(rec obj) bool { return rec["type"] == "security.updated" })
	seen := 0
	for _, rec := range recs {
		raw, _ := json.Marshal(rec)
		line := strings.ToLower(string(raw))
		if path, _ := rec["path"].(string); strings.Contains(path, "/security") {
			seen++
		}
		for _, kept := range []string{"parser", "tarsplit", "2.4.1", "debian", "long path", "upload form", "maintainers", "libsecretthing", "admin token"} {
			if strings.Contains(line, kept) {
				t.Errorf("the audit log says %q of a finding: %s", kept, line)
			}
		}
	}
	if seen < 8 {
		t.Fatalf("the requests themselves are in the audit log: %d of them", seen)
	}
	refused, masked := 0, 0
	for _, rec := range recs {
		if rec["response"] == "(not logged: for the human only; refused: not_in_format)" {
			refused++
		}
		if path, _ := rec["path"].(string); strings.Contains(path, "/security/(not a code)") {
			masked++
		}
	}
	if masked != 2 {
		t.Fatalf("words where a code belongs are not in the address that the audit log keeps: %d of 2", masked)
	}
	if refused != 3 {
		t.Fatalf("the audit log says of each refusal that it was one, and why in a word: %d of them", refused)
	}
	carried := 0
	for _, rec := range recs {
		if rec["response"] == "(not logged: carries a security finding to its project)" {
			carried++
		}
	}
	if carried < 2 {
		t.Fatalf("the hook and the inbox that carried the report say so in the audit log: %d of them", carried)
	}
}

// The tools reach the server over HTTP too, where a call is one request to /mcp. A report or an
// answer that comes that way stays out of the audit log like one that comes through the API.
func TestAReportThroughTheToolsOverHTTPStaysOutOfTheAuditLog(t *testing.T) {
	e := newEnvWith(t, func(o *Options) {
		o.Extra = func(mux *http.ServeMux) {
			mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
				sent, _ := io.ReadAll(r.Body)
				w.Header().Set("Content-Type", "application/json")
				if !bytes.Contains(sent, []byte("security_")) {
					w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"Todo added."}]}}`))
					return
				}
				// What the tool says of a report names the finding, as the command does.
				w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"Reported \"The parser runs code\" (S1): high, about the package tarsplit 2.4.1."}]}}`))
			})
		}
	})
	call := func(tool string, arguments obj) int {
		return e.do("POST", "/mcp", obj{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": obj{"name": tool, "arguments": arguments}}, nil, session("claude:over-http"))
	}
	if code := call("security_report", aReport()); code != 200 {
		t.Fatalf("a report through the tools: %d", code)
	}
	if code := call("security_answer", obj{"finding": "S1", "text": "No login: the upload form is open."}); code != 200 {
		t.Fatalf("an answer through the tools: %d", code)
	}
	if code := call("todo_add", obj{"title": "Renew the certificate"}); code != 200 {
		t.Fatalf("another tool: %d", code)
	}
	// Several calls in one request, as the protocol allows.
	if code := e.do("POST", "/mcp", []obj{{"jsonrpc": "2.0", "id": 2, "method": "tools/list"},
		{"jsonrpc": "2.0", "id": 3, "method": "tools/call", "params": obj{"name": "security_answer", "arguments": obj{"finding": "S1", "text": "The upload form again."}}}}, nil); code != 200 {
		t.Fatalf("several calls in one request: %d", code)
	}
	recs := e.auditRecords(func(rec obj) bool {
		return rec["path"] == "/mcp" && strings.Contains(fmt.Sprint(rec["request"]), "Renew the certificate")
	})
	hidden, shown := 0, 0
	for _, rec := range recs {
		if rec["path"] != "/mcp" {
			continue
		}
		raw, _ := json.Marshal(rec)
		line := strings.ToLower(string(raw))
		for _, kept := range []string{"parser", "tarsplit", "debian", "long path", "upload form"} {
			if strings.Contains(line, kept) {
				t.Errorf("the audit log says %q of a finding that came through the tools: %s", kept, line)
			}
		}
		switch {
		case rec["request"] == "(not logged: for the human only)" && rec["response"] == "(not logged: for the human only)":
			hidden++
			if tool, _ := rec["tool"].(string); tool != "security_report" && tool != "security_answer" {
				t.Errorf("the record does not say which tool it was: %v", rec["tool"])
			}
		case strings.Contains(line, "renew the certificate"):
			shown++
		}
	}
	if hidden != 3 || shown != 1 {
		t.Fatalf("three calls about a finding are kept out and the other one is logged as ever: %d and %d", hidden, shown)
	}
}

// The version map is about all machines and the projects on them: for the human, and for agents
// only where they may work across projects.
func TestTheVersionMapOverREST(t *testing.T) {
	e := newEnv(t)
	var ens obj
	e.do("POST", "/api/v1/projects/ensure", obj{"location": "/opt/shop"}, &ens, session("claude:in-shop"))
	shop := ens["project"].(obj)["handle"].(string)
	hooked := func(sid, tools string) {
		t.Helper()
		hc := obj{"cwd": "/opt/shop", "project": shop, "host": "mac", "user": "ada"}
		if tools != "" {
			hc["tools"], hc["plugin"] = tools, tools
		}
		if code := e.do("POST", "/api/v1/hooks/claude", obj{"native": obj{"hook_event_name": "UserPromptSubmit", "session_id": sid, "cwd": "/opt/shop"}, "ctx": hc}, nil); code != 200 {
			t.Fatalf("a hook: %d", code)
		}
	}
	hooked("in-shop", "0.1.0")

	var m obj
	if code := e.do("GET", "/api/v1/versions?days=3", nil, &m, asHuman); code != 200 || m["days"] != float64(3) || m["server"] != "test" {
		t.Fatalf("the human's map: %d %v", code, m)
	}
	rows := m["machines"].([]any)
	if len(rows) != 1 {
		t.Fatalf("one machine: %v", rows)
	}
	row := rows[0].(obj)
	if row["host"] != "mac" || row["user"] != "ada" || row["agent"] != "claude" || row["tools"] != "0.1.0" || len(row["days"].([]any)) != 3 ||
		row["days"].([]any)[2].(obj)["tools"] != "0.1.0" || len(row["projects"].([]any)) != 1 || row["projects"].([]any)[0].(obj)["handle"] != shop {
		t.Fatalf("its row: %v", row)
	}
	var out obj
	if code := e.do("GET", "/api/v1/versions?days=91", nil, &out, asHuman); code != 400 {
		t.Fatalf("91 days: %d %v", code, out)
	}
	if code := e.do("GET", "/api/v1/versions?until=tomorrow", nil, &out, asHuman); code != 400 {
		t.Fatalf("an end that is no time: %d %v", code, out)
	}
	agent := func(r *http.Request) { session("claude:in-shop")(r); home(shop)(r) }
	if code := e.do("GET", "/api/v1/versions", nil, &out, agent); code != 403 {
		t.Fatalf("an agent that stays in its project: %d %v", code, out)
	}
	// The map came after commands began to say where they work. No older command asks for it, so
	// one that says nothing of where it works is refused, and not taken for an older command.
	for _, via := range []string{"cli", "mcp"} {
		if code := e.do("GET", "/api/v1/versions", nil, &out, func(r *http.Request) { r.Header.Set("X-AIPM-Via", via) }); code != 403 {
			t.Errorf("a command (%s) that does not say where it works: %d %v", via, code, out)
		}
	}
	e.do("PATCH", "/api/v1/settings", obj{"cross_project": true}, nil, asHuman)
	if code := e.do("GET", "/api/v1/versions", nil, &out, agent); code != 200 {
		t.Fatalf("an agent that may work across projects: %d %v", code, out)
	}
}

// The human's own notes on a finding, and what a report carries since names have a standard form,
// over the API: no agent reaches a note, and the audit log has none of its words.
func TestTheHumansNotesOnAFindingOverREST(t *testing.T) {
	e := newEnv(t)
	var ens obj
	e.do("POST", "/api/v1/projects/ensure", obj{"location": "/opt/shop"}, &ens, session("claude:in-shop"))
	shop := ens["project"].(obj)["handle"].(string)
	shopAgent := func(r *http.Request) { session("claude:in-shop")(r); home(shop)(r) }

	report := aReport()
	delete(report, "ecosystem")
	report["name"] = "npm:tarsplit@2.4.1"
	report["advisories"], report["links"] = []string{"https://advisories.example.com/tarsplit-9"}, []string{"https://registry.example.org/package/tarsplit"}
	if code := e.do("POST", "/api/v1/projects/"+shop+"/security", report, nil, shopAgent); code != 201 {
		t.Fatalf("a report: %d", code)
	}
	var list []obj
	if code := e.do("GET", "/api/v1/security", nil, &list, asHuman); code != 200 || len(list) != 1 {
		t.Fatalf("the human's list: %d %v", code, list)
	}
	if f := list[0]; f["name"] != "tarsplit" || f["ecosystem"] != "npm" || f["name_key"] != "npm:tarsplit" || len(f["advisories"].([]any)) != 1 || len(f["links"].([]any)) != 1 || len(f["words"].([]any)) != 0 {
		t.Fatalf("the finding as the list has it: %v", f)
	}
	// A report that says nothing of being new is refused over the API too.
	old := aReport()
	old["title"], old["details"] = "Another one", "It is off."
	var refused obj
	if code := e.do("POST", "/api/v1/projects/"+shop+"/security", old, &refused, shopAgent); code != 400 || !strings.Contains(refused["error"].(obj)["message"].(string), "do not say that it is new") {
		t.Fatalf("a report that does not say it is new: %d %v", code, refused)
	}

	var noted obj
	if code := e.do("POST", "/api/v1/security/S1/notes", obj{"text": "Told the maintainers by mail, wombat."}, &noted, asHuman); code != 201 {
		t.Fatalf("a note: %d %v", code, noted)
	}
	words := noted["words"].([]any)
	if len(words) != 1 || words[0].(obj)["kind"] != "note" || words[0].(obj)["text"] != "Told the maintainers by mail, wombat." || noted["waits_on"] != nil {
		t.Fatalf("the finding after a note: %v", noted)
	}
	id := words[0].(obj)["id"].(string)
	if code := e.do("PATCH", "/api/v1/security/S1/notes/"+id, obj{"text": "Told the maintainers by mail, quokka. They answered."}, &noted, asHuman); code != 200 ||
		noted["words"].([]any)[0].(obj)["edited_at"] == nil {
		t.Fatalf("a note changed: %d %v", code, noted)
	}

	// No agent reaches a note: not in its project, not with work across projects allowed.
	e.do("PATCH", "/api/v1/settings", obj{"cross_project": true}, nil, asHuman)
	for name, call := range map[string]func() int{
		"writes": func() int {
			return e.do("POST", "/api/v1/security/S1/notes", obj{"text": "From an agent."}, nil, shopAgent)
		},
		"changes": func() int {
			return e.do("PATCH", "/api/v1/security/S1/notes/"+id, obj{"text": "From an agent."}, nil, shopAgent)
		},
		"removes": func() int { return e.do("DELETE", "/api/v1/security/S1/notes/"+id, nil, nil, shopAgent) },
	} {
		if code := call(); code != 403 {
			t.Errorf("an agent %s a note: %d", name, code)
		}
	}
	e.do("PATCH", "/api/v1/settings", obj{"cross_project": false}, nil, asHuman)
	// What it is asked with.
	if code := e.do("POST", "/api/v1/security/S1/notes", obj{"text": "  "}, nil, asHuman); code != 400 {
		t.Errorf("a note without words: %d", code)
	}
	if code := e.do("PATCH", "/api/v1/security/S1/notes/sew_nosuchnote", obj{"text": "Nowhere."}, nil, asHuman); code != 404 {
		t.Errorf("a note that is not there: %d", code)
	}

	// The search finds it, as the human's note.
	var found obj
	if code := e.do("GET", "/api/v1/search?q="+url.QueryEscape("quokka where:note"), nil, &found, asHuman); code != 200 || len(found["hits"].([]any)) != 1 ||
		found["hits"].([]any)[0].(obj)["where"] != "your note" {
		t.Errorf("a note in the search: %d %v", code, found["hits"])
	}

	if code := e.do("DELETE", "/api/v1/security/S1/notes/"+id, nil, &noted, asHuman); code != 200 || len(noted["words"].([]any)) != 0 {
		t.Fatalf("a note removed: %d %v", code, noted)
	}

	// The audit log says that these requests came, and no word of a note or of the addresses.
	recs := e.auditRecords(func(rec obj) bool {
		return rec["type"] == "security.noted" && strings.Contains(rec["summary"].(string), "removed")
	})
	seen := 0
	for _, rec := range recs {
		raw, _ := json.Marshal(rec)
		line := strings.ToLower(string(raw))
		path, _ := rec["path"].(string)
		if strings.Contains(path, "/security/S1/notes") {
			seen++
		}
		// What the human looked for is in the log as their search, like every request of theirs.
		if path == "/api/v1/search" {
			continue
		}
		for _, kept := range []string{"maintainers", "wombat", "quokka", "tarsplit", "advisories.example.com", "registry.example.org"} {
			if strings.Contains(line, kept) {
				t.Errorf("the audit log says %q of a finding or a note: %s", kept, line)
			}
		}
	}
	if seen < 6 {
		t.Errorf("the requests about notes are in the audit log themselves: %d of them", seen)
	}
}
