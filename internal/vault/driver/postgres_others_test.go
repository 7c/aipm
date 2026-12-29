package driver

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// What an account may do is taken from it owner by owner, in turns: rights, and what is given to it by itself
// when it is made later.
func TestTheOwnersOfThingsTakeTurns(t *testing.T) {
	asTheyCome := func(int, func(int, int)) {}
	said := func(turn [][]string) string {
		var out []string
		for _, one := range turn {
			out = append(out, one[0]+" "+one[1])
		}
		return strings.Join(out, "; ")
	}
	rows := [][]string{{"REVOKE ALL ON TABLE", "public.orders", "10"}, {"", "for role ann in schema app on tables", "10"}, {"REVOKE ALL ON SCHEMA", "public", "10"}}
	for n := range 250 { // somebody else's, with numbers of their choice: they would come first by number
		rows = append(rows, []string{"REVOKE ALL ON LARGE OBJECT", fmt.Sprint(n + 1), "16500"})
	}
	rows = append(rows, []string{"ALTER DEFAULT PRIVILEGES", "FOR ROLE postgres IN SCHEMA app REVOKE ALL ON TABLES", "10"})
	got := pgTurns(rows, 100, asTheyCome)
	if len(got) != 4 || said(got[0]) != "REVOKE ALL ON TABLE public.orders; REVOKE ALL ON SCHEMA public; ALTER DEFAULT PRIVILEGES FOR ROLE postgres IN SCHEMA app REVOKE ALL ON TABLES" {
		t.Fatalf("the first turn is all of the first owner, without the row that has no beginning: %d turns, %v", len(got), got[0])
	}
	for i, want := range []struct {
		first, last string
		many        int
	}{{"1", "100", 100}, {"101", "200", 100}, {"201", "250", 50}} {
		if turn := got[i+1]; len(turn) != want.many || said(turn[:1]) != "REVOKE ALL ON LARGE OBJECT "+want.first || said(turn[len(turn)-1:]) != "REVOKE ALL ON LARGE OBJECT "+want.last {
			t.Errorf("turn %d: %d things, from %s to %s", i+1, len(turn), said(turn[:1]), said(turn[len(turn)-1:]))
		}
	}
	// With two owners of many things, neither waits for all of the other one's.
	rows = nil
	for _, owner := range []string{"16500", "16600"} {
		for n := range 150 {
			rows = append(rows, []string{"REVOKE ALL ON TABLE", "of_" + owner + ".t" + fmt.Sprint(n), owner})
		}
	}
	got = pgTurns(rows, 100, asTheyCome)
	if len(got) != 4 || got[0][0][1] != "of_16500.t0" || got[1][0][1] != "of_16600.t0" || len(got[2]) != 50 || got[3][49][1] != "of_16600.t149" {
		t.Errorf("two owners do not take turns: %d turns", len(got))
	}
	// Who is first is mixed, and they take turns all the same.
	theOtherWay := func(n int, swap func(i, j int)) {
		for i := range n / 2 {
			swap(i, n-1-i)
		}
	}
	if got = pgTurns(rows, 100, theOtherWay); len(got) != 4 || got[0][0][1] != "of_16600.t0" || got[1][0][1] != "of_16500.t0" || got[2][0][1] != "of_16600.t100" {
		t.Errorf("the order of the owners is not the mixed one: %s, %s, %s", got[0][0][1], got[1][0][1], got[2][0][1])
	}
	// One at a time, as for what did not go with a hundred others: one of each owner, again and again.
	rows = [][]string{{"REVOKE ALL ON TABLE", "a1", "1"}, {"REVOKE ALL ON TABLE", "a2", "1"}, {"REVOKE ALL ON TABLE", "b1", "2"}, {"REVOKE ALL ON TABLE", "a3", "1"}}
	var order []string
	for _, turn := range pgTurns(rows, 1, asTheyCome) {
		if len(turn) != 1 {
			t.Fatalf("a turn of one has %d", len(turn))
		}
		order = append(order, turn[0][1])
	}
	if got := strings.Join(order, " "); got != "a1 b1 a2 a3" {
		t.Errorf("one at a time, the order is %s", got)
	}
}

// What a transaction that is not over is changing is put apart from what is free, and an owner's defaults
// stand before its rights.
func TestWhatIsBeingChangedIsPutApart(t *testing.T) {
	rights := [][]string{{"TABLE", "public.orders", "10 0", "16400"}, {"LARGE OBJECT", "7", "16500 743", "7"}, {"", "something else", "10 0", "1"},
		{"SCHEMA", "app", "16500 800", "2200"},              // 800 was given up
		{"TABLE", "public.people", "10 0 0 812 0", "16410"}} // nobody is at the table, somebody at one of its columns
	defaults := [][]string{{"FOR ROLE postgres IN SCHEMA app REVOKE ALL ON TABLES", "10 0"}, {"FOR ROLE ann REVOKE ALL ON TABLES", "16500 743"}, {"", "0 0"}}
	free, busy := pgApart(rights, defaults, map[string]bool{"743": true, "812": true, "800": false})
	said := func(rows [][]string) string {
		var out []string
		for _, one := range rows {
			out = append(out, strings.Join(one, " | "))
		}
		return strings.Join(out, "\n")
	}
	if got, want := said(free), "ALTER DEFAULT PRIVILEGES | FOR ROLE postgres IN SCHEMA app REVOKE ALL ON TABLES | 10\n |  | 0\nREVOKE ALL ON TABLE | public.orders | 10\n | something else | 10\nREVOKE ALL ON SCHEMA | app | 16500"; got != want {
		t.Errorf("free:\n%s", got)
	}
	if got, want := said(busy), "ALTER DEFAULT PRIVILEGES | FOR ROLE ann REVOKE ALL ON TABLES | 16500\nREVOKE ALL ON LARGE OBJECT | 7 | 16500\nREVOKE ALL ON TABLE | public.people | 10"; got != want {
		t.Errorf("busy:\n%s", got)
	}
	// In its owner's turn, the default is the first thing to go.
	turns := pgTurns(free, 100, func(int, func(int, int)) {})
	if len(turns) == 0 || turns[0][0][0] != "ALTER DEFAULT PRIVILEGES" || turns[0][0][1] != "FOR ROLE postgres IN SCHEMA app REVOKE ALL ON TABLES" {
		t.Errorf("the default does not go first: %v", turns)
	}
	if free, busy = pgApart(rights, defaults, nil); len(busy) != 0 || len(free) != 8 {
		t.Errorf("nobody is at anything, and %d things are put apart", len(busy))
	}
}

// A row has half of the number of the transaction that changed it last. The whole is made from the number
// of the next transaction, also after the numbers have begun anew.
func TestTheWholeNumberOfATransaction(t *testing.T) {
	const anew = int64(1) << 32
	for _, c := range []struct {
		name       string
		next, half int64
		whole      int64
		began      bool
	}{
		{"nobody", 800, 0, 0, false},
		{"a while ago", 800, 743, 743, false},
		{"the one before the next", 800, 799, 799, false},
		{"began since the vault asked", 800, 800, 0, true},
		{"began a little later", 800, 805, 0, true},
		{"no transaction has that number yet, and none had", 800, 4_200_000_000, 0, false},
		{"after the numbers began anew, a while ago", anew + 50_000_000, 49_999_000, anew + 49_999_000, false},
		{"after the numbers began anew, from before that", anew + 50_000_000, 4_200_000_000, 4_200_000_000, false},
		{"after the numbers began anew, since the vault asked", anew + 50_000_000, 50_000_010, 0, true},
		{"just before they begin anew", anew - 5, 4_294_967_000, 4_294_967_000, false},
		{"the first ones of all are the server's own", 800, 2, 0, false},
	} {
		if whole, began := pgWhole(c.next, c.half); whole != c.whole || began != c.began {
			t.Errorf("%s: next is %d, the row has %d: whole %d, began since %v", c.name, c.next, c.half, whole, began)
		}
	}
}

// What is tried one by one comes in another order with each try, but a default still before a right.
func TestDefaultsStayBeforeRightsWhenMixed(t *testing.T) {
	theOtherWay := func(n int, swap func(i, j int)) {
		for i := range n / 2 {
			swap(i, n-1-i)
		}
	}
	rows := [][]string{{"REVOKE ALL ON TABLE", "r1", "10"}, {pgDefault, "d1", "10"}, {"REVOKE ALL ON TABLE", "r2", "10"}, {pgDefault, "d2", "10"}}
	var order []string
	for _, one := range pgMixed(rows, theOtherWay) {
		order = append(order, one[1])
	}
	if got := strings.Join(order, " "); got != "d2 d1 r2 r1" {
		t.Errorf("mixed the other way round, the order is %s", got)
	}
	if rows[0][1] != "r1" || rows[3][1] != "d2" {
		t.Error("the rows that were given are in another order now")
	}
}

// The turns of several owners go in one statement as long as they fit.
func TestTurnsAreSentTogetherAsLongAsTheyFit(t *testing.T) {
	turn := func(many int) [][]string { return make([][]string, many) }
	var sizes []string
	for _, pack := range pgPacked([][][]string{turn(5), turn(5), turn(100), turn(3), turn(97), turn(2), turn(60), turn(60)}, 100) {
		var of []string
		for _, one := range pack {
			of = append(of, fmt.Sprint(len(one)))
		}
		sizes = append(sizes, strings.Join(of, "+"))
	}
	if got := strings.Join(sizes, " "); got != "5+5 100 3+97 2+60 60" {
		t.Errorf("they are sent as %s", got)
	}
	if pgPacked(nil, 100) != nil {
		t.Error("nothing is sent as something")
	}
}

// Deleting piece by piece begins at another thing with each try, and goes round all of them from there.
func TestTheWayRoundAllThingsFromOneOfThem(t *testing.T) {
	for _, c := range []struct {
		low, start, high uint64
		any              bool
		want             string
	}{{0, 0, 0, false, "[]"}, {7, 7, 7, true, "[[7 7]]"}, {10, 10, 90, true, "[[10 90]]"}, {10, 40, 90, true, "[[40 90] [10 39]]"}, {10, 90, 90, true, "[[90 90] [10 89]]"}, {0, 0, 5, true, "[[0 5]]"}} {
		if got := fmt.Sprint(pgRound(c.low, c.start, c.high, c.any)); got != c.want {
			t.Errorf("from %d to %d, beginning at %d: %s", c.low, c.high, c.start, got)
		}
	}
}

// What kept a thing is said also when there was no time for all of them.
func TestWhatDeletingPieceByPieceSaysAtItsEnd(t *testing.T) {
	late := errors.New("there was no time to delete all that it made. That goes on with the next try")
	denied := &pgconn.PgError{Code: "42501", Message: "permission denied for schema s"}
	full := &pgconn.PgError{Code: "53200", Message: "out of shared memory"}
	if err := pgAtItsEnd(nil, nil); err != nil {
		t.Errorf("nothing was wrong: %v", err)
	}
	if err := pgAtItsEnd(nil, late); !errors.Is(err, late) {
		t.Errorf("no time: %v", err)
	}
	if err := pgAtItsEnd(denied, nil); err == nil || !strings.Contains(err.Error(), "permission denied for schema s") || !strings.Contains(err.Error(), "Let the admin user in there") {
		t.Errorf("the admin may not get there: %v", err)
	}
	if err := pgAtItsEnd(denied, late); err == nil || !strings.Contains(err.Error(), "Let the admin user in there") || !errors.Is(err, late) {
		t.Errorf("the admin may not get there, and there was no time: %v", err)
	}
	if err := pgAtItsEnd(full, late); !errors.Is(err, full) || !errors.Is(err, late) || strings.Contains(err.Error(), "admin user") {
		t.Errorf("one thing was too much, and there was no time: %v", err)
	}
}

// How long a statement may wait for somebody, and run in all, comes from its way and from what the call has
// left. To delete all at once has half of the time before the last steps, so that the pieces have theirs;
// a last step has the time up to the answer. Never nothing.
func TestHowLongAStatementMayTake(t *testing.T) {
	for _, c := range []struct {
		name         string
		way          pgWay
		left         time.Duration
		limited      bool
		each, atMost string
	}{
		{"a call without an end", pgSay, 0, false, "3000", "60000"},
		{"all at once, with much time", pgSay, 200 * time.Second, true, "3000", "60000"},
		{"all at once in a call of the vault", pgSay, 27 * time.Second, true, "3000", "9500"},
		{"all at once after somebody was in the way", pgSaySoon, 27 * time.Second, true, "300", "9500"},
		{"all at once when the call is nearly over", pgSay, 5 * time.Second, true, "500", "500"},
		{"a last step with time", pgEnd, 27 * time.Second, true, "3000", "5000"},
		{"a last step with little time", pgEnd, 4 * time.Second, true, "2000", "2000"},
		{"a last step when the call is up", pgEnd, time.Second, true, "500", "500"},
	} {
		if each, atMost := c.way.within(c.left, c.limited); each != c.each || atMost != c.atMost {
			t.Errorf("%s: it waits %s ms for one and %s ms in all, not %s and %s", c.name, each, atMost, c.each, c.atMost)
		}
	}
}

// A statement of the pieces has as long as they have, and never nothing. Several at once have half of it,
// each its part, as the server counts the time for each: with too little for that they are not sent together.
func TestHowLongAPieceMayTake(t *testing.T) {
	for _, c := range []struct {
		left time.Duration
		part int64
		ms   string
		any  bool
	}{
		{16 * time.Second, 1, "16000", true}, {200 * time.Millisecond, 1, "500", true}, {-3 * time.Second, 1, "500", true}, // one by itself
		{8500 * time.Millisecond, 2, "4250", true}, // one statement for many, such as a thousand large objects
		{8500 * time.Millisecond, 12, "708", true}, // six statements together
		{time.Second, 200, "5", false},             // a hundred statements, and a second left
		{-3 * time.Second, 2, "-1500", false},      // no time left
	} {
		if ms, any := pgPiece(c.left, c.part); ms != c.ms || any != c.any {
			t.Errorf("with %s left, one of %d parts has %s ms (%v) and not %s (%v)", c.left, c.part, ms, any, c.ms, c.any)
		}
	}
}

// What is said of an account that is still there begins with whether it can sign in, as the server says now.
func TestWhatIsSaidOfAnAccountThatIsStillThere(t *testing.T) {
	left := errors.New("something of it is left in shop: a transaction that is not finished uses it")
	held := errors.New("somebody else is about to change this account")
	if said := pgStill("aipm_x_live0001", "false", held, left, nil, false).Error(); !strings.HasPrefix(said, "it can no longer sign in, but something of it is left in shop") {
		t.Errorf("it was locked later on: %s", said)
	}
	if said := pgStill("aipm_x_live0001", "false", nil, nil, nil, true).Error(); said != "it can no longer sign in, but the account aipm_x_live0001 is still there" {
		t.Errorf("nothing but its name: %s", said)
	}
	if said := pgStill("aipm_x_live0001", "true", held, left, nil, false).Error(); !strings.HasPrefix(said, "somebody else is about to change this account. And something of it is left") {
		t.Errorf("it could not be locked: %s", said)
	}
	if said := pgStill("aipm_x_live0001", "true", held, nil, nil, true).Error(); !strings.HasPrefix(said, "somebody else is about to change this account. What it was given is taken away") {
		t.Errorf("it could not be locked, and has nothing left: %s", said)
	}
	// Somebody let it in again while the vault was at what it made: that it cannot sign in would be wrong.
	if said := pgStill("aipm_x_live0001", "true", nil, left, nil, false).Error(); strings.Contains(said, "can no longer sign in") || !strings.Contains(said, "it can sign in again") || !strings.Contains(said, "something of it is left in shop") {
		t.Errorf("it was locked, and somebody let it in again: %s", said)
	}
}

// The time of a call is nearly over when no more is left of it than the last steps may need.
func TestWhenTheTimeOfACallIsNearlyOver(t *testing.T) {
	if pgLate(bg) {
		t.Error("a call without an end is late")
	}
	long, stop := context.WithTimeout(bg, pgRest+5*time.Second)
	defer stop()
	if pgLate(long) {
		t.Error("a call with more time than the last steps need is late")
	}
	short, stop := context.WithTimeout(bg, pgRest-time.Second)
	defer stop()
	if !pgLate(short) {
		t.Error("a call with less time than the last steps need is not late")
	}
	over, stop := context.WithTimeout(bg, 0)
	defer stop()
	if !pgLate(over) {
		t.Error("a call whose time is up is not late")
	}
}

// The vault shows the beginning of what a driver says. Who holds something can be a long list: what is
// short, and what somebody has to do, comes before it.
func TestWhatHasToBeDoneIsSaidFirst(t *testing.T) {
	shown := func(err error) string {
		said := OneLine(err.Error())
		return said[:min(len(said), Shown)]
	}
	held := errors.New("a transaction that is not finished uses it, that of " + strings.Repeat("app_of_shop, ", 30) + "app_of_shop (SELECT pg_terminate_backend(48213)): canceling statement due to lock timeout")
	late := errors.New("there was no time to delete all that it made. That goes on with the next try")
	denied := &pgconn.PgError{Severity: "ERROR", Code: "42501", Message: "permission denied for schema " + strings.Repeat("s", 63)}
	busy := errors.New("2 connections of aipm_x_live0001 do not end")
	const todo = "Let the admin user in there, or delete that yourself"

	if said := pgAtItsEnd(denied, late).Error(); !strings.Contains(said, todo) || strings.Index(said, todo) > strings.Index(said, "permission denied") {
		t.Errorf("what to do comes after what the server said, which can be long: %s", said)
	}
	there := pgInOrder(held, pgAtItsEnd(denied, late))
	if said := shown(there); !strings.Contains(said, todo) || !strings.Contains(said, "permission denied for schema s") {
		t.Errorf("what to do is not in what the vault shows: %s", said)
	}
	if !errors.Is(there, held) || !errors.Is(there, late) {
		t.Errorf("something is left out: %v", there)
	}
	// What it is asked is another matter than how it reads: whether somebody held something decides how long
	// the vault waits in the next database, whatever else there was.
	waits := fmt.Errorf("a transaction that is not finished uses it, that of app_of_shop: %w", &pgconn.PgError{Code: "55P03", Message: "canceling statement due to lock timeout"})
	if asked := pgInOrder(waits, pgAtItsEnd(denied, late)); !pgWaited(asked) || !strings.HasPrefix(asked.Error(), "the vault may not delete") {
		t.Errorf("that somebody held it is not found any more, or what to do is not first: %v", asked)
	}
	built := &pgconn.PgError{Code: "2BP01", Message: "cannot drop desired object(s) because other objects depend on them"}
	if asked := pgInOrder(built, waits); pgWaited(asked) {
		t.Errorf("others built on it, which no waiting ends, and it counts as held: %v", asked)
	}
	if err := pgInOrder(held, nil); err == nil || err.Error() != held.Error() {
		t.Errorf("nothing but who holds it: %v", err)
	}
	if err := pgInOrder(nil, late); err == nil || err.Error() != late.Error() {
		t.Errorf("nobody holds it: %v", err)
	}
	if err := pgInOrder(nil, nil); err != nil {
		t.Errorf("nothing is left: %v", err)
	}

	in := pgStillIn(held, "crowd0")
	if said := shown(in); !strings.Contains(said, "it is still a member of crowd0") || !errors.Is(in, held) {
		t.Errorf("that it is still let into a role is not in what the vault shows: %s", said)
	}
	if err := pgStillIn(held, ""); err != held {
		t.Errorf("it is in no role: %v", err)
	}
	if err := pgStillIn(nil, "crowd0"); err != nil {
		t.Errorf("nothing is left: %v", err)
	}

	stays := pgNoSignIn(held, busy)
	if said := shown(stays); !strings.HasPrefix(said, "it can no longer sign in, but 2 connections of aipm_x_live0001 do not end") || !errors.Is(stays, held) || !errors.Is(stays, busy) {
		t.Errorf("that connections do not end is not in what the vault shows: %s", said)
	}
	if said := pgNoSignIn(held, nil).Error(); !strings.HasPrefix(said, "it can no longer sign in, but a transaction that is not finished uses it") {
		t.Errorf("no connection is left: %s", said)
	}

	on := pgUntilGone(held, nil, []string{"TABLE app.orders", "TABLE app.more"})
	if said := shown(on); !strings.Contains(said, "it goes on with rights that others gave it, such as on TABLE app.orders") || !errors.Is(on, held) {
		t.Errorf("that it goes on with rights of others is not in what the vault shows: %s", said)
	}
	if none := pgUntilGone(held, nil, nil); !strings.Contains(none.Error(), "without any rights") || strings.Contains(none.Error(), "goes on with rights") || !errors.Is(none, held) {
		t.Errorf("it has no rights left: %v", none)
	}
	// Also when there is more to say, which is the rule where it made much.
	more := pgUntilGone(held, pgAtItsEnd(denied, late), []string{"TABLE app.orders"})
	if said := shown(more); !strings.Contains(said, "it goes on with rights that others gave it, such as on TABLE app.orders") || !strings.Contains(said, todo) || !errors.Is(more, held) || !errors.Is(more, late) {
		t.Errorf("that it goes on with rights of others is not said when there is more to say: %s", said)
	}
	// What it has left is not known when not all could be done: nothing is said of it then.
	if unknown := pgUntilGone(held, late, nil); strings.Contains(unknown.Error(), "without any rights") || strings.Contains(unknown.Error(), "goes on with rights") || !errors.Is(unknown, held) || !errors.Is(unknown, late) {
		t.Errorf("not all could be done, and it says what rights are left: %v", unknown)
	}

	// All of it at once.
	all := pgNoSignIn(pgStillIn(fmt.Errorf("something of it is left in %s: %w", "shop", pgInOrder(held, pgAtItsEnd(denied, late))), "crowd0"), busy)
	if said := shown(all); !strings.Contains(said, "do not end") || !strings.Contains(said, "member of crowd0") || !strings.Contains(said, todo) {
		t.Errorf("not all that matters is in what the vault shows: %s", said)
	}
}

// The server names an aggregate over whole rows in a way that it does not take back.
func TestTheNameByWhichAThingIsDeleted(t *testing.T) {
	for _, c := range [][3]string{{"aggregate", "public.cnt()", "public.cnt(*)"}, {"aggregate", "public.most(integer)", "public.most(integer)"}, {"function", "public.now()", "public.now()"}, {"table", "public.t", "public.t"}} {
		if got := pgDropName(c[0], c[1]); got != c[2] {
			t.Errorf("%s %s is deleted as %s", c[0], c[1], got)
		}
	}
}

// What the owner is told of an account that is gone depends on why its connections are still there.
func TestWhatIsSaidOfConnectionsThatStay(t *testing.T) {
	busy := errors.New("2 connections of aipm_x_live0001 do not end")
	if err := pgGone("aipm_x_live0001", "16400", true, nil); err != nil {
		t.Errorf("nothing is left: %v", err)
	}
	var left Left
	if err := pgGone("aipm_x_live0001", "16400", true, busy); !errors.As(err, &left) || !strings.Contains(err.Error(), "cannot be stopped") || !strings.Contains(err.Error(), "nothing of it counts") {
		t.Errorf("told to end, and they do not listen yet: %v", err)
	}
	// What the vault could not tell to end goes on: that is not to read as if it came to nothing.
	if err := pgGone("aipm_x_live0001", "16400", false, busy); !errors.As(err, &left) || strings.Contains(err.Error(), "nothing of it counts") ||
		!strings.Contains(err.Error(), "only a superuser") || !strings.Contains(err.Error(), "WHERE usesysid = 16400") {
		t.Errorf("not told to end: %v", err)
	}
}

// Somebody let the account into a role of theirs, and somebody else built on what the account made, so that
// it stays for now. It is out of that role all the same: what it made would go on with what the role may do.
func TestARoleThatOthersLetItIntoOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_member_live0037"
		shop, app := besidesPostgres(t, target, root)
		d, rights := apart(PostgreSQL{}), Values{"level": "read", "databases": "shop"}
		login, err := d.Create(bg, target, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		// Made after the account, so that it reads this only as a member.
		shop.must("CREATE TABLE ledger (id int)", "INSERT INTO ledger VALUES (1)")
		root.must("CREATE ROLE manager", "GRANT manager TO "+account)
		shop.must("GRANT SELECT ON ledger TO manager")
		app.must("GRANT USAGE, CREATE ON SCHEMA app TO " + account)
		pgConnect(t, target.Address, account, login["password"], "shop").must("CREATE FUNCTION app.peek() RETURNS SETOF public.ledger LANGUAGE sql SECURITY DEFINER AS 'SELECT * FROM public.ledger'")
		app.must("CREATE VIEW app.kept AS SELECT * FROM app.peek()", "SELECT * FROM app.kept")
		if err := d.End(bg, target, account, rights); err == nil || !strings.Contains(err.Error(), "view app.kept depends on function app.peek()") || !strings.Contains(err.Error(), "without any rights") {
			t.Errorf("it is not said what stays there: %v", err)
		}
		app.mayNot("SELECT * FROM app.kept")
		if got := root.must("SELECT count(*) FROM pg_auth_members WHERE member = '" + account + "'::regrole"); got != "0" {
			t.Errorf("it is still a member of %s roles", got)
		}
		app.must("DROP VIEW app.kept")
		if err := d.End(bg, target, account, rights); err != nil {
			t.Error(err)
		}
		root.gone()
	})
}

// An admin that is no superuser may end the connections of an account only while that is there: afterwards
// nobody but a superuser can. Here somebody keeps the account from being locked for a while, and its program
// signs in again whenever it is thrown out. The account goes only when nobody is connected any more.
func TestNobodyIsLeftConnectedWhenItGoesOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_pool_live0038"
		manager := weakManager(t, target, root)
		d, rights := apart(PostgreSQL{}), Values{"level": "write", "databases": "shop"}
		login, err := d.Create(bg, manager, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		oid := root.must("SELECT oid FROM pg_roles WHERE rolname = '" + account + "'")
		holds := pgConnect(t, target.Address, "postgres", target.Login["password"], "postgres")
		holds.must("BEGIN", "ALTER ROLE "+account+" CONNECTION LIMIT 20")
		watch := pgConnect(t, target.Address, "postgres", target.Login["password"], "postgres")
		ctx, stop := context.WithCancel(bg)
		var busy sync.WaitGroup
		defer busy.Wait()
		defer stop()
		busy.Add(2)
		go func() { // its program
			defer busy.Done()
			for ctx.Err() == nil {
				c, err := pgLogin(target.Address, account, login["password"], "shop")
				if err != nil {
					time.Sleep(50 * time.Millisecond)
					continue
				}
				for ctx.Err() == nil {
					if _, err := c.Exec(bg, "SELECT 1").ReadAll(); err != nil {
						break
					}
					time.Sleep(50 * time.Millisecond)
				}
				c.Close(bg)
			}
		}()
		go func() { // whoever holds the account lets go when the vault waits for it the second time
			defer busy.Done()
			for waits, times := false, 0; ctx.Err() == nil && times < 2; time.Sleep(50 * time.Millisecond) {
				now, err := watch.ask("SELECT count(*) FROM pg_stat_activity WHERE usename = 'manager' AND wait_event_type = 'Lock'")
				if err == nil && (now != "0") != waits {
					if waits = !waits; waits {
						times++
					}
				}
			}
			_, _ = holds.ask("ROLLBACK")
		}()
		err = d.End(bg, manager, account, rights)
		there, left := root.must("SELECT count(*) FROM pg_roles WHERE rolname = '"+account+"'"), root.must("SELECT count(*) FROM pg_stat_activity WHERE usesysid = "+oid)
		if there == "0" && left != "0" {
			t.Errorf("the account is gone, and %s of its connections are open, which this admin may no longer end. The vault said: %v", left, err)
		}
		stop()
		busy.Wait()
		if err := d.End(bg, manager, account, rights); err != nil {
			t.Error(err)
		}
		root.gone()
	})
}

// Somebody gives the account rights on thousands of things of their own, with numbers of their choice that
// stand before and between what the account was given, and never finishes giving more. What the account was
// given goes all the same: whoever is in the way holds up their own things only.
func TestRightsGoAlthoughSomebodyFloodsItOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_flood_live0039"
		d, rights := apart(PostgreSQL{}), Values{"level": "write", "databases": "shop"}
		shop, app, _, _ := openToAll(t, target, root, account)
		// A large object can have any number that no other one has.
		var beside []string
		for _, n := range strings.Fields(shop.must("SELECT DISTINCT objid FROM pg_shdepend WHERE deptype = 'a' AND refobjid = '" + account + "'::regrole")) {
			beside = append(beside, n+" - 1", n+" + 1")
		}
		app.must("DO $$ DECLARE n oid; BEGIN FOR n IN SELECT generate_series(1, 10000)::oid UNION SELECT unnest(ARRAY[" + strings.Join(beside, ", ") + "]::oid[]) LOOP PERFORM lo_create(n); EXECUTE format('GRANT SELECT ON LARGE OBJECT %s TO " + account + "', n); END LOOP; END $$")
		holds := pgConnect(t, target.Address, appOfShop, "Its-own-1", "shop")
		holds.must("BEGIN", "DO $$ DECLARE o oid; BEGIN FOR o IN SELECT oid FROM pg_largeobject_metadata LOOP EXECUTE format('GRANT UPDATE ON LARGE OBJECT %s TO "+account+"', o); END LOOP; END $$")
		began := time.Now()
		if err := d.End(bg, target, account, rights); err == nil || !strings.Contains(err.Error(), appOfShop+" (SELECT") {
			t.Errorf("it does not say who is in the way: %v", err)
		}
		if took := time.Since(began); took > 20*time.Second {
			t.Errorf("it took %s", took)
		}
		app.mayNot("SELECT public.put('after the end')")
		for _, right := range []string{"has_table_privilege($, 'orders', 'SELECT, INSERT, UPDATE, DELETE')", "has_sequence_privilege($, 'orders_id_seq', 'USAGE')"} {
			if got, err := shop.ask("SELECT " + strings.ReplaceAll(right, "$", "'"+account+"'")); err != nil || got != "f" {
				t.Errorf("it still has what it was given: %s is %s %v", right, got, err)
			}
		}
		// Rights on schemas and on the database cannot be asked for like that: everybody has some of them. What is
		// left is at things of whoever is in the way, which are theirs to give again in any case.
		if got := shop.must("SELECT count(*) FROM pg_shdepend WHERE deptype = 'a' AND refobjid = '" + account + "'::regrole AND classid <> 'pg_largeobject'::regclass AND (classid, objid) <> ('pg_namespace'::regclass, 'app'::regnamespace)"); got != "0" {
			t.Errorf("%s of its rights are left at things of others", got)
		}
		holds.must("ROLLBACK")
		if err := d.End(bg, target, account, rights); err != nil {
			t.Error(err)
		}
		root.gone()
	})
}

// Taking a right on a table writes the rows of all its columns anew that carry a right of anybody. Somebody
// is giving rights on a column of each of three thousand tables to somebody else, and never finishes: the
// vault does not wait for those tables, and what the account has on everything else goes.
func TestRightsGoAlthoughSomebodyHoldsColumnsOfOthersOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_cols_live0046"
		shop, _ := besidesPostgres(t, target, root)
		for from := 1; from < 3000; from += 500 { // a new table keeps a lock until its transaction is over
			shop.must(fmt.Sprintf("DO $$ BEGIN FOR n IN %d..%d LOOP EXECUTE format('CREATE TABLE public.c%%s (id int)', n); EXECUTE format('GRANT SELECT (id) ON public.c%%s TO %s', n); END LOOP; END $$", from, from+499, appOfShop))
		}
		d, rights := apart(PostgreSQL{}), Values{"level": "read", "databases": "shop"}
		if _, err := d.Create(bg, target, account, rights, soon()); err != nil {
			t.Fatal(err)
		}
		holds := pgConnect(t, target.Address, "postgres", target.Login["password"], "shop")
		holds.must("BEGIN", "DO $$ BEGIN FOR n IN 1..3000 LOOP EXECUTE format('GRANT UPDATE (id) ON public.c%s TO "+appOfShop+"', n); END LOOP; END $$")
		began := time.Now()
		if err := d.End(bg, target, account, rights); err == nil || !strings.Contains(err.Error(), "can no longer sign in") || !strings.Contains(err.Error(), "postgres (SELECT") {
			t.Errorf("it does not say who is in the way: %v", err)
		}
		if took := time.Since(began); took > 20*time.Second {
			t.Errorf("it took %s", took)
		}
		if got := shop.must("SELECT has_table_privilege('" + account + "', 'orders', 'SELECT')::text || has_table_privilege('" + account + "', 'latest', 'SELECT')::text || has_schema_privilege('" + account + "', 'app', 'USAGE')::text"); got != "falsefalsefalse" {
			t.Errorf("it still has what nobody holds: orders, latest, the schema app: %s", got)
		}
		holds.must("ROLLBACK")
		if err := d.End(bg, target, account, rights); err != nil {
			t.Error(err)
		}
		root.gone()
	})
}

// A table can have sixteen hundred columns, and the account a right on each of them, which somebody began
// to change once and gave up. The vault looks at the table once, and takes all of that with it.
func TestRightsOnEveryColumnOfAVeryWideTableOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_wide_live0047"
		shop, app := besidesPostgres(t, target, root)
		columns := make([]string, 1600)
		for i := range columns {
			columns[i] = fmt.Sprintf("c%d", i+1)
		}
		shop.must("CREATE TABLE wide (" + strings.Join(columns, " int, ") + " int)")
		d, rights := apart(PostgreSQL{}), Values{"level": "read", "databases": "shop"}
		login, err := d.Create(bg, target, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		all := strings.Join(columns, ", ")
		shop.must("GRANT UPDATE ("+all+") ON wide TO "+account, "BEGIN", "GRANT INSERT ("+all+") ON wide TO "+account, "ROLLBACK")
		// It stays for now, because somebody built on what it made: so its rights go one thing at a time.
		app.must("GRANT USAGE, CREATE ON SCHEMA app TO " + account)
		pgConnect(t, target.Address, account, login["password"], "shop").must("CREATE FUNCTION app.peek() RETURNS int LANGUAGE sql SECURITY DEFINER AS 'SELECT c7 FROM public.wide'")
		app.must("CREATE VIEW app.kept AS SELECT app.peek()", "SELECT * FROM app.kept")
		began := time.Now()
		if err := d.End(bg, target, account, rights); err == nil || !strings.Contains(err.Error(), "view app.kept depends on function app.peek()") || !strings.Contains(err.Error(), "without any rights") {
			t.Errorf("it is not said what stays there: %v", err)
		}
		if took := time.Since(began); took > 15*time.Second {
			t.Errorf("it took %s", took)
		}
		app.mayNot("SELECT * FROM app.kept")
		if got := shop.must("SELECT has_column_privilege('" + account + "', 'wide', 'c7', 'SELECT, UPDATE')::text || has_column_privilege('" + account + "', 'wide', 'c1600', 'SELECT, UPDATE')::text"); got != "falsefalse" {
			t.Errorf("it still has rights on columns: %s", got)
		}
		app.must("DROP VIEW app.kept")
		if err := d.End(bg, target, account, rights); err != nil {
			t.Error(err)
		}
		root.gone()
	})
}

// Until version 15 an account can throw the vault's admin out of its own role. One that has also made more
// than the server deletes in one go is deleted piece by piece, with the power that the vault takes back.
func TestVeryManyThingsOfOneThatThrewTheVaultOutOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_alone_live0040"
		manager := weakManager(t, target, root)
		d, rights := apart(PostgreSQL{}), Values{"level": "write", "databases": "shop"}
		login, err := d.Create(bg, manager, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		in := pgConnect(t, target.Address, account, login["password"], "shop")
		for range 45 {
			in.must("SELECT count(lo_create(0)) FROM generate_series(1, 1000)")
		}
		_, _ = in.ask("REVOKE " + account + " FROM manager") // from 16 on it may not
		began := time.Now()
		if err := d.End(bg, manager, account, rights); err != nil {
			t.Error(err)
		}
		if took := time.Since(began); took > 25*time.Second {
			t.Errorf("it took %s", took)
		}
		if got := pgConnect(t, target.Address, "postgres", target.Login["password"], "shop").must("SELECT count(*) FROM pg_largeobject_metadata"); got != "0" {
			t.Errorf("%s large objects are left", got)
		}
		root.gone()
	})
}

// Deleting piece by piece takes its time, and a call has only so much. When that does not do, the vault
// says so in time, and goes on from there with the next try.
func TestThereIsNoTimeForVeryManyThingsOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_slow_live0041"
		target = onlyIn(target, "shop")
		rights := Values{"level": "write", "databases": "shop"}
		login, err := apart(PostgreSQL{}).Create(bg, target, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		shop := pgConnect(t, target.Address, "postgres", target.Login["password"], "shop")
		in := pgConnect(t, target.Address, account, login["password"], "shop")
		for range 45 {
			in.must("SELECT count(lo_create(0)) FROM generate_series(1, 1000)")
		}
		// How often all of it is deleted at once is counted by the server: a sequence does not go back when
		// the statement fails.
		shop.must("CREATE SEQUENCE at_once", "CREATE FUNCTION count_at_once() RETURNS event_trigger LANGUAGE plpgsql AS $$ BEGIN PERFORM nextval('public.at_once'); END $$",
			"CREATE EVENT TRIGGER counts_at_once ON ddl_command_start WHEN TAG IN ('DROP OWNED') EXECUTE FUNCTION count_at_once()")
		root.must("CREATE ROLE "+appOfShop+" LOGIN PASSWORD 'Its-own-1'", "GRANT "+account+" TO "+appOfShop)
		short, stop := context.WithTimeout(bg, 7*time.Second) // less than the steps after the deleting may need
		defer stop()
		began := time.Now()
		if err := (PostgreSQL{}).End(short, target, account, rights); err == nil || !strings.Contains(err.Error(), "no time") {
			t.Errorf("it does not say that there was no time: %v", err)
		}
		if got := shop.must("SELECT CASE WHEN is_called THEN last_value ELSE 0 END::text FROM at_once"); got != "1" {
			t.Errorf("all of it was to be deleted at once %s times, the second time when the time was nearly over", got)
		}
		// Nobody holds anything, there was only no time. Who may act as it is out all the same, and makes no
		// more in its name while the vault deletes.
		if got := root.must("SELECT count(*) FROM pg_auth_members m JOIN pg_roles r ON r.oid = m.roleid WHERE r.rolname = '" + account + "' AND m.member = '" + appOfShop + "'::regrole"); got != "0" {
			t.Error("who may act as it is still let in after a call that had no time for all of it")
		}
		if took := time.Since(began); took > 6*time.Second {
			t.Errorf("it took %s", took)
		}
		if got := shop.must("SELECT count(*) FROM pg_largeobject_metadata"); got == "0" {
			t.Error("there was time for all of them, so this shows nothing")
		}
		if err := apart(PostgreSQL{}).End(bg, target, account, rights); err != nil {
			t.Error(err)
		}
		if got := shop.must("SELECT count(*) FROM pg_largeobject_metadata"); got != "0" {
			t.Errorf("%s large objects are left", got)
		}
		root.gone()
	})
}

// That it goes on with a right that could not be taken is said also when there is more to say, such as that
// there was no time for all that it made.
func TestWhatItGoesOnWithIsSaidWithAllElseOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_keeps_live0059"
		target = onlyIn(target, "shop")
		rights := Values{"level": "read", "databases": "shop"}
		login, err := apart(PostgreSQL{}).Create(bg, target, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		pgConnect(t, target.Address, account, login["password"], "shop").must("SELECT lo_create(0)")
		root.must("CREATE ROLE " + appOfShop + " LOGIN PASSWORD 'Its-own-1'")
		holds := pgConnect(t, target.Address, "postgres", target.Login["password"], "shop")
		holds.must("BEGIN", "GRANT UPDATE ON orders TO "+appOfShop) // and so nobody can change who may do what with that table
		short, stop := context.WithTimeout(bg, pgRest-200*time.Millisecond)
		defer stop()
		err = (PostgreSQL{}).End(short, target, account, rights)
		if err == nil || errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "no time") {
			t.Fatalf("it does not say that there was no time: %v", err)
		}
		if shown := OneLine(err.Error()); !strings.Contains(shown[:min(len(shown), Shown)], "it goes on with rights that others gave it, such as on") {
			t.Errorf("that it goes on with a right is not in what the vault shows: %s", shown)
		}
		holds.must("ROLLBACK")
		if err := apart(PostgreSQL{}).End(bg, target, account, rights); err != nil {
			t.Error(err)
		}
		root.gone()
	})
}

// To delete all at once can take longer than a call has. It is given half of the time before the last steps
// and then left: the pieces have their go, the call says what is left, and with less to delete all at once
// fits another time.
func TestAllAtOnceTakesLongerThanTheCallOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_long_live0060"
		target = onlyIn(target, "shop")
		rights := Values{"level": "write", "databases": "shop"}
		login, err := apart(PostgreSQL{}).Create(bg, target, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		shop := pgConnect(t, target.Address, "postgres", target.Login["password"], "shop")
		pgConnect(t, target.Address, account, login["password"], "shop").must("SELECT lo_create(0)")
		shop.must("CREATE FUNCTION public.takes_long() RETURNS event_trigger LANGUAGE plpgsql AS $$ BEGIN PERFORM pg_sleep(40); END $$",
			"CREATE EVENT TRIGGER takes_long ON ddl_command_start WHEN TAG IN ('DROP OWNED') EXECUTE FUNCTION public.takes_long()")
		call, stop := context.WithTimeout(bg, 20*time.Second)
		defer stop()
		began := time.Now()
		err = (PostgreSQL{}).End(call, target, account, rights)
		if err == nil || errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "took longer") {
			t.Errorf("it does not say that all at once took too long: %v", err)
		}
		if took := time.Since(began); took > 12*time.Second {
			t.Errorf("it took %s of the 20 seconds that the call had", took)
		}
		if got := shop.must("SELECT count(*) FROM pg_largeobject_metadata"); got != "0" {
			t.Errorf("%s large objects are left: the pieces had no go", got)
		}
		if _, err := pgLogin(target.Address, account, login["password"], "shop"); err == nil {
			t.Error("it still signs in")
		}
		shop.must("DROP EVENT TRIGGER takes_long")
		if err := apart(PostgreSQL{}).End(bg, target, account, rights); err != nil {
			t.Error(err)
		}
		root.gone()
	})
}

// The pieces go several at once, and that can take longer than they have. Then the server ends the statement
// when half of their time is over, and each goes by itself in the other half: every call gets somewhere,
// and none goes on until its time is up.
func TestSeveralPiecesAtOnceTakeLongerThanTheyHaveOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_slowly_live0062"
		target = onlyIn(target, "shop")
		rights := Values{"level": "write", "databases": "shop"}
		shop := pgConnect(t, target.Address, "postgres", target.Login["password"], "shop")
		shop.must("GRANT CREATE ON SCHEMA public TO PUBLIC")
		login, err := apart(PostgreSQL{}).Create(bg, target, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		pgConnect(t, target.Address, account, login["password"], "shop").must("CREATE TABLE t1 (id int)", "CREATE TABLE t2 (id int)", "CREATE TABLE t3 (id int)",
			"CREATE TABLE t4 (id int)", "CREATE TABLE t5 (id int)", "CREATE TABLE t6 (id int)")
		const tables = "SELECT count(*) FROM pg_class WHERE relkind = 'r' AND relowner = (SELECT oid FROM pg_roles WHERE rolname = '" + account + "')"
		holds := pgConnect(t, target.Address, "postgres", target.Login["password"], "shop")
		holds.must("BEGIN", "SELECT * FROM t1") // so that all at once does not go, and the pieces have to
		shop.must("CREATE FUNCTION public.slowly() RETURNS event_trigger LANGUAGE plpgsql AS $$ BEGIN PERFORM pg_sleep(2); END $$",
			"CREATE EVENT TRIGGER slowly ON ddl_command_start WHEN TAG IN ('DROP TABLE') EXECUTE FUNCTION public.slowly()")
		call, stop := context.WithTimeout(bg, 20*time.Second)
		defer stop()
		began := time.Now()
		err = (PostgreSQL{}).End(call, target, account, rights)
		if err == nil || errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("it does not say what is left: %v", err)
		}
		if took := time.Since(began); took > 16*time.Second {
			t.Errorf("it took %s of the 20 seconds that the call had", took)
		}
		if got := shop.must(tables); got == "6" {
			t.Errorf("none of its tables went: all at once took the time of each by itself (%v)", err)
		}
		shop.must("DROP EVENT TRIGGER slowly")
		holds.must("ROLLBACK")
		if err := apart(PostgreSQL{}).End(bg, target, account, rights); err != nil {
			t.Error(err)
		}
		if got := shop.must("SELECT count(*) FROM pg_class WHERE relname IN ('t1', 't2', 't3', 't4', 't5', 't6')"); got != "0" {
			t.Errorf("%s of its tables are left", got)
		}
		root.gone()
	})
}

// A connection that does not end is told to for two seconds, and that twice in a call. Not when the call is
// nearly up: then once is enough, and the call still says what is left.
func TestAConnectionThatDoesNotEndWhenTheCallIsNearlyUpOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_stuck_live0061"
		target = onlyIn(target, "shop")
		rights := Values{"level": "write", "databases": "shop"}
		login, err := apart(PostgreSQL{}).Create(bg, target, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		in := pgConnect(t, target.Address, account, login["password"], "shop")
		stuck := pgStuck(t, root, 12)
		go func() { _, _ = in.ask("SELECT " + stuck) }()
		time.Sleep(300 * time.Millisecond)
		call, stop := context.WithTimeout(bg, 3500*time.Millisecond)
		defer stop()
		began := time.Now()
		err = (PostgreSQL{}).End(call, target, account, rights)
		var left Left
		if errors.Is(err, context.DeadlineExceeded) || !errors.As(err, &left) || !strings.Contains(err.Error(), "cannot be stopped") {
			t.Errorf("it does not say what is left: %v", err)
		}
		if took := time.Since(began); took > 3*time.Second {
			t.Errorf("it took %s", took)
		}
		root.over()
		if err := apart(PostgreSQL{}).End(bg, target, account, rights); err != nil {
			t.Error(err)
		}
		root.gone()
	})
}

// onlyIn is the same server with the admin in one database. Where an account has something in that one
// alone, it is the only one that the vault looks into: with more of them, which one comes first is chance.
func onlyIn(target Target, database string) Target {
	one := Target{Address: target.Address, Login: Values{}}
	for k, v := range target.Login {
		one.Login[k] = v
	}
	one.Login["database"] = database
	return one
}

// One call has its time. When that is nearly over, the databases that were not looked into wait for the next
// try, and the vault says so: it does not go on until the time is up, and then knows nothing to say.
func TestThereIsNoTimeForEveryDatabaseOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_two_live0057"
		rights := Values{"level": "write", "databases": "shop, hr"}
		login, err := apart(PostgreSQL{}).Create(bg, target, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		left := func() (n int) {
			for _, name := range []string{"shop", "hr"} {
				if pgConnect(t, target.Address, "postgres", target.Login["password"], name).must("SELECT count(*) FROM pg_largeobject_metadata") != "0" {
					n++
				}
			}
			return n
		}
		for _, name := range []string{"shop", "hr"} {
			pgConnect(t, target.Address, account, login["password"], name).must("SELECT lo_create(0)")
		}
		root.must("CREATE ROLE crowd0", "GRANT crowd0 TO "+account)
		const in = "SELECT count(*) FROM pg_auth_members m JOIN pg_roles r ON r.oid = m.roleid JOIN pg_roles g ON g.oid = m.member WHERE r.rolname = 'crowd0' AND g.rolname = '" + account + "'"
		short, stop := context.WithTimeout(bg, 7*time.Second) // less than the last steps may need: so one database, and no more
		defer stop()
		began := time.Now()
		err = (PostgreSQL{}).End(short, target, account, rights)
		if err == nil || errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "there was no time for") {
			t.Errorf("it does not say that there was no time for all databases: %v", err)
		}
		if took := time.Since(began); took > 5*time.Second {
			t.Errorf("it took %s", took)
		}
		if left() == 0 {
			t.Error("it went on with all of them when the time was nearly over")
		}
		// It leaves the roles of others all the same. Such a role can be the only way of an admin that is no
		// superuser to what is in a database that had no go, and that is the lesser evil: who makes two
		// databases take their time would keep it in those roles for as long as they like.
		if root.must(in) != "0" {
			t.Error("it is still in a role of others after a call that had no time for every database")
		}
		if _, err := pgLogin(target.Address, account, login["password"], "shop"); err == nil {
			t.Error("it still signs in")
		}
		if err := apart(PostgreSQL{}).End(bg, target, account, rights); err != nil {
			t.Error(err)
		}
		if n := left(); n != 0 {
			t.Errorf("%d databases still have what it made", n)
		}
		root.gone()
	})
}

// Those whom an account let act as itself are thrown out when something of it stays, and then all of it is
// tried once more. Not when the time is nearly over: they are thrown out all the same, and the rest waits
// for the next try.
func TestThereIsNoTimeToTryAllOfItAgainOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_twice_live0058"
		one := onlyIn(target, "shop")
		rights := Values{"level": "write", "databases": "shop"}
		login, err := apart(PostgreSQL{}).Create(bg, one, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		shop := pgConnect(t, target.Address, "postgres", target.Login["password"], "shop")
		made := pgConnect(t, target.Address, account, login["password"], "shop").must("SELECT lo_create(0)")
		root.must("CREATE ROLE "+appOfShop+" LOGIN PASSWORD 'Its-own-1'", "GRANT "+account+" TO "+appOfShop)
		holds := pgConnect(t, target.Address, appOfShop, "Its-own-1", "shop")
		holds.must("SET ROLE "+account, "BEGIN", "COMMENT ON LARGE OBJECT "+made+" IS 'held'")
		short, stop := context.WithTimeout(bg, 7*time.Second)
		defer stop()
		began := time.Now()
		err = (PostgreSQL{}).End(short, one, account, rights)
		if err == nil || errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "no time") {
			t.Errorf("it does not say that there was no time: %v", err)
		}
		if took := time.Since(began); took > 6*time.Second {
			t.Errorf("it took %s", took)
		}
		if got := root.must("SELECT count(*) FROM pg_auth_members m JOIN pg_roles r ON r.oid = m.roleid JOIN pg_roles g ON g.oid = m.member WHERE r.rolname = '" + account + "' AND g.rolname = '" + appOfShop + "'"); got != "0" {
			t.Error("who acts as it is still let in")
		}
		if _, err := holds.ask("SELECT 1"); err == nil {
			t.Error("the connection of who acted as it has not ended")
		}
		if got := shop.must("SELECT count(*) FROM pg_largeobject_metadata"); got != "1" {
			t.Errorf("%s large objects are there after a call that had no time to try again", got)
		}
		if err := apart(PostgreSQL{}).End(bg, one, account, rights); err != nil {
			t.Error(err)
		}
		if got := shop.must("SELECT count(*) FROM pg_largeobject_metadata"); got != "0" {
			t.Errorf("%s large objects are left", got)
		}
		root.gone()
	})
}

// A statement that nobody can stop, and an admin that is no superuser: it has told the connection to end
// while the account was there, and may not even ask about it afterwards. The owner hears all the same that
// nothing of what the connection is at counts.
func TestAStatementThatNobodyCanStopAndAnAdminThatIsNoSuperuserOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_stuck_live0042"
		manager := weakManager(t, target, root)
		d, rights := apart(PostgreSQL{}), Values{"level": "write", "databases": "shop"}
		login, err := d.Create(bg, manager, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		in := pgConnect(t, target.Address, account, login["password"], "shop")
		stuck := pgStuck(t, root, 15)
		go func() { _, _ = in.ask("INSERT INTO orders (what) SELECT 'late ' || " + stuck) }()
		time.Sleep(300 * time.Millisecond)
		err = d.End(bg, manager, account, rights)
		var left Left
		if !errors.As(err, &left) || !strings.Contains(err.Error(), "cannot be stopped") || !strings.Contains(err.Error(), "nothing of it counts") {
			t.Errorf("it is gone, but for that statement, which was told to end: %v", err)
		}
		root.gone()
		root.over()
		if got := pgConnect(t, target.Address, "postgres", target.Login["password"], "shop").must("SELECT count(*) FROM orders WHERE what LIKE 'late%'"); got != "0" {
			t.Errorf("what it was at when it ended is not to count: %s rows", got)
		}
	})
}

// An account goes only when its connections were told to end, or none is left.
func TestItStaysWhileConnectionsCouldNotBeToldToEnd(t *testing.T) {
	busy := errors.New("2 connections of aipm_x_live0001 do not end")
	if err := pgUntold(true, nil); err != nil {
		t.Errorf("nobody is connected: %v", err)
	}
	if err := pgUntold(false, nil); err != nil {
		t.Errorf("nobody is connected, and nobody had to be told: %v", err)
	}
	if err := pgUntold(true, busy); err != nil {
		t.Errorf("they were told, and do not listen yet: %v", err)
	}
	if err := pgUntold(false, busy); err == nil || !strings.Contains(err.Error(), "could not be told to end") || !errors.Is(err, busy) {
		t.Errorf("they could not be told: %v", err)
	}
}

// When all that were told have ended, a connection that turns up later was told nothing.
func TestWhoWasLeftWhenItWent(t *testing.T) {
	busy := errors.New("1 connections of aipm_x_live0001 do not end")
	if pgLeftTold(true, nil) || pgLeftTold(false, nil) || pgLeftTold(false, busy) {
		t.Error("nobody was left who had been told, and it says that somebody was")
	}
	if !pgLeftTold(true, busy) {
		t.Error("somebody was told and is still there, and it does not say so")
	}
}

// Connections count as told to end only when an order to end them was given, and the server took the last
// one. Where the vault found nobody, or could not look, nobody was told.
func TestWhenConnectionsWereToldToEnd(t *testing.T) {
	refused := errors.New("permission denied")
	for _, c := range []struct {
		orders int
		why    error
		told   bool
	}{{0, nil, false}, {1, nil, true}, {20, nil, true}, {20, refused, false}, {0, refused, false}} {
		if got := pgTold(c.orders, c.why); got != c.told {
			t.Errorf("%d orders, the last answered with %v: told is %v", c.orders, c.why, got)
		}
	}
}

// Those whom the account let in are thrown out when one of them may hold it up, and not for connections of
// the account itself that could not be told to end: theirs are not among those.
// After the pieces all of it is deleted at once again, which takes the rest that the pieces do not know. Not
// when they left off for the time: then as much is left as there was no time for.
func TestWhenAllOfItIsDeletedAtOnceAgain(t *testing.T) {
	denied := &pgconn.PgError{Code: "42501", Message: "permission denied for schema s"}
	if !pgOnceMore(nil, false) || !pgOnceMore(pgAtItsEnd(denied, nil), false) {
		t.Error("the pieces are through, there is time, and it is not tried at once again")
	}
	if pgOnceMore(nil, true) {
		t.Error("it is tried at once again when the time of the call is nearly over")
	}
	if pgOnceMore(errPgNoTime, false) || pgOnceMore(pgAtItsEnd(denied, errPgNoTime), false) {
		t.Error("it is tried at once again when the pieces left off for the time")
	}
	if !strings.Contains(errPgNoTime.Error(), "no time") {
		t.Errorf("it does not say that there was no time: %v", errPgNoTime)
	}
}

func TestWhenThoseWhomItLetInAreThrownOut(t *testing.T) {
	members, held := []string{"ann"}, errors.New("canceling statement due to lock timeout")
	// Who may act as an account that has ended is not left in until the last of it is gone: also not when
	// nobody holds anything, and there was only no time for all of it.
	if !pgExpels(fmt.Errorf("something of it is left in shop: %w", errPgNoTime), members, false) {
		t.Error("there was no time for all of it, and who acts as it is left in")
	}
	untold := fmt.Errorf("its name is still there: %w", pgUntold(false, errors.New("2 connections of aipm_x_live0001 do not end")))
	if !pgExpels(held, members, false) || !pgExpels(held, members, true) {
		t.Error("somebody holds it up, and nobody is thrown out")
	}
	if pgExpels(nil, members, true) || pgExpels(held, nil, false) {
		t.Error("nothing is wrong, or nobody was let in, and somebody is thrown out")
	}
	if pgExpels(untold, members, true) {
		t.Error("nothing but its name is left, its own connections could not be told to end, and others are thrown out for that")
	}
	// It is still in a role of others: who acts as it has what that role may do, and is not left in.
	in := fmt.Errorf("its name is still there, and it is a member of crowd0: %w", pgUntold(false, errors.New("2 connections of aipm_x_live0001 do not end")))
	if !pgExpels(in, members, false) {
		t.Error("it is still in a role of others, and who acts as it is left in because its connections could not be told to end")
	}
}

// Somebody else has nearly all the locks that the server can keep track of, so that not even a thousand
// things go at once. Then they go one at a time.
func TestHardlyAnyLocksAreLeftOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_locks_live0043"
		d, rights := apart(PostgreSQL{}), Values{"level": "write", "databases": "shop"}
		login, err := d.Create(bg, target, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		shop := pgConnect(t, target.Address, "postgres", target.Login["password"], "shop")
		in := pgConnect(t, target.Address, account, login["password"], "shop")
		in.must("SELECT count(lo_create(0)) FROM generate_series(1, 1000)", "SELECT count(lo_create(0)) FROM generate_series(1, 1000)")
		greedy := pgConnect(t, target.Address, "postgres", target.Login["password"], "postgres")
		if _, err := greedy.ask("SELECT count(pg_advisory_lock(n)) FROM generate_series(1, 500000) n"); err == nil {
			t.Fatal("the server has room for half a million locks, so this shows nothing")
		}
		greedy.must("SELECT count(pg_advisory_unlock(n)) FROM generate_series(1, 400) n") // enough for everything but many at once
		if err := d.End(bg, target, account, rights); err != nil {
			t.Error(err)
		}
		if got := shop.must("SELECT count(*) FROM pg_largeobject_metadata"); got != "0" {
			t.Errorf("%s large objects are left", got)
		}
		root.gone()
	})
}

// What is made later can be given to the account by itself, and somebody has said so for thousands of schemas
// of their own, more than there is time to take back, and never finishes saying more for some of them. What
// was said for the things of others goes all the same.
func TestWhatIsGivenLaterAlthoughSomebodyFloodsItOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_later_live0044"
		shop, app := besidesPostgres(t, target, root)
		d, rights := apart(PostgreSQL{}), Values{"level": "read", "databases": "shop"}
		if _, err := d.Create(bg, target, account, rights, soon()); err != nil {
			t.Fatal(err)
		}
		root.must("GRANT CREATE ON DATABASE shop TO " + appOfShop)
		for from := 1; from < 3000; from += 400 { // a schema keeps a lock until its transaction is over
			app.must(fmt.Sprintf("DO $$ BEGIN FOR n IN %d..%d LOOP EXECUTE format('CREATE SCHEMA flood%%s', n); EXECUTE format('ALTER DEFAULT PRIVILEGES IN SCHEMA flood%%s GRANT SELECT ON TABLES TO %s', n); END LOOP; END $$", from, from+399, account))
			if from == 801 { // by their numbers among those that are held
				shop.must("ALTER DEFAULT PRIVILEGES IN SCHEMA app GRANT SELECT ON TABLES TO "+account, "ALTER DEFAULT PRIVILEGES IN SCHEMA app GRANT USAGE ON SEQUENCES TO "+account)
			}
		}
		holds := pgConnect(t, target.Address, appOfShop, "Its-own-1", "shop")
		holds.must("BEGIN", "DO $$ BEGIN FOR n IN 1101..3200 LOOP EXECUTE format('ALTER DEFAULT PRIVILEGES IN SCHEMA flood%s GRANT INSERT ON TABLES TO "+account+"', n); END LOOP; END $$")
		began := time.Now()
		if err := d.End(bg, target, account, rights); err == nil || !strings.Contains(err.Error(), appOfShop+" (SELECT") {
			t.Errorf("it does not say who is in the way: %v", err)
		}
		if took := time.Since(began); took > 20*time.Second {
			t.Errorf("it took %s", took)
		}
		shop.must("CREATE TABLE app.later (id int)", "CREATE SEQUENCE app.later_on")
		if got := shop.must("SELECT has_table_privilege('" + account + "', 'app.later', 'SELECT')::text || has_sequence_privilege('" + account + "', 'app.later_on', 'USAGE')::text"); got != "falsefalse" {
			t.Errorf("what is made later is still given to it: a table, and a sequence: %s", got)
		}
		// So does what whoever floods said and does not hold. The statement that failed a moment ago had
		// begun to change those, and left its number on them: that one runs no more.
		app.must("CREATE TABLE flood5.later (id int)", "CREATE TABLE flood1000.later (id int)")
		if got := shop.must("SELECT has_table_privilege('" + account + "', 'flood5.later', 'SELECT')::text || has_table_privilege('" + account + "', 'flood1000.later', 'SELECT')::text"); got != "falsefalse" {
			t.Errorf("what is made later where nobody holds it is still given to it: %s", got)
		}
		holds.must("ROLLBACK")
		if err := d.End(bg, target, account, rights); err != nil {
			t.Error(err)
		}
		root.gone()
	})
}

// The same with twenty who each said so for a hundred schemas of their own, and hold all but one of them. What
// another role said stands among theirs by its number, and goes all the same; so does the one of each that
// nobody holds. The two thousand that are held would cost more waiting than there is time: the server says
// which they are, and the vault does not wait for them.
func TestWhatIsGivenLaterAlthoughManyFloodItOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_later_live0045"
		shop, app := besidesPostgres(t, target, root)
		d, rights := apart(PostgreSQL{}), Values{"level": "read", "databases": "shop"}
		if _, err := d.Create(bg, target, account, rights, soon()); err != nil {
			t.Fatal(err)
		}
		var holding []pgClient
		for n := range 20 {
			name := fmt.Sprintf("crowd%d", n)
			root.must("CREATE ROLE "+name+" LOGIN PASSWORD 'Its-own-1'", "GRANT CREATE ON DATABASE shop TO "+name)
			c := pgConnect(t, target.Address, name, "Its-own-1", "shop")
			c.must(fmt.Sprintf("DO $$ BEGIN FOR n IN 1..100 LOOP EXECUTE format('CREATE SCHEMA %s_%%s', n); EXECUTE format('ALTER DEFAULT PRIVILEGES IN SCHEMA %s_%%s GRANT SELECT ON TABLES TO %s', n); END LOOP; END $$", name, name, account))
			// Every second one says each of them in a part of its transaction that is over at once (as after a
			// savepoint), while the whole is not: the row then names that part, which holds no lock of its own.
			inAPart := [2]string{"", "BEGIN "}[n%2]
			c.must("BEGIN", fmt.Sprintf("DO $$ BEGIN FOR n IN 1..99 LOOP "+inAPart+"EXECUTE format('ALTER DEFAULT PRIVILEGES IN SCHEMA %s_%%s GRANT INSERT ON TABLES TO %s', n); "+
				[2]string{"", "EXCEPTION WHEN division_by_zero THEN NULL; END; "}[n%2]+"END LOOP; END $$", name, account))
			holding = append(holding, c)
			if n == 9 { // in the middle of them
				root.must("CREATE ROLE manager")
				app.must("GRANT USAGE, CREATE ON SCHEMA app TO manager")
				shop.must("ALTER DEFAULT PRIVILEGES FOR ROLE manager IN SCHEMA app GRANT SELECT ON TABLES TO " + account)
			}
		}
		began := time.Now()
		if err := d.End(bg, target, account, rights); err == nil || !strings.Contains(err.Error(), "crowd") || !strings.Contains(err.Error(), " (SELECT") {
			t.Errorf("it does not say who is in the way: %v", err)
		}
		if took := time.Since(began); took > 20*time.Second {
			t.Errorf("it took %s", took)
		}
		shop.must("SET ROLE manager", "CREATE TABLE app.later (id int)", "SET ROLE crowd3", "CREATE TABLE crowd3_100.later (id int)", "SET ROLE crowd17", "CREATE TABLE crowd17_100.later (id int)", "RESET ROLE")
		for _, table := range []string{"app.later", "crowd3_100.later", "crowd17_100.later"} {
			if got := shop.must("SELECT has_table_privilege('" + account + "', '" + table + "', 'SELECT')"); got != "f" {
				t.Errorf("what is made later is still given to it: %s is %s", table, got)
			}
		}
		for _, c := range holding {
			c.must("ROLLBACK")
		}
		if err := d.End(bg, target, account, rights); err != nil {
			t.Error(err)
		}
		root.gone()
	})
}

// One thing that cannot go keeps no other. The server refuses the name that it gives an aggregate over whole
// rows itself; and somebody uses one of the tables, so that everything has to go piece by piece.
func TestOneThingThatDoesNotGoKeepsNoOtherOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_each_live0048"
		d, rights := apart(PostgreSQL{}), Values{"level": "write", "databases": "shop"}
		shop, app, in, _ := openToAll(t, target, root, account)
		in.must("CREATE TABLE public.older (id int)", "CREATE AGGREGATE public.cnt(*) (SFUNC = int8inc, STYPE = int8, INITCOND = '0')", "CREATE TABLE public.newer (id int)", "CREATE TABLE public.used (id int)",
			"GRANT SELECT ON public.used TO "+appOfShop)
		app.must("BEGIN", "SELECT * FROM public.used")
		if err := d.End(bg, target, account, rights); err == nil || !strings.Contains(err.Error(), appOfShop+" (SELECT") {
			t.Errorf("it does not say who uses a table: %v", err)
		}
		if got := shop.must("SELECT (SELECT count(*) FROM pg_class WHERE relname IN ('older', 'newer') AND relnamespace = 'public'::regnamespace)::text || ' tables, ' || (SELECT count(*) FROM pg_proc WHERE proname = 'cnt')::text || ' aggregates'"); got != "0 tables, 0 aggregates" {
			t.Errorf("beside the table that is used there are still %s", got)
		}
		app.must("ROLLBACK")
		if err := d.End(bg, target, account, rights); err != nil {
			t.Error(err)
		}
		root.gone()
	})
}

// The newest thing of an account needs more locks than the server has left: a table with five hundred parts.
// The parts go one by one all the same, and then the table.
func TestTheNewestThingIsTooMuchForOneGoOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_parts_live0049"
		d, rights := apart(PostgreSQL{}), Values{"level": "write", "databases": "shop"}
		shop, _, in, _ := openToAll(t, target, root, account)
		for from := 1; from < 500; from += 100 {
			in.must(fmt.Sprintf("DO $$ BEGIN FOR n IN %d..%d LOOP EXECUTE format('CREATE TABLE public.part%%s (id int)', n); END LOOP; END $$", from, from+99))
		}
		in.must("CREATE TABLE public.whole (id int) PARTITION BY RANGE (id)")
		for from := 1; from < 500; from += 100 {
			in.must(fmt.Sprintf("DO $$ BEGIN FOR n IN %d..%d LOOP EXECUTE format('ALTER TABLE public.whole ATTACH PARTITION public.part%%s FOR VALUES FROM (%%s) TO (%%s)', n, n, n + 1); END LOOP; END $$", from, from+99))
		}
		greedy := pgConnect(t, target.Address, "postgres", target.Login["password"], "postgres")
		if _, err := greedy.ask("SELECT count(pg_advisory_lock(n)) FROM generate_series(1, 500000) n"); err == nil {
			t.Fatal("the server has room for half a million locks, so this shows nothing")
		}
		greedy.must("SELECT count(pg_advisory_unlock(n)) FROM generate_series(1, 400) n")
		if err := d.End(bg, target, account, rights); err != nil {
			t.Error(err)
		}
		if got := shop.must("SELECT count(*) FROM pg_class WHERE relnamespace = 'public'::regnamespace AND (relname LIKE 'part%' OR relname = 'whole')"); got != "0" {
			t.Errorf("%s of its tables are left", got)
		}
		root.gone()
	})
}

// Others let the account into a dozen roles, and somebody is changing each of that and never finishes. The
// vault does not wait long for any of them, and what the account was given goes.
func TestRolesThatSomebodyHoldsOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_roles_live0050"
		besidesPostgres(t, target, root)
		d, rights := apart(PostgreSQL{}), Values{"level": "read", "databases": "shop"}
		if _, err := d.Create(bg, target, account, rights, soon()); err != nil {
			t.Fatal(err)
		}
		holds := pgConnect(t, target.Address, "postgres", target.Login["password"], "postgres")
		for n := range 12 {
			root.must(fmt.Sprintf("CREATE ROLE crowd%d", n), fmt.Sprintf("GRANT crowd%d TO %s", n, account))
		}
		holds.must("BEGIN")
		for n := range 12 {
			holds.must(fmt.Sprintf("GRANT crowd%d TO %s WITH ADMIN OPTION", n, account))
		}
		began := time.Now()
		err := d.End(bg, target, account, rights)
		if took := time.Since(began); took > 25*time.Second {
			t.Errorf("it took %s: %v", took, err)
		}
		if got := root.must("SELECT count(*) FROM pg_shdepend WHERE deptype = 'a' AND refobjid IN (SELECT oid FROM pg_roles WHERE rolname = '" + account + "')"); got != "0" {
			t.Errorf("%s of its rights are left: %v", got, err)
		}
		_, _ = holds.ask("ROLLBACK") // the vault may have ended it: it kept the account's name there
		if err := d.End(bg, target, account, rights); err != nil {
			t.Error(err)
		}
		root.gone()
	})
}

// The vault takes the account out of the roles that others let it into, first of all. Somebody lets it into
// one later, while the vault waits for somebody else. It is not said that the account may do nothing.
func TestARoleThatItIsLetIntoMeanwhileOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_later_live0051"
		manager := weakManager(t, target, root)
		d, rights := apart(PostgreSQL{}), Values{"level": "write", "databases": "shop"}
		if _, err := d.Create(bg, manager, account, rights, soon()); err != nil {
			t.Fatal(err)
		}
		root.must("CREATE ROLE crowd0")
		holds := pgConnect(t, target.Address, "postgres", target.Login["password"], "postgres")
		holds.must("BEGIN", "ALTER ROLE "+account+" CONNECTION LIMIT 20") // this admin may not end that
		watch := pgConnect(t, target.Address, "postgres", target.Login["password"], "postgres")
		ctx, stop := context.WithCancel(bg)
		var busy sync.WaitGroup
		defer busy.Wait()
		defer stop()
		busy.Add(1)
		go func() { // when the vault waits for the second time, it has looked at the roles already
			defer busy.Done()
			for waits, times := false, 0; ctx.Err() == nil && times < 2; time.Sleep(50 * time.Millisecond) {
				now, err := watch.ask("SELECT count(*) FROM pg_stat_activity WHERE usename = 'manager' AND wait_event_type = 'Lock'")
				if err == nil && (now != "0") != waits {
					if waits = !waits; waits {
						times++
					}
				}
			}
			_, _ = watch.ask("GRANT crowd0 TO " + account)
		}()
		err := d.End(bg, manager, account, rights)
		member := root.must("SELECT count(*) FROM pg_auth_members WHERE roleid = 'crowd0'::regrole AND member IN (SELECT oid FROM pg_roles WHERE rolname = '" + account + "')")
		if err == nil || member != "0" && (strings.Contains(err.Error(), "may do nothing there any more") || !strings.Contains(err.Error(), "member of crowd0")) {
			t.Errorf("it is a member of a role (%s), and the vault says: %v", member, err)
		}
		stop()
		busy.Wait()
		holds.must("ROLLBACK")
		if err := d.End(bg, manager, account, rights); err != nil {
			t.Error(err)
		}
		root.gone()
	})
}

// The account made things in a schema that it may enter only through a role that somebody let it into, and
// so may the vault's admin, which is no superuser and gets there only as the account. It leaves that role
// when its things there are deleted, not before. Somebody uses one of them, so that all go piece by piece.
func TestThingsWhereOnlyARoleLetsItInOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_through_live0052"
		manager := weakManager(t, target, root)
		d, rights := apart(PostgreSQL{}), Values{"level": "write", "databases": "shop"}
		login, err := d.Create(bg, manager, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		// A schema that is not the admin's to give, made after the account: only the role leads there.
		root.must("CREATE ROLE crowd0", "CREATE ROLE "+appOfShop+" LOGIN PASSWORD 'Its-own-1'", "GRANT crowd0 TO "+account)
		shop := pgConnect(t, target.Address, "postgres", target.Login["password"], "shop")
		shop.must("CREATE SCHEMA s", "GRANT USAGE, CREATE ON SCHEMA s TO crowd0", "GRANT USAGE ON SCHEMA s TO "+appOfShop)
		app := pgConnect(t, target.Address, appOfShop, "Its-own-1", "shop")
		pgConnect(t, target.Address, account, login["password"], "shop").must("CREATE TABLE s.older (id int)", "CREATE TABLE s.used (id int)", "CREATE TABLE s.newer (id int)", "GRANT SELECT ON s.used TO "+appOfShop)
		app.must("BEGIN", "SELECT * FROM s.used")
		if err := d.End(bg, manager, account, rights); err == nil || !strings.Contains(err.Error(), appOfShop+" (SELECT") {
			t.Errorf("it does not say who uses a table: %v", err)
		}
		if got := shop.must("SELECT count(*) FROM pg_class WHERE relnamespace = 's'::regnamespace AND relname IN ('older', 'newer')"); got != "0" {
			t.Errorf("%s of its tables that nobody uses are left", got)
		}
		app.must("ROLLBACK")
		if err := d.End(bg, manager, account, rights); err != nil {
			t.Error(err)
		}
		root.gone()
	})
}

// A limit that is known. The account has left the role that led to a schema, and not all that it made
// there was deleted with that try. An admin that is no superuser comes to those things only as the account,
// so it can delete no more of them. The vault says what is in the way; what is left can do nothing, and goes
// as soon as somebody lets the admin in there.
func TestWhatIsLeftWhereOnlyARoleLedOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_stays_live0053"
		manager := weakManager(t, target, root)
		d, rights := apart(PostgreSQL{}), Values{"level": "write", "databases": "shop"}
		login, err := d.Create(bg, manager, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		root.must("CREATE ROLE crowd0", "CREATE ROLE "+appOfShop+" LOGIN PASSWORD 'Its-own-1'", "GRANT crowd0 TO "+account)
		shop := pgConnect(t, target.Address, "postgres", target.Login["password"], "shop")
		shop.must("CREATE SCHEMA s", "GRANT USAGE, CREATE ON SCHEMA s TO crowd0", "GRANT USAGE ON SCHEMA s TO "+appOfShop)
		pgConnect(t, target.Address, account, login["password"], "shop").must("CREATE TABLE s.older (id int)", "CREATE TABLE s.used (id int)", "CREATE TABLE s.newer (id int)", "GRANT SELECT ON s.used TO "+appOfShop)
		app := pgConnect(t, target.Address, appOfShop, "Its-own-1", "shop")
		app.must("BEGIN", "SELECT * FROM s.used")
		short, stop := context.WithTimeout(bg, 7*time.Second) // no time to delete anything piece by piece
		defer stop()
		if err := (PostgreSQL{}).End(short, manager, account, rights); err == nil || !strings.Contains(err.Error(), "no time") {
			t.Errorf("the first try had no time, and says: %v", err)
		}
		out := root.must("SELECT count(*) FROM pg_auth_members WHERE member = '"+account+"'::regrole") == "0"
		// How often a table was to be deleted is counted by the server, as in the test of very many things.
		shop.must("CREATE SEQUENCE public.asked", "GRANT USAGE ON SEQUENCE public.asked TO PUBLIC", "CREATE FUNCTION public.count_asked() RETURNS event_trigger LANGUAGE plpgsql AS $$ BEGIN PERFORM nextval('public.asked'); END $$",
			"CREATE EVENT TRIGGER counts_asked ON ddl_command_start WHEN TAG IN ('DROP TABLE') EXECUTE FUNCTION public.count_asked()")
		err = d.End(bg, manager, account, rights)
		asked := shop.must("SELECT CASE WHEN is_called THEN last_value ELSE 0 END::text FROM public.asked")
		shop.must("DROP EVENT TRIGGER counts_asked")
		shown := "" // the vault shows only the beginning of it
		if err != nil {
			shown = OneLine(err.Error())
			shown = shown[:min(len(shown), Shown)]
		}
		if out { // until version 15 this admin may take it out of a role that it did not make
			if !strings.Contains(shown, "permission denied for schema s") || !strings.Contains(shown, "Let the admin user in there, or delete that yourself") {
				t.Errorf("what is in the way, and what to do, is not in what the vault shows: %v", err)
			}
			// This comes with every try, for as long as nobody lets the admin in. So each of the three is asked
			// for once in each of the two rounds, and once more with the others, which a round does in two
			// parts at most: ten times. Not each time again through a role in between, which gives the admin
			// nothing that it does not have, and leaves its traces on the server.
			if n, _ := strconv.Atoi(asked); n < 3 || n > 10 {
				t.Errorf("a table was to be deleted %d times", n)
			}
			if _, err := pgLogin(target.Address, account, login["password"], "shop"); err == nil {
				t.Error("it still signs in")
			}
			shop.must("GRANT USAGE ON SCHEMA s TO manager")
			if err := d.End(bg, manager, account, rights); err == nil || strings.Contains(err.Error(), "permission denied") {
				t.Errorf("the admin was let in, and the vault says: %v", err)
			}
			if got := shop.must("SELECT count(*) FROM pg_class WHERE relnamespace = 's'::regnamespace AND relname IN ('older', 'newer')"); got != "0" {
				t.Errorf("%s of its tables that nobody uses are left", got)
			}
		} else if !strings.Contains(shown, "it is still a member of crowd0") {
			t.Errorf("that it is still let into a role is not in what the vault shows: %v", err)
		}
		app.must("ROLLBACK")
		if err := d.End(bg, manager, account, rights); err != nil {
			t.Error(err)
		}
		root.gone()
	})
}
