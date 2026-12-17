package client

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

type unplugged struct{}

func (unplugged) RoundTrip(r *http.Request) (*http.Response, error) {
	return nil, &url.Error{Op: r.Method, URL: r.URL.String(), Err: context.DeadlineExceeded}
}

// Starting a server helps only where the server is.
func TestAnUnreachableServerSaysWhatToLookAt(t *testing.T) {
	for base, want := range map[string]string{
		"http://127.0.0.1:7717":    "aipm serve",
		"http://localhost:7717":    "aipm serve",
		"http://[::1]:7717":        "aipm serve",
		"https://aipm.example.com": "network or VPN",
		"http://100.64.0.7:7717":   "network or VPN",
	} {
		c := &Client{Base: base, HTTP: &http.Client{Transport: unplugged{}}}
		err := c.Do(context.Background(), "GET", "/api/v1/me", nil, nil)
		if err == nil || !strings.Contains(err.Error(), "not reachable at "+base) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", base, err, want)
		}
		if want != "aipm serve" && strings.Contains(err.Error(), "aipm serve") {
			t.Errorf("%s: a server elsewhere is not started here: %v", base, err)
		}
	}
}

// answers is what comes back, whoever sent it.
type answers struct {
	status int
	body   string
}

func (a answers) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: a.status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(a.body)), Request: r}, nil
}

// AIPM says in JSON why it refuses. A page in its place comes from a proxy in front of it, and who
// reads only "HTTP 500" looks for the fault in AIPM, which may never have seen the request.
func TestAnErrorFromTheProxyIsNotBlamedOnAIPM(t *testing.T) {
	page := func(what string) string { return "<html><head><title>" + what + "</title></head></html>" }
	large := map[string]string{"title": strings.Repeat("x", 20_000)}
	for _, c := range []struct {
		name   string
		answer answers
		body   any
		says   []string
		never  string
	}{
		{"a large request", answers{500, page("500 Internal Server Error")}, large,
			[]string{"HTTP 500", "proxy in front of AIPM", "not from AIPM", "20 KB", "smaller", "error log"}, "<html>"},
		{"a small request", answers{500, page("500 Internal Server Error")}, map[string]string{"title": "x"},
			[]string{"HTTP 500", "proxy in front of AIPM", "not from AIPM", "error log"}, "smaller"},
		{"no request body", answers{500, ""}, nil, []string{"HTTP 500", "not from AIPM"}, "KB"},
		{"too large for the proxy", answers{413, page("413 Request Entity Too Large")}, large,
			[]string{"HTTP 413", "proxy in front of AIPM", "20 KB", "client_max_body_size"}, "error log"},
		{"nothing behind the proxy", answers{502, page("502 Bad Gateway")}, large, []string{"HTTP 502", "got no answer from AIPM", "running"}, "KB"},
		{"AIPM itself", answers{500, `{"error":{"code":"internal","message":"disk full"}}`}, large, []string{"disk full"}, "proxy"},
		{"a page that is not there", answers{404, "404 page not found"}, nil, []string{"GET /api/v1/x: HTTP 404"}, "proxy"},
	} {
		client := &Client{Base: "https://aipm.example.com", HTTP: &http.Client{Transport: c.answer}}
		method := "GET"
		if c.body != nil {
			method = "PUT"
		}
		err := client.Do(context.Background(), method, "/api/v1/x", c.body, nil)
		var refusal *APIError
		if !errors.As(err, &refusal) || refusal.Status != c.answer.status {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		for _, want := range c.says {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: it should say %q: %v", c.name, want, err)
			}
		}
		if strings.Contains(err.Error(), c.never) {
			t.Errorf("%s: it should not say %q: %v", c.name, c.never, err)
		}
	}
}
