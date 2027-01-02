package httpapi

import (
	"slices"
	"strings"
	"testing"
)

func TestTheBoardAcrossProjectsComesInOneRequest(t *testing.T) {
	e := newEnv(t)
	for _, dir := range []string{"/opt/shop", "/opt/blog", "/opt/empty"} {
		if code := e.do("POST", "/api/v1/projects/ensure", obj{"location": dir}, nil); code != 200 {
			t.Fatalf("register %s: %d", dir, code)
		}
	}
	var projects []obj
	e.do("GET", "/api/v1/projects", nil, &projects)
	handleOf := map[string]string{}
	for _, p := range projects {
		handleOf[p["name"].(string)] = p["handle"].(string)
	}
	for _, name := range []string{"shop", "blog"} {
		plan := obj{"title": "Plan of " + name, "items": []obj{{"ref": "M1", "title": "First module", "children": []obj{{"ref": "P1", "title": "First phase"}}}}}
		if code := e.do("POST", "/api/v1/projects/"+handleOf[name]+"/plans", plan, nil, session("claude:"+name)); code != 201 {
			t.Fatalf("plan for %s: %d", name, code)
		}
	}
	ask := obj{"question": "Ship it today?", "item": "M1", "options": []obj{{"key": "yes", "label": "Yes"}, {"key": "no", "label": "No"}}}
	if code := e.do("POST", "/api/v1/projects/"+handleOf["blog"]+"/decisions", ask, nil, session("claude:blog")); code != 201 {
		t.Fatalf("ask: %d", code)
	}

	var board struct {
		Projects []struct {
			Project   obj   `json:"project"`
			Plan      obj   `json:"plan"`
			Decisions []obj `json:"decisions"`
		} `json:"projects"`
	}
	if code := e.do("GET", "/api/v1/board", nil, &board, asHuman); code != 200 {
		t.Fatalf("board: %d", code)
	}
	if len(board.Projects) != 2 {
		t.Fatalf("want shop and blog (the empty project has no plan), got %d entries", len(board.Projects))
	}
	first := board.Projects[0]
	if first.Project["handle"] != handleOf["blog"] || len(first.Decisions) != 1 || first.Decisions[0]["question"] != "Ship it today?" {
		t.Fatalf("the project that needs the human comes first with its question: %v %v", first.Project["handle"], first.Decisions)
	}
	items := first.Plan["items"].([]any)
	if first.Plan["title"] != "Plan of blog" || len(items) != 1 || len(items[0].(obj)["children"].([]any)) != 1 {
		t.Fatalf("the plan comes with its modules and phases: %v", first.Plan)
	}
	if board.Projects[1].Decisions == nil {
		t.Fatalf("a project without questions has an empty list")
	}
}

func TestTheHeatmapOverHTTP(t *testing.T) {
	e := newEnv(t)
	e.do("POST", "/api/v1/projects/ensure", obj{"location": "/opt/shop"}, nil)
	var m struct {
		StepMinutes int `json:"step_minutes"`
		Until       string
		Projects    []struct {
			Name string
			Heat struct{ Minutes, Most []int }
		}
	}
	if code := e.do("GET", "/api/v1/heatmap?until=2026-12-27T00:00:00%2B01:00&step_minutes=1440&steps=28", nil, &m, asHuman); code != 200 {
		t.Fatalf("the heatmap: %d", code)
	}
	if m.StepMinutes != 1440 || m.Until != "2026-12-26T23:00:00Z" || len(m.Projects) != 1 || len(m.Projects[0].Heat.Minutes) != 28 || len(m.Projects[0].Heat.Most) != 28 {
		t.Errorf("steps as asked for: %+v", m)
	}
	if code := e.do("GET", "/api/v1/heatmap", nil, &m, asHuman); code != 200 || m.StepMinutes != 60 || len(m.Projects[0].Heat.Minutes) != 24 {
		t.Errorf("a day by the hour unless asked otherwise: %d %+v", code, m)
	}
	for _, q := range []string{"?steps=0", "?steps=900", "?step_minutes=7", "?until=yesterday"} {
		if code := e.do("GET", "/api/v1/heatmap"+q, nil, nil, asHuman); code != 400 {
			t.Errorf("%s: %d", q, code)
		}
	}
	// Steps of the viewer's own clock, by their edges: the Sunday on which the clock goes forward
	// in Berlin has 23 hours. A browser writes its times with milliseconds.
	var own struct {
		From, Until string
		StepMinutes int `json:"step_minutes"`
		Edges       []string
		Together    struct{ Minutes []int }
	}
	edges := "2027-03-26T23:00:00.000Z,2027-03-27T23:00:00.000Z,2027-03-28T22:00:00.000Z"
	if code := e.do("GET", "/api/v1/heatmap?step_minutes=1440&edges="+edges, nil, &own, asHuman); code != 200 {
		t.Fatalf("by edges: %d", code)
	}
	if !slices.Equal(own.Edges, []string{"2027-03-26T23:00:00Z", "2027-03-27T23:00:00Z", "2027-03-28T22:00:00Z"}) || own.From != own.Edges[0] || own.Until != own.Edges[2] ||
		own.StepMinutes != 1440 || len(own.Together.Minutes) != 2 {
		t.Errorf("the steps that were asked for: %+v", own)
	}
	if code := e.do("GET", "/api/v1/heatmap?steps=3", nil, &own, asHuman); code != 200 || len(own.Edges) != 4 || own.Edges[3] != own.Until || own.Edges[0] != own.From {
		t.Errorf("equal steps name their edges too: %d %+v", code, own)
	}
	for _, q := range []string{"&until=2027-03-29T00:00:00Z", "&steps=2", "&edges=2027-03-29T22:00:00Z"} {
		var out struct {
			Error struct{ Code, Message string }
		}
		if code := e.do("GET", "/api/v1/heatmap?step_minutes=1440&edges="+edges+q, nil, &out, asHuman); code != 400 || !strings.Contains(out.Error.Message, "edges") {
			t.Errorf("edges and %s: %d %+v", q, code, out)
		}
	}
	for _, q := range []string{"?edges=2027-03-26T23:00:00Z", "?edges=yesterday,today", "?edges=", "?edges=2027-03-27T23:00:00Z,2027-03-26T23:00:00Z", "?edges=2027-03-26T23:00:00Z,2027-03-27T23:00:00Z"} {
		if code := e.do("GET", "/api/v1/heatmap"+q, nil, nil, asHuman); code != 400 {
			t.Errorf("%s: %d", q, code)
		}
	}
	// Nothing between two commas is no time: it is said, and not read as the first moment of the year 1.
	for _, q := range []string{"/api/v1/heatmap?edges=,", "/api/v1/heatmap?edges=", "/api/v1/heatmap?edges=2027-03-26T23:00:00Z,,2027-03-27T00:00:00Z", "/api/v1/versions?edges=,", "/api/v1/versions?edges=2027-03-26T23:00:00Z,"} {
		var out struct{ Error struct{ Message string } }
		if code := e.do("GET", q, nil, &out, asHuman); code != 400 || !strings.Contains(out.Error.Message, "empty") {
			t.Errorf("%s: %d %q", q, code, out.Error.Message)
		}
	}
	var days struct {
		Days  int
		Edges []string
		Until string
	}
	if code := e.do("GET", "/api/v1/versions?edges="+edges, nil, &days, asHuman); code != 200 || days.Days != 2 || len(days.Edges) != 3 || days.Edges[1] != "2027-03-27T23:00:00Z" || days.Until != days.Edges[2] {
		t.Errorf("the version map by edges: %d %+v", code, days)
	}
	if code := e.do("GET", "/api/v1/versions?days=3", nil, &days, asHuman); code != 200 || len(days.Edges) != 4 || days.Edges[3] != days.Until {
		t.Errorf("days of 24 hours name their edges too: %d %+v", code, days)
	}
	for _, q := range []string{"?edges=" + edges + "&until=2027-03-29T00:00:00Z", "?edges=" + edges + "&days=2", "?edges=2027-03-26T23:00:00Z", "?edges=2027-03-26T23:00:00Z,2027-03-29T23:00:00Z"} {
		if code := e.do("GET", "/api/v1/versions"+q, nil, nil, asHuman); code != 400 {
			t.Errorf("the version map %s: %d", q, code)
		}
	}
	// An end that no calendar has is said to be wrong, on both maps: it was a 200 without a body.
	for _, path := range []string{"/api/v1/heatmap", "/api/v1/versions"} {
		for _, until := range []string{"9999-12-31T23:00:00-12:00", "0000-01-01T00:00:00Z"} {
			var out struct {
				Error struct{ Code, Message string }
			}
			if code := e.do("GET", path+"?until="+until, nil, &out, asHuman); code != 400 || out.Error.Code != "bad_request" || !strings.Contains(out.Error.Message, "calendar") {
				t.Errorf("%s until %s: %d %+v", path, until, code, out)
			}
		}
	}
}
