package httpapi

import (
	"net/http"
	"strings"
	"testing"
)

func TestProjectsAreFoundByTheirAIPMConfIDOverREST(t *testing.T) {
	e := newEnv(t)
	var first obj
	if code := e.do("POST", "/api/v1/projects/ensure", obj{"location": "mia@oldmac:/Users/mia/code/shop"}, &first); code != 200 {
		t.Fatalf("register: %d", code)
	}
	project := first["project"].(obj)
	id := project["id"].(string)

	var moved obj
	code := e.do("POST", "/api/v1/projects/ensure", obj{"project": id, "path": "/Volumes/disk/shop", "host": "newmac", "user": "mia"}, &moved,
		session("claude:s1"))
	if code != 200 || moved["moved_from"] != "mia@oldmac:/Users/mia/code/shop" || moved["project"].(obj)["location"] != "mia@newmac:/Volumes/disk/shop" {
		t.Fatalf("move by id: %d %v", code, moved)
	}

	var missing obj
	if code := e.do("POST", "/api/v1/projects/ensure", obj{"project": "prj_unknown", "path": "/x"}, &missing); code != http.StatusNotFound ||
		!strings.Contains(missing["error"].(obj)["message"].(string), "prj_unknown") {
		t.Fatalf("unknown id: %d %v", code, missing)
	}

	// A directory that holds a project with work in it cannot become another project.
	if code := e.do("POST", "/api/v1/projects/"+id+"/plans",
		obj{"title": "Plan", "items": []obj{{"ref": "M1", "title": "First module"}}}, nil, session("claude:s1")); code != 201 && code != 200 {
		t.Fatalf("plan: %d", code)
	}
	var clash obj
	if code := e.do("POST", "/api/v1/projects/ensure", obj{"location": "mia@newmac:/Volumes/disk/shop", "new": true}, &clash); code != http.StatusConflict {
		t.Fatalf("new over a project with work: %d %v", code, clash)
	}
	if code := e.do("POST", "/api/v1/projects/ensure", obj{"location": "/opt/x", "new": true, "project": id}, nil); code != http.StatusBadRequest {
		t.Fatalf("new with project: %d", code)
	}
}
