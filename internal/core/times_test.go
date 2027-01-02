package core

import (
	"database/sql"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// Times are stored as text, and the database compares and sorts them as text. Written with the
// zeros at their end cut off, "...00.04Z" came after "...00.049Z" and a whole second after every
// moment within it. Every time has nine digits behind the second now.
func TestTimesAreWrittenSoThatTheySortAsText(t *testing.T) {
	base := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	inOrder := []time.Time{
		base, // a whole second: was "...10:00:00Z"
		base.Add(time.Nanosecond),
		base.Add(40 * time.Millisecond), // was "...00.04Z"
		base.Add(49 * time.Millisecond), // was "...00.049Z"
		base.Add(500 * time.Millisecond),
		base.Add(time.Second - time.Nanosecond),
		base.Add(time.Second),
		base.Add(time.Minute),
		base.Add(24 * time.Hour),
	}
	var written []string
	for _, at := range inOrder {
		w := ts(at)
		if len(w) != 30 || !strings.HasSuffix(w, "Z") || !parseTS(w).Equal(at) {
			t.Errorf("%v is written as %q, read as %v", at, w, parseTS(w))
		}
		written = append(written, w)
	}
	if !slices.IsSorted(written) {
		t.Errorf("as text they are not in the order of time: %q", written)
	}
	if got := ts(time.Date(2026, 12, 29, 11, 0, 0, 40_000_000, time.FixedZone("", 3600))); got != "2026-12-29T10:00:00.040000000Z" {
		t.Errorf("a time of another zone is written in UTC: %q", got)
	}
	// What was written before is still read.
	for old, want := range map[string]time.Time{"2026-12-29T10:00:00.04Z": base.Add(40 * time.Millisecond), "2026-12-29T10:00:00Z": base, "2026-12-29T11:00:00+01:00": base} {
		if got := parseTS(old); !got.Equal(want) {
			t.Errorf("%q is read as %v", old, got)
		}
	}
}

// What that means on the board: the messages of a project are listed by their time, newest
// first. Written within the same hundredth of a second, they changed places.
func TestRowsWrittenWithinAMomentKeepTheirOrder(t *testing.T) {
	s, _ := newTestService(t) // its clock goes on by a millisecond with every look at it
	p := mustProject(t, s, "/opt/shop")
	var want []string
	for i := 1; i <= 40; i++ {
		body := fmt.Sprintf("note %02d", i)
		if _, err := s.CreateNote(ctx, p.Handle, gen.NoteCreate{Body: body}); err != nil {
			t.Fatal(err)
		}
		want = append([]string{body}, want...)
	}
	detail, err := s.GetProject(ctx, p.Handle)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range detail.Messages {
		got = append(got, m.Body)
	}
	if !slices.Equal(got, want) {
		t.Errorf("newest first:\n got %v\nwant %v", got, want)
	}
}

// timeColumns are the columns of the database that hold a time, by their names.
var timeColumn = regexp.MustCompile(`(^|_)(at|until|since|ts)$|^last_seen$|^(first|last)_used$|^vault_shut$`)

func textColumns(t *testing.T, db *sql.DB) []string {
	t.Helper()
	var tables, out []string
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	rows.Close()
	for _, table := range tables {
		cols, err := db.Query(`SELECT name FROM pragma_table_info(?) WHERE upper(type) = 'TEXT'`, table)
		if err != nil {
			t.Fatal(err)
		}
		for cols.Next() {
			var name string
			if err := cols.Scan(&name); err != nil {
				t.Fatal(err)
			}
			out = append(out, table+"."+name)
		}
		cols.Close()
	}
	return out
}

// The times that were stored before are brought into the same form by one entry of the
// migrations: the same moments, written with nine digits. What is no time of ours stays.
func TestStoredTimesAreBroughtIntoTheSameForm(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	if _, err := s.CreateNote(ctx, p.Handle, gen.NoteCreate{Body: "Mind the backups"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateTodo(ctx, p.Handle, gen.TodoCreate{Title: "Renew the certificate"}, Caller{Human: true}); err != nil {
		t.Fatal(err)
	}
	set := func(table, column, value string) {
		t.Helper()
		res, err := s.db.Exec(`UPDATE `+table+` SET `+column+` = ?`, value)
		if err != nil {
			t.Fatal(err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			t.Fatalf("no row in %s", table)
		}
	}
	get := func(table, column string) string {
		t.Helper()
		var v sql.NullString
		if err := s.db.QueryRow(`SELECT ` + column + ` FROM ` + table + ` LIMIT 1`).Scan(&v); err != nil {
			t.Fatal(err)
		}
		if !v.Valid {
			return "NULL"
		}
		return v.String
	}
	cases := []struct{ table, column, was, want string }{
		{"projects", "created_at", "2026-11-19T09:00:00.04Z", "2026-11-19T09:00:00.040000000Z"},
		{"projects", "updated_at", "2026-11-19T09:00:00Z", "2026-11-19T09:00:00.000000000Z"},
		{"messages", "created_at", "2026-11-19T09:00:00.123456789Z", "2026-11-19T09:00:00.123456789Z"},
		{"messages", "acked_at", "2026-11-19T09:00:00.1Z", "2026-11-19T09:00:00.100000000Z"},
		{"todos", "due_at", "2026-11-20T12:00:00Z", "2026-11-20T12:00:00.000000000Z"},
		{"todos", "created_at", "2026-11-19T09:00:00.12345678Z", "2026-11-19T09:00:00.123456780Z"},
		{"events", "ts", "2026-11-19T09:00:00.049Z", "2026-11-19T09:00:00.049000000Z"},
		// What this program never wrote is not touched: another zone, no time at all.
		{"todos", "updated_at", "2026-11-19T10:00:00.5+01:00", "2026-11-19T10:00:00.5+01:00"},
		{"messages", "delivered_at", "soon", "soon"},
		{"messages", "written_at", "2026-11-19T09:00:00.12x4Z", "2026-11-19T09:00:00.12x4Z"},
	}
	for _, c := range cases {
		set(c.table, c.column, c.was)
	}
	if got := get("todos", "done_at"); got != "NULL" {
		t.Fatalf("a todo that is open: %q", got)
	}
	again := func() {
		t.Helper()
		if _, err := s.db.Exec(`PRAGMA user_version = 35`); err != nil {
			t.Fatal(err)
		}
		if err := migrate(s.db); err != nil {
			t.Fatal(err)
		}
		for _, c := range cases {
			if got := get(c.table, c.column); got != c.want {
				t.Errorf("%s.%s: %q became %q, want %q", c.table, c.column, c.was, got, c.want)
			} else if was, now := parseTS(c.was), parseTS(got); !was.IsZero() && !was.Equal(now) {
				t.Errorf("%s.%s: %q is another moment than %q", c.table, c.column, got, c.was)
			}
		}
		if got := get("todos", "done_at"); got != "NULL" {
			t.Errorf("no time stays no time: %q", got)
		}
	}
	again()
	again() // twice is as good as once
	var version int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil || version != len(migrations) {
		t.Errorf("the database is at entry %d of %d: %v", version, len(migrations), err)
	}
}

// An older version that is used again for a while writes its times the short way into a database
// that has had the entry. They get their digits at the next start of this one. So does the one
// column that the entry left out: when a project's vault was shut.
func TestShortTimesWrittenAfterwardsGetTheirDigitsAtTheNextStart(t *testing.T) {
	dir := t.TempDir()
	clock := &fakeClock{t: time.Date(2026, 11, 19, 9, 0, 0, 0, time.UTC)}
	open := func() *Service {
		t.Helper()
		s, err := Open(Options{DataDir: dir, Version: "test", Now: clock.now})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	first, second := mustProject(t, s, "/opt/a"), mustProject(t, s, "/opt/b")
	for _, body := range []string{"first", "second"} {
		if _, err := s.CreateNote(ctx, first.Handle, gen.NoteCreate{Body: body}); err != nil {
			t.Fatal(err)
		}
	}
	var version int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil || version != len(migrations) {
		t.Fatalf("the database is at entry %d of %d: %v", version, len(migrations), err)
	}
	// What a version from before the entry writes: the zeros at the end cut off.
	for _, q := range []string{
		`UPDATE messages SET created_at = '2026-11-19T10:00:00.04Z' WHERE body = 'first'`,
		`UPDATE messages SET created_at = '2026-11-19T10:00:00.049Z' WHERE body = 'second'`,
		`UPDATE projects SET vault_shut = '2026-11-19T10:00:00.04Z', updated_at = '2026-11-19T10:00:00Z' WHERE id = '` + first.Id + `'`,
		`UPDATE projects SET vault_shut = '2026-11-19T10:00:00.049Z', updated_at = 'no time' WHERE id = '` + second.Id + `'`,
	} {
		if res, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		} else if n, _ := res.RowsAffected(); n != 1 {
			t.Fatalf("%d rows: %s", n, q)
		}
	}
	s.Close()

	s = open()
	defer s.Close()
	stored := func(q string) (out []string) {
		t.Helper()
		rows, err := s.db.Query(q)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var v string
			if err := rows.Scan(&v); err != nil {
				t.Fatal(err)
			}
			out = append(out, v)
		}
		return out
	}
	if got, want := stored(`SELECT created_at FROM messages ORDER BY created_at DESC`), []string{"2026-11-19T10:00:00.049000000Z", "2026-11-19T10:00:00.040000000Z"}; !slices.Equal(got, want) {
		t.Errorf("the messages, newest first: %v, want %v", got, want)
	}
	if got, want := stored(`SELECT vault_shut FROM projects ORDER BY vault_shut, rowid`), []string{"2026-11-19T10:00:00.040000000Z", "2026-11-19T10:00:00.049000000Z"}; !slices.Equal(got, want) {
		t.Errorf("when the vaults were shut, in their order: %v, want %v", got, want)
	}
	if got, want := stored(`SELECT updated_at FROM projects ORDER BY rowid`), []string{"2026-11-19T10:00:00.000000000Z", "no time"}; !slices.Equal(got, want) {
		t.Errorf("a whole second gets its digits, and what is no time stays: %v, want %v", got, want)
	}
}

// Taking a tick back puts the todo's times back as they were kept before the tick. What an
// older version kept there has the short form: it is written back in the stored one.
func TestTakingATickBackWritesTimesInTheStoredForm(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	human := Caller{Human: true}
	due := time.Date(2026, 11, 20, 12, 0, 0, 40_000_000, time.UTC)
	td, err := s.CreateTodo(ctx, p.Handle, gen.TodoCreate{Title: "Renew the certificate", DueAt: &due}, human)
	if err != nil {
		t.Fatal(err)
	}
	done := true
	if _, err := s.UpdateTodo(ctx, td.Id, gen.TodoPatch{Done: &done}, human); err != nil {
		t.Fatal(err)
	}
	// As a version from before the stored form kept it.
	res, err := s.db.Exec(`UPDATE todos SET before_tick = json_set(before_tick, '$.due_at', '2026-11-20T12:00:00.04Z') WHERE id = ? AND before_tick IS NOT NULL`, td.Id)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		t.Fatal("nothing was kept before the tick")
	}
	if _, err := s.UndoTodo(ctx, td.Id, human); err != nil {
		t.Fatal(err)
	}
	var stored string
	if err := s.db.QueryRow(`SELECT due_at FROM todos WHERE id = ?`, td.Id).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != ts(due) {
		t.Errorf("after taking the tick back, the day it is due is stored as %q, want %q", stored, ts(due))
	}
}

// The entry names every column that held a time when it was written. A column that comes later
// needs none: its times are written in the new form from its first day.
func TestTheEntryForStoredTimesLeavesNoColumnOut(t *testing.T) {
	const entry = 36
	if len(migrations) < entry {
		t.Fatalf("there are %d entries", len(migrations))
	}
	db, err := sql.Open("sqlite", "file:"+t.TempDir()+"/then.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for i, q := range migrations[:entry] {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("entry %d: %v", i+1, err)
		}
	}
	var named []string
	for _, column := range textColumns(t, db) {
		if timeColumn.MatchString(column[strings.Index(column, ".")+1:]) {
			named = append(named, column)
		}
	}
	if len(named) < 70 {
		t.Fatalf("only %d columns are named like a time: %v", len(named), named)
	}
	// The entry left one out, and cannot be changed any more: what is done at every start has it.
	const leftOut = "projects.vault_shut"
	atStart := sameFormSQL(timesWrittenShort)
	for _, column := range named {
		table, name, _ := strings.Cut(column, ".")
		if in := strings.Contains(migrations[entry-1], "UPDATE "+table+" SET "+name+" = "); in == (column == leftOut) {
			t.Errorf("%s holds a time: in the entry %v", column, in)
		}
		if !strings.Contains(atStart, "UPDATE "+table+" SET "+name+" = ") {
			t.Errorf("%s holds a time and is not looked at when the database is opened", column)
		}
	}
	if got := strings.Count(migrations[entry-1], "UPDATE "); got != len(named)-1 {
		t.Errorf("the entry changes %d columns, %d are named like a time", got, len(named))
	}
	if got := strings.Count(atStart, "UPDATE "); got != len(named) {
		t.Errorf("%d columns are looked at when the database is opened, %d are named like a time", got, len(named))
	}
}
