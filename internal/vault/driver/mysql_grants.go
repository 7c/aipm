package driver

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// What an account of MySQL may do can outlive it: an account may come by the right to pass on what it
// has, and the server does not write down who gave what. So the vault looks afterwards. It knows what
// its own accounts are to have, and takes the rest away; of others it knows only what they had before.

// mysqlRight is what one account may do at one place.
type mysqlRight struct {
	user, host string
	// db is the database, as the server keeps it: for a right in the whole of one that is a pattern.
	db string
	// at is the place as a statement names it: `shop\_eu`.* or `shop_eu`.`orders`.
	at  string
	may []string // as GRANT names them, sorted
	// all is that it holds for the whole database.
	all bool
}

const mysqlPassOn = "GRANT OPTION"

func (r mysqlRight) who() string { return "'" + r.user + "'@'" + r.host + "'" }

// text says it to a human: SELECT on shop_eu.*
func (r mysqlRight) text(may []string) string {
	at := "everything"
	if r.at != "" {
		at = strings.NewReplacer("`", "", `\_`, "_").Replace(r.at)
	}
	return strings.Join(may, ", ") + " on " + at
}

// mysqlRights reads who may do what: of the vault's own accounts, or of all others. That an account
// has rights on everything is left out, except the one to pass them on.
func mysqlRights(ctx context.Context, c *sql.Conn, own bool) ([]mysqlRight, error) {
	who := "WHERE LEFT(User, " + strconv.Itoa(len(Prefix)) + ") <> '" + Prefix + "'"
	if own {
		who = strings.Replace(who, "<>", "=", 1)
	}
	var out []mysqlRight
	for _, table := range []struct{ query, name string }{
		{"SELECT User, Host, Grant_priv FROM mysql.user " + who + " AND Grant_priv = 'Y'", ""},
		{"SELECT * FROM mysql.db " + who, ""},
		{"SELECT User, Host, Db, Table_name, Table_priv FROM mysql.tables_priv " + who, "table_name"},
		{"SELECT User, Host, Db, Table_name, Column_priv FROM mysql.columns_priv " + who, "table_name"},
		{"SELECT User, Host, Db, Routine_name, Proc_priv FROM mysql.procs_priv " + who, "routine_name"},
	} {
		rows, err := c.QueryContext(ctx, table.query)
		if err != nil {
			return nil, err
		}
		if out, err = mysqlRead(out, rows, table.name); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func mysqlRead(out []mysqlRight, rows *sql.Rows, name string) ([]mysqlRight, error) {
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	values, into := make([]sql.NullString, len(columns)), make([]any, len(columns))
	for i := range values {
		into[i] = &values[i]
	}
	for rows.Next() {
		if err := rows.Scan(into...); err != nil {
			return nil, err
		}
		var r mysqlRight
		named := ""
		for i, column := range columns {
			value := values[i].String
			switch column = strings.ToLower(column); {
			case column == "user":
				r.user = value
			case column == "host":
				r.host = value
			case column == "db":
				r.db = value
			case name != "" && column == name:
				named = value
			case name != "" && strings.HasSuffix(column, "_priv"): // a list
				for _, one := range strings.Split(value, ",") {
					if one != "" {
						r.may = append(r.may, mysqlPrivilege(one))
					}
				}
			case strings.HasSuffix(column, "_priv") && value == "Y":
				r.may = append(r.may, mysqlPrivilege(strings.TrimSuffix(column, "_priv")))
			}
		}
		quoted := func(s string) string { return "`" + strings.ReplaceAll(s, "`", "``") + "`" }
		switch {
		case name != "":
			r.at = quoted(r.db) + "." + quoted(named)
		case r.db != "":
			r.at, r.all = quoted(r.db)+".*", true
		}
		if len(r.may) > 0 {
			slices.Sort(r.may)
			out = append(out, r)
		}
	}
	return out, rows.Err()
}

// mysqlPrivilege turns what the tables of the server call a privilege into what GRANT calls it.
func mysqlPrivilege(name string) string {
	switch name = strings.ToUpper(strings.ReplaceAll(name, "_", " ")); name {
	case "GRANT":
		return mysqlPassOn
	case "CREATE TMP TABLE":
		return "CREATE TEMPORARY TABLES"
	}
	return name
}

// mysqlMatches tells whether a pattern in a grant names a database: % and _ stand for any characters,
// unless a \ comes before them. Whether the server minds capitals depends on its machine; here they
// never count, so that nothing is overlooked.
func mysqlMatches(pattern, name string) bool {
	var expression strings.Builder
	expression.WriteString(`(?is)^`)
	escaped := false
	for _, r := range pattern {
		switch {
		case escaped:
			expression.WriteString(regexp.QuoteMeta(string(r)))
			escaped = false
		case r == '\\':
			escaped = true
		case r == '%':
			expression.WriteString(`.*`)
		case r == '_':
			expression.WriteString(`.`)
		default:
			expression.WriteString(regexp.QuoteMeta(string(r)))
		}
	}
	if escaped {
		return false
	}
	is, err := regexp.MatchString(expression.String()+`$`, name)
	return err == nil && is
}

// mysqlPattern names a database in a grant, where _ stands for any character.
func mysqlPattern(name string) string { return strings.ReplaceAll(name, "_", `\_`) }

// mysqlWhere are the databases that rights are about.
func mysqlWhere(account string, rights Values) []string {
	if rights["level"] == own {
		return []string{account}
	}
	list, _ := mysqlDatabases.list(rights["databases"], mysqlDatabases.name)
	return list
}

// Others says what other accounts may do in the databases of these rights, and which of them may pass
// on what they have.
func (d MySQL) Others(ctx context.Context, t Target, rights Values) ([]Right, error) {
	c, done, err := d.open(ctx, t)
	if err != nil {
		return nil, err
	}
	defer done()
	out := []Right{}
	where := mysqlWhere("", rights)
	for _, own := range []bool{false, true} { // of the vault's too: it knows best which ones those are
		all, err := mysqlRights(ctx, c, own)
		if err != nil {
			return nil, err
		}
		for _, r := range all {
			if r.at == "" || slices.ContainsFunc(where, func(name string) bool { return mysqlMatches(r.db, name) || strings.EqualFold(r.db, name) }) {
				out = append(out, Right{Account: r.user, May: r.text(r.may) + " (from " + r.host + ")"})
			}
		}
	}
	slices.SortFunc(out, func(a, b Right) int { return strings.Compare(a.Account+"\n"+a.May, b.Account+"\n"+b.May) })
	return slices.Compact(out), nil
}

// Restore takes from accounts of the vault what they have beyond their rights, and says what it was.
// What they have less stays so: their owner may have wanted that.
func (d MySQL) Restore(ctx context.Context, t Target, given map[string]Values) (map[string]string, error) {
	if len(given) == 0 {
		return nil, nil
	}
	for account := range given {
		if err := ours(account); err != nil {
			return nil, err
		}
	}
	c, done, err := d.open(ctx, t)
	if err != nil {
		return nil, err
	}
	defer done()
	out := map[string]string{}
	// While one account loses what it should not have, another that has it still may pass it on again.
	// So this is over only when all of them are right at one look.
	for range 5 {
		all, err := mysqlRights(ctx, c, true)
		if err != nil {
			return nil, err
		}
		kept, wrong := map[string][]mysqlRight{}, map[string][]string{} // by account and host
		names := map[string]string{}
		for _, r := range all {
			rights, ok := given[r.user]
			if !ok {
				continue
			}
			names[r.who()] = r.user
			keep, more := mysqlBeyond(r, rights)
			if len(keep) > 0 {
				kept[r.who()] = append(kept[r.who()], mysqlRight{at: r.at, may: keep})
			}
			if len(more) > 0 {
				wrong[r.who()] = append(wrong[r.who()], r.text(more))
			}
		}
		if len(wrong) == 0 {
			return out, nil
		}
		for _, who := range slices.Sorted(maps.Keys(wrong)) {
			account := names[who]
			for _, one := range wrong[who] {
				if !strings.Contains(out[account], one) {
					out[account] = strings.TrimPrefix(out[account]+"; "+one, "; ")
				}
			}
			if err := statement(ctx, c, "REVOKE ALL PRIVILEGES, GRANT OPTION FROM "+who); err != nil {
				return nil, fmt.Errorf("%s has more than the vault gave it (%s), and that cannot be taken away: %w", account, out[account], err)
			}
			for _, r := range kept[who] {
				if err := statement(ctx, c, "GRANT "+strings.Join(r.may, ", ")+" ON "+r.at+" TO "+who); err != nil {
					return nil, fmt.Errorf("%s cannot be given again what it is to have: %w", account, err)
				}
			}
			// A connection keeps what it may in the database that it is in.
			open, err := mysqlConnections(ctx, c)
			if err != nil {
				return nil, err
			}
			if err := mysqlKill(ctx, c, open[account]); err != nil {
				return nil, err
			}
		}
	}
	return nil, errors.New("accounts there go on getting more than the vault gave them")
}

// mysqlBeyond splits what an account has at one place into what its rights give, and what goes beyond.
func mysqlBeyond(r mysqlRight, rights Values) (keep, more []string) {
	if rights["level"] == own && (r.db == r.user || r.db == mysqlPattern(r.user)) {
		if !r.all {
			return nil, nil // for each routine that it makes, the server gives it this; it goes with the rest
		}
		return r.may, nil
	}
	if !r.all || rights["level"] == own || !slices.ContainsFunc(mysqlWhere(r.user, rights), func(name string) bool { return strings.EqualFold(r.db, mysqlPattern(name)) }) {
		return nil, r.may
	}
	has := strings.Split(mysqlGrants[rights["level"]], ", ")
	for _, one := range r.may {
		if slices.Contains(has, one) {
			keep = append(keep, one)
		} else {
			more = append(more, one)
		}
	}
	return keep, more
}

/* ---- a known hole ---- */

var mariaVersion = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)-MariaDB`)

// mariaFixed is the first version of each series of MariaDB in which CVE-2026-97380 is closed: before
// it, from 10.6.1 on, every account can give any other one a new password.
var mariaFixed = map[[2]int]int{{10, 6}: 28, {10, 11}: 19, {11, 4}: 13, {11, 8}: 9, {12, 3}: 3, {13, 0}: 2, {13, 1}: 1}

// mariaHole says why the vault makes no accounts on such a server: each would be an admin.
func mariaHole(version string, login Values) error {
	if !strings.Contains(version, "MariaDB") || login["patched"] == "yes" {
		return nil
	}
	is := "it does not say which version of MariaDB it is"
	if n := mariaVersion.FindStringSubmatch(version); n != nil {
		major, _ := strconv.Atoi(n[1])
		minor, _ := strconv.Atoi(n[2])
		patch, _ := strconv.Atoi(n[3])
		series := [2]int{major, minor}
		before := func(a, b [2]int) bool { return a[0] < b[0] || a[0] == b[0] && a[1] < b[1] }
		fixed, known := mariaFixed[series]
		switch {
		case before(series, [2]int{10, 6}), series == [2]int{10, 6} && patch < 1, before([2]int{13, 1}, series), known && patch >= fixed:
			return nil
		}
		is = fmt.Sprintf("this is MariaDB %d.%d.%d", major, minor, patch)
		if known {
			is += fmt.Sprintf(", and %d.%d.%d has closed it", major, minor, fixed)
		} else {
			is += ", a series in which nobody closes it any more"
		}
	}
	return errors.New("in some versions of MariaDB every account can take over all others (CVE-2026-97380), and " + is + ". Update the server first. If your distribution has closed it without a new number, say so in the admin login")
}
