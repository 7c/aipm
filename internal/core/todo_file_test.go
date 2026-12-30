package core

import (
	"strings"
	"testing"

	"github.com/7c/aipm/internal/api/gen"
)

// The list an agent mirrors is the main copy (its TODO.md): what AIPM has follows it, except
// for what the human did on the board and the list does not say yet.

func syncTodos(t *testing.T, s *Service, project string, prune bool, who Caller, entries ...gen.TodoSyncEntry) map[string]gen.Todo {
	t.Helper()
	list, err := s.SyncTodos(ctx, project, gen.TodoSync{Todos: entries, Prune: &prune}, who)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]gen.Todo{}
	for _, td := range list {
		out[td.Code] = td
	}
	return out
}

func TestAMirrorFindsATodoByItsCode(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Make CI faster"}, asAgentA)                     // T1
	addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Call the bank"}, asHuman)                       // T2
	addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Write the guide", Ref: ptr("guide")}, asAgentA) // T3

	got := syncTodos(t, s, p.Handle, false, asAgentA,
		gen.TodoSyncEntry{Ref: "T1", Title: "Make CI twice as fast"},
		gen.TodoSyncEntry{Ref: "t2", Title: "Call the bank today", Done: ptr(true)},
		gen.TodoSyncEntry{Ref: "T3", Title: "Write the guide", Done: ptr(true)})
	if !got["T1"].Listed || !got["T2"].Listed {
		t.Fatalf("todos a list has are marked as listed: %+v", got)
	}
	if loose := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Only on the board"}, asHuman); loose.Listed {
		t.Fatal("a todo no list had is not listed")
	} else if err := s.DeleteTodo(ctx, loose.Id, asHuman); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got["T1"].Title != "Make CI twice as fast" || got["T3"].State != gen.TodoStateDone || *got["T3"].Ref != "guide" {
		t.Fatalf("todos named by their code: %+v", got)
	}
	// What the human wrote for themselves keeps their words; it may be ticked off from the list.
	if got["T2"].Title != "Call the bank" || got["T2"].State != gen.TodoStateDone {
		t.Fatalf("what the human wrote for themselves keeps their words, and is ticked off: %+v", got["T2"])
	}
	// One todo, named in two ways.
	_, err := s.SyncTodos(ctx, p.Handle, gen.TodoSync{Todos: []gen.TodoSyncEntry{{Ref: "guide", Title: "Write the guide"}, {Ref: "T3", Title: "Write it"}}}, asAgentA)
	if err == nil || !strings.Contains(err.Error(), "Write the guide (T3)") {
		t.Fatalf("a todo that is in the list twice: %v", err)
	}
	// With prune, a todo that was in the list by its code goes when it is gone from the list.
	got = syncTodos(t, s, p.Handle, true, asAgentA, gen.TodoSyncEntry{Ref: "T3", Title: "Write the guide"})
	if len(got) != 2 || got["T3"].Code == "" || got["T2"].Code == "" {
		t.Fatalf("after pruning: %+v", got)
	}
	// It comes back, with its code, when the list has it again.
	got = syncTodos(t, s, p.Handle, false, asAgentA, gen.TodoSyncEntry{Ref: "T1", Title: "Make CI faster"})
	if len(got) != 3 || got["T1"].Title != "Make CI faster" {
		t.Fatalf("a line that is back: %+v", got)
	}
}

func TestAMirrorRestoresALostListWithItsCodes(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	got := syncTodos(t, s, p.Handle, false, asAgentA,
		gen.TodoSyncEntry{Ref: "new", Title: "Just added to the file"},
		gen.TodoSyncEntry{Ref: "T9", Title: "Make CI faster"},
		gen.TodoSyncEntry{Ref: "T4", Title: "Give me the staging key", Owner: ptr("human"), Notes: ptr(testWhy)},
		gen.TodoSyncEntry{Ref: "T7", Title: "Write the guide", Done: ptr(true)},
		// What was finished comes back finished, for the human as for agents.
		gen.TodoSyncEntry{Ref: "T8", Title: "Approve the budget", Owner: ptr("human"), Notes: ptr(testWhy), Done: ptr(true)})
	if len(got) != 5 || got["T9"].Title != "Make CI faster" || got["T4"].Owner != "human" || got["T7"].State != gen.TodoStateDone ||
		got["T8"].Owner != "human" || got["T8"].State != gen.TodoStateDone {
		t.Fatalf("restored: %+v", got)
	}
	if got["T10"].Title != "Just added to the file" {
		t.Fatalf("a new todo must not take a code the list uses: %+v", got)
	}
	if next := addTodo(t, s, p.Handle, gen.TodoCreate{Title: "Call the bank"}, asHuman); next.Code != "T11" {
		t.Fatalf("the next code is %s, want T11", next.Code)
	}
}

func TestAMirrorKeepsWhatTheHumanChanged(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	list := []gen.TodoSyncEntry{
		{Ref: "T1", Title: "Make CI faster"},
		{Ref: "T2", Title: "Write the guide", Done: ptr(false)},
		{Ref: "T3", Title: "Remove the old importer", Done: ptr(true)},
		{Ref: "T4", Title: "Update the dependencies", Recurrence: &gen.TodoRecurrence{Every: 1, Unit: gen.Week}},
		{Ref: "own-key", Title: "Try the new linter"},
	}
	first := syncTodos(t, s, p.Handle, false, asAgentA, list...)
	human := func(code string, in gen.TodoPatch) {
		t.Helper()
		if _, err := s.UpdateTodo(ctx, first[code].Id, in, asHuman); err != nil {
			t.Fatal(err)
		}
	}
	human("T1", gen.TodoPatch{Title: ptr("Make CI faster on Mondays")})
	human("T2", gen.TodoPatch{Done: ptr(true)})
	human("T3", gen.TodoPatch{Done: ptr(false)})
	human("T4", gen.TodoPatch{Done: ptr(true)})
	if err := s.DeleteTodo(ctx, first["T5"].Id, asHuman); err != nil {
		t.Fatal(err)
	}

	for range 2 { // not the first time, and not the second time either
		got := syncTodos(t, s, p.Handle, false, asAgentA, list...)
		if got["T1"].Title != "Make CI faster on Mondays" || got["T2"].State != gen.TodoStateDone || got["T3"].State != gen.TodoStateOpen ||
			got["T4"].State != gen.TodoStateResting {
			t.Fatalf("a mirror undid what the human did: %+v", got)
		}
		if len(got) != 4 {
			t.Fatalf("a mirror brought back what the human removed: %+v", got)
		}
	}
	// A round the human ticked off says nothing about the words: the list may still change them.
	if got := syncTodos(t, s, p.Handle, false, asAgentA, gen.TodoSyncEntry{Ref: "T4", Title: "Update all dependencies"}); got["T4"].Title != "Update all dependencies" {
		t.Fatalf("after a round: %+v", got["T4"])
	}
	// Once the list says what the human did, it counts again.
	syncTodos(t, s, p.Handle, false, asAgentA, gen.TodoSyncEntry{Ref: "T1", Title: "Make CI faster on Mondays"})
	if got := syncTodos(t, s, p.Handle, false, asAgentA, gen.TodoSyncEntry{Ref: "T1", Title: "Make CI faster every day"}); got["T1"].Title != "Make CI faster every day" {
		t.Fatalf("the list has the human's words and then changes them: %+v", got["T1"])
	}
	// Both sides changed a part: the board keeps its version of that part and takes the others.
	human("T4", gen.TodoPatch{Title: ptr("Update the dependencies on Mondays")})
	if got := syncTodos(t, s, p.Handle, false, asAgentA, gen.TodoSyncEntry{Ref: "T4", Title: "Update everything", Notes: ptr("Go and npm")}); got["T4"].Title != "Update the dependencies on Mondays" || got["T4"].Notes != "Go and npm" {
		t.Fatalf("changed on both sides: %+v", got["T4"])
	}
	// What the list ticks off or opens again counts here when it is new in the list.
	if got := syncTodos(t, s, p.Handle, false, asAgentA, gen.TodoSyncEntry{Ref: "T3", Title: "Remove the old importer", Done: ptr(false)}); got["T3"].State != gen.TodoStateOpen {
		t.Fatalf("the list now says what the human did: %+v", got["T3"])
	}
	if got := syncTodos(t, s, p.Handle, false, asAgentA, gen.TodoSyncEntry{Ref: "T3", Title: "Remove the old importer", Done: ptr(true)}); got["T3"].State != gen.TodoStateDone {
		t.Fatalf("finished in the list: %+v", got["T3"])
	}
	if got := syncTodos(t, s, p.Handle, false, asAgentA, gen.TodoSyncEntry{Ref: "T3", Title: "Remove the old importer", Done: ptr(false)}); got["T3"].State != gen.TodoStateOpen {
		t.Fatalf("opened again in the list: %+v", got["T3"])
	}
	// A person who mirrors their own list means what it says.
	human("T1", gen.TodoPatch{Title: ptr("Make CI faster at night")})
	if got := syncTodos(t, s, p.Handle, false, asHuman, gen.TodoSyncEntry{Ref: "T1", Title: "Make CI faster"}); got["T1"].Title != "Make CI faster" {
		t.Fatalf("mirrored by the human: %+v", got["T1"])
	}
}
