package core

import (
	"testing"

	"github.com/7c/aipm/internal/api/gen"
)

// An agent on Windows says where it works in its own words; the server keeps one form of it, so that
// a folder is the same folder however it was written, and what lies below it is found.
func TestPlacesOnWindows(t *testing.T) {
	const shop = "C:/Users/ann/Corner shop"
	for raw, want := range map[string]Location{
		`ann@desk:C:\Users\ann\Corner shop`:  {"ann", "desk", shop},
		`ann@desk:c:\Users\ann\Corner shop\`: {"ann", "desk", shop},
		`ann@DESK:C:/Users/ann/Corner shop`:  {"ann", "desk", shop},
		`desk:C:\Users\ann\Corner shop`:      {"me", "desk", shop},
		`ann@C:\Users\ann\Corner shop`:       {"ann", "here", shop},
		`C:\Users\ann\Corner shop`:           {"me", "here", shop},
		`C:/Users/ann/web/../Corner shop`:    {"me", "here", shop},
		`ann@desk:D:\`:                       {"ann", "desk", "D:/"},
		`dev@h:/srv/shop`:                    {"dev", "h", "/srv/shop"}, // a machine with a short name is no drive
		`ann@desk:/srv/odd:\name`:            {"ann", "desk", `/srv/odd:\name`},
	} {
		got, err := ParseLocation(raw, "me", "here")
		if err != nil || got != want {
			t.Errorf("%s: %+v %v", raw, got, err)
		}
		// What is shown is understood again.
		if again, err := ParseLocation(got.String(), "x", "y"); err != nil || again != got {
			t.Errorf("%s: %+v %v", got, again, err)
		}
	}
	for _, raw := range []string{`ann@desk:C:shop`, `ann@desk:shop\web`, `C:`, `\\server\share`} {
		if got, err := ParseLocation(raw, "me", "here"); err == nil {
			t.Errorf("%s: %+v", raw, got)
		}
	}
	if !within("D:/", "D:/shop") || !within(shop, shop+"/web") || within(shop, shop+"s") || within("C:/", "D:/shop") {
		t.Error("what lies below a folder")
	}
}

func TestASessionOnWindowsBelongsToItsProject(t *testing.T) {
	s, _ := newTestService(t)
	shop := mustProject(t, s, `ann@desk:C:\Users\ann\shop`)
	if shop.Path != "C:/Users/ann/shop" || shop.Name != "shop" {
		t.Fatalf("%+v", shop)
	}
	// Started below it, and an editor that writes the drive with a small letter.
	for id, cwd := range map[string]string{"s1": `C:\Users\ann\shop\web`, "s2": `c:\users\..\Users\ann\shop`} {
		if _, err := s.HandleHook(ctx, "claude", gen.HookRequest{
			Native: map[string]any{"hook_event_name": "SessionStart", "session_id": id, "cwd": cwd},
			Ctx:    gen.HookContext{Cwd: cwd, Root: &cwd, Host: ptr("DESK"), User: ptr("ann")},
		}); err != nil {
			t.Fatal(err)
		}
		sess, err := s.sessionByID(ctx, s.db, "claude:"+id)
		if err != nil || sess == nil || sess.ProjectID != shop.Id || !within(shop.Path, sess.Cwd) || !within(shop.Path, sess.Root) {
			t.Errorf("%s: %+v %v", cwd, sess, err)
		}
		// Asking by the folder, as the tools do, is at home there too.
		if err := s.MayReach(ctx, Caller{Home: `ann@desk:` + cwd}, shop.Handle); err != nil {
			t.Errorf("%s as a home: %v", cwd, err)
		}
	}
	again, err := s.EnsureProject(ctx, gen.ProjectEnsure{Path: ptr(`c:\Users\ann\shop\web`), User: ptr("ann"), Host: ptr("desk")}, "")
	if err != nil || again.Created || again.Project.Id != shop.Id {
		t.Errorf("a folder below it is a project of its own: %+v %v", again, err)
	}
}
