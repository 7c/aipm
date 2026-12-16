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

// Do sends a JSON request and decodes a JSON response into out (which may be nil).
func (c *Client) Do(ctx context.Context, method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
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
		return &APIError{Status: res.StatusCode, Code: "http_error", Message: fmt.Sprintf("%s %s: HTTP %d", method, path, res.StatusCode)}
	}
	if out != nil && len(raw) > 0 {
		return json.Unmarshal(raw, out)
	}
	return nil
}
