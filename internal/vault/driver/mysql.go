package driver

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
)

// MySQL makes accounts on MySQL (5.7 and later) and MariaDB (10.2 and later).
type MySQL struct{}

func (MySQL) Kind() string    { return "mysql" }
func (MySQL) Title() string   { return "MySQL or MariaDB" }
func (MySQL) Example() string { return "db1.example.com:3306" }

// LoginFields are those of an account that may make accounts and pass on rights.
func (MySQL) LoginFields() []Field {
	return append([]Field{
		{Name: "user", Title: "Admin user", Required: true, Help: "It needs to create users, to pass on the rights that packages give, to read who may do what (SELECT on mysql.*), and PROCESS and SUPER or CONNECTION_ADMIN to cut connections"},
		{Name: "password", Title: "Password", Secret: true, Required: true},
		{Name: "from", Title: "Accounts may connect from", Help: "A host pattern of MySQL, such as 10.0.0.%. Without one they may connect from everywhere"},
		{Name: "patched", Title: "A known hole of MariaDB", Choices: []Choice{{"yes", "Closed by my distribution, under an older version number"}}, Help: "Only if the vault refuses the server because of its version, and you know better (CVE-2026-97380)"},
	}, encryptionFields()...)
}

// Login checks an admin login before anything is sent anywhere.
func (d MySQL) Login(v Values) (Values, error) {
	out, err := Fill(d.LoginFields(), v)
	if err != nil {
		return nil, err
	}
	if _, err := mysqlHosts(out); err != nil {
		return nil, err
	}
	return out, checkEncryption(out)
}

func (MySQL) Connects(v Values) string { return connects(v) }

var mysqlDatabases = databases{
	levels:  []Choice{{"read", "Read"}, {"write", "Read and write"}, {"change", "Read, write and change tables"}},
	name:    regexp.MustCompile(`^[A-Za-z0-9_$-]{1,64}$`),
	pattern: regexp.MustCompile(`^[A-Za-z0-9_$*-]{1,64}$`),
	system: func(name string) bool {
		return slices.Contains([]string{"mysql", "information_schema", "performance_schema", "sys"}, strings.ToLower(name))
	},
}

// mysqlGrants are the privileges of each level. What would stay behind in a database of others and
// run in the name of an account that is gone is not among them: views, triggers, routines. Events nobody
// gets, not even in a database of its own: they go on by themselves, also while an account is locked.
var mysqlGrants = map[string]string{
	"read":   "SELECT, SHOW VIEW",
	"write":  "SELECT, SHOW VIEW, INSERT, UPDATE, DELETE",
	"change": "SELECT, SHOW VIEW, INSERT, UPDATE, DELETE, CREATE, ALTER, DROP, INDEX, REFERENCES",
	own:      "SELECT, INSERT, UPDATE, DELETE, CREATE, ALTER, DROP, INDEX, REFERENCES, CREATE TEMPORARY TABLES, LOCK TABLES, CREATE VIEW, SHOW VIEW, CREATE ROUTINE, ALTER ROUTINE, EXECUTE, TRIGGER",
}

func (MySQL) RightsFields() []Field  { return mysqlDatabases.rightsFields("") }
func (MySQL) CeilingFields() []Field { return mysqlDatabases.ceilingFields() }

func (MySQL) Rights(v Values) (Values, error)     { return mysqlDatabases.rights(v) }
func (MySQL) Ceiling(v Values) (Values, error)    { return mysqlDatabases.ceiling(v) }
func (MySQL) Within(rights, ceiling Values) error { return mysqlDatabases.within(rights, ceiling) }

func (MySQL) Address(a string) (string, error) {
	return hostPort(a, "3306", "db1.example.com or db1.example.com:3306")
}

func (MySQL) Key([]byte) (Values, string) { return nil, "" }

func (MySQL) NewPassword(login Values) (Values, error) {
	return newPassword(login, "root", "mysql", "mariadb.sys", "mysql.sys", "mysql.session", "mysql.infoschema")
}

var (
	mysqlFrom = regexp.MustCompile(`^[A-Za-z0-9.%_:/-]{1,60}$`)
	accountOf = regexp.MustCompile(`^aipm_[a-z0-9_]{1,27}$`)
)

func (MySQL) Gives(v Values) []string {
	out := []string{}
	switch v["level"] {
	case "read":
		out = append(out, "Read everything in "+where(v))
	case "write":
		out = append(out, "Read, add, change and delete rows in "+where(v))
	case "change":
		out = append(out, "Read, add, change and delete rows, and create, change and delete tables, in "+where(v)+", up to deleting the whole database")
	}
	if v["level"] == own || v["own"] == "yes" {
		out = append(out, ownDatabase)
	}
	return out
}

/* ---- on the server ---- */

// open connects once, after it has seen that the server is the right one. Every statement of an
// operation runs on this connection.
func (MySQL) open(ctx context.Context, t Target) (*sql.Conn, func(), error) {
	c := mysql.NewConfig()
	c.Net, c.Addr, c.User, c.Passwd = "tcp", t.Address, t.Login["user"], t.Login["password"]
	c.Timeout, c.ReadTimeout, c.WriteTimeout = 10*time.Second, 20*time.Second, 20*time.Second
	c.DialFunc = dialBounded
	secure, optional, err := encryption(t)
	if err != nil {
		return nil, nil, err
	}
	if c.TLS = secure; optional {
		c.TLSConfig = "preferred"
	}
	c.InterpolateParams = true
	c.Logger = &mysql.NopLogger{}
	connector, err := mysql.NewConnector(c)
	if err != nil {
		return nil, nil, err
	}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(1)
	conn, err := db.Conn(ctx)
	if err != nil {
		db.Close()
		if errors.Is(err, mysql.ErrNoTLS) {
			err = errNoEncryption
		}
		return nil, nil, err
	}
	done := func() { conn.Close(); db.Close() }
	// The server gives up before the vault does. Else a statement that waits for a lock there would be
	// carried out when nobody expects it any more, and each try would leave one more behind. One can
	// wait for both kinds of locks, one after the other, and the vault waits 20 seconds for an answer.
	for _, limit := range []string{"lock_wait_timeout = 10", "innodb_lock_wait_timeout = 7", "max_statement_time = 18"} {
		if err := statement(ctx, conn, "SET SESSION "+limit); err != nil && !mysqlError(err, 1193) { // the last is one of MariaDB
			done()
			return nil, nil, err
		}
	}
	return conn, done, nil
}

func statement(ctx context.Context, c *sql.Conn, text string) error {
	_, err := c.ExecContext(ctx, text)
	return err
}

func mysqlError(err error, number uint16) bool {
	var e *mysql.MySQLError
	return errors.As(err, &e) && e.Number == number
}

func ours(account string) error {
	if !accountOf.MatchString(account) {
		return fmt.Errorf("%q is not an account of the vault", account)
	}
	return nil
}

const passwordLetters = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"

// password has 28 random characters, and ends with one of each kind for servers that ask for it.
func password() (string, error) {
	out := make([]byte, 0, 32)
	b := make([]byte, 64)
	for len(out) < 28 {
		if _, err := rand.Read(b); err != nil {
			return "", err
		}
		for _, x := range b {
			if most := 256 - 256%len(passwordLetters); int(x) < most && len(out) < 28 {
				out = append(out, passwordLetters[int(x)%len(passwordLetters)])
			}
		}
	}
	return string(out) + "_Aa1", nil
}

func (d MySQL) Create(ctx context.Context, t Target, account string, rights Values, _ time.Time) (Values, error) {
	if err := ours(account); err != nil {
		return nil, err
	}
	rights, err := d.Rights(rights)
	if err != nil {
		return nil, err
	}
	from, err := mysqlHosts(t.Login)
	if err != nil {
		return nil, err
	}
	c, done, err := d.open(ctx, t)
	if err != nil {
		return nil, err
	}
	defer done()
	if err := mysqlUsable(ctx, c, t.Login); err != nil {
		return nil, err
	}
	list, _ := mysqlDatabases.list(rights["databases"], mysqlDatabases.name)
	for _, name := range list {
		var n int
		if err := c.QueryRowContext(ctx, `SELECT COUNT(*) FROM information_schema.schemata WHERE schema_name = ?`, name).Scan(&n); err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, fmt.Errorf("there is no database %s", name)
		}
	}
	if rights["level"] == "change" {
		closed, err := mysqlReadOnly(ctx, c, list)
		if err != nil {
			return nil, err
		}
		if len(closed) > 0 {
			return nil, fmt.Errorf("%s is read-only, and who may change tables there could open it: give less, or open it first", strings.Join(closed, ", "))
		}
	}
	secret, err := password()
	if err != nil {
		return nil, err
	}
	who := "'" + account + "'@'" + from + "'"
	if err := statement(ctx, c, "CREATE USER "+who+" IDENTIFIED BY '"+secret+"' WITH MAX_USER_CONNECTIONS "+mysqlEach); err != nil {
		return nil, tooOld(err)
	}
	if rights["level"] == own {
		list = []string{account}
		if err := statement(ctx, c, "CREATE DATABASE `"+account+"`"); err != nil {
			return nil, err
		}
	}
	if err := mysqlGive(ctx, c, who, account, rights); err != nil {
		return nil, err
	}
	host, port, _ := net.SplitHostPort(t.Address)
	return Values{"host": host, "port": port, "user": account, "password": secret, "database": list[0], "databases": strings.Join(list, ", ")}, nil
}

// mysqlGive gives an account what its rights say.
func mysqlGive(ctx context.Context, c *sql.Conn, who, account string, rights Values) error {
	for _, name := range mysqlWhere(account, rights) {
		if err := statement(ctx, c, "GRANT "+mysqlGrants[rights["level"]]+" ON "+mysqlName(mysqlPattern(name))+".* TO "+who); err != nil {
			return err
		}
	}
	return nil
}

// mysqlUsable refuses a server on which no account can be held to its rights.
func mysqlUsable(ctx context.Context, c *sql.Conn, login Values) error {
	var version string
	if err := c.QueryRowContext(ctx, "SELECT VERSION()").Scan(&version); err != nil {
		return err
	}
	return mariaHole(version, login)
}

// mysqlReadOnly names those of some databases that are read-only, as MySQL has them from 8.0.22 on.
func mysqlReadOnly(ctx context.Context, c *sql.Conn, list []string) ([]string, error) {
	all, err := column(ctx, c, "SELECT schema_name FROM information_schema.schemata_extensions WHERE options LIKE '%READ ONLY=1%'")
	if mysqlError(err, 1109) { // no such table: a server without them
		return nil, nil
	}
	return slices.DeleteFunc(all, func(name string) bool {
		return !slices.ContainsFunc(list, func(one string) bool { return strings.EqualFold(one, name) })
	}), err
}

func mysqlHosts(login Values) (string, error) {
	from := login["from"]
	if from == "" {
		from = "%"
	}
	if !mysqlFrom.MatchString(from) {
		return "", fmt.Errorf("%q is not a host pattern of MySQL", from)
	}
	return from, nil
}

func tooOld(err error) error {
	if mysqlError(err, 1064) {
		return fmt.Errorf("the server does not understand how the vault makes accounts: it has to be MySQL 5.7 or MariaDB 10.2 at least (%w)", err)
	}
	return err
}

// Renew gives the account that is signed in another password.
func (d MySQL) Renew(ctx context.Context, t Target, next Values) error {
	secret, err := passwordOf(next)
	if err != nil {
		return err
	}
	c, done, err := d.open(ctx, t)
	if err != nil {
		return err
	}
	defer done()
	// By its name: MariaDB takes CURRENT_USER() in this statement, says yes and changes nothing.
	var signedIn, is string
	if err := c.QueryRowContext(ctx, "SELECT USER(), CURRENT_USER()").Scan(&signedIn, &is); err != nil {
		return err
	}
	account, err := mysqlAccount(signedIn, is)
	if err != nil {
		return err
	}
	return tooOld(statement(ctx, c, "ALTER USER "+account+" IDENTIFIED BY '"+secret+"'"))
}

// mysqlAccount writes an account that the server names (user@host) the way a statement takes it. Whoever
// signs in as one may act as another: then the password of that other one must not be changed.
func mysqlAccount(signedIn, is string) (string, error) {
	at := strings.LastIndex(is, "@")
	if of := strings.LastIndex(signedIn, "@"); at < 0 || of < 0 || signedIn[:of] != is[:at] {
		return "", fmt.Errorf("the vault signs in as %q and acts there as another account, %q: the password can only be changed by hand", signedIn, is)
	}
	if at < 1 || strings.ContainsAny(is, "'\\") {
		return "", fmt.Errorf("the server calls this account %q, and the vault cannot change the password of such a one", is)
	}
	return "'" + is[:at] + "'@'" + is[at+1:] + "'", nil
}

// End locks the account, cuts its connections, removes it and what it owned, and looks whether
// everything is gone. It can be repeated at any point.
func (d MySQL) End(ctx context.Context, t Target, account string, rights Values) error {
	if err := ours(account); err != nil {
		return err
	}
	c, done, err := d.open(ctx, t)
	if err != nil {
		return err
	}
	defer done()
	hosts, err := mysqlHostsOf(ctx, c, account)
	if err != nil {
		return err
	}
	for _, host := range hosts {
		// So that it cannot come back while the rest is removed. MariaDB before 10.4 cannot lock an
		// account: there it goes first, and what is still connected is cut then.
		err := statement(ctx, c, "ALTER USER '"+account+"'@'"+host+"' ACCOUNT LOCK")
		if mysqlError(err, 1064) {
			err = statement(ctx, c, "DROP USER IF EXISTS '"+account+"'@'"+host+"'")
		}
		if err != nil {
			return err
		}
	}
	if err := mysqlCut(ctx, c, account); err != nil {
		return err
	}
	var stays []string
	if rights["level"] == own {
		if stays, err = mysqlShut(ctx, c, account); err != nil {
			return err
		}
		if err := mysqlDropOwn(ctx, c, account); err != nil {
			return err
		}
	}
	stays = append(stays, mysqlStandIns(ctx, c, account)...)
	for _, host := range hosts {
		if err := mysqlDrop(ctx, c, account, host); err != nil {
			return err
		}
	}
	if err := mysqlCut(ctx, c, account); err != nil {
		return err
	}
	if rights["level"] == own {
		if err := mysqlDropOwn(ctx, c, account); err != nil { // made again in between
			return err
		}
	} else if err := mysqlStrays(ctx, c, mysqlWhere(account, rights)); err != nil {
		return err
	}
	if hosts, err = mysqlHostsOf(ctx, c, account); err != nil {
		return err
	}
	if len(hosts) > 0 {
		return fmt.Errorf("the account %s is still there", account)
	}
	if rights["level"] == "change" {
		closed, err := mysqlReadOnly(ctx, c, mysqlWhere(account, rights))
		if err != nil {
			return err
		}
		for _, name := range closed {
			stays = append(stays, fmt.Sprintf("The database %s is read-only now, and was not when this account was made. If nobody of you wanted that, the account did it, and ALTER DATABASE `%s` READ ONLY = DEFAULT opens it again.", name, name))
		}
	}
	if stays = append(stays, mysqlPrepared(ctx, c)...); len(stays) > 0 {
		return Left(strings.Join(stays, " "))
	}
	return nil
}

// mysqlStandIns takes back that others may act as this account, which it may have allowed them. The name
// that the server writes down for it need not be this one, so it goes by who gave it too.
func mysqlStandIns(ctx context.Context, c *sql.Conn, account string) (stays []string) {
	rows, err := c.QueryContext(ctx, "SELECT User, Host, Proxied_user, Proxied_host FROM mysql.proxies_priv WHERE Proxied_user = ? OR LEFT(Grantor, ?) = ?", account, len(account)+1, account+"@")
	if err != nil {
		return []string{"Its account is gone. Whether others may act in its name (PROXY) could not be read: " + OneLine(err.Error())}
	}
	var all [][]any
	for rows.Next() {
		var user, host, as, from string
		if err = rows.Scan(&user, &host, &as, &from); err != nil {
			break
		}
		all = append(all, []any{as, from, user, host})
	}
	err = errors.Join(err, rows.Err(), rows.Close())
	if err != nil {
		return []string{"Its account is gone. Whether others may act in its name (PROXY) could not be read: " + OneLine(err.Error())}
	}
	for _, one := range all {
		if _, err := c.ExecContext(ctx, "REVOKE PROXY ON ?@? FROM ?@?", one...); err != nil && one[2] != account {
			stays = append(stays, fmt.Sprintf("Its account is gone, but it allowed another one to act as somebody else, and the vault's admin login may not take that back. As root of the server this does: REVOKE PROXY ON '%s'@'%s' FROM '%s'@'%s'.", one...))
		}
	}
	return stays
}

// mysqlDrop removes an account, and what it made elsewhere if that keeps it: newer versions of MySQL do
// not remove an account in whose name something runs, unless the admin login may do more than it needs to.
func mysqlDrop(ctx context.Context, c *sql.Conn, account, host string) error {
	who := mysqlRight{user: account, host: host}.who()
	drop := func() error { return statement(ctx, c, "DROP USER IF EXISTS "+who) }
	err := drop()
	if !mysqlError(err, 4006) {
		return err
	}
	// Whatever that is, it can do nothing any more when the account has no rights.
	if err := statement(ctx, c, "REVOKE ALL PRIVILEGES, GRANT OPTION FROM "+who); err != nil {
		return err
	}
	const from = ` FROM information_schema.`
	rows, err := c.QueryContext(ctx, `SELECT 'VIEW', TABLE_SCHEMA, TABLE_NAME`+from+`VIEWS WHERE DEFINER = ? UNION ALL SELECT 'EVENT', EVENT_SCHEMA, EVENT_NAME`+from+`EVENTS WHERE DEFINER = ?
		UNION ALL SELECT ROUTINE_TYPE, ROUTINE_SCHEMA, ROUTINE_NAME`+from+`ROUTINES WHERE DEFINER = ? UNION ALL SELECT 'TRIGGER', TRIGGER_SCHEMA, TRIGGER_NAME`+from+`TRIGGERS WHERE DEFINER = ?`,
		account+"@"+host, account+"@"+host, account+"@"+host, account+"@"+host)
	if err != nil {
		return err
	}
	var made [][3]string
	for rows.Next() {
		var one [3]string
		if err = rows.Scan(&one[0], &one[1], &one[2]); err != nil {
			break
		}
		made = append(made, one)
	}
	if err = errors.Join(err, rows.Err(), rows.Close()); err != nil {
		return err
	}
	var stay []string
	for _, one := range made {
		if err := statement(ctx, c, "DROP "+one[0]+" IF EXISTS "+mysqlName(one[1])+"."+mysqlName(one[2])); err != nil && len(stay) < 8 {
			stay = append(stay, strings.ToLower(one[0])+" "+one[1]+"."+one[2])
		}
	}
	if err = drop(); !mysqlError(err, 4006) {
		return err
	}
	if len(stay) == 0 {
		stay = []string{"it does not see which. Root of the server finds it in the tables VIEWS, EVENTS, ROUTINES and TRIGGERS of information_schema, by its DEFINER"}
	}
	return fmt.Errorf("it can no longer sign in and may do nothing any more, but the server keeps it while something is there that it made in a database of others, and the vault's admin login may not delete that: %s", strings.Join(stay, ", "))
}

// mysqlShut takes from everybody else what they may do in the own database of an account, and cuts who is
// in there: it goes, and whoever was let in could make it again under its name. It says what could not
// be taken away.
func mysqlShut(ctx context.Context, c *sql.Conn, account string) (stays []string, err error) {
	var all []mysqlRight
	if err := mysqlRights(ctx, c, false, func(r mysqlRight) {
		if r.all && r.user != account && (r.db == account || r.db == mysqlPattern(account)) {
			all = append(all, r)
		}
	}); err != nil {
		return nil, err
	}
	for _, r := range all {
		if _, err := c.ExecContext(ctx, "REVOKE "+strings.Join(r.may, ", ")+" ON "+r.at+" FROM ?@?", r.user, r.host); err != nil {
			stays = append(stays, fmt.Sprintf("Its database is gone, but the account let %s in there, who could make it again under that name, and the vault's admin login may not take that back: %s.", r.who(), OneLine(err.Error())))
		}
	}
	open, err := mysqlConnections(ctx, c)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for _, one := range open {
		if strings.EqualFold(one.db, account) {
			ids = append(ids, one.id)
		}
	}
	// Whoever holds a lock in there without being in it. Not every server says that.
	for _, query := range []string{
		"SELECT DISTINCT t.PROCESSLIST_ID FROM performance_schema.metadata_locks l JOIN performance_schema.threads t ON t.THREAD_ID = l.OWNER_THREAD_ID WHERE l.OBJECT_SCHEMA = ? AND t.PROCESSLIST_ID <> CONNECTION_ID()",
		"SELECT DISTINCT THREAD_ID FROM information_schema.METADATA_LOCK_INFO WHERE TABLE_SCHEMA = ? AND THREAD_ID <> CONNECTION_ID()",
	} {
		holders, _ := column(ctx, c, query, account)
		for _, one := range holders {
			if id, err := strconv.ParseInt(one, 10, 64); err == nil {
				ids = append(ids, id)
			}
		}
	}
	return stays, mysqlKill(ctx, c, ids)
}

// mysqlStrays cuts connections that are in one of some databases although their account may do nothing
// there. A connection keeps what it may in the database that it is in, also when that is taken back: it
// can have come in by what the account that has ended allowed for a moment. Of one whose account may do
// something there nobody can tell.
func mysqlStrays(ctx context.Context, c *sql.Conn, where []string) error {
	all, err := mysqlConnections(ctx, c)
	if err != nil {
		return err
	}
	all = slices.DeleteFunc(all, func(one mysqlConnection) bool {
		return !slices.ContainsFunc(where, func(name string) bool { return strings.EqualFold(name, one.db) })
	})
	if len(all) == 0 {
		return nil
	}
	accounts, err := mysqlAccounts(ctx, c)
	if err != nil {
		return err
	}
	known := map[string]bool{}
	for _, one := range accounts {
		known[one.user] = true
	}
	fine := map[string]bool{} // they have rights on everything, or in the name of another account
	some := "'" + strings.ReplaceAll(mysqlGrants[own], ", ", "', '") + "', 'SUPER'"
	general, err := column(ctx, c, "SELECT DISTINCT GRANTEE FROM information_schema.USER_PRIVILEGES WHERE PRIVILEGE_TYPE IN ("+some+")")
	if err != nil {
		return err
	}
	for _, name := range general {
		user, _ := mysqlGrantee(name)
		fine[user] = true
	}
	// Roles are kept in one of two places, and some are everybody's.
	for _, query := range []string{"SELECT User FROM mysql.proxies_priv WHERE Proxied_user <> User", "SELECT TO_USER FROM mysql.role_edges", "SELECT User FROM mysql.roles_mapping", "SELECT '' FROM DUAL WHERE @@mandatory_roles <> ''"} {
		more, err := column(ctx, c, query)
		if err != nil && !mysqlError(err, 1146) && !mysqlError(err, 1193) {
			return err
		}
		for _, user := range more {
			fine[user] = true
		}
	}
	may := map[string]bool{} // who and where
	at := func(user, db string) string { return user + "\n" + strings.ToLower(db) }
	if err := mysqlRights(ctx, c, false, func(r mysqlRight) {
		for _, name := range where {
			if r.at != "" && mysqlIn(r, []string{name}) {
				may[at(r.user, name)] = true
			}
		}
	}); err != nil {
		return err
	}
	var ids []int64
	for _, one := range all {
		switch {
		case !known[one.user]: // the server itself is at work there
		case fine[one.user], fine[""], may[at(one.user, one.db)]:
		case may[at("", one.db)], may[at("PUBLIC", one.db)]: // what these may, everybody may
		default:
			ids = append(ids, one.id)
		}
	}
	return mysqlKill(ctx, c, ids)
}

func mysqlDropOwn(ctx context.Context, c *sql.Conn, account string) error {
	// A table of somebody else that refers to one in there is no reason to keep it.
	if err := statement(ctx, c, "SET SESSION foreign_key_checks = 0"); err != nil {
		return err
	}
	err := statement(ctx, c, "DROP DATABASE IF EXISTS `"+account+"`")
	if mysqlError(err, 3989) { // it was made read-only
		if err = statement(ctx, c, "ALTER DATABASE `"+account+"` READ ONLY = DEFAULT"); err == nil {
			err = statement(ctx, c, "DROP DATABASE IF EXISTS `"+account+"`")
		}
	}
	if mysqlError(err, 1205) || mysqlError(err, 1969) {
		by := "a transaction that it has prepared (XA RECOVER lists them, and XA ROLLBACK ends one)"
		open, _ := column(ctx, c, `SELECT CONCAT(p.USER, ' (KILL ', p.ID, ')') FROM information_schema.INNODB_TRX t JOIN information_schema.PROCESSLIST p ON p.ID = t.trx_mysql_thread_id
			WHERE p.ID <> CONNECTION_ID() ORDER BY t.trx_started LIMIT 5`)
		if len(open) > 0 {
			by += ", or one that is open there now, such as of " + strings.Join(open, ", ")
		}
		return fmt.Errorf("it can no longer sign in, but its database is locked, perhaps by %s: %w", by, err)
	}
	return err
}

// mysqlPrepared looks for transactions that were prepared (XA PREPARE) and go on without the account
// that began them, with their locks. The server does not say whose they are, so the vault ends none.
// Those of a program that is at work are over in a moment.
func mysqlPrepared(ctx context.Context, c *sql.Conn) []string {
	list := func() (map[string]bool, error) {
		rows, err := c.QueryContext(ctx, "XA RECOVER")
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := map[string]bool{}
		for rows.Next() {
			var format, global, branch int64
			var id string
			if err := rows.Scan(&format, &global, &branch, &id); err != nil {
				return nil, err
			}
			out[fmt.Sprintf("%q", id)] = true
		}
		return out, rows.Err()
	}
	before, err := list()
	if err != nil || len(before) == 0 {
		return nil // an admin login need not have the right to see them
	}
	select {
	case <-ctx.Done():
		return nil
	case <-time.After(2 * time.Second):
	}
	after, err := list()
	if err != nil {
		return nil
	}
	maps.DeleteFunc(after, func(id string, _ bool) bool { return !before[id] })
	if len(after) == 0 {
		return nil
	}
	names := slices.Sorted(maps.Keys(after))
	if len(names) > 5 {
		names = append(names[:5], "…")
	}
	return []string{fmt.Sprintf("Its account is gone, but transactions that somebody prepared are still open at this server and hold their locks: %s. The server does not say whose they are. XA RECOVER lists them, and XA ROLLBACK ends one.", strings.Join(names, ", "))}
}

// mysqlHostsOf lists the hosts that an account is made for; none when it is not there.
func mysqlHostsOf(ctx context.Context, c *sql.Conn, account string) (hosts []string, err error) {
	all, err := mysqlAccounts(ctx, c)
	for _, one := range all {
		if one.user == account {
			hosts = append(hosts, one.host)
		}
	}
	return hosts, err
}

func column(ctx context.Context, c *sql.Conn, query string, args ...any) ([]string, error) {
	rows, err := c.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// mysqlCut cuts every connection that an account has now, and waits until these have ended. When it is
// locked, nobody comes in after that. But what it has the server do at certain times (events) goes on
// being a connection in its name each time, until the account is gone or may do nothing any more.
func mysqlCut(ctx context.Context, c *sql.Conn, account string) error {
	var now map[int64]bool
	for try := 0; ; try++ {
		all, err := mysqlConnections(ctx, c)
		if now == nil {
			now = map[int64]bool{}
			for _, one := range all {
				now[one.id] = one.user == account
			}
		}
		var ids []int64
		for _, one := range all {
			if now[one.id] && one.user == account {
				ids = append(ids, one.id)
			}
		}
		if err != nil || len(ids) == 0 {
			return err
		}
		if try == 40 {
			return fmt.Errorf("%d connections of %s do not end", len(ids), account)
		}
		if err := mysqlKill(ctx, c, ids); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func mysqlKill(ctx context.Context, c *sql.Conn, ids []int64) error {
	for _, id := range ids {
		if err := statement(ctx, c, "KILL "+strconv.FormatInt(id, 10)); err != nil && !mysqlError(err, 1094) { // it is gone already
			return err
		}
	}
	return nil
}

// mysqlConnection is one that is open: its number, whose it is, and the database that it is in.
type mysqlConnection struct {
	id       int64
	user, db string
}

func mysqlConnections(ctx context.Context, c *sql.Conn) ([]mysqlConnection, error) {
	rows, err := c.QueryContext(ctx, "SHOW PROCESSLIST")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	names, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	if len(names) < 4 || !strings.EqualFold(names[0], "Id") || !strings.EqualFold(names[1], "User") || !strings.EqualFold(names[3], "db") {
		return nil, errors.New("the server lists its connections in an unknown form")
	}
	var id int64
	var user, db sql.NullString
	into := []any{&id, &user, new(sql.RawBytes), &db}
	for range names[4:] {
		into = append(into, new(sql.RawBytes))
	}
	var out []mysqlConnection
	for rows.Next() {
		if err := rows.Scan(into...); err != nil {
			return nil, err
		}
		out = append(out, mysqlConnection{id, user.String, db.String})
	}
	return out, rows.Err()
}

// Check looks for everything that Create and End need: an account that could be made but not ended
// would be worse than none.
func (d MySQL) Check(ctx context.Context, t Target) error {
	from, err := mysqlHosts(t.Login)
	if err != nil {
		return err
	}
	c, done, err := d.open(ctx, t)
	if err != nil {
		return err
	}
	defer done()
	if err := mysqlUsable(ctx, c, t.Login); err != nil {
		return err
	}
	if _, err := d.list(ctx, c); err != nil {
		return fmt.Errorf("it cannot read which accounts there are (SELECT on mysql.*): %w", err)
	}
	if err := mysqlRights(ctx, c, true, func(mysqlRight) {}); err != nil {
		return fmt.Errorf("it cannot read who may do what (SELECT on mysql.*): %w", err)
	}
	grants, err := column(ctx, c, "SHOW GRANTS")
	if err != nil {
		return err
	}
	may := func(privileges ...string) bool {
		return slices.ContainsFunc(grants, func(line string) bool {
			list, _, ok := strings.Cut(strings.TrimPrefix(line, "GRANT "), " ON *.* TO ")
			return ok && slices.ContainsFunc(strings.Split(list, ","), func(p string) bool {
				return slices.Contains(append(privileges, "ALL PRIVILEGES"), strings.TrimSpace(p))
			})
		})
	}
	if !may("PROCESS") {
		return errors.New("it cannot see the connections of other accounts (PROCESS), so it could not cut them")
	}
	if !may("SUPER", "CONNECTION_ADMIN", "CONNECTION ADMIN") {
		return errors.New("it cannot cut the connections of other accounts (SUPER or CONNECTION_ADMIN)")
	}
	secret, err := password()
	if err != nil {
		return err
	}
	trial := Prefix + "check_" + strings.ToLower(secret[:12])
	who := "'" + trial + "'@'" + from + "'"
	if err := statement(ctx, c, "CREATE USER "+who+" IDENTIFIED BY '"+secret+"' WITH MAX_USER_CONNECTIONS 1"); err != nil {
		return fmt.Errorf("it cannot make an account: %w", tooOld(err))
	}
	if err := statement(ctx, c, "DROP USER "+who); err != nil {
		return fmt.Errorf("it cannot remove the account %s that it made to try: %w", trial, err)
	}
	return nil
}

func (d MySQL) List(ctx context.Context, t Target) ([]Account, error) {
	c, done, err := d.open(ctx, t)
	if err != nil {
		return nil, err
	}
	defer done()
	there, err := d.list(ctx, c)
	if err != nil {
		return nil, err
	}
	open, err := mysqlConnections(ctx, c)
	of := map[string]int{}
	for _, one := range open {
		of[one.user]++
	}
	out := make([]Account, len(there))
	for i, name := range there {
		out[i] = Account{Name: name, Connections: of[name]}
	}
	return out, err
}

func (MySQL) list(ctx context.Context, c *sql.Conn) ([]string, error) {
	all, err := mysqlAccounts(ctx, c)
	var out []string
	for _, one := range all {
		if strings.HasPrefix(one.user, Prefix) {
			out = append(out, one.user)
		}
	}
	slices.Sort(out)
	return slices.Compact(out), err
}
