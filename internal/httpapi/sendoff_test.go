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
	if code := e.do("GET", "/api/v1/sendoff", nil, nil, session("claude:s1")); code != 403 {
		t.Fatalf("the send-off is about all projects, and an agent stays in its own: %d", code)
	}
	if code := e.do("PATCH", "/api/v1/settings", obj{"cross_project": true}, nil, asHuman); code != 200 {
		t.Fatalf("the human allows work across projects: %d", code)
	}
	if code := e.do("GET", "/api/v1/sendoff", nil, &so, session("claude:s1")); code != 200 {
		t.Fatalf("read the send-off: %d", code)
	}
	rows := so["projects"].([]any)
	if len(rows) != 1 || rows[0].(obj)["outlook"] != "keeps" || rows[0].(obj)["up_next"] != 1.0 {
		t.Fatalf("the project keeps working through what was lined up: %v", rows)
	}
	// What the human said before is theirs, here as in GET /said-before. The list is there, empty.
	if said, ok := so["said_before"].([]any); !ok || len(said) != 0 {
		t.Fatalf("an agent reads what the human said in other projects: %v", so["said_before"])
	}
	if code := e.do("GET", "/api/v1/sendoff", nil, &so, asHuman); code != 200 {
		t.Fatalf("the human reads the send-off: %d", code)
	}
	if said := so["said_before"].([]any); len(said) != 1 || said[0].(obj)["body"] != "Write the release notes" {
		t.Fatalf("the instruction is offered again: %v", said)
	}
}

// What the human said before is theirs: the palette offers it again to them, not to agents.
func TestOnlyTheHumanReadsWhatTheySaidBefore(t *testing.T) {
	e := newEnv(t)
	var reg obj
	if code := e.do("POST", "/api/v1/projects/ensure", obj{"location": "/opt/shop"}, &reg, session("claude:s1")); code != 200 {
		t.Fatalf("register: %d", code)
	}
	handle := reg["project"].(obj)["handle"].(string)
	if code := e.do("POST", "/api/v1/projects/"+handle+"/notes", obj{"body": "Run the tests first"}, nil, asHuman); code != 201 {
		t.Fatalf("a note: %d", code)
	}
	if code := e.do("GET", "/api/v1/said-before?project="+handle, nil, nil, session("claude:s1")); code != 403 {
		t.Fatalf("an agent must not read it, got %d", code)
	}
	var said []obj
	if code := e.do("GET", "/api/v1/said-before?project="+handle, nil, &said, asHuman); code != 200 {
		t.Fatalf("the human reads it: %d", code)
	}
	if len(said) != 1 || said[0]["body"] != "Run the tests first" || said[0]["here"] != 1.0 {
		t.Fatalf("their note, said here once: %v", said)
	}
	if code := e.do("GET", "/api/v1/said-before?project=0xfff", nil, nil, asHuman); code != 404 {
		t.Fatalf("a project that is not there, got %d", code)
	}
}
