package httpapi

import (
	"context"
	"testing"
)

// Agents may give a project a better name. Everything else about it stays the human's.
func TestAgentsRenameAProjectAndChangeNothingElse(t *testing.T) {
	e := remoteEnv(t)
	made, err := e.svc.CreateAgentToken(context.Background(), "laptop")
	if err != nil {
		t.Fatal(err)
	}
	agent := bearer(*made.Token)
	var reg obj
	if code := e.do("POST", "/api/v1/projects/ensure", obj{"location": "/opt/shop", "name": "Desk"}, &reg, agent, session("claude:s1")); code != 200 {
		t.Fatalf("register: %d", code)
	}
	at := "/api/v1/projects/" + reg["project"].(obj)["handle"].(string)

	var proj obj
	if code := e.do("POST", at+"/rename", obj{"name": "Shop"}, &proj, agent, session("claude:s1")); code != 200 || proj["name"] != "Shop" {
		t.Fatalf("an agent renames: %d %v", code, proj)
	}
	if code := e.do("POST", at+"/rename", obj{"name": " "}, nil, agent); code != 400 {
		t.Errorf("an empty name: %d", code)
	}
	if code := e.do("POST", at+"/rename", obj{"name": "Mine"}, nil); code != 401 {
		t.Errorf("without credentials: %d", code)
	}
	for _, body := range []obj{{"name": "Shop"}, {"archived": true}, {"theme": "ocean"}, {"standing_answer": obj{"enabled": true}}} {
		if code := e.do("PATCH", at, body, nil, agent); code != 403 {
			t.Errorf("PATCH %v is the human's: %d", body, code)
		}
	}
}
