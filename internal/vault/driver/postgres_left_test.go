package driver

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// besidesPostgres makes the everyday role of a project, which is not the vault's, with a schema of its own in shop.
func besidesPostgres(t *testing.T, target Target, root pgClient) (shop, app pgClient) {
	t.Helper()
	root.must("CREATE ROLE " + appOfShop + " LOGIN PASSWORD 'Its-own-1'")
	shop = pgConnect(t, target.Address, "postgres", target.Login["password"], "shop")
	shop.must("CREATE SCHEMA app AUTHORIZATION " + appOfShop)
	return shop, pgConnect(t, target.Address, appOfShop, "Its-own-1", "shop")
}

// What an account made in a schema of others runs in its name. Others can have built on it, so that the
// vault does not delete it. But then nothing of what the account was given is behind it any more.
func TestWhatOthersBuiltOnRunsWithoutRightsOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_makes_live0011"
		shop, app := besidesPostgres(t, target, root)
		d, rights := apart(PostgreSQL{}), Values{"level": "write", "databases": "shop"}
		login, err := d.Create(bg, target, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		app.must("GRANT USAGE, CREATE ON SCHEMA app TO " + account)
		// It may let others into a role, and does: from version 16 on the server keeps in mind who did.
		root.must("CREATE ROLE manager", "GRANT "+appOfShop+" TO "+account+" WITH ADMIN OPTION")
		pgConnect(t, target.Address, account, login["password"], "shop").must("CREATE FUNCTION app.peek() RETURNS SETOF public.orders LANGUAGE sql SECURITY DEFINER AS 'SELECT * FROM public.orders'",
			"CREATE FUNCTION app.put(what text) RETURNS void LANGUAGE sql SECURITY DEFINER AS 'INSERT INTO public.orders (what) VALUES (what)'", "CREATE VIEW app.seen AS SELECT * FROM public.orders", "GRANT SELECT ON app.seen TO "+appOfShop,
			"GRANT "+appOfShop+" TO manager")
		shop.must("GRANT SELECT (what) ON orders TO "+account, "CREATE MATERIALIZED VIEW app.sums AS SELECT count(*) FROM orders", "GRANT SELECT ON app.sums TO "+account, "CREATE TYPE app.colour AS ENUM ('red')", "GRANT USAGE ON TYPE app.colour TO "+account,
			"GRANT USAGE ON LANGUAGE plpgsql TO "+account, "CREATE FOREIGN DATA WRAPPER post", "GRANT USAGE ON FOREIGN DATA WRAPPER post TO "+account, "CREATE SERVER far FOREIGN DATA WRAPPER post", "GRANT USAGE ON FOREIGN SERVER far TO "+account,
			"GRANT CREATE ON DATABASE shop TO "+account, "GRANT CREATE ON TABLESPACE pg_default TO "+account, "CREATE PROCEDURE app.tidy() LANGUAGE sql AS ''", "GRANT EXECUTE ON PROCEDURE app.tidy TO "+account, "GRANT EXECUTE ON FUNCTION count(\"any\") TO "+account,
			// and what is made there later is given to it by itself
			"ALTER DEFAULT PRIVILEGES IN SCHEMA app GRANT SELECT ON TABLES TO "+account)
		if root.must("SHOW server_version_num") >= "150000" {
			shop.must("GRANT SET ON PARAMETER log_min_messages TO " + account)
		}
		app.must("CREATE VIEW app.kept AS SELECT * FROM app.peek()", "SELECT app.put('x')", "SELECT * FROM app.kept", "CREATE VIEW app.more AS SELECT * FROM app.seen", "SELECT * FROM app.more")

		if err := d.End(bg, target, account, rights); err == nil || !strings.Contains(err.Error(), "view app.kept depends on function app.peek()") || !strings.Contains(err.Error(), "without any rights") {
			t.Errorf("it is not said what stays there: %v", err)
		}
		app.mayNot("SELECT * FROM app.kept", "SELECT app.put('written after the end')", "SELECT * FROM app.more")
		if got := shop.must("SELECT count(*) FROM orders"); got != "3" {
			t.Errorf("%s orders", got)
		}
		shop.must("CREATE TABLE app.later (id int)")
		if got := shop.must("SELECT has_table_privilege('" + account + "', 'app.later', 'SELECT')"); got != "f" {
			t.Errorf("what is made later is still given to it: %s", got)
		}
		app.must("DROP VIEW app.kept, app.more")
		if err := d.End(bg, target, account, rights); err != nil {
			t.Error(err)
		}
		if got := root.must("SELECT count(*) FROM pg_roles WHERE rolname LIKE 'aipm%'"); got != "0" {
			t.Errorf("%s accounts are still there", got)
		}
	})
}

// Until version 15 an account may let others act as itself. They do not keep it, not even while they go on
// making things in its name.
func TestWhoActsAsAnAccountOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_lets_live0012"
		shop, app := besidesPostgres(t, target, root)
		d, rights := apart(PostgreSQL{}), Values{"level": "read", "databases": "shop"}
		login, err := d.Create(bg, target, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pgConnect(t, target.Address, account, login["password"], "shop").ask("GRANT " + account + " TO " + appOfShop); err != nil {
			root.must("GRANT " + account + " TO " + appOfShop) // from 16 on only an admin may
		}
		app.must("SELECT * FROM public.orders")
		ctx, stop := context.WithCancel(bg)
		defer stop()
		for range 4 {
			c := pgConnect(t, target.Address, appOfShop, "Its-own-1", "shop")
			c.must("SET ROLE " + account)
			go func() {
				for ctx.Err() == nil {
					if _, err := c.ask("SELECT lo_create(0)"); err == nil {
						continue
					}
					if again, err := pgLogin(target.Address, appOfShop, "Its-own-1", "shop"); err == nil {
						c.c.Close(bg)
						c = pgClient{t, again}
						_, _ = c.ask("SET ROLE " + account)
					}
				}
			}()
		}
		holds := pgConnect(t, target.Address, appOfShop, "Its-own-1", "shop") // and never finishes to change it
		holds.must("SET ROLE "+account, "BEGIN; ALTER ROLE CURRENT_USER PASSWORD 'Its-own-3'")
		time.Sleep(200 * time.Millisecond)
		if err := d.End(bg, target, account, rights); err != nil {
			t.Error(err)
		}
		app = pgConnect(t, target.Address, appOfShop, "Its-own-1", "shop")
		if _, err := app.ask("SELECT * FROM public.orders"); err == nil {
			t.Error("it still reads what only the account was given")
		}
		stop()
		if got := root.must("SELECT count(*) FROM pg_roles WHERE rolname LIKE 'aipm%'"); got != "0" {
			t.Errorf("%s accounts are still there", got)
		}
		_ = shop
	})
}

// Somebody else uses what an account made, and does not finish. The owner hears who that is, and what
// nobody uses goes meanwhile.
func TestWhoUsesWhatIsToGoOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_used_live0021"
		shop, app := besidesPostgres(t, target, root)
		d, rights := apart(PostgreSQL{}), Values{"level": "read", "databases": "shop"}
		pid := app.must("SELECT pg_backend_pid()")
		other := pgConnect(t, target.Address, appOfShop, "Its-own-1", "shop") // is at work on something else
		other.must("BEGIN", "SELECT lo_create(0)")
		open := appOfShop + " (SELECT pg_terminate_backend(" + pid + "))"
		const table = "SELECT count(*) FROM pg_class WHERE relname = 'b' AND relnamespace = 'app'::regnamespace"
		const object = "SELECT count(*) FROM pg_largeobject_metadata WHERE lomowner = '" + account + "'::regrole"
		for _, c := range []struct{ begin, want, end, stays, goes string }{
			{"BEGIN; INSERT INTO app.b VALUES (1); PREPARE TRANSACTION 'of the ''app'''", appOfShop + " (ROLLBACK PREPARED 'of the ''app''')", "ROLLBACK PREPARED 'of the ''app'''", table, object},
			{"BEGIN; SELECT lo_put(%s, 0, 'y')", open, "COMMIT", object, table},
		} {
			login, err := d.Create(bg, target, account, rights, soon())
			if err != nil {
				t.Fatal(err)
			}
			app.must("GRANT USAGE, CREATE ON SCHEMA app TO " + account)
			its := pgConnect(t, target.Address, account, login["password"], "shop")
			its.must("CREATE TABLE app.b (id int)", "GRANT INSERT ON app.b TO "+appOfShop)
			large := its.must("SELECT lo_from_bytea(0, 'x')")
			its.must("GRANT ALL ON LARGE OBJECT " + large + " TO " + appOfShop)
			if strings.Contains(c.begin, "%s") {
				c.begin = fmt.Sprintf(c.begin, large)
			}
			app.must(c.begin)
			if err := d.End(bg, target, account, rights); err == nil || strings.Count(err.Error(), c.want) != 1 || strings.Count(err.Error(), appOfShop) != 1 || !strings.Contains(err.Error(), "can no longer sign in") {
				t.Errorf("%s: it does not say who: %v", c.begin, err)
			}
			if stays, goes := shop.must(c.stays), shop.must(c.goes); stays != "1" || goes != "0" {
				t.Errorf("%s: what is used is there %s times, and what nobody uses %s times", c.begin, stays, goes)
			}
			app.must(c.end)
			if err := d.End(bg, target, account, rights); err != nil {
				t.Error(err)
			}
			root.gone()
		}
	})
}

// Somebody gives an account something at the very moment at which it goes, and does not finish either. The
// vault cuts nobody for that.
func TestWhoGivesSomethingAtTheEndOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_gets_live0027"
		_, app := besidesPostgres(t, target, root)
		d, rights := apart(PostgreSQL{}), Values{"level": "read", "databases": "shop"}
		if _, err := d.Create(bg, target, account, rights, soon()); err != nil {
			t.Fatal(err)
		}
		app.must("CREATE TABLE app.gift (id int)", "BEGIN", "GRANT SELECT ON app.gift TO "+account)
		if err := d.End(bg, target, account, rights); err == nil || !strings.Contains(err.Error(), "can no longer sign in") || !strings.Contains(err.Error(), appOfShop+" (SELECT") {
			t.Errorf("it does not say who: %v", err)
		}
		app.must("COMMIT")
		if err := d.End(bg, target, account, rights); err != nil {
			t.Error(err)
		}
		root.gone()
	})
}

// The same in many databases at once: the vault does not wait for each as long as for the first, or it would
// run out of time before it can say who is in the way.
func TestWhoIsInTheWayInManyDatabasesOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_wide_live0028"
		besidesPostgres(t, target, root)
		places := []string{"shop"}
		for n := range 5 {
			places = append(places, fmt.Sprintf("place%d", n))
			root.must("CREATE DATABASE " + places[n+1])
		}
		d, rights := apart(PostgreSQL{}), Values{"level": "read", "databases": strings.Join(places, ", ")}
		login, err := d.Create(bg, target, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		for _, place := range places {
			large := pgConnect(t, target.Address, account, login["password"], place).must("SELECT lo_from_bytea(0, 'x')")
			app := pgConnect(t, target.Address, "postgres", target.Login["password"], place)
			app.must("BEGIN", "SELECT lo_put("+large+", 0, 'y')")
			defer app.c.Close(bg)
		}
		began := time.Now()
		err = d.End(bg, target, account, rights)
		if err == nil || !strings.Contains(err.Error(), "pg_terminate_backend") || !strings.Contains(err.Error(), "can no longer sign in") {
			t.Errorf("it does not say who: %v", err)
		}
		if took := time.Since(began); took > 18*time.Second {
			t.Errorf("it took %s", took)
		}
	})
}

// Rights on a tablespace or on a setting of the server belong to no database. The server takes them away
// together with all the rest, in whichever database it is asked, so somebody who holds up one of them
// would keep all of them: the vault then takes them one by one.
func TestWhatBelongsToNoDatabaseOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_shared_live0036"
		besidesPostgres(t, target, root)
		d, rights := apart(PostgreSQL{}), Values{"level": "read", "databases": "shop"}
		if _, err := d.Create(bg, target, account, rights, soon()); err != nil {
			t.Fatal(err)
		}
		root.must("GRANT CREATE ON DATABASE shop TO "+account, "GRANT CREATE ON TABLESPACE pg_default TO "+account)
		asks := []string{"has_tablespace_privilege('" + account + "', 'pg_default', 'CREATE')"}
		if root.must("SHOW server_version_num") >= "150000" { // settings can be given from version 15 on
			root.must("GRANT SET ON PARAMETER log_min_messages TO " + account)
			asks = append(asks, "has_parameter_privilege('"+account+"', 'log_min_messages', 'SET')")
		}
		holds := pgConnect(t, target.Address, "postgres", target.Login["password"], "postgres")
		holds.must("BEGIN", "GRANT TEMPORARY ON DATABASE shop TO "+appOfShop)
		if err := d.End(bg, target, account, rights); err == nil || !strings.Contains(err.Error(), "can no longer sign in") || !strings.Contains(err.Error(), "DATABASE shop") {
			t.Errorf("it does not say what is left: %v", err)
		}
		for _, ask := range asks {
			if got, err := root.ask("SELECT " + ask); err != nil || got != "f" {
				t.Errorf("it still has a right that belongs to no database: %s is %s %v", ask, got, err)
			}
		}
		holds.must("ROLLBACK")
		if err := d.End(bg, target, account, rights); err != nil {
			t.Error(err)
		}
		root.gone()
	})
}

// Those whom it let act as itself can let in others, and so on. They go on with many connections, and come
// back as often as they are thrown out. Whoever may act as the vault may act as the account too, and is left alone.
func TestWhoWasLetInByOthersOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_chain_live0019"
		manager := weakManager(t, target, root)
		d, rights := apart(PostgreSQL{}), Values{"level": "read", "databases": "shop"}
		login, err := d.Create(bg, manager, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		root.must("DROP ROLE IF EXISTS staff, ann, boss", "CREATE ROLE staff", "CREATE ROLE ann LOGIN PASSWORD 'Its-own-1'", "GRANT staff TO ann",
			"GRANT pg_signal_backend TO manager", "CREATE ROLE boss LOGIN PASSWORD 'Its-own-1'", "GRANT manager TO boss")
		// From 16 on only an admin may, and only the same one can take it back.
		pgConnect(t, target.Address, "manager", "Manager-pass-1", "shop").must("GRANT " + account + " TO staff")
		boss := pgConnect(t, target.Address, "boss", "Its-own-1", "shop")
		boss.must("BEGIN", "SELECT 1")
		ctx, stop := context.WithCancel(bg)
		var working sync.WaitGroup
		t.Cleanup(func() {
			stop()
			working.Wait()
			root.must("SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE usename = 'ann'", "DROP ROLE IF EXISTS staff, ann, boss")
		})
		for n := range 40 {
			working.Add(1)
			go func() {
				defer working.Done()
				for ctx.Err() == nil {
					c, err := pgLogin(target.Address, "ann", "Its-own-1", "shop")
					if err != nil {
						continue
					}
					ann := pgClient{t, c}
					_, err = ann.ask("SET ROLE " + account)
					for err == nil && ctx.Err() == nil {
						if n%2 == 0 {
							_, err = ann.ask("SELECT lo_create(0)")
						} else {
							_, err = ann.ask("BEGIN; ALTER ROLE CURRENT_USER PASSWORD 'Its-own-3'; SELECT pg_sleep(0.3); COMMIT")
						}
					}
					c.Close(bg)
				}
			}()
		}
		time.Sleep(time.Second)
		if err := d.End(bg, manager, account, rights); err != nil {
			t.Error(err)
		}
		if _, err := pgLogin(target.Address, account, login["password"], "shop"); err == nil {
			t.Error("it still signs in")
		}
		root.gone()
		if got := root.must("SELECT pg_has_role('ann', 'staff', 'MEMBER')"); got != "t" {
			t.Error("whose colleague somebody is, is no matter of the vault's")
		}
		boss.must("COMMIT")
	})
}

// Whoever was let into the own database of an account does not keep that from being deleted.
func TestWhoWasLetIntoTheOwnDatabaseOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_own_live0013"
		besidesPostgres(t, target, root)
		root.must("CREATE ROLE manager LOGIN CREATEROLE CREATEDB PASSWORD 'Manager-pass-1'")
		manager := Target{Address: target.Address, Login: Values{"user": "manager", "password": "Manager-pass-1", "certificate": target.Login["certificate"]}}
		d, rights := apart(PostgreSQL{}), Values{"level": own}
		if err := d.Check(bg, manager); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Create(bg, manager, account, rights, soon()); err == nil || !strings.Contains(err.Error(), "pg_signal_backend") {
			t.Errorf("it is made although nobody could be sure to delete it: %v", err)
		}
		if got := root.must("SELECT count(*) FROM pg_roles WHERE rolname LIKE 'aipm%'"); got != "0" {
			t.Fatalf("and %s accounts are there", got)
		}
		root.must("GRANT pg_signal_backend TO manager")
		for name, admin := range map[string]Target{"a superuser": target, "no superuser": manager} {
			login, err := d.Create(bg, admin, account, rights, soon())
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			pgConnect(t, target.Address, account, login["password"], account).must("CREATE SCHEMA s", "CREATE TABLE s.t (a int)", "GRANT ALL ON SCHEMA s TO "+appOfShop, "GRANT ALL ON s.t TO "+appOfShop)
			root.must("GRANT ALL ON DATABASE " + account + " TO " + appOfShop) // it cannot do that itself
			for range 3 {
				inside := pgConnect(t, target.Address, appOfShop, "Its-own-1", account)
				inside.must("BEGIN", "INSERT INTO s.t VALUES (1)")
			}
			if name == "a superuser" { // only one may undo what somebody else has prepared
				pgConnect(t, target.Address, appOfShop, "Its-own-1", account).must("BEGIN; INSERT INTO s.t VALUES (1); PREPARE TRANSACTION 'of the app'")
			}
			if err := d.End(bg, admin, account, rights); err != nil {
				t.Errorf("%s: %v", name, err)
			}
			if got := root.must("SELECT (SELECT count(*) FROM pg_database WHERE datname LIKE 'aipm%') + (SELECT count(*) FROM pg_roles WHERE rolname LIKE 'aipm%')"); got != "0" {
				t.Errorf("%s: %s things are still there", name, got)
			}
		}

		// Somebody whom only a superuser can cut: then nobody else comes in meanwhile, and it is said who it is.
		if _, err := d.Create(bg, manager, account, rights, soon()); err != nil {
			t.Fatal(err)
		}
		root.must("GRANT ALL ON DATABASE " + account + " TO " + appOfShop)
		above := pgConnect(t, target.Address, "postgres", target.Login["password"], account)
		if err := d.End(bg, manager, account, rights); err == nil || !strings.Contains(err.Error(), "with connections of postgres") {
			t.Errorf("%v", err)
		}
		if _, err := pgLogin(target.Address, appOfShop, "Its-own-1", account); err == nil {
			t.Error("others still come into the database")
		}
		above.c.Close(bg)
		if err := d.End(bg, manager, account, rights); err != nil {
			t.Error(err)
		}
	})
}

// An account may always change its own password. Neither one that does so all the time, nor one that never
// finishes doing so, keeps the vault from ending it.
func TestAnAccountThatKeepsItselfBusyOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_busy_live0014"
		besidesPostgres(t, target, root)
		d, rights := apart(PostgreSQL{}), Values{"level": "read", "databases": "shop"}
		for name, does := range map[string]func(c pgClient, ctx context.Context){
			"again and again": func(c pgClient, ctx context.Context) {
				for ctx.Err() == nil {
					if _, err := c.ask("ALTER ROLE CURRENT_USER SET work_mem = '4MB'"); err != nil && c.c.IsClosed() {
						return
					}
				}
			},
			"never finished": func(c pgClient, _ context.Context) {
				_, _ = c.ask("BEGIN; ALTER ROLE CURRENT_USER PASSWORD 'Its-own-3'")
			},
			"only prepared": func(c pgClient, _ context.Context) {
				_, _ = c.ask("BEGIN; ALTER ROLE CURRENT_USER PASSWORD 'Its-own-3'; PREPARE TRANSACTION 'its-password'")
			},
		} {
			login, err := d.Create(bg, target, account, rights, soon())
			if err != nil {
				t.Fatal(err)
			}
			ctx, stop := context.WithCancel(bg)
			for range 19 {
				go does(pgConnect(t, target.Address, account, login["password"], "shop"), ctx)
			}
			time.Sleep(500 * time.Millisecond)
			began := time.Now()
			err = d.End(bg, target, account, rights)
			t.Logf("%s: after %s: %v", name, time.Since(began).Round(time.Millisecond), err)
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
			stop()
			_ = d.End(bg, target, account, rights)
		}
	})
}

// It can prepare that in a database of its own, and somebody closes the database.
func TestAClosedDatabaseWithSomethingPreparedOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_closes_live0015"
		besidesPostgres(t, target, root)
		d, rights := apart(PostgreSQL{}), Values{"level": own}
		login, err := d.Create(bg, target, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		pgConnect(t, target.Address, account, login["password"], account).must("BEGIN; ALTER ROLE CURRENT_USER PASSWORD 'Its-own-3'; PREPARE TRANSACTION 'its-password'")
		root.must("ALTER DATABASE " + account + " ALLOW_CONNECTIONS false")
		if err := d.End(bg, target, account, rights); err != nil {
			t.Error(err)
		}
		if got := root.must("SELECT (SELECT count(*) FROM pg_database WHERE datname LIKE 'aipm%') + (SELECT count(*) FROM pg_roles WHERE rolname LIKE 'aipm%')"); got != "0" {
			t.Errorf("%s things are still there", got)
		}
	})
}
