package core

import (
	"strings"
	"testing"
	"time"
)

func TestAgentTokens(t *testing.T) {
	s, _ := newTestService(t)

	if _, err := s.CreateAgentToken(ctx, "   "); err == nil {
		t.Fatal("a token without a name must be refused")
	}
	made, err := s.CreateAgentToken(ctx, "  build1 claude ")
	if err != nil {
		t.Fatal(err)
	}
	if made.Name != "build1 claude" || made.Token == nil || !strings.HasPrefix(*made.Token, "aipm_") || len(*made.Token) < 40 {
		t.Fatalf("created token: %+v", made)
	}
	value := *made.Token

	// The value is shown once: listing never returns it, and it is not stored as is.
	list, err := s.ListAgentTokens(ctx)
	if err != nil || len(list) != 1 || list[0].Id != made.Id || list[0].Token != nil || list[0].LastUsedAt != nil {
		t.Fatalf("list: %+v %v", list, err)
	}
	var stored string
	if err := s.db.QueryRow(`SELECT hash FROM agent_tokens WHERE id = ?`, made.Id).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored == value || strings.Contains(stored, value) {
		t.Fatal("the token value itself is stored")
	}

	if name, ok := s.AgentTokenName(ctx, value); !ok || name != "build1 claude" {
		t.Fatalf("valid token not recognised: %q %v", name, ok)
	}
	for _, bad := range []string{"", "aipm_", value + "x", "aipm_" + strings.Repeat("0", 40)} {
		if _, ok := s.AgentTokenName(ctx, bad); ok {
			t.Fatalf("token %q must not be accepted", bad)
		}
	}
	list, _ = s.ListAgentTokens(ctx)
	if list[0].LastUsedAt == nil {
		t.Fatal("using a token must record when it was last used")
	}

	second, _ := s.CreateAgentToken(ctx, "laptop codex")
	if *second.Token == value {
		t.Fatal("two tokens have the same value")
	}
	if err := s.RevokeAgentToken(ctx, made.Id); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.AgentTokenName(ctx, value); ok {
		t.Fatal("a revoked token is still accepted")
	}
	if _, ok := s.AgentTokenName(ctx, *second.Token); !ok {
		t.Fatal("revoking one token broke another")
	}
	if err := s.RevokeAgentToken(ctx, made.Id); err == nil {
		t.Fatal("revoking an unknown token must fail")
	}

	// Creating and revoking are recorded as events, without the value.
	events, _ := s.ListEvents(ctx, "", 0, 50)
	kinds := ""
	for _, ev := range events {
		kinds += ev.Type + " "
		if strings.Contains(ev.Summary, value) {
			t.Fatal("an event leaks the token value")
		}
	}
	if !strings.Contains(kinds, "token.created") || !strings.Contains(kinds, "token.revoked") {
		t.Fatalf("events: %s", kinds)
	}
}

func TestHumanSessions(t *testing.T) {
	s, clock := newTestService(t)
	const admin = "the-admin-token-in-force"

	value, expires, err := s.NewHumanSession(ctx, admin, Browser{})
	if err != nil || len(value) < 32 {
		t.Fatalf("new session: %q %v", value, err)
	}
	if d := expires.Sub(clock.now()); d < 29*24*time.Hour || d > 31*24*time.Hour {
		t.Fatalf("a session should last about 30 days, got %s", d)
	}
	var stored string
	if err := s.db.QueryRow(`SELECT hash FROM human_sessions`).Scan(&stored); err != nil || stored == value {
		t.Fatalf("the session value itself is stored: %v", err)
	}
	if !s.HumanSessionValid(ctx, admin, value) {
		t.Fatal("fresh session not valid")
	}
	if s.HumanSessionValid(ctx, admin, "") || s.HumanSessionValid(ctx, admin, value+"0") {
		t.Fatal("an unknown session is accepted")
	}
	// A sign-in belongs to the admin token it was made with.
	if s.HumanSessionValid(ctx, "a-new-admin-token", value) || s.HumanSessionValid(ctx, "", value) {
		t.Fatal("a session outlives the admin token it was signed in with")
	}
	if _, _, err := s.NewHumanSession(ctx, "", Browser{}); err == nil {
		t.Fatal("a browser was signed in without an admin token")
	}

	other, _, _ := s.NewHumanSession(ctx, admin, Browser{})
	if err := s.EndHumanSession(ctx, admin, value); err != nil {
		t.Fatal(err)
	}
	if s.HumanSessionValid(ctx, admin, value) {
		t.Fatal("a signed-out session is still valid")
	}
	if !s.HumanSessionValid(ctx, admin, other) {
		t.Fatal("signing out one browser signed out another")
	}

	clock.advance(31 * 24 * time.Hour)
	if s.HumanSessionValid(ctx, admin, other) {
		t.Fatal("an expired session is still valid")
	}
	// Expired sessions are cleared away when the next one is made.
	if _, _, err := s.NewHumanSession(ctx, admin, Browser{}); err != nil {
		t.Fatal(err)
	}
	var n int
	s.db.QueryRow(`SELECT COUNT(*) FROM human_sessions`).Scan(&n)
	if n != 1 {
		t.Fatalf("expired sessions left behind: %d rows", n)
	}
}
