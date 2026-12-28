package driver

import (
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"
)

// What an account has the server do at certain times runs in its name, also when it is locked: each time
// is a connection. In a database of its own it cannot have that at all.
func TestWhatRunsByTheClockOnARealMySQL(t *testing.T) {
	onEach(t, func(t *testing.T, target Target, root *sql.DB) {
		const account, mine = "aipm_clock_live0042", "aipm_own_live0043"
		var was string
		if err := root.QueryRow("SELECT @@event_scheduler").Scan(&was); err != nil {
			t.Fatal(err)
		}
		must(t, root, "SET GLOBAL event_scheduler = ON", "DROP DATABASE IF EXISTS theirs", "CREATE DATABASE theirs", "CREATE TABLE theirs.t (id INT)")
		t.Cleanup(func() { must(t, root, "SET GLOBAL event_scheduler = "+was, "DROP DATABASE theirs") })
		d, rights := apart(MySQL{}), Values{"level": "read", "databases": "shop_eu"}
		as := passing(t, target, root, map[string]Values{account: rights, mine: {"level": own}})
		if _, err := as(mine, mine).Exec("CREATE EVENT e ON SCHEDULE EVERY 1 SECOND DO SELECT 1"); !mysqlError(err, 1044) {
			t.Errorf("in its own database: %v", err)
		}

		must(t, root, "GRANT INSERT, EVENT ON theirs.* TO "+account+"@'%'")
		db := as(account, "theirs")
		for n := range 250 {
			must(t, db, fmt.Sprintf("CREATE EVENT e%d ON SCHEDULE EVERY 1 SECOND DO BEGIN INSERT INTO t VALUES (1); DO SLEEP(3); END", n))
		}
		time.Sleep(1500 * time.Millisecond)
		if took, err := d.Restore(bg, target, map[string]Values{account: rights}); err != nil || !strings.Contains(took[account], "on theirs.*") {
			t.Errorf("%v %v", took, err)
		}
		must(t, as(account, ""), "SELECT * FROM shop_eu.orders")
		must(t, root, "GRANT INSERT, EVENT ON theirs.* TO "+account+"@'%'")
		time.Sleep(1500 * time.Millisecond)
		if err := d.End(bg, target, account, rights); err != nil {
			t.Error(err)
		}
		must(t, root, "DELETE FROM theirs.t")
		time.Sleep(2500 * time.Millisecond)
		var n int
		if err := root.QueryRow("SELECT (SELECT COUNT(*) FROM theirs.t) + (SELECT COUNT(*) FROM mysql.user WHERE User = ?)", account).Scan(&n); err != nil || n != 0 {
			t.Errorf("it goes on: %d %v", n, err)
		}
	})
}

// A table of somebody else that refers to one in the own database of an account does not keep that there.
func TestAForeignKeyIntoTheOwnDatabaseOnARealMySQL(t *testing.T) {
	onEach(t, func(t *testing.T, target Target, root *sql.DB) {
		const account = "aipm_own_live0044"
		as := passing(t, target, root, map[string]Values{account: {"level": own}})
		must(t, as(account, account), "CREATE TABLE p (id INT PRIMARY KEY)", "INSERT INTO p VALUES (1)")
		must(t, root, "DROP DATABASE IF EXISTS theirs", "CREATE DATABASE theirs", "CREATE TABLE theirs.c (p INT, FOREIGN KEY (p) REFERENCES "+account+".p (id))", "INSERT INTO theirs.c VALUES (1)")
		t.Cleanup(func() { must(t, root, "DROP DATABASE theirs") })
		if err := apart(MySQL{}).End(bg, target, account, Values{"level": own}); err != nil {
			t.Error(err)
		}
		var n int
		if err := root.QueryRow("SELECT COUNT(*) FROM theirs.c").Scan(&n); err != nil || n != 1 {
			t.Errorf("the other table is as it was: %d %v", n, err)
		}
		if err := root.QueryRow("SELECT COUNT(*) FROM information_schema.schemata WHERE schema_name = ?", account).Scan(&n); err != nil || n != 0 {
			t.Errorf("its database is still there: %d %v", n, err)
		}
	})
}

// Whom the owner has locked by hand stays locked, whatever the vault has to take from the account, and gets
// nothing back that the owner took away.
func TestALockOfTheOwnerStaysOnARealMySQL(t *testing.T) {
	onEach(t, func(t *testing.T, target Target, root *sql.DB) {
		const account = "aipm_locked_live0045"
		d, rights := apart(MySQL{}), Values{"level": "change", "databases": "shop_eu"}
		as := passing(t, target, root, map[string]Values{account: rights})
		who := account + "@'%'"
		for name, before := range map[string][]string{
			"locked": {"ALTER USER " + who + " ACCOUNT LOCK"},
			// On some servers an account can set this itself, once it may pass on what it has.
			"with the number of the vault": {"ALTER USER " + who + " WITH MAX_USER_CONNECTIONS 19 ACCOUNT LOCK"},
		} {
			must(t, root, "GRANT SELECT ON shopxeu.* TO "+who, "REVOKE DROP ON `shop\\_eu`.* FROM "+who)
			must(t, root, before...)
			took, err := d.Restore(bg, target, map[string]Values{account: rights})
			if err != nil || !strings.Contains(took[account], "SELECT on shopxeu.*") {
				t.Errorf("%s: %v %v", name, took, err)
			}
			if as(account, "").Ping() == nil {
				t.Errorf("%s: the vault let it in", name)
			}
			must(t, root, "ALTER USER "+who+" ACCOUNT UNLOCK")
			if _, err := as(account, "").Exec("DROP TABLE shop_eu.nothing"); !mysqlError(err, 1142) {
				t.Errorf("%s: it may delete tables again: %v", name, err)
			}
			must(t, as(account, ""), "SELECT * FROM shop_eu.orders")
			must(t, root, "GRANT DROP ON `shop\\_eu`.* TO "+who)
		}
	})
}
