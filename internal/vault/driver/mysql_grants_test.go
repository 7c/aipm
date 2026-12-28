package driver

import (
	"database/sql"
	"errors"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestVersionsOfMariaDBWhereEveryAccountIsAnAdmin(t *testing.T) {
	for version, open := range map[string]bool{
		"10.5.29-MariaDB":              false,
		"10.6.0-MariaDB":               false,
		"10.6.1-MariaDB":               true,
		"10.6.27-MariaDB-log":          true,
		"10.6.28-MariaDB":              false,
		"10.9.8-MariaDB":               true, // nobody looks after this series any more
		"10.11.18-MariaDB-0+deb12u1":   true,
		"10.11.19-MariaDB-0+deb12u1":   false,
		"5.5.5-10.11.18-MariaDB":       true, // what old programs are told comes first
		"11.4.12-MariaDB-ubu2404":      true,
		"11.4.14-MariaDB-ubu2404":      false,
		"11.8.8-MariaDB":               true,
		"11.8.9-MariaDB":               false,
		"12.2.2-MariaDB":               true,
		"12.3.2-MariaDB":               true,
		"12.3.3-MariaDB":               false,
		"13.0.1-MariaDB":               true,
		"13.0.2-MariaDB":               false,
		"13.1.0-MariaDB":               true,
		"13.1.1-MariaDB":               false,
		"14.0.1-MariaDB":               false,
		"8.4.13":                       false, // MySQL
		"8.0.11-TiDB-v7.5.0":           false,
		"10.6.5-something-of-somebody": false,
		"MariaDB":                      true, // it does not say which: nobody can tell
	} {
		err := mariaHole(version, Values{})
		if (err != nil) != open {
			t.Errorf("%s: %v", version, err)
		}
		if err != nil && !strings.Contains(err.Error(), "CVE-2026-97380") {
			t.Errorf("%s: nobody can look up what that is: %v", version, err)
		}
		if err := mariaHole(version, Values{"patched": "yes"}); err != nil {
			t.Errorf("%s: its owner says that the hole is closed there: %v", version, err)
		}
	}
}

func TestPatternsOfDatabasesInGrants(t *testing.T) {
	for _, one := range []struct {
		pattern, name string
		is            bool
	}{
		{"shop", "shop", true}, {"shop", "shops", false}, {"shop", "SHOP", true}, {`shop\_eu`, "shop_eu", true}, {`shop\_eu`, "shopxeu", false},
		{"shop_eu", "shopxeu", true}, {"shop%", "shop", true}, {"%", "anything", true}, {"%_eu", "shop_eu", true}, {"%eu", "shop_us", false},
		{`shop\%`, "shop1", false}, {"", "shop", false}, {`shop\`, "shop", false}, {"s.op", "shop", false},
	} {
		if is := mysqlMatches(one.pattern, one.name); is != one.is {
			t.Errorf("%q and %q: %v", one.pattern, one.name, is)
		}
	}
}

// An account that may pass on what it has could leave that behind at another one. Here root lets it; what
// counts is that nothing of it stays, however it came by that.
func TestWhatAnAccountPassedOnOnARealMySQL(t *testing.T) {
	onEach(t, func(t *testing.T, target Target, root *sql.DB) {
		d := apart(MySQL{})
		const giver, other, owns, app = "aipm_giver_live0021", "aipm_other_live0022", "aipm_owns_live0023", "app_of_shop"
		gives, has, own := Values{"level": "write", "databases": "shop_eu"}, Values{"level": "read", "databases": "shopxeu"}, Values{"level": own}
		clean := func() {
			for account, rights := range map[string]Values{giver: gives, other: has, owns: own} {
				if err := d.End(bg, target, account, rights); err != nil {
					t.Error(err)
				}
			}
			_, _ = root.Exec("DROP USER IF EXISTS " + app + "@'%'")
		}
		clean()
		t.Cleanup(clean)
		must(t, root, "CREATE USER "+app+"@'%' IDENTIFIED BY 'Its-own-1'", "GRANT SELECT ON `shop\\_eu`.* TO "+app+"@'%'", "GRANT SELECT ON shopxeu.* TO "+app+"@'%'")
		others := func() []string {
			t.Helper()
			all, err := d.Others(bg, target, gives)
			if err != nil {
				t.Fatal(err)
			}
			var out []string
			for _, one := range all {
				out = append(out, one.Account+": "+one.May)
			}
			return out
		}
		before := others()
		if want := app + ": SELECT on shop_eu.* (from %)"; !slices.Contains(before, want) {
			t.Errorf("%q is not in %q", want, before)
		}
		if want := "root: GRANT OPTION on everything (from %)"; !slices.Contains(before, want) {
			t.Errorf("%q is not in %q", want, before)
		}
		if slices.ContainsFunc(before, func(s string) bool { return strings.Contains(s, "shopxeu") }) {
			t.Errorf("this is none of the business of these rights: %q", before)
		}

		login := map[string]Values{}
		for account, rights := range map[string]Values{giver: gives, other: has, owns: own} {
			got, err := d.Create(bg, target, account, rights, soon())
			if err != nil {
				t.Fatal(err)
			}
			login[account] = got
		}
		given := map[string]Values{other: has, owns: own, "aipm_not_there_0024": has}
		must(t, connect(t, target.Address, owns, login[owns]["password"], owns), "CREATE TABLE a (id INT)", "CREATE PROCEDURE p() SELECT 1")
		if was, err := d.Restore(bg, target, given); err != nil || len(was) != 0 {
			t.Fatalf("nobody has more than the vault gave: %v %v", was, err)
		}

		must(t, root, "GRANT USAGE ON *.* TO "+giver+"@'%' WITH GRANT OPTION")
		must(t, connect(t, target.Address, giver, login[giver]["password"], "shop_eu"), "GRANT SELECT, INSERT ON `shop\\_eu`.* TO "+other+"@'%'",
			"GRANT USAGE ON *.* TO "+other+"@'%' WITH GRANT OPTION", "GRANT DELETE ON shop_eu.orders TO "+owns+"@'%'", "GRANT UPDATE (id) ON shop_eu.orders TO "+owns+"@'%'",
			"GRANT INSERT ON `shop\\_eu`.* TO "+app+"@'%'")
		session, err := connect(t, target.Address, other, login[other]["password"], "shop_eu").Conn(bg)
		if err != nil {
			t.Fatal(err)
		}
		must(t, connect(t, target.Address, other, login[other]["password"], ""), "SELECT * FROM shop_eu.orders", "INSERT INTO shop_eu.orders VALUES (21)")
		if err := d.End(bg, target, giver, gives); err != nil {
			t.Fatal(err)
		}
		was, err := d.Restore(bg, target, given)
		if err != nil || len(was) != 2 {
			t.Fatalf("two have more than the vault gave: %v %v", was, err)
		}
		for account, says := range map[string][]string{other: {"INSERT, SELECT on shop_eu.*", "GRANT OPTION on everything"}, owns: {"shop_eu.orders", "DELETE"}} {
			for _, one := range says {
				if !strings.Contains(was[account], one) {
					t.Errorf("%s: %q does not say %q", account, was[account], one)
				}
			}
		}
		if _, err := session.ExecContext(bg, "INSERT INTO orders VALUES (22)"); err == nil {
			t.Error("a connection that was open goes on with what it no longer may")
		}
		now := connect(t, target.Address, other, login[other]["password"], "shopxeu")
		must(t, now, "SELECT * FROM secret")
		if _, err := now.Exec("SELECT * FROM shop_eu.orders"); err == nil {
			t.Error("it still reads what only the other one was given")
		}
		mine := connect(t, target.Address, owns, login[owns]["password"], owns)
		must(t, mine, "INSERT INTO a VALUES (1)", "CALL p()", "DROP PROCEDURE p", "CREATE TABLE b (id INT)")
		if _, err := mine.Exec("DELETE FROM shop_eu.orders"); err == nil {
			t.Error("it still deletes in a database of others")
		}
		if was, err := d.Restore(bg, target, given); err != nil || len(was) != 0 {
			t.Errorf("and now everything is as it was given: %v %v", was, err)
		}
		// The vault does not know who gave what to accounts that are not its own: it only sees that.
		if after := others(); slices.Equal(before, after) || !slices.Contains(after, app+": INSERT, SELECT on shop_eu.* (from %)") {
			t.Errorf("before %q, after %q", before, after)
		}
	})
}

// Less than the vault gave is what its owner may have wanted: it stays.
func TestWhatTheOwnerTookAwayOnARealMySQL(t *testing.T) {
	onEach(t, func(t *testing.T, target Target, root *sql.DB) {
		d, account, rights := apart(MySQL{}), "aipm_less_live0025", Values{"level": "write", "databases": "shop_eu"}
		_ = d.End(bg, target, account, rights)
		login, err := d.Create(bg, target, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = d.End(bg, target, account, rights) })
		must(t, root, "REVOKE DELETE ON `shop\\_eu`.* FROM "+account+"@'%'")
		if was, err := d.Restore(bg, target, map[string]Values{account: rights}); err != nil || len(was) != 0 {
			t.Errorf("less is not more: %v %v", was, err)
		}
		must(t, root, "GRANT SELECT ON shopxeu.* TO "+account+"@'%'", "GRANT PROCESS ON *.* TO "+account+"@'%'")
		if was, err := d.Restore(bg, target, map[string]Values{account: rights}); err != nil || was[account] != "PROCESS on everything; SELECT on shopxeu.*" {
			t.Errorf("now it has more: %v %v", was, err)
		}
		db := connect(t, target.Address, account, login["password"], "shop_eu")
		must(t, db, "INSERT INTO orders VALUES (23)")
		if _, err := db.Exec("DELETE FROM orders"); err == nil {
			t.Error("the vault gave back what the owner had taken away")
		}
	})
}

// A program that answers in the server's place may say anything, but never which rights to give.
func TestOnlyAccountsOfTheVaultAreRestored(t *testing.T) {
	if _, err := (MySQL{}).Restore(bg, Target{Address: "127.0.0.1:1"}, map[string]Values{"root": {"level": "read", "databases": "shop"}}); err == nil || !strings.Contains(err.Error(), "not an account of the vault") {
		t.Error(err)
	}
	if was, err := (MySQL{}).Restore(bg, Target{Address: "127.0.0.1:1"}, nil); err != nil || was != nil {
		t.Errorf("nobody is asked when there is nothing to do: %v", err)
	}
	for _, d := range []Driver{SSH{}, PostgreSQL{}, Redis{}} {
		if all, err := apart(d).Others(bg, Target{}, nil); err != nil || all != nil {
			t.Errorf("%s: %v", d.Kind(), err)
		}
		if was, err := apart(d).Restore(bg, Target{}, map[string]Values{"aipm_x": nil}); err != nil || was != nil {
			t.Errorf("%s: %v", d.Kind(), err)
		}
	}
	if _, err := apart(MySQL{}).Others(bg, Target{Address: "127.0.0.1:1", Login: Values{"tls": "unchecked"}}, Values{"level": "read", "databases": "shop"}); err == nil || errors.Is(err, ErrNoAnswer) {
		t.Errorf("a server that is not there: %v", err)
	}
}

func TestWhatGoesBeyondTheRightsOnMySQL(t *testing.T) {
	const account = "aipm_web_shop_live0026"
	write, its := Values{"level": "write", "databases": "shop_eu, hr"}, Values{"level": own}
	for _, one := range []struct {
		name       string
		has        mysqlRight
		rights     Values
		keep, more string
	}{
		{"what it was given", mysqlRight{db: `shop\_eu`, all: true, may: []string{"DELETE", "SELECT"}}, write, "DELETE,SELECT", ""},
		{"more in the same database", mysqlRight{db: "hr", all: true, may: []string{"DROP", "GRANT OPTION", "SELECT"}}, write, "SELECT", "DROP,GRANT OPTION"},
		{"a name that stands for several", mysqlRight{db: "shop_eu", all: true, may: []string{"SELECT"}}, write, "", "SELECT"},
		{"another database", mysqlRight{db: "crm", all: true, may: []string{"SELECT"}}, write, "", "SELECT"},
		{"one table of its database", mysqlRight{db: "hr", at: "`hr`.`people`", may: []string{"SELECT"}}, write, "", "SELECT"},
		{"passing on", mysqlRight{may: []string{"GRANT OPTION"}}, write, "", "GRANT OPTION"},
		{"its own database", mysqlRight{db: `aipm\_web\_shop\_live0026`, all: true, may: []string{"DROP", "SELECT"}}, its, "DROP,SELECT", ""},
		{"a routine in its own database", mysqlRight{db: account, at: "`" + account + "`.`p`", may: []string{"EXECUTE"}}, its, "", ""},
		{"a database of others, beside its own", mysqlRight{db: "hr", all: true, may: []string{"SELECT"}}, its, "", "SELECT"},
		{"the own database of another one", mysqlRight{db: `aipm\_other\_live0027`, all: true, may: []string{"SELECT"}}, its, "", "SELECT"},
		{"passing on, beside its own", mysqlRight{may: []string{"GRANT OPTION"}}, its, "", "GRANT OPTION"},
	} {
		one.has.user = account
		if keep, more := mysqlBeyond(one.has, one.rights, false); strings.Join(keep, ",") != one.keep || strings.Join(more, ",") != one.more {
			t.Errorf("%s: keeps %q, and more is %q", one.name, keep, more)
		}
	}
	// Where capitals count, that is another database.
	for fold, want := range map[bool]string{true: "SELECT", false: ""} {
		if keep, _ := mysqlBeyond(mysqlRight{user: account, db: "HR", all: true, may: []string{"SELECT"}}, write, fold); strings.Join(keep, ",") != want {
			t.Errorf("a server on which capitals are the same (%v): %q", fold, keep)
		}
	}
}

// oldMaria answers every statement, says that it is a version of MariaDB with the hole, and keeps what
// it was asked.
func oldMaria(t *testing.T) (address string, asked func() string) {
	var mu sync.Mutex
	var all []string
	text := func(s string) []byte { return append([]byte{byte(len(s))}, s...) }
	return listen(t, func(c net.Conn) {
			greet(c, false)
			_, seq, err := packet(c)
			if err != nil {
				return
			}
			fine, end := []byte{0, 0, 0, 2, 0, 0, 0}, []byte{0xfe, 0, 0, 2, 0}
			send(c, seq+1, fine)
			for {
				ask, _, err := packet(c)
				if err != nil || len(ask) == 0 || ask[0] != 3 {
					return
				}
				mu.Lock()
				all = append(all, string(ask[1:]))
				mu.Unlock()
				if !strings.Contains(string(ask), "VERSION()") {
					send(c, 1, fine)
					continue
				}
				send(c, 1, []byte{1})
				column := slices.Concat(text("def"), text(""), text(""), text(""), text("v"), text(""), []byte{12, 45, 0, 255, 0, 0, 0, 0xfd, 0, 0, 0, 0, 0})
				send(c, 2, column)
				send(c, 3, end)
				send(c, 4, text("11.4.12-MariaDB"))
				send(c, 5, end)
			}
		}), func() string {
			mu.Lock()
			defer mu.Unlock()
			return strings.Join(all, "\n")
		}
}

func TestNoAccountOnAServerWhereEachIsAnAdmin(t *testing.T) {
	address, asked := oldMaria(t)
	target := Target{Address: address, Login: Values{"user": "vaultadmin", "password": "S3cret-Admin-Pass", "tls": "unchecked"}}
	d, rights := MySQL{}, Values{"level": own}
	if err := d.Check(bg, target); err == nil || !strings.Contains(err.Error(), "CVE-2026-97380") {
		t.Errorf("adding it: %v", err)
	}
	if _, err := d.Create(bg, target, "aipm_web_shop_live0028", rights, soon()); err == nil || !strings.Contains(err.Error(), "11.4.12") {
		t.Errorf("making an account: %v", err)
	}
	if strings.Contains(asked(), "CREATE USER") {
		t.Errorf("one was made all the same:\n%s", asked())
	}
	target.Login["patched"] = "yes"
	if _, err := d.Create(bg, target, "aipm_web_shop_live0028", rights, soon()); err != nil || !strings.Contains(asked(), "CREATE USER 'aipm_web_shop_live0028'") {
		t.Errorf("its owner knows better: %v\n%s", err, asked())
	}
}
