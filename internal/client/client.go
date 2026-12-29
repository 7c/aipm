// Package client is a small JSON client for the AIPM API, shared by the CLI and the MCP tools.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Client talks to an AIPM server.
type Client struct {
	Base    string // for example http://127.0.0.1:7717
	Session string // sent as X-AIPM-Session
	Via     string // sent as X-AIPM-Via, recorded in the audit log
	Home    string // where the caller works: its project, or a folder as user@host:/path; sent percent-encoded
	Token   string // admin token, only for acting as the human
	HTTP    *http.Client
}

// APIError is an error answer from the server.
type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string { return e.Message }

// onThisMachine reports whether an address leads to the machine it is used on.
func onThisMachine(base string) bool {
	u, err := url.Parse(base)
	if err != nil {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	return u.Hostname() == "localhost" || ip != nil && ip.IsLoopback()
}

// manyBytes is where a request is called large: what nginx no longer keeps in memory but writes to a
// folder of its own, which it may not be allowed to.
const manyBytes = 16 << 10

// notFromAIPM says where to look after an error that came without AIPM's own words. AIPM gives a
// reason with everything it refuses, so this answer was made by a proxy on the way to it.
func notFromAIPM(status, size int) string {
	sent := ""
	if size >= 1000 {
		sent = fmt.Sprintf(" The request had %d KB.", (size+500)/1000)
	}
	switch {
	case status == http.StatusRequestEntityTooLarge:
		return ". The proxy in front of AIPM does not let a request this large through." + sent + " Raise its limit (nginx: client_max_body_size)."
	case status == http.StatusBadGateway || status == http.StatusServiceUnavailable || status == http.StatusGatewayTimeout:
		return ". The proxy in front of AIPM got no answer from AIPM. Is the server running?"
	case status >= 500 && size > manyBytes:
		return ". This answer is not from AIPM but from the proxy in front of AIPM, which may be unable to take in large requests." + sent + " Its error log has the reason. Until that is put right, smaller requests may get through."
	case status >= 500:
		return ". This answer is not from AIPM but from the proxy in front of AIPM. Its error log has the reason."
	}
	return ""
}

// Do sends a JSON request and decodes a JSON response into out (which may be nil).
func (c *Client) Do(ctx context.Context, method, path string, body, out any) error {
	var rd io.Reader
	size := 0
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd, size = bytes.NewReader(b), len(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.Base, "/")+path, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.Session != "" {
		req.Header.Set("X-AIPM-Session", c.Session)
	}
	if c.Via != "" {
		req.Header.Set("X-AIPM-Via", c.Via)
	}
	if c.Home != "" {
		req.Header.Set("X-AIPM-Home", c.Home)
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	res, err := hc.Do(req)
	if err != nil {
		hint := "start it with `aipm serve`"
		if !onThisMachine(c.Base) {
			hint = "is it running, and is this machine on the same network or VPN?"
		}
		return fmt.Errorf("AIPM server not reachable at %s (%s): %w", c.Base, hint, err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		return err
	}
	if res.StatusCode >= 400 {
		var e struct {
			Error struct{ Code, Message string } `json:"error"`
		}
		if json.Unmarshal(raw, &e) == nil && e.Error.Message != "" {
			return &APIError{Status: res.StatusCode, Code: e.Error.Code, Message: e.Error.Message}
		}
		return &APIError{Status: res.StatusCode, Code: "http_error", Message: fmt.Sprintf("%s %s: HTTP %d", method, path, res.StatusCode) + notFromAIPM(res.StatusCode, size)}
	}
	// What is no JSON, such as a picture, is handed over as it came.
	if as, ok := out.(*Raw); ok {
		as.Data, as.Type = raw, res.Header.Get("Content-Type")
		return nil
	}
	if out != nil && len(raw) > 0 {
		return json.Unmarshal(raw, out)
	}
	return nil
}

// Raw takes an answer of the server that is no JSON: its bytes, and what the server says they are.
type Raw struct {
	Data []byte
	Type string
}
