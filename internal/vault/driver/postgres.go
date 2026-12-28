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
	bare, why := d.clear(ctx, t, s, account, oid)
	if why != nil && len(members) > 0 {
		failed := d.expel(ctx, t, s, account, members)
		if bare, why = d.clear(ctx, t, s, account, oid); why != nil {
			why = errors.Join(why, failed)
		}
	}
	if left == nil {
		left = why
	} else {
		bare = false
	}
	// Also one that was just signing in when the account was locked.
	busy := s.cut(ctx, account, oid)
	if there, err := s.one(ctx, `SELECT rolname FROM pg_roles WHERE rolname = $1::text`, account); err != nil {
		return err
	} else if there == "" && left == nil {
		if busy == nil {
			return nil
		}
		return Left(fmt.Sprintf("The account %s is gone, but the server is still at something that it began, and that cannot be stopped. It ends when the server is through with it, and nothing of it counts. If it goes on for ever, restart the server.", account))
	}
	if left == nil {
		left = fmt.Errorf("the account %s is still there", account)
	}
	switch {
	case open == nil:
		return fmt.Errorf("it can no longer sign in, but %w", errors.Join(left, busy))
	case bare:
		return fmt.Errorf("%w. What it was given is taken away: it may do nothing there any more but what the server lets every account do", open)
	}
	return fmt.Errorf("%w. And %w", open, left)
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
	_ = s.cut(ctx, account, oid) // the end of the end says who is left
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
	between, statements, failed := pgBetween(account)
	if failed != nil {
		return failed
	}
	if s.do(ctx, append(statements, statement, "DROP ROLE "+pgName(between))...) != nil {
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
// nothing of that is left anywhere, also when the account itself is still there.
func (d PostgreSQL) clear(ctx context.Context, t Target, s pgSession, account, oid string) (bare bool, err error) {
	// The server knows in which databases there is something that has to do with an account. Every time they
	// come in another order: when there is no time for all of them, it is not always the same that are left.
	places, err := s.column(ctx, `SELECT datname FROM pg_database WHERE oid IN (SELECT dbid FROM pg_shdepend WHERE refclassid = 'pg_authid'::regclass AND refobjid = $1::oid)
		OR datname IN (SELECT database FROM pg_prepared_xacts WHERE owner = $2::text) OR datname = current_database() ORDER BY random()`, oid, account)
	if err != nil {
		return false, err
	}
	var left error
	way := pgSay
	for _, name := range places {
		err := d.forget(ctx, t, name, account, oid, way)
		if err != nil && left == nil {
			left = fmt.Errorf("something of it is left in %s: %w", name, err)
		}
		if pgWaited(err) {
			way = pgSaySoon
		}
	}
	if left != nil {
		return false, left
	}
	if err := d.past(ctx, t, s, d.main(t), account, "DROP ROLE IF EXISTS "+pgName(account), pgEnd); err != nil {
		if of := s.leave(ctx, account, oid); of != "" {
			return false, fmt.Errorf("its name is still there, and it is a member of %s: %w", of, err)
		}
		return true, fmt.Errorf("its name is still there: %w", err)
	}
	return true, nil
}

// leave takes an account out of the roles that others let it into. It says which one is left.
func (s pgSession) leave(ctx context.Context, account, oid string) string {
	const in = `SELECT quote_ident(pg_get_userbyid(roleid)), quote_ident(pg_get_userbyid(grantor)) FROM pg_auth_members WHERE member = $1::oid ORDER BY 1, 2`
	all, _ := s.rows(ctx, 2, in, oid)
	for _, one := range all {
		// From version 16 on that is taken back in the name of whoever did it; until then only a superuser may say a name.
		if leave := "REVOKE " + one[0] + " FROM " + pgName(account); s.do(ctx, leave+" GRANTED BY "+one[1]+" CASCADE") != nil {
			_ = s.do(ctx, leave+" CASCADE")
		}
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
	if e := (*pgconn.PgError)(nil); errors.As(left, &e) && e.Code == "53200" { // too much for one go
		err = errors.Join(err, s.piecemeal(ctx, oid))
		if left = d.past(ctx, t, s, database, account, "DROP OWNED BY "+pgName(account), way); left == nil {
			return prepared
		}
	} else if pgWaited(left) {
		// Somebody uses some of it. The server deletes in the order in which things were made, so whatever
		// came after that would stay too, however much it is: the rest goes piece by piece.
		err = errors.Join(err, s.piecemeal(ctx, oid))
	}
	if err = errors.Join(prepared, err); err != nil {
		return errors.Join(left, err)
	}
	if len(may) > 0 {
		return fmt.Errorf("%w. Until that is gone it goes on with rights that others gave it, such as on %s", left, may[0])
	}
	return fmt.Errorf("%w. Until that is gone it stays there, without any rights", left)
}

// strip takes from an account what it may do in this database, one thing after the other. It says what is left.
// From here on this session waits for nobody, but passes over what others hold: that can be very much.
func (s pgSession) strip(ctx context.Context, account, oid string) ([]string, error) {
	const may = `SELECT DISTINCT COALESCE(word, upper(type)) || ' ' || identity, objid::int8 FROM pg_shdepend, LATERAL pg_identify_object(classid, objid, 0) LEFT JOIN (VALUES ('table', 'TABLE'), ('view', 'TABLE'),
			('materialized view', 'TABLE'), ('foreign table', 'TABLE'), ('sequence', 'SEQUENCE'), ('schema', 'SCHEMA'), ('function', 'ROUTINE'), ('procedure', 'ROUTINE'), ('aggregate', 'ROUTINE'),
			('type', 'TYPE'), ('language', 'LANGUAGE'), ('large object', 'LARGE OBJECT'), ('foreign-data wrapper', 'FOREIGN DATA WRAPPER'), ('server', 'FOREIGN SERVER'),
			('database', 'DATABASE'), ('tablespace', 'TABLESPACE'), ('parameter ACL', 'PARAMETER')) kind(type, word) USING (type)
		WHERE refclassid = 'pg_authid'::regclass AND refobjid = $1::oid AND deptype = 'a' AND dbid IN (0, (SELECT oid FROM pg_database WHERE datname = current_database())) ORDER BY 2`
	things := func() ([]string, error) {
		rows, err := s.rows(ctx, 2, may, oid)
		out := make([]string, len(rows))
		for i, one := range rows {
			out[i] = one[0]
		}
		return out, err
	}
	all, err := things()
	if err != nil {
		return nil, err
	}
	if err := s.do(ctx, "SET lock_timeout = 1"); err != nil {
		return nil, err
	}
	take := func(what []string) error {
		statements := make([]string, len(what))
		for i, one := range what {
			statements[i] = "REVOKE ALL ON " + one + " FROM " + pgName(account) + " CASCADE"
		}
		return s.do(ctx, statements...)
	}
	// The oldest first, many at a time: these are what it was given when it was made.
	var held []string
	ends := time.Now().Add(pgStrips)
	for some := range slices.Chunk(all, 100) {
		if time.Now().After(ends) || take(some) != nil {
			held = append(held, some...)
		}
	}
	if len(held) > 100 { // not the same ones each time, if there is no time for all
		rest := held[100:]
		mathrand.Shuffle(len(rest), func(i, j int) { rest[i], rest[j] = rest[j], rest[i] })
	}
	ends = time.Now().Add(pgStrips)
	for i := 0; i < len(held) && time.Now().Before(ends); i++ {
		_ = take(held[i : i+1])
	}
	return things()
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
	end          bool   // end the transactions that have changed the very same thing
	each, atMost string // how long to wait for one of them, and for all, in milliseconds
}

var (
	pgEnd = pgWay{true, pgWaitsLess, "5000"}
	pgSay = pgWay{false, pgWaitsLess, "60000"}
	// One database after the other: when somebody was in the way in one, there is less time for the next.
	pgSaySoon = pgWay{false, "300", "60000"}
)

// pgStrips is how long strip may take for all, and then for what was held.
const pgStrips = time.Second

// past runs a statement about an account that others can keep waiting. When they do, it says who they are,
// and can end their transactions if these have changed the very same thing, which is the account or who may
// act as it. Those that only use something of it can be of people who have nothing to do with its end.
func (d PostgreSQL) past(ctx context.Context, t Target, s pgSession, database, account, statement string, way pgWay) error {
	if err := s.do(ctx, "SET lock_timeout = "+way.each, "SET statement_timeout = "+way.atMost); err != nil {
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
		return err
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
				err = fmt.Errorf("a transaction that is not finished uses it, that of %s: %w", strings.Join(who, ", "), errors.Join(err, why))
			}
			return err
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
func (s pgSession) piecemeal(ctx context.Context, oid string) error {
	for after := "0"; ; {
		all, err := s.column(ctx, `SELECT oid::text FROM pg_largeobject_metadata WHERE lomowner = $1::oid AND oid > $2::oid ORDER BY pg_largeobject_metadata.oid LIMIT 1000`, oid, after)
		if err != nil {
			return err
		}
		if len(all) == 0 {
			break
		}
		if s.do(ctx, "SELECT count(lo_unlink(o)) FROM unnest('{"+strings.Join(all, ",")+"}'::oid[]) o") != nil {
			for _, one := range all {
				_ = s.do(ctx, "SELECT lo_unlink("+one+")")
			}
		}
		after = all[len(all)-1]
	}
	// The newest first: what was made later can need what was there before.
	for before := "4294967296"; ; {
		all, err := s.rows(ctx, 3, `SELECT objid::text, i.type, i.identity FROM pg_shdepend, LATERAL pg_identify_object(classid, objid, 0) i
			WHERE refclassid = 'pg_authid'::regclass AND refobjid = $1::oid AND deptype = 'o' AND dbid = (SELECT oid FROM pg_database WHERE datname = current_database()) AND objid::int8 < $2::int8
				AND i.type IN ('table', 'view', 'materialized view', 'sequence', 'function', 'procedure', 'aggregate', 'type', 'schema') ORDER BY objid::int8 DESC LIMIT 100`, oid, before)
		if err != nil || len(all) == 0 {
			return err
		}
		statements := make([]string, len(all))
		for i, one := range all {
			statements[i] = "DROP " + strings.ToUpper(one[1]) + " IF EXISTS " + one[2]
		}
		if s.do(ctx, statements...) != nil {
			for _, one := range statements {
				_ = s.do(ctx, one)
			}
		}
		before = all[len(all)-1][0]
	}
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
func (s pgSession) cut(ctx context.Context, account, oid string) error {
	var why error
	for try := 0; ; try++ {
		n, err := s.one(ctx, `SELECT count(*)::text FROM pg_stat_activity WHERE usesysid = $1::oid`, oid)
		if err != nil || n == "0" {
			return err
		}
		if try == 20 {
			return errors.Join(fmt.Errorf("%s connections of %s do not end", n, account), why)
		}
		why = s.as(ctx, account, pgTerminate(oid))
		select {
		case <-ctx.Done():
			return ctx.Err()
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
