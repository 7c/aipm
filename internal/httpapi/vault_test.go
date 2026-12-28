package httpapi

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/vaultapi/vaultsite"
)

func TestAskingTheVaultThroughAIPM(t *testing.T) {
	e := newEnv(t)
	site := vaultsite.New(t)
	site.Offer("Statistics", "Look at the numbers", 24)
	shop, blog, _ := twoProjects(e)
	at := "/api/v1/projects/" + shop + "/vault"

	var refused gen.Error
	connect := gen.VaultConnect{Address: site.URL, Key: site.Key}
	if code := e.do("PUT", "/api/v1/vault", connect, &refused); code != 403 {
		t.Fatalf("only the human connects a vault: %d", code)
	}
	if code := e.do("POST", at+"/asks", gen.VaultAskCreate{Package: "x", Hours: 1, Reason: "x", Recipient: "x"}, &refused); code != 409 || refused.Error.Code != "no_vault" {
		t.Fatalf("%d %+v", code, refused)
	}
	var link gen.VaultLink
	if code := e.do("PUT", "/api/v1/vault", connect, &link, asHuman); code != 200 || !link.Connected {
		t.Fatalf("%d %+v", code, link)
	}
	if code := e.do("GET", "/api/v1/vault", nil, &link, home(shop)); code != 200 || *link.State != gen.VaultOpen {
		t.Fatalf("%d %+v", code, link)
	}
	if code := e.do("DELETE", "/api/v1/vault", nil, nil); code != 403 {
		t.Fatalf("only the human disconnects it: %d", code)
	}

	var pv gen.ProjectVault
	if code := e.do("GET", at, nil, &pv, home(shop)); code != 200 || len(pv.Packages) != 1 {
		t.Fatalf("%d %+v", code, pv)
	}
	var a gen.VaultAsk
	body := gen.VaultAskCreate{Package: pv.Packages[0].Slug, Hours: 2, Reason: "Compare November", Recipient: "AQIDBAUGBwgJCgsMDQ4PEBESExQVFhcYGRobHB0eHyA"}
	if code := e.do("POST", at+"/asks", body, &a, home(shop), session("claude:abc")); code != 201 || a.Code != "V1" || a.Session == nil {
		t.Fatalf("%d %+v", code, a)
	}
	var o gen.Overview
	if e.do("GET", "/api/v1/overview", nil, &o, asHuman); len(o.VaultAsks) != 1 {
		t.Fatalf("the human sees that it waits: %+v", o.VaultAsks)
	}
	access := site.Approve(a.Id)
	site.MakeByHand(access, vaultgen.Values{"password": "by-hand-1"})
	var login gen.VaultSealedLogin
	if code := e.do("GET", at+"/asks/V1/login", nil, &login, home(shop)); code != 200 || login.Sealed == "" {
		t.Fatalf("%d %+v", code, login)
	}
	if code := e.do("GET", "/api/v1/projects/"+blog+"/vault/asks/"+a.Id+"/login", nil, &refused, home(blog)); code != 404 {
		t.Fatalf("another project gets nothing of it: %d", code)
	}
	if code := e.do("POST", at+"/asks/V1/end", nil, &a, home(shop)); code != 200 || a.Status != gen.AskEnding {
		t.Fatalf("%d %+v", code, a)
	}
	if code := e.do("DELETE", "/api/v1/vault", nil, &link, asHuman); code != 200 || link.Connected {
		t.Fatalf("%d %+v", code, link)
	}

	// The requests are in the log, the key and the login are not.
	logs, _ := filepath.Glob(filepath.Join(e.logs, "*"))
	text := ""
	for _, f := range logs {
		raw, _ := os.ReadFile(f)
		text += string(raw)
	}
	for _, part := range []string{`"/api/v1/vault"`, "/vault/asks/V1/login", "Compare November", "vault.asked"} {
		if !strings.Contains(text, part) {
			t.Errorf("%s is not in the audit log", part)
		}
	}
	for _, secret := range []string{site.Key, login.Sealed} {
		if strings.Contains(text, secret) {
			t.Errorf("a secret is in the audit log")
		}
	}
}
