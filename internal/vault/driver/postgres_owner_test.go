package driver

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// gone looks whether anything of the vault's accounts is left on a server.
func (c pgClient) gone() {
	c.t.Helper()
	if got := c.must("SELECT (SELECT count(*) FROM pg_database WHERE datname LIKE 'aipm%') + (SELECT count(*) FROM pg_roles WHERE rolname LIKE 'aipm%')"); got != "0" {
		c.t.Errorf("%s things are still there", got)
	}
}

// An account may do what it likes in a database of its own, but not with it: whoever owns a database can
// close it, have it throw everybody out, and let others in.
func TestADatabaseOfItsOwnBelongsToTheVaultOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_owns_live0016"
		besidesPostgres(t, target, root)
		root.must("CREATE ROLE manager LOGIN CREATEROLE CREATEDB PASSWORD 'Manager-pass-1'", "GRANT pg_signal_backend TO manager")
		manager := Target{Address: target.Address, Login: Values{"user": "manager", "password": "Manager-pass-1", "certificate": target.Login["certificate"]}}
		d, rights := apart(PostgreSQL{}), Values{"level": own}
		for name, admin := range map[string]Target{"a superuser": target, "no superuser": manager} {
			login, err := d.Create(bg, admin, account, rights, soon())
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			c := pgConnect(t, target.Address, account, login["password"], account)
			c.must("CREATE TABLE orders (id serial PRIMARY KEY)", "INSERT INTO orders DEFAULT VALUES", "CREATE SCHEMA stock", "CREATE TABLE stock.items (id int)", "CREATE TEMP TABLE bits (id int)", "CREATE EXTENSION hstore",
				"CREATE FUNCTION twice(n int) RETURNS int LANGUAGE sql AS 'SELECT n * 2'", "DROP SCHEMA stock CASCADE")
			if name == "a superuser" || c.must("SELECT current_setting('server_version_num')::int >= 150000") == "t" {
				c.must("DROP SCHEMA public CASCADE", "CREATE SCHEMA public", "CREATE TABLE orders (id int)") // as tools do that begin again
			}
			outside := pgConnect(t, target.Address, account, login["password"], "postgres")
			outside.mayNot("ALTER DATABASE "+account+" ALLOW_CONNECTIONS false", "ALTER DATABASE "+account+" CONNECTION LIMIT 0", "ALTER DATABASE "+account+" SET idle_session_timeout = 1", "ALTER DATABASE "+account+" SET role = '"+account+"'",
				"ALTER DATABASE "+account+" OWNER TO "+account, "ALTER DATABASE "+account+" RENAME TO mine", "DROP DATABASE "+account, "COMMENT ON DATABASE "+account+" IS 'x'")
			_, _ = c.ask("GRANT ALL ON DATABASE " + account + " TO PUBLIC") // that is a warning and no error
			if _, err := pgLogin(target.Address, appOfShop, "Its-own-1", account); err == nil {
				t.Errorf("%s: it let somebody else in", name)
			}
			c.must("BEGIN; INSERT INTO orders VALUES (7); ALTER ROLE CURRENT_USER PASSWORD 'Its-own-3'; PREPARE TRANSACTION 'its-password'")
			if err := d.End(bg, admin, account, rights); err != nil {
				t.Errorf("%s: %v", name, err)
			}
			root.gone()
		}
	})
}

// Until version 15 one account can let another one act as itself. What it prepares then is written down
// as the other one's, under any name, also the empty one.
func TestWhatSomebodyElseHasPreparedOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_asks_live0017"
		_, app := besidesPostgres(t, target, root)
		d, rights := apart(PostgreSQL{}), Values{"level": "read", "databases": "shop"}
		app.must("CREATE TABLE app.work (id int)", "BEGIN; INSERT INTO app.work VALUES (1); PREPARE TRANSACTION 'work of the app'")
		pgConnect(t, target.Address, appOfShop, "Its-own-1", "postgres").must("BEGIN; SELECT lo_create(0); PREPARE TRANSACTION 'work elsewhere'")
		for _, name := range []string{"of somebody else", ""} {
			login, err := d.Create(bg, target, account, rights, soon())
			if err != nil {
				t.Fatal(err)
			}
			root.must("GRANT " + account + " TO " + appOfShop)
			pgConnect(t, target.Address, appOfShop, "Its-own-1", "postgres").must("SET ROLE "+account, "BEGIN; ALTER ROLE CURRENT_USER PASSWORD 'Its-own-3'; RESET ROLE; PREPARE TRANSACTION '"+name+"'")
			if err := d.End(bg, target, account, rights); err != nil {
				t.Errorf("%q: %v", name, err)
			}
			if _, err := pgLogin(target.Address, account, login["password"], "shop"); err == nil {
				t.Errorf("%q: it still signs in", name)
			}
			root.gone()
			if got := root.must("SELECT string_agg(gid, ', ' ORDER BY gid) FROM pg_prepared_xacts"); got != "work elsewhere, work of the app" {
				t.Errorf("%q: what has nothing to do with it is to stay: %q", name, got)
			}
		}
	})
}

// The server cannot delete very many things at once. Everybody may make large objects, and until version
// 14 tables too.
func TestMoreThingsThanTheServerDeletesAtOnceOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_many_live0018"
		shop, app := besidesPostgres(t, target, root)
		d, rights := apart(PostgreSQL{}), Values{"level": "read", "databases": "shop"}
		login, err := d.Create(bg, target, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		app.must("GRANT USAGE, CREATE ON SCHEMA app TO " + account)
		c := pgConnect(t, target.Address, account, login["password"], "shop")
		for range 45 {
			c.must("SELECT count(lo_create(0)) FROM generate_series(1, 1000)")
		}
		for some := range 20 {
			var all []string
			for n := range 100 {
				all = append(all, fmt.Sprintf(`CREATE TABLE app."It's ""%d.%d""" (id serial PRIMARY KEY, what text)`, some, n))
			}
			all = append(all, fmt.Sprintf(`CREATE VIEW app.v%d AS SELECT * FROM app."It's ""%d.1"""`, some, some), fmt.Sprintf("CREATE FUNCTION app.f%d(a int, b text) RETURNS int LANGUAGE sql AS 'SELECT 1'", some))
			c.must(strings.Join(all, ";"))
		}
		c.must(`GRANT SELECT ON app."It's ""7.7""" TO ` + appOfShop)
		app.must(`CREATE VIEW app.kept AS SELECT * FROM app."It's ""7.7"""`)
		if err := d.End(bg, target, account, rights); err == nil || !strings.Contains(err.Error(), "view app.kept depends on table") {
			t.Errorf("it is not said what stays there: %v", err)
		}
		if got := shop.must("SELECT (SELECT count(*) FROM pg_largeobject_metadata) + (SELECT count(*) FROM pg_class WHERE relnamespace = 'app'::regnamespace AND relkind = 'r')"); got != "1" {
			t.Errorf("%s things are left, and only one of them is still needed", got)
		}
		app.must("DROP VIEW app.kept")
		if err := d.End(bg, target, account, rights); err != nil {
			t.Error(err)
		}
		root.gone()
	})
}

// Whoever owns a database can say how long somebody may sit in it without a word. The vault does: it is at
// work in another one meanwhile.
func TestNoDatabaseThrowsTheVaultOutOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		besidesPostgres(t, target, root)
		root.must("ALTER DATABASE shop SET idle_session_timeout = 1", "ALTER DATABASE shop SET idle_in_transaction_session_timeout = 1", "ALTER DATABASE shop SET statement_timeout = 1", "ALTER DATABASE shop SET lock_timeout = 1")
		s, err := PostgreSQL{}.open(bg, target, "shop")
		if err != nil {
			t.Fatal(err)
		}
		defer s.close()
		for _, statement := range []string{"BEGIN", "SELECT pg_sleep(0.05)", "COMMIT", "SELECT 1"} {
			time.Sleep(50 * time.Millisecond)
			if err := s.do(bg, statement); err != nil {
				t.Fatalf("%s: %v", statement, err)
			}
		}
	})
}
