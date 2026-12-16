package httpapi

import "testing"

// A standing answer sends answers the human did not type at that moment, so only the human
// may set one: an agent that could would be answering its own questions.
func TestOnlyTheHumanSetsAStandingAnswer(t *testing.T) {
	e := newEnv(t)
	var reg obj
	if code := e.do("POST", "/api/v1/projects/ensure", obj{"location": "/opt/shop"}, &reg, session("claude:s1")); code != 200 {
		t.Fatalf("register: %d", code)
	}
	handle := reg["project"].(obj)["handle"].(string)
	rule := obj{"standing_answer": obj{"enabled": true, "after_minutes": 0}}

	if code := e.do("PATCH", "/api/v1/projects/"+handle, rule, nil, session("claude:s1")); code != 403 {
		t.Fatalf("an agent must not set a standing answer, got %d", code)
	}
	if code := e.do("PATCH", "/api/v1/projects/"+handle, obj{"standing_answer": obj{"enabled": true, "after_minutes": 5000}}, nil, asHuman); code != 400 {
		t.Fatalf("a wait longer than a day is refused, got %d", code)
	}
	var proj obj
	if code := e.do("PATCH", "/api/v1/projects/"+handle, rule, &proj, asHuman); code != 200 || proj["standing_answer"].(obj)["after_minutes"] != 0.0 {
		t.Fatalf("the human sets it: %d %v", code, proj["standing_answer"])
	}

	ask := obj{"question": "Rename the field?", "blocking": false,
		"options": []obj{{"key": "keep", "label": "Keep it", "recommended": true}, {"key": "rename", "label": "Rename it"}}}
	var d obj
	if code := e.do("POST", "/api/v1/projects/"+handle+"/decisions", ask, &d, session("claude:s1")); code != 201 {
		t.Fatalf("ask: %d", code)
	}
	if d["status"] != "answered" || d["answered_by"] != "standing_answer" || d["answer_option"] != "keep" {
		t.Fatalf("the rule answers at once and says so: %v", d)
	}
	var inbox obj
	if code := e.do("GET", "/api/v1/projects/"+handle+"/inbox", nil, &inbox, session("claude:s1")); code != 200 || len(inbox["messages"].([]any)) != 1 {
		t.Fatalf("the agent has the answer waiting: %d %v", code, inbox)
	}
}
