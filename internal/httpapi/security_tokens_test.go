package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// from says which address a request comes from, as a proxy on the server's own machine says it.
func from(address string) reqOpt {
	return func(r *http.Request) { r.Header.Set("X-Forwarded-For", address) }
}

// A token for the Security list over the API: the human makes it and sees it again, its holder
// reaches that list as its scopes allow and nothing else on the board, and its value is in no log.
func TestATokenForTheSecurityListOverREST(t *testing.T) {
	for name, remote := range map[string]bool{"a server that asks for no credentials": false, "a server that asks for credentials": true} {
		t.Run(name, func(t *testing.T) {
			e, human := newEnv(t), reqOpt(asHuman)
			if remote {
				e, human = remoteEnv(t), bearer("secret-token")
			}
			var ens obj
			if code := e.do("POST", "/api/v1/projects/ensure", obj{"location": "/opt/shop"}, &ens, human); code >= 300 {
				t.Fatalf("a project: %d %v", code, ens)
			}
			shop := ens["project"].(obj)["handle"].(string)
			// The human reports for the test: a finding is a finding whoever wrote it.
			if code := e.do("POST", "/api/v1/projects/"+shop+"/security", aReport(), nil, human, home(shop)); code != 201 {
				t.Fatalf("a finding: %d", code)
			}
			if code := e.do("POST", "/api/v1/security/S1/notes", obj{"text": "Told the maintainers by mail, wombat."}, nil, human); code != 201 {
				t.Fatalf("a note: %d", code)
			}

			// The human makes a token, and gets its value and what to hand to its holder.
			var made obj
			if code := e.do("POST", "/api/v1/security-tokens", obj{"name": "The checker", "scopes": []string{"read", "write"}}, &made, human); code != 201 {
				t.Fatalf("a token: %d %v", code, made)
			}
			token, id := made["token"].(string), made["id"].(string)
			if !strings.HasPrefix(token, "aipmsec_") || made["state"] != "usable" || made["enabled"] != true {
				t.Fatalf("the token: %v", made)
			}
			prompt := made["prompt"].(string)
			for _, want := range []string{"Token: " + token, "Board: " + e.srv.URL + "\n", e.srv.URL + "/api/openapi.yaml", "GET " + e.srv.URL + "/api/v1/security\n", "POST " + e.srv.URL + "/api/v1/security/S12/comments"} {
				if !strings.Contains(prompt, want) {
					t.Errorf("the prompt does not say %q:\n%s", want, prompt)
				}
			}
			// It can be seen again.
			var list []obj
			if code := e.do("GET", "/api/v1/security-tokens", nil, &list, human); code != 200 || len(list) != 1 || list[0]["token"] != token || list[0]["prompt"] != prompt {
				t.Fatalf("the tokens again: %d %v", code, list)
			}
			holder := bearer(token)

			// Who it is, and what it reaches.
			var me obj
			if code := e.do("GET", "/api/v1/me", nil, &me, holder); code != 200 || me["role"] != "security" || me["name"] != "The checker" || len(me["scopes"].([]any)) != 2 {
				t.Fatalf("who the holder is: %d %v", code, me)
			}
			var findings []obj
			if code := e.do("GET", "/api/v1/security", nil, &findings, holder); code != 200 || len(findings) != 1 || findings[0]["code"] != "S1" {
				t.Fatalf("the list with a token: %d %v", code, findings)
			}
			if raw, _ := json.Marshal(findings); strings.Contains(string(raw), "wombat") || strings.Contains(string(raw), shop) {
				t.Errorf("a token reads what is the human's alone: %s", raw)
			}
			var one obj
			if code := e.do("GET", "/api/v1/security/S1", nil, &one, holder); code != 200 || one["name"] != "tarsplit" || len(one["words"].([]any)) != 0 {
				t.Fatalf("one finding with a token: %d %v", code, one)
			}
			var receipt obj
			if code := e.do("POST", "/api/v1/security/S1/comments", obj{"text": "Confirmed with 2.4.1: the archive writes to /tmp, quokka."}, &receipt, holder); code != 201 || receipt["code"] != "S1" {
				t.Fatalf("a comment with a token: %d %v", code, receipt)
			}
			var whole obj
			if code := e.do("GET", "/api/v1/security/S1", nil, &whole, human); code != 200 || len(whole["words"].([]any)) != 2 || whole["waits_on"] != "human" {
				t.Fatalf("the finding for the human after it: %d %v", code, whole)
			}
			if last := whole["words"].([]any)[1].(obj); last["by"] != "token:The checker" || last["kind"] != "answer" || last["human"] != false {
				t.Errorf("what the token wrote, under its name: %v", last)
			}
			// The contract is open to it, as to everybody.
			if code := e.do("GET", "/api/openapi.yaml", nil, nil, holder); code != 200 {
				t.Errorf("the contract with a token: %d", code)
			}

			// Nothing else on the board answers to it: no project, no tools, no stream, none of what
			// is the human's to do with a finding, and not the tokens themselves.
			for _, call := range [][2]string{
				{"GET", "/api/v1/overview"}, {"GET", "/api/v1/projects"}, {"GET", "/api/v1/projects/" + shop}, {"GET", "/api/v1/projects/" + shop + "/todos"},
				{"GET", "/api/v1/events"}, {"GET", "/api/v1/events/stream"}, {"GET", "/api/v1/search?q=zebra"}, {"GET", "/api/v1/settings"},
				{"POST", "/mcp"}, {"GET", "/mcp"}, {"GET", "/api/v1/security-tokens"}, {"POST", "/api/v1/security-tokens"}, {"PATCH", "/api/v1/security-tokens/" + id},
				{"DELETE", "/api/v1/security-tokens/" + id}, {"POST", "/api/v1/security/S1/notes"}, {"PATCH", "/api/v1/security/S1/notes/sew_x"}, {"POST", "/api/v1/security/S1/questions"},
				{"POST", "/api/v1/projects/" + shop + "/security"}, {"POST", "/api/v1/projects/" + shop + "/security/S1/answers"},
				{"GET", "/api/v1/security/S1/comments"}, {"POST", "/api/v1/security/S1/comments/more"}, {"PATCH", "/api/v1/security/S1/comments/a/b"}, {"PUT", "/api/v1/security/S1"},
				{"PATCH", "/api/v1/security//comments"}, {"DELETE", "/api/v1/security/"},
				{"POST", "/api/v1/security-tags"}, {"PUT", "/api/v1/security-tags/x"}, {"GET", "/api/v1/security/S1/tags"}, {"PUT", "/api/v1/security/S1/tags/a/b"},
				{"POST", "/api/v1/security/S1/tags/x"}, {"PATCH", "/api/v1/security-tags/a/b"}, {"DELETE", "/api/v1/security-tags/"},
			} {
				var out obj
				if code := e.do(call[0], call[1], obj{"text": "x", "name": "x", "scopes": []string{"read"}, "state": "dismissed", "enabled": true}, &out, holder); code != 403 {
					t.Errorf("%s %s with a token for the Security list: %d %v", call[0], call[1], code, out)
				}
			}

			// Each scope by itself.
			var reader, writer obj
			e.do("POST", "/api/v1/security-tokens", obj{"name": "Reader", "scopes": []string{"read"}}, &reader, human)
			e.do("POST", "/api/v1/security-tokens", obj{"name": "Writer", "scopes": []string{"write"}}, &writer, human)
			var no obj
			if code := e.do("POST", "/api/v1/security/S1/comments", obj{"text": "From a reader."}, &no, bearer(reader["token"].(string))); code != 403 || !strings.Contains(no["error"].(obj)["message"].(string), "write") {
				t.Errorf("a token that may only read writes: %d %v", code, no)
			}
			if code := e.do("GET", "/api/v1/security", nil, &no, bearer(writer["token"].(string))); code != 403 || !strings.Contains(no["error"].(obj)["message"].(string), "read") {
				t.Errorf("a token that may only write reads: %d %v", code, no)
			}
			if code := e.do("POST", "/api/v1/security/S1/comments", obj{"text": "From a writer."}, nil, bearer(writer["token"].(string))); code != 201 {
				t.Errorf("a token that may only write writes: %d", code)
			}

			// With write: a finding of its own, a change of one, how it stands, and what it wrote.
			own := aReport()
			own["title"], own["kind"], own["name"], own["version"] = "The image runs as root", "image", "registry.example.org/acme/worker:3.1", ""
			delete(own, "ecosystem")
			receipt = obj{}
			if code := e.do("POST", "/api/v1/security", own, &receipt, holder); code != 201 || receipt["code"] != "S2" {
				t.Fatalf("a token reports a finding: %d %v", code, receipt)
			}
			if code := e.do("POST", "/api/v1/security", own, &receipt, holder); code != 200 || receipt["again"] != true {
				t.Errorf("the same finding from a token again: %d %v", code, receipt)
			}
			var changed obj
			if code := e.do("PATCH", "/api/v1/security/S2", obj{"severity": "critical"}, &changed, holder); code != 200 || changed["severity"] != "critical" || changed["project_id"] != nil {
				t.Fatalf("a token changes a finding: %d %v", code, changed)
			}
			if last := changed["words"].([]any); len(last) != 1 || last[0].(obj)["kind"] != "change" || last[0].(obj)["text"] != "Changed the severity from high to critical." {
				t.Errorf("the thread says what was changed: %v", last)
			}
			if code := e.do("PATCH", "/api/v1/security/S2", obj{"seen": true}, nil, holder); code != 403 {
				t.Errorf("a token says that the human looked at a finding: %d", code)
			}
			if code := e.do("PATCH", "/api/v1/security/S2", obj{"details": "It is off."}, &no, holder); code != 400 {
				t.Errorf("a finding changed to one that does not say it is new: %d %v", code, no)
			}
			var mine obj
			e.do("GET", "/api/v1/security/S1", nil, &mine, holder)
			comment := ""
			for _, w := range mine["words"].([]any) {
				if w.(obj)["by"] == "token:The checker" {
					comment = w.(obj)["id"].(string)
				}
			}
			if code := e.do("PATCH", "/api/v1/security/S1/comments/"+comment, obj{"text": "Confirmed with 2.4.1 and 2.4.2, quokka."}, nil, holder); code != 200 {
				t.Errorf("a token changes what it wrote: %d", code)
			}
			if code := e.do("PATCH", "/api/v1/security/S1/comments/"+comment, obj{"text": "Rewritten."}, nil, bearer(writer["token"].(string))); code != 404 {
				t.Errorf("another token changes what this one wrote: %d", code)
			}
			if code := e.do("DELETE", "/api/v1/security/S1/comments/"+comment, nil, nil, holder); code != 200 {
				t.Errorf("a token removes what it wrote: %d", code)
			}
			if code := e.do("PATCH", "/api/v1/security/S2", obj{"state": "dismissed", "note": "Not with 3.1."}, &changed, holder); code != 200 || changed["closed_by"] != "token:The checker" {
				t.Errorf("a token dismisses a finding: %d %v", code, changed)
			}
			if code := e.do("DELETE", "/api/v1/security/S2", nil, &receipt, holder); code != 200 || receipt["code"] != "S2" {
				t.Fatalf("a token removes a finding: %d %v", code, receipt)
			}
			if code := e.do("GET", "/api/v1/security/S2", nil, nil, holder); code != 404 {
				t.Errorf("what was removed, for a token: %d", code)
			}
			// The human still has it, with who removed it, and opens it again.
			var gone obj
			if code := e.do("GET", "/api/v1/security/S2", nil, &gone, human); code != 200 || gone["state"] != "removed" || gone["closed_by"] != "token:The checker" || gone["waits_on"] != "human" {
				t.Errorf("what a token removed, for the human: %d %v", code, gone)
			}
			if code := e.do("PATCH", "/api/v1/security/S2", obj{"state": "open"}, &gone, human); code != 200 || gone["state"] != "open" {
				t.Errorf("the human opens it again: %d %v", code, gone)
			}
			// Tags: a token with write puts them on findings and takes them off, one that reads sees them.
			var tagged obj
			if code := e.do("PUT", "/api/v1/security/S1/tags/Wombat-Checked", nil, &tagged, holder); code != 200 || len(tagged["tags"].([]any)) != 1 ||
				tagged["tags"].([]any)[0].(obj)["tag"] != "wombat-checked" || tagged["tags"].([]any)[0].(obj)["by"] != "token:The checker" {
				t.Fatalf("a token tags a finding: %d %v", code, tagged)
			}
			if code := e.do("PUT", "/api/v1/security/S1/tags/needs%20retest", nil, &tagged, human); code != 200 || len(tagged["tags"].([]any)) != 2 {
				t.Errorf("the human tags a finding, with two words: %d %v", code, tagged["tags"])
			}
			var counts []obj
			if code := e.do("GET", "/api/v1/security-tags", nil, &counts, bearer(reader["token"].(string))); code != 200 || len(counts) != 2 || counts[0]["count"] != 1.0 {
				t.Errorf("the tags there are, for a token that reads: %d %v", code, counts)
			}
			if code := e.do("PATCH", "/api/v1/security-tags/wombat-checked", obj{"name": "Quokka Checked"}, &counts, holder); code != 200 || len(counts) != 2 {
				t.Errorf("a tag renamed with a token: %d %v", code, counts)
			}
			tagged = obj{} // a fresh one: what the human got back had more in it
			if code := e.do("PATCH", "/api/v1/security/S1", obj{"tags": []string{"quokka checked", "poc"}}, &tagged, holder); code != 200 || len(tagged["tags"].([]any)) != 2 || tagged["waits_on"] != nil {
				t.Errorf("all tags of a finding at once: %d %v", code, tagged["tags"])
			}
			// Tags alone do not make a finding wait for the human.
			var after obj
			if code := e.do("GET", "/api/v1/security/S1", nil, &after, human); code != 200 || len(after["tags"].([]any)) != 2 {
				t.Errorf("the tags for the human: %d %v", code, after["tags"])
			}
			tagged = obj{}
			if code := e.do("DELETE", "/api/v1/security/S1/tags/poc", nil, &tagged, holder); code != 200 || len(tagged["tags"].([]any)) != 1 {
				t.Errorf("a tag taken off: %d %v", code, tagged["tags"])
			}
			if code := e.do("PUT", "/api/v1/security/S1/tags/a,b", nil, &no, holder); code != 400 {
				t.Errorf("a tag that is none: %d %v", code, no)
			}
			// Each scope by itself: reading is not tagging, and writing is not reading.
			if code := e.do("PUT", "/api/v1/security/S1/tags/mine", nil, nil, bearer(reader["token"].(string))); code != 403 {
				t.Errorf("a token that may only read tags a finding: %d", code)
			}
			if code := e.do("GET", "/api/v1/security-tags", nil, nil, bearer(writer["token"].(string))); code != 403 {
				t.Errorf("a token that may only write lists the tags: %d", code)
			}
			var blind obj
			if code := e.do("PUT", "/api/v1/security/S1/tags/seen-by-writer", nil, &blind, bearer(writer["token"].(string))); code != 200 || blind["title"] != "" || blind["details"] != "" || len(blind["tags"].([]any)) != 0 || blind["code"] != "S1" {
				t.Errorf("what a token that may only write gets back: %d %v", code, blind)
			}
			if code := e.do("DELETE", "/api/v1/security-tags/seen-by-writer", nil, nil, holder); code != 200 {
				t.Errorf("a tag taken off every finding: %d", code)
			}

			// A token that may only read does none of it.
			for _, call := range [][2]string{{"POST", "/api/v1/security"}, {"PATCH", "/api/v1/security/S1"}, {"DELETE", "/api/v1/security/S1"}} {
				if code := e.do(call[0], call[1], own, nil, bearer(reader["token"].(string))); code != 403 {
					t.Errorf("%s %s with a token that may only read: %d", call[0], call[1], code)
				}
			}
			// No agent calls its session like a token, to write under a token's name.
			if code := e.do("POST", "/api/v1/projects/"+shop+"/security/S1/answers", obj{"text": "Confirmed, says the checker."}, &no, human, home(shop), session("token:The-checker")); code != 400 {
				t.Errorf("a session that is called like a token: %d %v", code, no)
			}

			// Bound to an address, it works from there and from nowhere else, and says so. What a
			// header says of the address does not count where no proxy stands in front of the server:
			// a caller on its machine would name any address it likes.
			var bound obj
			if code := e.do("PATCH", "/api/v1/security-tokens/"+id, obj{"addresses": []string{"203.0.113.0/24"}}, &bound, human); code != 200 || len(bound["addresses"].([]any)) != 1 {
				t.Fatalf("a token bound to a range: %d %v", code, bound)
			}
			for _, said := range []reqOpt{from("203.0.113.7"), from("198.51.100.9, 203.0.113.7"), func(*http.Request) {}} {
				no = obj{}
				if code := e.do("GET", "/api/v1/security", nil, &no, holder, said); code != 403 || !strings.Contains(no["error"].(obj)["message"].(string), "does not work from 127.0.0.1") {
					t.Errorf("from this machine, whatever a header says: %d %v", code, no)
				}
			}
			if code := e.do("PATCH", "/api/v1/security-tokens/"+id, obj{"addresses": []string{"127.0.0.1", "::1"}}, nil, human); code != 200 {
				t.Fatalf("a token bound to this machine: %d", code)
			}
			if code := e.do("GET", "/api/v1/security", nil, nil, holder, from("203.0.113.7")); code != 200 {
				t.Errorf("from the address it is bound to: %d", code)
			}
			e.do("PATCH", "/api/v1/security-tokens/"+id, obj{"addresses": []string{}}, nil, human)

			// A token put where it does not belong, in an address, a query or a body, is still in no log.
			e.do("DELETE", "/api/v1/security-tokens/"+token, nil, nil, human)
			e.do("GET", "/api/v1/security?token="+token, nil, nil, holder)
			e.do("POST", "/api/v1/projects/ensure", obj{"location": "/opt/elsewhere", "token": token, "nested": obj{token: []string{"x " + token}}}, nil, human)
			e.do("POST", "/api/v1/security/"+token+"/comments", obj{"text": "x"}, nil, holder)

			// Switched off it is refused with why, on every path; one that nobody made likewise.
			if code := e.do("PATCH", "/api/v1/security-tokens/"+id, obj{"enabled": false}, &bound, human); code != 200 || bound["state"] != "off" {
				t.Fatalf("switched off: %d %v", code, bound)
			}
			for _, path := range []string{"/api/v1/security", "/api/v1/me", "/api/v1/overview"} {
				no = obj{}
				if code := e.do("GET", path, nil, &no, holder); code != 403 || !strings.Contains(no["error"].(obj)["message"].(string), "switched off") {
					t.Errorf("GET %s with a token that is switched off: %d %v", path, code, no)
				}
			}
			if code := e.do("GET", "/api/v1/security", nil, &no, bearer("aipmsec_"+strings.Repeat("0", 64))); code != 401 {
				t.Errorf("a token that nobody made: %d %v", code, no)
			}
			e.do("PATCH", "/api/v1/security-tokens/"+id, obj{"enabled": true}, nil, human)

			// An agent of the project reaches none of it, as before.
			agent := func(r *http.Request) { session("claude:in-shop")(r); home(shop)(r) }
			if remote {
				machine, err := e.svc.CreateAgentToken(t.Context(), "the shop's machine")
				if err != nil {
					t.Fatal(err)
				}
				agent = func(r *http.Request) { session("claude:in-shop")(r); home(shop)(r); bearer(*machine.Token)(r) }
			}
			for _, call := range [][2]string{{"GET", "/api/v1/security/S1"}, {"POST", "/api/v1/security/S1/comments"}, {"GET", "/api/v1/security-tokens"}, {"POST", "/api/v1/security-tokens"},
				{"GET", "/api/v1/security-tags"}, {"PUT", "/api/v1/security/S1/tags/mine"}, {"DELETE", "/api/v1/security/S1/tags/quokka%20checked"}, {"PATCH", "/api/v1/security-tags/quokka%20checked"},
				{"DELETE", "/api/v1/security-tags/quokka%20checked"}, {"PATCH", "/api/v1/security/S1"}, {"DELETE", "/api/v1/security/S1"}, {"POST", "/api/v1/security"}} {
				if code := e.do(call[0], call[1], obj{"text": "x", "name": "x", "scopes": []string{"read"}}, nil, agent); code != 403 {
					t.Errorf("%s %s by an agent of a project: %d", call[0], call[1], code)
				}
			}

			// Removed, it stops at once.
			if code := e.do("DELETE", "/api/v1/security-tokens/"+id, nil, nil, human); code != 204 {
				t.Fatalf("removing a token: %d", code)
			}
			if code := e.do("GET", "/api/v1/security", nil, nil, holder); code != 401 {
				t.Errorf("a token that was removed: %d", code)
			}

			// The audit log has every one of these requests, who made it by the name of the token,
			// and neither the value of a token nor a word of what was read or written.
			recs := e.auditRecords(func(rec obj) bool { return rec["type"] == "security.token.removed" })
			byToken, about := 0, 0
			for _, rec := range recs {
				raw, _ := json.Marshal(rec)
				line := string(raw)
				for _, kept := range []string{token, strings.TrimPrefix(token, "aipmsec_"), reader["token"].(string), writer["token"].(string), "wombat", "quokka", "Quokka", "Wombat", "/tmp", "tarsplit", "runs as root", "Not with 3.1", "needs retest", "needs%20retest", "seen-by-writer"} {
					if strings.Contains(line, kept) {
						t.Errorf("the audit log has %q: %s", kept, line)
					}
				}
				if rec["token"] == "The checker" && rec["actor"] == "token:The checker" {
					byToken++
				}
				if path, _ := rec["path"].(string); strings.HasPrefix(path, "/api/v1/security-tokens") {
					about++
					if rec["request"] != nil && rec["request"] != "(not logged: for the human only)" {
						t.Errorf("a request about a token is logged with what it carried: %s", line)
					}
				}
			}
			if !strings.Contains(string(mustRaw(t, recs)), "aipmsec_(not logged)") {
				t.Error("where a token stood in a request, the log does not say that something was left out")
			}
			if byToken < 12 || about < 6 {
				t.Errorf("the requests are in the audit log themselves: %d by the token, %d about tokens", byToken, about)
			}
		})
	}
}

func mustRaw(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// Behind a proxy on the server's own machine, the address that the proxy says is the caller's.
func TestATokenIsBoundToTheAddressThatAProxySays(t *testing.T) {
	e := newEnvWith(t, func(o *Options) { o.PublicURL = "https://aipm.example.com" })
	var made obj
	if code := e.do("POST", "/api/v1/security-tokens", obj{"name": "Bound", "scopes": []string{"read"}, "addresses": []string{"203.0.113.0/24"}}, &made, asHuman); code != 201 {
		t.Fatalf("a token: %d %v", code, made)
	}
	// The prompt names the address people reach the board by.
	if prompt := made["prompt"].(string); !strings.Contains(prompt, "Board: https://aipm.example.com\n") || !strings.Contains(prompt, "It works only from 203.0.113.0/24.") {
		t.Errorf("the prompt of a bound token behind a proxy:\n%s", prompt)
	}
	holder := bearer(made["token"].(string))
	if code := e.do("GET", "/api/v1/security", nil, nil, holder, from("203.0.113.7")); code != 200 {
		t.Errorf("from an address in the range: %d", code)
	}
	// A proxy adds the caller's address at the end: what a caller wrote before it does not count.
	if code := e.do("GET", "/api/v1/security", nil, nil, holder, from("198.51.100.9, 203.0.113.7")); code != 200 {
		t.Errorf("the last address that the proxy says: %d", code)
	}
	var no obj
	for _, said := range []reqOpt{from("198.51.100.9"), from("203.0.113.7, 198.51.100.9")} {
		if code := e.do("GET", "/api/v1/security", nil, &no, holder, said); code != 403 || !strings.Contains(no["error"].(obj)["message"].(string), "does not work from 198.51.100.9") {
			t.Errorf("from another address: %d %v", code, no)
		}
	}
}

// What the audit log keeps of a request is decided by its address as the router reads it. A
// second look before 0.16.0 sent requests with a doubled slash, in capitals and with words where
// a tag belongs: the router sent them on or refused them, and the log had what they carried,
// the admin token of a sign-in among it.
func TestTheAuditLogKeepsNoSecretThatComesByAnOddAddress(t *testing.T) {
	e := newEnv(t)
	var ens obj
	e.do("POST", "/api/v1/projects/ensure", obj{"location": "/opt/shop"}, &ens, session("claude:in-shop"))
	shop := ens["project"].(obj)["handle"].(string)
	agent := func(r *http.Request) { session("claude:in-shop")(r); home(shop)(r) }
	if code := e.do("POST", "/api/v1/projects/"+shop+"/security", aReport(), nil, agent); code != 201 {
		t.Fatalf("a finding: %d", code)
	}
	var made obj
	e.do("POST", "/api/v1/security-tokens", obj{"name": "Checker", "scopes": []string{"read", "write"}}, &made, asHuman)
	token := made["token"].(string)
	hex := strings.TrimPrefix(token, "aipmsec_")

	// Doubled slashes and capitals: the body is no less the human's, or a secret, for it.
	e.do("POST", "/api/v1//login", obj{"token": "secret-token"}, nil)
	e.do("POST", "/api//v1/login", obj{"token": "secret-token"}, nil)
	e.do("POST", "/api/v1/LOGIN", obj{"token": "secret-token"}, nil)
	e.do("POST", "/api/v1//security/S1/notes", obj{"text": "A note with wombatword."}, nil, asHuman)
	e.do("POST", "/api/v1/Security/S1/notes", obj{"text": "A note with wombatword."}, nil, asHuman)
	e.do("POST", "/api/v1/security/./S1/notes", obj{"text": "A note with wombatword."}, nil, asHuman)
	e.do("POST", "/api/v1//projects/"+shop+"/security", obj{"title": "wombatword", "details": "wombatword"}, nil, agent)
	e.do("POST", "/api/v1//security/S1/comments", obj{"text": "Checked wombatword."}, nil, bearer(token))
	// Dots and slashes written as an address writes them. The router reads each as part of a
	// name, so such a request reaches what its address says before them, or nothing: what it
	// carries is the same either way.
	e.do("PATCH", "/api/v1/security/S1/notes/..%2F..%2F..%2F..%2Fx", obj{"text": "A note with wombatword."}, nil, asHuman)
	e.do("DELETE", "/api/v1/security/S1/tags/..%2F..%2F..%2F..%2Fx", nil, nil, asHuman)
	e.do("POST", "/api/v1/security%2FS1/notes", obj{"text": "A note with wombatword."}, nil, asHuman)
	e.do("POST", "/api/v1/Login/..%2F", obj{"token": "secret-token"}, nil)
	e.do("POST", "/api/v1/%6Cogin/..%2F", obj{"token": "secret-token"}, nil)
	e.do("POST", "/api/v1/x%2F..%2Flogin", obj{"token": "secret-token"}, nil)
	// Words where a tag belongs, in every way an address can carry them.
	for _, odd := range []string{"/api/v1/security/S1/tags//quokkaword", "/api/v1/security/S1/tags/a%2Fquokkaword", "/api/v1/security/S1/tags/x/quokkaword",
		"/api/v1/security-tags//quokkaword", "/api/v1/security/S1/Tags/quokkaword", "/api/v1/Security-Tags/quokkaword", "/api/v1/security/S1/tags/quokkaword/more",
		"/api/v1/security/S1/quokkaword", "/api/v1/security/S1/notes/quokkaword", "/api/v1/security-tokens/quokkaword"} {
		e.do("PUT", odd, nil, nil, asHuman)
		e.do("DELETE", odd, nil, nil, bearer(token))
	}
	// A token where no token belongs: in a path that becomes the name of a project, and in a
	// query with its underscore written as an address writes it.
	e.do("POST", "/api/v1/projects/ensure", obj{"location": "/opt/" + token}, nil, session("claude:other"))
	e.do("GET", "/api/v1/security?token=aipmsec%5F"+hex, nil, nil, bearer(token))
	e.do("GET", "/api/v1/security?token=aipmsec%5f"+hex, nil, nil, bearer(token))
	e.do("PATCH", "/api/v1/settings", obj{"theme": "ocean"}, nil, asHuman)

	recs := e.auditRecords(func(rec obj) bool { return rec["type"] == "settings.changed" || rec["path"] == "/api/v1/settings" })
	for _, rec := range recs {
		line := string(mustRaw(t, rec))
		for _, kept := range []string{"secret-token", "wombatword", "quokkaword", hex, "tarsplit", "crafted archive"} {
			if strings.Contains(line, kept) {
				t.Errorf("the audit log has %q: %s", kept, line)
			}
		}
	}
	if len(recs) < 30 {
		t.Errorf("the requests themselves are in the audit log: %d records", len(recs))
	}
}

// The log says where a request went as it was asked, a slash at the end and a doubled one
// included: it is read to find out what a caller sent. Under the Security list it keeps only
// what an address is made of.
func TestAnAddressIsLoggedAsItWasAsked(t *testing.T) {
	e := newEnv(t)
	e.do("GET", "/api/v1/overview/", nil, nil, asHuman)
	e.do("GET", "/api/v1//overview", nil, nil, asHuman)
	e.do("PATCH", "/api/v1/security/S1/notes/..%2F..%2Fx", obj{"text": "A note."}, nil, asHuman)
	e.do("PATCH", "/api/v1/settings", obj{"theme": "ocean"}, nil, asHuman)
	recs := e.auditRecords(func(rec obj) bool { return rec["type"] == "settings.changed" || rec["path"] == "/api/v1/settings" })
	paths := map[string]bool{}
	for _, rec := range recs {
		if p, ok := rec["path"].(string); ok {
			paths[p] = true
		}
	}
	for _, want := range []string{"/api/v1/overview/", "/api/v1//overview", "/api/v1/security/S1/notes/(not logged)"} {
		if !paths[want] {
			t.Errorf("the audit log has no request to %s: %v", want, paths)
		}
	}
}

func TestOnlyWhatAnAddressIsMadeOfIsLogged(t *testing.T) {
	for asked, want := range map[string]string{
		"/api/v1/security":                                 "/api/v1/security",
		"/api/v1/security/S12":                             "/api/v1/security/S12",
		"/api/v1/security/sec_abc123":                      "/api/v1/security/sec_abc123",
		"/api/v1/security/The title of it":                 "/api/v1/security/(not a code)",
		"/api/v1/security/S12/notes/sew_abc123":            "/api/v1/security/S12/notes/sew_abc123",
		"/api/v1/security/S12/notes/words":                 "/api/v1/security/S12/notes/(not logged)",
		"/api/v1/security/S12/comments/sew_abc/more":       "/api/v1/security/S12/comments/sew_abc/(not logged)",
		"/api/v1/security/S12/tags/confirmed":              "/api/v1/security/S12/tags/(a tag)",
		"/api/v1/security/S12/tags/needs retest":           "/api/v1/security/S12/tags/(a tag)",
		"/api/v1/security/S12/tags/a/b":                    "/api/v1/security/S12/tags/(a tag)/(a tag)",
		"/api/v1/security/S12/Tags/confirmed":              "/api/v1/security/S12/Tags/(a tag)",
		"/api/v1/security/S12/words":                       "/api/v1/security/S12/(not logged)",
		"/api/v1/security-tags":                            "/api/v1/security-tags",
		"/api/v1/security-tags/confirmed":                  "/api/v1/security-tags/(a tag)",
		"/api/v1/Security-Tags/confirmed/x":                "/api/v1/Security-Tags/(a tag)/(a tag)",
		"/api/v1/security-tokens/stk_abc123":               "/api/v1/security-tokens/stk_abc123",
		"/api/v1/security-tokens/aipmsec_0123456789abcdef": "/api/v1/security-tokens/(not logged)",
		"/api/v1/projects/0x955/security/S12/answers":      "/api/v1/projects/0x955/security/S12/answers",
		"/api/v1/projects/0x955/security/a title/answers":  "/api/v1/projects/0x955/security/(not a code)/answers",
		"/api/v1/projects/0x955/todos":                     "/api/v1/projects/0x955/todos",
		"/api/v1/overview":                                 "/api/v1/overview",
	} {
		if got := pathForLog(asked); got != want {
			t.Errorf("%q is logged as %q, want %q", asked, got, want)
		}
	}
}
