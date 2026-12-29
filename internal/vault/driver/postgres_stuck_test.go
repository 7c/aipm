package driver

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// pgStuck is something in which the server does not look whether it is to stop, for about so many seconds.
// How long a search takes depends on the machine, so a short one is timed first. One search it has to be: the
// server looks between two of them.
func pgStuck(t *testing.T, root pgClient, seconds int) string {
	t.Helper()
	search := func(length int) string {
		return fmt.Sprintf("strpos(repeat('a', %d), 'b' || repeat('a', 9000))", length)
	}
	const short = 400000
	began := time.Now()
	root.must("SELECT " + search(short))
	took := max(time.Since(began), time.Millisecond)
	return search(int(float64(short) * float64(seconds) / took.Seconds()))
}

// openToAll makes a table in which only the account may write, and a schema in which everybody may make
// things, as public is until version 14. With a function of its own the account passes on what it may do.
func openToAll(t *testing.T, target Target, root pgClient, account string) (shop, app, in pgClient, pass string) {
	t.Helper()
	shop, app = besidesPostgres(t, target, root)
	shop.must("GRANT CREATE ON SCHEMA public TO PUBLIC")
	login, err := apart(PostgreSQL{}).Create(bg, target, account, Values{"level": "write", "databases": "shop"}, soon())
	if err != nil {
		t.Fatal(err)
	}
	in = pgConnect(t, target.Address, account, login["password"], "shop")
	in.must("CREATE FUNCTION public.put(what text) RETURNS void LANGUAGE sql SECURITY DEFINER AS 'INSERT INTO public.orders (what) VALUES (what)'")
	app.must("SELECT public.put('before')")
	app.mayNot("INSERT INTO orders (what) VALUES ('directly')")
	return shop, app, in, login["password"]
}

// over waits until nobody of the vault's is connected any more.
func (c pgClient) over() {
	c.t.Helper()
	for range 900 {
		if c.must("SELECT count(*) FROM pg_stat_activity WHERE pid <> pg_backend_pid() AND query LIKE '%strpos%'") == "0" {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	c.t.Error("the statement goes on")
}

// Some statements nobody can stop, not even a superuser. Everything else of the account ends all the same.
func TestAStatementThatNobodyCanStopOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_stuck_live0029"
		d, rights := apart(PostgreSQL{}), Values{"level": "write", "databases": "shop"}
		shop, app, in, pass := openToAll(t, target, root, account)
		stuck := pgStuck(t, root, 15)
		go func() { _, _ = in.ask("INSERT INTO orders (what) SELECT 'late ' || " + stuck) }()
		time.Sleep(300 * time.Millisecond)
		err := d.End(bg, target, account, rights)
		var left Left
		if !errors.As(err, &left) || !strings.Contains(err.Error(), "cannot be stopped") || !strings.Contains(err.Error(), account) {
			t.Errorf("it is gone, but for that statement: %v", err)
		}
		app.mayNot("SELECT public.put('after the end')")
		if _, err := pgLogin(target.Address, account, pass, "shop"); err == nil {
			t.Error("it still signs in")
		}
		root.gone()
		root.over()
		if got := shop.must("SELECT string_agg(what, ', ' ORDER BY id) FROM orders"); strings.Contains(got, "late") || !strings.Contains(got, "before") {
			t.Errorf("what it was at when it ended is not to count: %s", got)
		}
	})
}

// The same while the statement is about to change the account: then the account cannot be locked before the
// statement is over. But it may do nothing any more.
func TestAStatementThatNobodyCanStopHoldsTheAccountOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_stuck_live0030"
		d, rights := apart(PostgreSQL{}), Values{"level": "write", "databases": "shop"}
		_, app, in, pass := openToAll(t, target, root, account)
		root.must("GRANT "+appOfShop+" TO "+account, "CREATE ROLE manager LOGIN PASSWORD 'Its-own-1' CREATEROLE", "GRANT "+appOfShop+" TO manager WITH ADMIN OPTION")
		pgConnect(t, target.Address, "manager", "Its-own-1", "postgres").must("GRANT " + appOfShop + " TO " + account)
		stuck := pgStuck(t, root, 30)
		go func() { _, _ = in.ask("BEGIN; ALTER ROLE CURRENT_USER PASSWORD 'Its-own-3'; SELECT " + stuck) }()
		time.Sleep(300 * time.Millisecond)
		began := time.Now()
		if err := d.End(bg, target, account, rights); err == nil || !strings.Contains(err.Error(), account+" (SELECT") || !strings.Contains(err.Error(), "may do nothing there any more") {
			t.Errorf("it does not say what is left: %v", err)
		}
		if took := time.Since(began); took > 20*time.Second {
			t.Errorf("it took %s", took)
		}
		app.mayNot("SELECT public.put('after the end')")
		if c, err := pgLogin(target.Address, account, pass, "shop"); err == nil {
			pgClient{t, c}.mayNot("SET ROLE "+appOfShop, "SELECT * FROM orders", "INSERT INTO orders (what) VALUES ('after the end')")
			c.Close(bg)
		}
		root.over()
		if err := d.End(bg, target, account, rights); err != nil {
			t.Error(err)
		}
		root.gone()
	})
}

// And while it is in the database that was made for the account: that cannot be deleted before it is over.
func TestAStatementThatNobodyCanStopInItsOwnDatabaseOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_stuck_live0033"
		d, rights := apart(PostgreSQL{}), Values{"level": own}
		login, err := d.Create(bg, target, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		in := pgConnect(t, target.Address, account, login["password"], account)
		stuck := pgStuck(t, root, 20)
		go func() { _, _ = in.ask("SELECT " + stuck) }()
		time.Sleep(300 * time.Millisecond)
		if err := d.End(bg, target, account, rights); err == nil || !strings.HasPrefix(err.Error(), "it can no longer sign in, but ") || !strings.Contains(err.Error(), "its database is still there, with connections of "+account) {
			t.Errorf("it does not say what is left: %v", err)
		}
		if _, err := pgLogin(target.Address, account, login["password"], account); err == nil {
			t.Error("it still signs in")
		}
		root.over()
		if err := d.End(bg, target, account, rights); err != nil {
			t.Error(err)
		}
		root.gone()
	})
}

// Somebody gives an account rights on many things of their own, and never finishes. That keeps the vault
// waiting at each, but what counts is taken away first.
func TestRightsGoAlthoughOthersAreInTheWayOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_given_live0031"
		d, rights := apart(PostgreSQL{}), Values{"level": "write", "databases": "shop"}
		shop, app, _, _ := openToAll(t, target, root, account)
		app.must("DO $$ BEGIN FOR n IN 1..300 LOOP EXECUTE format('GRANT SELECT ON LARGE OBJECT %s TO " + account + "', lo_create(0)); EXECUTE format('CREATE TABLE public.a%s (id int)', n); EXECUTE format('GRANT SELECT ON public.a%s TO " + account + "', n); END LOOP; END $$")
		holds := pgConnect(t, target.Address, appOfShop, "Its-own-1", "shop")
		holds.must("BEGIN", "DO $$ DECLARE o oid; BEGIN FOR o IN SELECT oid FROM pg_largeobject_metadata LOOP EXECUTE format('GRANT UPDATE ON LARGE OBJECT %s TO "+account+"', o); END LOOP; FOR n IN 1..300 LOOP EXECUTE format('GRANT UPDATE ON public.a%s TO "+account+"', n); END LOOP; END $$")
		began := time.Now()
		if err := d.End(bg, target, account, rights); err == nil || !strings.Contains(err.Error(), appOfShop+" (SELECT") {
			t.Errorf("it does not say who is in the way: %v", err)
		}
		if took := time.Since(began); took > 15*time.Second {
			t.Errorf("it took %s", took)
		}
		app.mayNot("SELECT public.put('after the end')")
		// Its name is still there, for those hundreds of things. What it was given when it was made stood among
		// them, and is gone.
		if got, err := shop.ask("SELECT has_table_privilege('" + account + "', 'orders', 'SELECT, INSERT, UPDATE, DELETE')"); err != nil || got != "f" {
			t.Errorf("it may still read or write what it was given: %s %v", got, err)
		}
		// So does what whoever is in the way owns and does not hold: it stands among the hundreds that they hold.
		if got, err := shop.ask("SELECT has_schema_privilege('" + account + "', 'app', 'USAGE')"); err != nil || got != "f" {
			t.Errorf("it may still use a schema that nobody holds: %s %v", got, err)
		}
		holds.must("ROLLBACK")
		if err := d.End(bg, target, account, rights); err != nil {
			t.Error(err)
		}
		root.gone()
	})
}

// The account made more than the server deletes at once, and somebody uses some of that. It is not deleted
// while it is used, and all the rest is; above all, nobody goes on with what the account may do.
func TestWhatIsUsedAmongVeryManyThingsOnARealPostgreSQL(t *testing.T) {
	usedAmongVeryMany(t, "aipm_used_live0034", false)
}

// The same when it made first what is used. The server deletes in the order in which things were made, so it
// then comes to what it has to wait for before it finds that there is too much.
func TestWhatIsUsedWasMadeBeforeVeryManyThingsOnARealPostgreSQL(t *testing.T) {
	usedAmongVeryMany(t, "aipm_used_live0035", true)
}

func usedAmongVeryMany(t *testing.T, account string, tablesFirst bool) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		d, rights := apart(PostgreSQL{}), Values{"level": "write", "databases": "shop"}
		shop, app, in, _ := openToAll(t, target, root, account)
		tables := func() {
			in.must("DO $$ BEGIN FOR n IN 1..300 LOOP EXECUTE format('CREATE TABLE public.a%s (id int)', n); EXECUTE format('GRANT SELECT ON public.a%s TO " + appOfShop + "', n); END LOOP; END $$")
		}
		if tablesFirst {
			tables()
		}
		for range 45 {
			in.must("SELECT count(lo_create(0)) FROM generate_series(1, 1000)")
		}
		in.must("DO $$ DECLARE o oid; BEGIN FOR o IN SELECT oid FROM pg_largeobject_metadata ORDER BY oid LIMIT 3 LOOP EXECUTE format('GRANT SELECT, UPDATE ON LARGE OBJECT %s TO " + appOfShop + "', o); PERFORM lo_put(o, 0, 'x'); END LOOP; END $$")
		if !tablesFirst {
			tables()
		}
		some := strings.Fields(shop.must("SELECT oid FROM pg_largeobject_metadata ORDER BY oid LIMIT 3"))
		uses := pgConnect(t, target.Address, appOfShop, "Its-own-1", "shop")
		uses.must("BEGIN", "DO $$ BEGIN FOR n IN 1..300 LOOP EXECUTE format('LOCK TABLE public.a%s IN ACCESS SHARE MODE', n); END LOOP; END $$")
		for _, o := range some {
			uses.must("SELECT lo_put(" + o + ", 0, 'y')")
		}
		began := time.Now()
		if err := d.End(bg, target, account, rights); err == nil || !strings.Contains(err.Error(), appOfShop+" (SELECT") {
			t.Errorf("it does not say who is in the way: %v", err)
		}
		if took := time.Since(began); took > 25*time.Second {
			t.Errorf("it took %s", took)
		}
		app.mayNot("SELECT public.put('after the end')")
		if got := shop.must("SELECT count(*) FROM pg_largeobject_metadata"); got != "3" {
			t.Errorf("%s large objects are left, and only three are used: %s, of %s to %s", got, shop.must("SELECT string_agg(oid::text, ' ' ORDER BY oid) FROM pg_largeobject_metadata"), some[0], shop.must("SELECT max(oid) FROM pg_largeobject_metadata"))
		}
		uses.must("ROLLBACK")
		if err := d.End(bg, target, account, rights); err != nil {
			t.Error(err)
		}
		root.gone()
	})
}

// What is prepared may have no name at all, or one that is no text for the vault.
func TestWhatIsPreparedUnderAnOddNameOnARealPostgreSQL(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		const account = "aipm_named_live0032"
		d, rights := apart(PostgreSQL{}), Values{"level": "read", "databases": "shop"}
		for encoding, name := range map[string]string{"UTF8": "", "LATIN1": "x\xe9y", "SQL_ASCII": "x\xe9y"} {
			root.must("DROP DATABASE shop WITH (FORCE)", "CREATE DATABASE shop TEMPLATE template0 LC_COLLATE 'C' LC_CTYPE 'C' ENCODING '"+encoding+"'")
			pgConnect(t, target.Address, "postgres", target.Login["password"], "shop").must("CREATE TABLE orders (id serial PRIMARY KEY, what text)")
			login, err := d.Create(bg, target, account, rights, soon())
			if err != nil {
				t.Fatal(err)
			}
			c := pgConnect(t, target.Address, account, login["password"], "shop")
			c.must("SET client_encoding = '"+encoding+"'", "SELECT lo_create(0)")
			c.must("BEGIN; ALTER ROLE CURRENT_USER PASSWORD 'Its-own-3'; PREPARE TRANSACTION '" + name + "'")
			c.must("BEGIN; SELECT lo_create(0); PREPARE TRANSACTION 'and " + name + "'")
			if err := d.End(bg, target, account, rights); err != nil {
				t.Errorf("%s: %v", encoding, err)
			}
			if _, err := pgLogin(target.Address, account, login["password"], "shop"); err == nil {
				t.Errorf("%s: it still signs in", encoding)
			}
			root.gone()
			if left := root.must("SELECT count(*) FROM pg_prepared_xacts"); left != "0" {
				t.Fatal(fmt.Sprintf("%s: %s prepared transactions are left", encoding, left))
			}
		}
	})
}
