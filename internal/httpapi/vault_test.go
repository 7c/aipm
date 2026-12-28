package httpapi

import (
	"net/http"
	"net/http/httptest"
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
	if code := e.do("POST", at+"/asks", gen.VaultAskCreate{Package: "x", Hours: 1, Reason: "x", Recipient: "x"}, &refused, home(shop)); code != 409 || refused.Error.Code != "no_vault" {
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
	text := e.logText()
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

func (e *testEnv) logText() string {
	logs, _ := filepath.Glob(filepath.Join(e.logs, "*"))
	text := ""
	for _, f := range logs {
		raw, _ := os.ReadFile(f)
		text += string(raw)
	}
	return text
}

// An older command does not say where it works, and none of them knows the vault. So here nobody is
// taken for one.
func TestAskingTheVaultNeedsAProjectOfOnesOwn(t *testing.T) {
	e := newEnvWith(t, func(o *Options) { o.Auth = true })
	admin, site := bearer(e.token), vaultsite.New(t)
	site.Offer("Statistics", "Look at the numbers", 24)
	var shop struct{ Project struct{ Handle string } }
	e.do("POST", "/api/v1/projects/ensure", obj{"location": "ann@build1:/srv/shop"}, &shop, admin)
	if code := e.do("PUT", "/api/v1/vault", gen.VaultConnect{Address: site.URL, Key: site.Key}, nil, admin); code != 200 {
		t.Fatal(code)
	}
	var tok struct{ Token string }
	e.do("POST", "/api/v1/tokens", obj{"name": "oldmac"}, &tok, admin)
	at := "/api/v1/projects/" + shop.Project.Handle + "/vault"
	body := gen.VaultAskCreate{Package: "look-at-the-numbers", Hours: 2, Reason: "Compare November", Recipient: "AQIDBAUGBwgJCgsMDQ4PEBESExQVFhcYGRobHB0eHyA"}
	older := header("X-AIPM-Via", "cli")
	var refused gen.Error
	for _, call := range [][2]string{{"GET", at}, {"POST", at + "/asks"}, {"GET", at + "/asks/V1/login"}, {"POST", at + "/asks/V1/end"}} {
		if code := e.do(call[0], call[1], body, &refused, bearer(tok.Token), older); code != 403 || refused.Error.Code != "home_unknown" {
			t.Errorf("%s %s: %d %+v", call[0], call[1], code, refused)
		}
	}
	var a gen.VaultAsk
	if code := e.do("POST", at+"/asks", body, &a, bearer(tok.Token), older, home(shop.Project.Handle)); code != 201 || a.AskedFrom == nil || *a.AskedFrom != "oldmac" {
		t.Errorf("the human sees which machine asks: %d %+v", code, a)
	}
}

func TestNoKeyOfAVaultReachesTheLog(t *testing.T) {
	e := newEnv(t)
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		_, _ = w.Write([]byte(`{"error":{"code":"x","message":"bad header ` + r.Header.Get("Authorization") + `"}}`))
	}))
	defer echo.Close()
	for path, body := range map[string]any{
		"/api/v1/vault/":        obj{"address": "https://vault.example.com", "key": "aipm_vault_SECRET"},
		"/api/v1/vaults":        obj{"address": "https://vault.example.com", "key": "aipm_vault_SECRET"},
		"/api/v1/vault/connect": obj{"address": "https://vault.example.com", "key": "aipm_vault_SECRET"},
		"/api/v1/vault":         obj{"address": echo.URL, "key": "aipm_vault_SECRET"},
		"/api/v1/vault?x=1":     obj{"address": 5, "key": "aipm_vault_SECRET"},
	} {
		if code := e.do("PUT", path, body, nil, asHuman); code < 400 {
			t.Errorf("%s: %d", path, code)
		}
	}
	if strings.Contains(e.logText(), "SECRET") {
		t.Error("a key is in the audit log")
	}
}
