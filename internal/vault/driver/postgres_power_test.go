package driver

import (
	"context"
	"testing"
	"time"
)

// weakManager makes an admin that is no superuser and may cut only the connections of roles that it is a
// member of, with a database of its own. That is enough for all levels but the own database.
func weakManager(t *testing.T, target Target, root pgClient) Target {
	t.Helper()
	root.must("CREATE ROLE manager LOGIN CREATEROLE CREATEDB PASSWORD 'Manager-pass-1'", "DROP DATABASE shop WITH (FORCE)", "CREATE DATABASE shop OWNER manager")
	pgConnect(t, target.Address, "manager", "Manager-pass-1", "shop").must("CREATE TABLE orders (id serial PRIMARY KEY, what text)")
	return Target{Address: target.Address, Login: Values{"user": "manager", "password": "Manager-pass-1", "certificate": target.Login["certificate"]}}
}

// Until version 15 an account can throw anybody out of its own role, the vault's admin too. Without that an
// admin that is no superuser may neither cut its connections nor delete what it made.
func TestAnAccountThatThrowsTheVaultOutOfItsRoleOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account, friend = "aipm_alone_live0022", "aipm_mate_live0023"
		manager := weakManager(t, target, root)
		d, rights := apart(PostgreSQL{}), Values{"level": "write", "databases": "shop"}
		if err := d.Check(bg, manager); err != nil {
			t.Fatal(err)
		}
		pass := map[string]string{}
		for _, name := range []string{account, friend} {
			login, err := d.Create(bg, manager, name, rights, soon())
			if err != nil {
				t.Fatal(err)
			}
			pass[name] = login["password"]
		}
		in := pgConnect(t, target.Address, account, pass[account], "shop")
		in.must("SELECT lo_create(0)")
		_, _ = in.ask("GRANT " + account + " TO " + friend) // from 16 on only an admin may
		mate := pgConnect(t, target.Address, friend, pass[friend], "shop")
		if _, err := mate.ask("SET ROLE " + account); err == nil {
			mate.must("SELECT lo_create(0)", "BEGIN; ALTER ROLE CURRENT_USER PASSWORD 'Its-own-3'")
		}
		for _, name := range []string{account, friend} {
			c := pgConnect(t, target.Address, name, pass[name], "shop")
			if _, err := c.ask("REVOKE " + name + " FROM manager"); err == nil { // and nobody gets back in before this is over
				c.must("BEGIN; GRANT " + name + " TO manager; PREPARE TRANSACTION 'back in of " + name + "'")
			}
		}
		mine := pgConnect(t, target.Address, friend, pass[friend], "shop")
		mine.must("BEGIN; ALTER ROLE CURRENT_USER PASSWORD 'Its-own-4'; PREPARE TRANSACTION 'its password'")
		ctx, stop := context.WithCancel(bg)
		defer stop()
		for name, n := range map[string]int{account: 6, friend: 2} {
			for range n {
				c := pgConnect(t, target.Address, name, pass[name], "shop")
				_, _ = c.ask("REVOKE " + name + " FROM manager")
				go func() {
					for ctx.Err() == nil {
						if _, err := c.ask("REVOKE " + name + " FROM manager"); err != nil && c.c.IsClosed() {
							return
						}
					}
				}()
			}
		}
		if err := d.End(bg, manager, account, rights); err != nil {
			t.Error(err)
		}
		if _, err := in.ask("INSERT INTO orders (what) VALUES ('after the end')"); err == nil {
			t.Error("its connection still writes")
		}
		if _, err := pgLogin(target.Address, account, pass[account], "shop"); err == nil {
			t.Error("it still signs in")
		}
		if err := d.End(bg, manager, friend, rights); err != nil {
			t.Error(err)
		}
		root.gone()
	})
}

// Whoever has begun to act as an account goes on, also when it is no longer a member of it. The server
// says which transaction the vault waits for, however that was made.
func TestWhoHoldsAnAccountWithoutBeingAMemberOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account, friend = "aipm_held_live0024", "aipm_holds_live0025"
		_, app := besidesPostgres(t, target, root)
		d, rights := apart(PostgreSQL{}), Values{"level": "read", "databases": "shop"}
		for name, holds := range map[string][]string{
			"open":                       {"BEGIN; ALTER ROLE CURRENT_USER PASSWORD 'Its-own-3'"},
			"prepared":                   {"BEGIN; ALTER ROLE CURRENT_USER PASSWORD 'Its-own-3'; RESET ROLE; PREPARE TRANSACTION 'it''s mine'"},
			"prepared under a savepoint": {"BEGIN", "SAVEPOINT s", "ALTER ROLE CURRENT_USER PASSWORD 'Its-own-3'", "RESET ROLE", "PREPARE TRANSACTION 'mine too'"},
		} {
			pass := map[string]string{}
			for _, who := range []string{account, friend} {
				login, err := d.Create(bg, target, who, rights, soon())
				if err != nil {
					t.Fatal(err)
				}
				pass[who] = login["password"]
			}
			root.must("GRANT " + account + " TO " + friend + ", " + appOfShop)
			mate := pgConnect(t, target.Address, friend, pass[friend], "shop")
			mate.must("SET ROLE " + account)
			mate.must(holds...)
			bystander := pgConnect(t, target.Address, appOfShop, "Its-own-1", "shop")
			bystander.must("BEGIN", "SELECT 1")
			root.must("REVOKE " + account + " FROM " + friend)
			began := time.Now()
			if err := d.End(bg, target, account, rights); err != nil {
				t.Errorf("%s: %v", name, err)
			}
			if took := time.Since(began); took > 10*time.Second {
				t.Errorf("%s: it took %s", name, took)
			}
			if _, err := pgLogin(target.Address, account, pass[account], "shop"); err == nil {
				t.Errorf("%s: it still signs in", name)
			}
			bystander.must("COMMIT") // may act as it, but holds nothing up
			if err := d.End(bg, target, friend, rights); err != nil {
				t.Errorf("%s: %v", name, err)
			}
			root.gone()
			if left := root.must("SELECT count(*) FROM pg_prepared_xacts"); left != "0" {
				t.Errorf("%s: %s prepared transactions are left", name, left)
			}
		}
		app.must("SELECT 1")
	})
}

// A database that was being deleted when the vault or the server was stopped is invalid. Nobody can use or
// change it any more, only delete it.
func TestADatabaseThatWasHalfDeletedOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_half_live0026"
		d, rights := apart(PostgreSQL{}), Values{"level": own}
		if _, err := d.Create(bg, target, account, rights, soon()); err != nil {
			t.Fatal(err)
		}
		root.must("UPDATE pg_database SET datconnlimit = -2 WHERE datname = '" + account + "'")
		if err := d.End(bg, target, account, rights); err != nil {
			t.Error(err)
		}
		root.gone()
	})
}
