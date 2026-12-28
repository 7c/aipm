package driver

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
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
		{Name: "user", Title: "Admin user", Required: true, Help: "It needs to create users, to pass on the rights that packages give, to read mysql.user, and PROCESS and SUPER or CONNECTION_ADMIN to cut connections"},
		{Name: "password", Title: "Password", Secret: true, Required: true},
		{Name: "from", Title: "Accounts may connect from", Help: "A host pattern of MySQL, such as 10.0.0.%. Without one they may connect from everywhere"},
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
// run in the name of an account that is gone is not among them: views, triggers, routines, events.
var mysqlGrants = map[string]string{
	"read":   "SELECT, SHOW VIEW",
	"write":  "SELECT, SHOW VIEW, INSERT, UPDATE, DELETE",
	"change": "SELECT, SHOW VIEW, INSERT, UPDATE, DELETE, CREATE, ALTER, DROP, INDEX, REFERENCES",
	own:      "SELECT, INSERT, UPDATE, DELETE, CREATE, ALTER, DROP, INDEX, REFERENCES, CREATE TEMPORARY TABLES, LOCK TABLES, CREATE VIEW, SHOW VIEW, CREATE ROUTINE, ALTER ROUTINE, EXECUTE, TRIGGER, EVENT",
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
	return conn, func() { conn.Close(); db.Close() }, nil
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
	secret, err := password()
	if err != nil {
		return nil, err
	}
	who := "'" + account + "'@'" + from + "'"
	if err := statement(ctx, c, "CREATE USER "+who+" IDENTIFIED BY '"+secret+"' WITH MAX_USER_CONNECTIONS 20"); err != nil {
		return nil, tooOld(err)
	}
	if rights["level"] == own {
		list = []string{account}
		if err := statement(ctx, c, "CREATE DATABASE `"+account+"`"); err != nil {
			return nil, err
		}
	}
	for _, name := range list {
		// In the name of a database, GRANT takes _ and % for wildcards.
		if err := statement(ctx, c, "GRANT "+mysqlGrants[rights["level"]]+" ON `"+strings.ReplaceAll(name, "_", `\_`)+"`.* TO "+who); err != nil {
			return nil, err
		}
	}
	host, port, _ := net.SplitHostPort(t.Address)
	return Values{"host": host, "port": port, "user": account, "password": secret, "database": list[0], "databases": strings.Join(list, ", ")}, nil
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
	if rights["level"] == own {
		if err := statement(ctx, c, "DROP DATABASE IF EXISTS `"+account+"`"); err != nil {
			return err
		}
	}
	for _, host := range hosts {
		if err := statement(ctx, c, "DROP USER IF EXISTS '"+account+"'@'"+host+"'"); err != nil {
			return err
		}
	}
	if err := mysqlCut(ctx, c, account); err != nil {
		return err
	}
	if rights["level"] == own {
		if err := statement(ctx, c, "DROP DATABASE IF EXISTS `"+account+"`"); err != nil { // made again in between
			return err
		}
	}
	if hosts, err = mysqlHostsOf(ctx, c, account); err != nil {
		return err
	}
	if len(hosts) > 0 {
		return fmt.Errorf("the account %s is still there", account)
	}
	return nil
}

// mysqlHostsOf lists the hosts that an account is made for; none when it is not there.
func mysqlHostsOf(ctx context.Context, c *sql.Conn, account string) ([]string, error) {
	return column(ctx, c, `SELECT host FROM mysql.user WHERE user = ?`, account)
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

// mysqlCut cuts every connection of an account and waits until none is left.
func mysqlCut(ctx context.Context, c *sql.Conn, account string) error {
	for try := 0; ; try++ {
		all, err := mysqlConnections(ctx, c)
		ids := all[account]
		if err != nil || len(ids) == 0 {
			return err
		}
		if try == 40 {
			return fmt.Errorf("%d connections of %s do not end", len(ids), account)
		}
		for _, id := range ids {
			if err := statement(ctx, c, "KILL "+strconv.FormatInt(id, 10)); err != nil && !mysqlError(err, 1094) { // it is gone already
				return err
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// mysqlConnections are the numbers of the open connections of each account.
func mysqlConnections(ctx context.Context, c *sql.Conn) (map[string][]int64, error) {
	rows, err := c.QueryContext(ctx, "SHOW PROCESSLIST")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	names, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	if len(names) < 2 || !strings.EqualFold(names[0], "Id") || !strings.EqualFold(names[1], "User") {
		return nil, errors.New("the server lists its connections in an unknown form")
	}
	var id int64
	var user sql.NullString
	into := []any{&id, &user}
	for range names[2:] {
		into = append(into, new(sql.RawBytes))
	}
	out := map[string][]int64{}
	for rows.Next() {
		if err := rows.Scan(into...); err != nil {
			return nil, err
		}
		out[user.String] = append(out[user.String], id)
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
	if _, err := d.list(ctx, c); err != nil {
		return fmt.Errorf("it cannot read which accounts there are (SELECT on mysql.user): %w", err)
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
	out := make([]Account, len(there))
	for i, name := range there {
		out[i] = Account{Name: name, Connections: len(open[name])}
	}
	return out, err
}

func (MySQL) list(ctx context.Context, c *sql.Conn) ([]string, error) {
	return column(ctx, c, `SELECT DISTINCT user FROM mysql.user WHERE LEFT(user, ?) = ? ORDER BY user`, len(Prefix), Prefix)
}
