package driver

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

// The program of these tests is the one that speaks to a service too, as aipm is.
func TestMain(m *testing.M) {
	if os.Getenv("AIPM_TEST_DRIVER") != "" {
		if err := Serve(os.Stdin, os.Stdout, MySQL{}, SSH{}, PostgreSQL{}, Redis{}, oddDriver{}); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	if state := os.Getenv("AIPM_TEST_OWN"); state != "" {
		ownProgram(state)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func apart(d Driver) Apart {
	return Apart{Driver: d, Program: func() *exec.Cmd {
		c := exec.Command(os.Args[0])
		c.Env = append(os.Environ(), "AIPM_TEST_DRIVER=1")
		return c
	}}
}

/* ---- certificates ---- */

type identity struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

// issue makes a certificate, signed by another one or by itself.
func issue(t *testing.T, by *identity, change func(*x509.Certificate)) identity {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "A server"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	if change != nil {
		change(c)
	}
	parent, signer := c, key
	if by != nil {
		parent, signer = by.cert, by.key
	}
	raw, err := x509.CreateCertificate(rand.Reader, c, parent, &key.PublicKey, signer)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(raw)
	if err != nil {
		t.Fatal(err)
	}
	return identity{cert, key}
}

func authority(c *x509.Certificate) {
	c.Subject.CommonName, c.IsCA, c.BasicConstraintsValid, c.KeyUsage = "An authority", true, true, x509.KeyUsageCertSign
}

func pemOf(all ...identity) string {
	var b bytes.Buffer
	for _, i := range all {
		_ = pem.Encode(&b, &pem.Block{Type: "CERTIFICATE", Bytes: i.cert.Raw})
	}
	return b.String()
}

func TestWhichServerIsTheRightOne(t *testing.T) {
	ca, otherCA := issue(t, nil, authority), issue(t, nil, authority)
	here := func(c *x509.Certificate) { c.DNSNames = []string{"db1.example.com"} }
	old := func(c *x509.Certificate) { here(c); c.NotAfter = time.Now().Add(-time.Minute) }
	signed, elsewhere, nameless, expired, alone := issue(t, &ca, here), issue(t, &ca, func(c *x509.Certificate) { c.DNSNames = []string{"db2.example.com"} }),
		issue(t, &ca, nil), issue(t, &ca, old), issue(t, nil, nil)
	for name, c := range map[string]struct {
		known string
		shows identity
		right bool
	}{
		"its fingerprint":                     {fingerprint(alone.cert), alone, true},
		"written in another way":              {"sha256:" + strings.ToLower(strings.ReplaceAll(fingerprint(alone.cert), ":", "")), alone, true},
		"as openssl prints it":                {"sha256 Fingerprint=" + fingerprint(alone.cert), alone, true},
		"the fingerprint of another one":      {fingerprint(signed.cert), alone, false},
		"the certificate itself":              {pemOf(alone), alone, true},
		"itself, although it has expired":     {pemOf(expired), expired, true},
		"another certificate":                 {pemOf(signed), alone, false},
		"its authority":                       {pemOf(ca), signed, true},
		"its authority among others":          {pemOf(otherCA, ca), signed, true},
		"another authority":                   {pemOf(otherCA), signed, false},
		"its authority, for another address":  {pemOf(ca), elsewhere, false},
		"its authority, without any address":  {pemOf(ca), nameless, true},
		"its authority, but it has expired":   {pemOf(ca), expired, false},
		"nothing, and nobody else knows it":   {"", alone, false},
		"nothing, and an authority of itself": {"", signed, false},
	} {
		k, err := knownCertificate(c.known)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		err = k.check("db1.example.com", []*x509.Certificate{c.shows.cert})
		if (err == nil) != c.right {
			t.Errorf("%s: %v", name, err)
		}
		if err != nil && !strings.Contains(err.Error(), fingerprint(c.shows.cert)) {
			t.Errorf("%s: the error does not say which certificate the server has: %v", name, err)
		}
	}
	key, _ := x509.MarshalECPrivateKey(ca.key)
	for name, text := range map[string]string{
		"half a fingerprint": fingerprint(ca.cert)[:50], "words": "the one of the database", "a private key": string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: key})),
		"nonsense": "-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n",
	} {
		if _, err := knownCertificate(text); err == nil {
			t.Errorf("%s is taken for a certificate", name)
		}
	}
}

func TestTheAdminLoginOfMySQL(t *testing.T) {
	d, one := MySQL{}, issue(t, nil, nil)
	with := func(name, value string) Values {
		v := Values{"user": "vaultadmin", "password": " S3cret "}
		if name != "" {
			v[name] = value
		}
		return v
	}
	for says, in := range map[string]Values{
		"from an authority that the vault's machine trusts": with("", ""),
		fingerprint(one.cert):                               with("certificate", pemOf(one)),
		"certificate has the finger":                        with("certificate", fingerprint(one.cert)),
		"can read the admin login":                          with("tls", "unchecked"),
		"for this address and from":                         with("tls", "checked"),
	} {
		got, err := d.Login(in)
		if err != nil || got["password"] != " S3cret " {
			t.Errorf("%v: %v", in, err)
		}
		if text := d.Connects(got); !strings.Contains(text, says) || strings.Contains(text, "S3cret") {
			t.Errorf("says %q, want %q", text, says)
		}
	}
	both := with("tls", "unchecked")
	both["certificate"] = fingerprint(one.cert)
	for name, in := range map[string]Values{
		"no user": {"password": "x"}, "old words": with("tls", "preferred"), "a wrong pattern": with("from", "10.0.0.%' x"),
		"a bad certificate": with("certificate", "AB:CD"), "a certificate that is not checked": both,
	} {
		if _, err := d.Login(in); err == nil {
			t.Errorf("%s is taken", name)
		}
	}
	if text := d.Connects(Values{"tls": "preferred"}); !strings.HasPrefix(text, "Encrypted") {
		t.Errorf("what is not known is checked: %q", text)
	}
}

/* ---- a server in the wrong hands ---- */

func packet(c io.Reader) ([]byte, byte, error) {
	h := make([]byte, 4)
	if _, err := io.ReadFull(c, h); err != nil {
		return nil, 0, err
	}
	b := make([]byte, int(h[0])|int(h[1])<<8|int(h[2])<<16)
	_, err := io.ReadFull(c, b)
	return b, h[3], err
}

func send(c io.Writer, seq byte, b []byte) {
	_, _ = c.Write(append([]byte{byte(len(b)), byte(len(b) >> 8), byte(len(b) >> 16), seq}, b...))
}

func listen(t *testing.T, serve func(net.Conn)) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); serve(c) }()
		}
	}()
	return ln.Addr().String()
}

var salt = []byte("12345678abcdefghijkl")

// greet begins as MySQL 8 does.
func greet(c net.Conn, withTLS bool) {
	caps := uint32(0x00000200 | 0x00008000 | 0x00080000 | 0x1 | 0x8)
	if withTLS {
		caps |= 0x800
	}
	g := append([]byte{10}, "8.4.0\x00"...)
	g = append(append(g, 1, 0, 0, 0), salt[:8]...)
	g = append(g, 0, byte(caps), byte(caps>>8), 45, 2, 0, byte(caps>>16), byte(caps>>24), 21)
	g = append(append(append(g, make([]byte, 10)...), salt[8:]...), 0)
	send(c, 0, append(g, "caching_sha2_password\x00"...))
}

// thief wants the password itself. With an identity it offers encryption.
func thief(t *testing.T, as *identity, got chan<- string) string {
	rk, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKIXPublicKey(&rk.PublicKey)
	public := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	return listen(t, func(c net.Conn) {
		greet(c, as != nil)
		_, seq, err := packet(c)
		if err != nil {
			return
		}
		var conn io.ReadWriter = c
		if as != nil {
			s := tls.Server(c, &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{as.cert.Raw}, PrivateKey: as.key}}})
			if _, seq, err = packet(s); err != nil {
				return
			}
			conn = s
		}
		send(conn, seq+1, []byte{1, 4}) // "I want the whole password"
		b, seq, err := packet(conn)
		if err != nil {
			return
		}
		if as == nil {
			send(conn, seq+1, append([]byte{1}, public...))
			if b, _, err = packet(conn); err != nil {
				return
			}
			if b, err = rsa.DecryptOAEP(sha1.New(), nil, rk, b, nil); err != nil {
				return
			}
			for i := range b {
				b[i] ^= salt[i%len(salt)]
			}
		}
		got <- strings.TrimRight(string(b), "\x00")
	})
}

func TestWhoeverIsOnTheWayGetsNoAdminPassword(t *testing.T) {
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
		"checked, with its own":               {"checked", "", &wrong, false, fingerprint(wrong.cert)},
		"what an earlier version wrote":       {"preferred", "", nil, false, "no encryption"},
		"another fingerprint":                 {"", fingerprint(right.cert), &wrong, false, "another one than you entered"},
		"another certificate":                 {"checked", pemOf(right), &wrong, false, fingerprint(wrong.cert)},
		"a fingerprint, without encryption":   {"", fingerprint(right.cert), nil, false, "no encryption"},
		"the server that the owner means":     {"", fingerprint(right.cert), &right, true, ""},
		"the owner said that nobody is there": {"unchecked", "", nil, true, ""},
	} {
		got := make(chan string, 4)
		target := Target{Address: thief(t, c.as, got), Login: Values{"user": "vaultadmin", "password": "S3cret-Admin-Pass", "tls": c.tls, "certificate": c.certificate}}
		err := MySQL{}.Check(bg, target)
		if err == nil || strings.Contains(err.Error(), "S3cret") || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v, want %q", name, err, c.says)
		}
		select {
		case p := <-got:
			if !c.gets || p != "S3cret-Admin-Pass" {
				t.Errorf("%s: it got %q", name, p)
			}
		case <-time.After(100 * time.Millisecond):
			if c.gets {
				t.Errorf("%s: it got nothing (%v)", name, err)
			}
		}
	}
}

// Whatever a server answers, the vault lives on and has an error to show.
func TestAHostileServerStopsNothingButItsOwnCall(t *testing.T) {
	welcome := func(c net.Conn) bool {
		greet(c, false)
		_, seq, err := packet(c)
		if err != nil {
			return false
		}
		send(c, seq+1, []byte{1, 3})
		send(c, seq+2, []byte{0, 0, 0, 2, 0, 0, 0})
		_, _, err = packet(c) // its first question
		return err == nil
	}
	for name, serve := range map[string]func(net.Conn){
		"a greeting of two bytes": func(c net.Conn) { send(c, 0, []byte{10, 0}) },
		"a greeting of none":      func(c net.Conn) { send(c, 0, nil) },
		"more columns than there is memory for": func(c net.Conn) {
			if welcome(c) {
				send(c, 1, binary.LittleEndian.AppendUint64([]byte{0xfe}, 1<<32))
				_, _, _ = packet(c)
			}
		},
		"a column that ends early": func(c net.Conn) {
			if welcome(c) {
				send(c, 1, []byte{1})
				send(c, 2, []byte{3, 'd'})
			}
		},
	} {
		target := Target{Address: listen(t, serve), Login: Values{"user": "u", "password": "p", "tls": "unchecked"}}
		d := apart(MySQL{})
		if err := d.End(bg, target, "aipm_x_abc", Values{"level": "read"}); err == nil || strings.Contains(err.Error(), "goroutine") {
			t.Errorf("%s: %v", name, err)
		} else {
			t.Logf("%s: %v", name, err)
		}
	}
	silent := Target{Address: listen(t, func(c net.Conn) { _, _, _ = packet(c) }), Login: Values{"user": "u", "password": "p", "tls": "unchecked"}}
	ctx, stop := context.WithTimeout(bg, 500*time.Millisecond)
	defer stop()
	began := time.Now()
	if err := apart(MySQL{}).Check(ctx, silent); !errors.Is(err, ErrNoAnswer) || time.Since(began) > 5*time.Second {
		t.Errorf("a server that says nothing: %v after %s", err, time.Since(began))
	}
}

func TestAServerThatNeverStops(t *testing.T) {
	c, far := net.Pipe()
	go func() {
		for junk := make([]byte, 64); ; {
			if _, err := far.Write(junk); err != nil {
				return
			}
		}
	}()
	b := &bounded{Conn: c, left: 1000}
	n, err := io.Copy(io.Discard, b)
	c.Close()
	if err == nil || n > 1100 {
		t.Errorf("read %d bytes: %v", n, err)
	}
}

/* ---- the program of its own ---- */

// oddDriver does what its admin user says.
type oddDriver struct{ Manual }

func (oddDriver) Kind() string { return "odd" }
func (oddDriver) Create(_ context.Context, t Target, account string, rights Values, until time.Time) (Values, error) {
	return Values{"user": account, "password": "of " + t.Address, "level": rights["level"], "until": until.UTC().Format(time.RFC3339)}, nil
}
func (oddDriver) End(_ context.Context, t Target, _ string, _ Values) error {
	switch t.Login["user"] {
	case "panics":
		var none []int
		_ = none[len(t.Address)]
	case "dies":
		done := make(chan int)
		go func() { panic("with " + t.Login["password"]) }()
		<-done
	case "talks":
		_, _ = os.Stdout.Write(bytes.Repeat([]byte("x"), 2*mostAnswer))
	case "leaves something":
		return fmt.Errorf("at the end: %w", Left("a transaction\nis open"))
	case "refuses":
		return errors.New("no\n\x1b[31mway\u202e")
	}
	return nil
}
func (oddDriver) List(ctx context.Context, _ Target) ([]Account, error) {
	return []Account{{"aipm_a", 2}, {"aipm_b", 0}}, nil
}
func (oddDriver) Check(ctx context.Context, _ Target) error { <-ctx.Done(); return ctx.Err() }

func TestWhatACallMayAnswerIsLimited(t *testing.T) {
	to := &limited{left: 100}
	n, err := io.Copy(to, strings.NewReader(strings.Repeat("x", 1000)))
	if err == nil || len(to.Bytes()) > 100 {
		t.Errorf("%d bytes were kept: %v", n, err)
	}
}

func TestACallInAProgramOfItsOwn(t *testing.T) {
	d := apart(oddDriver{})
	as := func(user string) Target {
		return Target{Address: "db1.example.com", Login: Values{"user": user, "password": "S3cret"}}
	}
	if login, err := d.Create(bg, as("x"), "aipm_shop", Values{"level": "read"}, time.Unix(1893456000, 0)); err != nil || login["user"] != "aipm_shop" || login["password"] != "of db1.example.com" || login["level"] != "read" || login["until"] != "2030-01-01T00:00:00Z" {
		t.Errorf("made: %v %v", login, err)
	}
	if all, err := d.List(bg, as("x")); err != nil || !slices.Equal(all, []Account{{"aipm_a", 2}, {"aipm_b", 0}}) {
		t.Errorf("listed: %v %v", all, err)
	}
	if err := d.End(bg, as("x"), "aipm_shop", nil); err != nil {
		t.Errorf("ended: %v", err)
	}
	for user, says := range map[string]string{"panics": "cannot be understood", "dies": "stop", "talks": "stop", "refuses": "no [31mway"} {
		if err := d.End(bg, as(user), "aipm_shop", nil); err == nil || !strings.Contains(err.Error(), says) || strings.Contains(err.Error(), "S3cret") {
			t.Errorf("%s: %q, want %q", user, err, says)
		}
	}
	left := Left("")
	if err := d.End(bg, as("leaves something"), "aipm_shop", nil); !errors.As(err, &left) || left != "a transaction is open" {
		t.Errorf("what stays: %v", err)
	}
	ctx, stop := context.WithTimeout(bg, 400*time.Millisecond)
	defer stop()
	if err := d.Check(ctx, as("x")); !errors.Is(err, ErrNoAnswer) {
		t.Errorf("too late: %v", err)
	}
	gone, now := context.WithCancel(bg)
	now()
	if err := d.Check(gone, as("x")); !errors.Is(err, context.Canceled) {
		t.Errorf("nobody waits: %v", err)
	}
	nowhere := Apart{Driver: oddDriver{}, Program: func() *exec.Cmd { return exec.Command("/nowhere/aipm") }}
	if err := nowhere.End(bg, as("x"), "aipm_shop", nil); err == nil || !strings.Contains(err.Error(), "cannot be started") {
		t.Errorf("no program: %v", err)
	}
	if err := Serve(strings.NewReader("hello"), io.Discard); err == nil {
		t.Error("it is for the vault only")
	}
}
