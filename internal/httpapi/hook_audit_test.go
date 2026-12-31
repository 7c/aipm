package httpapi

import (
	"strings"
	"testing"
)

// What the human types and what commands print is none of the server's business. Older aipm
// commands still send it, so the log leaves it out whoever sends it.
func TestTheAuditLogKeepsNoPromptsAndNoOutput(t *testing.T) {
	e := newEnv(t)
	ctx := obj{"user": "o", "host": "mac", "cwd": "/w", "root": "/w"}
	for _, native := range []obj{
		{"hook_event_name": "UserPromptSubmit", "session_id": "s1", "cwd": "/w", "prompt": "private words"},
		{"hook_event_name": "PostToolBatch", "session_id": "s1", "cwd": "/w", "tool_calls": []obj{{"output": "private words"}}, "message": "private words"},
		{"hook_event_name": "Stop", "session_id": "s1", "cwd": "/w", "last_assistant_message": strings.Repeat("private words ", 20_000)}, // larger than the log takes
		{"hook_event_name": "Notification", "session_id": "s1", "cwd": "/w", "message": "Claude needs your permission to use Bash"},
	} {
		if code := e.do("POST", "/api/v1/hooks/claude", obj{"native": native, "ctx": ctx}, nil); code != 200 {
			t.Fatalf("%v: %d", native["hook_event_name"], code)
		}
	}
	// To an address that is only nearly the one for hooks: no less what the human typed.
	for _, nearly := range []string{"/api/v1/hooks/", "/api/v1/Hooks/claude", "/api/v1/hooks", "/api/v1/hooks/claude/"} {
		e.do("POST", nearly, obj{"native": obj{"hook_event_name": "UserPromptSubmit", "session_id": "s1", "cwd": "/w", "prompt": "private words"}, "ctx": ctx}, nil)
	}
	e.do("POST", "/api/v1/hooks/claude", `{"native": {"prompt": "private words"`, nil) // cut off
	recs := e.auditRecords(func(rec obj) bool { return rec["path"] == "/api/v1/hooks/claude" && rec["status"] == 400.0 })
	if strings.Contains(e.auditText(), "private words") {
		t.Error("the audit log has what the human typed or a command printed")
	}
	byEvent := map[string]obj{}
	for _, rec := range recs {
		if req, ok := rec["request"].(obj); ok && rec["path"] == "/api/v1/hooks/claude" {
			byEvent[req["native"].(obj)["hook_event_name"].(string)] = req
		}
	}
	if len(byEvent) != 4 {
		t.Fatalf("every hook call is still in the log: %v", byEvent)
	}
	if got := byEvent["UserPromptSubmit"]; got["native"].(obj)["session_id"] != "s1" || got["ctx"].(obj)["host"] != "mac" || got["left_out"].([]any)[0] != "prompt" {
		t.Errorf("who called, from where, and what was left out: %v", got)
	}
	if got := byEvent["Notification"]["native"].(obj)["message"]; got != "Claude needs your permission to use Bash" {
		t.Errorf("what the agent waits for: %v", got)
	}
}
