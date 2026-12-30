package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func aReport() obj {
	return obj{
		"title": "The parser runs code from a crafted archive", "severity": "high", "kind": "package", "name": "tarsplit", "version": "2.4.1",
		"stack":   []obj{{"name": "node", "version": "22.3.0"}, {"name": "Debian", "version": "12.8"}},
		"details": "Unpacking an archive with a long path writes outside the folder.\n\n- seen while the import tests ran",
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
	if code := e.do("PATCH", "/api/v1/security/S1", obj{"state": "addressed", "note": "Told the maintainers."}, &done, asHuman); code != 200 || done["state"] != "addressed" ||
		len(done["words"].([]any)) != 2 {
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
		for _, kept := range []string{"parser", "tarsplit", "2.4.1", "debian", "long path", "upload form", "maintainers"} {
			if strings.Contains(line, kept) {
				t.Errorf("the audit log says %q of a finding: %s", kept, line)
			}
		}
	}
	if seen < 8 {
		t.Fatalf("the requests themselves are in the audit log: %d of them", seen)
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
