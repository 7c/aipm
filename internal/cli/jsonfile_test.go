package cli

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/7c/aipm/internal/integrations"
)

// A key AIPM does not know is refused and named, with the keys that are possible in that place.
// Ignoring it lost what was written under it: a plan with "modules" arrived with 0 modules.
func TestAJSONFileWithAnUnknownKeyIsRefused(t *testing.T) {
	f := newFixture(t)
	if code, _, errOut := f.run("", "project", "--name", "Shop"); code != 0 {
		t.Fatalf("project: %d %q", code, errOut)
	}
	plan, todos := []string{"plan", "-f", "-"}, []string{"todo", "sync", "-f", "-"}
	for name, c := range map[string]struct {
		args []string
		in   string
		says []string
	}{
		"a plan with modules": {plan, `{"title":"Stripe migration","modules":[{"ref":"M1","title":"Schema changes"}]}`,
			[]string{`unknown key "modules" in the plan`, "title", "goal", "document", "items", "status"}},
		"several at once": {plan, `{"title":"Stripe migration","modules":[],"description":"x"}`,
			[]string{`unknown keys "description", "modules" in the plan`}},
		"a module with phases": {plan, `{"title":"Stripe migration","items":[{"ref":"M1","title":"Schema changes"},{"ref":"M2","title":"Billing webhooks","phases":[]}]}`,
			[]string{`unknown key "phases" in items[1], "Billing webhooks" (M2), of the plan`, "children", "ref", "status", "summary", "title"}},
		"a phase with a name": {plan, `{"title":"Stripe migration","items":[{"ref":"M1","title":"Schema changes","children":[{"ref":"P1","name":"Retry logic"}]}]}`,
			[]string{`unknown key "name" in items[0].children[0] (P1) of the plan`, "title"}},
		"a todo list with items": {todos, `{"items":[{"ref":"ci","title":"Make CI faster"}]}`,
			[]string{`unknown key "items" in the todo list`, "todos", "prune"}},
		"a todo with a rhythm in the wrong place": {todos, `{"todos":[{"ref":"deps","title":"Update the dependencies","every":"weekly"}]}`,
			[]string{`unknown key "every" in todos[0], "Update the dependencies" (deps), of the todo list`, "recurrence"}},
		"a rhythm with a wrong key": {todos, `{"todos":[{"ref":"deps","title":"Update the dependencies","recurrence":{"interval":1,"unit":"week"}}]}`,
			[]string{`unknown key "interval" in todos[0].recurrence of the todo list`, "every", "unit"}},
	} {
		code, out, errOut := f.run(c.in, c.args...)
		if code != 1 || out != "" {
			t.Errorf("%s: %d %q %q", name, code, out, errOut)
		}
		for _, want := range c.says {
			if !strings.Contains(errOut, want) {
				t.Errorf("%s: the error should say %q: %q", name, want, errOut)
			}
		}
	}
	if _, out, _ := f.run("", "status"); !strings.Contains(out, "No plan yet") || strings.Contains(out, "Make CI faster") {
		t.Fatalf("a refused file must change nothing:\n%s", out)
	}
}

// What is wrong is said in plain words, with the shape that is expected, and without the names
// the program has for it.
func TestAJSONFileOfTheWrongShapeIsExplained(t *testing.T) {
	f := newFixture(t)
	if code, _, errOut := f.run("", "project", "--name", "Shop"); code != 0 {
		t.Fatalf("project: %d %q", code, errOut)
	}
	for _, name := range []string{"PLAN.md", "PLAN.txt"} { // a list of todos may be Markdown when its name says so
		if err := os.WriteFile(filepath.Join(f.dir, name), []byte("# Stripe migration\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	plan, todos := []string{"plan", "-f", "-"}, []string{"todo", "sync", "-f", "-"}
	for name, c := range map[string]struct {
		args []string
		in   string
		says []string
	}{
		"a list of todos":          {todos, `[{"ref":"ci","title":"Make CI faster"}]`, []string{"the input must be a JSON object, not a list", `{"todos":[{"ref":`}},
		"a list of modules":        {plan, `[{"ref":"M1","title":"Schema changes"}]`, []string{"the input must be a JSON object, not a list", `{"title": "...",`, `"items": [`}},
		"only text":                {plan, `"Stripe migration"`, []string{"must be a JSON object, not text", `"items": [`}},
		"markdown":                 {[]string{"plan", "-f", "PLAN.md"}, "", []string{"PLAN.md is not JSON", "line 1", `"items": [`}},
		"markdown for todos":       {[]string{"todo", "sync", "-f", "PLAN.txt"}, "", []string{"PLAN.txt is not JSON", `{"todos":[`}},
		"a comma too many":         {todos, "{\"todos\":[\n{\"ref\":\"ci\",\"title\":\"Make CI faster\"},\n]}", []string{"not JSON", "line 3", `{"todos":[`}},
		"half a file":              {todos, `{"todos":[`, []string{"not JSON", `{"todos":[`}},
		"nothing":                  {todos, " \n", []string{"is empty", `{"todos":[`}},
		"no todos in it":           {todos, `{}`, []string{`no "todos"`, `{"todos":[`}},
		"todos that are no list":   {todos, `{"todos":{"ci":"Make CI faster"}}`, []string{"todos must be a list, not an object"}},
		"a todo that is only text": {todos, `{"todos":["Make CI faster"]}`, []string{"todos[0] must be an object, not text"}},
		"a title that is a number": {plan, `{"title":"Stripe migration","items":[{"ref":"M1","title":7}]}`, []string{"items[0].title must be text, not a number"}},
		"done as text":             {todos, `{"todos":[{"ref":"ci","title":"Make CI faster","done":"yes"}]}`, []string{"todos[0].done must be true or false, not text"}},
		"half a week":              {todos, `{"todos":[{"ref":"ci","title":"Make CI faster","recurrence":{"every":0.5,"unit":"week"}}]}`, []string{"todos[0].recurrence.every must be a whole number"}},
		// Python writes a whole float this way.
		"a week and a point":     {todos, `{"todos":[{"ref":"ci","title":"Make CI faster","recurrence":{"every":1.0,"unit":"week"}}]}`, []string{"todos[0].recurrence.every must be a whole number such as 2"}},
		"far too many weeks":     {todos, `{"todos":[{"ref":"ci","title":"Make CI faster","recurrence":{"every":99999999999999999999,"unit":"week"}}]}`, []string{"todos[0].recurrence.every must be a whole number such as 2"}},
		"metadata with a number": {todos, `{"todos":[{"ref":"ci","title":"Make CI faster","metadata":{"priority":1}}]}`, []string{"todos[0].metadata.priority must be text, not a number"}},
		"a day without a time":   {todos, `{"todos":[{"ref":"ci","title":"Make CI faster","due_at":"2030-01-31"}]}`, []string{"todos[0].due_at must be a time such as 2030-01-31T09:00:00Z"}},
	} {
		code, out, errOut := f.run(c.in, c.args...)
		if code != 1 || out != "" {
			t.Errorf("%s: %d %q %q", name, code, out, errOut)
		}
		for _, want := range c.says {
			if !strings.Contains(errOut, want) {
				t.Errorf("%s: the error should say %q: %q", name, want, errOut)
			}
		}
		if regexp.MustCompile(`unmarshal|gen\.|Go (value|struct)`).MatchString(errOut) {
			t.Errorf("%s: the error speaks of the program's insides: %q", name, errOut)
		}
	}
}

// Everything the contract knows is accepted, with the words people write a status in, and so are
// the examples AIPM shows: in the skill, in the help and in its own error messages.
func TestJSONFilesThatAreRightAreAccepted(t *testing.T) {
	f := newFixture(t)
	if code, _, errOut := f.run("", "project", "--name", "Shop"); code != 0 {
		t.Fatalf("project: %d %q", code, errOut)
	}
	var skill [][]byte
	for name, text := range integrations.ClaudePlugin(integrations.Options{}) {
		if strings.HasSuffix(name, "SKILL.md") {
			skill = regexp.MustCompile("(?s)```json\n(.*?)```").FindSubmatch(text)
		}
	}
	if skill == nil {
		t.Fatal("the skill shows no plan.json")
	}
	readme, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	shown := regexp.MustCompile("(?s)```json\n(.*?)```").FindSubmatch(readme)
	if shown == nil {
		t.Fatal("the README shows no plan.json")
	}
	for name, plan := range map[string]string{
		"the skill's": string(skill[1]), "the README's": string(shown[1]),
		"everything": `{"title":"Stripe migration","goal":"Move billing","document":"# Plan","status":"active","items":[{"ref":"M1","title":"Schema changes","summary":"Tables","status":"not started",
			"children":[{"ref":"P1","title":"Add the customer table","status":"working","summary":null,"children":[{"ref":"S1","title":"Write the migration"}]}]}]}`,
		"keys in another case": `{"Title":"Stripe migration","Items":[{"Ref":"M1","Title":"Schema changes"}]}`,
		"no modules yet":       `{"title":"Stripe migration","document":"# Plan"}`,
	} {
		if code, _, errOut := f.run(plan, "plan", "-f", "-"); code != 0 {
			t.Errorf("%s plan: %d %q", name, code, errOut)
		}
	}
	if code, out, errOut := f.run(`{"items":[{"ref":"M1","title":"Schema changes","status":"not started"}]}`, "plan", "-f", "-", "--revise", "PL1"); code != 0 {
		t.Errorf("a revision without a title: %d %q %q", code, out, errOut)
	}
	todos := `{"prune":false,"todos":[{"ref":"deps","title":"Update the dependencies","owner":"ai","done":false,"notes":"all of them","item":null,
		"due_at":"2030-01-31T09:00:00Z","metadata":{"any_key":"any value"},"recurrence":{"every":1,"unit":"week"}}]}`
	if code, _, errOut := f.run(todos, "todo", "sync", "-f", "-"); code != 0 {
		t.Errorf("a todo list with everything: %d %q", code, errOut)
	}
	for shape, args := range map[string][]string{planShape: {"plan", "-f", "-"}, todosShape: {"todo", "sync", "-f", "-"}} {
		if code, _, errOut := f.run(strings.ReplaceAll(shape, "...", "Some words"), args...); code != 0 {
			t.Errorf("the shape AIPM shows is not one it takes: %s\n%d %q", shape, code, errOut)
		}
	}
	// A file is looked for where the command runs.
	if err := os.WriteFile(filepath.Join(f.dir, "todos.json"), []byte(`{"todos":[{"ref":"ci","title":"Make CI faster"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := f.run("", "todo", "sync", "-f", "todos.json"); code != 0 {
		t.Errorf("a file in the directory: %d %q", code, errOut)
	}
}

// Pruning with a list that holds nothing would remove all that was ever mirrored, and a wrong or
// half-written file looks just like that.
func TestAnEmptyListDoesNotPruneEverything(t *testing.T) {
	f := newFixture(t)
	if code, _, errOut := f.run("", "project", "--name", "Shop"); code != 0 {
		t.Fatalf("project: %d %q", code, errOut)
	}
	if code, _, errOut := f.run(`{"todos":[{"ref":"ci","title":"Make CI faster"},{"ref":"deps","title":"Update the dependencies"}]}`, "todo", "sync", "-f", "-"); code != 0 {
		t.Fatalf("todo sync: %d %q", code, errOut)
	}
	both := func(after string) {
		t.Helper()
		if _, out, _ := f.run("", "todo"); !strings.Contains(out, "Make CI faster") || !strings.Contains(out, "Update the dependencies") {
			t.Fatalf("%s removed todos:\n%s", after, out)
		}
	}
	for name, c := range map[string]struct {
		in   string
		args []string
		says string
	}{
		"an empty list":                     {`{"todos":[]}`, []string{"--prune"}, "aipm todo rm"},
		"an empty list that says prune":     {`{"todos":[],"prune":true}`, nil, "aipm todo rm"},
		"the wrong key":                     {`{"items":[{"ref":"ci","title":"Make CI faster"}]}`, []string{"--prune"}, `unknown key "items"`},
		"no list":                           {`{"todos":null}`, []string{"--prune"}, `no "todos"`},
		"a flag that is neither on nor off": {`{"todos":[{"ref":"ci","title":"Make CI faster"}]}`, []string{"--prune=perhaps"}, "--prune"},
	} {
		code, out, errOut := f.run(c.in, append([]string{"todo", "sync", "-f", "-"}, c.args...)...)
		if code != 1 || !strings.Contains(errOut, c.says) {
			t.Errorf("%s: %d %q %q, want %q", name, code, out, errOut, c.says)
		}
		both(name)
	}
	if code, _, errOut := f.run(`{"todos":[]}`, "todo", "sync", "-f", "-"); code != 0 {
		t.Fatalf("an empty list that removes nothing is harmless: %d %q", code, errOut)
	}
	if code, _, errOut := f.run(`{"todos":[{"ref":"ci","title":"Make CI faster"}]}`, "todo", "sync", "-f", "-", "--prune=false"); code != 0 {
		t.Fatalf("todo sync --prune=false: %d %q", code, errOut)
	}
	both("--prune=false")
	if code, out, errOut := f.run(`{"todos":[{"ref":"ci","title":"Make CI faster"}]}`, "todo", "sync", "-f", "-", "--prune"); code != 0 || !strings.Contains(out, "1 todos") {
		t.Fatalf("pruning with a list still works: %d %q %q", code, out, errOut)
	}
}

// The tools refuse what they do not know as well, and an empty list that would prune all.
func TestMCPToolsRefuseUnknownArgumentsAndAnEmptyPrune(t *testing.T) {
	f := newFixture(t)
	cs := connectMCP(t, f, f.dir)
	if _, isErr := call(t, cs, "project_open", map[string]any{"name": "Shop"}); isErr {
		t.Fatal("project_open failed")
	}
	if text, isErr := call(t, cs, "todo_sync", map[string]any{"todos": []any{map[string]any{"ref": "ci", "title": "Make CI faster"}}}); isErr {
		t.Fatalf("todo_sync: %q", text)
	}
	item := map[string]any{"ref": "M1", "title": "Schema changes"}
	for name, c := range map[string]struct {
		tool string
		args map[string]any
		says string
	}{
		"a plan with items":      {"plan_submit", map[string]any{"title": "Stripe migration", "items": []any{item}}, "items"},
		"a module with children": {"plan_submit", map[string]any{"title": "Stripe migration", "modules": []any{map[string]any{"ref": "M1", "title": "Schema changes", "children": []any{item}}}}, "children"},
		"a todo list with items": {"todo_sync", map[string]any{"items": []any{item}, "prune": true}, "items"},
		"a todo with every":      {"todo_sync", map[string]any{"todos": []any{map[string]any{"ref": "ci", "title": "Make CI faster", "every": "weekly"}}}, "every"},
		"an empty prune":         {"todo_sync", map[string]any{"todos": []any{}, "prune": true}, "todo_update"},
	} {
		// Arguments that do not fit the tool are refused before it runs, as an error of the call.
		var text string
		isErr := true
		if res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: c.tool, Arguments: c.args}); err != nil {
			text = err.Error()
		} else {
			text, isErr = res.Content[0].(*mcp.TextContent).Text, res.IsError
		}
		if !isErr || !strings.Contains(text, c.says) || strings.Contains(text, "aipm todo") || strings.Contains(text, "--prune") {
			t.Errorf("%s: %v %q, want an error that says %q in the words of the tools", name, isErr, text, c.says)
		}
	}
	if text, _ := call(t, cs, "todo_list", nil); !strings.Contains(text, "Make CI faster") {
		t.Fatalf("the mirrored todo is gone: %q", text)
	}
}
