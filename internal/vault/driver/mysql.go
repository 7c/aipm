package driver

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
)

// MySQL makes accounts on MySQL (5.7 and later) and MariaDB (10.2 and later).
type MySQL struct{}

func (MySQL) Kind() string  { return "mysql" }
func (MySQL) Title() string { return "MySQL or MariaDB" }

// LoginFields are those of an account that may make accounts and pass on rights.
func (MySQL) LoginFields() []Field {
	return []Field{
		{Name: "user", Title: "Admin user", Required: true, Help: "It needs to create users, to pass on the rights that packages give, to read mysql.user, and PROCESS and SUPER or CONNECTION_ADMIN to cut connections"},
		{Name: "password", Title: "Password", Secret: true, Required: true},
		{Name: "from", Title: "Accounts may connect from", Help: "A host pattern of MySQL, such as 10.0.0.%. Without one they may connect from everywhere"},
		{Name: "tls", Title: "Encryption", Choices: []Choice{{mysqlChecked, "Encrypted, and the server's certificate is checked"}, {mysqlUnchecked, "Not checked: only on one machine or inside a VPN"}},
			Help: "Without a choice the certificate is checked, since whoever answers in the server's place would get the admin login"},
		{Name: "certificate", Title: "Certificate of the server", Long: true,
			Help: "Its SHA-256 fingerprint, or the certificate itself, or that of the authority that signed it. Leave it empty when a public authority did"},
	}
}

// The levels, from little to much. The last ones include the first ones.
var mysqlLevels = []Choice{{"read", "Read"}, {"write", "Read and write"}, {"change", "Read, write and change tables"}}

const mysqlOwn = "own"

// mysqlGrants are the privileges of each level. What would stay behind in a database of others and
// run in the name of an account that is gone is not among them: views, triggers, routines, events.
var mysqlGrants = map[string]string{
	"read":   "SELECT, SHOW VIEW",
	"write":  "SELECT, SHOW VIEW, INSERT, UPDATE, DELETE",
	"change": "SELECT, SHOW VIEW, INSERT, UPDATE, DELETE, CREATE, ALTER, DROP, INDEX, REFERENCES",
	mysqlOwn: "SELECT, INSERT, UPDATE, DELETE, CREATE, ALTER, DROP, INDEX, REFERENCES, CREATE TEMPORARY TABLES, LOCK TABLES, CREATE VIEW, SHOW VIEW, CREATE ROUTINE, ALTER ROUTINE, EXECUTE, TRIGGER, EVENT",
}

func (MySQL) RightsFields() []Field {
	return []Field{
		{Name: "level", Title: "What it may do", Required: true, Choices: append(slices.Clone(mysqlLevels), Choice{mysqlOwn, "Everything, in a new database of its own"})},
		{Name: "databases", Title: "Databases", Help: "Their names, with commas in between. Leave it empty for a database of its own"},
	}
}

func (MySQL) CeilingFields() []Field {
	return []Field{
		{Name: "level", Title: "The most a package may give", Choices: mysqlLevels},
		{Name: "databases", Title: "In these databases", Help: "Names with commas in between; * stands for any characters, such as shop_*"},
		{Name: "own", Title: "New databases of their own", Choices: []Choice{{"yes", "Allowed"}, {"no", "Not allowed"}}},
	}
}

var mysqlHost = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._-]{0,251}[A-Za-z0-9])?$`)

func (MySQL) Address(a string) (string, error) {
	a = strings.TrimSpace(a)
	// It is not repeated: who pastes a whole connection string pastes a password.
	wrong := errors.New("this is not an address: write it as db1.example.com or db1.example.com:3306, without a user or a password")
	host, port := a, "3306"
	if ip, err := netip.ParseAddr(a); err == nil && ip.Zone() == "" {
		return net.JoinHostPort(ip.String(), port), nil
	}
	if strings.Contains(a, ":") {
		var err error
		if host, port, err = net.SplitHostPort(a); err != nil {
			return "", wrong
		}
	}
	if ip, err := netip.ParseAddr(host); (err != nil || ip.Zone() != "") && !mysqlHost.MatchString(host) {
		return "", wrong
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return "", wrong
	}
	return net.JoinHostPort(host, port), nil
}

var (
	mysqlDatabase = regexp.MustCompile(`^[A-Za-z0-9_$-]{1,64}$`)
	mysqlPattern  = regexp.MustCompile(`^[A-Za-z0-9_$*-]{1,64}$`)
	mysqlFrom     = regexp.MustCompile(`^[A-Za-z0-9.%_:/-]{1,60}$`)
	mysqlAccount  = regexp.MustCompile(`^aipm_[a-z0-9_]{1,27}$`)
)

// systemDatabase says whether a database holds what every right rests on, or is the own one of an account.
func systemDatabase(name string) bool {
	name = strings.ToLower(name)
	return slices.Contains([]string{"mysql", "information_schema", "performance_schema", "sys"}, name) || strings.HasPrefix(name, Prefix)
}

func names(list string, allowed *regexp.Regexp) ([]string, error) {
	var out []string
	for _, name := range strings.Split(list, ",") {
		name = strings.TrimSpace(name)
		if name == "" || slices.Contains(out, name) {
			continue
		}
		if !allowed.MatchString(name) {
			return nil, fmt.Errorf("%q is not the name of a database", name)
		}
		if systemDatabase(name) {
			return nil, fmt.Errorf("%s is never given: it belongs to the server or to one account", name)
		}
		out = append(out, name)
	}
	return out, nil
}

func (d MySQL) Rights(v Values) (Values, error) {
	out, err := Fill(d.RightsFields(), v)
	if err != nil {
		return nil, err
	}
	list, err := names(out["databases"], mysqlDatabase)
	switch {
	case err != nil:
		return nil, err
	case out["level"] == mysqlOwn && len(list) > 0:
		return nil, errors.New("a database of its own is new: name no other databases with it")
	case out["level"] != mysqlOwn && len(list) == 0:
		return nil, errors.New("Databases is missing")
	}
	if len(list) > 0 {
		out["databases"] = strings.Join(list, ", ")
	}
	return out, nil
}

func (d MySQL) Ceiling(v Values) (Values, error) {
	out, err := Fill(d.CeilingFields(), v)
	if err != nil {
		return nil, err
	}
	list, err := names(out["databases"], mysqlPattern)
	switch {
	case err != nil:
		return nil, err
	case out["level"] == "" && len(list) > 0:
		return nil, errors.New("say what a package may give at most in these databases")
	case out["level"] != "" && len(list) == 0:
		return nil, errors.New("say in which databases")
	case out["level"] == "" && out["own"] != "yes":
		return nil, errors.New("this would allow nothing: name databases, or allow new ones")
	}
	if len(list) > 0 {
		out["databases"] = strings.Join(list, ", ")
	}
	return out, nil
}

func mysqlRank(level string) int {
	return slices.IndexFunc(mysqlLevels, func(c Choice) bool { return c.Value == level })
}

func (MySQL) Within(rights, ceiling Values) error {
	if rights["level"] == mysqlOwn {
		if ceiling["own"] != "yes" {
			return errors.New("new databases of their own are not allowed here")
		}
		return nil
	}
	most := mysqlRank(ceiling["level"])
	if most < 0 {
		return errors.New("only new databases of their own are allowed here")
	}
	if rank := mysqlRank(rights["level"]); rank < 0 || rank > most {
		return fmt.Errorf("%q is more than %q", rights["level"], ceiling["level"])
	}
	allowed, err := names(ceiling["databases"], mysqlPattern)
	if err != nil {
		return err
	}
	list, err := names(rights["databases"], mysqlDatabase)
	if err != nil {
		return err
	}
	for _, name := range list {
		if !slices.ContainsFunc(allowed, func(pattern string) bool { return matches(pattern, name) }) {
			return fmt.Errorf("the database %s is not among those allowed", name)
		}
	}
	return nil
}

// matches compares a name with a pattern in which * stands for any characters.
func matches(pattern, name string) bool {
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == name
	}
	if !strings.HasPrefix(name, parts[0]) {
		return false
	}
	name = name[len(parts[0]):]
	last := parts[len(parts)-1]
	for _, part := range parts[1 : len(parts)-1] {
		i := strings.Index(name, part)
		if i < 0 {
			return false
		}
		name = name[i+len(part):]
	}
	return strings.HasSuffix(name, last)
}

func (MySQL) Gives(v Values) []string {
	out := []string{}
	if list := strings.Split(v["databases"], ", "); mysqlRank(v["level"]) >= 0 {
		where := strings.Join(list, ", ")
		if n := len(list); n > 1 {
			where = strings.Join(list[:n-1], ", ") + " and " + list[n-1]
		}
		if where == "*" {
			where = "every database"
		}
		switch v["level"] {
		case "read":
			out = append(out, "Read everything in "+where)
		case "write":
			out = append(out, "Read, add, change and delete rows in "+where)
		case "change":
			out = append(out, "Read, add, change and delete rows, and create, change and delete tables, in "+where+", up to deleting the whole database")
		}
	}
	if v["level"] == mysqlOwn || v["own"] == "yes" {
		out = append(out, "A new, empty database of its own. It is deleted with everything in it when the access ends")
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
	if t.Login["tls"] == mysqlUnchecked {
		c.TLSConfig = "preferred"
	} else { // and whatever else is written there
		k, err := knownCertificate(t.Login["certificate"])
		if err != nil {
			return nil, nil, err
		}
		host, _, err := net.SplitHostPort(t.Address)
		if err != nil {
			return nil, nil, err
		}
		c.TLS = k.config(host)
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
			err = errors.New("the server offers no encryption, so nobody can tell whether it is the right one: switch TLS on there. Only if it is on the vault's machine or inside a VPN, choose that its certificate is not checked")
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
	if !mysqlAccount.MatchString(account) {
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

func (d MySQL) Create(ctx context.Context, t Target, account string, rights Values) (Values, error) {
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
	list, _ := names(rights["databases"], mysqlDatabase)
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
	if rights["level"] == mysqlOwn {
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
	if rights["level"] == mysqlOwn {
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
	if rights["level"] == mysqlOwn {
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
		ids, err := mysqlConnections(ctx, c, account)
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

func mysqlConnections(ctx context.Context, c *sql.Conn, account string) ([]int64, error) {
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
	var out []int64
	for rows.Next() {
		if err := rows.Scan(into...); err != nil {
			return nil, err
		}
		if user.String == account {
			out = append(out, id)
		}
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

func (d MySQL) List(ctx context.Context, t Target) ([]string, error) {
	c, done, err := d.open(ctx, t)
	if err != nil {
		return nil, err
	}
	defer done()
	return d.list(ctx, c)
}

func (MySQL) list(ctx context.Context, c *sql.Conn) ([]string, error) {
	return column(ctx, c, `SELECT DISTINCT user FROM mysql.user WHERE LEFT(user, ?) = ? ORDER BY user`, len(Prefix), Prefix)
}
