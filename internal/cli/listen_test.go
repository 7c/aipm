package cli

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

// testTLS makes a certificate for a public-looking name only, like a real one: no 127.0.0.1.
func testTLS(t *testing.T) (*tls.Config, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "aipm.example.test"},
		DNSNames: []string{"aipm.example.test"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}, MinVersion: tls.VersionTLS12}, pool
}

// The TLS port also answers plain HTTP, but only to this machine, so agents on the server's
// own machine keep http://127.0.0.1 with nothing to set up.
func TestTheTLSPortAnswersPlainHTTPOnlyFromThisMachine(t *testing.T) {
	cfg, pool := testTLS(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var local atomic.Bool
	local.Store(true)
	hs := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, map[bool]string{true: "tls", false: "plain"}[r.TLS != nil])
	})}
	serveMixed(hs, ln, cfg, func(net.Addr) bool { return local.Load() })
	defer hs.Close()
	addr := ln.Addr().String()
	_, port, _ := net.SplitHostPort(addr)

	viaTLS := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true,
		TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "aipm.example.test"}}}
	// A new connection every time: where a connection comes from is decided when it opens.
	plain := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	get := func(c *http.Client, url string) (int, string) {
		t.Helper()
		res, err := c.Get(url)
		if err != nil {
			t.Fatalf("GET %s: %v", url, err)
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(body)
	}

	if code, body := get(viaTLS, "https://127.0.0.1:"+port+"/"); code != 200 || body != "tls" {
		t.Fatalf("TLS: %d %q", code, body)
	}
	if code, body := get(plain, "http://"+addr+"/"); code != 200 || body != "plain" {
		t.Fatalf("plain HTTP from this machine: %d %q", code, body)
	}

	// A silent client must not hold up the others.
	idle, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer idle.Close()
	if code, _ := get(plain, "http://"+addr+"/"); code != 200 {
		t.Fatalf("a connection that sends nothing held up the next one: %d", code)
	}

	local.Store(false)
	if code, _ := get(plain, "http://"+addr+"/"); code != http.StatusBadRequest {
		t.Fatalf("plain HTTP from another machine must be refused with 400, got %d", code)
	}
	if code, body := get(viaTLS, "https://127.0.0.1:"+port+"/"); code != 200 || body != "tls" {
		t.Fatalf("TLS from another machine: %d %q", code, body)
	}
}

func TestASpecificAddressAlsoListensOnLoopback(t *testing.T) {
	for addr, want := range map[string]string{
		"0.0.0.0:7717": "", "[::]:7717": "", ":7717": "", "127.0.0.1:7717": "", "localhost:7717": "",
		"192.168.1.5:7717": "127.0.0.1:7717", "aipm.example.test:7717": "127.0.0.1:7717",
	} {
		if got := loopbackTwin(addr); got != want {
			t.Errorf("loopbackTwin(%s) = %q, want %q", addr, got, want)
		}
	}
}
