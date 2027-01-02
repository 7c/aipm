// Package httpapi serves the REST API, the live event stream, the OpenAPI document and
// the embedded web UI, behind a request guard and an audit trail.
package httpapi

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/audit"
	"github.com/7c/aipm/internal/core"
)

// Options configure the HTTP server.
type Options struct {
	// Loopback turns on the local-only guard: only loopback Host headers are accepted.
	Loopback bool
	// DevOrigins are extra browser origins allowed to call the API (the Vite dev server).
	DevOrigins []string
	// UI is the built web app; nil serves a placeholder page.
	UI fs.FS
	// Spec is the OpenAPI document served at /api/openapi.yaml.
	Spec []byte
	// AdminToken lets a non-browser client act as the human, and is what the human signs in
	// with in remote mode.
	AdminToken string
	// Auth turns on remote mode: every API and MCP request needs credentials (the admin
	// token, the cookie of a signed-in browser, or an agent token). Looking like the web UI
	// is no longer enough to be the human.
	Auth bool
	// PublicURL is the address people reach the server by, when a proxy stands in front of it.
	// Sign-in links are made with it.
	PublicURL string
	// Extra lets the caller mount more routes (for example /mcp) behind the same guard.
	Extra func(mux *http.ServeMux)
	// StreamPing is how often an open event stream is pinged (20 seconds unless set).
	StreamPing time.Duration
}

// Server wires the core service to HTTP.
type Server struct {
	svc   *core.Service
	audit *audit.Logger
	opts  Options
	// build names the web UI that is served, shell is its page. Both stay as they are: the UI
	// is part of the binary.
	build string
	shell []byte
}

// New creates the server.
func New(svc *core.Service, log *audit.Logger, opts Options) *Server {
	build := uiBuild(opts.UI)
	return &Server{svc: svc, audit: log, opts: opts, build: build, shell: appShell(opts.UI, build)}
}

// humanOnly lists the operations only the human may perform.
var humanOnly = map[string]bool{
	"AnswerDecision": true, "AskRevision": true, "AddPicture": true, "CreateNote": true, "PatchProject": true, "DeleteProject": true, "WakeSession": true,
	"PatchSettings": true, "ListTokens": true, "CreateToken": true, "RevokeToken": true,
	"ReviewItem": true, "SettleUnheeded": true, "MarkCaughtUp": true, "SnoozeDecision": true, "DismissDecisions": true,
	"AddToQueue": true, "PatchQueue": true, "PatchQueueEntry": true, "RemoveQueueEntry": true,
	"SendOff": true, "GetSaidBefore": true,
	"ListPairings": true, "ApprovePairing": true, "RefusePairing": true, "CreateLoginLink": true,
	"ListBrowsers": true, "SignOutBrowser": true,
	// The search reads every project: an agent stays in its own.
	"Search":    true,
	"SaveRules": true, "RestoreRules": true, "TellRules": true, "PatchProjectRules": true,
	"ListRuleSuggestions": true, "DismissRuleSuggestion": true,
	"ConnectVault": true, "DisconnectVault": true,
	"ListSecurity": true, "UpdateSecurity": true, "AskSecurity": true,
	// One finding, and what the holder of a token does with the list: for the human and for such a
	// token (withSecurityToken), never for an agent of a project.
	"GetSecurity": true, "CommentSecurity": true, "CreateSecurity": true, "RemoveSecurity": true, "UpdateSecurityComment": true, "DeleteSecurityComment": true,
	// The tags on findings: set and taken off by whoever changes the list, read by whoever reads it.
	"AddSecurityTag": true, "RemoveSecurityTag": true, "ListSecurityTags": true, "RenameSecurityTag": true, "DeleteSecurityTag": true,
	// The tokens for the Security list are the human's to make, see, change and remove.
	"ListSecurityTokens": true, "CreateSecurityToken": true, "UpdateSecurityToken": true, "DeleteSecurityToken": true,
	// The human's own notes on a finding: no agent writes, reads or changes one.
	"AddSecurityNote": true, "UpdateSecurityNote": true, "DeleteSecurityNote": true,
	// All feedback of the board, how a feedback stands and the human's words on it. An agent has
	// what its own project handed in, by the operations that name the project.
	"ListFeedback": true, "GetFeedback": true, "UpdateFeedback": true, "DeleteFeedback": true, "SayFeedback": true,
}

// withSecurityToken are the operations that the holder of a token for the Security list reaches
// beside the human. Which of them a token may do, the rules decide by its scopes.
var withSecurityToken = map[string]bool{"ListSecurity": true, "GetSecurity": true, "CommentSecurity": true,
	"CreateSecurity": true, "UpdateSecurity": true, "RemoveSecurity": true, "UpdateSecurityComment": true, "DeleteSecurityComment": true,
	"AddSecurityTag": true, "RemoveSecurityTag": true, "ListSecurityTags": true, "RenameSecurityTag": true, "DeleteSecurityTag": true}

type ctxKey int

const (
	requestKey ctxKey = iota
	callerKey
	streamEndKey
	auditNoteKey
)

// streamEnd is where the event stream leaves a note for the audit record of its closing.
type streamEnd struct{ reason string }

// SessionCookie is the cookie of a browser the human signed in with.
const SessionCookie = "aipm_session"

// caller is who a request comes from.
type caller struct {
	role gen.MeRole
	name string // name of the agent token in use
	// security is the token for the Security list that the request came with, and what it may do.
	security *core.SecurityAccess
	// refused is why such a token was not taken: switched off, ended, or not from that address.
	refused error
	// byAdminToken says that the human was named by the admin token in the request, as the
	// command on the board's own machine does it, and not by a cookie or as a page of the board.
	byAdminToken bool
}

// Handler returns the complete HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	strict := gen.NewStrictHandlerWithOptions(&api{s}, []gen.StrictMiddlewareFunc{s.homeGate, s.humanGate}, gen.StrictHTTPServerOptions{
		RequestErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			writeError(w, 400, "bad_request", err.Error())
		},
		ResponseErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) { writeErr(w, err) },
	})
	gen.HandlerWithOptions(strict, gen.StdHTTPServerOptions{
		BaseRouter: mux,
		ErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			writeError(w, 400, "bad_request", err.Error())
		},
	})
	mux.HandleFunc("GET /api/v1/events/stream", s.stream)
	mux.HandleFunc("GET /api/openapi.yaml", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
		w.Write(s.opts.Spec)
	})
	mux.HandleFunc("GET /api/docs", s.docs)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, 404, "not_found", "no such API endpoint: "+r.Method+" "+r.URL.Path)
	})
	if s.opts.Extra != nil {
		s.opts.Extra(mux)
	}
	mux.HandleFunc("/", s.static)
	h := s.guard(s.identified(s.audited(s.securityTokenGate(s.credentialGate(s.sessionGate(mux))))))
	if !s.opts.Auth {
		return h
	}
	// Letting somebody in is one click. No other page may show AIPM in a frame and have the
	// human click it without knowing, a sibling of the same domain included (its requests
	// carry the sign-in cookie).
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
		h.ServeHTTP(w, r)
	})
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	var body gen.Error
	body.Error.Code, body.Error.Message = code, message
	json.NewEncoder(w).Encode(body)
}

func writeErr(w http.ResponseWriter, err error) {
	var ce *core.Error
	if errors.As(err, &ce) {
		writeError(w, ce.Status, ce.Code, ce.Message)
		return
	}
	writeError(w, 500, "internal", err.Error())
}

func isLoopbackName(host string) bool {
	h, _, err := net.SplitHostPort(host)
	if err != nil {
		h = host
	}
	h = strings.Trim(h, "[]")
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// guard refuses requests a web page on another origin could cause: a foreign Host header
// (DNS rebinding) or a foreign Origin (cross-site request).
//
// A refusal is audited like any request. It is written down as coming from nobody: such a
// page runs in the human's browser, and in local mode it would otherwise pass for the human.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		refuse := func(code, message string) {
			nobody := r.WithContext(context.WithValue(r.Context(), callerKey, caller{role: gen.MeRoleNone}))
			s.audited(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				writeError(w, 403, code, message)
			})).ServeHTTP(w, nobody)
		}
		if s.opts.Loopback && !isLoopbackName(r.Host) {
			refuse("forbidden_host", fmt.Sprintf("this server only answers on a loopback address, not on %q", audit.Clip([]byte(r.Host), 80)))
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && !s.originAllowed(origin, r.Host) {
			refuse("forbidden_origin", fmt.Sprintf("requests from other origins are refused (this one came from %q)", audit.Clip([]byte(origin), 80)))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) originAllowed(origin, host string) bool {
	for _, dev := range s.opts.DevOrigins {
		if origin == dev {
			return true
		}
	}
	u, err := url.Parse(origin)
	return err == nil && u.Host == host
}

// identify works out who a request comes from.
//
// The admin token and the cookie of a signed-in browser are the human. An agent token is an
// agent and never more than that. Without remote mode, a same-origin request made by the web
// UI is the human too and everything else is an agent; in remote mode it is nobody.
func (s *Server) identify(r *http.Request) caller {
	ctx := r.Context()
	if token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok && token != "" {
		if s.opts.AdminToken != "" && subtle.ConstantTimeCompare([]byte(token), []byte(s.opts.AdminToken)) == 1 {
			return caller{role: gen.MeRoleHuman, byAdminToken: true}
		}
		if name, ok := s.svc.AgentTokenName(ctx, token); ok {
			return caller{role: gen.MeRoleAgent, name: name}
		}
		// A token for the Security list is that and nothing else: with one, a request is never
		// taken for the human's or for an agent's, also where the server asks for no credentials.
		if strings.HasPrefix(token, core.SecurityTokenPrefix) {
			who, err := s.svc.SecurityTokenAccess(ctx, token, s.tokenAddress(r))
			if err != nil || who == nil {
				return caller{role: gen.MeRoleNone, refused: err}
			}
			return caller{role: gen.MeRoleSecurity, name: who.Name, security: who}
		}
	}
	if s.signedIn(r) != "" {
		return caller{role: gen.MeRoleHuman}
	}
	if s.opts.Auth {
		return caller{role: gen.MeRoleNone}
	}
	if r.Header.Get("Sec-Fetch-Site") == "same-origin" {
		return caller{role: gen.MeRoleHuman}
	}
	return caller{role: gen.MeRoleAgent}
}

// signedIn returns the cookie value the browser is signed in with, or "". Another site under
// the same parent domain can plant a cookie of the same name that is sent first, so the
// first few are looked at and not only the first.
func (s *Server) signedIn(r *http.Request) string {
	for i, c := range r.CookiesNamed(SessionCookie) {
		if i == 5 {
			break
		}
		if s.svc.HumanSessionValid(r.Context(), s.opts.AdminToken, c.Value) {
			return c.Value
		}
	}
	return ""
}

// identified works out the caller once per request and keeps it with the request.
func (s *Server) identified(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), callerKey, s.identify(r))
		next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, requestKey, r)))
	})
}

func callerOf(ctx context.Context) caller {
	if c, ok := ctx.Value(callerKey).(caller); ok {
		return c
	}
	return caller{role: gen.MeRoleNone}
}

func requestOf(ctx context.Context) *http.Request {
	r, _ := ctx.Value(requestKey).(*http.Request)
	return r
}

// openInRemoteMode lists what answers without credentials in remote mode: enough to see
// that the server is up, to sign in or ask to be let in, and to read the contract.
var openInRemoteMode = map[string]bool{
	"POST /api/v1/pairings": true, "POST /api/v1/pairings/collect": true, "POST /api/v1/pairings/cancel": true,
	"GET /api/v1/health": true, "GET /api/v1/me": true, "POST /api/v1/login": true, "POST /api/v1/logout": true,
	"GET /api/openapi.yaml": true, "GET /api/docs": true,
}

// credentialGate is remote mode: the API and the MCP endpoint only answer callers with
// credentials. The web app itself is served to anyone, so that it can show the sign-in page.
func (s *Server) credentialGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		api := strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/mcp")
		if s.opts.Auth && api && !openInRemoteMode[r.Method+" "+r.URL.Path] && callerOf(r.Context()).role == gen.MeRoleNone {
			refuseNoCredentials(w)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// securityTokenReach is what a token for the Security list reaches: the findings and what its
// holder wrote on them, and what says who the caller is and how the API is to be used. What it
// may do there, its scopes decide. The human's notes, their questions to a project's agents and
// the tokens themselves are not among it.
func securityTokenReach(method, path string) bool {
	switch method + " " + path {
	case "GET /api/v1/security", "POST /api/v1/security", "GET /api/v1/security-tags", "GET /api/v1/me", "GET /api/v1/health", "GET /api/openapi.yaml", "GET /api/docs":
		return true
	}
	// A tag, on every finding that has it: one name behind the list of tags.
	if tag, ok := strings.CutPrefix(path, "/api/v1/security-tags/"); ok {
		return tag != "" && !strings.Contains(tag, "/") && (method == http.MethodPatch || method == http.MethodDelete)
	}
	rest, ok := strings.CutPrefix(path, "/api/v1/security/")
	if !ok || rest == "" {
		return false
	}
	parts := strings.Split(rest, "/")
	for _, part := range parts {
		if part == "" {
			return false
		}
	}
	switch {
	case len(parts) == 1:
		return method == http.MethodGet || method == http.MethodPatch || method == http.MethodDelete
	case parts[1] == "tags":
		return len(parts) == 3 && (method == http.MethodPut || method == http.MethodDelete)
	case parts[1] != "comments":
		return false
	case len(parts) == 2:
		return method == http.MethodPost
	case len(parts) == 3:
		return method == http.MethodPatch || method == http.MethodDelete
	}
	return false
}

// securityTokenGate keeps a token for the Security list to that list, whatever the server
// otherwise lets through: no tools, no stream of events, no project. A token that was not taken
// is told why, so that its holder can tell the human.
func (s *Server) securityTokenGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := callerOf(r.Context())
		api := strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/mcp")
		switch {
		case api && c.refused != nil:
			writeErr(w, c.refused)
		case c.security != nil && !(api && securityTokenReach(r.Method, r.URL.Path)):
			writeError(w, 403, "forbidden", "a token for the Security list reaches the findings, their tags and what its holder wrote on them, as its scopes allow, and nothing else on the board: "+
				"/api/v1/security, /api/v1/security/{finding}, its /comments and /tags, and /api/v1/security-tags. The contract says how: /api/openapi.yaml, tagged security-token")
		default:
			next.ServeHTTP(w, r)
		}
	})
}

func refuseNoCredentials(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="aipm"`)
	writeError(w, 401, "unauthorized",
		"this AIPM server asks for credentials: sign in in the web UI, or link this machine with aipm connect (scripts: AIPM_TOKEN)")
}

// takenByAgents are the reading operations that change something: what is read there is taken,
// and is not handed out again. The human's page never calls them, so a browser that does was led
// there by a link or a picture, in the text of an agent perhaps, and would take what was meant
// for another.
var takenByAgents = map[string]bool{"GetInbox": true}

// fromABrowser says whether a browser sent the request. A browser says so itself: it names
// where a request comes from (Sec-Fetch-Site and its kin, which a page can neither set nor
// leave out), and every one of them calls itself Mozilla. The command and the tools do neither.
// This is no defence against a program that lies about itself: such a program is an agent's,
// and may read its inbox. It is one against the human's own browser being led.
func fromABrowser(r *http.Request) bool {
	for _, says := range []string{"Sec-Fetch-Site", "Sec-Fetch-Mode", "Sec-Fetch-Dest"} {
		if r.Header.Get(says) != "" {
			return true
		}
	}
	return strings.HasPrefix(r.Header.Get("User-Agent"), "Mozilla/")
}

func (s *Server) isHuman(r *http.Request) bool { return callerOf(r.Context()).role == gen.MeRoleHuman }

func (s *Server) humanGate(f gen.StrictHandlerFunc, operationID string) gen.StrictHandlerFunc {
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, request interface{}) (interface{}, error) {
		// What the human shares with the holder of a token for the Security list is theirs to refuse
		// by its scope: the rules below say which.
		if humanOnly[operationID] && !s.isHuman(r) && !(withSecurityToken[operationID] && callerOf(ctx).security != nil) {
			return nil, core.Forbidden("only the human can do this, from the AIPM web UI")
		}
		// The human in a browser: by a cookie or as a page of the board, whatever else the
		// browser sends along (the login of a proxy in front, say). And any browser, also one
		// that is no page of this board to the server: it came by another name of the board.
		// The command on the board's own machine has the admin token and reads for its agent.
		if takenByAgents[operationID] && (fromABrowser(r) || (s.isHuman(r) && !callerOf(ctx).byAdminToken)) {
			return nil, core.Forbidden("an inbox is taken by the agents of its project: what is read there counts as delivered. A browser takes nothing from it; what waits for the agents is on the project's page, under Sessions")
		}
		return f(ctx, w, r, request)
	}
}

// sessionHeader is where an agent says which of its sessions is calling.
const sessionHeader = "X-AIPM-Session"

// sessionGate refuses a session header that does not hold a session id. The header is text
// the caller chose: it names a session and never anything else, so "human", "system" or a
// value that could be read as a command-line flag do not get past this point.
func (s *Server) sessionGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		api := strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/mcp")
		if sess := r.Header.Get(sessionHeader); api && sess != "" && !core.ValidSessionID(sess) {
			writeError(w, 400, "bad_session", fmt.Sprintf("%q is not a session id (it was sent in %s; the aipm command takes it from AIPM_SESSION): %s",
				audit.Clip([]byte(sess), 60), sessionHeader, core.SessionIDRule))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// coreCaller is the caller as the business rules see it: who was authenticated, plus the
// session the caller names. Authority comes from the first part only.
func coreCaller(ctx context.Context) core.Caller {
	c := callerOf(ctx)
	out := core.Caller{Human: c.role == gen.MeRoleHuman, From: c.name, Token: c.security}
	if r := requestOf(ctx); r != nil {
		if out.From == "" {
			out.From = clientAddress(r)
			if ip := net.ParseIP(out.From); ip != nil && ip.IsLoopback() {
				out.From = "AIPM's own machine"
			}
		}
		out.Session = r.Header.Get(sessionHeader)
		if said, err := url.PathUnescape(r.Header.Get(homeHeader)); err == nil {
			out.Home = said
		}
		out.Older = olderCommand(r)
	}
	return out
}

// actor is who the audit log says made a request: "human" only for an authenticated human,
// otherwise the agent session when the caller named a real one.
func (s *Server) actor(r *http.Request) string {
	return core.Caller{Human: s.isHuman(r), Session: r.Header.Get(sessionHeader), Token: callerOf(r.Context()).security}.Name()
}

// recorder captures the status and the start of the response body for the audit log.
type recorder struct {
	http.ResponseWriter
	status int
	buf    bytes.Buffer
}

func (r *recorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *recorder) Write(b []byte) (int, error) {
	if room := maxAuditBody - r.buf.Len(); room > 0 {
		if len(b) < room {
			room = len(b)
		}
		r.buf.Write(b[:room])
	}
	return r.ResponseWriter.Write(b)
}

func (r *recorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

const maxAuditBody = 64 << 10

// What a caller without credentials may send, and how much of it is worth keeping: nobody
// may fill the server's memory or its disk.
const (
	maxNobodyBody  = 16 << 10
	maxNobodyAudit = 1 << 10
)

const notLogged = "(not logged: holds a secret)"

// hookForLog is a hook call as the audit log keeps it. An aipm command from before it left them
// out still sends the human's prompts and the output of the agent's commands; only the names of
// such fields are written down.
func hookForLog(body []byte, room int) any {
	var req gen.HookRequest
	if json.Unmarshal(body, &req) != nil {
		return "(not logged: not a hook call that can be read)"
	}
	slim, leftOut := core.SlimHook(req.Native)
	out := map[string]any{"native": slim, "ctx": req.Ctx}
	if len(leftOut) > 0 {
		out["left_out"] = leftOut
	}
	raw, _ := json.Marshal(out)
	return audit.Body(raw, room)
}

// holdsSecrets reports whether what is sent to a path, and what it answers, may be a secret:
// signing in, and asking to be let in. It goes by the start of the path, so that a path that
// is only nearly right, and refused, does not put a secret in the log either.
func holdsSecrets(method, path string) bool {
	if strings.HasPrefix(path, "/api/v1/projects/") {
		return strings.Contains(path, "/vault/asks/") && strings.HasSuffix(path, "/login")
	}
	return method != http.MethodGet && (strings.HasPrefix(path, "/api/v1/login") || strings.HasPrefix(path, "/api/v1/pairings") || strings.HasPrefix(path, "/api/v1/vault"))
}

// forTheHumanOnly reports whether a path is of the Security list. What agents report there is for
// the human and for no agent, and agents read the audit log when they debug: so the log says that
// such a request came, from whom and how it ended, and nothing of what it carried.
func forTheHumanOnly(path string) bool {
	if rest, ok := strings.CutPrefix(path, "/api/v1/projects/"); ok {
		_, rest, _ = strings.Cut(rest, "/")
		return rest == "security" || strings.HasPrefix(rest, "security/")
	}
	// The tokens for that list are kept out the same way: a request about one carries its value.
	// And so are its tags, which are words about findings.
	for _, list := range []string{"/api/v1/security", "/api/v1/security-tokens", "/api/v1/security-tags"} {
		if path == list || strings.HasPrefix(path, list+"/") {
			return true
		}
	}
	return false
}

const notLoggedForHuman = "(not logged: for the human only)"

// toolForTheHuman names the tool of a request to /mcp that carries a report or an answer for the
// Security list: over HTTP a call of a tool is one such request, with all that the tool is given
// in it. It is "" for every other request.
func toolForTheHuman(path string, body []byte) string {
	if !strings.HasPrefix(path, "/mcp") || len(body) == 0 {
		return ""
	}
	type call struct {
		Method string `json:"method"`
		Params struct {
			Name string `json:"name"`
		} `json:"params"`
	}
	var calls []call
	if one := (call{}); json.Unmarshal(body, &one) == nil {
		calls = []call{one}
	} else if json.Unmarshal(body, &calls) != nil {
		// Not what this can read: rather kept out once too often than logged once.
		for _, tool := range []string{"security_report", "security_answer"} {
			if bytes.Contains(body, []byte(tool)) {
				return tool
			}
		}
		return ""
	}
	for _, c := range calls {
		if c.Method == "tools/call" && (c.Params.Name == "security_report" || c.Params.Name == "security_answer") {
			return c.Params.Name
		}
	}
	return ""
}

// findingInPath is what may stand where a path names a finding: its code or its id.
var findingInPath = regexp.MustCompile(`^(?:[Ss][0-9]{1,9}|sec_[a-z0-9]{1,40})$`)

// idInPath is what else an address under the Security list may name: a note or what somebody
// wrote, and a token, each by its id.
var idInPath = regexp.MustCompile(`^(?:sew|stk)_[a-z0-9]{1,40}$`)

// partsOfTheList are the words an address under the Security list is made of.
var partsOfTheList = map[string]bool{"questions": true, "notes": true, "comments": true, "answers": true, "tags": true}

// pathForLog is the path of a request as the audit log keeps it. Under the Security list only
// what an address is made of is kept: the names of its parts, a code or an id. Words that
// somebody put there, such as the title of a finding where its code belongs, or a tag, are part
// of the finding and not of the address. It is given the path as the router reads it.
func pathForLog(path string) string {
	if !forTheHumanOnly(strings.ToLower(path)) {
		return path
	}
	parts := strings.Split(path, "/")
	list := -1
	for i, part := range parts {
		if low := strings.ToLower(part); i >= 3 && (low == "security" || low == "security-tags" || low == "security-tokens") {
			list = i
			break
		}
	}
	if list < 0 {
		return path
	}
	tag := strings.ToLower(parts[list]) == "security-tags"
	for i := list + 1; i < len(parts); i++ {
		low := strings.ToLower(parts[i])
		switch {
		case parts[i] == "":
		case tag:
			// A tag, and whatever follows it: a slash in a tag makes more parts of it.
			parts[i] = "(a tag)"
		case i == list+1 && strings.ToLower(parts[list]) == "security":
			if !findingInPath.MatchString(parts[i]) {
				parts[i] = "(not a code)"
			}
		case partsOfTheList[low]:
			tag = low == "tags"
		case idInPath.MatchString(parts[i]):
		default:
			parts[i] = "(not logged)"
		}
	}
	return strings.Join(parts, "/")
}

// refusedForHuman is what the log keeps of a refusal on these paths. A refusal quotes what was
// sent, for who sent it: the log has that it was one, and why in the server's own word.
func refusedForHuman(response []byte) string {
	var told struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(response, &told) != nil || told.Error.Code == "" {
		return "(not logged: for the human only; refused)"
	}
	return "(not logged: for the human only; refused: " + string(audit.Clip([]byte(told.Error.Code), 60)) + ")"
}

// A question of the human about a finding goes to the agents of its project with the report. What
// carried one, the answer to a hook or the inbox, says so in the log and no more.
const notLoggedCarried = "(not logged: carries a security finding to its project)"

// note adds a field to the audit record of the request being handled. Handlers use it to say
// in words what a body that is not logged was about.
func note(ctx context.Context, key string, value any) {
	if fields, ok := ctx.Value(auditNoteKey).(map[string]any); ok {
		fields[key] = value
	}
}

// clientAddress is where a request comes from. Behind a proxy on this machine that is what
// the proxy says: the last entry of X-Forwarded-For, the only one the client cannot choose.
// It is for people to read and for limits; nothing is allowed because of it, as any process
// on this machine can pose as the proxy.
func clientAddress(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	lines := r.Header.Values("X-Forwarded-For")
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() || len(lines) == 0 {
		return host
	}
	last := lines[len(lines)-1]
	if ip := net.ParseIP(strings.TrimSpace(last[strings.LastIndex(last, ",")+1:])); ip != nil {
		return ip.String()
	}
	return host
}

// tokenAddress is the address a token for the Security list is used from, which the token may be
// bound to. What a proxy says of it counts only where the server was told that one stands in
// front of it (PublicURL): on a server that people reach directly, a caller on its machine would
// otherwise name any address it likes. Behind a proxy that still holds for a program on the
// server's own machine, which reaches the server past the proxy.
func (s *Server) tokenAddress(r *http.Request) string {
	if s.opts.PublicURL != "" {
		return clientAddress(r)
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// A token for the Security list is a credential wherever it stands. It belongs in the header
// that says who calls, which is never logged; put into an address, a query or a body by mistake,
// it would be in the log, which agents read.
var tokenInLog = regexp.MustCompile(strings.TrimSuffix(core.SecurityTokenPrefix, "_") + `(?:_|%5[Ff])[0-9A-Za-z_-]{6,}`)

const tokenNotLogged = core.SecurityTokenPrefix + "(not logged)"

// withoutTokens gives what goes into the audit log without the value of any token for the
// Security list, wherever in it one stands.
func withoutTokens(v any) any {
	switch x := v.(type) {
	case string:
		return tokenInLog.ReplaceAllString(x, tokenNotLogged)
	case []byte:
		return tokenInLog.ReplaceAll(x, []byte(tokenNotLogged))
	case json.RawMessage:
		return json.RawMessage(tokenInLog.ReplaceAll(x, []byte(tokenNotLogged)))
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[tokenInLog.ReplaceAllString(k, tokenNotLogged)] = withoutTokens(e)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = withoutTokens(e)
		}
		return out
	}
	return v
}

// asRouted is the path of a request as the router reads it: without doubled slashes and dots as
// it was sent, and then each part of it by itself with what was written in signs put back. A
// slash that was written in signs is part of a name there and parts nothing, so it stays written
// in signs.
func asRouted(u *url.URL) string {
	parts := strings.Split(path.Clean("/"+u.EscapedPath()), "/")
	for i, part := range parts {
		if plain, err := url.PathUnescape(part); err == nil {
			parts[i] = strings.ReplaceAll(plain, "/", "%2F")
		}
	}
	return strings.Join(parts, "/")
}

// audited writes one audit record per API or MCP request, including request bodies and,
// for changes and failures, the response.
func (s *Server) audited(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") && !strings.HasPrefix(r.URL.Path, "/mcp") {
			next.ServeHTTP(w, r)
			return
		}
		start, room := time.Now(), maxAuditBody
		if s.opts.Auth && callerOf(r.Context()).role == gen.MeRoleNone {
			room = maxNobodyAudit
			if r.Body != nil {
				r.Body = http.MaxBytesReader(w, r.Body, maxNobodyBody)
			}
		}
		// What is kept of a request is decided by its address, read in both ways that it can be
		// read, and whatever its capitals: as the router reads it, and with all that is written
		// in signs put back first. A request to /api/v1//login is sent on to /api/v1/login, and
		// its body is no less a secret on the way there. One to an address that does not exist
		// carries what it carries all the same. If either reading says that something is a
		// secret, or the human's alone, it is.
		routed, plain := asRouted(r.URL), path.Clean(r.URL.Path)
		where, also := strings.ToLower(routed), strings.ToLower(plain)
		either := func(is func(string) bool) bool { return is(where) || is(also) }
		// The log says where a request went as it was asked. Under the Security list it keeps only
		// what an address is made of.
		asked := r.URL.Path
		switch {
		case forTheHumanOnly(where):
			asked = pathForLog(routed)
		case forTheHumanOnly(also):
			asked = pathForLog(plain)
		}
		fields := map[string]any{
			"method": audit.Clip([]byte(r.Method), 80), "path": audit.Clip([]byte(asked), room), "actor": s.actor(r), "remote": r.RemoteAddr,
			"client": clientAddress(r),
		}
		if r.URL.RawQuery != "" {
			fields["query"] = audit.Clip([]byte(r.URL.RawQuery), room)
		}
		r = r.WithContext(context.WithValue(r.Context(), auditNoteKey, fields))
		if sess := r.Header.Get(sessionHeader); core.ValidSessionID(sess) {
			fields["session"] = sess
		} else if sess != "" {
			// Kept for debugging under another name, so that "session" always is one.
			fields["session_refused"] = audit.Clip([]byte(sess), 80)
		}
		if via := r.Header.Get(viaHeader); via != "" {
			fields["via"] = audit.Clip([]byte(via), 80)
		}
		if home := r.Header.Get(homeHeader); home != "" {
			fields["home"] = audit.Clip([]byte(home), 300)
		}
		if name := callerOf(r.Context()).name; name != "" {
			fields["token"] = name
		}
		// Secrets stay out of the log: what one signs in or asks to be let in with, and what one
		// gets for it.
		secretRequest := either(func(p string) bool { return holdsSecrets(r.Method, p) })
		secretResponse := secretRequest || (r.Method == http.MethodPost && either(func(p string) bool { return strings.HasPrefix(p, "/api/v1/tokens") }))
		if r.URL.Path == "/api/v1/events/stream" {
			fields["stream"] = "open"
			s.audit.Write("http", withoutTokens(fields).(map[string]any))
			end := &streamEnd{}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), streamEndKey, end)))
			closed := map[string]any{}
			for k, v := range fields {
				closed[k] = v
			}
			closed["stream"], closed["ms"] = "close", time.Since(start).Milliseconds()
			if end.reason != "" {
				closed["reason"] = end.reason
			}
			s.audit.Write("http", withoutTokens(closed).(map[string]any))
			return
		}
		// What agents report to the Security list is for the human and for no agent, and agents read
		// this log: by the path, or by the tool that a request to /mcp calls.
		forHuman := either(forTheHumanOnly)
		if r.Method == http.MethodPost && either(func(p string) bool { return strings.HasSuffix(p, "/pictures") }) {
			// A picture is megabytes of what nobody reads in a log, and may show what is nobody else's business.
			fields["request"] = "a picture"
		} else if r.Body != nil && r.Method != http.MethodGet {
			body, _ := io.ReadAll(io.LimitReader(r.Body, 4<<20))
			r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(body), r.Body))
			if tool := toolForTheHuman(where, body); tool != "" {
				forHuman, fields["tool"] = true, tool
			} else if tool := toolForTheHuman(also, body); tool != "" {
				forHuman, fields["tool"] = true, tool
			}
			if secretRequest && len(body) > 0 {
				fields["request"] = notLogged
			} else if forHuman && len(body) > 0 {
				fields["request"] = notLoggedForHuman
			} else if either(func(p string) bool { return strings.HasPrefix(p+"/", "/api/v1/hooks/") }) && len(body) > 0 {
				fields["request"] = hookForLog(body, room)
			} else if req := audit.Body(body, room); req != nil {
				fields["request"] = req
			}
		}
		rec := &recorder{ResponseWriter: w, status: 200}
		next.ServeHTTP(rec, r)
		fields["status"], fields["ms"] = rec.status, time.Since(start).Milliseconds()
		if r.Method != http.MethodGet || rec.status >= 400 {
			if secretResponse && rec.status < 400 && rec.buf.Len() > 0 {
				fields["response"] = notLogged
			} else if forHuman && rec.buf.Len() > 0 {
				fields["response"] = notLoggedForHuman
				if rec.status >= 400 {
					fields["response"] = refusedForHuman(rec.buf.Bytes())
				}
			} else if bytes.Contains(rec.buf.Bytes(), []byte(core.SecurityAsks)) {
				fields["response"] = notLoggedCarried
			} else if res := audit.Body(rec.buf.Bytes(), maxAuditBody); res != nil {
				fields["response"] = res
			}
		}
		s.audit.Write("http", withoutTokens(fields).(map[string]any))
	})
}

// AuditEvents copies every domain event into the audit log until ctx is done.
func (s *Server) AuditEvents(ctx context.Context) {
	for ctx.Err() == nil {
		ch, cancel := s.svc.Bus().Subscribe()
	loop:
		for {
			select {
			case ev, ok := <-ch:
				if !ok {
					break loop // dropped for being slow; subscribe again
				}
				fields := map[string]any{"seq": ev.Seq, "type": ev.Type, "actor": ev.Actor, "summary": ev.Summary, "data": ev.Data}
				for k, v := range map[string]*string{"project": ev.ProjectHandle, "plan_id": ev.PlanId, "item_id": ev.ItemId,
					"decision_id": ev.DecisionId, "session": ev.SessionId} {
					if v != nil {
						fields[k] = *v
					}
				}
				s.audit.Write("event", fields)
			case <-ctx.Done():
				cancel()
				return
			}
		}
		cancel()
	}
}

// stream is the live event stream (server-sent events) with replay.
//
// In remote mode a stream is only as good as the credentials it was opened with: they are
// looked at again before every event, at every ping, and at once when a token is revoked or
// a browser signs out. A stream whose credentials are gone is closed without another word;
// the client reconnects and is refused like any other request.
func (s *Server) stream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, 500, "internal", "streaming is not supported")
		return
	}
	ctx := r.Context()
	allowed := func() bool { return !s.opts.Auth || s.identify(r).role != gen.MeRoleNone }
	lost := func() {
		if end, ok := ctx.Value(streamEndKey).(*streamEnd); ok {
			end.reason = "the credentials it was opened with are no longer valid"
		}
	}
	// Listen for credential changes first, then look once more: a token revoked between the
	// credential check and this line would otherwise go unnoticed until the next event.
	changed, pairings := s.svc.CredentialsChanged(), s.svc.PairingsChanged()
	if !allowed() {
		lost()
		refuseNoCredentials(w)
		return
	}
	projectID, err := s.svc.EventsOf(ctx, coreCaller(ctx), r.URL.Query().Get("project"))
	if err != nil {
		writeErr(w, err)
		return
	}
	after, replay := int64(0), false
	for _, v := range []string{r.Header.Get("Last-Event-ID"), r.URL.Query().Get("after")} {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && v != "" {
			after, replay = n, true
			break
		}
	}
	ch, cancel := s.svc.Bus().Subscribe()
	defer cancel()

	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache, no-transform")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(200)
	fmt.Fprint(w, "retry: 2000\n: connected\n\n")
	flusher.Flush()

	send := func(ev gen.Event) {
		data, _ := json.Marshal(ev)
		fmt.Fprintf(w, "id: %d\nevent: aipm\ndata: %s\n\n", ev.Seq, data)
	}
	last := after
	if replay {
		missed, err := s.svc.EventsAfter(ctx, after, projectID, 2000)
		if err == nil {
			for _, ev := range missed {
				send(ev)
				last = ev.Seq
			}
			flusher.Flush()
		}
	}
	every := s.opts.StreamPing
	if every <= 0 {
		every = 20 * time.Second
	}
	ping := time.NewTicker(every)
	defer ping.Stop()
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				return // fell behind; the client reconnects and replays
			}
			if ev.Type == "settings.updated" && !coreCaller(ctx).Human {
				// The human may have allowed work across projects, or taken it back.
				if projectID, err = s.svc.EventsOf(ctx, coreCaller(ctx), r.URL.Query().Get("project")); err != nil {
					return
				}
			}
			if ev.Seq <= last || (projectID != "" && (ev.ProjectId == nil || *ev.ProjectId != projectID)) {
				continue
			}
			if !allowed() {
				lost()
				return
			}
			send(ev)
			last = ev.Seq
			flusher.Flush()
		case <-changed:
			changed = s.svc.CredentialsChanged()
			if !allowed() {
				lost()
				return
			}
		case <-pairings:
			// Somebody asks to be let in, or a request changed. Only the human is told, and only
			// that something changed: agents can read this stream too, and what a stranger calls
			// itself is nothing for the event log.
			pairings = s.svc.PairingsChanged()
			if s.identify(r).role == gen.MeRoleHuman {
				fmt.Fprint(w, "event: pairings\ndata: {}\n\n")
				flusher.Flush()
			}
		case <-ping.C:
			if !allowed() {
				lost()
				return
			}
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		case <-ctx.Done():
			return
		}
	}
}

func (s *Server) docs(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, docsPage)
}

const docsPage = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>AIPM API</title>
<style>
body{font:15px/1.5 system-ui,sans-serif;margin:0;padding:16px;max-width:980px;margin-inline:auto;color:#1c1917;background:#fffbeb}
h1{font-size:22px} a{color:#b45309} pre{background:#fff;border:2px solid #1c1917;border-radius:12px;padding:12px;overflow:auto;font-size:12.5px}
@media (prefers-color-scheme:dark){body{background:#1c1917;color:#fafaf9} pre{background:#292524;border-color:#fafaf9} a{color:#fbbf24}}
</style></head><body>
<h1>AIPM API</h1>
<p>The contract is an OpenAPI 3 document: <a href="/api/openapi.yaml">/api/openapi.yaml</a>. Import it into any OpenAPI tool, or read it below.</p>
<pre id="spec">Loading…</pre>
<script>fetch('/api/openapi.yaml').then(function(r){return r.text()}).then(function(t){document.getElementById('spec').textContent=t})</script>
</body></html>`

const placeholderPage = `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>AIPM</title></head><body style="font:16px system-ui;padding:24px">
<h1>AIPM is running</h1><p>The web UI is not built into this binary. Run <code>make build</code>. The API is at <a href="/api/docs">/api/docs</a>.</p>
</body></html>`

// static serves the embedded web app; unknown paths get the app shell so client-side
// routes such as /p/0x995 work on reload.
func (s *Server) static(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeError(w, 405, "method_not_allowed", "method not allowed")
		return
	}
	if s.opts.UI == nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, placeholderPage)
		return
	}
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	// The binary holds the page of the vault too, which only the vault itself serves.
	if info, err := fs.Stat(s.opts.UI, name); err == nil && !info.IsDir() && name != "vault.html" { // "/index.html" is sent on to "/"
		if strings.HasPrefix(name, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		http.ServeFileFS(w, r, s.opts.UI, name)
		return
	}
	// A missing file with an extension is a real 404; anything else is an app route.
	if ext := path.Ext(name); ext != "" && ext != ".html" {
		http.NotFound(w, r)
		return
	}
	if s.shell == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(s.shell)
}
