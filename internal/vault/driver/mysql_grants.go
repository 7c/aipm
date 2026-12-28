package driver

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"hash"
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
	at string
	// part is what of that place it is about, if not all: "column card of ", "function ".
	part string
	may  []string // as GRANT names them, sorted
	// all is that it holds for the whole database.
	all bool
}

const mysqlPassOn = "GRANT OPTION"

func (r mysqlRight) who() string { return "'" + r.user + "'@'" + r.host + "'" }

// text says it to a human: SELECT on shop_eu.*
func (r mysqlRight) text(may []string) string {
	at := "everything"
	if r.at != "" {
		at = r.part + strings.NewReplacer("`", "", `\_`, "_").Replace(r.at)
	}
	return strings.Join(may, ", ") + " on " + at
}

// mysqlGrantee takes apart how the server lists an account: 'app'@'10.%', with nothing escaped.
func mysqlGrantee(name string) (user, host string) {
	i := strings.LastIndex(name, "'@'")
	if i < 1 || !strings.HasSuffix(name, "'") {
		return name, "" // a role
	}
	return name[1:i], name[i+3 : len(name)-1]
}

// mysqlAccounts lists all accounts. It asks for what the server keeps in memory: in MariaDB, whoever
// writes into its tables goes before whoever reads them, and an account that does nothing but change its
// password would keep the vault from ending it.
func mysqlAccounts(ctx context.Context, c *sql.Conn) ([]mysqlRight, error) {
	all, err := column(ctx, c, "SELECT DISTINCT GRANTEE FROM information_schema.USER_PRIVILEGES")
	if err != nil {
		return nil, err
	}
	var out []mysqlRight
	for _, name := range all {
		user, host := mysqlGrantee(name)
		out = append(out, mysqlRight{user: user, host: host})
	}
	if len(all) > 1 {
		return out, nil
	}
	// Who may not read those tables sees only itself there, and no error. The tables say it.
	rows, err := c.QueryContext(ctx, "SELECT User, Host FROM mysql.user")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out = nil
	for rows.Next() {
		var one mysqlRight
		if err := rows.Scan(&one.user, &one.host); err != nil {
			return nil, err
		}
		out = append(out, one)
	}
	return out, rows.Err()
}

// mysqlRights reads who may do what, of all accounts or only of the vault's, and hands on one after the
// other: an account that may pass on rights can make very many of them. What others may do with
// everything is left out, except to pass on what they have.
func mysqlRights(ctx context.Context, c *sql.Conn, own bool, each func(mysqlRight)) error {
	seen, err := column(ctx, c, "SELECT DISTINCT GRANTEE FROM information_schema.USER_PRIVILEGES LIMIT 2")
	if err != nil {
		return err
	}
	if all, err := mysqlAccounts(ctx, c); err != nil {
		return err
	} else if len(seen) < 2 && len(all) > 1 {
		return errors.New("the server shows it only what it may do itself")
	}
	grantee, user, everything := "TRUE", "TRUE", "IS_GRANTABLE = 'YES'"
	if own {
		n := strconv.Itoa(len(Prefix))
		grantee, user = "LEFT(GRANTEE, "+n+" + 1) = '''"+Prefix+"'", "LEFT(User, "+n+") = '"+Prefix+"'"
		everything = "(IS_GRANTABLE = 'YES' OR PRIVILEGE_TYPE <> 'USAGE')"
	}
	by := func(columns ...string) string { // in one order, always, also of names that differ only in capitals
		for i, name := range columns {
			columns[i] = "CAST(" + name + " AS BINARY)"
		}
		return " ORDER BY " + strings.Join(columns, ", ")
	}
	const what, from = ", PRIVILEGE_TYPE, IS_GRANTABLE", " FROM information_schema."
	for _, query := range []string{
		"SELECT GRANTEE, '', '', ''" + what + from + "USER_PRIVILEGES WHERE " + everything + " AND " + grantee + by("GRANTEE", "PRIVILEGE_TYPE"),
		"SELECT GRANTEE, TABLE_SCHEMA, '', ''" + what + from + "SCHEMA_PRIVILEGES WHERE " + grantee + by("GRANTEE", "TABLE_SCHEMA", "PRIVILEGE_TYPE"),
		"SELECT GRANTEE, TABLE_SCHEMA, TABLE_NAME, ''" + what + from + "TABLE_PRIVILEGES WHERE " + grantee + by("GRANTEE", "TABLE_SCHEMA", "TABLE_NAME", "PRIVILEGE_TYPE"),
		"SELECT GRANTEE, TABLE_SCHEMA, TABLE_NAME, CONCAT('column ', COLUMN_NAME, ' of ')" + what + from + "COLUMN_PRIVILEGES WHERE " + grantee + by("GRANTEE", "TABLE_SCHEMA", "TABLE_NAME", "COLUMN_NAME", "PRIVILEGE_TYPE"),
		"SELECT CONCAT('''', User, '''@''', Host, ''''), Db, Routine_name, CONCAT(LOWER(Routine_type), ' '), UPPER(Proc_priv), '' FROM mysql.procs_priv WHERE " + user + by("User", "Host", "Db", "Routine_name", "Routine_type"),
	} {
		rows, err := c.QueryContext(ctx, query)
		if err != nil {
			return err
		}
		if err := mysqlRead(rows, own, each); err != nil {
			return err
		}
	}
	return nil
}

// mysqlRead puts together what stands in several rows about the same place.
func mysqlRead(rows *sql.Rows, own bool, each func(mysqlRight)) error {
	defer rows.Close()
	var last [4]string
	var r mysqlRight
	next := func() {
		if len(r.may) > 0 {
			slices.Sort(r.may)
			r.may = slices.Compact(r.may)
			each(r)
		}
	}
	for rows.Next() {
		var at [4]string
		var may, more string
		if err := rows.Scan(&at[0], &at[1], &at[2], &at[3], &may, &more); err != nil {
			return err
		}
		if at != last {
			next()
			last, r = at, mysqlRight{db: at[1], part: at[3]}
			r.user, r.host = mysqlGrantee(at[0])
			switch {
			case at[2] != "":
				r.at = mysqlName(at[1]) + "." + mysqlName(at[2])
			case at[1] != "":
				r.at, r.all = mysqlName(at[1])+".*", true
			}
		}
		for _, one := range strings.Split(may, ",") {
			switch {
			case one == "" || one == "USAGE" || r.at == "" && !own:
			case one == "GRANT":
				r.may = append(r.may, mysqlPassOn)
			default:
				r.may = append(r.may, one)
			}
		}
		if more == "YES" {
			r.may = append(r.may, mysqlPassOn)
		}
	}
	next()
	return rows.Err()
}

func mysqlName(name string) string { return "`" + strings.ReplaceAll(name, "`", "``") + "`" }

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

// mysqlIn tells whether a right is about one of some databases, or lets pass on others.
func mysqlIn(r mysqlRight, where []string) bool {
	return r.at == "" || slices.ContainsFunc(where, func(name string) bool { return strings.EqualFold(r.db, name) || r.all && mysqlMatches(r.db, name) })
}

const (
	mysqlNamed = 40      // how many rights of one account are said one by one
	mysqlSaid  = 1 << 20 // and in how many bytes those of all of them together
)

// mysqlTally counts what one account may do, and has a mark that is another one when any of it is.
type mysqlTally struct {
	says []string
	n    int
	mark hash.Hash
}

func (y *mysqlTally) add(text string) {
	if y.n++; y.n <= mysqlNamed {
		y.says = append(y.says, text)
	}
	fmt.Fprintln(y.mark, text)
}

func (y *mysqlTally) many() string {
	return fmt.Sprintf("%d rights, too many to name (%x)", y.n, y.mark.Sum(nil)[:16])
}

// Others says what accounts may do in the databases of these rights, and which of them may pass on what
// they have. However many rights that are, the answer stays small: whoever can pass on rights can make
// more of them than anybody can be told.
func (d MySQL) Others(ctx context.Context, t Target, rights Values) ([]Right, error) {
	c, done, err := d.open(ctx, t)
	if err != nil {
		return nil, err
	}
	defer done()
	where := mysqlWhere("", rights)
	of := map[string]*mysqlTally{}
	if err := mysqlRights(ctx, c, false, func(r mysqlRight) { // of the vault's too: it knows best which ones those are
		if mysqlIn(r, where) {
			mysqlCount(of, r)
		}
	}); err != nil {
		return nil, err
	}
	return mysqlSays(of), nil
}

func mysqlCount(of map[string]*mysqlTally, r mysqlRight) {
	if of[r.user] == nil {
		of[r.user] = &mysqlTally{mark: sha256.New()}
	}
	of[r.user].add(r.text(r.may) + " (from " + r.host + ")")
}

func mysqlSays(of map[string]*mysqlTally) []Right {
	out, size := []Right{}, 0
	for _, account := range slices.Sorted(maps.Keys(of)) {
		says := of[account].says
		if of[account].n > mysqlNamed {
			says = []string{of[account].many()}
		}
		slices.Sort(says)
		for _, one := range says {
			out = append(out, Right{Account: account, May: one})
			size += len(account) + len(one)
		}
	}
	if size > mysqlSaid {
		out = slices.DeleteFunc(out, func(r Right) bool { return !strings.HasPrefix(r.Account, Prefix) })
		all := &mysqlTally{mark: sha256.New()}
		for _, account := range slices.Sorted(maps.Keys(of)) {
			if !strings.HasPrefix(account, Prefix) {
				all.add(account + ": " + of[account].many())
			}
		}
		out = append(out, Right{Account: "all others", May: all.many()})
	}
	return out
}

const (
	mysqlEach = "20" // how many connections an account may have at once
	// mysqlHeld is on an account while the vault holds it, which tells its own lock from one of the owner.
	// It does nothing else, and an account cannot set it itself. (MySQL takes no DEFAULT to end it.)
	mysqlHeld = "PASSWORD EXPIRE INTERVAL 9119 DAY"
)

// mysqlLocked says whether an account is locked, and whether the vault did that.
func mysqlLocked(ctx context.Context, c *sql.Conn, who string) (locked, held bool, err error) {
	var is string
	if err := c.QueryRowContext(ctx, "SHOW CREATE USER "+who).Scan(&is); err != nil {
		return false, false, err
	}
	locked = strings.Contains(is, " ACCOUNT LOCK")
	return locked, locked && strings.Contains(is, " "+mysqlHeld), nil
}

// mysqlHold locks an account for a moment, or lets it in again. MariaDB before 10.4 cannot do that.
func mysqlHold(ctx context.Context, c *sql.Conn, who string, yes bool) error {
	how := "WITH MAX_USER_CONNECTIONS " + mysqlEach + " PASSWORD EXPIRE NEVER ACCOUNT UNLOCK"
	if yes {
		how = mysqlHeld + " ACCOUNT LOCK"
	}
	err := statement(ctx, c, "ALTER USER "+who+" "+how)
	if mysqlError(err, 1064) {
		return nil
	}
	return err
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
	fold, err := mysqlFolds(ctx, c)
	if err != nil {
		return nil, err
	}
	accounts, err := mysqlAccounts(ctx, c)
	if err != nil {
		return nil, err
	}
	held := map[string]bool{}
	for _, one := range accounts {
		rights, who := given[one.user], one.who()
		if rights == nil {
			continue
		}
		_, before, err := mysqlLocked(ctx, c, who)
		if err != nil {
			return nil, err
		}
		if before { // an earlier try has locked it, and it can have lost what it is to have
			held[who] = true
			if err := mysqlGive(ctx, c, who, one.user, rights); err != nil {
				return nil, err
			}
		}
	}
	took, err := mysqlTake(ctx, c, given, fold, held)
	for _, who := range slices.Sorted(maps.Keys(held)) {
		err = errors.Join(err, mysqlHold(ctx, c, who, false))
	}
	if err != nil {
		return nil, err
	}
	return took, nil
}

// mysqlTake does it, and notes in held whom it has locked.
func mysqlTake(ctx context.Context, c *sql.Conn, given map[string]Values, fold bool, held map[string]bool) (map[string]string, error) {
	type excess struct {
		account string
		says    []string
		n       int
	}
	brief := func(w *excess, most int) string {
		says := strings.Join(w.says[:min(most, len(w.says))], "; ")
		if more := w.n - min(most, len(w.says)); more > 0 {
			says += fmt.Sprintf(" and %d more", more)
		}
		return says
	}
	out := map[string]string{}
	var last string
	// While one account loses what it should not have, another that has it still may pass it on again.
	// So this is over only when all of them are right at one look.
	for range 5 {
		wrong := map[string]*excess{} // by account and host
		kept := map[string][]mysqlRight{}
		if err := mysqlRights(ctx, c, true, func(r mysqlRight) {
			rights, ok := given[r.user]
			if !ok {
				return
			}
			keep, more := mysqlBeyond(r, rights, fold)
			if len(keep) > 0 {
				kept[r.who()] = append(kept[r.who()], mysqlRight{at: r.at, may: keep})
			}
			if len(more) > 0 {
				if wrong[r.who()] == nil {
					wrong[r.who()] = &excess{account: r.user}
				}
				if w := wrong[r.who()]; len(w.says) < 8 {
					w.says = append(w.says, r.text(more))
				}
				wrong[r.who()].n++
			}
		}); err != nil {
			return nil, err
		}
		if len(wrong) == 0 {
			return out, nil
		}
		all := slices.Sorted(maps.Keys(wrong))
		// All of them first, so that none can give itself or another one anything while this is at work.
		for _, who := range all {
			w := wrong[who]
			if says := brief(w, 8); !strings.Contains(out[w.account], says) {
				out[w.account] = strings.TrimPrefix(out[w.account]+"; "+says, "; ")
			}
			last = w.account + " (" + brief(w, 1) + ")"
			if held[who] {
				continue
			}
			locked, _, err := mysqlLocked(ctx, c, who)
			if err != nil {
				return nil, err
			}
			if locked { // by the owner, who alone lets it in again
				continue
			}
			held[who] = true
			if err := mysqlHold(ctx, c, who, true); err != nil {
				return nil, fmt.Errorf("%s has more than the vault gave it, and cannot be locked to take that away: %w", last, err)
			}
		}
		// A connection keeps what it may in the database that it is in.
		for _, who := range all {
			if err := mysqlCut(ctx, c, wrong[who].account); err != nil {
				return nil, err
			}
		}
		for _, who := range all {
			w := wrong[who]
			if err := statement(ctx, c, "REVOKE ALL PRIVILEGES, GRANT OPTION FROM "+who); err != nil {
				return nil, fmt.Errorf("%s has more than the vault gave it (%s), and that cannot be taken away: %w", w.account, brief(w, 1), err)
			}
			for _, r := range kept[who] {
				if err := statement(ctx, c, "GRANT "+strings.Join(r.may, ", ")+" ON "+r.at+" TO "+who); err != nil {
					return nil, fmt.Errorf("%s cannot be given again what it is to have: %w", w.account, err)
				}
			}
		}
	}
	return nil, fmt.Errorf("somebody goes on giving accounts of the vault more than it gave them: %s", last)
}

// mysqlFolds says whether capitals make no difference in the names of databases on this server.
func mysqlFolds(ctx context.Context, c *sql.Conn) (bool, error) {
	var how string
	err := c.QueryRowContext(ctx, "SELECT @@lower_case_table_names").Scan(&how)
	return how != "0", err
}

// mysqlBeyond splits what an account has at one place into what its rights give, and what goes beyond.
func mysqlBeyond(r mysqlRight, rights Values, fold bool) (keep, more []string) {
	if rights["level"] == own && (r.db == r.user || r.db == mysqlPattern(r.user)) {
		if !r.all {
			return nil, nil // for each routine that it makes, the server gives it this; it goes with the rest
		}
		return r.may, nil
	}
	if !r.all || rights["level"] == own || !slices.ContainsFunc(mysqlWhere(r.user, rights), func(name string) bool {
		return r.db == mysqlPattern(name) || fold && strings.EqualFold(r.db, mysqlPattern(name))
	}) {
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
