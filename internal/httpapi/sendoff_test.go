package httpapi

import "testing"

// A send-off puts words into agent sessions, so only the human sends one; agents may read
// the outlook like every other view of the board.
func TestOnlyTheHumanSendsOff(t *testing.T) {
	e := newEnv(t)
	var reg obj
	if code := e.do("POST", "/api/v1/projects/ensure", obj{"location": "/opt/shop"}, &reg, session("claude:s1")); code != 200 {
		t.Fatalf("register: %d", code)
	}
	handle := reg["project"].(obj)["handle"].(string)
	send := obj{"body": "Write the release notes", "projects": []string{handle}}

	if code := e.do("POST", "/api/v1/sendoff", send, nil, session("claude:s1")); code != 403 {
		t.Fatalf("an agent must not send off, got %d", code)
	}
	if code := e.do("POST", "/api/v1/sendoff", obj{"body": "Write the release notes", "projects": []string{}}, nil, asHuman); code != 400 {
		t.Fatalf("a send-off without projects is refused, got %d", code)
	}
	var res obj
	if code := e.do("POST", "/api/v1/sendoff", send, &res, asHuman); code != 201 {
		t.Fatalf("the human sends off: %d %v", code, res)
	}
	lines := res["lines"].([]any)
	if len(lines) != 1 || lines[0].(obj)["handle"] != handle || lines[0].(obj)["handover"].(obj)["delivery"] != "turn_end" {
		t.Fatalf("one line for the project: %v", res)
	}

	var so obj
	if code := e.do("GET", "/api/v1/sendoff", nil, &so, session("claude:s1")); code != 200 {
		t.Fatalf("read the send-off: %d", code)
	}
	rows, said := so["projects"].([]any), so["said_before"].([]any)
	if len(rows) != 1 || rows[0].(obj)["outlook"] != "keeps" || rows[0].(obj)["up_next"] != 1.0 {
		t.Fatalf("the project keeps working through what was lined up: %v", rows)
	}
	if len(said) != 1 || said[0].(obj)["body"] != "Write the release notes" {
		t.Fatalf("the instruction is offered again: %v", said)
	}
}
