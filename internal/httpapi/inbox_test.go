package httpapi

import (
	"net/http"
	"strings"
	"testing"
)

// An inbox is taken by the project's agents: what is read there counts as delivered, and the
// hooks do not push it again. A browser takes nothing there. The human's page never reads an
// inbox, so a browser that does was led there: by a link in the text of an agent of another
// project, which would take the human's words away from the agents they were written for.
func TestABrowserDoesNotTakeAnInbox(t *testing.T) {
	e := newEnv(t)
	shop, _, _ := twoProjects(e)
	shopAgent := func(r *http.Request) { session("claude:in-shop")(r); home(shop)(r) }
	if code := e.do("POST", "/api/v1/projects/"+shop+"/notes", obj{"body": "Mind the backups before the cutover."}, nil, asHuman); code != 201 {
		t.Fatalf("the human's note: %d", code)
	}
	statusOf := func() string {
		t.Helper()
		var detail struct {
			Messages []struct{ Body, Status string }
		}
		e.do("GET", "/api/v1/projects/"+shop, nil, &detail, asHuman)
		for _, m := range detail.Messages {
			if strings.Contains(m.Body, "Mind the backups") {
				return m.Status
			}
		}
		t.Fatal("the note is gone")
		return ""
	}
	var out struct{ Error struct{ Message string } }
	for name, browser := range map[string][]reqOpt{
		"a link followed from the board":   {asHuman, header("Sec-Fetch-Mode", "navigate"), header("Sec-Fetch-Dest", "document")},
		"a request of a page of the board": {asHuman},
		"with a session's name beside it":  {asHuman, session("claude:in-shop")},
		// A proxy in front of the board that asks for a name and a password: the browser sends
		// them with every request. They name nobody to AIPM.
		"with the login of a proxy in front": {asHuman, header("Authorization", "Basic dXNlcjpwYXNz")},
		"with a token that is none":          {asHuman, header("Authorization", "Bearer no-such-token")},
	} {
		if code := e.do("GET", "/api/v1/projects/"+shop+"/inbox", nil, &out, browser...); code != 403 || !strings.Contains(out.Error.Message, "agents") {
			t.Errorf("%s: %d %q", name, code, out.Error.Message)
		}
		if got := statusOf(); got != "queued" {
			t.Fatalf("%s: the note is %s", name, got)
		}
	}
	// A browser is led to the board by another of its names (localhost for 127.0.0.1): to the
	// board that is another site, so the browser is no page of it and counts as an agent. It
	// says itself that it is a browser, and takes nothing, also where agents may read the
	// inboxes of other projects.
	if code := e.do("PATCH", "/api/v1/settings", obj{"cross_project": true}, nil, asHuman); code != 200 {
		t.Fatalf("work across projects: %d", code)
	}
	mozilla := header("User-Agent", "Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0")
	for name, browser := range map[string][]reqOpt{
		"a link followed from another site":        {raw, header("Sec-Fetch-Site", "cross-site"), header("Sec-Fetch-Mode", "navigate"), header("Sec-Fetch-Dest", "document")},
		"a picture fetched from another site":      {raw, header("Sec-Fetch-Site", "cross-site"), header("Sec-Fetch-Mode", "no-cors"), header("Sec-Fetch-Dest", "image")},
		"an address typed in":                      {raw, header("Sec-Fetch-Site", "none")},
		"a browser that says nothing but its name": {raw, mozilla},
		"a browser with an agent's token":          {raw, mozilla, home(shop), session("claude:in-shop")},
	} {
		out.Error.Message = ""
		if code := e.do("GET", "/api/v1/projects/"+shop+"/inbox", nil, &out, browser...); code != 403 || !strings.Contains(out.Error.Message, "A browser takes nothing") {
			t.Errorf("%s: %d %q", name, code, out.Error.Message)
		}
		if got := statusOf(); got != "queued" {
			t.Fatalf("%s: the note is %s", name, got)
		}
	}
	// The project's agent takes it, as before.
	var inbox struct{ Messages []struct{ Text string } }
	if code := e.do("GET", "/api/v1/projects/"+shop+"/inbox", nil, &inbox, shopAgent); code != 200 || len(inbox.Messages) != 1 || !strings.Contains(inbox.Messages[0].Text, "Mind the backups") {
		t.Fatalf("the shop's agent: %d %+v", code, inbox)
	}
	if got := statusOf(); got != "delivered" {
		t.Errorf("after the agent took it, the note is %s", got)
	}
}

// Where the server asks for credentials, the browser is the human by its cookie: it takes
// nothing either. The command on the board's own machine has the admin token and no cookie: it
// reads the inbox for the agent it runs in.
func TestASignedInBrowserDoesNotTakeAnInbox(t *testing.T) {
	e := remoteEnv(t)
	var made struct{ Project struct{ Handle string } }
	if code := e.do("POST", "/api/v1/projects/ensure", obj{"location": "root@box:/opt/shop"}, &made, bearer(e.token)); code != 200 && code != 201 {
		t.Fatalf("a project: %d", code)
	}
	shop := made.Project.Handle
	res, _ := e.send("POST", "/api/v1/login", obj{"token": e.token})
	signedIn := cookie(cookieFrom(res))
	if code := e.do("POST", "/api/v1/projects/"+shop+"/notes", obj{"body": "Mind the backups before the cutover."}, nil, signedIn); code != 201 {
		t.Fatalf("the human's note: %d", code)
	}
	if code := e.do("GET", "/api/v1/projects/"+shop+"/inbox", nil, nil, signedIn); code != 403 {
		t.Errorf("the signed-in browser: %d", code)
	}
	// Signed in, and with a login beside it that is not AIPM's: the cookie names the human.
	for name, beside := range map[string]reqOpt{"the login of a proxy in front": header("Authorization", "Basic dXNlcjpwYXNz"), "a token that is none": bearer("no-such-token")} {
		if code := e.do("GET", "/api/v1/projects/"+shop+"/inbox", nil, nil, signedIn, beside); code != 403 {
			t.Errorf("the signed-in browser with %s: %d", name, code)
		}
	}
	// And a browser that holds the admin token itself, as no page of the board does.
	if code := e.do("GET", "/api/v1/projects/"+shop+"/inbox", nil, nil, bearer(e.token), header("Sec-Fetch-Site", "same-origin")); code != 403 {
		t.Errorf("a browser with the admin token: %d", code)
	}
	var inbox struct{ Messages []struct{ Text string } }
	if code := e.do("GET", "/api/v1/projects/"+shop+"/inbox", nil, &inbox, bearer(e.token), session("claude:in-shop")); code != 200 || len(inbox.Messages) != 1 {
		t.Errorf("the command with the admin token: %d %+v", code, inbox)
	}
}
