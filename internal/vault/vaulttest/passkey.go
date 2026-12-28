// Package vaulttest has a passkey in software, for tests of the vault.
package vaulttest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"

	"github.com/7c/aipm/internal/api/vaultgen"
)

// Passkey signs like a phone or a computer does. Its fields can be changed to try a wrong answer.
type Passkey struct {
	ID       []byte
	Origin   string
	RPID     string
	Verified bool   // the device checked a finger, a face or a PIN
	Absent   bool   // nobody touched it
	Framed   bool   // the page was inside one of another site
	Kind     string // what it says it did, if not what it was asked for
	Count    uint32
	key      *ecdsa.PrivateKey
}

// NewPasskey makes one for the page at origin.
func NewPasskey(rpID, origin string) *Passkey {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(err)
	}
	id := make([]byte, 16)
	rand.Read(id)
	return &Passkey{ID: id, Origin: origin, RPID: rpID, Verified: true, key: key}
}

// B64 is the form in which bytes travel.
func B64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func (p *Passkey) clientData(kind, challenge string) []byte {
	if p.Kind != "" {
		kind = p.Kind
	}
	out, _ := json.Marshal(map[string]any{"type": kind, "challenge": challenge, "origin": p.Origin, "crossOrigin": p.Framed})
	return out
}

func (p *Passkey) authData(attested bool) []byte {
	hash := sha256.Sum256([]byte(p.RPID))
	flags := byte(1)
	if p.Absent {
		flags = 0
	}
	if p.Verified {
		flags |= 4
	}
	if attested {
		flags |= 0x40
	}
	out := binary.BigEndian.AppendUint32(append(hash[:], flags), p.Count)
	if attested {
		out = append(out, make([]byte, 16)...)
		out = binary.BigEndian.AppendUint16(out, uint16(len(p.ID)))
		out = append(append(out, p.ID...), 0xa0)
	}
	return out
}

// Create answers navigator.credentials.create.
func (p *Passkey) Create(name string, c vaultgen.Challenge) vaultgen.PasskeyAdd {
	public, _ := x509.MarshalPKIXPublicKey(&p.key.PublicKey)
	return vaultgen.PasskeyAdd{
		Name: name, ChallengeId: c.Id, CredentialId: B64(p.ID), PublicKey: B64(public),
		ClientData: B64(p.clientData("webauthn.create", c.Challenge)), AuthenticatorData: B64(p.authData(true)),
	}
}

// Sign answers navigator.credentials.get.
func (p *Passkey) Sign(c vaultgen.Challenge) vaultgen.Assertion {
	data, auth := p.clientData("webauthn.get", c.Challenge), p.authData(false)
	hash := sha256.Sum256(data)
	digest := sha256.Sum256(append(append([]byte{}, auth...), hash[:]...))
	sig, _ := ecdsa.SignASN1(rand.Reader, p.key, digest[:])
	return vaultgen.Assertion{
		ChallengeId: c.Id, CredentialId: B64(p.ID), ClientData: B64(data), AuthenticatorData: B64(auth), Signature: B64(sig),
	}
}
