package httpapi

import (
	"strings"
	"testing"
)

// Dismissing is the human's, recording what they said in the chat is the agent's. Both are in the
// audit log, and neither can pass for an answer of the human.
func TestClosingQuestionsOverREST(t *testing.T) {
	e := newEnv(t)
	var reg obj
	if code := e.do("POST", "/api/v1/projects/ensure", obj{"location": "/opt/shop"}, &reg, session("claude:s1")); code != 200 {
		t.Fatalf("register: %d", code)
	}
	handle := reg["project"].(obj)["handle"].(string)
	ask := func(question string) string {
		var d obj
		if code := e.do("POST", "/api/v1/projects/"+handle+"/decisions", obj{"question": question, "options": []obj{{"key": "a", "label": "Red"}}}, &d, session("claude:s1")); code != 201 {
			t.Fatalf("ask: %d %v", code, d)
		}
		return d["id"].(string)
	}
	first, second := ask("First?"), ask("Second?")

	if code := e.do("POST", "/api/v1/decisions/dismiss", obj{"decisions": []string{first}, "reason": "in_chat"}, nil, session("claude:s1")); code != 403 {
		t.Fatalf("an agent must not speak for the human, got %d", code)
	}
	var list []any
	if code := e.do("POST", "/api/v1/decisions/dismiss", obj{"decisions": []string{first}, "reason": "in_chat"}, &list, asHuman); code != 200 || len(list) != 1 ||
		list[0].(obj)["status"] != "dismissed" || list[0].(obj)["dismissed_as"] != "in_chat" {
		t.Fatalf("dismiss: %d %v", code, list)
	}
	if code := e.do("POST", "/api/v1/decisions/dismiss", obj{"decisions": []string{first}, "reason": "in_chat"}, nil, asHuman); code != 409 {
		t.Fatalf("twice: %d", code)
	}
	if code := e.do("POST", "/api/v1/decisions/dismiss", obj{"decisions": []string{second}, "reason": "whatever"}, nil, asHuman); code != 400 {
		t.Fatalf("no such reason: %d", code)
	}
	for _, id := range []string{first, second} {
		var d obj
		if code := e.do("POST", "/api/v1/decisions/"+id+"/chat-answer", obj{"option": "a"}, &d, session("claude:s1")); code != 200 ||
			d["status"] != "answered" || d["answered_by"] != "chat" || d["dismissed_as"] != nil {
			t.Fatalf("record: %d %v", code, d)
		}
	}
	for _, want := range []string{"decision.dismissed", "/api/v1/decisions/dismiss", "/chat-answer"} {
		if !strings.Contains(e.auditText(), want) {
			t.Errorf("the audit log should have %s", want)
		}
	}
}
