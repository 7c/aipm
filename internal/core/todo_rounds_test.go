package core

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

func todoRounds(t *testing.T, s *Service, project string) gen.Rounds {
	t.Helper()
	r, err := s.GetTodoRounds(ctx, project)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// asked names what the stops are about: each todo as project/code, those of one stop joined by +.
func asked(t *testing.T, r gen.Rounds) string {
	t.Helper()
	names := []string{}
	for _, st := range r.Stops {
		if st.Kind != gen.OpenTodo || st.Todos == nil || len(*st.Todos) == 0 {
			t.Fatalf("every stop is about todos: %+v", st)
		}
		of := []string{}
		for _, td := range *st.Todos {
			of = append(of, td.Metadata["in"]+"/"+td.Code)
		}
		names = append(names, strings.Join(of, "+"))
	}
	return strings.Join(names, " ")
}

func TestTheRoundOfTodosGoesThroughEveryOpenTodoOfTheHuman(t *testing.T) {
	s, clock := newTestService(t)
	add := func(project string, in gen.TodoCreate) gen.Todo {
		t.Helper()
		clock.advance(time.Minute)
		if in.Owner == nil {
			in.Owner = ptr("human")
		}
		in.Metadata = &map[string]string{"in": project}
		return addTodo(t, s, mustProject(t, s, "/opt/"+project).Handle, in, asAgentA)
	}
	due := clock.now().Add(48 * time.Hour)
	add("shop", gen.TodoCreate{Title: "Give the mail/letter template for the welcome page"})
	shopKey := add("shop", gen.TodoCreate{Title: "Put the payment key into .env"})
	add("shop", gen.TodoCreate{Title: "Update the dependencies", Owner: ptr("ai")})
	done := add("shop", gen.TodoCreate{Title: "Look at the staging site"})
	tickOff(t, s, done.Id, true, asHuman)
	add("blog", gen.TodoCreate{Title: "Choose a letter or mail template if greetings are wanted"})
	add("blog", gen.TodoCreate{Title: "Renew the domain", DueAt: &due})
	add("blog", gen.TodoCreate{Title: "Put the comments behind a login?"})
	chosen := add("shop", gen.TodoCreate{Title: "Choose a colour for the button"})

	// What several projects ask for is one stop; then what is due, then project by project.
	r := todoRounds(t, s, "")
	if got, want := asked(t, r), "shop/T1+blog/T1 blog/T2 shop/T2 shop/T5 blog/T3"; got != want {
		t.Fatalf("the round:\n got %s\nwant %s", got, want)
	}
	if r.Todos != 6 || r.Snoozed != 0 {
		t.Errorf("it goes through 6 todos: %d, %d put off", r.Todos, r.Snoozed)
	}
	st := r.Stops[2]
	if st.Id != "open:"+shopKey.Id || st.Title != shopKey.Title || st.ProjectName != "shop" || deref(st.Agent, "") != "claude" ||
		st.Url != "/p/"+st.ProjectHandle+"/todos" || st.WaitingSeconds < 60 {
		t.Errorf("a stop: %+v", st)
	}

	// An agent's answer comes first. What waits on an agent's answer is left out for a week.
	answerTodo(t, s, chosen.Id, gen.TodoPatch{Reply: ptr("Which button?")}, asHuman)
	answerTodo(t, s, chosen.Id, gen.TodoPatch{Reply: ptr("The one to pay")}, asAgentA)
	answerTodo(t, s, shopKey.Id, gen.TodoPatch{Reply: ptr("Which key?")}, asHuman)
	r = todoRounds(t, s, "")
	if got, want := asked(t, r), "shop/T5 shop/T1+blog/T1 blog/T2 blog/T3"; got != want {
		t.Errorf("after two replies:\n got %s\nwant %s", got, want)
	}
	clock.advance(7*24*time.Hour + time.Minute)
	if got := asked(t, todoRounds(t, s, "")); !strings.Contains(got, "shop/T2") {
		t.Errorf("no agent answered in a week, so the human sees it again: %s", got)
	}

	// One project alone: its own todos, and nothing is answered for another project by the way.
	shop := mustProject(t, s, "/opt/shop")
	if got, want := asked(t, todoRounds(t, s, shop.Handle)), "shop/T5 shop/T1 shop/T2"; got != want {
		t.Errorf("only the shop:\n got %s\nwant %s", got, want)
	}
	if _, err := s.GetTodoRounds(ctx, "0xfffff"); err == nil {
		t.Error("a project that is not there")
	}

	// The round of what needs the human says how many todos there are besides.
	all, err := s.GetRounds(ctx)
	if err != nil || all.Todos != 6 {
		t.Errorf("the other round counts them: %d %v", all.Todos, err)
	}
	if _, err := s.PatchProject(ctx, shop.Handle, gen.ProjectPatch{Archived: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	if got, want := asked(t, todoRounds(t, s, "")), "blog/T2 blog/T1 blog/T3"; got != want {
		t.Errorf("an archived project asks nothing:\n got %s\nwant %s", got, want)
	}
}

func TestTheHumanPutsATodoOff(t *testing.T) {
	s, clock, p, _, todos := waitingShop(t)
	in := func(code string) bool {
		t.Helper()
		for _, st := range todoRounds(t, s, p.Handle).Stops {
			if codes(st.Todos) == "["+code+"]" {
				return true
			}
		}
		return false
	}
	if !in("T5") {
		t.Fatal("T5 is open")
	}
	td := answerTodo(t, s, todos["T5"].Id, gen.TodoPatch{LaterDays: ptr(7)}, asHuman)
	if td.State != gen.TodoStateOpen || td.LaterUntil == nil || !near(int64(td.LaterUntil.Sub(clock.now()).Seconds()), 7*24*time.Hour) {
		t.Fatalf("put off for a week it stays open: %+v", td)
	}
	if r := todoRounds(t, s, p.Handle); in("T5") || r.Snoozed != 1 {
		t.Errorf("the round leaves it out and counts it: %d", r.Snoozed)
	}
	if n := len(messagesOf(t, s, p.Handle, gen.MessageKindTodo)); n != 0 {
		t.Errorf("no agent has to hear of it: %d messages", n)
	}
	clock.advance(7*24*time.Hour + time.Second)
	if !in("T5") {
		t.Error("after a week it is back")
	}
	if td := todoState(t, s, todos["T5"].Id); td.LaterUntil != nil {
		t.Errorf("a time that has passed says nothing any more: %v", td.LaterUntil)
	}

	// Taken back by hand, by an agent's answer, and by finishing it.
	later := func() {
		t.Helper()
		answerTodo(t, s, todos["T5"].Id, gen.TodoPatch{LaterDays: ptr(30)}, asHuman)
		if in("T5") {
			t.Fatal("put off")
		}
	}
	later()
	answerTodo(t, s, todos["T5"].Id, gen.TodoPatch{LaterDays: ptr(0)}, asHuman)
	if !in("T5") {
		t.Error("0 days: back at once")
	}
	answerTodo(t, s, todos["T5"].Id, gen.TodoPatch{Reply: ptr("Which one?")}, asHuman)
	answerTodo(t, s, todos["T5"].Id, gen.TodoPatch{Reply: ptr("The wildcard")}, asAgentA)
	later()
	r, err := s.GetRounds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range r.Stops {
		if st.Kind == gen.TodoAnswered {
			t.Errorf("an answer that was put off does not ask again: %+v", st)
		}
	}
	answerTodo(t, s, todos["T5"].Id, gen.TodoPatch{Reply: ptr("It runs out tomorrow")}, asAgentA)
	if !in("T5") {
		t.Error("an agent's new words bring it back")
	}
	later()
	tickOff(t, s, todos["T5"].Id, true, asHuman)
	tickOff(t, s, todos["T5"].Id, false, asHuman)
	if td := todoState(t, s, todos["T5"].Id); td.LaterUntil != nil {
		t.Errorf("finished and reopened, it is not put off any more: %v", td.LaterUntil)
	}

	for name, try := range map[string]func() error{
		"an agent": func() error {
			_, err := s.UpdateTodo(ctx, todos["T5"].Id, gen.TodoPatch{LaterDays: ptr(7)}, asAgentA)
			return err
		},
		"more than a year": func() error {
			_, err := s.UpdateTodo(ctx, todos["T5"].Id, gen.TodoPatch{LaterDays: ptr(366)}, asHuman)
			return err
		},
		"a time in the past": func() error {
			_, err := s.UpdateTodo(ctx, todos["T5"].Id, gen.TodoPatch{LaterDays: ptr(-1)}, asHuman)
			return err
		},
		"a finished todo": func() error {
			_, err := s.UpdateTodo(ctx, todos["T4"].Id, gen.TodoPatch{LaterDays: ptr(7)}, asHuman)
			return err
		},
	} {
		if try() == nil {
			t.Errorf("%s cannot be put off or put one off", name)
		}
	}
}

func TestTheSameRequestOfSeveralProjects(t *testing.T) {
	for _, c := range []struct {
		a, b string
		same bool
	}{
		{"Give the mail/letter template for the welcome page", "Choose a letter or mail template if greetings are wanted", true},
		{"Give the mail/letter template for shop & invoice greetings", "Give mail/letter template (letter.html) for the club greetings", true},
		{"Give the test shop's coupon code", "Test shop coupon codes", true},
		{"Answer the open questions about the tea menu", "Answer the open questions about the opening hours", false},
		{"Decide: delete the old menu pictures", "Decide on the old flyer: print or delete", false},
		{"Give the table list (name, room, seats, floor, waiter)", "Name a room for the late guests", false},
		{"Make the garden door lockable from inside only", "Kitchen plan: make the cellar and garden gate lockable from inside (or the hall side) only", false},
		{"Look at the staging site", "Look at the staging site", false}, // each has its own
		{"Go", "Go", false},
		{"", "", false},
	} {
		if got := sameRequest(titleWords(c.a), titleWords(c.b)); got != c.same {
			t.Errorf("%q and %q: same request %v, want %v", c.a, c.b, got, c.same)
		}
	}
}

func BenchmarkTheRoundOfManyTodos(b *testing.B) {
	todos := make([]gen.Todo, 500)
	for i := range todos {
		todos[i] = gen.Todo{Id: fmt.Sprint(i), ProjectId: fmt.Sprint(i % 20), Title: fmt.Sprintf("Decide what the billing service %d does with case %d of the old database", i, i%37)}
	}
	for i := 0; i < b.N; i++ {
		groupRequests(todos)
	}
}
