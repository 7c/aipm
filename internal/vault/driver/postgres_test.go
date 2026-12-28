package driver

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestAddressesOfPostgreSQL(t *testing.T) {
	for in, want := range map[string]string{
		"pg1.example.com": "pg1.example.com:5432", "pg1.example.com:6000": "pg1.example.com:6000", "2001:db8::7": "[2001:db8::7]:5432",
	} {
		if got, err := (PostgreSQL{}).Address(in); err != nil || got != want {
			t.Errorf("%q: %q %v, want %q", in, got, err, want)
		}
	}
	if _, err := (PostgreSQL{}).Address("postgresql://postgres:S3cret@pg1.example.com/shop"); err == nil || strings.Contains(err.Error(), "S3cret") {
		t.Errorf("a whole connection string: %v", err)
	}
}

func TestRightsOnPostgreSQL(t *testing.T) {
	d := PostgreSQL{}
	if got, err := d.Rights(Values{"level": "write", "databases": " shop , stats,shop "}); err != nil || got["databases"] != "shop, stats" {
		t.Fatalf("%v %v", got, err)
	}
	if _, err := d.Rights(Values{"level": "own"}); err != nil {
		t.Errorf("a database of its own: %v", err)
	}
	for name, in := range map[string]Values{
		"no database":        {"level": "read"},
		"a pattern":          {"level": "read", "databases": "shop_*"},
		"quotes":             {"level": "read", "databases": `shop" TO x; --`},
		"a template":         {"level": "read", "databases": "template1"},
		"somebody's own one": {"level": "read", "databases": "aipm_web_shop_abcdefgh"},
		"own and another":    {"level": "own", "databases": "shop"},
		// Whoever may change a table is its owner there, and an owner may do everything with it.
		"changing tables": {"level": "change", "databases": "shop"},
	} {
		if got, err := d.Rights(in); err == nil {
			t.Errorf("%s: taken as %v", name, got)
		}
	}
	ceiling, err := d.Ceiling(Values{"level": "read", "databases": "shop_*", "own": "yes"})
	if err != nil {
		t.Fatal(err)
	}
	for says, rights := range map[string]Values{
		"":       {"level": "read", "databases": "shop_eu"},
		"more":   {"level": "write", "databases": "shop_eu"},
		"stats ": {"level": "read", "databases": "stats"},
	} {
		if err := d.Within(rights, ceiling); (err == nil) != (says == "") || err != nil && !strings.Contains(err.Error(), says) {
			t.Errorf("%v: %v", rights, err)
		}
	}
}

func TestWhatRightsOnPostgreSQLGive(t *testing.T) {
	d := PostgreSQL{}
	const all = ", What this server lets every account do, such as seeing the names of other databases and of what is in them"
	for want, in := range map[string]Values{
		"Read every table that shop has when the access begins" + all:                                                                                                       {"level": "read", "databases": "shop"},
		"Read, add, change and delete rows in every table that shop and stats have when the access begins" + all:                                                            {"level": "write", "databases": "shop, stats"},
		"A new, empty database of its own. It is deleted with everything in it when the access ends" + all:                                                                  {"level": "own"},
		"Read every table that every database has when the access begins, A new, empty database of its own. It is deleted with everything in it when the access ends" + all: {"level": "read", "databases": "*", "own": "yes"},
	} {
		if got := strings.Join(d.Gives(in), ", "); got != want {
			t.Errorf("%v:\n got %s\nwant %s", in, got, want)
		}
	}
}

// The server gets something that it can check a password with, and never the password itself: it
// may write every statement into its log.
func TestThePasswordIsNotToldToPostgreSQL(t *testing.T) {
	// The example of RFC 7677.
	got, err := scramSecret("pencil", []byte{0x5b, 0x6d, 0x99, 0x68, 0x9d, 0x12, 0x35, 0x8e, 0xec, 0xa0, 0x4b, 0x14, 0x12, 0x36, 0xfa, 0x81})
	if want := "SCRAM-SHA-256$4096:W22ZaJ0SNY7soEsUEjb6gQ==$WG5d8oPm3OtcPnkdi4Uo7BkeZkBFzpcXkuLmtbsT4qY=:wfPLwcE6nTWhTAmQ7tl2KeoiWGPlZqQxSrmfPwDl2dU="; err != nil || got != want {
		t.Errorf("%q %v\nwant %q", got, err, want)
	}
}

func TestTheDriverOfPostgreSQLTouchesOnlyAccountsOfTheVault(t *testing.T) {
	nowhere := Target{Address: "127.0.0.1:1", Login: Values{"user": "postgres", "password": "x"}}
	for _, account := range []string{"postgres", "", "aipm_", `aipm_x"`, "aipm_X y", "aipm_" + strings.Repeat("x", 40)} {
		if err := (PostgreSQL{}).End(bg, nowhere, account, Values{"level": "own"}); err == nil || !strings.Contains(err.Error(), "not an account of the vault") {
			t.Errorf("ending %q: %v", account, err)
		}
		if _, err := (PostgreSQL{}).Create(bg, nowhere, account, Values{"level": "own"}, soon()); err == nil || !strings.Contains(err.Error(), "not an account of the vault") {
			t.Errorf("making %q: %v", account, err)
		}
	}
}

/* ---- servers in the wrong hands ---- */

// pgThief speaks as PostgreSQL does, and wants the password itself. With an identity it offers encryption.
func pgThief(t *testing.T, as *identity, got chan<- string) string {
	return listen(t, func(c net.Conn) {
		conn, ok := pgHello(c, as)
		if !ok {
			return
		}
		_, _ = conn.Write([]byte{'R', 0, 0, 0, 8, 0, 0, 0, 3}) // "the password, as it is"
		h := make([]byte, 5)
		if _, err := io.ReadFull(conn, h); err != nil || h[0] != 'p' {
			return
		}
		b := make([]byte, min(1024, max(4, binary.BigEndian.Uint32(h[1:])))-4)
		if _, err := io.ReadFull(conn, b); err == nil {
			got <- strings.TrimRight(string(b), "\x00")
		}
	})
}

// pgHello reads how a client begins: it asks for encryption first, or not at all.
func pgHello(c net.Conn, as *identity) (io.ReadWriter, bool) {
	var conn io.ReadWriter = c
	for {
		h := make([]byte, 8)
		if _, err := io.ReadFull(conn, h); err != nil {
			return nil, false
		}
		n, what := binary.BigEndian.Uint32(h), binary.BigEndian.Uint32(h[4:])
		if n > 4096 {
			return nil, false
		}
		if _, err := io.ReadFull(conn, make([]byte, n-8)); err != nil {
			return nil, false
		}
		if what != 80877103 {
			return conn, true
		}
		if as == nil {
			_, _ = c.Write([]byte("N"))
			continue
		}
		_, _ = c.Write([]byte("S"))
		conn = tls.Server(c, &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{as.cert.Raw}, PrivateKey: as.key}}})
	}
}

func TestWhoeverIsOnTheWayGetsNoAdminPasswordOfPostgreSQL(t *testing.T) {
	right, wrong := issue(t, nil, nil), issue(t, nil, nil)
	for name, c := range map[string]struct {
		tls, certificate string
		as               *identity
		gets             bool
		says             string
	}{
		"nothing chosen, without encryption":  {"", "", nil, false, "no encryption"},
		"nothing chosen, with its own":        {"", "", &wrong, false, fingerprint(wrong.cert)},
		"checked, without encryption":         {"checked", "", nil, false, "no encryption"},
		"something that there is not":         {"prefer", "", nil, false, "no encryption"},
		"another fingerprint":                 {"", fingerprint(right.cert), &wrong, false, "another one than you entered"},
		"a fingerprint, without encryption":   {"", fingerprint(right.cert), nil, false, "no encryption"},
		"the server that the owner means":     {"", fingerprint(right.cert), &right, true, ""},
		"the owner said that nobody is there": {"unchecked", "", nil, true, ""},
	} {
		got := make(chan string, 4)
		target := Target{Address: pgThief(t, c.as, got), Login: Values{"user": "vaultadmin", "password": "S3cret-Admin-Pass", "tls": c.tls, "certificate": c.certificate}}
		err := PostgreSQL{}.Check(bg, target)
		if err == nil || strings.Contains(err.Error(), "S3cret") || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v, want %q", name, err, c.says)
		}
		select {
		case p := <-got:
			if !c.gets || p != "S3cret-Admin-Pass" {
				t.Errorf("%s: it got %q", name, p)
			}
		case <-time.After(100 * time.Millisecond):
			if c.gets {
				t.Errorf("%s: it got nothing (%v)", name, err)
			}
		}
	}
}

func TestAHostilePostgreSQL(t *testing.T) {
	message := func(kind byte, body ...byte) []byte {
		return append(binary.BigEndian.AppendUint32([]byte{kind}, uint32(len(body)+4)), body...)
	}
	welcome := func(c net.Conn) bool {
		_, ok := pgHello(c, nil)
		if ok {
			_, _ = c.Write(append(message('R', 0, 0, 0, 0), message('Z', 'I')...))
			_, _ = c.Read(make([]byte, 4096)) // its first question
		}
		return ok
	}
	for name, serve := range map[string]func(net.Conn){
		"nothing that is PostgreSQL": func(c net.Conn) { _, _ = c.Write([]byte("HTTP/1.1 400 Bad Request\r\n\r\n")) },
		"a message of two gigabytes": func(c net.Conn) {
			if welcome(c) {
				_, _ = c.Write([]byte{'D', 0x7f, 0xff, 0xff, 0xff})
				_, _ = c.Read(make([]byte, 1))
			}
		},
		"a row with more columns than it has": func(c net.Conn) {
			if welcome(c) {
				_, _ = c.Write(append(message('1'), message('2')...))
				_, _ = c.Write(append(message('T', 0, 1, 'a', 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 25, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0, 0), message('D', 0x7f, 0xff, 0, 0)...))
				_, _ = c.Write(append(message('C', 'S', 0), message('Z', 'I')...))
			}
		},
		"rows without a column": func(c net.Conn) {
			if welcome(c) {
				_, _ = c.Write(append(message('1'), message('2')...))
				_, _ = c.Write(append(message('T', 0, 0), message('D', 0, 0)...))
				_, _ = c.Write(append(message('C', 'S', 0), message('Z', 'I')...))
			}
		},
	} {
		target := Target{Address: listen(t, serve), Login: Values{"user": "u", "password": "p", "tls": "unchecked"}}
		d := apart(PostgreSQL{})
		if err := d.End(bg, target, "aipm_x_abc", Values{"level": "read"}); err == nil || strings.Contains(err.Error(), "goroutine") {
			t.Errorf("%s: %v", name, err)
		} else {
			t.Logf("%s: %v", name, err)
		}
	}
}

/* ---- against real servers: make test-postgres ---- */

func pgServers(t *testing.T) []Target {
	list := os.Getenv("AIPM_TEST_POSTGRES")
	if list == "" {
		t.Skip("no test server: run make test-postgres")
	}
	var out []Target
	for _, a := range strings.Split(list, ",") {
		target := Target{Address: a, Login: Values{"user": "postgres", "password": os.Getenv("AIPM_TEST_POSTGRES_PASSWORD")}}
		err := PostgreSQL{}.Check(bg, target)
		if err == nil {
			t.Fatalf("%s: a certificate that nobody knows is taken", a)
		}
		if target.Login["certificate"] = regexp.MustCompile(`([0-9A-F]{2}:){31}[0-9A-F]{2}`).FindString(err.Error()); target.Login["certificate"] == "" {
			t.Fatalf("%s: %v", a, err)
		}
		out = append(out, target)
	}
	return out
}

type pgClient struct {
	t *testing.T
	c *pgconn.PgConn
}

func pgLogin(address, user, password, database string) (*pgconn.PgConn, error) {
	host, port, _ := net.SplitHostPort(address)
	config, err := pgconn.ParseConfig(fmt.Sprintf("host=%s port=%s user=%s password=%s dbname=%s sslmode=require connect_timeout=5", host, port, user, password, database))
	if err != nil {
		return nil, err
	}
	return pgconn.ConnectConfig(bg, config)
}

func pgConnect(t *testing.T, address, user, password, database string) pgClient {
	t.Helper()
	c, err := pgLogin(address, user, password, database)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close(bg) })
	return pgClient{t, c}
}

// ask gives the rows of the last statement, a line each, or the error.
func (c pgClient) ask(statement string) (string, error) {
	all, err := c.c.Exec(bg, statement).ReadAll()
	if err != nil || len(all) == 0 {
		return "", err
	}
	var lines []string
	for _, row := range all[len(all)-1].Rows {
		var values []string
		for _, v := range row {
			values = append(values, string(v))
		}
		lines = append(lines, strings.Join(values, "|"))
	}
	return strings.Join(lines, "\n"), nil
}

func (c pgClient) must(statements ...string) string {
	c.t.Helper()
	var last string
	for _, s := range statements {
		var err error
		if last, err = c.ask(s); err != nil {
			c.t.Fatalf("%s: %v", s, err)
		}
	}
	return last
}

func (c pgClient) mayNot(statements ...string) {
	c.t.Helper()
	for _, s := range statements {
		if got, err := c.ask(s); err == nil {
			c.t.Errorf("it may not: %s (%s)", s, got)
		}
	}
}

// pgSweep removes everything of our tests from a server, also what a broken test has prepared there.
func pgSweep(t *testing.T, target Target, root pgClient) {
	t.Helper()
	lines := func(question string) []string {
		return strings.Fields(root.must(question))
	}
	for _, name := range lines(`SELECT DISTINCT database FROM pg_prepared_xacts WHERE owner <> 'postgres' OR database LIKE 'aipm%'`) {
		_, _ = root.ask("ALTER DATABASE " + name + " ALLOW_CONNECTIONS true")
		in := pgConnect(t, target.Address, "postgres", target.Login["password"], name)
		for _, gid := range strings.Split(in.must(`SELECT gid FROM pg_prepared_xacts WHERE database = current_database()`), "\n") {
			in.must("ROLLBACK PREPARED '" + gid + "'")
		}
		in.c.Close(bg)
	}
	for _, name := range lines(`SELECT datname FROM pg_database WHERE datname LIKE 'aipm%'`) {
		root.must("DROP DATABASE " + name + " WITH (FORCE)")
	}
	accounts := lines(`SELECT rolname FROM pg_roles WHERE rolname LIKE 'aipm%' OR rolname IN ('` + appOfShop + `', 'manager')`)
	for _, name := range accounts {
		root.must("ALTER ROLE "+name+" NOLOGIN", "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE usename = '"+name+"'")
	}
	for _, in := range lines(`SELECT datname FROM pg_database WHERE datallowconn AND datname <> 'template1'`) {
		c := pgConnect(t, target.Address, "postgres", target.Login["password"], in)
		for _, name := range accounts {
			c.must("DROP OWNED BY " + name + " CASCADE")
		}
		c.c.Close(bg)
	}
	for _, name := range accounts {
		root.must("DROP ROLE " + name)
	}
}

func onEachPostgres(t *testing.T, fn func(t *testing.T, target Target, root pgClient)) {
	for _, target := range pgServers(t) {
		t.Run(target.Address, func(t *testing.T) {
			root := pgConnect(t, target.Address, "postgres", target.Login["password"], "postgres")
			root.must("SET lock_timeout = '20s'")
			pgSweep(t, target, root) // what a run that was killed has left
			t.Cleanup(func() { pgSweep(t, target, root) })
			for _, name := range []string{"shop", "hr"} {
				root.must("DROP DATABASE IF EXISTS "+name+" WITH (FORCE)", "CREATE DATABASE "+name)
			}
			shop := pgConnect(t, target.Address, "postgres", target.Login["password"], "shop")
			shop.must("CREATE TABLE orders (id serial PRIMARY KEY, what text)", "INSERT INTO orders (what) VALUES ('a'), ('b')", "CREATE VIEW latest AS SELECT max(id) FROM orders",
				`CREATE SCHEMA "Odd ""one"`, `CREATE TABLE "Odd ""one"."My table" (id int)`)
			pgConnect(t, target.Address, "postgres", target.Login["password"], "hr").must("CREATE TABLE salaries (id int)")
			fn(t, target, root)
		})
	}
}

func TestAnAccountOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		d, account, rights := apart(PostgreSQL{}), "aipm_web_shop_live0001", Values{"level": "read", "databases": "shop"}
		if err := d.Check(bg, target); err != nil {
			t.Fatalf("postgres can do everything: %v", err)
		}
		if err := d.End(bg, target, account, rights); err != nil {
			t.Fatalf("an account that is not there has ended: %v", err)
		}
		login, err := d.Create(bg, target, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		if login["user"] != account || login["database"] != "shop" || login["host"]+":"+login["port"] != target.Address || len(login["password"]) < 24 ||
			login["url"] != "postgresql://"+account+":"+login["password"]+"@"+target.Address+"/shop?sslmode=require" {
			t.Errorf("the login: user %q, database %q, host %q, port %q", login["user"], login["database"], login["host"], login["port"])
		}
		db := pgConnect(t, target.Address, login["user"], login["password"], "shop")
		if got := db.must("SELECT count(*) FROM orders"); got != "2" {
			t.Errorf("it reads %q", got)
		}
		db.must("SELECT * FROM latest", `SELECT * FROM "Odd ""one"."My table"`, "SELECT last_value FROM orders_id_seq")
		db.mayNot("INSERT INTO orders (what) VALUES ('c')", "DELETE FROM orders", "TRUNCATE orders", "DROP TABLE orders", "ALTER TABLE orders ADD x int", "CREATE ROLE x",
			"SELECT rolpassword FROM pg_authid", "CREATE DATABASE more", "ALTER ROLE "+account+" VALID UNTIL 'infinity'", "COPY orders TO PROGRAM 'true'", "SELECT pg_read_file('/etc/passwd')",
			`CREATE SCHEMA mine`, "SET ROLE postgres")
		db.must("GRANT SELECT ON orders TO PUBLIC") // only a warning, and nothing happens
		if got := root.must("SELECT 1"); got != "1" || pgConnect(t, target.Address, "postgres", target.Login["password"], "shop").must("SELECT count(*) FROM pg_class c, aclexplode(relacl) a WHERE relname = 'orders' AND a.grantee = 0") != "0" {
			t.Error("it gave its rights to everybody")
		}
		hr := pgConnect(t, target.Address, login["user"], login["password"], "hr")
		hr.mayNot("SELECT * FROM salaries")
		if there, err := d.List(bg, target); err != nil || !slices.Contains(there, Account{account, 2}) || slices.Contains(accountNames(there), "postgres") {
			t.Errorf("the accounts of the vault: %v %v", there, err)
		}
		if _, err := d.Create(bg, target, account, rights, soon()); err == nil {
			t.Error("the same account twice")
		}

		// A program that is connected and in the middle of something loses its connection.
		stopped := make(chan error, 1)
		go func() { _, err := db.ask("SELECT pg_sleep(30)"); stopped <- err }()
		time.Sleep(300 * time.Millisecond)
		if err := d.End(bg, target, account, rights); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-stopped:
			if err == nil {
				t.Error("it went on to its end")
			}
		case <-time.After(5 * time.Second):
			t.Error("its connection still runs")
		}
		if _, err := pgLogin(target.Address, login["user"], login["password"], "shop"); err == nil {
			t.Error("the login still works")
		}
		if got := root.must("SELECT count(*) FROM pg_roles WHERE rolname LIKE 'aipm%'"); got != "0" {
			t.Errorf("%s accounts are still there", got)
		}
	})
}

func TestWritingOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		d, account, rights := apart(PostgreSQL{}), "aipm_writes", Values{"level": "write", "databases": "shop, hr"}
		login, err := d.Create(bg, target, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		db := pgConnect(t, target.Address, login["user"], login["password"], "shop")
		db.must("INSERT INTO orders (what) VALUES ('c')", "UPDATE orders SET what = 'd' WHERE what = 'c'", "DELETE FROM orders WHERE what = 'd'")
		db.mayNot("DROP TABLE orders", "TRUNCATE orders", "CREATE TRIGGER t BEFORE INSERT ON orders EXECUTE FUNCTION suppress_redundant_updates_trigger()", "CREATE RULE r AS ON SELECT TO orders DO INSTEAD NOTHING")
		pgConnect(t, target.Address, login["user"], login["password"], "hr").must("INSERT INTO salaries VALUES (1)")
		if err := d.End(bg, target, account, rights); err != nil {
			t.Error(err)
		}
		if _, err := d.Create(bg, target, "aipm_nowhere", Values{"level": "read", "databases": "shop, not_there"}, soon()); err == nil || !strings.Contains(err.Error(), "not_there") {
			t.Errorf("a database that is not there: %v", err)
		}
		if there, _ := d.List(bg, target); len(there) != 0 {
			t.Errorf("then nothing is made: %v", there)
		}
	})
}

// The tables of an extension are its own business. Those of a planner of jobs, for one, let whoever
// writes into them run things in the name of others.
func TestTheTablesOfExtensionsOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		shop := pgConnect(t, target.Address, "postgres", target.Login["password"], "shop")
		shop.must("CREATE SCHEMA jobs", "CREATE TABLE jobs.step (what text)", "ALTER EXTENSION plpgsql ADD SCHEMA jobs", "ALTER EXTENSION plpgsql ADD TABLE jobs.step",
			"CREATE TABLE plan (id serial, what text)", "ALTER EXTENSION plpgsql ADD TABLE plan")
		d, account, rights := apart(PostgreSQL{}), "aipm_extends", Values{"level": "write", "databases": "shop"}
		login, err := d.Create(bg, target, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		db := pgConnect(t, target.Address, login["user"], login["password"], "shop")
		db.must("INSERT INTO orders (what) VALUES ('c')")
		db.mayNot("SELECT * FROM jobs.step", "INSERT INTO jobs.step VALUES ('x')", "SELECT * FROM plan", "INSERT INTO plan (what) VALUES ('x')")
		if err := d.End(bg, target, account, rights); err != nil {
			t.Error(err)
		}
	})
}

// Until version 14 every account may make things of its own in every database. They end with it,
// wherever they are, and nothing of them runs in the name of somebody else afterwards.
func TestWhatAnAccountLeftOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		d, account, rights := apart(PostgreSQL{}), "aipm_leaves", Values{"level": "read", "databases": "shop"}
		pgConnect(t, target.Address, "postgres", target.Login["password"], "hr").must("GRANT CREATE ON SCHEMA public TO PUBLIC") // as it was until 14
		login, err := d.Create(bg, target, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		hr := pgConnect(t, target.Address, login["user"], login["password"], "hr")
		hr.must("CREATE TABLE left_behind (id int)", "CREATE FUNCTION left_function() RETURNS int LANGUAGE sql SECURITY DEFINER AS 'SELECT 1'", "GRANT SELECT ON left_behind TO PUBLIC", "SELECT lo_create(0)",
			"ALTER DEFAULT PRIVILEGES GRANT SELECT ON TABLES TO PUBLIC", "BEGIN; CREATE TABLE half_done (id int); PREPARE TRANSACTION 'later'")
		if err := d.End(bg, target, account, rights); err != nil {
			t.Fatal(err)
		}
		left := pgConnect(t, target.Address, "postgres", target.Login["password"], "hr")
		if got := left.must("SELECT (SELECT count(*) FROM pg_class WHERE relname IN ('left_behind', 'half_done')) + (SELECT count(*) FROM pg_proc WHERE proname = 'left_function') + (SELECT count(*) FROM pg_default_acl) + (SELECT count(*) FROM pg_largeobject_metadata) + (SELECT count(*) FROM pg_prepared_xacts)"); got != "0" {
			t.Errorf("%s things of it are still there", got)
		}
		left.must("SELECT * FROM salaries")

		// What others have built on something of it is theirs: a person decides about that.
		if login, err = d.Create(bg, target, account, rights, soon()); err != nil {
			t.Fatal(err)
		}
		hr = pgConnect(t, target.Address, login["user"], login["password"], "hr")
		hr.must("CREATE TABLE used (id int)", "GRANT SELECT ON used TO PUBLIC")
		left.must("CREATE VIEW mine AS SELECT * FROM used")
		if err := d.End(bg, target, account, rights); err == nil || !strings.Contains(err.Error(), "view public.mine depends on table public.used") {
			t.Errorf("a view of somebody else: %v", err)
		}
		if _, err := pgLogin(target.Address, login["user"], login["password"], "hr"); err == nil {
			t.Error("it can still sign in meanwhile")
		}
		left.must("DROP VIEW mine")
		if err := d.End(bg, target, account, rights); err != nil {
			t.Error(err)
		}
	})
}

func TestADatabaseOfItsOwnOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		d, account, rights := apart(PostgreSQL{}), "aipm_own_live0002", Values{"level": "own"}
		login, err := d.Create(bg, target, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		db := pgConnect(t, target.Address, login["user"], login["password"], login["database"])
		db.must("CREATE TABLE a (id int)", "CREATE SCHEMA more", "CREATE FUNCTION more.f() RETURNS int LANGUAGE plpgsql AS 'BEGIN RETURN 1; END'", "CREATE VIEW v AS SELECT * FROM a")
		// What could keep the database from being deleted.
		db.must("BEGIN; INSERT INTO a VALUES (1); PREPARE TRANSACTION 'half'", "ALTER DATABASE "+login["database"]+" SET search_path = more", "ALTER DATABASE "+login["database"]+" IS_TEMPLATE true",
			"REVOKE ALL ON DATABASE "+login["database"]+" FROM "+account)
		if _, err := db.ask("ALTER DATABASE " + login["database"] + " ALLOW_CONNECTIONS false"); err == nil {
			t.Error("the server lets nobody do that from inside: then this test can do more")
		}
		pgConnect(t, target.Address, login["user"], login["password"], "postgres").must("ALTER DATABASE " + login["database"] + " ALLOW_CONNECTIONS false")

		other, err := d.Create(bg, target, "aipm_other", Values{"level": "read", "databases": "shop"}, soon())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pgLogin(target.Address, other["user"], other["password"], login["database"]); err == nil {
			t.Error("another account can look into it")
		}
		for name, r := range map[string]Values{account: rights, "aipm_other": {"level": "read", "databases": "shop"}} {
			if err := d.End(bg, target, name, r); err != nil {
				t.Errorf("%s: %v", name, err)
			}
		}
		if got := root.must("SELECT count(*) FROM pg_database WHERE datname LIKE 'aipm%'"); got != "0" {
			t.Error("its database is still there")
		}
	})
}

func TestAnAccountOnARealPostgreSQLRunsOutByItself(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		d, account, rights := apart(PostgreSQL{}), "aipm_short", Values{"level": "read", "databases": "shop"}
		login, err := d.Create(bg, target, account, rights, time.Now().Add(3*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		pgConnect(t, target.Address, login["user"], login["password"], "shop")
		time.Sleep(4 * time.Second)
		if _, err := pgLogin(target.Address, login["user"], login["password"], "shop"); err == nil {
			t.Error("the server lets it in after its time, when the vault is not there")
		}
		if err := d.End(bg, target, account, rights); err != nil {
			t.Error(err)
		}
	})
}

// The admin login need not be that of a superuser: whoever owns the databases can do it too.
func TestAnAdminOfPostgreSQLThatIsNoSuperuser(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		root.must("DROP DATABASE IF EXISTS theirs WITH (FORCE)", "DROP ROLE IF EXISTS manager", "CREATE ROLE manager LOGIN PASSWORD 'Manager-pass-1'")
		t.Cleanup(func() { root.must("DROP DATABASE IF EXISTS theirs WITH (FORCE)", "DROP ROLE manager") })
		manager := Target{Address: target.Address, Login: Values{"user": "manager", "password": "Manager-pass-1", "certificate": target.Login["certificate"]}}
		d := apart(PostgreSQL{})
		if err := d.Check(bg, manager); err == nil || !strings.Contains(err.Error(), "CREATEROLE") {
			t.Errorf("one that cannot make accounts: %v", err)
		}
		root.must("ALTER ROLE manager CREATEROLE NOINHERIT")
		if err := d.Check(bg, manager); err == nil || !strings.Contains(err.Error(), "INHERIT") {
			t.Errorf("one that could not end them: %v", err)
		}
		root.must("ALTER ROLE manager CREATEROLE CREATEDB INHERIT", "GRANT pg_signal_backend TO manager", "CREATE DATABASE theirs OWNER manager")
		if err := d.Check(bg, manager); err != nil {
			t.Fatalf("now it has all it takes: %v", err)
		}
		if there, _ := d.List(bg, target); len(there) != 0 {
			t.Errorf("the trial account is still there: %v", there)
		}
		pgConnect(t, target.Address, "manager", "Manager-pass-1", "theirs").must("CREATE SCHEMA app", "CREATE TABLE app.things (id int)")

		for account, rights := range map[string]Values{"aipm_reads": {"level": "read", "databases": "theirs"}, "aipm_owns": {"level": "own"}} {
			login, err := d.Create(bg, manager, account, rights, soon())
			if err != nil {
				t.Fatalf("%s: %v", account, err)
			}
			db := pgConnect(t, target.Address, login["user"], login["password"], login["database"])
			if account == "aipm_reads" {
				db.must("SELECT * FROM app.things")
			} else {
				db.must("CREATE TABLE a (id int)")
			}
			if err := d.End(bg, manager, account, rights); err != nil {
				t.Errorf("%s: %v", account, err)
			}
		}
		// It gets a warning, not an error, for a table of somebody else. The vault says what is missing.
		if _, err := d.Create(bg, manager, "aipm_reads", Values{"level": "read", "databases": "shop"}, soon()); err == nil || !strings.Contains(err.Error(), "shop") {
			t.Errorf("tables that it cannot pass on: %v", err)
		}
		if err := d.End(bg, manager, "aipm_reads", Values{"level": "read", "databases": "shop"}); err != nil {
			t.Error(err)
		}
		manager.Login["password"] = "wrong"
		if err := d.Check(bg, manager); err == nil || strings.Contains(err.Error(), "wrong") || !strings.Contains(err.Error(), "password authentication failed") {
			t.Errorf("a wrong password: %v", err)
		}
	})
}

// A program that connects again and again does not keep its account alive.
func TestAProgramThatConnectsToPostgreSQLAgainAndAgain(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		d, account, rights := PostgreSQL{}, "aipm_again", Values{"level": "own"}
		login, err := d.Create(bg, target, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		ctx, stop := context.WithCancel(bg)
		done := make(chan int)
		for range 8 {
			go func() {
				n := 0
				for ctx.Err() == nil {
					if c, err := pgLogin(target.Address, login["user"], login["password"], login["database"]); err == nil {
						n++
						_ = c // it stays open
					}
				}
				done <- n
			}()
		}
		time.Sleep(500 * time.Millisecond)
		err = d.End(bg, target, account, rights)
		stop()
		n := 0
		for range 8 {
			n += <-done
		}
		if err != nil || n == 0 {
			t.Errorf("after %d connections: %v", n, err)
		}
		time.Sleep(300 * time.Millisecond)
		if got := root.must("SELECT count(*) FROM pg_stat_activity WHERE backend_type = 'client backend' AND usename IS DISTINCT FROM 'postgres'"); got != "0" {
			t.Errorf("%s connections are left", got)
		}
	})
}

// A server that waits for its standby shows what was made only when that is back.
func TestAPostgreSQLWhoseStandbyIsAway(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		d, account, rights := apart(PostgreSQL{}), "aipm_shop_live0021", Values{"level": "own"}
		root.must("SET synchronous_commit = local", "ALTER SYSTEM SET synchronous_standby_names = 'away'", "SELECT pg_reload_conf()")
		defer root.must("ALTER SYSTEM RESET synchronous_standby_names", "SELECT pg_reload_conf()")
		time.Sleep(time.Second)
		began := time.Now()
		if _, err := d.Create(bg, target, account, rights, soon()); err != nil {
			t.Errorf("it is not made: %v", err)
		}
		if err := d.End(bg, target, account, rights); err != nil {
			t.Errorf("it does not end: %v", err)
		}
		if took := time.Since(began); took > 20*time.Second {
			t.Errorf("it took %v", took)
		}
	})
}
