package core

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/7c/aipm/internal/api/gen"
)

// Credentials for remote mode. Two kinds exist besides the admin token kept in the data
// directory: agent tokens (made by the human, one per machine or agent) and the sessions of
// browsers the human signed in with. Only hashes are stored; the values are long random
// strings, so a plain SHA-256 is enough.

// AgentTokenPrefix starts every agent token, so one is easy to recognise in a config file.
const AgentTokenPrefix = "aipm_"

// HumanSessionTTL is how long a browser stays signed in.
const HumanSessionTTL = 30 * 24 * time.Hour

// tokenTouchEvery limits how often "last used" is written for a token in constant use.
const tokenTouchEvery = time.Minute

// CredentialsChanged returns a channel that is closed the next time a credential stops being
// valid (a token is revoked, a browser signs out). Whoever keeps a connection open for a
// caller waits on it and then looks at that caller's credentials again. Nothing is stored:
// it is a nudge, not an event.
func (s *Service) CredentialsChanged() <-chan struct{} {
	s.credsMu.Lock()
	defer s.credsMu.Unlock()
	return s.credsChanged
}

func (s *Service) nudgeCredentials() {
	s.credsMu.Lock()
	close(s.credsChanged)
	s.credsChanged = make(chan struct{})
	s.credsMu.Unlock()
}

func secretHash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func randomHex(bytes int) (string, error) {
	raw := make([]byte, bytes)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

// maxCredentialName is how long the name of a token or a machine may be, in characters.
const maxCredentialName = 60

// blankLetters count as letters or symbols and are drawn as nothing: two Hangul fillers with
// their two half-width and old forms, and the empty Braille pattern.
const blankLetters = "\u115f\u1160\u3164\uffa0\u2800"

// credentialName cleans a name that people read when they decide whom to let in or to lock
// out: one line, and only characters that can be seen (no control characters, no invisible
// ones and none that change the direction of the text). A request to be let in and the token
// made for it go through the same rule, so a name that was accepted once is always accepted.
func credentialName(name string) (string, error) {
	seen := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if !unicode.IsPrint(r) || strings.ContainsRune(blankLetters, r) {
			return -1
		}
		return r
	}, name)
	seen = strings.Join(strings.Fields(seen), " ")
	if seen == "" {
		return "", errBad("say what the token is for, for example \"build server claude\"")
	}
	if utf8.RuneCountInString(seen) > maxCredentialName {
		return "", errBad("the name is too long (at most %d characters)", maxCredentialName)
	}
	return seen, nil
}

// CreateAgentToken makes a token an agent on another machine sends to be let in. The
// value is only ever returned here.
func (s *Service) CreateAgentToken(ctx context.Context, name string) (gen.AgentToken, error) {
	name, err := credentialName(name)
	if err != nil {
		return gen.AgentToken{}, err
	}
	return s.createAgentToken(ctx, name, "", "")
}

// createAgentToken makes a token with a clean name. For a machine that was paired, the
// request and its address are recorded, and a name that is taken gets a number, so that the
// human can tell the two apart when revoking one.
func (s *Service) createAgentToken(ctx context.Context, name, pairingID, address string) (gen.AgentToken, error) {
	secret, err := randomHex(24)
	if err != nil {
		return gen.AgentToken{}, err
	}
	value := AgentTokenPrefix + secret
	out := gen.AgentToken{Id: newID("tok"), Name: name, Token: &value, CreatedAt: s.now(), Address: emptyPtr(address)}
	err = s.write(ctx, func(t *txn) error {
		data := map[string]any{"token_id": out.Id}
		if pairingID != "" {
			if out.Name, err = freeTokenName(ctx, t, name); err != nil {
				return err
			}
			data["pairing_id"], data["address"] = pairingID, address
		}
		data["name"] = out.Name
		if _, err := t.ExecContext(ctx, `INSERT INTO agent_tokens (id, name, hash, created_at, address) VALUES (?, ?, ?, ?, ?)`,
			out.Id, out.Name, secretHash(value), ts(out.CreatedAt), emptyNull(address)); err != nil {
			return err
		}
		return t.emit(ctx, evt{Type: "token.created", Actor: "human",
			Summary: fmt.Sprintf("Agent token created: %s", out.Name), Data: data})
	})
	if err != nil {
		return gen.AgentToken{}, err
	}
	return out, nil
}

func freeTokenName(ctx context.Context, t *txn, name string) (string, error) {
	for n, try := 2, name; ; n++ {
		var taken int
		if err := t.QueryRowContext(ctx, `SELECT COUNT(*) FROM agent_tokens WHERE name = ?`, try).Scan(&taken); err != nil || taken == 0 {
			return try, err
		}
		suffix, base := fmt.Sprintf(" (%d)", n), []rune(name)
		if room := maxCredentialName - len(suffix); len(base) > room {
			base = base[:room]
		}
		try = string(base) + suffix
	}
}

// ListAgentTokens lists the agent tokens, never their values.
func (s *Service) ListAgentTokens(ctx context.Context) ([]gen.AgentToken, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, created_at, last_used_at, address FROM agent_tokens ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []gen.AgentToken{}
	for rows.Next() {
		var tok gen.AgentToken
		var created string
		var used, address sql.NullString
		if err := rows.Scan(&tok.Id, &tok.Name, &created, &used, &address); err != nil {
			return nil, err
		}
		tok.CreatedAt, tok.LastUsedAt, tok.Address = parseTS(created), parseTSPtr(used), strPtr(address)
		out = append(out, tok)
	}
	return out, rows.Err()
}

// RevokeAgentToken makes a token useless from now on.
func (s *Service) RevokeAgentToken(ctx context.Context, id string) error {
	return s.write(ctx, func(t *txn) error {
		var name string
		if err := t.QueryRowContext(ctx, `SELECT name FROM agent_tokens WHERE id = ?`, id).Scan(&name); err != nil {
			if err == sql.ErrNoRows {
				return errNotFound("no agent token %q", id)
			}
			return err
		}
		if _, err := t.ExecContext(ctx, `DELETE FROM agent_tokens WHERE id = ?`, id); err != nil {
			return err
		}
		// Connections kept open with this token are looked at again at once.
		t.after = append(t.after, s.nudgeCredentials)
		return t.emit(ctx, evt{Type: "token.revoked", Actor: "human",
			Summary: fmt.Sprintf("Agent token revoked: %s", name), Data: map[string]any{"token_id": id, "name": name}})
	})
}

// AgentTokenName reports whether value is a live agent token, and what it is called.
func (s *Service) AgentTokenName(ctx context.Context, value string) (string, bool) {
	if !strings.HasPrefix(value, AgentTokenPrefix) || len(value) <= len(AgentTokenPrefix) {
		return "", false
	}
	var id, name string
	var used sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT id, name, last_used_at FROM agent_tokens WHERE hash = ?`, secretHash(value)).
		Scan(&id, &name, &used)
	if err != nil {
		return "", false
	}
	now := s.now()
	if last := parseTSPtr(used); last == nil || now.Sub(*last) >= tokenTouchEvery {
		_, _ = s.db.ExecContext(ctx, `UPDATE agent_tokens SET last_used_at = ? WHERE id = ?`, ts(now), id)
	}
	return name, true
}

// sessionKey is how a signed-in browser is found in the database: its cookie value, keyed
// with the admin token it signed in with. A browser therefore stays signed in only as long
// as that admin token does: replacing the token signs every browser out, with nothing to
// store or clean up (the rows left behind expire).
func sessionKey(admin, value string) string {
	mac := hmac.New(sha256.New, []byte(admin))
	mac.Write([]byte(value))
	return hex.EncodeToString(mac.Sum(nil))
}

// adminFingerprint marks the sign-ins made with an admin token, so that those of a replaced
// one are not listed as signed in. It gives nothing away about the token (192 random bits).
func adminFingerprint(admin string) string { return secretHash("signed in with " + admin)[:16] }

// Browser says which browser signs in: what it is and where it is. People read it; nothing
// is decided by it.
type Browser struct{ Name, Address string }

// NewHumanSession signs a browser in with the admin token admin: the returned value goes
// into its cookie.
func (s *Service) NewHumanSession(ctx context.Context, admin string, from Browser) (string, time.Time, error) {
	_, value, expires, err := s.newHumanSession(ctx, admin, from, "")
	return value, expires, err
}

func (s *Service) newHumanSession(ctx context.Context, admin string, from Browser, pairingID string) (id, value string, expires time.Time, err error) {
	if admin == "" {
		return "", "", time.Time{}, errBad("no admin token to sign in with")
	}
	if value, err = randomHex(32); err != nil {
		return "", "", time.Time{}, err
	}
	if from.Name == "" {
		from.Name = "A browser"
	}
	now := s.now()
	id, expires = newID("brw"), now.Add(HumanSessionTTL)
	err = s.write(ctx, func(t *txn) error {
		if _, err := t.ExecContext(ctx, `DELETE FROM human_sessions WHERE expires_at <= ?`, ts(now)); err != nil {
			return err
		}
		if _, err := t.ExecContext(ctx, `INSERT INTO human_sessions (hash, created_at, expires_at, id, name, address, admin) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			sessionKey(admin, value), ts(now), ts(expires), id, from.Name, emptyNull(from.Address), adminFingerprint(admin)); err != nil {
			return err
		}
		data := map[string]any{"browser_id": id, "name": from.Name, "address": from.Address}
		if pairingID != "" {
			data["pairing_id"] = pairingID
		}
		return t.emit(ctx, evt{Type: "browser.signed_in", Actor: "human", Summary: fmt.Sprintf("Browser signed in: %s", from.Name), Data: data})
	})
	if err != nil {
		return "", "", time.Time{}, err
	}
	return id, value, expires, nil
}

// HumanSessionValid reports whether a cookie value belongs to a browser signed in with the
// admin token admin, the one in force now.
func (s *Service) HumanSessionValid(ctx context.Context, admin, value string) bool {
	valid, err := s.humanSession(ctx, admin, value)
	return valid && err == nil
}

// humanSession is HumanSessionValid for whoever must tell "no" from "the database did not answer".
func (s *Service) humanSession(ctx context.Context, admin, value string) (valid bool, err error) {
	if admin == "" || value == "" {
		return false, nil
	}
	var expires string
	err = s.db.QueryRowContext(ctx, `SELECT expires_at FROM human_sessions WHERE hash = ?`, sessionKey(admin, value)).Scan(&expires)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return err == nil && s.now().Before(parseTS(expires)), err
}

// EndHumanSession signs out the browser that holds this cookie value.
func (s *Service) EndHumanSession(ctx context.Context, admin, value string) error {
	_, err := s.endHumanSession(ctx, `hash = ?`, sessionKey(admin, value))
	return err
}

// SignOutBrowser signs out a browser from the list.
func (s *Service) SignOutBrowser(ctx context.Context, admin, id string) error {
	ended, err := s.endHumanSession(ctx, `id = ? AND admin IN (?, '')`, id, adminFingerprint(admin))
	if err == nil && !ended {
		return errNotFound("no signed-in browser %q", id)
	}
	return err
}

func (s *Service) endHumanSession(ctx context.Context, where string, args ...any) (ended bool, err error) {
	err = s.write(ctx, func(t *txn) error {
		var hash, id, name string
		if err := t.QueryRowContext(ctx, `SELECT hash, id, name FROM human_sessions WHERE `+where, args...).Scan(&hash, &id, &name); err != nil {
			if err == sql.ErrNoRows {
				return nil
			}
			return err
		}
		if _, err := t.ExecContext(ctx, `DELETE FROM human_sessions WHERE hash = ?`, hash); err != nil {
			return err
		}
		ended = true
		// The event stream of that browser ends now, not at its next event.
		t.after = append(t.after, s.nudgeCredentials)
		return t.emit(ctx, evt{Type: "browser.signed_out", Actor: "human", Summary: fmt.Sprintf("Browser signed out: %s", name),
			Data: map[string]any{"browser_id": id, "name": name}})
	})
	return ended && err == nil, err
}

// ListBrowsers lists the browsers signed in with the admin token in force, oldest first.
// current is the cookie value of the browser that asks. Those from before browsers were
// listed carry no mark of their admin token and are shown as well.
func (s *Service) ListBrowsers(ctx context.Context, admin, current string) ([]gen.SignedInBrowser, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, address, created_at, expires_at, hash FROM human_sessions
		WHERE expires_at > ? AND admin IN (?, '') ORDER BY created_at, id`, ts(s.now()), adminFingerprint(admin))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []gen.SignedInBrowser{}
	for rows.Next() {
		var b gen.SignedInBrowser
		var address sql.NullString
		var created, expires, hash string
		if err := rows.Scan(&b.Id, &b.Name, &address, &created, &expires, &hash); err != nil {
			return nil, err
		}
		b.Address, b.CreatedAt, b.ExpiresAt = strPtr(address), parseTS(created), parseTS(expires)
		b.Current = current != "" && hash == sessionKey(admin, current)
		out = append(out, b)
	}
	return out, rows.Err()
}
