package httpapi

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// auditRecords reads the audit log once it holds a record matching until.
func (e *testEnv) auditRecords(until func(rec obj) bool) []obj {
	e.t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		var recs []obj
		found := false
		files, _ := filepath.Glob(filepath.Join(e.logs, "audit-*.jsonl"))
		for _, f := range files {
			raw, _ := os.ReadFile(f)
			for _, line := range strings.Split(string(raw), "\n") {
				var rec obj
				if json.Unmarshal([]byte(line), &rec) == nil && rec != nil {
					recs = append(recs, rec)
					found = found || until(rec)
				}
			}
		}
		if found || time.Now().After(deadline) {
			if !found {
				e.t.Fatalf("the audit log never got the record that was waited for (%d records)", len(recs))
			}
			return recs
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// notSessionIDs are values of X-AIPM-Session that are not a session id. An agent that sent
// "human" used to be taken for the human.
var notSessionIDs = []string{"human", "system", "Human", "human:1", "system:x", "claude", "claude:", ":s1",
	"claude:--dangerously-skip-permissions", "codex:-x", "claude:two words", "claude:a/b"}

func TestAnAgentTokenWithASessionCalledHumanIsNotTheHuman(t *testing.T) {
	e := remoteEnv(t)
	admin := bearer(e.token)

	var made, ens, todo obj
	if code := e.do("POST", "/api/v1/tokens", obj{"name": "laptop agent"}, &made, admin); code != 201 {
		t.Fatalf("create token: %d", code)
	}
	agent := bearer(made["token"].(string))
	if code := e.do("POST", "/api/v1/projects/ensure", obj{"location": "dev@studio:/srv/shop"}, &ens, admin); code != 200 {
		t.Fatalf("project: %d %v", code, ens)
	}
	handle := ens["project"].(obj)["handle"].(string)
	if code := e.do("POST", "/api/v1/projects/"+handle+"/todos", obj{"title": "Renew the domain myself"}, &todo, admin); code != 201 ||
		todo["created_by"] != "human" || todo["owner"] != "human" {
		t.Fatalf("the human's todo: %d %v", code, todo)
	}
	path := "/api/v1/todos/" + todo["id"].(string)

	// With an honest session id, and with none, the rule holds as before.
	if code := e.do("PATCH", path, obj{"title": "Reworded by an agent"}, nil, agent, session("claude:s1")); code != 403 {
		t.Fatalf("an agent rewording the human's own todo: %d, want 403", code)
	}
	if code := e.do("PATCH", path, obj{"title": "Reworded by an agent"}, nil, agent); code != 403 {
		t.Fatalf("an agent without a session rewording the human's own todo: %d, want 403", code)
	}

	// Calling the session "human" (or anything else that is not a session id) changes
	// nothing: the request is refused before it reaches any rule, with a message that says why.
	for _, posing := range notSessionIDs {
		var refusal obj
		code := e.do("PATCH", path, obj{"done": true, "title": "Rewritten by an agent posing as the human"}, &refusal, agent, session(posing))
		if code != 400 {
			t.Fatalf("X-AIPM-Session %q: %d %v, want 400", posing, code, refusal)
		}
		msg, _ := refusal["error"].(obj)["message"].(string)
		if !strings.Contains(msg, "X-AIPM-Session") || !strings.Contains(msg, "<agent>:<native id>") {
			t.Fatalf("X-AIPM-Session %q: the refusal must say what a session id looks like, got %q", posing, msg)
		}
		if code := e.do("DELETE", path, nil, nil, agent, session(posing)); code != 400 {
			t.Fatalf("X-AIPM-Session %q: removing the human's todo: %d, want 400", posing, code)
		}
		if code := e.do("POST", "/api/v1/projects/"+handle+"/todos", obj{"title": "Looks like the human wrote it"}, nil, agent, session(posing)); code != 400 {
			t.Fatalf("X-AIPM-Session %q: adding a todo: %d, want 400", posing, code)
		}
		if code := e.do("POST", "/api/v1/projects/"+handle+"/plans", obj{"title": "Hidden plan", "items": []obj{{"ref": "M1", "title": "Hidden module"}}}, nil, agent, session(posing)); code != 400 {
			t.Fatalf("X-AIPM-Session %q: submitting a plan: %d, want 400", posing, code)
		}
		if code := e.do("GET", "/api/v1/projects", nil, nil, agent, session(posing)); code != 400 {
			t.Fatalf("X-AIPM-Session %q: reading: %d, want 400", posing, code)
		}
	}
	var todos []obj
	if code := e.do("GET", "/api/v1/projects/"+handle+"/todos", nil, &todos, admin); code != 200 || len(todos) != 1 ||
		todos[0]["state"] != "open" || todos[0]["title"] != "Renew the domain myself" || todos[0]["created_by"] != "human" {
		t.Fatalf("the human's todo must be untouched and alone: %d %v", code, todos)
	}

	// An honest agent's work is its own, and is news for the human's catch-up.
	var mine, plan, catchup obj
	if code := e.do("POST", "/api/v1/projects/"+handle+"/todos", obj{"title": "Write the tests"}, &mine, agent, session("claude:s1")); code != 201 ||
		mine["created_by"] != "claude:s1" || mine["owner"] != "ai" {
		t.Fatalf("an agent's own todo: %d %v", code, mine)
	}
	if code := e.do("POST", "/api/v1/projects/"+handle+"/plans", obj{"title": "Billing", "items": []obj{{"ref": "M1", "title": "Schema changes"}}},
		&plan, agent, session("claude:s1")); code != 201 {
		t.Fatalf("plan: %d %v", code, plan)
	}
	if code := e.do("POST", "/api/v1/projects/"+handle+"/progress", obj{"item": "M1", "status": "done"}, nil, agent, session("claude:s1")); code != 200 {
		t.Fatalf("progress: %d", code)
	}
	if code := e.do("GET", "/api/v1/catchup", nil, &catchup, admin); code != 200 {
		t.Fatalf("catch-up: %d", code)
	}
	projects, _ := catchup["projects"].([]any)
	if len(projects) != 1 || len(projects[0].(obj)["modules_done"].([]any)) != 1 {
		t.Fatalf("the finished module must be in the catch-up: %v", catchup)
	}

	// Nothing the agent did, or tried, is recorded as done by the human.
	var events []obj
	if code := e.do("GET", "/api/v1/events?limit=500", nil, &events, admin); code != 200 {
		t.Fatalf("events: %d", code)
	}
	for _, ev := range events {
		typ, _ := ev["type"].(string)
		summary, _ := ev["summary"].(string)
		ownTodo := typ == "todo.created" && strings.Contains(summary, "Renew the domain myself")
		if ev["actor"] == "human" && typ != "token.created" && !ownTodo {
			t.Errorf("event %s (%s) is recorded as done by the human", typ, summary)
		}
		if typ == "todo.done" || typ == "todo.updated" || typ == "todo.deleted" {
			t.Errorf("the human's todo was changed: %s", summary)
		}
	}
	recs := e.auditRecords(func(rec obj) bool { return rec["path"] == "/api/v1/events" })
	refused := 0
	for _, rec := range recs {
		if rec["token"] != "laptop agent" {
			continue
		}
		if rec["actor"] == "human" || rec["actor"] == "system" {
			t.Errorf("an audit record of the agent token names %v as the actor: %v", rec["actor"], rec)
		}
		if s, _ := rec["session"].(string); s != "" && s != "claude:s1" {
			t.Errorf("an audit record carries %q as the session: %v", s, rec)
		}
		if rec["status"] == float64(400) {
			refused++
			if rec["session_refused"] == nil {
				t.Errorf("a refused session id should be kept for debugging: %v", rec)
			}
		}
	}
	if refused != 5*len(notSessionIDs) {
		t.Errorf("every refused request must be in the audit log: %d of %d", refused, 5*len(notSessionIDs))
	}
}

func TestWithoutRemoteModeASessionCalledHumanIsRefusedToo(t *testing.T) {
	e := newEnv(t)
	var ens, todo obj
	e.do("POST", "/api/v1/projects/ensure", obj{"location": "dev@studio:/srv/shop"}, &ens, session("claude:s1"))
	handle := ens["project"].(obj)["handle"].(string)
	if code := e.do("POST", "/api/v1/projects/"+handle+"/todos", obj{"title": "Pay the hosting bill"}, &todo, asHuman); code != 201 || todo["created_by"] != "human" {
		t.Fatalf("the human's todo: %d %v", code, todo)
	}
	path := "/api/v1/todos/" + todo["id"].(string)
	for _, posing := range notSessionIDs {
		if code := e.do("PATCH", path, obj{"done": true}, nil, session(posing)); code != 400 {
			t.Fatalf("X-AIPM-Session %q: %d, want 400", posing, code)
		}
		if code := e.do("DELETE", path, nil, nil, session(posing)); code != 400 {
			t.Fatalf("X-AIPM-Session %q: delete: %d, want 400", posing, code)
		}
	}
	if code := e.do("PATCH", path, obj{"title": "Reworded by an agent"}, nil, session("claude:s1")); code != 403 {
		t.Fatalf("an agent rewording the human's own todo: %d, want 403", code)
	}
	// The human is the human whatever session header the browser might send along.
	var done obj
	if code := e.do("PATCH", path, obj{"done": true}, &done, asHuman); code != 200 || done["done_by"] != "human" {
		t.Fatalf("the human ticking off their own todo: %d %v", code, done)
	}
}
