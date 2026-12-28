package driver

import (
	"database/sql"
	"errors"
	"maps"
	"strings"
	"testing"
)

func TestWhichPasswordsAreChanged(t *testing.T) {
	for _, d := range []Driver{MySQL{}, PostgreSQL{}} {
		login := Values{"user": "vault", "password": "typed in", "certificate": "AA"}
		next, err := d.NewPassword(login)
		if err != nil || next["user"] != "vault" || next["certificate"] != "AA" || len(next["password"]) != 32 || login["password"] != "typed in" {
			t.Errorf("%s: %v from %v: %v", d.Kind(), next, login, err)
		}
		again, _ := d.NewPassword(login)
		if again["password"] == next["password"] {
			t.Errorf("%s: the same one twice", d.Kind())
		}
		// A password that did not come from here could end the statement that it stands in.
		for _, bad := range []string{"", "short", "x'; DROP USER 'root'@'%"} {
			next["password"] = bad
			if err := d.Renew(bg, Target{Address: "127.0.0.1:1"}, next); err == nil || !strings.Contains(err.Error(), "no password that the vault has made") {
				t.Errorf("%s: %q: %v", d.Kind(), bad, err)
			}
		}
	}
	for user, d := range map[string]Driver{"root": MySQL{}, "ROOT": MySQL{}, "postgres": PostgreSQL{}} {
		if _, err := d.NewPassword(Values{"user": user}); err == nil || !strings.Contains(err.Error(), "of the server itself") {
			t.Errorf("%s: %v", user, err)
		}
	}
	for _, d := range []Driver{Redis{}, SSH{}, Manual{}} {
		if _, err := d.NewPassword(Values{"user": "x"}); !errors.Is(err, ErrNoPassword) {
			t.Errorf("%s: %v", d.Kind(), err)
		}
		if err := d.Renew(bg, Target{}, Values{}); !errors.Is(err, ErrNoPassword) {
			t.Errorf("%s: %v", d.Kind(), err)
		}
	}
}

func TestHowAMySQLAccountIsNamed(t *testing.T) {
	for _, c := range []struct{ signedIn, is, want string }{
		{"keeper@172.17.0.1", "keeper@%", "'keeper'@'%'"},
		{"a@b.example@db", "a@b.example@10.0.%", "'a@b.example'@'10.0.%'"},
		{"keeper@172.17.0.1", "@%", ""}, // an account for everybody
		{"keeper", "keeper", ""},
		{"x'@db", "x'@%", ""},
		{"x\\@db", "x\\@%", ""},
		{"keeper@172.17.0.1", "dba@%", ""}, // it signs in as one, and acts as the other
	} {
		if got, err := mysqlAccount(c.signedIn, c.is); got != c.want || (err == nil) != (c.want != "") {
			t.Errorf("%s: %s, %v", c.is, got, err)
		}
	}
}

// changesItsPassword is the same on every server: afterwards the new login does everything, and the
// old one nothing.
func changesItsPassword(t *testing.T, d Driver, was Target, rights Values) {
	t.Helper()
	if err := d.Check(bg, was); err != nil {
		t.Fatalf("before: %v", err)
	}
	for range 2 {
		next, err := d.NewPassword(was.Login)
		if err != nil {
			t.Fatal(err)
		}
		if err := d.Renew(bg, was, next); err != nil {
			t.Fatal(err)
		}
		if err := d.Check(bg, was); err == nil {
			t.Error("the old password still works")
		}
		is := Target{Address: was.Address, Login: next}
		if err := d.Check(bg, is); err != nil {
			t.Fatalf("the new one: %v", err)
		}
		if _, err := d.Create(bg, is, "aipm_after_1", rights, soon()); err != nil {
			t.Errorf("making an account: %v", err)
		}
		if err := d.End(bg, is, "aipm_after_1", rights); err != nil {
			t.Errorf("removing it: %v", err)
		}
		was = is
	}
}

func TestTheAdminOfARealMySQLChangesItsPassword(t *testing.T) {
	onEach(t, func(t *testing.T, target Target, root *sql.DB) {
		must(t, root, "DROP USER IF EXISTS 'keeper'@'%'", "CREATE USER 'keeper'@'%' IDENTIFIED BY 'Typed-in-pass-1'", "GRANT ALL PRIVILEGES ON *.* TO 'keeper'@'%' WITH GRANT OPTION")
		defer must(t, root, "DROP USER 'keeper'@'%'")
		login := maps.Clone(target.Login)
		login["user"], login["password"] = "keeper", "Typed-in-pass-1"
		changesItsPassword(t, apart(MySQL{}), Target{Address: target.Address, Login: login}, Values{"level": "read", "databases": "shop_eu"})
	})
}

// A role can be set to act as another one, which is how it gets what is not inherited, such as
// SUPERUSER. CURRENT_USER is that other one, whose password nobody has asked to change.
func TestARoleOnARealPostgreSQLThatActsAsAnother(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		_, _ = root.ask("DROP ROLE IF EXISTS keeper_acts")
		_, _ = root.ask("DROP ROLE IF EXISTS keeper_dba")
		root.must("CREATE ROLE keeper_dba LOGIN SUPERUSER PASSWORD 'Of-the-dba-1'", "CREATE ROLE keeper_acts LOGIN PASSWORD 'Typed-in-pass-1' IN ROLE keeper_dba", "ALTER ROLE keeper_acts SET role = 'keeper_dba'")
		defer root.must("DROP ROLE keeper_acts", "DROP ROLE keeper_dba")
		as := func(user, password string) Target {
			login := maps.Clone(target.Login)
			login["user"], login["password"] = user, password
			return Target{Address: target.Address, Login: login}
		}
		d, at := apart(PostgreSQL{}), as("keeper_acts", "Typed-in-pass-1")
		if err := d.Check(bg, at); err != nil {
			t.Fatal(err)
		}
		next, err := d.NewPassword(at.Login)
		if err != nil {
			t.Fatal(err)
		}
		if err := d.Renew(bg, at, next); err == nil || !strings.Contains(err.Error(), "acts there as another role") {
			t.Errorf("the owner reads %v", err)
		}
		for _, one := range []Target{at, as("keeper_dba", "Of-the-dba-1")} {
			if err := d.Check(bg, one); err != nil {
				t.Errorf("%s has lost its password: %v", one.Login["user"], err)
			}
		}
	})
}

func TestTheAdminOfARealPostgreSQLChangesItsPassword(t *testing.T) {
	onEachPostgres(t, func(t *testing.T, target Target, root pgClient) {
		_, _ = root.ask("DROP ROLE IF EXISTS keeper")
		root.must("CREATE ROLE keeper LOGIN CREATEROLE CREATEDB PASSWORD 'Typed-in-pass-1' IN ROLE pg_signal_backend")
		defer root.must("DROP ROLE keeper")
		login := maps.Clone(target.Login)
		login["user"], login["password"] = "keeper", "Typed-in-pass-1"
		changesItsPassword(t, apart(PostgreSQL{}), Target{Address: target.Address, Login: login}, Values{"level": "own"})
	})
}
