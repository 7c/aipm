package httpapi

import (
	"net/http"
	"strings"
	"testing"
)

// someFeedback is a feedback that fits: a bug in a tool that a project uses.
func someFeedback() obj {
	return obj{
		"title": "The install command says done although nothing was written", "kind": "bug", "about": "tool", "name": "plugkit", "impact": "slowing",
		"benefit": "Every agent that installs a plugin with this tool meets it, so each one loses the same ten minutes.",
		"body":    "## What happened\n\n`plugkit install` printed **done** and left the folder empty.\n\n## Expected\n\nAn error, or the files.",
	}
}

// Agents hand feedback in and read and change what their own project handed in; the whole list
// and how a feedback stands are the human's. Over the API as in the rules.
func TestAgentsReadAndChangeOnlyTheFeedbackOfTheirProject(t *testing.T) {
	e := newEnv(t)
	var ens obj
	e.do("POST", "/api/v1/projects/ensure", obj{"location": "/opt/shop"}, &ens, session("claude:in-shop"))
	shop := ens["project"].(obj)["handle"].(string)
	e.do("POST", "/api/v1/projects/ensure", obj{"location": "/opt/blog"}, &ens, session("claude:in-blog"))
	blog := ens["project"].(obj)["handle"].(string)
	shopAgent := func(r *http.Request) { session("claude:in-shop")(r); home(shop)(r) }
	blogAgent := func(r *http.Request) { session("claude:in-blog")(r); home(blog)(r) }
	message := func(out obj) string { return out["error"].(obj)["message"].(string) }

	var given obj
	if code := e.do("POST", "/api/v1/projects/"+shop+"/feedback", someFeedback(), &given, shopAgent); code != 201 || given["code"] != "F1" || given["state"] != "open" || given["reported_by"] != "claude:in-shop" {
		t.Fatalf("handing in: %d %v", code, given)
	}
	if _, told := given["seen_at"]; told || given["waits_on"] != nil {
		t.Fatalf("an agent is not told whether the human looked, nor that it is new to them: %v", given)
	}
	var out obj
	if code := e.do("POST", "/api/v1/projects/"+shop+"/feedback", someFeedback(), &out, shopAgent); code != 409 || !strings.Contains(message(out), "F1") {
		t.Fatalf("the same again: %d %v", code, out)
	}
	short := someFeedback()
	delete(short, "benefit")
	short["kind"] = "rant"
	out = obj{}
	if code := e.do("POST", "/api/v1/projects/"+shop+"/feedback", short, &out, shopAgent); code != 400 || out["error"].(obj)["code"] != "not_in_format" ||
		!strings.Contains(message(out), `"rant" is no kind of feedback`) || !strings.Contains(message(out), "it does not say what it gives") {
		t.Fatalf("one that says too little: %d %v", code, out)
	}
	if code := e.do("POST", "/api/v1/projects/"+shop+"/feedback", someFeedback(), nil, blogAgent); code != 403 {
		t.Fatalf("handing in for another project: %d", code)
	}
	theirs := someFeedback()
	theirs["title"] = "The status page of the queue says nothing of its backlog"
	if code := e.do("POST", "/api/v1/projects/"+blog+"/feedback", theirs, &out, blogAgent); code != 201 || out["code"] != "F2" {
		t.Fatalf("the blog hands in its own: %d %v", code, out)
	}

	// Each project reads its own.
	var list []obj
	if code := e.do("GET", "/api/v1/projects/"+shop+"/feedback", nil, &list, shopAgent); code != 200 || len(list) != 1 || list[0]["code"] != "F1" {
		t.Fatalf("the shop's list: %d %v", code, list)
	}
	if code := e.do("GET", "/api/v1/projects/"+shop+"/feedback", nil, nil, blogAgent); code != 403 {
		t.Fatalf("the blog reads the shop's list: %d", code)
	}
	var one obj
	if code := e.do("GET", "/api/v1/projects/"+shop+"/feedback/F1", nil, &one, shopAgent); code != 200 || one["title"] != someFeedback()["title"] {
		t.Fatalf("one of its own: %d %v", code, one)
	}
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"GET", "/feedback/F2", nil},
		{"PATCH", "/feedback/F2", obj{"title": "Taken over by somebody else"}},
		{"DELETE", "/feedback/F2", nil},
		{"POST", "/feedback/F2/replies", obj{"text": "It shows on every run."}},
		// Words where the code belongs are not a code.
		{"GET", "/feedback/The%20install%20command", nil},
	} {
		out = obj{}
		if code := e.do(c.method, "/api/v1/projects/"+shop+c.path, c.body, &out, shopAgent); code != 404 || strings.Contains(message(out), "queue") {
			t.Errorf("%s %s of another project through its own: %d %v", c.method, c.path, code, out)
		}
		if code := e.do(c.method, "/api/v1/projects/"+blog+c.path, c.body, nil, shopAgent); code != 403 {
			t.Errorf("%s %s in another project: %d", c.method, c.path, code)
		}
	}

	// The whole list, how a feedback stands, and the human's words are the human's.
	for _, agent := range []reqOpt{shopAgent, blogAgent} {
		for _, c := range []struct {
			method, path string
			body         any
		}{
			{"GET", "/api/v1/feedback", nil},
			{"GET", "/api/v1/feedback/F1", nil},
			{"PATCH", "/api/v1/feedback/F1", obj{"state": "done"}},
			{"PATCH", "/api/v1/feedback/F1", obj{"seen": true}},
			{"POST", "/api/v1/feedback/F1/words", obj{"text": "I am the human."}},
			{"DELETE", "/api/v1/feedback/F1", nil},
		} {
			if code := e.do(c.method, c.path, c.body, nil, agent); code != 403 {
				t.Errorf("%s %s by an agent: %d", c.method, c.path, code)
			}
		}
	}
	list = nil
	if code := e.do("GET", "/api/v1/feedback", nil, &list, asHuman); code != 200 || len(list) != 2 || list[0]["code"] != "F2" || list[1]["code"] != "F1" || list[1]["project_handle"] != shop {
		t.Fatalf("the human's list: %d %v", code, list)
	}

	// The count is in the overview for the human and for nobody else, also not for an agent
	// that may work across projects.
	var overview obj
	if code := e.do("GET", "/api/v1/overview", nil, &overview, asHuman); code != 200 || overview["feedback_new"] != float64(2) {
		t.Fatalf("the human's overview: %d %v", code, overview["feedback_new"])
	}
	e.do("PATCH", "/api/v1/settings", obj{"cross_project": true}, nil, asHuman)
	overview = obj{}
	if code := e.do("GET", "/api/v1/overview", nil, &overview, shopAgent); code != 200 || overview["feedback_new"] != nil {
		t.Fatalf("an agent gets no count: %d %v", code, overview["feedback_new"])
	}
	if code := e.do("GET", "/api/v1/feedback", nil, nil, shopAgent); code != 403 {
		t.Fatalf("and still not the whole list: %d", code)
	}
	e.do("PATCH", "/api/v1/settings", obj{"cross_project": false}, nil, asHuman)

	// The human asks, the project's agents get the question, one replies on the code.
	var asked obj
	if code := e.do("POST", "/api/v1/feedback/F1/words", obj{"text": "Which version was it?", "ask": true}, &asked, asHuman); code != 201 || asked["waits_on"] != "agent" || len(asked["words"].([]any)) != 1 {
		t.Fatalf("a question: %d %v", code, asked)
	}
	var inbox struct {
		Messages []struct{ Id, Text, Kind string }
	}
	if code := e.do("GET", "/api/v1/projects/"+shop+"/inbox", nil, &inbox, shopAgent); code != 200 || len(inbox.Messages) != 1 || inbox.Messages[0].Kind != "feedback" ||
		!strings.Contains(inbox.Messages[0].Text, "Which version was it?") || !strings.Contains(inbox.Messages[0].Text, "(F1)") {
		t.Fatalf("the question in the shop's inbox: %d %+v", code, inbox)
	}
	var replied obj
	if code := e.do("POST", "/api/v1/projects/"+shop+"/feedback/F1/replies", obj{"text": "It was 3.2.0."}, &replied, shopAgent); code != 201 || replied["waits_on"] != nil || len(replied["words"].([]any)) != 2 {
		t.Fatalf("the reply: %d %v", code, replied)
	}
	// That it is new to the human is told to the human.
	var asTheHuman obj
	if code := e.do("GET", "/api/v1/feedback/F1", nil, &asTheHuman, asHuman); code != 200 || asTheHuman["waits_on"] != "human" {
		t.Fatalf("the reply as the human reads it: %d %v", code, asTheHuman["waits_on"])
	}
	var changed obj
	if code := e.do("PATCH", "/api/v1/projects/"+shop+"/feedback/F1", obj{"version": "3.2.0", "labels": []string{"Install"}}, &changed, shopAgent); code != 200 || changed["version"] != "3.2.0" || changed["labels"].([]any)[0] != "install" {
		t.Fatalf("a change: %d %v", code, changed)
	}
	if code := e.do("PATCH", "/api/v1/projects/"+shop+"/feedback/F1", obj{"benefit": "Good."}, &out, shopAgent); code != 400 || out["error"].(obj)["code"] != "not_in_format" {
		t.Fatalf("a change that does not fit: %d %v", code, out)
	}

	// The human says how it stands; what they closed is their record.
	var stands obj
	if code := e.do("PATCH", "/api/v1/feedback/F1", obj{"state": "declined", "note": "Its maker drops the command."}, &stands, asHuman); code != 200 || stands["state"] != "declined" || stands["state_note"] != "Its maker drops the command." || stands["seen_at"] == nil {
		t.Fatalf("declined: %d %v", code, stands)
	}
	if code := e.do("DELETE", "/api/v1/projects/"+shop+"/feedback/F1", nil, nil, shopAgent); code != 409 {
		t.Fatalf("withdrawing what the human closed: %d", code)
	}
	if code := e.do("PATCH", "/api/v1/feedback/F1", obj{"state": "withdrawn"}, nil, asHuman); code != 400 {
		t.Fatalf("the human withdrawing for an agent: %d", code)
	}
	// An agent withdraws its own: gone for the project, still there for the human.
	if code := e.do("DELETE", "/api/v1/projects/"+blog+"/feedback/F2", nil, nil, blogAgent); code != 204 {
		t.Fatalf("withdrawing: %d", code)
	}
	list = nil
	if code := e.do("GET", "/api/v1/projects/"+blog+"/feedback", nil, &list, blogAgent); code != 200 || len(list) != 0 {
		t.Fatalf("the blog's list afterwards: %d %v", code, list)
	}
	if code := e.do("GET", "/api/v1/feedback/F2", nil, &one, asHuman); code != 200 || one["state"] != "withdrawn" {
		t.Fatalf("the human still has it: %d %v", code, one)
	}
	if code := e.do("DELETE", "/api/v1/feedback/F2", nil, nil, asHuman); code != 204 {
		t.Fatalf("removing it for good: %d", code)
	}
	if code := e.do("GET", "/api/v1/feedback/F2", nil, nil, asHuman); code != 404 {
		t.Fatalf("it is gone: %d", code)
	}
	// A token for the Security list reaches none of it.
	var token obj
	if code := e.do("POST", "/api/v1/security-tokens", obj{"name": "Checker", "scopes": []string{"read", "write"}}, &token, asHuman); code != 201 {
		t.Fatalf("a token for the Security list: %d %v", code, token)
	}
	withToken := func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+token["token"].(string)) }
	for _, path := range []string{"/api/v1/feedback", "/api/v1/feedback/F1", "/api/v1/projects/" + shop + "/feedback"} {
		if code := e.do("GET", path, nil, nil, withToken); code != 403 {
			t.Errorf("GET %s with a token for the Security list: %d", path, code)
		}
	}
}
