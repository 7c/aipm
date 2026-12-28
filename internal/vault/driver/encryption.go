package driver

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"
)

// The admin login goes to whoever answers under the address of a service. So the vault looks first
// who that is, unless its owner has said that nobody else can be on the way there.

const (
	checked   = "checked"
	unchecked = "unchecked"
)

// encryptionFields are those of an admin login that say how it gets to the server.
func encryptionFields() []Field {
	return []Field{
		{Name: "tls", Title: "Encryption", Choices: []Choice{{checked, "Encrypted, and the server's certificate is checked"}, {unchecked, "Not checked: only on one machine or inside a VPN"}},
			Help: "Without a choice the certificate is checked, since whoever answers in the server's place would get the admin login"},
		{Name: "certificate", Title: "Certificate of the server", Long: true,
			Help: "Its SHA-256 fingerprint, or the certificate itself, or that of the authority that signed it. Leave it empty when a public authority did"},
	}
}

// encryption is how to connect to a server with this login: not at all without encryption, unless
// its owner chose that. Whatever else is written there counts as no choice.
func encryption(t Target) (c *tls.Config, optional bool, err error) {
	if t.Login["tls"] == unchecked {
		return nil, true, nil
	}
	k, err := knownCertificate(t.Login["certificate"])
	if err != nil {
		return nil, false, err
	}
	host, _, err := net.SplitHostPort(t.Address)
	if err != nil {
		return nil, false, err
	}
	return k.config(host), false, nil
}

var errNoEncryption = errors.New("the server offers no encryption, so nobody can tell whether it is the right one: switch TLS on there. Only if it is on the vault's machine or inside a VPN, choose that its certificate is not checked")

var hexFingerprint = regexp.MustCompile(`^(?i:sha-?256[: =]*|sha256 fingerprint=)?([0-9A-Fa-f]{2}(?::?[0-9A-Fa-f]{2}){31})$`)

// known is what the owner knows about the certificate of a server: its fingerprint, or itself, or
// that of the authority that signed it. Without either, the authorities of this machine count.
type known struct {
	fingerprint  []byte
	certificates []*x509.Certificate
}

func knownCertificate(text string) (known, error) {
	var k known
	text = strings.TrimSpace(text)
	if text == "" {
		return k, nil
	}
	if m := hexFingerprint.FindStringSubmatch(text); m != nil {
		k.fingerprint, _ = hex.DecodeString(strings.ReplaceAll(m[1], ":", ""))
		return k, nil
	}
	for rest := []byte(text); ; {
		var block *pem.Block
		if block, rest = pem.Decode(rest); block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			return k, fmt.Errorf("the certificate has a part that is none (%s): paste only the certificate, never a key", OneLine(strings.ToLower(block.Type)))
		}
		c, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return k, fmt.Errorf("the certificate cannot be read: %w", err)
		}
		k.certificates = append(k.certificates, c)
	}
	if len(k.certificates) == 0 {
		return k, errors.New("the certificate is neither a SHA-256 fingerprint, such as 3F:A0:…, nor a text that begins with -----BEGIN CERTIFICATE-----")
	}
	return k, nil
}

// fingerprint is written as openssl writes it.
func fingerprint(c *x509.Certificate) string {
	sum := sha256.Sum256(c.Raw)
	parts := make([]string, len(sum))
	for i, b := range sum {
		parts[i] = fmt.Sprintf("%02X", b)
	}
	return strings.Join(parts, ":")
}

// check says why a server is not the one that the owner means.
func (k known) check(host string, shown []*x509.Certificate) error {
	if len(shown) == 0 {
		return errors.New("the server showed no certificate")
	}
	server := shown[0]
	wrong := func(why string) error {
		return fmt.Errorf("the server is not known to be the right one: %s. Its certificate has the SHA-256 fingerprint %s. Compare that at the server itself, and only if it is the same enter it as its certificate", why, fingerprint(server))
	}
	if k.fingerprint != nil {
		if sum := sha256.Sum256(server.Raw); !bytes.Equal(sum[:], k.fingerprint) {
			return wrong("its certificate is another one than you entered")
		}
		return nil
	}
	options := x509.VerifyOptions{DNSName: host, Intermediates: x509.NewCertPool()}
	for _, c := range shown[1:] {
		options.Intermediates.AddCert(c)
	}
	if k.certificates != nil {
		options.Roots = x509.NewCertPool()
		for _, c := range k.certificates {
			if c.Equal(server) {
				return nil
			}
			options.Roots.AddCert(c)
		}
		if len(server.DNSNames)+len(server.IPAddresses) == 0 {
			options.DNSName = "" // the certificates that MySQL makes for itself name no server
		}
	}
	if _, err := server.Verify(options); err != nil {
		return wrong(OneLine(strings.TrimPrefix(err.Error(), "x509: ")))
	}
	return nil
}

// config is how a connection to host is encrypted.
func (k known) config(host string) *tls.Config {
	return &tls.Config{
		ServerName: host, MinVersion: tls.VersionTLS12,
		InsecureSkipVerify: true, // VerifyConnection does it, and names the fingerprint when it fails
		VerifyConnection:   func(s tls.ConnectionState) error { return k.check(host, s.PeerCertificates) },
	}
}

// checkEncryption looks at what an owner entered, before anything is sent anywhere.
func checkEncryption(v Values) error {
	if _, err := knownCertificate(v["certificate"]); err != nil {
		return err
	}
	if v["tls"] == unchecked && v["certificate"] != "" {
		return errors.New("there is a certificate, but Encryption says that it is not checked: choose one of the two")
	}
	return nil
}

// connects says how the admin login gets to the server.
func connects(v Values) string {
	k, err := knownCertificate(v["certificate"])
	switch {
	case v["tls"] == unchecked:
		return "Not checked: whoever sits between the vault and the server can read the admin login. Only for one machine, or inside a VPN"
	case err != nil:
		return "Not usable: " + err.Error()
	case k.fingerprint != nil:
		return "Encrypted, and only with the server whose certificate has the fingerprint " + fingerprintOf(k.fingerprint)
	case k.certificates != nil:
		var all []string
		for _, c := range k.certificates {
			all = append(all, fingerprint(c))
		}
		return "Encrypted, and only with a server that has the certificate you entered, or one that it signed. Its fingerprint: " + strings.Join(all, ", ")
	}
	return "Encrypted, and only with a server whose certificate is for this address and from an authority that the vault's machine trusts"
}

func fingerprintOf(sum []byte) string {
	return strings.ToUpper(strings.Join(regexp.MustCompile(`..`).FindAllString(hex.EncodeToString(sum), -1), ":"))
}

// mostRead is how much one operation reads from a server, in bytes. A server in the wrong hands may
// go on forever.
const mostRead = 256 << 20

// bounded is a connection from which only so much is read.
type bounded struct {
	net.Conn
	left int64
}

func (b *bounded) Read(p []byte) (int, error) {
	if b.left <= 0 {
		return 0, errors.New("the server sent more than it can have to say")
	}
	n, err := b.Conn.Read(p)
	b.left -= int64(n)
	return n, err
}

func dialBounded(ctx context.Context, network, address string) (net.Conn, error) {
	c, err := (&net.Dialer{}).DialContext(ctx, network, address)
	if err != nil {
		return nil, err
	}
	return &bounded{Conn: c, left: mostRead}, nil
}
