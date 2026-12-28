package driver

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"testing"
	"time"
)

// An account may always change its own password. One that does so all the time, on all its connections,
// keeps the tables of the server busy in which accounts are kept. It ends all the same.
func TestAnAccountThatKeepsTheServerBusyOnARealMySQL(t *testing.T) {
	onEach(t, func(t *testing.T, target Target, root *sql.DB) {
		const account = "aipm_busy_live0042"
		d, rights := apart(MySQL{}), Values{"level": "read", "databases": "shop_eu"}
		if err := d.End(bg, target, account, rights); err != nil {
			t.Fatal(err)
		}
		login, err := d.Create(bg, target, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		busy(t, target, account, login["password"])
		time.Sleep(500 * time.Millisecond)
		began := time.Now()
		err = d.End(bg, target, account, rights)
		t.Logf("after %s: %v", time.Since(began), err)
		if err != nil {
			t.Error(err)
		}
		if there, err := d.List(bg, target); err != nil || slices.Contains(accountNames(there), account) {
			t.Errorf("it is still there: %v %v", there, err)
		}
	})
}

// Nor does it keep the vault from anything it does for others there.
func TestTheVaultWorksWhileSomebodyKeepsTheServerBusyOnARealMySQL(t *testing.T) {
	onEach(t, func(t *testing.T, target Target, root *sql.DB) {
		const account, other = "aipm_busy_live0043", "aipm_other_live0044"
		d, rights := apart(MySQL{}), Values{"level": "read", "databases": "shop_eu"}
		_ = d.End(bg, target, account, rights)
		login, err := d.Create(bg, target, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		busy(t, target, account, login["password"])
		t.Cleanup(func() { _ = d.End(bg, target, account, rights) })
		time.Sleep(500 * time.Millisecond)
		for name, does := range map[string]func() error{
			"seeing who may do what": func() error { _, err := d.Others(bg, target, rights); return err },
			"listing":                func() error { _, err := d.List(bg, target); return err },
			"making and ending one": func() error {
				_, err := d.Create(bg, target, other, rights, soon())
				return errors.Join(err, d.End(bg, target, other, rights))
			},
			"looking after its others": func() error { _, err := d.Restore(bg, target, map[string]Values{account: rights}); return err },
		} {
			began := time.Now()
			if err := does(); err != nil {
				t.Errorf("%s, after %s: %v", name, time.Since(began).Round(time.Millisecond), err)
			}
		}
	})
}

// busy has an account change its password again and again on many connections, until the test is over.
func busy(t *testing.T, target Target, account, password string) {
	t.Helper()
	ctx, stop := context.WithCancel(bg)
	t.Cleanup(stop)
	for range 19 {
		db := connect(t, target.Address, account, password, "")
		if err := db.Ping(); err != nil {
			t.Fatal(err)
		}
		go func() {
			for ctx.Err() == nil {
				if _, err := db.Exec("SET PASSWORD = '" + password + "'"); err != nil {
					_, _ = db.Exec("SET PASSWORD = PASSWORD('" + password + "')")
				}
			}
		}()
	}
}
