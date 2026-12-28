package driver

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
)

func TestAddressesOfMySQL(t *testing.T) {
	for in, want := range map[string]string{
		"db1.example.com": "db1.example.com:3306", " db1.example.com:3307 ": "db1.example.com:3307",
		"192.0.2.7": "192.0.2.7:3306", "[2001:db8::7]:3307": "[2001:db8::7]:3307", "2001:db8::7": "[2001:db8::7]:3306",
	} {
		if got, err := (MySQL{}).Address(in); err != nil || got != want {
			t.Errorf("%q: %q %v, want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "mysql://db1.example.com", "db1.example.com:0", "db1.example.com:99999", "db1/x", "user@db1.example.com", "db1 example", "unix(/tmp/s)", ":3306", "root:S3cret@db1.example.com:3306"} {
		if got, err := (MySQL{}).Address(in); err == nil {
			t.Errorf("%q is taken as %q", in, got)
		} else if strings.Contains(err.Error(), "S3cret") {
			t.Errorf("the error repeats a password: %v", err)
		}
	}
}

func TestRightsOnMySQL(t *testing.T) {
	d := MySQL{}
	got, err := d.Rights(Values{"level": "read", "databases": " shop , stats,shop "})
	if err != nil || got["databases"] != "shop, stats" {
		t.Fatalf("%v %v", got, err)
	}
	for name, in := range map[string]Values{
		"no level":             {"databases": "shop"},
		"no database":          {"level": "read"},
		"a pattern":            {"level": "read", "databases": "shop_*"},
		"a wildcard":           {"level": "read", "databases": "%"},
		"quotes":               {"level": "read", "databases": "shop`.* TO x"},
		"the accounts":         {"level": "read", "databases": "MySQL"},
		"the schema":           {"level": "read", "databases": "shop, information_schema"},
		"somebody's own one":   {"level": "read", "databases": "aipm_web_shop_abcdefgh"},
		"own and another one":  {"level": "own", "databases": "shop"},
		"a level there is not": {"level": "all", "databases": "shop"},
		"something else":       {"level": "read", "databases": "shop", "grant": "yes"},
	} {
		if got, err := d.Rights(in); err == nil {
			t.Errorf("%s: taken as %v", name, got)
		}
	}
	if _, err := d.Rights(Values{"level": "own"}); err != nil {
		t.Errorf("a database of its own: %v", err)
	}
}

func TestTheCeilingOnMySQL(t *testing.T) {
	d := MySQL{}
	for name, in := range map[string]Values{
		"nothing":            {},
		"a level alone":      {"level": "read"},
		"databases alone":    {"databases": "shop"},
		"own as a level":     {"level": "own"},
		"only system tables": {"level": "read", "databases": "mysql"},
		"a wildcard of SQL":  {"level": "read", "databases": "shop%"},
	} {
		if got, err := d.Ceiling(in); err == nil {
			t.Errorf("%s: taken as %v", name, got)
		}
	}
	ceiling, err := d.Ceiling(Values{"level": "write", "databases": "shop_*, stats", "own": "yes"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		level, databases, says string
	}{
		{"read", "shop_eu", ""}, {"write", "shop_eu, stats", ""}, {"own", "", ""},
		{"change", "stats", "change"}, {"read", "shop", "shop"}, {"read", "stats2", "stats2"}, {"read", "stats, hr", "hr"},
	} {
		rights := Values{"level": c.level}
		if c.databases != "" {
			rights["databases"] = c.databases
		}
		err := d.Within(rights, ceiling)
		if (err == nil) != (c.says == "") || err != nil && !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s on %q: %v", c.level, c.databases, err)
		}
	}
	if err := d.Within(Values{"level": "own"}, Values{"level": "change", "databases": "*"}); err == nil {
		t.Error("a database of its own has to be allowed")
	}
	if err := d.Within(Values{"level": "read", "databases": "shop"}, Values{"own": "yes"}); err == nil {
		t.Error("only databases of their own were allowed")
	}
}

func TestWhatRightsOnMySQLGive(t *testing.T) {
	d := MySQL{}
	for want, in := range map[string]Values{
		"Read everything in shop":                             {"level": "read", "databases": "shop"},
		"Read, add, change and delete rows in shop and stats": {"level": "write", "databases": "shop, stats"},
		"Read, add, change and delete rows, and create, change and delete tables, in a, b and c, up to deleting the whole database":     {"level": "change", "databases": "a, b, c"},
		"A new, empty database of its own. It is deleted with everything in it when the access ends":                                    {"level": "own"},
		"Read everything in every database, A new, empty database of its own. It is deleted with everything in it when the access ends": {"level": "read", "databases": "*", "own": "yes"},
	} {
		if got := strings.Join(d.Gives(in), ", "); got != want {
			t.Errorf("%v:\n got %s\nwant %s", in, got, want)
		}
	}
}

/* ---- against real servers: make test-mysql ---- */

// servers are the addresses of test servers, whose root password is in AIPM_TEST_MYSQL_PASSWORD.
func accountNames(all []Account) []string {
	var out []string
	for _, a := range all {
		out = append(out, a.Name)
	}
	return out
}

func soon() time.Time { return time.Now().Add(time.Hour) }

func servers(t *testing.T) []Target {
	list := os.Getenv("AIPM_TEST_MYSQL")
	if list == "" {
		t.Skip("no test server: run make test-mysql")
	}
	var out []Target
	for _, a := range strings.Split(list, ",") {
		target := Target{Address: a, Login: Values{"user": "root", "password": os.Getenv("AIPM_TEST_MYSQL_PASSWORD")}}
		// Nobody has signed the certificate of a test server. The refusal names it, as for an owner.
		err := MySQL{}.Check(bg, target)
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

func connect(t *testing.T, address, user, password, database string) *sql.DB {
	t.Helper()
	c := mysql.NewConfig()
	c.Net, c.Addr, c.User, c.Passwd, c.DBName, c.TLSConfig, c.Timeout = "tcp", address, user, password, database, "preferred", 5*time.Second
	c.Logger = &mysql.NopLogger{}
	connector, err := mysql.NewConnector(c)
	if err != nil {
		t.Fatal(err)
	}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	return db
}

func must(t *testing.T, db *sql.DB, statements ...string) {
	t.Helper()
	for _, s := range statements {
		if _, err := db.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
}

func onEach(t *testing.T, fn func(t *testing.T, target Target, root *sql.DB)) {
	for _, target := range servers(t) {
		t.Run(target.Address, func(t *testing.T) {
			root := connect(t, target.Address, "root", target.Login["password"], "")
			must(t, root, "DROP DATABASE IF EXISTS shop_eu", "DROP DATABASE IF EXISTS shopxeu", "CREATE DATABASE shop_eu", "CREATE DATABASE shopxeu",
				"CREATE TABLE shop_eu.orders (id INT PRIMARY KEY)", "INSERT INTO shop_eu.orders VALUES (1), (2)", "CREATE TABLE shopxeu.secret (id INT)")
			fn(t, target, root)
		})
	}
}

var bg = context.Background()

func TestAnAccountOnARealMySQL(t *testing.T) {
	onEach(t, func(t *testing.T, target Target, root *sql.DB) {
		d := apart(MySQL{})
		if err := d.Check(bg, target); err != nil {
			t.Fatalf("root can do everything: %v", err)
		}
		account := "aipm_web_shop_live0001"
		if err := d.End(bg, target, account, Values{"level": "read", "databases": "shop_eu"}); err != nil {
			t.Fatalf("an account that is not there has ended: %v", err)
		}
		login, err := d.Create(bg, target, account, Values{"level": "read", "databases": "shop_eu"}, soon())
		if err != nil {
			t.Fatal(err)
		}
		if login["user"] != account || login["database"] != "shop_eu" || login["host"]+":"+login["port"] != target.Address || len(login["password"]) < 24 {
			t.Errorf("the login: user %q, database %q, host %q, port %q", login["user"], login["database"], login["host"], login["port"])
		}
		db := connect(t, target.Address, login["user"], login["password"], "shop_eu")
		var n int
		if err := db.QueryRow("SELECT COUNT(*) FROM orders").Scan(&n); err != nil || n != 2 {
			t.Fatalf("it reads: %d %v", n, err)
		}
		for _, no := range []string{"INSERT INTO orders VALUES (3)", "SELECT * FROM shopxeu.secret", "SELECT * FROM mysql.user", "CREATE TABLE more (id INT)", "CREATE USER x@'%'", "GRANT SELECT ON shop_eu.* TO root@'%'"} {
			if _, err := db.Exec(no); err == nil {
				t.Errorf("it may not: %s", no)
			}
		}
		if there, err := d.List(bg, target); err != nil || !slices.Contains(there, Account{account, 1}) || slices.Contains(accountNames(there), "root") {
			t.Errorf("the accounts of the vault: %v %v", there, err)
		}
		if _, err := d.Create(bg, target, account, Values{"level": "write", "databases": "shop_eu"}, soon()); err == nil {
			t.Error("the same account twice")
		}

		// A program that is connected and in the middle of something loses its connection.
		stopped := make(chan error, 1)
		go func() { _, err := db.Exec("SELECT SLEEP(30)"); stopped <- err }()
		time.Sleep(300 * time.Millisecond)
		began := time.Now()
		if err := d.End(bg, target, account, Values{"level": "read", "databases": "shop_eu"}); err != nil {
			t.Fatal(err)
		}
		select {
		case <-stopped:
			if time.Since(began) > 10*time.Second {
				t.Error("it took too long to cut the connection")
			}
		case <-time.After(10 * time.Second):
			t.Error("its connection still runs")
		}
		if err := connect(t, target.Address, login["user"], login["password"], "").Ping(); err == nil {
			t.Error("the login still works")
		}
		if there, _ := d.List(bg, target); slices.Contains(accountNames(there), account) {
			t.Error("the account is still there")
		}
	})
}

func TestTheLevelsOnARealMySQL(t *testing.T) {
	onEach(t, func(t *testing.T, target Target, root *sql.DB) {
		d := apart(MySQL{})
		for _, c := range []struct {
			level    string
			yes, not []string
		}{
			{"write", []string{"INSERT INTO orders VALUES (7)", "UPDATE orders SET id = 8 WHERE id = 7", "DELETE FROM orders WHERE id = 8"}, []string{"DROP TABLE orders", "ALTER TABLE orders ADD x INT", "CREATE TABLE more (id INT)"}},
			// What would stay behind with an account that is gone, such as a view or a trigger, is not given.
			{"change", []string{"CREATE TABLE more (id INT)", "ALTER TABLE more ADD x INT", "INSERT INTO more VALUES (1, 2)", "DROP TABLE more"}, []string{"CREATE VIEW v AS SELECT 1", "CREATE TRIGGER tr BEFORE INSERT ON orders FOR EACH ROW SET NEW.id = 1", "DROP DATABASE shopxeu"}},
		} {
			account, rights := "aipm_level_"+c.level, Values{"level": c.level, "databases": "shop_eu"}
			login, err := d.Create(bg, target, account, rights, soon())
			if err != nil {
				t.Fatal(err)
			}
			db := connect(t, target.Address, login["user"], login["password"], "shop_eu")
			must(t, db, c.yes...)
			for _, no := range c.not {
				if _, err := db.Exec(no); err == nil {
					t.Errorf("%s may not: %s", c.level, no)
				}
			}
			if err := d.End(bg, target, account, rights); err != nil {
				t.Error(err)
			}
		}
		if _, err := d.Create(bg, target, "aipm_nowhere", Values{"level": "read", "databases": "not_there"}, soon()); err == nil || !strings.Contains(err.Error(), "not_there") {
			t.Errorf("a database that is not there: %v", err)
		}
		if there, _ := d.List(bg, target); slices.Contains(accountNames(there), "aipm_nowhere") {
			t.Error("then nothing is made")
		}
	})
}

func TestADatabaseOfItsOwnOnARealMySQL(t *testing.T) {
	onEach(t, func(t *testing.T, target Target, root *sql.DB) {
		d, account, rights := apart(MySQL{}), "aipm_own_live0002", Values{"level": "own"}
		if err := d.End(bg, target, account, rights); err != nil { // what an earlier run may have left
			t.Fatal(err)
		}
		login, err := d.Create(bg, target, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		db := connect(t, target.Address, login["user"], login["password"], login["database"])
		must(t, db, "CREATE TABLE a (id INT)", "CREATE VIEW v AS SELECT * FROM a", "CREATE PROCEDURE p() SELECT 1")
		// With a binary log, MySQL gives triggers only to who has SUPER, unless it is told otherwise.
		if _, err := db.Exec("CREATE TRIGGER tr BEFORE INSERT ON a FOR EACH ROW SET NEW.id = 1"); err != nil && !mysqlError(err, 1419) {
			t.Error(err)
		}
		if _, err := db.Exec("SELECT * FROM shop_eu.orders"); err == nil {
			t.Error("it sees only its own")
		}
		if err := d.End(bg, target, account, rights); err != nil {
			t.Fatal(err)
		}
		var n int
		if err := root.QueryRow("SELECT COUNT(*) FROM information_schema.schemata WHERE schema_name = ?", login["database"]).Scan(&n); err != nil || n != 0 {
			t.Errorf("its database is deleted: %d %v", n, err)
		}
	})
}

func TestAnAdminLoginThatCannotEndAnythingIsRefused(t *testing.T) {
	onEach(t, func(t *testing.T, target Target, root *sql.DB) {
		must(t, root, "DROP USER IF EXISTS weak@'%'", "CREATE USER weak@'%' IDENTIFIED BY 'Weak-pass-123'")
		defer must(t, root, "DROP USER weak@'%'")
		weak := Target{Address: target.Address, Login: Values{"user": "weak", "password": "Weak-pass-123", "certificate": target.Login["certificate"]}}
		for _, step := range []struct{ grant, says string }{
			{"GRANT CREATE USER ON *.* TO weak@'%'", "accounts"},
			{"GRANT SELECT ON mysql.user TO weak@'%'", "who may do what"},
			{"GRANT SELECT ON mysql.procs_priv TO weak@'%'", "only what it may do itself"},
			{"GRANT SELECT ON mysql.* TO weak@'%'", "PROCESS"},
			{"GRANT PROCESS ON *.* TO weak@'%'", "SUPER"},
		} {
			must(t, root, step.grant)
			if err := (MySQL{}).Check(bg, weak); err == nil || !strings.Contains(err.Error(), step.says) {
				t.Errorf("after %s: %v, want %q", step.grant, err, step.says)
			}
		}
		must(t, root, "GRANT SUPER ON *.* TO weak@'%'")
		if err := (MySQL{}).Check(bg, weak); err != nil {
			t.Errorf("now it has all it takes: %v", err)
		}
		if there, _ := (MySQL{}).List(bg, target); slices.ContainsFunc(there, func(a Account) bool { return strings.Contains(a.Name, "check") }) {
			t.Errorf("the trial account is still there: %v", there)
		}
		weak.Login["password"] = "wrong"
		if err := (MySQL{}).Check(bg, weak); err == nil || strings.Contains(err.Error(), "wrong") {
			t.Errorf("a wrong password: %v", err)
		}
	})
}

// A driver never touches an account that the vault did not make, whatever it is asked for.
func TestTheDriverTouchesOnlyAccountsOfTheVault(t *testing.T) {
	nowhere := Target{Address: "127.0.0.1:1", Login: Values{"user": "root", "password": "x"}}
	for _, account := range []string{"root", "", "aipm_", "aipm_x'@'%", "aipm_X y", "aipm_" + strings.Repeat("x", 40), "Aipm_x"} {
		if err := (MySQL{}).End(bg, nowhere, account, Values{"level": "own"}); err == nil || !strings.Contains(err.Error(), "not an account of the vault") {
			t.Errorf("ending %q: %v", account, err)
		}
		if _, err := (MySQL{}).Create(bg, nowhere, account, Values{"level": "own"}, soon()); err == nil || !strings.Contains(err.Error(), "not an account of the vault") {
			t.Errorf("making %q: %v", account, err)
		}
	}
}

// withoutLock is a real server as MariaDB was before 10.4: it does not know ACCOUNT LOCK.
func withoutLock(t *testing.T, to string) string {
	return listen(t, func(c net.Conn) {
		up, err := net.Dial("tcp", to)
		if err != nil {
			return
		}
		defer up.Close()
		g, seq, err := packet(up)
		if err != nil {
			return
		}
		capabilities := 1 + bytes.IndexByte(g[1:], 0) + 1 + 4 + 8 + 1
		g[capabilities+1] &^= 0x08 // no encryption, so that what is said can be read here
		send(c, seq, g)
		go func() { _, _ = io.Copy(c, up); c.Close() }()
		for {
			b, seq, err := packet(c)
			if err != nil {
				return
			}
			if len(b) > 0 && b[0] == 3 && bytes.Contains(b, []byte("ACCOUNT LOCK")) {
				send(c, seq+1, append([]byte{0xff, 0x28, 0x04}, "#42000You have an error in your SQL syntax"...))
				continue
			}
			send(up, seq, b)
		}
	})
}

// A program that connects again and again does not keep its account alive, also where it cannot be locked.
func TestAProgramThatConnectsAgainAndAgain(t *testing.T) {
	for _, target := range servers(t)[:1] {
		for _, old := range []bool{false, true} {
			through := target
			if old {
				through = Target{Address: withoutLock(t, target.Address), Login: Values{"user": "root", "password": target.Login["password"], "tls": "unchecked"}}
			}
			d, account, rights := MySQL{}, fmt.Sprintf("aipm_again_%v", old), Values{"level": "own"}
			if err := d.End(bg, target, account, rights); err != nil {
				t.Fatal(err)
			}
			login, err := d.Create(bg, through, account, rights, soon())
			if err != nil {
				t.Fatal(err)
			}
			var stop atomic.Bool
			var in atomic.Int64
			var all sync.WaitGroup
			for range 12 {
				all.Add(1)
				go func() {
					defer all.Done()
					for !stop.Load() {
						db := connect(t, target.Address, account, login["password"], "")
						if db.Ping() == nil {
							in.Add(1)
							_, _ = db.Exec("SELECT SLEEP(5)")
						}
						db.Close()
					}
				}()
			}
			time.Sleep(time.Second)
			if in.Load() == 0 {
				t.Error("nobody was connected")
			}
			began := time.Now()
			if err := d.End(bg, through, account, rights); err != nil {
				t.Errorf("without a lock %v: after %s: %v", old, time.Since(began), err)
			}
			n := in.Load()
			time.Sleep(300 * time.Millisecond)
			if more := in.Load() - n; more > 0 {
				t.Errorf("without a lock %v: %d came in after its end", old, more)
			}
			stop.Store(true)
			all.Wait()
			_ = d.End(bg, target, account, rights)
		}
	}
}

// A backup holds the lock of the whole server. What the vault has given up on is not carried out when
// that is over.
func TestNothingIsMadeAfterTheVaultGaveUpOnARealMySQL(t *testing.T) {
	onEach(t, func(t *testing.T, target Target, root *sql.DB) {
		t.Parallel()
		d, account, rights := apart(MySQL{}), "aipm_web_shop_live0011", Values{"level": "read", "databases": "shop_eu"}
		backup, err := root.Conn(bg)
		if err != nil {
			t.Fatal(err)
		}
		defer backup.Close()
		if _, err := backup.ExecContext(bg, "FLUSH TABLES WITH READ LOCK"); err != nil {
			t.Fatal(err)
		}
		ctx, stop := context.WithTimeout(bg, 30*time.Second)
		defer stop()
		_, err = d.Create(ctx, target, account, rights, soon())
		if err == nil || !strings.Contains(err.Error(), "imeout") && !strings.Contains(err.Error(), "max_statement_time") {
			t.Errorf("the server says itself that it was too long: %v", err)
		}
		if _, err := backup.ExecContext(bg, "UNLOCK TABLES"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(3 * time.Second)
		if there, err := d.List(bg, target); err != nil || slices.Contains(accountNames(there), account) {
			t.Errorf("it is there now: %v %v", there, err)
		}
		_ = d.End(bg, target, account, rights)
	})
}

// What an account has prepared stays after its end, with its locks, and only a human can say what
// is to become of it.
func TestWhatWasPreparedOnARealMySQL(t *testing.T) {
	onEach(t, func(t *testing.T, target Target, root *sql.DB) {
		d := apart(MySQL{})
		prepare := func(account, database string, rights Values, statements ...string) {
			t.Helper()
			login, err := d.Create(bg, target, account, rights, soon())
			if err != nil {
				t.Fatal(err)
			}
			c, err := connect(t, target.Address, account, login["password"], database).Conn(bg)
			if err != nil {
				t.Fatal(err)
			}
			for _, one := range statements {
				if _, err := c.ExecContext(bg, one); err != nil {
					t.Fatal(one, err)
				}
			}
		}
		account, rights := "aipm_web_shop_live0012", Values{"level": "write", "databases": "shop_eu"}
		prepare(account, "shop_eu", rights, "XA START 'its-own'", "INSERT INTO orders VALUES (7)", "XA END 'its-own'", "XA PREPARE 'its-own'")
		err := d.End(bg, target, account, rights)
		left := Left("")
		if !errors.As(err, &left) || !strings.Contains(string(left), "its-own") || !strings.Contains(string(left), "XA ROLLBACK") {
			t.Errorf("it says nothing of what stays: %v", err)
		}
		if there, _ := d.List(bg, target); slices.Contains(accountNames(there), account) {
			t.Error("and the account is still there")
		}
		must(t, root, "XA ROLLBACK 'its-own'")
		if err := d.End(bg, target, account, rights); err != nil {
			t.Errorf("now nothing stays: %v", err)
		}

		// In a database of its own it keeps the vault from deleting that.
		account, rights = "aipm_web_shop_live0013", Values{"level": own}
		prepare(account, account, rights, "CREATE TABLE a (id INT PRIMARY KEY) ENGINE=InnoDB", "XA START 'mine'", "INSERT INTO a VALUES (1)", "XA END 'mine'", "XA PREPARE 'mine'")
		ctx, stop := context.WithTimeout(bg, 30*time.Second)
		defer stop()
		if err := d.End(ctx, target, account, rights); err == nil || !strings.Contains(err.Error(), "XA ROLLBACK") {
			t.Errorf("nobody is told what to do: %v", err)
		}
		time.Sleep(2 * time.Second)
		var waiting int
		if err := root.QueryRow("SELECT COUNT(*) FROM information_schema.processlist WHERE info LIKE 'DROP DATABASE%'").Scan(&waiting); err != nil || waiting != 0 {
			t.Errorf("%d of the vault's connections wait there for ever: %v", waiting, err)
		}
		must(t, root, "XA ROLLBACK 'mine'")
		if err := d.End(bg, target, account, rights); err != nil {
			t.Errorf("then it is gone: %v", err)
		}
	})
}

// Who may change the tables of a database may also make all of it read-only, from MySQL 8.0.22 on. The
// server does not say who did, so the vault undoes nothing and tells the owner.
func TestADatabaseThatWasMadeReadOnlyOnARealMySQL(t *testing.T) {
	onEach(t, func(t *testing.T, target Target, root *sql.DB) {
		d, account, rights := apart(MySQL{}), "aipm_web_shop_live0014", Values{"level": "change", "databases": "shop_eu, shopxeu"}
		open := func() { _, _ = root.Exec("ALTER DATABASE shop_eu READ ONLY = DEFAULT") }
		t.Cleanup(open)
		if err := d.End(bg, target, account, rights); err != nil { // what an earlier run may have left
			t.Fatal(err)
		}
		login, err := d.Create(bg, target, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := connect(t, target.Address, account, login["password"], "shop_eu").Exec("ALTER DATABASE shop_eu READ ONLY = 1"); mysqlError(err, 1064) {
			if err := d.End(bg, target, account, rights); err != nil {
				t.Errorf("a server without read-only databases: %v", err)
			}
			t.Skip("this server cannot do that")
		} else if err != nil {
			t.Fatal(err)
		}
		err = d.End(bg, target, account, rights)
		left := Left("")
		if !errors.As(err, &left) || !strings.Contains(string(left), "ALTER DATABASE `shop_eu` READ ONLY = DEFAULT") || strings.Contains(string(left), "shopxeu") {
			t.Errorf("the owner is not told that the database is read-only now: %v", err)
		}
		if there, _ := d.List(bg, target); slices.Contains(accountNames(there), account) {
			t.Error("and the account is still there")
		}

		// One that is read-only already was made so on purpose, and such an account could undo it.
		if _, err := d.Create(bg, target, account, rights, soon()); err == nil || !strings.Contains(err.Error(), "shop_eu is read-only") {
			t.Errorf("it could open what the owner closed: %v", err)
		}
		if there, _ := d.List(bg, target); slices.Contains(accountNames(there), account) {
			t.Error("and an account was made")
		}
		less := Values{"level": "write", "databases": "shop_eu"}
		if _, err := d.Create(bg, target, account, less, soon()); err != nil {
			t.Errorf("who may not change it may have it: %v", err)
		}
		if err := d.End(bg, target, account, less); err != nil {
			t.Errorf("and is not blamed for it: %v", err)
		}

		// Its own database goes with it, read-only or not.
		account, rights = "aipm_web_shop_live0015", Values{"level": own}
		if err := d.End(bg, target, account, rights); err != nil {
			t.Fatal(err)
		}
		if login, err = d.Create(bg, target, account, rights, soon()); err != nil {
			t.Fatal(err)
		}
		must(t, connect(t, target.Address, account, login["password"], account), "CREATE TABLE a (id INT)", "ALTER DATABASE `"+account+"` READ ONLY = 1")
		if err := d.End(bg, target, account, rights); err != nil {
			t.Errorf("its own database keeps the access from ending: %v", err)
		}
		var n int
		if err := root.QueryRow("SELECT COUNT(*) FROM information_schema.schemata WHERE schema_name = ?", account).Scan(&n); err != nil || n != 0 {
			t.Errorf("its database is still there: %d %v", n, err)
		}
	})
}

// An account may let others act as itself. That goes with it.
func TestWhoMayActAsAnAccountOnARealMySQL(t *testing.T) {
	onEach(t, func(t *testing.T, target Target, root *sql.DB) {
		const others = "'other_of_shop'@'%'"
		drop := func() { _, _ = root.Exec("DROP USER IF EXISTS " + others) }
		drop()
		t.Cleanup(drop)
		must(t, root, "CREATE USER "+others+" IDENTIFIED BY 'Its-own-1'")
		d, account, rights := apart(MySQL{}), "aipm_web_shop_live0016", Values{"level": "read", "databases": "shop_eu"}
		if err := d.End(bg, target, account, rights); err != nil { // what an earlier run may have left
			t.Fatal(err)
		}
		login, err := d.Create(bg, target, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		must(t, connect(t, target.Address, account, login["password"], ""), "GRANT PROXY ON CURRENT_USER() TO "+others)
		count := func() (n int) {
			t.Helper()
			if err := root.QueryRow("SELECT COUNT(*) FROM mysql.proxies_priv WHERE user = 'other_of_shop'").Scan(&n); err != nil {
				t.Fatal(err)
			}
			return n
		}
		if count() != 1 {
			t.Fatal("this server does not write that down")
		}
		err = d.End(bg, target, account, rights)
		left := Left("")
		switch n := count(); {
		case errors.As(err, &left): // the root of this test server may not take back what it did not give
			if n != 1 || !strings.Contains(string(left), "other_of_shop") || !strings.Contains(string(left), "REVOKE PROXY") {
				t.Errorf("the owner is not told: %d %v", n, err)
			}
		case err != nil:
			t.Error(err)
		case n != 0:
			t.Errorf("%d may still act as an account that is gone, and nobody is told", n)
		}
		if there, _ := d.List(bg, target); slices.Contains(accountNames(there), account) {
			t.Error("and the account is still there")
		}
	})
}
