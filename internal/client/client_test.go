package client

import (
	"context"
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
