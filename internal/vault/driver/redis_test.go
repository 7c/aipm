package driver

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestAddressesOfRedis(t *testing.T) {
	for in, want := range map[string]string{"cache1.example.com": "cache1.example.com:6379", "cache1.example.com:6380": "cache1.example.com:6380", "2001:db8::7": "[2001:db8::7]:6379"} {
		if got, err := (Redis{}).Address(in); err != nil || got != want {
			t.Errorf("%q: %q %v, want %q", in, got, err, want)
		}
	}
	if _, err := (Redis{}).Address("rediss://default:S3cret@cache1.example.com/0"); err == nil || strings.Contains(err.Error(), "S3cret") {
		t.Errorf("a whole connection string: %v", err)
	}
}

func TestRightsOnRedis(t *testing.T) {
	d := Redis{}
	if got, err := d.Rights(Values{"level": "write", "keys": " shop:* , config,shop:* "}); err != nil || got["keys"] != "shop:*, config" {
		t.Fatalf("%v %v", got, err)
	}
	for name, in := range map[string]Values{
		"no keys":            {"level": "read"},
		"no level":           {"keys": "shop:*"},
		"only commas":        {"level": "read", "keys": " , ,"},
		"a * in the middle":  {"level": "read", "keys": "shop:*:x"},
		"other patterns":     {"level": "read", "keys": "shop:[a-z]"},
		"a question mark":    {"level": "read", "keys": "shop:?"},
		"a sign that hides":  {"level": "read", "keys": `shop\:x`},
		"a space":            {"level": "read", "keys": "shop: +@all"},
		"another line":       {"level": "read", "keys": "shop:\r\nFLUSHALL"},
		"a level of its own": {"level": "own", "keys": "shop:*"},
	} {
		if got, err := d.Rights(in); err == nil {
			t.Errorf("%s: taken as %v", name, got)
		}
	}
	if _, err := d.Ceiling(Values{"level": "read"}); err == nil {
		t.Error("a ceiling for no keys")
	}
	ceiling, err := d.Ceiling(Values{"level": "read", "keys": "shop:*, config"})
	if err != nil {
		t.Fatal(err)
	}
	for says, rights := range map[string]Values{
		"":               {"level": "read", "keys": "shop:*, shop:eu:*, shop:x, config", "names": "no"},
		`"write" is mor`: {"level": "write", "keys": "shop:*"},
		"keys sho* are":  {"level": "read", "keys": "shop:*, sho*"},
		"keys config*":   {"level": "read", "keys": "config*"},
		"keys * are":     {"level": "read", "keys": "*"},
		"names of all":   {"level": "read", "keys": "shop:*", "names": "yes"},
	} {
		if err := d.Within(rights, ceiling); (err == nil) != (says == "") || err != nil && !strings.Contains(err.Error(), says) {
			t.Errorf("%v: %v", rights, err)
		}
	}
	if err := d.Within(Values{"level": "write", "keys": "*", "names": "yes"}, Values{"level": "write", "keys": "*", "names": "yes"}); err != nil {
		t.Errorf("everything: %v", err)
	}
	for want, in := range map[string]Values{
		"Read the keys that begin with shop: and the key config, in every database of the server":                                                         {"level": "read", "keys": "shop:*, config"},
		"Read, change and delete every key, in every database of the server, List the names of all keys of the server, also of those that it cannot read": {"level": "write", "keys": "*", "names": "yes"},
	} {
		if got := strings.Join(d.Gives(in), ", "); got != want {
			t.Errorf("%v:\n got %s\nwant %s", in, got, want)
		}
	}
}

func TestTheDriverOfRedisTouchesOnlyAccountsOfTheVault(t *testing.T) {
	nowhere := Target{Address: "127.0.0.1:1", Login: Values{"password": "x"}}
	for _, account := range []string{"default", "", "aipm_", "aipm_x allkeys", "aipm_" + strings.Repeat("x", 40)} {
		if err := (Redis{}).End(bg, nowhere, account, nil); err == nil || !strings.Contains(err.Error(), "not an account of the vault") {
			t.Errorf("ending %q: %v", account, err)
		}
		if _, err := (Redis{}).Create(bg, nowhere, account, Values{"level": "read", "keys": "x"}, soon()); err == nil || !strings.Contains(err.Error(), "not an account of the vault") {
			t.Errorf("making %q: %v", account, err)
		}
	}
}

/* ---- servers in the wrong hands ---- */

// asked reads what a client of Redis sends, one question after the other.
func asked(in *bufio.Reader) ([]string, error) {
	var n int
	if _, err := fmt.Fscanf(in, "*%d\r\n", &n); err != nil {
		return nil, err
	}
	out := make([]string, n)
	for i := range out {
		var size int
		if _, err := fmt.Fscanf(in, "$%d\r\n", &size); err != nil {
			return nil, err
		}
		b := make([]byte, size+2)
		if _, err := io.ReadFull(in, b); err != nil {
			return nil, err
		}
		out[i] = string(b[:size])
	}
	return out, nil
}

// hello is how a server begins.
func helloAs(version, mode, role string) string {
	out := "*14\r\n"
	for _, s := range []string{"server", "redis", "version", version} {
		out += fmt.Sprintf("$%d\r\n%s\r\n", len(s), s)
	}
	out += "$5\r\nproto\r\n:2\r\n$2\r\nid\r\n:7\r\n"
	for _, s := range []string{"mode", mode, "role", role} {
		out += fmt.Sprintf("$%d\r\n%s\r\n", len(s), s)
	}
	return out + "$7\r\nmodules\r\n*0\r\n"
}

func TestWhoeverIsOnTheWayGetsNoAdminPasswordOfRedis(t *testing.T) {
	right, wrong := issue(t, nil, nil), issue(t, nil, nil)
	for name, c := range map[string]struct {
		tls, certificate string
		as               *identity
		gets             bool
		says             string
	}{
		"nothing chosen, without encryption":  {"", "", nil, false, "no encryption"},
		"nothing chosen, with its own":        {"", "", &wrong, false, fingerprint(wrong.cert)},
		"checked, without encryption":         {"checked", "", nil, false, "no encryption"},
		"something that there is not":         {"prefer", "", nil, false, "no encryption"},
		"another fingerprint":                 {"", fingerprint(right.cert), &wrong, false, "another one than you entered"},
		"the server that the owner means":     {"", fingerprint(right.cert), &right, true, "old server"},
		"the owner said that nobody is there": {"unchecked", "", nil, true, "old server"},
	} {
		got := make(chan string, 4)
		address := listen(t, func(conn net.Conn) {
			var c2 net.Conn = conn
			if c.as != nil {
				c2 = tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{c.as.cert.Raw}, PrivateKey: c.as.key}}})
			}
			in := bufio.NewReader(c2)
			if first, err := in.Peek(1); err == nil && first[0] != '*' {
				_, _ = c2.Write([]byte("-ERR unknown command\r\n"))
				return
			}
			words, err := asked(in)
			if err != nil {
				return
			}
			got <- strings.Join(words, " ")
			_, _ = c2.Write([]byte("-ERR unknown command `HELLO`, with args beginning with: `2`, `AUTH`, `vaultadmin`, `S3cret-Admin-Pass`, \r\n")) // as version 5 does
		})
		err := Redis{}.Check(bg, Target{Address: address, Login: Values{"user": "vaultadmin", "password": "S3cret-Admin-Pass", "tls": c.tls, "certificate": c.certificate}})
		if says := strings.Replace(c.says, "old server", "Redis 6.2 at least", 1); err == nil || strings.Contains(err.Error(), "S3cret") || !strings.Contains(err.Error(), says) {
			t.Errorf("%s: %v, want %q", name, err, says)
		}
		select {
		case p := <-got:
			if !c.gets || p != "HELLO 2 AUTH vaultadmin S3cret-Admin-Pass" {
				t.Errorf("%s: it got %q", name, p)
			}
		case <-time.After(100 * time.Millisecond):
			if c.gets {
				t.Errorf("%s: it got nothing (%v)", name, err)
			}
		}
	}
}

func TestAHostileRedis(t *testing.T) {
	fine := helloAs("7.4.1", "standalone", "master")
	for says, answers := range map[string][]string{
		"cannot be understood":                   {"HTTP/1.1 400 Bad Request\r\n\r\n"},
		"which version":                          {"*0\r\n"},
		"this is version 6.0.9":                  {helloAs("6.0.9", "standalone", "master")},
		"works as cluster":                       {helloAs("7.4.1", "cluster", "master")},
		"works as sentinel":                      {helloAs("7.4.1", "sentinel", "master")},
		"a copy of another one":                  {helloAs("7.4.1", "standalone", "replica")},
		"with this password":                     {"-WRONGPASS invalid username-password pair or user is disabled.\r\n"},
		"has no password":                        {"-ERR AUTH <password> called without any password configured for the default user. Are you sure your configuration is correct?\r\n"},
		"more than it can have to say":           {fine, "$2000000000\r\n"},
		"more than it can have to say ":          {fine, "*2000000000\r\n" + strings.Repeat("*1\r\n", 100)},
		"more than it can have to say  ":         {fine, "*2000000000\r\n" + strings.Repeat(":1\r\n", 1<<17)},
		"ended the connection":                   {fine, "*3\r\n$4\r\nread"},
		"cannot be understood ":                  {fine, "*1\r\n:5\r\n"},
		"cannot be understood  ":                 {fine, "+" + strings.Repeat("x", 10000)},
		"cannot be understood   ":                {fine, "$-7\r\n"},
		"cannot be understood    ":               {fine, "\r\n"},
		"does not say which commands it has":     {fine, "*0\r\n"},
		"no permission to run the 'acl' command": {fine, "-NOPERM this user has no permission to run the 'acl' command\r\n"},
	} {
		address := listen(t, func(c net.Conn) {
			in := bufio.NewReader(c)
			for _, a := range answers {
				if _, err := asked(in); err != nil {
					return
				}
				_, _ = c.Write([]byte(a))
			}
			_ = c.(*net.TCPConn).CloseWrite()
			_, _ = io.Copy(io.Discard, in)
		})
		target := Target{Address: address, Login: Values{"password": "p", "tls": "unchecked"}}
		ctx, stop := context.WithTimeout(bg, 20*time.Second)
		if err := apart(Redis{}).Check(ctx, target); err == nil || strings.Contains(err.Error(), "goroutine") || !strings.Contains(err.Error(), strings.TrimSpace(says)) {
			t.Errorf("want %q, got %v", says, err)
		}
		stop()
	}
}

// Whoever reads why something went wrong gets one reason, and not a guess beside it.
func TestWhenRedisDoesNotSayWhichAccountsItHas(t *testing.T) {
	address := listen(t, func(c net.Conn) {
		in := bufio.NewReader(c)
		for _, a := range []string{helloAs("7.4.1", "standalone", "master"), "-NOPERM this user has no permission to run the 'acl' command\r\n"} {
			if _, err := asked(in); err != nil {
				return
			}
			_, _ = c.Write([]byte(a))
		}
		_, _ = io.Copy(io.Discard, in)
	})
	target := Target{Address: address, Login: Values{"password": "p", "tls": "unchecked"}}
	_, making := Redis{}.Create(bg, target, Prefix+"shop_abcd2345", Values{"level": "read", "keys": "shop:*"}, time.Now().Add(time.Hour))
	for what, err := range map[string]error{"making": making, "ending": Redis{}.End(bg, target, Prefix+"shop_abcd2345", nil)} {
		if err == nil || !strings.Contains(err.Error(), "no permission") || strings.Contains(err.Error(), "there") {
			t.Errorf("%s: %v", what, err)
		}
	}
}

/* ---- against real servers: make test-redis ---- */

type redisClient struct {
	t *testing.T
	*resp
}

func redisLogin(target Target, user, password string) (*resp, error) {
	conn, err := net.DialTimeout("tcp", target.Address, 5*time.Second)
	if err != nil {
		return nil, err
	}
	if target.Login["tls"] != unchecked {
		conn = tls.Client(conn, &tls.Config{InsecureSkipVerify: true})
	}
	r := newResp(bg, conn)
	if err := r.do("AUTH", user, password); err != nil {
		r.close()
		return nil, err
	}
	return r, nil
}

func redisConnect(t *testing.T, target Target, user, password string) redisClient {
	t.Helper()
	r, err := redisLogin(target, user, password)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.close)
	return redisClient{t, r}
}

func (c redisClient) must(statements ...string) string {
	c.t.Helper()
	var last any
	for _, s := range statements {
		var err error
		if last, err = c.call(strings.Fields(s)...); err != nil {
			c.t.Fatalf("%s: %v", s, err)
		}
	}
	return fmt.Sprint(last)
}

func (c redisClient) mayNot(statements ...string) {
	c.t.Helper()
	for _, s := range statements {
		got, err := c.call(strings.Fields(s)...)
		if err == nil || !strings.Contains(err.Error(), "NOPERM") && !strings.Contains(err.Error(), "not allowed") {
			c.t.Errorf("it may not: %s (%v %v)", s, got, err)
		}
	}
}

func onEachRedis(t *testing.T, fn func(t *testing.T, target Target, root redisClient)) {
	list := os.Getenv("AIPM_TEST_REDIS")
	if list == "" {
		t.Skip("no test server: run make test-redis")
	}
	for i, a := range strings.Split(list, ",") {
		target := Target{Address: a, Login: Values{"password": os.Getenv("AIPM_TEST_REDIS_PASSWORD")}}
		err := Redis{}.Check(bg, target)
		if i == 0 { // the first one speaks without encryption
			if err == nil || !strings.Contains(err.Error(), "no encryption") {
				t.Fatalf("%s: %v", a, err)
			}
			target.Login["tls"] = unchecked
		} else if err == nil {
			t.Fatalf("%s: a certificate that nobody knows is taken", a)
		} else if target.Login["certificate"] = regexp.MustCompile(`([0-9A-F]{2}:){31}[0-9A-F]{2}`).FindString(err.Error()); target.Login["certificate"] == "" {
			t.Fatalf("%s: %v", a, err)
		}
		t.Run(a, func(t *testing.T) {
			root := redisConnect(t, target, "default", target.Login["password"])
			t.Cleanup(func() { // whatever a failed test left
				if all, _ := root.list("ACL", "USERS"); len(all) > 1 {
					_, _ = root.call(append([]string{"ACL", "DELUSER"}, slices.DeleteFunc(all, func(name string) bool { return name == "default" })...)...)
				}
			})
			root.must("FLUSHALL", "SET shop:1 one", "SET shop:2 two", "SET hr:1 salary", "SET config c", "HSET shop:h a 1", "RPUSH shop:list 3 1 2", "SET weight:1 9")
			fn(t, target, root)
			if got := root.must("ACL USERS"); got != "[default]" {
				t.Errorf("accounts are left: %s", got)
			}
		})
	}
}

func TestAnAccountOnARealRedis(t *testing.T) {
	onEachRedis(t, func(t *testing.T, target Target, root redisClient) {
		d, account, rights := apart(Redis{}), "aipm_web_shop_live0001", Values{"level": "read", "keys": "shop:*, config"}
		if err := d.Check(bg, target); err != nil {
			t.Fatalf("default can do everything: %v", err)
		}
		if err := d.End(bg, target, account, rights); err != nil {
			t.Fatalf("an account that is not there has ended: %v", err)
		}
		login, err := d.Create(bg, target, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		scheme := "rediss"
		if target.Login["tls"] == unchecked {
			scheme = "redis"
		}
		if login["user"] != account || login["host"]+":"+login["port"] != target.Address || len(login["password"]) < 24 || login["keys"] != rights["keys"] ||
			login["url"] != scheme+"://"+account+":"+login["password"]+"@"+target.Address+"/0" {
			t.Errorf("the login: user %q, host %q, port %q, keys %q", login["user"], login["host"], login["port"], login["keys"])
		}
		c := redisConnect(t, target, login["user"], login["password"])
		if got := c.must("GET shop:1"); got != "one" {
			t.Errorf("it reads %q", got)
		}
		c.must("GET config", "HGETALL shop:h", "LRANGE shop:list 0 -1", "TYPE shop:1", "TTL shop:1", "OBJECT ENCODING shop:1", "EXISTS shop:nothing", "SELECT 1", "SELECT 0", "PING", "ECHO hello", "CLIENT SETNAME import", "CLIENT ID", "COMMAND COUNT",
			"MULTI", "GET shop:1", "EXEC", "HELLO 2")
		c.mayNot("GET hr:1", "MGET shop:1 hr:1", "EXISTS hr:1", "GET configs", "SET shop:1 x", "DEL shop:1", "EXPIRE shop:1 1", "GETEX shop:1 EX 1", "GETSET shop:1 x", "HSET shop:h a 2",
			"SCAN 0", "KEYS *", "RANDOMKEY", "DBSIZE", "INFO", "CONFIG GET *", "FLUSHALL", "FLUSHDB", "ACL LIST", "ACL WHOAMI", "ACL SETUSER "+account+" on allkeys", "CLIENT LIST", "CLIENT KILL TYPE normal", "CLIENT TRACKING on BCAST",
			"DEBUG SLEEP 0", "MONITOR", "SHUTDOWN", "SAVE", "BGSAVE", "SLAVEOF NO ONE", "MODULE LIST", "EVAL return 0", "SCRIPT FLUSH", "SUBSCRIBE news", "PUBLISH news x", "MIGRATE x 1 shop:1 0 1", "SORT shop:list BY weight:* GET hr:*", "SWAPDB 0 1")
		// What reads other keys on the way. Before version 7 there is no such command.
		if got, err := c.call("SORT_RO", "shop:list", "BY", "weight:*", "GET", "hr:*"); err == nil {
			t.Errorf("it reads other keys by sorting: %v", got)
		}
		if there, err := d.List(bg, target); err != nil || !slices.Contains(there, Account{account, 1}) || len(there) != 1 {
			t.Errorf("the accounts of the vault: %v %v", there, err)
		}
		if _, err := d.Create(bg, target, account, rights, soon()); err == nil {
			t.Error("the same account twice")
		}
		if err := d.End(bg, target, account, rights); err != nil {
			t.Fatal(err)
		}
		if _, err := c.call("GET", "shop:1"); err == nil {
			t.Error("its connection goes on")
		}
		if _, err := redisLogin(target, login["user"], login["password"]); err == nil {
			t.Error("the login still works")
		}
	})
}

func TestWritingOnARealRedis(t *testing.T) {
	onEachRedis(t, func(t *testing.T, target Target, root redisClient) {
		d, account, rights := apart(Redis{}), "aipm_writes", Values{"level": "write", "keys": "shop:*", "names": "yes"}
		login, err := d.Create(bg, target, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		c := redisConnect(t, target, login["user"], login["password"])
		c.must("SET shop:3 three EX 100", "DEL shop:3", "HSET shop:h b 2", "LPUSH shop:list 4", "INCR shop:n", "XADD shop:s * a 1", "XGROUP CREATE shop:s g 0", "XREADGROUP GROUP g me COUNT 1 STREAMS shop:s >", "ZADD shop:z 1 a", "RENAME shop:2 shop:4",
			"SCAN 0", "DBSIZE", "MULTI", "SET shop:5 5", "EXEC")
		c.mayNot("SET hr:1 x", "RENAME shop:1 hr:2", "COPY hr:1 shop:9", "SMOVE hr:1 shop:9 x", "ZRANGESTORE hr:z shop:z 0 -1", "SINTERSTORE shop:9 hr:1", "FLUSHDB", "EVAL return 0", "KEYS *", "RESTORE shop:9 0 x", "CONFIG SET dir /tmp", "PUBLISH news x",
			"GEORADIUS shop:geo 1 1 1 km STORE hr:9", "BITOP AND hr:9 shop:1", "SORT shop:list STORE hr:9")
		if err := d.End(bg, target, account, rights); err != nil {
			t.Error(err)
		}
		if got := root.must("GET shop:5"); got != "5" {
			t.Errorf("what it wrote is there: %q", got)
		}
	})
}

// Newer servers have more kinds of values. Those that stay within their keys are given too.
func TestModulesOfARealRedis(t *testing.T) {
	onEachRedis(t, func(t *testing.T, target Target, root redisClient) {
		if _, err := root.call("JSON.SET", "hr:j", "$", `{"a":1}`); err != nil {
			t.Skipf("this server has none: %v", err)
		}
		root.must(`JSON.SET shop:j $ {"a":1}`, "FT.CREATE idx PREFIX 1 hr: SCHEMA name TEXT", "TS.CREATE hr:ts LABELS a 1")
		d, account, rights := apart(Redis{}), "aipm_modules", Values{"level": "write", "keys": "shop:*", "names": "yes"}
		login, err := d.Create(bg, target, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		c := redisConnect(t, target, login["user"], login["password"])
		c.must("JSON.GET shop:j $.a", `JSON.SET shop:j $.a 2`)
		c.mayNot("JSON.GET hr:j $.a", "JSON.MGET shop:j hr:j $.a", "JSON.SET hr:j $.a 2", "FT.SEARCH idx *", "FT._LIST", "TS.MGET FILTER a=1", "TS.RANGE hr:ts - +")
		if err := d.End(bg, target, account, rights); err != nil {
			t.Error(err)
		}
	})
}

// One that waits for something, or connects again and again, does not keep its account alive.
func TestAProgramThatHoldsOnToARealRedis(t *testing.T) {
	onEachRedis(t, func(t *testing.T, target Target, root redisClient) {
		d, account, rights := Redis{}, "aipm_again", Values{"level": "write", "keys": "shop:*"}
		login, err := d.Create(bg, target, account, rights, soon())
		if err != nil {
			t.Fatal(err)
		}
		waits := redisConnect(t, target, login["user"], login["password"])
		stopped := make(chan error, 1)
		go func() { _, err := waits.call("BLPOP", "shop:nothing", "30"); stopped <- err }()
		ctx, stop := context.WithCancel(bg)
		done := make(chan int)
		for range 8 {
			go func() {
				n := 0
				for ctx.Err() == nil {
					if c, err := redisLogin(target, login["user"], login["password"]); err == nil {
						n++
						_, _ = c.call("GET", "shop:1") // and it stays open
					}
				}
				done <- n
			}()
		}
		time.Sleep(300 * time.Millisecond)
		err = d.End(bg, target, account, rights)
		stop()
		n := 0
		for range 8 {
			n += <-done
		}
		if err != nil || n == 0 {
			t.Errorf("after %d connections: %v", n, err)
		}
		select {
		case err := <-stopped:
			if err == nil {
				t.Error("it got something")
			}
		case <-time.After(5 * time.Second):
			t.Error("it still waits")
		}
		if got := root.must("CLIENT LIST"); strings.Contains(got, account) {
			t.Errorf("connections are left: %s", got)
		}
	})
}

// The admin login need not be the one that may do everything.
func TestAnAdminOfRedisWithLessRights(t *testing.T) {
	onEachRedis(t, func(t *testing.T, target Target, root redisClient) {
		root.must("ACL SETUSER manager on >Manager-pass-1 -@all +acl +client +hello")
		t.Cleanup(func() { root.must("ACL DELUSER manager") })
		manager := Target{Address: target.Address, Login: Values{"user": "manager", "password": "Manager-pass-1", "tls": target.Login["tls"], "certificate": target.Login["certificate"]}}
		d := apart(Redis{})
		if err := d.Check(bg, manager); err != nil {
			t.Fatal(err)
		}
		login, err := d.Create(bg, manager, "aipm_reads", Values{"level": "read", "keys": "shop:*"}, soon())
		if err != nil {
			t.Fatal(err)
		}
		redisConnect(t, target, login["user"], login["password"]).must("GET shop:1")
		if err := d.End(bg, manager, "aipm_reads", nil); err != nil {
			t.Error(err)
		}
		root.must("ACL SETUSER manager -client")
		if err := d.Check(bg, manager); err == nil || !strings.Contains(err.Error(), "connections") {
			t.Errorf("one that cannot cut connections: %v", err)
		}
		root.must("ACL SETUSER manager -acl")
		if err := d.Check(bg, manager); err == nil || !strings.Contains(err.Error(), "acl") {
			t.Errorf("one that cannot make accounts: %v", err)
		}
		manager.Login["password"] = "wrong-1"
		if err := d.Check(bg, manager); err == nil || strings.Contains(err.Error(), "wrong-1") || !strings.Contains(err.Error(), "with this password") {
			t.Errorf("a wrong password: %v", err)
		}
		root.must("ACL DELUSER manager")
	})
}
