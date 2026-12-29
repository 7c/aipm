package driver

import (
	"context"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"maps"
	mathrand "math/rand/v2"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgproto3"
)

// PostgreSQL makes accounts on PostgreSQL 14 and later.
type PostgreSQL struct{}

func (PostgreSQL) Kind() string    { return "postgresql" }
func (PostgreSQL) Title() string   { return "PostgreSQL" }
func (PostgreSQL) Example() string { return "pg1.example.com:5432" }

// LoginFields are those of a role that may make others and pass on rights.
func (PostgreSQL) LoginFields() []Field {
	return append([]Field{
		{Name: "user", Title: "Admin user", Required: true, Help: "A superuser, or one with CREATEROLE that owns what packages give. For new databases also with CREATEDB, and a member of pg_signal_backend"},
		{Name: "password", Title: "Password", Secret: true, Required: true},
		{Name: "database", Title: "Database to sign in to", Help: "Without one it is postgres, which every server has at first"},
	}, encryptionFields()...)
}

func (d PostgreSQL) Login(v Values) (Values, error) {
	out, err := Fill(d.LoginFields(), v)
	if err != nil {
		return nil, err
	}
	return out, checkEncryption(out)
}

func (PostgreSQL) Connects(v Values) string { return connects(v) }

// There is no level for changing tables of others: there, only the owner of a table may, and whoever
// becomes an owner may do everything with it, also what goes on when the account is gone.
var pgDatabases = databases{
	levels:  []Choice{{"read", "Read"}, {"write", "Read and write"}},
	name:    regexp.MustCompile(`^[A-Za-z0-9_$.-]{1,63}$`),
	pattern: regexp.MustCompile(`^[A-Za-z0-9_$.*-]{1,63}$`),
	system: func(name string) bool {
		return slices.Contains([]string{"template0", "template1"}, strings.ToLower(name))
	},
}

func (PostgreSQL) RightsFields() []Field {
	return pgDatabases.rightsFields("What is made in them later is not included")
}
func (PostgreSQL) CeilingFields() []Field               { return pgDatabases.ceilingFields() }
func (PostgreSQL) Rights(v Values) (Values, error)      { return pgDatabases.rights(v) }
func (PostgreSQL) Ceiling(v Values) (Values, error)     { return pgDatabases.ceiling(v) }
func (PostgreSQL) Within(rights, ceiling Values) error  { return pgDatabases.within(rights, ceiling) }
func (PostgreSQL) Key([]byte) (login Values, in string) { return nil, "" }

func (PostgreSQL) NewPassword(login Values) (Values, error) { return newPassword(login, "postgres") }

func (PostgreSQL) Address(a string) (string, error) {
	return hostPort(a, "5432", "pg1.example.com or pg1.example.com:5432")
}

func (PostgreSQL) Gives(v Values) []string {
	out := []string{}
	has := " has"
	if strings.Contains(v["databases"], ",") {
		has = " have"
	}
	switch v["level"] {
	case "read":
		out = append(out, "Read every table that "+where(v)+has+" when the access begins")
	case "write":
		out = append(out, "Read, add, change and delete rows in every table that "+where(v)+has+" when the access begins")
	}
	if v["level"] == own || v["own"] == "yes" {
		out = append(out, ownDatabase)
	}
	// Nobody can take this from a single account: it is given to PUBLIC.
	return append(out, "What this server lets every account do, such as seeing the names of other databases and of what is in them")
}

/* ---- on the server ---- */

// pgWaits is how long a statement waits for a lock, in milliseconds. At the end of an account it is less:
// that has many steps, and none may take the time of the next.
const pgWaits, pgWaitsLess = "15000", "3000"

// pgMostMessage is how long one message of a server may be. Its length comes first, and whoever
// answers can say that it is two gigabytes.
const pgMostMessage = 16 << 20

type pgSession struct{ c *pgconn.PgConn }

func (s pgSession) close() {
	ctx, stop := context.WithTimeout(context.Background(), 2*time.Second)
	defer stop()
	_ = s.c.Close(ctx)
}

// open connects to one database, after it has seen that the server is the right one.
func (PostgreSQL) open(ctx context.Context, t Target, database string) (pgSession, error) {
	var none pgSession
	c, err := pgconn.ParseConfig("host=localhost sslmode=disable")
	if err != nil {
		return none, errors.New("the settings for PostgreSQL in the vault's environment are not usable (PGSERVICE and others)")
	}
	host, port, err := net.SplitHostPort(t.Address)
	if err != nil {
		return none, err
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return none, err
	}
	secure, optional, err := encryption(t)
	if err != nil {
		return none, err
	}
	if optional { // encrypted if it can be, and else not
		secure = &tls.Config{InsecureSkipVerify: true}
	}
	// Whatever the environment of the vault says does not count.
	c.Host, c.Port, c.User, c.Password, c.Database, c.TLSConfig = host, uint16(n), t.Login["user"], t.Login["password"], database, secure
	c.Fallbacks, c.ValidateConnect, c.AfterConnect, c.SSLNegotiation, c.ConnectTimeout = nil, nil, nil, "", 10*time.Second
	if optional {
		c.Fallbacks = []*pgconn.FallbackConfig{{Host: host, Port: uint16(n)}}
	}
	c.DialFunc = dialBounded
	c.BuildFrontend = func(r io.Reader, w io.Writer) *pgproto3.Frontend {
		f := pgproto3.NewFrontend(r, w)
		f.SetMaxBodyLen(pgMostMessage)
		return f
	}
	c.RuntimeParams = map[string]string{
		"application_name": "aipm vault",
		// In a database in which others may make things, one of theirs could stand in for one of the server's.
		"search_path":                 "pg_catalog",
		"standard_conforming_strings": "on", "client_encoding": "UTF8", "default_transaction_read_only": "off",
		"lock_timeout": pgWaits, "statement_timeout": "60000",
		// One session waits while another one is at work in another database.
		"idle_session_timeout": "0", "idle_in_transaction_session_timeout": "0",
		// While its standby is away, a server that waits for it would show what was done here only when
		// it is back, and that can be long after the vault has looked.
		"synchronous_commit": "local",
	}
	conn, err := pgconn.ConnectConfig(ctx, c)
	if err != nil {
		return none, pgConnectError(ctx, err)
	}
	return pgSession{conn}, nil
}

// raw connects as open does, and has the server say everything as it is, and take it so. Names can come from
// databases that write them differently, and then the server would refuse to say them, or not know them again.
func (d PostgreSQL) raw(ctx context.Context, t Target, database string) (pgSession, error) {
	s, err := d.open(ctx, t, database)
	if err != nil {
		return s, err
	}
	if err := s.do(ctx, "SET client_encoding = SQL_ASCII", "SET lock_timeout = "+pgWaitsLess); err != nil {
		s.close()
		return s, err
	}
	return s, nil
}

func pgConnectError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var connecting *pgconn.ConnectError
	switch said := pgText(err); {
	case strings.Contains(err.Error(), "server refused TLS connection"):
		return errNoEncryption
	case strings.Contains(said, "unsupported startup parameter"):
		return fmt.Errorf("something in front of PostgreSQL answers, such as PgBouncer: give the address of the server itself (%s)", said)
	case said != "":
		return errors.New(said)
	case errors.As(err, &connecting) && connecting.Unwrap() != nil:
		return errors.New(OneLine(connecting.Unwrap().Error()))
	}
	return err
}

// pgText is what the server itself says about an error; nothing when it is not from there.
func pgText(err error) string {
	var e *pgconn.PgError
	if !errors.As(err, &e) {
		return ""
	}
	if e.Detail != "" {
		return OneLine(e.Message + ": " + e.Detail)
	}
	return OneLine(e.Message)
}

func pgError(err error) error {
	if said := pgText(err); said != "" {
		return fmt.Errorf("%s%w", said, pgSaid{err})
	}
	return err
}

// pgSaid keeps the error that a text was made of, without repeating it.
type pgSaid struct{ error }

func (pgSaid) Error() string   { return "" }
func (e pgSaid) Unwrap() error { return e.error }

// do runs statements, all of them or none.
func (s pgSession) do(ctx context.Context, statements ...string) error {
	for try := 0; ; try++ {
		_, err := s.c.Exec(ctx, strings.Join(statements, ";\n")).ReadAll()
		var e *pgconn.PgError
		// Two that change the rights on the same thing at once: one of them has to come again.
		if try == 5 || !errors.As(err, &e) || !pgAtOnce(e) {
			return pgError(err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// rows asks one question.
func (s pgSession) rows(ctx context.Context, columns int, question string, args ...string) ([][]string, error) {
	values := make([][]byte, len(args))
	for i, a := range args {
		values[i] = []byte(a)
	}
	result := s.c.ExecParams(ctx, question, values, nil, nil, nil).Read()
	if result.Err != nil {
		return nil, pgError(result.Err)
	}
	out := make([][]string, len(result.Rows))
	for i, row := range result.Rows {
		if len(row) != columns {
			return nil, errors.New("the server answered with something else than it was asked for")
		}
		for _, v := range row {
			out[i] = append(out[i], string(v))
		}
	}
	return out, nil
}

func (s pgSession) column(ctx context.Context, question string, args ...string) ([]string, error) {
	rows, err := s.rows(ctx, 1, question, args...)
	out := make([]string, len(rows))
	for i := range rows {
		out[i] = rows[i][0]
	}
	return out, err
}

// one is a single value; nothing when there is none.
func (s pgSession) one(ctx context.Context, question string, args ...string) (string, error) {
	all, err := s.column(ctx, question, args...)
	if err != nil || len(all) == 0 {
		return "", err
	}
	return all[0], nil
}

func pgName(name string) string  { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }
func pgValue(text string) string { return `'` + strings.ReplaceAll(text, `'`, `''`) + `'` }

func (PostgreSQL) main(t Target) string {
	if d := t.Login["database"]; d != "" {
		return d
	}
	return "postgres"
}

// scramSecret is what a server keeps to check a password with. The password cannot be told from it,
// so it is no harm when the statement that sets it is written into a log.
func scramSecret(password string, salt []byte) (string, error) {
	const rounds = 4096
	salted, err := pbkdf2.Key(sha256.New, password, salt, rounds, sha256.Size)
	if err != nil {
		return "", err
	}
	mac := func(text string) []byte {
		h := hmac.New(sha256.New, salted)
		h.Write([]byte(text))
		return h.Sum(nil)
	}
	stored := sha256.Sum256(mac("Client Key"))
	b64 := base64.StdEncoding.EncodeToString
	return fmt.Sprintf("SCRAM-SHA-256$%d:%s$%s:%s", rounds, b64(salt), b64(stored[:]), b64(mac("Server Key"))), nil
}

// pgMake are the statements that make an account, with the vault's admin as a member of it: without
// that, only a superuser could cut its connections and remove it.
func pgMake(ctx context.Context, s pgSession, account, options string) ([]string, error) {
	super, err := s.one(ctx, `SELECT rolsuper::text FROM pg_roles WHERE rolname = current_user`)
	if err != nil {
		return nil, err
	}
	make := []string{"CREATE ROLE " + pgName(account) + " NOSUPERUSER NOCREATEDB NOCREATEROLE " + options}
	if super != "true" {
		make = append(make, "GRANT "+pgName(account)+" TO CURRENT_USER")
	}
	return make, nil
}

// Renew gives the role that is signed in another password. The server is told only what it checks it with.
func (d PostgreSQL) Renew(ctx context.Context, t Target, next Values) error {
	secret, err := passwordOf(next)
	if err != nil {
		return err
	}
	hashed, err := newScramSecret(secret)
	if err != nil {
		return err
	}
	s, err := d.open(ctx, t, d.main(t))
	if err != nil {
		return err
	}
	defer s.close()
	// ALTER ROLE … SET role makes a role act as another one, whose password must not be changed.
	other, err := s.one(ctx, `SELECT current_user WHERE current_user <> session_user`)
	if err != nil {
		return err
	}
	if other != "" {
		return fmt.Errorf("the vault signs in as %s and acts there as another role, %s: the password can only be changed by hand", t.Login["user"], other)
	}
	return s.do(ctx, "ALTER ROLE SESSION_USER PASSWORD "+pgValue(hashed))
}

func newScramSecret(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	return scramSecret(password, salt)
}

func (d PostgreSQL) Create(ctx context.Context, t Target, account string, rights Values, until time.Time) (Values, error) {
	if err := ours(account); err != nil {
		return nil, err
	}
	rights, err := d.Rights(rights)
	if err != nil {
		return nil, err
	}
	s, err := d.open(ctx, t, d.main(t))
	if err != nil {
		return nil, err
	}
	defer s.close()
	list, _ := pgDatabases.list(rights["databases"], pgDatabases.name)
	for _, name := range list {
		there, err := s.one(ctx, `SELECT 'yes' FROM pg_database WHERE datname = $1::text AND datallowconn AND NOT datistemplate`, name)
		if err != nil {
			return nil, err
		}
		if there == "" {
			return nil, fmt.Errorf("there is no database %s", name)
		}
	}
	if rights["level"] == own {
		// Whoever the account lets into its database would keep that from being deleted.
		if may, err := s.one(ctx, `SELECT 'yes' FROM pg_roles WHERE rolname = current_user AND (rolsuper OR pg_has_role('pg_signal_backend', 'USAGE'))`); err != nil {
			return nil, err
		} else if may == "" {
			return nil, errors.New("the admin user could not delete a new database again while somebody else is in there: it has to be a superuser, or a member of pg_signal_backend")
		}
	}
	secret, err := password()
	if err != nil {
		return nil, err
	}
	hashed, err := newScramSecret(secret)
	if err != nil {
		return nil, err
	}
	// The server itself lets nobody in with it after its time, also when the vault cannot be there.
	statements, err := pgMake(ctx, s, account, "LOGIN CONNECTION LIMIT 20 PASSWORD "+pgValue(hashed)+" VALID UNTIL "+pgValue(until.UTC().Format("2006-01-02 15:04:05")+"+00"))
	if err != nil {
		return nil, err
	}
	for _, name := range list {
		statements = append(statements, "GRANT CONNECT ON DATABASE "+pgName(name)+" TO "+pgName(account))
	}
	if err := s.do(ctx, statements...); err != nil {
		return nil, err
	}
	if rights["level"] == own {
		list = []string{account}
		if err := s.do(ctx, "CREATE DATABASE "+pgName(account)+" TEMPLATE template0"); err != nil {
			return nil, err
		}
		if err := s.do(ctx, "REVOKE ALL ON DATABASE "+pgName(account)+" FROM PUBLIC", "GRANT CONNECT, CREATE, TEMPORARY ON DATABASE "+pgName(account)+" TO "+pgName(account)); err != nil {
			return nil, err
		}
		if err := d.giveOwn(ctx, t, account); err != nil {
			return nil, err
		}
	} else {
		for _, name := range list {
			if err := d.give(ctx, t, name, account, rights["level"]); err != nil {
				return nil, fmt.Errorf("in %s: %w", name, err)
			}
		}
	}
	host, port, _ := net.SplitHostPort(t.Address)
	mode := "require"
	if t.Login["tls"] == unchecked {
		mode = "prefer"
	}
	address := url.URL{Scheme: "postgresql", User: url.UserPassword(account, secret), Host: t.Address, Path: "/" + list[0], RawQuery: "sslmode=" + mode}
	return Values{"host": host, "port": port, "user": account, "password": secret, "database": list[0], "databases": strings.Join(list, ", "), "url": address.String()}, nil
}

// pgOthers are the schemas that are neither the server's own nor of an extension, and pgTables what is
// in them. The tables of an extension can do more than keep something: whoever writes into those of a
// planner of jobs has them run in the name of somebody else.
const (
	pgOthers = `nspname <> 'information_schema' AND nspname !~ '^pg_' AND NOT EXISTS (SELECT 1 FROM pg_depend WHERE classid = 'pg_namespace'::regclass AND objid = n.oid AND deptype = 'e')`
	pgTables = `FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE ` + pgOthers + `
		AND NOT EXISTS (SELECT 1 FROM pg_depend WHERE classid = 'pg_class'::regclass AND objid = c.oid AND deptype = 'e')`
)

// give grants a level on everything there is in one database, and looks whether it did: for what is
// not its own to pass on, PostgreSQL only warns.
func (d PostgreSQL) give(ctx context.Context, t Target, database, account, level string) error {
	s, err := d.open(ctx, t, database)
	if err != nil {
		return err
	}
	defer s.close()
	onTables, onSequences := []string{"SELECT"}, "SELECT"
	if level == "write" {
		onTables, onSequences = []string{"SELECT", "INSERT", "UPDATE", "DELETE"}, "SELECT, USAGE"
	}
	schemas, err := s.column(ctx, `SELECT nspname FROM pg_namespace n WHERE `+pgOthers+` ORDER BY nspname`)
	if err != nil {
		return err
	}
	to := " TO " + pgName(account)
	var statements []string
	for _, schema := range schemas {
		statements = append(statements, "GRANT USAGE ON SCHEMA "+pgName(schema)+to)
	}
	for _, kind := range []struct{ of, is, give string }{{"'r', 'p', 'v', 'm', 'f'", "TABLE", strings.Join(onTables, ", ")}, {"'S'", "SEQUENCE", onSequences}} {
		all, err := s.rows(ctx, 2, `SELECT nspname, relname `+pgTables+` AND relkind IN (`+kind.of+`) ORDER BY 1, 2`)
		if err != nil {
			return err
		}
		for some := range slices.Chunk(all, 100) {
			names := make([]string, len(some))
			for i, one := range some {
				names[i] = pgName(one[0]) + "." + pgName(one[1])
			}
			statements = append(statements, "GRANT "+kind.give+" ON "+kind.is+" "+strings.Join(names, ", ")+to)
		}
	}
	if len(statements) == 0 {
		return nil
	}
	if err := s.do(ctx, statements...); err != nil {
		return err
	}
	each := make([]string, len(onTables))
	for i, privilege := range onTables {
		each[i] = "has_table_privilege($1::name, c.oid, '" + privilege + "')"
	}
	missing, err := s.one(ctx, `SELECT format('%I.%I', nspname, relname) `+pgTables+` AND relkind IN ('r', 'p', 'v', 'm', 'f')
		AND NOT (has_schema_privilege($1::name, n.oid, 'USAGE') AND `+strings.Join(each, " AND ")+`) ORDER BY 1 LIMIT 1`, account)
	if err != nil {
		return err
	}
	if missing != "" {
		return fmt.Errorf("the admin user cannot pass on the rights on %s: it has to own it, or be a superuser", missing)
	}
	return nil
}

// giveOwn lets an account do what it likes in the database that was made for it. The database itself stays
// the vault's: whoever owns one can close it, have it throw out everybody who comes in, and let others in.
func (d PostgreSQL) giveOwn(ctx context.Context, t Target, account string) error {
	s, err := d.open(ctx, t, account)
	if err != nil {
		return err
	}
	defer s.close()
	// Until version 14 this schema is only a superuser's to give, and everybody may make things in it.
	may, err := s.one(ctx, `SELECT pg_has_role(nspowner, 'USAGE')::text FROM pg_namespace WHERE nspname = 'public'`)
	if err != nil || may != "true" {
		return err
	}
	return s.do(ctx, "ALTER SCHEMA public OWNER TO "+pgName(account))
}

// End locks the account, cuts its connections, removes it with everything that it made or was given
// in any database, and looks whether it is gone. It can be repeated at any point.
//
// Whatever cannot be done at once, somebody can have arranged. So nothing keeps the steps after it from
// being taken, and what the account may do is over in any case.
func (d PostgreSQL) End(ctx context.Context, t Target, account string, rights Values) error {
	if err := ours(account); err != nil {
		return err
	}
	s, err := d.raw(ctx, t, d.main(t))
	if err != nil {
		return err
	}
	defer s.close()
	oid, err := s.one(ctx, `SELECT oid::text FROM pg_roles WHERE rolname = $1::text`, account)
	if err != nil {
		return err
	}
	members, err := s.members(ctx, oid)
	if err != nil {
		return err
	}
	var open, left error
	if oid != "" {
		members, open = d.lock(ctx, t, s, account, oid, members)
	}
	if rights["level"] == own {
		left = d.dropDatabase(ctx, t, s, account)
	}
	if oid == "" {
		return left
	}
	bare, told, why := d.clear(ctx, t, s, account, oid)
	if pgExpels(why, members, bare) {
		failed := d.expel(ctx, t, s, account, members)
		if pgLate(ctx) {
			// They are out in any case. All of it once more waits for the next try.
			why = errors.Join(why, failed)
		} else if bare, told, why = d.clear(ctx, t, s, account, oid); why != nil {
			why = errors.Join(why, failed)
		}
	}
	if left == nil {
		left = why
	} else {
		bare = false
	}
	// Also one that was just signing in when the account was locked.
	again, busy := s.cut(ctx, account, oid)
	may, err := s.one(ctx, `SELECT rolcanlogin::text FROM pg_roles WHERE rolname = $1::text`, account)
	if err != nil {
		return err
	}
	if may == "" && left == nil {
		// Whoever is still connected was told to end while the account was there. An admin that is no
		// superuser may not even ask any more, so that it cannot now says nothing.
		return pgGone(account, oid, told || again, busy)
	}
	return pgStill(account, may, open, left, busy, bare)
}

// pgStill is what is said of an account that is still there: first whether it can sign in, as the server
// says now, then what is left of it.
func pgStill(account, may string, open, left, busy error, bare bool) error {
	if may == "false" { // it was locked later on, when whoever held it had let go
		open = nil
	} else if may == "true" && open == nil {
		open = errors.New("it can sign in again: somebody let it in after the vault had locked it, and the next try locks it once more")
	}
	if left == nil {
		left = fmt.Errorf("the account %s is still there", account)
	}
	switch {
	case open == nil:
		return pgNoSignIn(left, busy)
	case bare:
		return fmt.Errorf("%w. What it was given is taken away: it may do nothing there any more but what the server lets every account do", open)
	}
	return fmt.Errorf("%w. And %w", open, left)
}

// pgGone says what is left of an account that is gone: nothing, or connections that do not end. A connection
// that was told to end does so as soon as the server looks, and nothing of what it is at counts. One that
// could not be told goes on, and can finish what it had begun.
func pgGone(account, oid string, told bool, busy error) error {
	switch {
	case busy == nil:
		return nil
	case told:
		return Left(fmt.Sprintf("The account %s is gone, but the server is still at something that it began, and that cannot be stopped. It ends when the server is through with it, and nothing of it counts. If it goes on for ever, restart the server.", account))
	}
	return Left(fmt.Sprintf("The account %s is gone, but connections of it are still open, and the admin user of the vault may not end them any more: only a superuser can now. They may do what the server lets every account do, and can finish what they had begun. A superuser ends them with: SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE usesysid = %s", account, oid))
}

// errUntold is why an account stays although nothing else keeps it.
var errUntold = errors.New("its connections could not be told to end")

// pgUntold says why an account cannot go yet when some of its connections could not even be told to end, or
// the vault could not look whether there are any: an admin that is no superuser may end them only while the
// account is there.
func pgUntold(told bool, busy error) error {
	if busy == nil || told {
		return nil
	}
	return fmt.Errorf("%w, which an admin user that is no superuser may do only while the account is there: %w", errUntold, busy)
}

// pgLeftTold says whether connections were left when an account went that had been told to end. Where all
// that were told have ended, one that turns up later was told nothing.
func pgLeftTold(told bool, busy error) bool {
	return told && busy != nil
}

// pgTold says whether the connections of an account were told to end: an order was given, and the server
// took the last one. Where nobody was connected, nobody was told.
func pgTold(orders int, why error) bool {
	return orders > 0 && why == nil
}

// pgExpels says whether those whom an account let in are thrown out. They are when something of the account
// stays, which one of them may hold. Also when nobody holds anything and there was only no time for all of
// it: who may act as an account that has ended can make more in its name.
//
// Not when nothing of it is left but its name (bare), because its own connections could not be told to end:
// theirs are not among those, and to throw them out ends every connection that they have, for nothing. They
// are still known then, and go with the next thing that keeps it. To take only their membership would be
// worse: whoever of them acts as the account already goes on, and nobody could tell any more whose
// connection that is. But when it is still in a role of others, they are thrown out for that alone: who
// acts as it has what that role may do.
func pgExpels(why error, members []string, bare bool) bool {
	return why != nil && len(members) > 0 && !(bare && errors.Is(why, errUntold))
}

// lock keeps an account from signing in, and cuts its connections. Some of these can be about to change the
// account themselves, or have prepared to do so, which would keep the vault waiting: these are ended first.
// So are those of others who act as the account. It says which of these are left.
func (d PostgreSQL) lock(ctx context.Context, t Target, s pgSession, account, oid string, members []string) ([]string, error) {
	_ = s.as(ctx, account, pgTerminate(oid))
	lock := func() error {
		return d.past(ctx, t, s, d.main(t), account, "ALTER ROLE "+pgName(account)+" NOLOGIN", pgEnd)
	}
	err := lock()
	if pgWaited(err) && len(members) > 0 {
		why := d.expel(ctx, t, s, account, members)
		members = nil
		if err = lock(); err != nil {
			err = errors.Join(err, why)
		}
	}
	if pgWaited(err) {
		err = fmt.Errorf("somebody else is about to change this account, and the server cannot lock it until that is over: %w", err)
	}
	_, _ = s.cut(ctx, account, oid) // the end of the end says who is left
	return members, err
}

// pgWaited says whether others were in the way of a statement for too long.
func pgWaited(err error) bool {
	var e *pgconn.PgError
	return errors.As(err, &e) && (e.Code == "55P03" || e.Code == "57014" || pgAtOnce(e))
}

// pgAtOnce says whether somebody else has changed the same thing at the same moment.
func pgAtOnce(e *pgconn.PgError) bool {
	return e.Code == "XX000" && strings.Contains(e.Message, "concurrently")
}

// as runs a statement that needs the rights of an account. The vault's admin is a member of each. But until
// version 15 an account can throw it out of its own role, and even keep it from coming back. Then a role
// that nobody else has heard of stands in between, for as long as the statement takes.
func (s pgSession) as(ctx context.Context, account, statement string) error {
	err := s.do(ctx, statement)
	if e := (*pgconn.PgError)(nil); !errors.As(err, &e) || e.Code != "42501" || ours(account) != nil {
		return err
	}
	// The role in between gives the admin what the account may do. Where the admin has that already, it
	// gives nothing: the server said no to the account itself. That can be so for thousands of things, with
	// every try, and each role that was made for nothing leaves its traces on the server.
	if has, _ := s.one(ctx, `SELECT pg_has_role(oid, 'USAGE')::text FROM pg_roles WHERE rolname = $1::text`, account); has == "true" {
		return err
	}
	between, statements, failed := pgBetween(account)
	if failed != nil {
		return failed
	}
	again := s.do(ctx, append(statements, statement, "DROP ROLE "+pgName(between))...)
	// What went wrong with the power to do it says more than that the power was missing: that there is too
	// much for one go, or who is in the way.
	if e := (*pgconn.PgError)(nil); errors.As(again, &e) && e.Code != "42501" {
		return again
	} else if again != nil {
		return err
	}
	return nil
}

// pgBetween makes a role of which the vault's admin is a member, and which is a member of an account.
func pgBetween(account string) (name string, statements []string, err error) {
	secret, err := password()
	if err != nil {
		return "", nil, err
	}
	name = Prefix + "between_" + strings.ToLower(secret[:12])
	return name, []string{"CREATE ROLE " + pgName(name) + " NOLOGIN", "GRANT " + pgName(name) + " TO CURRENT_USER", "GRANT " + pgName(account) + " TO " + pgName(name)}, nil
}

// clear removes an account that nobody uses any more, with what it made and what it may do. It says whether
// nothing of that is left anywhere, also when the account itself is still there, and whether the connections
// that were open when it went were told to end.
func (d PostgreSQL) clear(ctx context.Context, t Target, s pgSession, account, oid string) (bare, told bool, err error) {
	// The server knows in which databases there is something that has to do with an account. Every time they
	// come in another order: when there is no time for all of them, it is not always the same that are left.
	places, err := s.column(ctx, `SELECT datname FROM pg_database WHERE oid IN (SELECT dbid FROM pg_shdepend WHERE refclassid = 'pg_authid'::regclass AND refobjid = $1::oid)
		OR datname IN (SELECT database FROM pg_prepared_xacts WHERE owner = $2::text) OR datname = current_database() ORDER BY random()`, oid, account)
	if err != nil {
		return false, false, err
	}
	var left error
	way := pgSay
	for i, name := range places {
		if i > 0 && pgLate(ctx) {
			// One database in any case, so that every call gets somewhere. The others wait for the next try.
			left = errors.Join(left, fmt.Errorf("there was no time for %d of %d databases. That goes on with the next try", len(places)-i, len(places)))
			break
		}
		err := d.forget(ctx, t, name, account, oid, way)
		if err != nil && left == nil {
			// Of one database only, the first: the vault shows no more than that (Shown), and the others
			// are tried all the same. With the next try the order is another.
			left = fmt.Errorf("something of it is left in %s: %w", name, err)
		}
		if pgWaited(err) {
			way = pgSaySoon
		}
	}
	// Then it leaves the roles that others let it into, whether it can go or not: whatever of it stays would
	// go on with what those may do. Not before: an admin that is no superuser comes to the things of the
	// account as the account, and where only such a role leads to them, it could delete none of them after.
	// But also when databases wait for the next try. To stay in those roles until each had its go would be
	// to stay for as long as two of them take their time, and what takes time there is in the hands of
	// whoever can make things in the name of the account.
	member := s.leave(ctx, account, oid)
	if left != nil {
		return false, false, pgStillIn(left, member)
	}
	stays := func(err error) (bool, bool, error) {
		// Once more: all of this took its time, and somebody may have let it into a role meanwhile.
		if member = s.leave(ctx, account, oid); member != "" {
			return false, false, fmt.Errorf("its name is still there, and it is a member of %s: %w", member, err)
		}
		return true, false, fmt.Errorf("its name is still there: %w", err)
	}
	// An admin that is no superuser may end the connections of an account only while that is there. So the
	// account goes only when it is locked, which whoever held it up before may allow by now, and when its
	// connections were told to end.
	if may, err := s.one(ctx, `SELECT rolcanlogin::text FROM pg_roles WHERE oid = $1::oid`, oid); err != nil {
		return stays(err)
	} else if may == "true" {
		if err := d.past(ctx, t, s, d.main(t), account, "ALTER ROLE "+pgName(account)+" NOLOGIN", pgEnd); err != nil {
			return stays(fmt.Errorf("it cannot be locked yet: %w", err))
		}
	}
	told, busy := s.cut(ctx, account, oid)
	if err := pgUntold(told, busy); err != nil {
		return stays(err)
	}
	if err := d.past(ctx, t, s, d.main(t), account, "DROP ROLE IF EXISTS "+pgName(account), pgEnd); err != nil {
		return stays(err)
	}
	return true, pgLeftTold(told, busy), nil
}

// leave takes an account out of the roles that others let it into. It says which one is left.
func (s pgSession) leave(ctx context.Context, account, oid string) string {
	const in = `SELECT quote_ident(pg_get_userbyid(roleid)), quote_ident(pg_get_userbyid(grantor)) FROM pg_auth_members WHERE member = $1::oid ORDER BY 1, 2`
	all, _ := s.rows(ctx, 2, in, oid)
	if len(all) > 0 {
		// Somebody can be changing each of these, and never finish: so the vault waits a tenth of a second for
		// one, a second for all, and begins with other ones each time.
		mathrand.Shuffle(len(all), func(i, j int) { all[i], all[j] = all[j], all[i] })
		_ = s.do(ctx, "SET lock_timeout = 100")
		for ends, i := time.Now().Add(pgStrips), 0; i < len(all) && time.Now().Before(ends); i++ {
			// From version 16 on that is taken back in the name of whoever did it; until then only a superuser may say a name.
			if leave := "REVOKE " + all[i][0] + " FROM " + pgName(account); s.do(ctx, leave+" GRANTED BY "+all[i][1]+" CASCADE") != nil {
				_ = s.do(ctx, leave+" CASCADE")
			}
		}
		_ = s.do(ctx, "SET lock_timeout = "+pgWaitsLess)
	}
	if all, err := s.rows(ctx, 2, in, oid); err != nil {
		return OneLine(err.Error())
	} else if len(all) > 0 {
		return all[0][0]
	}
	return ""
}

// members are those who may act as an account, also because they may act as somebody who may. Until version
// 15 every account may allow others to. Who may act as the vault is no matter of the account's.
func (s pgSession) members(ctx context.Context, oid string) ([]string, error) {
	if oid == "" {
		return nil, nil
	}
	return s.column(ctx, `WITH RECURSIVE may(who) AS (SELECT $1::oid UNION SELECT member FROM pg_auth_members JOIN may ON roleid = who WHERE member <> current_user::regrole)
		SELECT rolname FROM pg_roles WHERE oid IN (SELECT who FROM may) AND oid <> $1::oid ORDER BY rolname`, oid)
}

// expel has some others not act as an account any more. Whoever has begun to goes on with that until its
// connection is cut, and the server does not say who that is: so all of theirs are. That is done only when
// one of them holds up the end of the account.
func (d PostgreSQL) expel(ctx context.Context, t Target, s pgSession, account string, members []string) error {
	cut := func() error {
		for _, name := range members {
			if err := s.as(ctx, name, "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE usename = "+pgValue(name)); err != nil {
				return fmt.Errorf("the account let others act as itself, and their connections have to be ended first: %s (%w)", strings.Join(members[:min(len(members), 8)], ", "), err)
			}
		}
		return nil
	}
	if len(members) == 0 {
		return nil
	}
	if err := cut(); err != nil { // before anything else: afterwards nobody would know whose they are
		return err
	}
	for _, name := range members {
		if err := d.past(ctx, t, s, d.main(t), account, "REVOKE "+pgName(account)+" FROM "+pgName(name)+" CASCADE", pgEnd); err != nil {
			return err
		}
	}
	err := cut()
	time.Sleep(300 * time.Millisecond) // they end a moment later
	return err
}

// dropDatabase deletes the own database of an account, which can have been made to resist.
func (d PostgreSQL) dropDatabase(ctx context.Context, t Target, s pgSession, account string) error {
	may, err := s.one(ctx, `SELECT datconnlimit::text FROM pg_database WHERE datname = $1::text`, account)
	if err != nil || may == "" {
		return err
	}
	if may == "-2" { // it was being deleted already, and is good for nothing but that
		return s.do(ctx, "DROP DATABASE "+pgName(account)+" WITH (FORCE)")
	}
	lets := func(yes bool) error {
		return s.do(ctx, "ALTER DATABASE "+pgName(account)+" WITH IS_TEMPLATE false ALLOW_CONNECTIONS "+strconv.FormatBool(yes))
	}
	const inside = ` FROM pg_stat_activity WHERE datname = $1::text AND pid <> pg_backend_pid()`
	for range 3 { // nobody comes in any more, and then nobody is left in there who could prepare something
		if err := lets(false); err != nil {
			return err
		}
		if n, err := s.column(ctx, `SELECT pg_terminate_backend(pid)::text`+inside, account); err == nil && len(n) > 0 {
			time.Sleep(300 * time.Millisecond) // they end a moment later
		}
		// Only then the vault goes in: everything in there is somebody else's.
		owners, err := s.column(ctx, `SELECT DISTINCT owner::text FROM pg_prepared_xacts WHERE database = $1::text`, account)
		if err != nil {
			return err
		}
		if len(owners) == 0 {
			break
		}
		if err := lets(true); err != nil {
			return err
		}
		in, err := d.raw(ctx, t, account)
		if err != nil {
			return errors.Join(err, lets(false))
		}
		for _, owner := range owners {
			if err = in.rollBack(ctx, owner, ""); err != nil {
				err = fmt.Errorf("what %s has prepared in its database keeps that there: %w", owner, err)
				break
			}
		}
		in.close()
		if err != nil {
			return errors.Join(err, lets(false))
		}
	}
	if err := s.do(ctx, "DROP DATABASE "+pgName(account)+" WITH (FORCE)"); err != nil {
		if who, _ := s.column(ctx, `SELECT DISTINCT usename::text`+inside+` ORDER BY 1 LIMIT 8`, account); len(who) > 0 {
			return fmt.Errorf("its database is still there, with connections of %s: %w", strings.Join(who, ", "), err)
		}
		return err
	}
	return nil
}

// forget removes what an account made in a database and what it may do there.
func (d PostgreSQL) forget(ctx context.Context, t Target, database, account, oid string, way pgWay) error {
	s, err := d.raw(ctx, t, database)
	if err != nil {
		return err
	}
	defer s.close()
	prepared := s.rollBack(ctx, account, "")
	// Not what others built on it: that is theirs, and the error names it.
	left := d.past(ctx, t, s, database, account, "DROP OWNED BY "+pgName(account), way)
	if left == nil {
		return prepared
	}
	// What it made there runs in its name until it is gone. Without any rights that comes to nothing.
	may, err := s.strip(ctx, account, oid)
	if pgTooMuch(left) {
		off := s.piecemeal(ctx, account, oid)
		err = errors.Join(err, off)
		if pgOnceMore(off, pgLate(ctx)) {
			if left = d.past(ctx, t, s, database, account, "DROP OWNED BY "+pgName(account), way); left == nil {
				return prepared
			}
		}
	} else if pgWaited(left) {
		// Somebody uses some of it. The server deletes in the order in which things were made, so whatever
		// came after that would stay too, however much it is: the rest goes piece by piece.
		err = errors.Join(err, s.piecemeal(ctx, account, oid))
	}
	return pgUntilGone(left, errors.Join(prepared, err), may)
}

// errPgNoTime is why deleting piece by piece left off before it was through.
var errPgNoTime = errors.New("there was no time to delete all that it made. That goes on with the next try")

// pgOnceMore says whether all of it is deleted at once again after the pieces: that takes the rest, which
// the pieces do not know. Not when they left off for the time, by their own limit or by that of the call:
// then as much is left as there was no time for, and all at once takes as long as that is. And not when
// the time of the call is nearly over (pgLate).
func pgOnceMore(off error, late bool) bool { return !late && !errors.Is(off, errPgNoTime) }

// pgUntilGone is what is said of what cannot go from a database yet, after its rights were taken: who holds
// it, and what else the vault could not do there. That it goes on with rights that others gave it is said
// before that, which can be long (see pgInOrder), and whatever else there is to say. That it has no rights
// left is said only when all could be done: otherwise nobody knows.
func pgUntilGone(held, undone error, may []string) error {
	left := pgInOrder(held, undone)
	switch {
	case len(may) > 0:
		return fmt.Errorf("until this is gone it goes on with rights that others gave it, such as on %s: %w", may[0], left)
	case undone != nil:
		return left
	}
	return fmt.Errorf("%w. Until that is gone it stays there, without any rights", left)
}

// strip takes from an account what it may do in this database, one thing after the other. It says what is left.
// From here on this session waits for nobody, but passes over what others hold: that can be very much.
func (s pgSession) strip(ctx context.Context, account, oid string) ([]string, error) {
	// What it may do stands at things of these kinds. What the vault has no word for it leaves, and says so.
	const (
		// Each thing once, however many of its columns the account has rights on: whatever is asked about a
		// thing below is asked once, and not once for each of sixteen hundred columns.
		//
		// Whom the account let into a role (the server keeps that in mind from version 16 on) is no right of
		// its own: it goes when the account leaves that role, after this. Without the exception here it is
		// named as a right that is left, but only when this database comes before the one in which the
		// server's own tidying up takes it away: the order is by chance, so a test notices one time in two.
		its = ` FROM (SELECT DISTINCT classid, objid FROM pg_shdepend WHERE refclassid = 'pg_authid'::regclass AND refobjid = $1::oid AND deptype = 'a'
					AND dbid IN (0, (SELECT oid FROM pg_database WHERE datname = current_database())) AND classid <> 'pg_auth_members'::regclass) d,
				LATERAL pg_identify_object(d.classid, d.objid, 0) LEFT JOIN (VALUES ('table', 'TABLE'), ('view', 'TABLE'), ('materialized view', 'TABLE'), ('foreign table', 'TABLE'),
				('sequence', 'SEQUENCE'), ('schema', 'SCHEMA'), ('function', 'ROUTINE'), ('procedure', 'ROUTINE'), ('aggregate', 'ROUTINE'), ('type', 'TYPE'), ('domain', 'DOMAIN'),
				('language', 'LANGUAGE'), ('large object', 'LARGE OBJECT'), ('foreign-data wrapper', 'FOREIGN DATA WRAPPER'), ('server', 'FOREIGN SERVER'),
				('database', 'DATABASE'), ('tablespace', 'TABLESPACE'), ('parameter ACL', 'PARAMETER')) kind(type, word) USING (type)`
		// Whose each thing is, and what is given to the account by itself when it is made later, where somebody
		// has said so, with the role whose later things that is about. Both are looked up one thing at a time, by the one number that a thing of its kind has.
		// Laid side by side with the list of who owns what, the server takes ten thousand things for a matter
		// of one row when it has not counted lately, and compares each with each: that took half a minute.
		owner = `COALESCE(CASE d.classid WHEN 'pg_class'::regclass THEN (SELECT relowner FROM pg_class WHERE oid = d.objid)
				WHEN 'pg_largeobject'::regclass THEN (SELECT lomowner FROM pg_largeobject_metadata WHERE oid = d.objid)
				WHEN 'pg_proc'::regclass THEN (SELECT proowner FROM pg_proc WHERE oid = d.objid) WHEN 'pg_namespace'::regclass THEN (SELECT nspowner FROM pg_namespace WHERE oid = d.objid)
				WHEN 'pg_type'::regclass THEN (SELECT typowner FROM pg_type WHERE oid = d.objid) WHEN 'pg_database'::regclass THEN (SELECT datdba FROM pg_database WHERE oid = d.objid) END, 0)::text`
		// The transaction that changed the row of a thing last has left half of its number there: if it is
		// not over, the vault would only wait for it (see changing and pgApart). Taking a right on a table
		// writes the rows of all its columns anew that carry a right of anybody, so those count as well.
		changed = `COALESCE(CASE d.classid WHEN 'pg_class'::regclass THEN (SELECT xmax::text FROM pg_class WHERE oid = d.objid)
					|| COALESCE((SELECT ' ' || string_agg(xmax::text, ' ') FROM pg_attribute WHERE attrelid = d.objid AND attacl IS NOT NULL), '')
				WHEN 'pg_largeobject'::regclass THEN (SELECT xmax::text FROM pg_largeobject_metadata WHERE oid = d.objid)
				WHEN 'pg_proc'::regclass THEN (SELECT xmax::text FROM pg_proc WHERE oid = d.objid) WHEN 'pg_namespace'::regclass THEN (SELECT xmax::text FROM pg_namespace WHERE oid = d.objid)
				WHEN 'pg_type'::regclass THEN (SELECT xmax::text FROM pg_type WHERE oid = d.objid) WHEN 'pg_database'::regclass THEN (SELECT xmax::text FROM pg_database WHERE oid = d.objid) END, '0')`
		said = `SELECT COALESCE((SELECT 'FOR ROLE ' || quote_ident(pg_get_userbyid(defaclrole)) || CASE defaclnamespace WHEN 0 THEN '' ELSE ' IN SCHEMA ' || defaclnamespace::regnamespace::text END
				|| ' REVOKE ALL ON ' || CASE defaclobjtype WHEN 'r' THEN 'TABLES' WHEN 'S' THEN 'SEQUENCES' WHEN 'f' THEN 'FUNCTIONS' WHEN 'T' THEN 'TYPES' WHEN 'n' THEN 'SCHEMAS' WHEN 'L' THEN 'LARGE OBJECTS' END
				FROM pg_default_acl a WHERE a.oid = d.objid), ''),
				COALESCE((SELECT defaclrole::text || ' ' || xmax::text FROM pg_default_acl a WHERE a.oid = d.objid), '0 0')
			FROM pg_shdepend d WHERE d.classid = 'pg_default_acl'::regclass AND d.refclassid = 'pg_authid'::regclass AND d.refobjid = $1::oid AND d.deptype = 'a'
				AND d.dbid = (SELECT oid FROM pg_database WHERE datname = current_database()) ORDER BY d.objid`
	)
	next, err := s.one(ctx, `SELECT pg_snapshot_xmax(pg_current_snapshot())::text`)
	if err != nil {
		return nil, err
	}
	rights, err := s.rows(ctx, 4, `SELECT COALESCE(word, ''), identity, `+owner+` || ' ' || `+changed+`, d.objid::int8`+its+` ORDER BY 4`, oid)
	if err != nil {
		return nil, err
	}
	defaults, err := s.rows(ctx, 2, said, oid)
	if err != nil {
		return nil, err
	}
	at, err := s.changing(ctx, next, rights, defaults)
	if err != nil {
		return nil, err
	}
	if err := s.do(ctx, "SET lock_timeout = 1"); err != nil {
		return nil, err
	}
	take := func(what [][]string) error {
		statements := make([]string, len(what))
		for i, one := range what {
			statements[i] = one[0] + " " + one[1] + " FROM " + pgName(account) + " CASCADE"
		}
		return s.do(ctx, statements...)
	}
	free, busy := pgApart(rights, defaults, at)
	var held [][]string
	ends := time.Now().Add(pgStrips)
	for _, turns := range pgPacked(pgTurns(free, 100, mathrand.Shuffle), 100) {
		// The turns of several owners in one statement, as long as they fit: with many owners that have little
		// each, a statement for each would be many ways to the server. Where that does not go, somebody is
		// in the way of one of them, and each owner's go by themselves.
		if len(turns) > 1 && !time.Now().After(ends) && take(slices.Concat(turns...)) == nil {
			continue
		}
		for _, some := range turns {
			if time.Now().After(ends) || take(some) != nil {
				held = append(held, some...)
			}
		}
	}
	// What did not go a hundred at a time is tried one by one: the owners in turns again, and of each owner
	// other things first with each try, since there may be no time for all. After that comes what somebody
	// was changing when the vault asked: that may be over by now.
	singly := append(pgTurns(pgMixed(held, mathrand.Shuffle), 1, mathrand.Shuffle), pgTurns(pgMixed(busy, mathrand.Shuffle), 1, mathrand.Shuffle)...)
	ends = time.Now().Add(pgStrips)
	for i := 0; i < len(singly) && time.Now().Before(ends); i++ {
		_ = take(singly[i])
	}
	return s.column(ctx, `SELECT DISTINCT upper(type) || ' ' || identity`+its+` ORDER BY 1`, oid)
}

// changing says which of the transactions that changed these rows last are not over: by the half of their
// number that stands on a row. next is the whole number of the transaction that begins next.
func (s pgSession) changing(ctx context.Context, next string, rights, defaults [][]string) (map[string]bool, error) {
	n, err := strconv.ParseInt(next, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("the server does not say which transaction is the next: %w", err)
	}
	at, asked := map[string]bool{}, map[string]string{}
	note := func(whose string) {
		_, changed, _ := strings.Cut(whose, " ")
		for _, half := range strings.Fields(changed) {
			if _, seen := at[half]; seen {
				continue
			}
			at[half] = false
			if h, err := strconv.ParseInt(half, 10, 64); err != nil {
				continue
			} else if whole, began := pgWhole(n, h); began {
				at[half] = true
			} else if whole > 0 {
				asked[strconv.FormatInt(whole, 10)] = half
			}
		}
	}
	for _, one := range rights {
		note(one[2])
	}
	for _, one := range defaults {
		note(one[1])
	}
	if len(asked) == 0 {
		return at, nil
	}
	// The server knows of each whether it is over, also of one that is a part of another (a savepoint).
	going, err := s.column(ctx, `SELECT x FROM unnest($1::text[]) x WHERE pg_xact_status(x::xid8) = 'in progress'`, "{"+strings.Join(slices.Sorted(maps.Keys(asked)), ",")+"}")
	for _, whole := range going {
		at[asked[whole]] = true
	}
	return at, err
}

// pgWhole makes the whole number of a transaction from the half of it that stands on a row, given the whole
// number of the transaction that begins next. The whole is the nearest one before that with this half.
//
// A half that is no less than the half of the next, and near it, is of one that began since the vault asked
// for the next: it is at the row, and the server need not be asked. Far above, it is of one from before the
// numbers began anew. Where no transaction can have had the number, there is nothing to ask.
func pgWhole(next, half int64) (whole int64, began bool) {
	const all = int64(1) << 32
	if half == 0 {
		return 0, false
	}
	if over := half - next%all; over >= 0 && over < all/2 {
		return 0, true
	}
	if whole = next - (next-half)%all; whole >= next { // never, but the server would refuse the question
		whole -= all
	}
	if whole < 3 {
		return 0, false
	}
	return whole, false
}

// pgApart makes one list of what is to be taken from an account, in rows for pgTurns: how the statement for
// a thing begins, the name of the thing, and whose it is. A right is taken with REVOKE, and comes as the
// vault's word for the kind of thing, its name, and whose it is; a default for what is made later has a
// statement of its own, and comes as the rest of that statement and the role whose later things it is about.
// Both end alike. Where the vault has no word, the row has no beginning.
//
// An owner's defaults stand before its rights: they are few, and give the account new rights for as long
// as they are there.
//
// Behind whose a thing is stand the halves of the numbers of the transactions that changed its rows last
// ("16500 743 0"). Where one of them is not over (at), the thing is put apart: a statement about it would
// wait, and each wait, however short, costs the time that the others need.
func pgApart(rights, defaults [][]string, at map[string]bool) (free, busy [][]string) {
	put := func(begins, name, whose string) {
		owner, changed, _ := strings.Cut(whose, " ")
		row := []string{begins, name, owner}
		if slices.ContainsFunc(strings.Fields(changed), func(half string) bool { return at[half] }) {
			busy = append(busy, row)
		} else {
			free = append(free, row)
		}
	}
	for _, one := range defaults {
		if one[0] == "" {
			put("", "", one[1])
		} else {
			put(pgDefault, one[0], one[1])
		}
	}
	for _, one := range rights {
		if one[0] == "" {
			put("", one[1], one[2])
		} else {
			put("REVOKE ALL ON "+one[0], one[1], one[2])
		}
	}
	return free, busy
}

// pgDefault is how the statement begins that takes back what is given to an account by itself when it is
// made later.
const pgDefault = "ALTER DEFAULT PRIVILEGES"

// pgMixed puts rows into another order, and the defaults among them before the rest, as pgApart does.
func pgMixed(rows [][]string, mix func(n int, swap func(i, j int))) [][]string {
	rows = slices.Clone(rows)
	mix(len(rows), func(i, j int) { rows[i], rows[j] = rows[j], rows[i] })
	slices.SortStableFunc(rows, func(a, b []string) int {
		switch {
		case a[0] == pgDefault && b[0] != pgDefault:
			return -1
		case a[0] != pgDefault && b[0] == pgDefault:
			return 1
		}
		return 0
	})
	return rows
}

// pgTurns puts what is to be taken from an account into the order in which it is taken, so many at a time.
// A row has how the statement for a thing begins, the name of the thing, and whose it is. For each owner the
// things stay in the order of the rows.
//
// Whoever is in the way can hold up only what is their own, or theirs to pass on. So the things of each
// owner go by themselves, and the owners take turns: very many things of one, with whatever numbers, keep
// nothing of another one's waiting. In which order the owners have their turn is mixed, so that with very
// many owners it is not the same ones each time for whom there is no time. A row without a beginning is
// left out: with it, those that it stands among would not even be understood.
func pgTurns(rows [][]string, most int, mix func(n int, swap func(i, j int))) [][][]string {
	var owners []string
	of := map[string][][]string{}
	for _, one := range rows {
		if one[0] == "" {
			continue
		}
		if _, known := of[one[2]]; !known {
			owners = append(owners, one[2])
		}
		of[one[2]] = append(of[one[2]], one)
	}
	mix(len(owners), func(i, j int) { owners[i], owners[j] = owners[j], owners[i] })
	var turns [][][]string
	for at, more := 0, true; more; at += most {
		more = false
		for _, owner := range owners {
			if things := of[owner]; at < len(things) {
				turns, more = append(turns, things[at:min(at+most, len(things))]), true
			}
		}
	}
	return turns
}

// pgPacked puts turns together that go in one statement: as many as fit, so that no more than most things
// are in it. A turn that has that many goes alone.
func pgPacked(turns [][][]string, most int) [][][][]string {
	var packs [][][][]string
	things := 0
	for _, turn := range turns {
		if len(packs) == 0 || things+len(turn) > most {
			packs, things = append(packs, nil), 0
		}
		packs[len(packs)-1], things = append(packs[len(packs)-1], turn), things+len(turn)
	}
	return packs
}

// pgHolder is a transaction that keeps others waiting: one that is open, or one that was prepared. That one
// has a number; its name can be anything, also nothing.
type pgHolder struct{ user, pid, prepared, name, database, kind string }

func (h pgHolder) String() string {
	if h.prepared != "" {
		return h.user + " (ROLLBACK PREPARED " + pgValue(h.name) + ")"
	}
	return h.user + " (SELECT pg_terminate_backend(" + h.pid + "))"
}

// pgWay is what past does about those who are in the way of a statement.
type pgWay struct {
	end          bool          // end the transactions that have changed the very same thing
	each, atMost string        // how long to wait for one of them, and for all, in milliseconds
	rest         time.Duration // how much of a call's time stays free behind the statement
	part         int64         // which part of the time before that it may take: the others are for what follows
}

// within is how long a statement of this way may wait for one who holds something, and take in all, in a
// call that has so much time left: as long as the way says, and no longer than the call has for it. A
// statement that goes on until the time of the call is up takes the answer of the call with it, and all
// that was to follow; one that the server ends for its time says so, and the call goes on. Never nothing:
// the least is enough for a statement that nobody is in the way of.
func (w pgWay) within(left time.Duration, limited bool) (each, atMost string) {
	if !limited {
		return w.each, w.atMost
	}
	most := max((left-w.rest)/time.Duration(w.part), pgLeast).Milliseconds()
	fit := func(ms string) string {
		if n, err := strconv.ParseInt(ms, 10, 64); err != nil || n > most {
			return strconv.FormatInt(most, 10)
		}
		return ms
	}
	return fit(w.each), fit(w.atMost)
}

// pgLast is how much of a call's time is kept for its answer, and pgLeast how long a statement may wait
// and run whatever is left.
const pgLast, pgLeast = 2 * time.Second, 500 * time.Millisecond

// pgPiece is how long a statement of the pieces may take, in milliseconds, when they have so much time left
// and it has one of so many parts of that. One by itself has all, and never nothing. Of those that are sent
// together each has its part of half of it, and it says whether that is worth sending them together at all.
func pgPiece(left time.Duration, part int64) (ms string, any bool) {
	room := left / time.Duration(part)
	if part == 1 {
		room = max(room, pgLeast)
	}
	return strconv.FormatInt(room.Milliseconds(), 10), room >= pgFew
}

// pgFew is the least that each of several statements needs to be worth sending together.
const pgFew = 20 * time.Millisecond

// pgOver says that a call has no more time than its answer needs.
func pgOver(ctx context.Context) bool {
	by, limited := ctx.Deadline()
	return limited && time.Now().After(by.Add(-pgLast))
}

// pgLong says of a statement that the server ended for its time what that means.
func pgLong(err error) error {
	if e := (*pgconn.PgError)(nil); errors.As(err, &e) && e.Code == "57014" {
		return fmt.Errorf("it took longer than this try had for it: %w", err)
	}
	return err
}

var (
	// What is done to the account itself has the time up to the answer of the call.
	pgEnd = pgWay{true, pgWaitsLess, "5000", pgLast, 1}
	// To delete all that it made at once can wait for the next try. It has half of the time before the last
	// steps (pgRest): the other half is for the pieces, which get somewhere when all at once does not.
	pgSay = pgWay{false, pgWaitsLess, "60000", pgRest, 2}
	// One database after the other: when somebody was in the way in one, there is less time for the next.
	pgSaySoon = pgWay{false, "300", "60000", pgRest, 2}
)

// pgStrips is how long strip may take for all, and then for what was held. pgRest is how much of a call's
// time is kept for its last steps (see pgLate). pgAgain is how many large objects that did not go for a wait
// are tried once more.
const pgStrips, pgRest, pgAgain = time.Second, 8 * time.Second, 100

// past runs a statement about an account that others can keep waiting. When they do, it says who they are,
// and can end their transactions if these have changed the very same thing, which is the account or who may
// act as it. Those that only use something of it can be of people who have nothing to do with its end.
func (d PostgreSQL) past(ctx context.Context, t Target, s pgSession, database, account, statement string, way pgWay) error {
	by, limited := ctx.Deadline()
	each, atMost := way.within(time.Until(by), limited)
	if err := s.do(ctx, "SET lock_timeout = "+each, "SET statement_timeout = "+atMost); err != nil {
		return err
	}
	over := make(chan error, 1)
	go func() {
		err := s.as(ctx, account, statement)
		if back := s.do(ctx, "SET lock_timeout = "+pgWaitsLess, "SET statement_timeout = 60000"); err == nil {
			err = back
		}
		over <- err
	}()
	select {
	case err := <-over:
		return pgLong(err)
	case <-time.After(300 * time.Millisecond):
	}
	beside, err := d.raw(ctx, t, database)
	if err != nil {
		return errors.Join(<-over, err)
	}
	defer beside.close()
	var who []string
	var why error
	for {
		held, err := beside.holders(ctx, s.c.PID())
		if err == nil && len(held) > 0 {
			who, why = nil, nil
			for _, h := range held {
				who = append(who, h.String())
				if way.end && (h.kind == "transactionid" || h.kind == "tuple") {
					why = errors.Join(why, d.endHolder(ctx, t, beside, account, h))
				}
			}
		}
		select {
		case err := <-over:
			if err != nil && len(who) > 0 {
				return fmt.Errorf("a transaction that is not finished uses it, that of %s: %w", strings.Join(who, ", "), errors.Join(err, why))
			}
			return pgLong(err)
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// holders are those for whom a session waits.
func (s pgSession) holders(ctx context.Context, pid uint32) ([]pgHolder, error) {
	all, err := s.rows(ctx, 6, `SELECT DISTINCT COALESCE(p.owner, a.usename, 'the server')::text, COALESCE(h.pid, 0)::text, COALESCE(p.transaction::text, ''), COALESCE(p.gid, ''), COALESCE(p.database, '')::text, w.locktype
		FROM pg_locks w JOIN pg_locks h ON h.granted AND h.pid IS DISTINCT FROM w.pid AND (h.locktype, h.database, h.relation, h.page, h.tuple, h.transactionid, h.virtualxid, h.classid, h.objid, h.objsubid)
			IS NOT DISTINCT FROM (w.locktype, w.database, w.relation, w.page, w.tuple, w.transactionid, w.virtualxid, w.classid, w.objid, w.objsubid)
		LEFT JOIN pg_stat_activity a ON a.pid = h.pid
		LEFT JOIN (pg_locks own JOIN pg_prepared_xacts p ON p.transaction = own.transactionid) ON h.pid IS NULL AND own.pid IS NULL AND own.locktype = 'transactionid' AND own.virtualtransaction = h.virtualtransaction
		WHERE w.pid = $1::int AND NOT w.granted ORDER BY 1, 2 LIMIT 5`, strconv.FormatUint(uint64(pid), 10))
	out := make([]pgHolder, len(all))
	for i, one := range all {
		out[i] = pgHolder{one[0], one[1], one[2], one[3], one[4], one[5]}
	}
	return out, err
}

// endHolder ends the transaction of somebody who is about to change an account that is to go.
func (d PostgreSQL) endHolder(ctx context.Context, t Target, s pgSession, account string, h pgHolder) error {
	if h.prepared == "" {
		return s.as(ctx, h.user, "SELECT pg_terminate_backend("+h.pid+")")
	}
	if h.database == account { // it can be closed
		if err := s.do(ctx, "ALTER DATABASE "+pgName(account)+" ALLOW_CONNECTIONS true"); err != nil {
			return err
		}
	}
	in, err := d.raw(ctx, t, h.database)
	if err != nil {
		return err
	}
	defer in.close()
	return in.rollBack(ctx, h.user, h.prepared)
}

// piecemeal deletes what an account made in this database, some of it at a time. Everybody may make large
// objects, and so many of them that the server cannot delete all in one go. What others have built on stays,
// and what they use.
//
// Whatever is wrong with one thing keeps that one, and no other: many go in one statement, and where that
// does not go, each of them by itself. What kept a thing for another reason than that somebody uses it or
// has built on it is said at the end.
//
// It takes as long as there are things, and a call has only so much time: it leaves off early enough for
// the steps that follow, also in the middle of a thousand that go one by one, and says so. The next try
// begins at another thing: where very many must stay, it would never come to those behind them.
func (s pgSession) piecemeal(ctx context.Context, account, oid string) (err error) {
	ends := time.Now().Add(2 * pgRest)
	if by, limited := ctx.Deadline(); limited && by.Add(-pgRest).Before(ends) {
		ends = by.Add(-pgRest)
	}
	late := func() error {
		if time.Now().After(ends) {
			return errPgNoTime
		}
		return nil
	}
	var kept error
	defer func() { err = pgAtItsEnd(kept, err) }() // also when it leaves off for the time
	var waited []string                            // what somebody was at, as long as these are few
	// No statement of the pieces has longer than they have: one that goes on until the time of the call is
	// up takes with it all that the call did. Several at once have half of it, so that each by itself still
	// has its go when together they are too much, and every call gets somewhere. The server counts the time
	// for each statement, so each of those that are sent together has its part of that half; where that
	// would be next to nothing, they go one by one from the start.
	room := func(part int64) bool {
		ms, any := pgPiece(time.Until(ends), part)
		return any && s.do(ctx, "SET statement_timeout = "+ms) == nil
	}
	defer func() { _ = s.do(ctx, "SET statement_timeout = 60000") }()
	each := func(all string, statements int, single []string) error {
		if room(2*int64(statements)) && s.as(ctx, account, all) == nil {
			return nil
		}
		for _, one := range single {
			if err := late(); err != nil {
				return err
			}
			room(1)
			err := s.as(ctx, account, one)
			if err != nil && !pgKeepsOne(err) && kept == nil {
				kept = pgLong(err)
			}
			if pgWaited(err) && len(waited) <= pgAgain {
				waited = append(waited, one)
			}
		}
		return nil
	}
	// between gives the smallest and the largest number of what a question finds, and one between them to
	// begin at.
	between := func(question string) (low, start, high uint64, any bool, err error) {
		found, err := s.rows(ctx, 2, question, oid)
		if err != nil || len(found) == 0 || found[0][0] == "" {
			return 0, 0, 0, false, err
		}
		low, _ = strconv.ParseUint(found[0][0], 10, 64)
		high, _ = strconv.ParseUint(found[0][1], 10, 64)
		if high < low {
			return 0, 0, 0, false, nil
		}
		return low, low + mathrand.Uint64N(high-low+1), high, true, nil
	}
	const large = ` FROM pg_largeobject_metadata WHERE lomowner = $1::oid`
	low, start, high, any, err := between(`SELECT min(oid)::text, max(oid)::text` + large)
	if err != nil {
		return err
	}
	for _, part := range pgRound(low, start, high, any) { // upwards
		for from := part[0]; from <= part[1]; {
			if err := late(); err != nil {
				return err
			}
			all, err := s.column(ctx, `SELECT oid::text`+large+` AND oid >= $2::oid AND oid <= $3::oid ORDER BY pg_largeobject_metadata.oid LIMIT 1000`, oid, strconv.FormatUint(from, 10), strconv.FormatUint(part[1], 10))
			if err != nil {
				return err
			}
			if len(all) == 0 {
				break
			}
			single := make([]string, len(all))
			for i, one := range all {
				single[i] = "SELECT lo_unlink(" + one + ")"
			}
			if err := each("SELECT count(lo_unlink(o)) FROM unnest('{"+strings.Join(all, ",")+"}'::oid[]) o", 1, single); err != nil {
				return err
			}
			last, _ := strconv.ParseUint(all[len(all)-1], 10, 64)
			from = last + 1
		}
	}
	// This session waits for nobody, not even for the moment in which the server itself tidies up a table
	// that just lost many rows. So the few that did not go for a wait have a second try; where they are many,
	// somebody is holding them, and each costs its wait again.
	if len(waited) <= pgAgain {
		for _, one := range waited {
			if err := late(); err != nil {
				return err
			}
			room(1)
			_ = s.as(ctx, account, one)
		}
	}
	// Other things: the newest first, since what was made later can need what was there before. Twice, for
	// where it began in the middle: what the first round could not delete for that goes with the second.
	const made = ` FROM pg_shdepend WHERE refclassid = 'pg_authid'::regclass AND refobjid = $1::oid AND deptype = 'o' AND dbid = (SELECT oid FROM pg_database WHERE datname = current_database())`
	low, start, high, any, err = between(`SELECT min(objid::int8)::text, max(objid::int8)::text` + made)
	if err != nil {
		return err
	}
	for range 2 {
		parts := pgRound(low, start, high, any)
		slices.Reverse(parts) // downwards: from where it begins to the oldest, then from the newest to there
		for _, part := range parts {
			for from := part[1]; from >= part[0]; {
				if err := late(); err != nil {
					return err
				}
				all, err := s.rows(ctx, 3, `SELECT objid::text, i.type, i.identity`+strings.Replace(made, " WHERE ", ", LATERAL pg_identify_object(classid, objid, 0) i WHERE ", 1)+` AND objid::int8 <= $2::int8 AND objid::int8 >= $3::int8
					AND i.type IN ('table', 'view', 'materialized view', 'sequence', 'function', 'procedure', 'aggregate', 'type', 'schema') ORDER BY objid::int8 DESC LIMIT 100`, oid, strconv.FormatUint(from, 10), strconv.FormatUint(part[0], 10))
				if err != nil {
					return err
				}
				if len(all) == 0 {
					break
				}
				statements := make([]string, len(all))
				for i, one := range all {
					statements[i] = "DROP " + strings.ToUpper(one[1]) + " IF EXISTS " + pgDropName(one[1], one[2])
				}
				if err := each(strings.Join(statements, ";\n"), len(statements), statements); err != nil {
					return err
				}
				last, _ := strconv.ParseUint(all[len(all)-1][0], 10, 64)
				if last == 0 {
					break
				}
				from = last - 1
			}
		}
	}
	return nil
}

// pgLate says that the time of a call is nearly over. What is left of it then is for the steps that have to
// follow whatever else there is: leaving the roles of others, throwing out who acts as the account, ending
// its connections, and saying what is left. Nothing that can wait for the next try begins after that: not
// another piece, not another database, not all of it once more. A call that goes on until its time is up
// has nothing to say but that.
func pgLate(ctx context.Context) bool {
	by, limited := ctx.Deadline()
	return limited && time.Now().After(by.Add(-pgRest))
}

// pgAtItsEnd is what deleting piece by piece says at its end: what kept a thing for another reason than that
// somebody uses it, and why it left off, if it did. Both, where there are both: that there was no time is
// no reason to keep back what has to be done.
//
// An admin that is no superuser comes to the things of an account as the account, and the account has left
// the roles that others let it into: where only one of those led, there is no way any more. What is left
// there can do nothing, and somebody has to let the admin in, or delete it.
func pgAtItsEnd(kept, off error) error {
	if e := (*pgconn.PgError)(nil); errors.As(kept, &e) && e.Code == "42501" {
		// What to do before what the server said: that names where, and a name can be long.
		kept = fmt.Errorf("the vault may not delete something that the account made. Let the admin user in there, or delete that yourself: %w", kept)
	}
	return errors.Join(kept, off)
}

// pgInOrder puts what is to say of a database in which something of an account is left into its order. The
// vault shows only the beginning of what a driver says (Shown). So what the vault could not do there, and
// what somebody has to do about it, comes before who holds something: that can be a long list, and it is
// there again with the next try.
func pgInOrder(held, undone error) error {
	if held == nil || undone == nil {
		return errors.Join(held, undone)
	}
	return pgOrdered{errors.Join(undone, held), held, undone}
}

// pgOrdered reads in one order and is asked in another. Why something could not go is asked of what the
// server said first, which is who holds it: that decides how the vault goes on, however it is told.
type pgOrdered struct{ said, held, undone error }

func (e pgOrdered) Error() string   { return e.said.Error() }
func (e pgOrdered) Unwrap() []error { return []error{e.held, e.undone} }

// pgStillIn says before what is left of an account that it is still a member of a role, for the same reason:
// whatever of it stays goes on with what that role may do.
func pgStillIn(left error, member string) error {
	if left == nil || member == "" {
		return left
	}
	return fmt.Errorf("it is still a member of %s, and %w", member, left)
}

// pgNoSignIn is what is said of an account that is locked and not gone: first that connections of it do not
// end, which go on with whatever is left to it.
func pgNoSignIn(left, busy error) error {
	if busy != nil {
		return fmt.Errorf("it can no longer sign in, but %w. And %w", busy, left)
	}
	return fmt.Errorf("it can no longer sign in, but %w", left)
}

// pgRound gives the two stretches of a way round all numbers from low to high that begins at start: from
// start up to high, and from low up to before start.
func pgRound(low, start, high uint64, any bool) [][2]uint64 {
	switch {
	case !any:
		return nil
	case start <= low:
		return [][2]uint64{{low, high}}
	}
	return [][2]uint64{{start, high}, {low, start - 1}}
}

// pgDropName is the name by which a thing is deleted. The server says an aggregate over whole rows with
// empty brackets, and takes it only with a star in them.
func pgDropName(kind, name string) string {
	if kind == "aggregate" && strings.HasSuffix(name, "()") {
		return strings.TrimSuffix(name, "()") + "(*)"
	}
	return name
}

// pgTooMuch says whether the server had no room to keep track of all that a statement touches. Then fewer
// things at a time can still go, down to one: only when one alone is too much, something else is wrong.
func pgTooMuch(err error) bool {
	var e *pgconn.PgError
	return errors.As(err, &e) && e.Code == "53200"
}

// pgKeepsOne says whether an error is about the one thing that was to go and nothing to tell: somebody uses
// it, others have built on it, or it has gone meanwhile. Whatever else is wrong is said at the end, the
// first of it (pgAtItsEnd). The others are asked for all the same: what keeps one need not keep the next.
func pgKeepsOne(err error) bool {
	var e *pgconn.PgError
	return errors.As(err, &e) && (e.Code == "55P03" || e.Code == "2BP01" || e.Code == "42704" || e.Code == "42P01" || e.Code == "42883" || pgAtOnce(e))
}

// rollBack ends what an account has prepared in this database to be written later: all, or one by its number.
func (s pgSession) rollBack(ctx context.Context, account, number string) error {
	all, err := s.column(ctx, `SELECT gid FROM pg_prepared_xacts WHERE owner = $1::text AND database = current_database() AND $2::text IN ('', transaction::text)`, account, number)
	if err != nil || len(all) == 0 {
		return err
	}
	back := []string{"RESET ROLE"}
	if err := s.do(ctx, "SET ROLE "+pgName(account)); err != nil { // who else may is only a superuser
		if ours(account) != nil {
			return err
		}
		between, statements, failed := pgBetween(account) // see as
		if failed != nil {
			return failed
		}
		if s.do(ctx, append(statements, "SET ROLE "+pgName(account))...) != nil {
			return err
		}
		back = append(back, "DROP ROLE "+pgName(between))
	}
	for _, name := range all {
		err = errors.Join(err, s.do(ctx, "ROLLBACK PREPARED "+pgValue(name)))
	}
	return errors.Join(err, s.do(ctx, back...))
}

func pgTerminate(oid string) string {
	return "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE usesysid = " + pgValue(oid) + "::oid"
}

// cut ends every connection of an account and waits until none is left, but not for long: while a server is
// busy with some statements it does not look whether it is to stop.
//
// When some are left, it says whether the server took the order to end them: then they do not listen yet.
// Otherwise the vault's admin may not give that order, or could not even look.
func (s pgSession) cut(ctx context.Context, account, oid string) (told bool, err error) {
	var why error
	for orders := 0; ; orders++ {
		n, err := s.one(ctx, `SELECT count(*)::text FROM pg_stat_activity WHERE usesysid = $1::oid`, oid)
		if err != nil || n == "0" {
			return pgTold(orders, why), err
		}
		// For two seconds. When the call has no more time than its answer needs, being told once is all.
		if orders == 20 || orders > 0 && pgOver(ctx) {
			return pgTold(orders, why), errors.Join(fmt.Errorf("%s connections of %s do not end", n, account), why)
		}
		why = s.as(ctx, account, pgTerminate(oid))
		select {
		case <-ctx.Done():
			return pgTold(orders+1, why), ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// Check looks for everything that Create and End need.
func (d PostgreSQL) Check(ctx context.Context, t Target) error {
	s, err := d.open(ctx, t, d.main(t))
	if err != nil {
		return err
	}
	defer s.close()
	about, err := s.rows(ctx, 4, `SELECT current_setting('server_version_num'), current_setting('server_version'), pg_is_in_recovery()::text, (rolsuper OR rolcreaterole)::text FROM pg_roles WHERE rolname = current_user`)
	if err != nil {
		return err
	}
	if len(about) != 1 {
		return errors.New("the server does not say who the admin user is")
	}
	if n, err := strconv.Atoi(about[0][0]); err != nil || n < 140000 {
		return fmt.Errorf("this is PostgreSQL %s: it has to be version 14 at least", OneLine(about[0][1]))
	}
	if about[0][2] == "true" {
		return errors.New("this server is a copy that can only be read: give the address of the main one")
	}
	if about[0][3] != "true" {
		return errors.New("it cannot make accounts (CREATEROLE)")
	}
	secret, err := password()
	if err != nil {
		return err
	}
	trial := Prefix + "check_" + strings.ToLower(secret[:12])
	statements, err := pgMake(ctx, s, trial, "NOLOGIN")
	if err != nil {
		return err
	}
	if err := s.do(ctx, statements...); err != nil {
		return fmt.Errorf("it cannot make an account: %w", err)
	}
	may, err := s.one(ctx, `SELECT pg_has_role($1::name, 'USAGE')::text`, trial)
	if gone := s.do(ctx, "DROP ROLE "+pgName(trial)); gone != nil {
		return fmt.Errorf("it cannot remove the account %s that it made to try: %w", trial, gone)
	}
	if err == nil && may != "true" {
		err = errors.New("it could not end the accounts that it makes: it has to be a superuser, or to have INHERIT")
	}
	return err
}

func (d PostgreSQL) List(ctx context.Context, t Target) ([]Account, error) {
	s, err := d.open(ctx, t, d.main(t))
	if err != nil {
		return nil, err
	}
	defer s.close()
	rows, err := s.rows(ctx, 2, `SELECT rolname, (SELECT count(*) FROM pg_stat_activity WHERE usesysid = r.oid)::text FROM pg_roles r WHERE starts_with(rolname::text, $1::text) ORDER BY rolname`, Prefix)
	if err != nil {
		return nil, err
	}
	var out []Account
	for _, row := range rows {
		n, err := strconv.Atoi(row[1])
		if err != nil {
			return nil, errors.New("the server does not count its connections")
		}
		out = append(out, Account{Name: row[0], Connections: n})
	}
	return out, nil
}
