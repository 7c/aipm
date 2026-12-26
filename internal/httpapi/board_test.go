package httpapi

import "testing"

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
}
