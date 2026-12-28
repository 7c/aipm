package driver

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Redis makes accounts on Redis 6.2 and later, and on Valkey.
type Redis struct{}

func (Redis) Kind() string    { return "redis" }
func (Redis) Title() string   { return "Redis or Valkey" }
func (Redis) Example() string { return "cache1.example.com:6379" }

func (Redis) LoginFields() []Field {
	return append([]Field{
		{Name: "user", Title: "Admin user", Help: "Without one it is default, whose password is requirepass"},
		{Name: "password", Title: "Password", Secret: true, Required: true},
	}, encryptionFields()...)
}

func (d Redis) Login(v Values) (Values, error) {
	out, err := Fill(d.LoginFields(), v)
	if err != nil {
		return nil, err
	}
	return out, checkEncryption(out)
}

func (Redis) Connects(v Values) string { return connects(v) }

func (Redis) Key([]byte) (login Values, letIn string) { return nil, "" }

// Redis writes all its users into a file or none. With a new password the temporary ones would go
// there too, and be back after the next start of the server. Without it, the old password would be.
func (Redis) NewPassword(Values) (Values, error)          { return nil, ErrNoPassword }
func (Redis) Renew(context.Context, Target, Values) error { return ErrNoPassword }

func (Redis) Address(a string) (string, error) {
	return hostPort(a, "6379", "cache1.example.com or cache1.example.com:6379")
}

var redisLevels = []Choice{{"read", "Read"}, {"write", "Read and write"}}

func (Redis) RightsFields() []Field {
	return []Field{
		{Name: "level", Title: "What it may do", Required: true, Choices: redisLevels},
		{Name: "keys", Title: "Keys", Required: true, Help: "Names with commas in between. A * at the end stands for everything that begins like this, such as shop:*"},
		{Name: "names", Title: "Look for keys", Choices: []Choice{{"yes", "It may list the names of all keys, also of others"}, {"no", "It has to know the names"}},
			Help: "Redis cannot list only some of them. Without a choice it has to know the names"},
	}
}

func (Redis) CeilingFields() []Field {
	return []Field{
		{Name: "level", Title: "The most a package may give", Required: true, Choices: redisLevels},
		{Name: "keys", Title: "In these keys", Required: true, Help: "Names with commas in between. A * at the end stands for everything that begins like this, such as shop:*"},
		{Name: "names", Title: "List the names of all keys", Choices: []Choice{{"yes", "Allowed"}, {"no", "Not allowed"}}},
	}
}

// Redis has more signs with a meaning in patterns, and they are not taken: what a person reads here
// is what it means.
var redisKeys = regexp.MustCompile(`^([A-Za-z0-9_.:/@{}#=+-]+\*?|\*)$`)

func redisList(text string) ([]string, error) {
	var out []string
	for _, name := range strings.Split(text, ",") {
		name = strings.TrimSpace(name)
		if name == "" || slices.Contains(out, name) {
			continue
		}
		if len(name) > 200 || !redisKeys.MatchString(name) {
			return nil, fmt.Errorf("%q cannot be used for keys: letters, numbers and _.:/@{}#=+- and a * only at the end", name)
		}
		out = append(out, name)
	}
	if len(out) == 0 {
		return nil, errors.New("say which keys")
	}
	if len(out) > 100 {
		return nil, errors.New("these are more than 100 keys")
	}
	return out, nil
}

func redisFill(fields []Field, v Values) (Values, error) {
	out, err := Fill(fields, v)
	if err != nil {
		return nil, err
	}
	list, err := redisList(out["keys"])
	if err != nil {
		return nil, err
	}
	out["keys"] = strings.Join(list, ", ")
	return out, nil
}

func (d Redis) Rights(v Values) (Values, error)  { return redisFill(d.RightsFields(), v) }
func (d Redis) Ceiling(v Values) (Values, error) { return redisFill(d.CeilingFields(), v) }

func (Redis) Within(rights, ceiling Values) error {
	rank := func(level string) int {
		return slices.IndexFunc(redisLevels, func(c Choice) bool { return c.Value == level })
	}
	if n, most := rank(rights["level"]), rank(ceiling["level"]); n < 0 || n > most {
		return fmt.Errorf("%q is more than %q", rights["level"], ceiling["level"])
	}
	if rights["names"] == "yes" && ceiling["names"] != "yes" {
		return errors.New("listing the names of all keys is not allowed here")
	}
	allowed, err := redisList(ceiling["keys"])
	if err != nil {
		return err
	}
	list, err := redisList(rights["keys"])
	if err != nil {
		return err
	}
	for _, keys := range list {
		if !slices.ContainsFunc(allowed, func(a string) bool {
			begin, all := strings.CutSuffix(a, "*")
			return a == keys || all && strings.HasPrefix(strings.TrimSuffix(keys, "*"), begin)
		}) {
			return fmt.Errorf("the keys %s are not among those allowed", keys)
		}
	}
	return nil
}

func (Redis) Gives(v Values) []string {
	list, _ := redisList(v["keys"])
	which := make([]string, len(list))
	for i, keys := range list {
		if begin, all := strings.CutSuffix(keys, "*"); keys == "*" {
			which[i] = "every key"
		} else if all {
			which[i] = "the keys that begin with " + begin
		} else {
			which[i] = "the key " + keys
		}
	}
	var out []string
	switch v["level"] {
	case "read":
		out = append(out, "Read "+inWords(which)+", in every database of the server")
	case "write":
		out = append(out, "Read, change and delete "+inWords(which)+", in every database of the server")
	}
	if v["names"] == "yes" {
		out = append(out, "List the names of all keys of the server, also of those that it cannot read")
	}
	return out
}

/* ---- what an account may call ---- */

// An account gets the commands that are named here, as far as the server has them, and never a whole
// category: with every version and module others come into those. Each of these stays within the keys
// that it is given. Missing on purpose are scripts and functions, in which there were holes that led
// out of the server, SORT, which read other keys until version 7, messages and searches, which go
// past the names of keys, and whatever is about the server itself.
var (
	redisRead = strings.Fields(`get mget strlen getrange substr getbit bitcount bitpos bitfield_ro lcs exists type ttl pttl expiretime pexpiretime touch dump
		object|encoding object|freq object|idletime object|refcount
		hget hmget hgetall hexists hkeys hvals hlen hstrlen hrandfield hscan httl hpttl hexpiretime hpexpiretime
		lrange llen lindex lpos smembers sismember smismember scard srandmember sinter sintercard sunion sdiff sscan
		zrange zrangebyscore zrangebylex zrevrange zrevrangebyscore zrevrangebylex zscore zmscore zcard zcount zlexcount zrank zrevrank zrandmember
		zinter zintercard zunion zdiff zscan xrange xrevrange xlen xread xpending xinfo|stream xinfo|groups xinfo|consumers pfcount
		geohash geopos geodist georadius_ro georadiusbymember_ro geosearch sort_ro
		json.get json.mget json.type json.arrlen json.arrindex json.objkeys json.objlen json.strlen json.resp`)
	redisWrite = strings.Fields(`set setnx setex psetex mset msetnx append incr decr incrby decrby incrbyfloat getset getdel getex setrange setbit bitop bitfield
		del unlink expire pexpire expireat pexpireat persist rename renamenx copy move
		hset hsetnx hmset hincrby hincrbyfloat hdel hexpire hpexpire hexpireat hpexpireat hpersist hgetdel hgetex hsetex
		lpush rpush lpushx rpushx lpop rpop lrem lset linsert ltrim lmove rpoplpush blmove brpoplpush blpop brpop lmpop blmpop
		sadd srem spop smove sinterstore sunionstore sdiffstore
		zadd zincrby zrem zpopmin zpopmax bzpopmin bzpopmax zmpop bzmpop zremrangebyrank zremrangebyscore zremrangebylex zrangestore zinterstore zunionstore zdiffstore
		xadd xdel xtrim xack xclaim xautoclaim xreadgroup xgroup|create xgroup|createconsumer xgroup|delconsumer xgroup|destroy xgroup|setid
		pfadd pfmerge geoadd geosearchstore georadius georadiusbymember
		json.set json.merge json.mset json.del json.forget json.clear json.toggle json.numincrby json.nummultby json.strappend json.arrappend json.arrinsert json.arrpop json.arrtrim`)
	redisNames   = strings.Fields(`scan randomkey dbsize`)
	redisAlways  = strings.Fields(`multi exec discard watch unwatch auth hello ping echo quit select command`)
	redisClients = strings.Fields(`client|id client|getname client|setname client|setinfo client|reply`)
)

// has names every command of the server, with those that have a part, such as object|encoding.
func (s redisSession) commands() (map[string]bool, error) {
	out := map[string]bool{}
	groups, err := s.list("ACL", "CAT")
	if err != nil {
		return nil, err
	}
	for _, group := range groups {
		all, err := s.list("ACL", "CAT", group)
		if err != nil {
			return nil, err
		}
		for _, name := range all {
			out[strings.ToLower(name)] = true
		}
	}
	return out, nil
}

// rules are the words after ACL SETUSER that give an account its rights.
func (s redisSession) rules(rights Values) ([]string, error) {
	there, err := s.commands()
	if err != nil {
		return nil, err
	}
	wanted := slices.Concat(redisAlways, redisClients, redisRead)
	if rights["level"] == "write" {
		wanted = append(wanted, redisWrite...)
	}
	if rights["names"] == "yes" {
		wanted = append(wanted, redisNames...)
	}
	keys, err := redisList(rights["keys"])
	if err != nil {
		return nil, err
	}
	out := []string{"resetkeys", "resetchannels", "-@all"}
	for _, k := range keys {
		out = append(out, "~"+k)
	}
	for _, c := range wanted {
		// Version 6 does not name the parts of a command, but takes them.
		whole, _, part := strings.Cut(c, "|")
		if there[c] || part && s.major < 7 && there[whole] {
			out = append(out, "+"+c)
		}
	}
	if !slices.Contains(out, "+get") {
		return nil, errors.New("the server does not say which commands it has")
	}
	return out, nil
}

/* ---- on the server ---- */

type redisSession struct {
	*resp
	user  string
	major int
}

func (Redis) open(ctx context.Context, t Target) (redisSession, error) {
	var none redisSession
	secure, open, err := encryption(t)
	if err != nil {
		return none, err
	}
	conn, err := dialBounded(ctx, "tcp", t.Address)
	if err != nil {
		return none, err
	}
	if !open {
		// One that speaks without encryption waits for the end of a line that never comes.
		hurry, stop := context.WithTimeout(ctx, 10*time.Second)
		defer stop()
		c := tls.Client(conn, secure)
		if err := c.HandshakeContext(hurry); err != nil {
			conn.Close()
			var strange tls.RecordHeaderError
			if errors.As(err, &strange) || errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
				return none, errNoEncryption
			}
			return none, err
		}
		conn = c
	}
	s := redisSession{resp: newResp(ctx, conn), user: t.Login["user"]}
	if s.user == "" {
		s.user = "default"
	}
	if err := s.hello(t.Login["password"]); err != nil {
		s.close()
		return none, err
	}
	return s, nil
}

var redisVersion = regexp.MustCompile(`^(\d{1,3})\.(\d{1,3})\.`)

// hello signs in, and looks whether this is a server that the driver can work with.
func (s *redisSession) hello(password string) error {
	answer, err := s.call("HELLO", "2", "AUTH", s.user, password)
	var said redisError
	switch {
	case errors.As(err, &said) && said.code == "WRONGPASS":
		return errors.New("the server does not take this user with this password")
	case errors.As(err, &said) && strings.Contains(string(said.text), "without any password"):
		return errors.New("this server has no password, so everybody may do everything there: set one first")
	case errors.As(err, &said): // not repeated: an old server repeats what it was sent, and with it the password
		return errors.New("the server does not take this way to sign in: it has to be Redis 6.2 at least, or Valkey")
	case err != nil:
		return err
	}
	about := map[string]string{}
	if fields, ok := answer.([]any); ok {
		for i := 0; i+1 < len(fields); i += 2 {
			name, _ := fields[i].(string)
			about[name], _ = fields[i+1].(string)
		}
	}
	m := redisVersion.FindStringSubmatch(about["version"])
	if m == nil {
		return errors.New("the server does not say which version it has")
	}
	s.major, _ = strconv.Atoi(m[1])
	if minor, _ := strconv.Atoi(m[2]); s.major < 6 || s.major == 6 && minor < 2 {
		return fmt.Errorf("this is version %s: it has to be 6.2 at least", about["version"])
	}
	if mode := about["mode"]; mode != "standalone" {
		return fmt.Errorf("this server works as %s: each of its machines has accounts of its own, and the vault can only make them on one that stands alone", OneLine(mode))
	}
	if role := about["role"]; role != "master" {
		return errors.New("this server is a copy of another one: give the address of the main one")
	}
	return nil
}

// there says whether an account is there.
func (s redisSession) there(account string) (bool, error) {
	all, err := s.list("ACL", "USERS")
	return slices.Contains(all, account), err
}

// connections counts those of each account.
func (s redisSession) connections() (map[string]int, error) {
	text, err := s.text("CLIENT", "LIST")
	if err != nil {
		return nil, err
	}
	out := map[string]int{}
	for _, line := range strings.Split(text, "\n") {
		for _, field := range strings.Fields(line) {
			if user, ok := strings.CutPrefix(field, "user="); ok {
				out[user]++
			}
		}
	}
	if out[s.user] == 0 { // the vault's own one has to be among them
		return nil, errors.New("the server does not say who is connected")
	}
	return out, nil
}

func (d Redis) Create(ctx context.Context, t Target, account string, rights Values, _ time.Time) (Values, error) {
	if err := ours(account); err != nil {
		return nil, err
	}
	rights, err := d.Rights(rights)
	if err != nil {
		return nil, err
	}
	s, err := d.open(ctx, t)
	if err != nil {
		return nil, err
	}
	defer s.close()
	if there, err := s.there(account); err != nil {
		return nil, err
	} else if there {
		return nil, fmt.Errorf("the account %s is there already", account)
	}
	rules, err := s.rules(rights)
	if err != nil {
		return nil, err
	}
	secret, err := password()
	if err != nil {
		return nil, err
	}
	hash := sha256.Sum256([]byte(secret))
	if err := s.do(append([]string{"ACL", "SETUSER", account, "reset", "on", "#" + hex.EncodeToString(hash[:])}, rules...)...); err != nil {
		return nil, err
	}
	host, port, _ := net.SplitHostPort(t.Address)
	address := url.URL{Scheme: "rediss", User: url.UserPassword(account, secret), Host: t.Address, Path: "/0"}
	if t.Login["tls"] == unchecked {
		address.Scheme = "redis"
	}
	return Values{"host": host, "port": port, "user": account, "password": secret, "keys": rights["keys"], "url": address.String()}, nil
}

// End locks the account, cuts its connections, removes it and looks whether it is gone.
func (d Redis) End(ctx context.Context, t Target, account string, _ Values) error {
	if err := ours(account); err != nil {
		return err
	}
	s, err := d.open(ctx, t)
	if err != nil {
		return err
	}
	defer s.close()
	there, err := s.there(account)
	if err != nil {
		return err
	}
	if there {
		if err := s.do("ACL", "SETUSER", account, "off", "resetpass", "resetkeys", "resetchannels", "-@all"); err != nil {
			return err
		}
	}
	for try := 0; ; try++ {
		all, err := s.connections()
		if err != nil {
			return err
		}
		if all[account] == 0 {
			break
		}
		if try == 40 {
			return fmt.Errorf("%d connections of %s do not end", all[account], account)
		}
		if _, err := s.call("CLIENT", "KILL", "USER", account); err != nil {
			return err
		}
		if err := s.wait(100 * time.Millisecond); err != nil {
			return err
		}
	}
	if there {
		if _, err := s.call("ACL", "DELUSER", account); err != nil {
			return err
		}
	}
	if left, err := s.there(account); err != nil {
		return err
	} else if left {
		return fmt.Errorf("the account %s is still there", account)
	}
	return nil
}

// Check looks for everything that Create and End need, with an account that nobody can use.
func (d Redis) Check(ctx context.Context, t Target) error {
	s, err := d.open(ctx, t)
	if err != nil {
		return err
	}
	defer s.close()
	secret, err := password()
	if err != nil {
		return err
	}
	trial := Prefix + "check_" + strings.ToLower(secret[:12])
	rules, err := s.rules(Values{"level": "write", "keys": trial, "names": "yes"})
	if err != nil {
		return fmt.Errorf("it cannot see what this server can do: %w", err)
	}
	if err := s.do(append([]string{"ACL", "SETUSER", trial, "reset", "off"}, rules...)...); err != nil {
		return fmt.Errorf("it cannot make an account: %w", err)
	}
	_, cut := s.call("CLIENT", "KILL", "USER", trial)
	_, seen := s.connections()
	if _, err := s.call("ACL", "DELUSER", trial); err != nil {
		return fmt.Errorf("it cannot remove the account %s that it made to try: %w", trial, err)
	}
	if err := errors.Join(cut, seen); err != nil {
		return fmt.Errorf("it cannot see and cut connections: %w", err)
	}
	return nil
}

func (d Redis) List(ctx context.Context, t Target) ([]Account, error) {
	s, err := d.open(ctx, t)
	if err != nil {
		return nil, err
	}
	defer s.close()
	all, err := s.list("ACL", "USERS")
	if err != nil {
		return nil, err
	}
	connections, err := s.connections()
	if err != nil {
		return nil, err
	}
	var out []Account
	for _, name := range all {
		if strings.HasPrefix(name, Prefix) {
			out = append(out, Account{Name: name, Connections: connections[name]})
		}
	}
	return out, nil
}
