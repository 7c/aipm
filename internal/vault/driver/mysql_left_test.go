package driver

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

const appOfShop = "app_of_shop"

// passing makes an everyday account that is not the vault's, and some of the vault's, each with its
// connection. It returns how to connect as one of them, too.
func passing(t *testing.T, target Target, root *sql.DB, accounts map[string]Values) func(account, database string) *sql.DB {
	t.Helper()
	d, passwords := apart(MySQL{}), map[string]string{appOfShop: "Its-own-1"}
	clean := func() {
		for account, rights := range accounts {
			if err := d.End(bg, target, account, rights); err != nil {
				t.Error(err)
			}
		}
		_, _ = root.Exec("DROP USER IF EXISTS " + appOfShop + "@'%'")
	}
	clean()
	t.Cleanup(clean)
	must(t, root, "CREATE USER "+appOfShop+"@'%' IDENTIFIED BY 'Its-own-1'")
	for account, rights := range accounts {
		login, err := d.Create(bg, target, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		passwords[account] = login["password"]
	}
	return func(account, database string) *sql.DB {
		t.Helper()
		return connect(t, target.Address, account, passwords[account], database)
	}
}

func mysqlOthers(t *testing.T, target Target, rights Values, account string) (out []string) {
	t.Helper()
	all, err := apart(MySQL{}).Others(bg, target, rights)
	if err != nil {
		t.Fatal(err)
	}
	for _, one := range all {
		if one.Account == account {
			out = append(out, one.May)
		}
	}
	return out
}

// Whoever may pass on rights can make very many of them. The vault goes on working at that server.
func TestMoreRightsThanAnybodyCanBeToldOnARealMySQL(t *testing.T) {
	onEach(t, func(t *testing.T, target Target, root *sql.DB) {
		const giver, other = "aipm_giver_live0031", "aipm_other_live0032"
		d, rights, has := apart(MySQL{}), Values{"level": "change", "databases": "shop_eu"}, Values{"level": "read", "databases": "shopxeu"}
		as := passing(t, target, root, map[string]Values{giver: rights, other: has})
		must(t, root, "GRANT SELECT ON shop_eu.orders TO "+appOfShop+"@'%'")
		if got := mysqlOthers(t, target, rights, appOfShop); !slices.Equal(got, []string{"SELECT on shop_eu.orders (from %)"}) {
			t.Fatalf("a few are said one by one: %q", got)
		}
		digits := "(SELECT 0 d UNION SELECT 1 UNION SELECT 2 UNION SELECT 3 UNION SELECT 4 UNION SELECT 5 UNION SELECT 6 UNION SELECT 7 UNION SELECT 8 UNION SELECT 9) "
		for account, some := range map[string]string{appOfShop: "a.d < 6", other: "a.d = 0 AND b.d < 3"} { // as if the giver had passed on each one
			must(t, root, "INSERT INTO mysql.tables_priv (Host, Db, User, Table_name, Grantor, Table_priv, Column_priv) SELECT '%', 'shop_eu', '"+account+"', CONCAT(REPEAT('x', 55), a.d, b.d, c.d, d.d, e.d), 'x', 'Create', '' FROM "+
				digits+"a, "+digits+"b, "+digits+"c, "+digits+"d, "+digits+"e WHERE "+some)
		}
		must(t, root, "FLUSH PRIVILEGES")

		began := time.Now()
		many := mysqlOthers(t, target, rights, appOfShop)
		if len(many) != 1 || !strings.HasPrefix(many[0], "60001 rights, too many to name (") {
			t.Fatalf("%q", many)
		}
		t.Logf("who may do what: %s", time.Since(began))
		if again := mysqlOthers(t, target, rights, appOfShop); !slices.Equal(many, again) {
			t.Errorf("the same twice: %q and %q", many, again)
		}
		must(t, root, "REVOKE SELECT ON shop_eu.orders FROM "+appOfShop+"@'%'", "GRANT INSERT ON shop_eu.orders TO "+appOfShop+"@'%'")
		if now := mysqlOthers(t, target, rights, appOfShop); len(now) != 1 || slices.Equal(many, now) {
			t.Errorf("one of them has changed, and nobody would know: %q", now)
		}
		if got := mysqlOthers(t, target, has, appOfShop); len(got) != 0 {
			t.Errorf("in another database nothing: %q", got)
		}

		began = time.Now()
		was, err := d.Restore(bg, target, map[string]Values{other: has, giver: rights})
		if err != nil || len(was) != 1 || !strings.HasSuffix(was[other], " and 2992 more") || len(was[other]) > 2000 {
			t.Fatalf("%q %v", was, err)
		}
		t.Logf("taking them back: %s", time.Since(began))
		must(t, as(other, "shopxeu"), "SELECT * FROM secret")
	})
}

// Hundreds of accounts, too, are said in an answer of a bounded length.
func TestVeryManyOthersOnMySQL(t *testing.T) {
	all := map[string]*mysqlTally{}
	for i := range 30000 {
		mysqlCount(all, mysqlRight{user: fmt.Sprintf("customer_%05d", i), host: "%", at: "`shop`.*", may: []string{"SELECT"}})
	}
	mysqlCount(all, mysqlRight{user: "aipm_web_shop_live0033", host: "%", at: "`shop`.*", may: []string{"SELECT"}})
	first := mysqlSays(all)
	if len(first) != 2 || first[0] != (Right{"aipm_web_shop_live0033", "SELECT on shop.* (from %)"}) || !strings.HasPrefix(first[1].May, "30000 rights, too many") {
		t.Fatalf("%d: %.300q", len(first), first)
	}
	mysqlCount(all, mysqlRight{user: "customer_00007", host: "%", at: "`shop`.*", may: []string{"INSERT"}})
	if then := mysqlSays(all); len(then) != 2 || then[1] == first[1] {
		t.Errorf("one of them has changed, and nobody would know: %q", then)
	}
}

// A column is not the table, and a function not the procedure of the same name.
func TestSmallerRightsAreToldFromLargerOnesOnARealMySQL(t *testing.T) {
	onEach(t, func(t *testing.T, target Target, root *sql.DB) {
		passing(t, target, root, nil)
		rights := Values{"level": "read", "databases": "shop_eu"}
		must(t, root, "CREATE PROCEDURE shop_eu.p() SELECT 1", "CREATE FUNCTION shop_eu.p() RETURNS INT DETERMINISTIC RETURN 1",
			"GRANT SELECT (id) ON shop_eu.orders TO "+appOfShop+"@'%'", "GRANT EXECUTE ON PROCEDURE shop_eu.p TO "+appOfShop+"@'%'")
		if got, want := mysqlOthers(t, target, rights, appOfShop), []string{"EXECUTE on procedure shop_eu.p (from %)", "SELECT on column id of shop_eu.orders (from %)"}; !slices.Equal(got, want) {
			t.Errorf("%q", got)
		}
		must(t, root, "GRANT SELECT ON shop_eu.orders TO "+appOfShop+"@'%'", "GRANT EXECUTE ON FUNCTION shop_eu.p TO "+appOfShop+"@'%'")
		if got := mysqlOthers(t, target, rights, appOfShop); len(got) != 4 || !slices.Contains(got, "SELECT on shop_eu.orders (from %)") || !slices.Contains(got, "EXECUTE on function shop_eu.p (from %)") {
			t.Errorf("now it may do more: %q", got)
		}
	})
}

// A connection keeps what it may in the database that it is in, also when that is taken back.
func TestNobodyStaysInADatabaseWhereTheyMayDoNothingOnARealMySQL(t *testing.T) {
	onEach(t, func(t *testing.T, target Target, root *sql.DB) {
		const giver, other = "aipm_giver_live0034", "aipm_other_live0035"
		gives, has := Values{"level": "write", "databases": "shop_eu"}, Values{"level": "read", "databases": "shopxeu"}
		as := passing(t, target, root, map[string]Values{giver: gives, other: has})
		reader, in := "reader_of_shop", func(db *sql.DB) *sql.Conn {
			t.Helper()
			c, err := db.Conn(bg)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { c.Close() })
			return c
		}
		for _, one := range []string{reader, "role_of_shop"} {
			_, _ = root.Exec("DROP USER IF EXISTS " + one + "@'%'")
			must(t, root, "CREATE USER "+one+"@'%' IDENTIFIED BY 'Its-own-2'")
			t.Cleanup(func() { _, _ = root.Exec("DROP USER IF EXISTS " + one + "@'%'") })
		}
		_, _ = root.Exec("DROP ROLE IF EXISTS shop_role")
		must(t, root, "GRANT SELECT (id) ON shop_eu.orders TO "+reader+"@'%'", "CREATE ROLE shop_role", "GRANT SELECT ON shop_eu.* TO shop_role", "GRANT shop_role TO role_of_shop@'%'")
		t.Cleanup(func() { _, _ = root.Exec("DROP ROLE IF EXISTS shop_role") })

		for _, account := range []string{appOfShop, other} {
			must(t, root, "GRANT SELECT, UPDATE ON `shop\\_eu`.* TO "+account+"@'%'")
		}
		stay := map[string]*sql.Conn{"of the vault": in(as(other, "shop_eu")), "of somebody else": in(as(appOfShop, "shop_eu"))}
		for _, account := range []string{appOfShop, other} {
			must(t, root, "REVOKE SELECT, UPDATE ON `shop\\_eu`.* FROM "+account+"@'%'")
		}
		role := in(connect(t, target.Address, "role_of_shop", "Its-own-2", ""))
		if _, err := role.ExecContext(bg, "SET ROLE shop_role"); err != nil {
			t.Fatal(err)
		}
		if _, err := role.ExecContext(bg, "USE shop_eu"); err != nil {
			t.Fatal(err)
		}
		fine := map[string]*sql.Conn{"one that may read a column": in(connect(t, target.Address, reader, "Its-own-2", "shop_eu")), "one with a role": role,
			"an admin": in(connect(t, target.Address, "root", target.Login["password"], "shop_eu")), "one in another database": in(as(other, "shopxeu"))}
		for name, c := range stay {
			if _, err := c.ExecContext(bg, "UPDATE orders SET id = id"); err != nil {
				t.Logf("%s: this server looks each time: %v", name, err)
			}
		}
		if err := apart(MySQL{}).End(bg, target, giver, gives); err != nil {
			t.Fatal(err)
		}
		time.Sleep(200 * time.Millisecond)
		for name, c := range stay {
			if _, err := c.ExecContext(bg, "UPDATE orders SET id = id"); err == nil {
				t.Errorf("a connection %s still writes", name)
			}
		}
		for name, c := range fine {
			if _, err := c.ExecContext(bg, "SELECT 1"); err != nil {
				t.Errorf("%s was cut: %v", name, err)
			}
		}
	})
}

// The own database of an account goes with it, whomever it let in there: they are not in it any more, and
// cannot make it again.
func TestWhoWasLetIntoTheOwnDatabaseOnARealMySQL(t *testing.T) {
	onEach(t, func(t *testing.T, target Target, root *sql.DB) {
		const account = "aipm_own_live0036"
		d, rights := apart(MySQL{}), Values{"level": own}
		as := passing(t, target, root, map[string]Values{account: rights})
		must(t, as(account, account), "CREATE TABLE a (id INT) ENGINE=InnoDB", "CREATE TABLE b (id INT) ENGINE=InnoDB")
		must(t, root, "GRANT USAGE ON *.* TO "+account+"@'%' WITH GRANT OPTION")
		must(t, as(account, ""), "GRANT "+mysqlGrants[own]+" ON `aipm\\_own\\_live0036`.* TO "+appOfShop+"@'%'")
		inside, err := as(appOfShop, account).Conn(bg)
		if err != nil {
			t.Fatal(err)
		}
		outside, err := as(appOfShop, "").Conn(bg)
		if err != nil {
			t.Fatal(err)
		}
		hold := func(c *sql.Conn, table string) {
			t.Helper()
			for _, s := range []string{"BEGIN", "SELECT * FROM " + account + "." + table} {
				if _, err := c.ExecContext(bg, s); err != nil {
					t.Fatal(err)
				}
			}
		}
		hold(inside, "a")
		if mysqlSaysWhoLocks(root) {
			hold(outside, "b")
		}
		began := time.Now()
		if err := d.End(bg, target, account, rights); err != nil {
			t.Fatal(err)
		}
		if took := time.Since(began); took > 8*time.Second {
			t.Errorf("it waited for a lock: %s", took)
		}
		for _, s := range []string{"CREATE DATABASE " + account, "CREATE TABLE " + account + ".kept (a INT)"} {
			if _, err := as(appOfShop, "").Exec(s); err == nil {
				t.Errorf("who was let in there goes on: %s", s)
			}
		}
	})
}

func mysqlSaysWhoLocks(root *sql.DB) bool {
	var n int
	return root.QueryRow("SELECT COUNT(*) FROM performance_schema.threads").Scan(&n) == nil && n > 0 // MariaDB has it switched off
}

// Where the server does not say who holds a lock, its owner is told who could.
func TestAnOwnDatabaseThatSomebodyHoldsOnARealMySQL(t *testing.T) {
	onEach(t, func(t *testing.T, target Target, root *sql.DB) {
		if mysqlSaysWhoLocks(root) {
			t.Skip("this server says who does")
		}
		const account = "aipm_own_live0037"
		d, rights := apart(MySQL{}), Values{"level": own}
		as := passing(t, target, root, map[string]Values{account: rights})
		must(t, as(account, account), "CREATE TABLE a (id INT) ENGINE=InnoDB")
		must(t, root, "GRANT SELECT ON `aipm\\_own\\_live0037`.* TO "+appOfShop+"@'%'")
		c, err := as(appOfShop, "").Conn(bg)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range []string{"BEGIN", "SELECT * FROM " + account + ".a"} {
			if _, err := c.ExecContext(bg, s); err != nil {
				t.Fatal(err)
			}
		}
		if err := d.End(bg, target, account, rights); err == nil || !strings.Contains(err.Error(), appOfShop+" (KILL ") {
			t.Errorf("%v", err)
		}
		_, _ = c.ExecContext(bg, "ROLLBACK")
		if err := d.End(bg, target, account, rights); err != nil {
			t.Error(err)
		}
	})
}

// What an account made in a database of others, whose owner let it, runs in its name. It ends with it, also
// when the vault's admin login may not remove an account in whose name something runs.
func TestWhatRunsInTheNameOfAnAccountOnARealMySQL(t *testing.T) {
	onEach(t, func(t *testing.T, target Target, root *sql.DB) {
		const account = "aipm_makes_live0038"
		_, _ = root.Exec("DROP DATABASE IF EXISTS theirs")
		_, _ = root.Exec("DROP USER IF EXISTS small_admin@'%'")
		as := passing(t, target, root, nil)
		must(t, root, "CREATE DATABASE theirs", "CREATE TABLE theirs.copied (id INT)", "GRANT ALL ON theirs.* TO "+appOfShop+"@'%'", "CREATE USER small_admin@'%' IDENTIFIED BY 'Admin-pass-1'", "GRANT SELECT ON mysql.* TO small_admin@'%'")
		t.Cleanup(func() { must(t, root, "DROP DATABASE theirs", "DROP USER small_admin@'%'") })
		cuts := "CONNECTION_ADMIN"
		if _, err := root.Exec("GRANT CONNECTION_ADMIN ON *.* TO small_admin@'%'"); err != nil {
			cuts = "CONNECTION ADMIN" // MariaDB
		}
		must(t, root, "GRANT CREATE USER, PROCESS, "+mysqlGrants["change"]+" ON *.* TO small_admin@'%' WITH GRANT OPTION", "GRANT "+cuts+" ON *.* TO small_admin@'%'")
		admin := Target{Address: target.Address, Login: Values{"user": "small_admin", "password": "Admin-pass-1", "certificate": target.Login["certificate"]}}
		d, rights := apart(MySQL{}), Values{"level": "read", "databases": "shop_eu"}
		if err := d.Check(bg, admin); err != nil {
			t.Fatal(err)
		}
		_ = d.End(bg, target, account, rights)
		login, err := d.Create(bg, admin, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = d.End(bg, target, account, rights) })
		must(t, root, "GRANT CREATE VIEW, SHOW VIEW, SELECT, INSERT, EVENT ON theirs.* TO "+account+"@'%'")
		must(t, connect(t, target.Address, account, login["password"], "theirs"), "CREATE SQL SECURITY DEFINER VIEW peek AS SELECT * FROM shop_eu.orders",
			"CREATE EVENT copy ON SCHEDULE EVERY 1 SECOND DO INSERT INTO theirs.copied SELECT * FROM shop_eu.orders")
		must(t, as(appOfShop, "theirs"), "SELECT * FROM peek")

		err = d.End(bg, admin, account, rights)
		if err != nil && (!strings.Contains(err.Error(), "by its DEFINER") || !strings.Contains(err.Error(), "may do nothing any more")) {
			t.Errorf("it is not said what keeps the account: %v", err)
		}
		if _, no := as(appOfShop, "theirs").Exec("SELECT * FROM peek"); no == nil {
			t.Error("somebody else still reads what only the account was given")
		}
		must(t, root, "INSERT INTO shop_eu.orders VALUES (1000)")
		time.Sleep(2500 * time.Millisecond)
		var n int
		if err := root.QueryRow("SELECT COUNT(*) FROM theirs.copied WHERE id = 1000").Scan(&n); err != nil || n != 0 {
			t.Errorf("it still runs in the name of the account: %d %v", n, err)
		}
		if err != nil {
			must(t, root, "GRANT EVENT ON *.* TO small_admin@'%'")
			if err := d.End(bg, admin, account, rights); err != nil {
				t.Errorf("now it may delete that too: %v", err)
			}
		}
		if there, _ := d.List(bg, target); slices.Contains(accountNames(there), account) {
			t.Error("the account is still there")
		}
	})
}

// An account that gives itself again and again what it is not to have does not win.
func TestAnAccountThatGoesOnGivingItselfMoreOnARealMySQL(t *testing.T) {
	onEach(t, func(t *testing.T, target Target, root *sql.DB) {
		const other = "aipm_other_live0039"
		d, has := apart(MySQL{}), Values{"level": "read", "databases": "shopxeu"}
		as := passing(t, target, root, map[string]Values{other: has})
		given := map[string]Values{other: has}
		for range 3 {
			must(t, root, "GRANT SELECT ON `shop\\_eu`.* TO "+other+"@'%' WITH GRANT OPTION")
			ctx, stop := context.WithCancel(bg)
			for range 6 {
				db := as(other, "shop_eu")
				if err := db.Ping(); err != nil {
					t.Fatal(err)
				}
				go func() {
					for ctx.Err() == nil {
						_, _ = db.Exec("GRANT SELECT ON `shop\\_eu`.* TO " + other + "@'%' WITH GRANT OPTION")
					}
				}()
			}
			time.Sleep(200 * time.Millisecond)
			was, err := d.Restore(bg, target, given)
			if err != nil || !strings.Contains(was[other], "SELECT on shop_eu.*") {
				t.Errorf("%v %v", was, err)
			}
			if _, err := as(other, "").Exec("SELECT * FROM shop_eu.orders"); err == nil {
				t.Error("it still reads that")
			}
			stop()
		}
		must(t, as(other, "shopxeu"), "SELECT * FROM secret")
	})
}

// The vault can stop in the middle, when it has locked an account to put it right.
func TestAnAccountThatWasBeingPutRightOnARealMySQL(t *testing.T) {
	onEach(t, func(t *testing.T, target Target, root *sql.DB) {
		const other = "aipm_other_live0040"
		d, has := apart(MySQL{}), Values{"level": "read", "databases": "shopxeu"}
		as := passing(t, target, root, map[string]Values{other: has})
		must(t, root, "ALTER USER "+other+"@'%' WITH MAX_USER_CONNECTIONS "+mysqlHeld+" ACCOUNT LOCK", "REVOKE ALL PRIVILEGES, GRANT OPTION FROM "+other+"@'%'")
		if err := as(other, "").Ping(); err == nil {
			t.Fatal("it is not locked")
		}
		if was, err := d.Restore(bg, target, map[string]Values{other: has}); err != nil || len(was) != 0 {
			t.Fatalf("%v %v", was, err)
		}
		must(t, as(other, "shopxeu"), "SELECT * FROM secret")

		// One that its owner has locked stays so.
		must(t, root, "ALTER USER "+other+"@'%' ACCOUNT LOCK")
		if was, err := d.Restore(bg, target, map[string]Values{other: has}); err != nil || len(was) != 0 {
			t.Fatalf("%v %v", was, err)
		}
		if err := as(other, "").Ping(); err == nil {
			t.Error("the vault has let in an account that its owner had locked")
		}
	})
}

// Whom the vault cannot lock can go on giving. Then it says who gets what.
func TestSomebodyElseGoesOnGivingOnARealMySQL(t *testing.T) {
	onEach(t, func(t *testing.T, target Target, root *sql.DB) {
		const other = "aipm_other_live0041"
		d, has := apart(MySQL{}), Values{"level": "read", "databases": "shopxeu"}
		as := passing(t, target, root, map[string]Values{other: has})
		must(t, root, "GRANT SELECT ON shop_eu.* TO "+appOfShop+"@'%' WITH GRANT OPTION")
		ctx, stop := context.WithCancel(bg)
		defer stop()
		for range 4 {
			db := as(appOfShop, "")
			go func() {
				for ctx.Err() == nil {
					_, _ = db.Exec("GRANT SELECT ON shop_eu.* TO " + other + "@'%'")
				}
			}()
		}
		time.Sleep(200 * time.Millisecond)
		began := time.Now()
		_, err := d.Restore(bg, target, map[string]Values{other: has})
		if err == nil {
			t.Skip("the vault was faster")
		}
		t.Logf("after %s: %v", time.Since(began), err)
		if errors.Is(err, ErrNoAnswer) || !strings.Contains(err.Error(), other) && !strings.Contains(err.Error(), "imeout") {
			t.Errorf("%v", err)
		}
		stop()
		time.Sleep(300 * time.Millisecond)
		if _, err := d.Restore(bg, target, map[string]Values{other: has}); err != nil {
			t.Error(err)
		}
		must(t, as(other, "shopxeu"), "SELECT * FROM secret")
	})
}
