// Package vaultapi serves the vault: its API (api/vault.yaml) and its page. Who may do what is
// decided in the package vault; here it is only worked out who calls, and other websites are kept out.
package vaultapi

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/audit"
	"github.com/7c/aipm/internal/vault"
)

// Options configure the server.
type Options struct {
	UI   fs.FS // the built page, with vault.html in it
	Spec []byte
	// Every is how often it is looked for accesses that have run out.
	Every time.Duration
	// Said is told every line of the vault's log, for the terminal.
	Said func(vaultgen.LogEntry)
}

// Server serves one vault.
type Server struct {
	v     *vault.Vault
	audit *audit.Logger
	opts  Options
	https bool
	host  string
	acted chan struct{} // something was done, so the log may have grown

	mu     sync.Mutex
	crowds map[string]*crowd // the requests of each key and of the owner; those of nobody are under ""
}

// crowd counts the requests of one caller. Anybody who reaches the vault can send some without a key,
// and whoever has taken a key can send many. So only so many a day are written down one by one. Of
// the others there is one line an hour that counts them.
type crowd struct {
	most    int
	day     string
	written int
	left    int // since the last of those lines
	said    time.Time
}

const (
	mostStrangers = 5000
	mostOfOne     = 100_000 // more than an AIPM server asks in a day
)

// writes says whether a request gets its own line, or how many the line stands for that is due now.
func (c *crowd) writes(at time.Time) (line bool, leftOut int) {
	if day := at.Format(time.DateOnly); day != c.day {
		c.day, c.written = day, 0
	}
	if c.written < c.most {
		c.written++
		line = true
	} else {
		c.left++
	}
	if c.left > 0 && at.Sub(c.said).Abs() >= time.Hour {
		leftOut, c.left, c.said = c.left, 0, at
	}
	return line, leftOut
}

func (s *Server) writes(who string, at time.Time) (line bool, leftOut int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.crowds[who]
	if c == nil {
		c = &crowd{most: mostOfOne}
		if who == "" {
			c.most = mostStrangers
		}
		s.crowds[who] = c
	}
	return c.writes(at)
}

// New makes the server of a vault.
func New(v *vault.Vault, log *audit.Logger, o Options) *Server {
	if o.Every == 0 {
		o.Every = 5 * time.Second
	}
	host, https := strings.CutPrefix(v.Origin, "https://")
	return &Server{v: v, audit: log, opts: o, https: https, host: strings.TrimPrefix(host, "http://"), acted: make(chan struct{}, 1), crowds: map[string]*crowd{}}
}

// Run ends what has run out until ctx ends, and writes what the vault did into the audit log.
func (s *Server) Run(ctx context.Context) {
	last := s.v.LastEntry(ctx)
	tick := time.NewTicker(s.opts.Every)
	defer tick.Stop()
	failed := ""
	for due := true; ; {
		if due {
			now := ""
			if err := s.v.Tick(ctx); err != nil {
				now = err.Error()
			}
			if now != "" && now != failed { // and not again with every round
				s.audit.Write("vault", map[string]any{"event": "tick_failed", "error": now})
			}
			failed = now
		}
		last = s.auditLog(context.WithoutCancel(ctx), last)
		select {
		case <-tick.C:
			due = true
		case <-s.acted:
			due = false
		case <-ctx.Done():
			s.auditLog(context.WithoutCancel(ctx), last)
			return
		}
	}
}

func (s *Server) auditLog(ctx context.Context, after int64) int64 {
	entries, err := s.v.EntriesAfter(ctx, after)
	if err != nil {
		return after
	}
	for _, e := range entries {
		s.audit.Write("vault", map[string]any{"event": e.Action, "by": e.By, "summary": e.Summary, "project": e.Project, "at": e.At, "seq": e.Seq})
		if s.opts.Said != nil {
			s.opts.Said(e)
		}
		after = e.Seq
	}
	return after
}

const (
	mostBody = 256 << 10
	// The prefix __Host- makes a browser refuse the cookie unless it is for this host alone and
	// came over TLS, so no other site of the same domain can plant one.
	cookieName      = "__Host-aipm_vault"
	cookieNameLocal = "aipm_vault" // for http://localhost, to try the vault
)

func (s *Server) cookie() string {
	if s.https {
		return cookieName
	}
	return cookieNameLocal
}

type ctxKey int

const (
	callerKey ctxKey = iota
	cookieKey
)

func callerOf(ctx context.Context) vault.Caller {
	c, _ := ctx.Value(callerKey).(vault.Caller)
	return c
}

// Handler is the whole site.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	bad := func(w http.ResponseWriter, r *http.Request, err error) {
		// What was sent is not repeated: it may hold a secret.
		status, message := 400, "this request cannot be read"
		var long *http.MaxBytesError
		if errors.As(err, &long) {
			status, message = 413, "this request is too long"
		}
		writeError(w, status, "bad_request", message)
	}
	strict := vaultgen.NewStrictHandlerWithOptions(&api{s}, nil, vaultgen.StrictHTTPServerOptions{RequestErrorHandlerFunc: bad, ResponseErrorHandlerFunc: s.writeErr})
	vaultgen.HandlerWithOptions(strict, vaultgen.StdHTTPServerOptions{BaseRouter: mux, ErrorHandlerFunc: bad})
	mux.HandleFunc("GET /api/vault.yaml", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
		w.Write(s.opts.Spec)
	})
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, 404, "not_found", "there is no such operation")
	})
	mux.HandleFunc("/", s.page)
	return s.headers(s.audited(s.guarded(mux)))
}

func (s *Server) headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; font-src 'self'; "+
			"connect-src 'self'; manifest-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Cache-Control", "no-store")
		if s.https {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

// guarded works out who calls. A program sends its key. A browser is only listened to when it
// shows the vault's own page: under its address, and for everything that changes something with
// the word of the browser that this page asked.
func (s *Server) guarded(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		note := noteOf(r.Context())
		r.Body = http.MaxBytesReader(w, r.Body, mostBody)
		origin := r.Header.Get("Origin")
		if origin != "" && origin != s.v.Origin {
			writeError(w, 403, "forbidden", "requests from other sites are refused")
			return
		}
		caller, ctx := vault.Caller{Role: vaultgen.RoleNone}, r.Context()
		if auth := r.Header.Get("Authorization"); auth != "" {
			key, _ := strings.CutPrefix(auth, "Bearer ")
			opened := s.v.Opened()
			c, ok := s.v.Key(ctx, key)
			if !ok && !opened { // the key may be right: nobody can say yet
				s.writeErr(w, r, vault.ErrNotOpened)
				return
			} else if !ok {
				writeError(w, 401, "unauthorized", "this key is not known here, or it was taken away")
				return
			}
			caller = c
		} else {
			if !strings.EqualFold(r.Host, s.host) && !s.local(r) {
				writeError(w, 403, "forbidden", "the page of this vault is at "+s.v.Origin)
				return
			}
			if c, err := r.Cookie(s.cookie()); err == nil {
				if who := s.v.Browser(c.Value); who.Role == vaultgen.RoleOwner {
					if r.Method != http.MethodGet && r.Method != http.MethodHead && origin == "" {
						writeError(w, 403, "forbidden", "the browser did not say which page this comes from")
						return
					}
					caller, ctx = who, context.WithValue(ctx, cookieKey, c.Value)
				}
			}
		}
		note.by = caller.Said()
		if caller.Role != vaultgen.RoleNone {
			note.who = cmp.Or(caller.ID, "owner")
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, callerKey, caller)))
	})
}

// local lets the machine itself ask how the vault is, under the address it listens on.
func (s *Server) local(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = r.Host
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return r.Method == http.MethodGet && r.URL.Path == "/api/v1/state" && ip != nil && ip.IsLoopback()
}

/* ---- the audit log ---- */

// note is what the audit log says about a request besides what everybody can see.
type note struct {
	by, failure string
	who         string // the key that counts, or the owner in a signed-in browser; else empty
}

type noteKey struct{}

func noteOf(ctx context.Context) *note {
	if n, ok := ctx.Value(noteKey{}).(*note); ok {
		return n
	}
	return &note{}
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = 200
	}
	return w.ResponseWriter.Write(b)
}

// audited writes down every request to the API: who, what and how it went, but never what was sent
// or answered, since that may be a passphrase, a login or a key.
func (s *Server) audited(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		began, out, n := time.Now(), &statusWriter{ResponseWriter: w}, &note{by: "nobody"}
		next.ServeHTTP(out, r.WithContext(context.WithValue(r.Context(), noteKey{}, n)))
		fields := map[string]any{"method": audit.Clip([]byte(r.Method), 20), "path": audit.Clip([]byte(r.URL.Path), 300), "by": n.by, "status": out.status,
			"ms": time.Since(began).Milliseconds(), "remote": r.RemoteAddr}
		if via := r.Header.Get("X-Forwarded-For"); via != "" {
			fields["forwarded_for"] = audit.Clip([]byte(via), 200)
		}
		if n.failure != "" {
			fields["error"] = n.failure
		}
		line, leftOut := s.writes(n.who, began)
		if line {
			s.audit.Write("vault_api", fields)
		}
		if leftOut > 0 && n.who != "" {
			s.audit.Write("vault", map[string]any{"event": "too_many", "by": n.by, "left_out": leftOut, "summary": "So many requests came from " + n.by + " today that they are only counted"})
		} else if leftOut > 0 {
			s.audit.Write("vault", map[string]any{"event": "strangers", "left_out": leftOut, "summary": "So many requests came without a key and without a signed-in browser that they are only counted"})
		}
		if r.Method != http.MethodGet {
			select {
			case s.acted <- struct{}{}:
			default:
			}
		}
	})
}

/* ---- answers ---- */

func writeError(w http.ResponseWriter, status int, code, message string) {
	var out vaultgen.Error
	out.Error.Code, out.Error.Message = code, message
	writeJSON(w, status, out)
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func (s *Server) writeErr(w http.ResponseWriter, r *http.Request, err error) {
	n := noteOf(r.Context())
	var ask *vault.NeedsConfirmation
	if errors.As(err, &ask) {
		n.failure = "to be confirmed: " + ask.Operation
		writeJSON(w, http.StatusPreconditionRequired, ask.Confirmation)
		return
	}
	n.failure = audit.Clip([]byte(err.Error()), 500)
	var known *vault.Error
	if errors.As(err, &known) {
		writeError(w, known.Status, known.Code, known.Message)
		return
	}
	writeError(w, 500, "internal", "the vault could not do this: its log on the machine says why")
}

/* ---- the page ---- */

const noPage = `<!doctype html><html lang="en"><meta charset="utf-8"><title>AIPM Vault</title><p>This build has no page: run make build.</p></html>`

func (s *Server) page(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeError(w, 405, "method_not_allowed", "method not allowed")
		return
	}
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if s.opts.UI != nil {
		if info, err := fs.Stat(s.opts.UI, name); err == nil && !info.IsDir() && path.Ext(name) != ".html" {
			if strings.HasPrefix(name, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			http.ServeFileFS(w, r, s.opts.UI, name)
			return
		}
	}
	if ext := path.Ext(name); ext != "" && ext != ".html" {
		http.NotFound(w, r)
		return
	}
	page := []byte(noPage)
	if s.opts.UI != nil {
		if b, err := fs.ReadFile(s.opts.UI, "vault.html"); err == nil {
			page = b
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(page)
}
