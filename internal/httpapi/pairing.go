package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/core"
)

// Being let in without a token: somebody asks, the human approves in a browser that is
// signed in, and the one who asked collects its credential (core/pairing.go).

// errAsksNobody is the answer of a server in local mode. There everybody on this machine is
// let in already, and whoever looks like the web UI counts as the human; a credential made on
// that ground would still work after credentials are turned on.
func errAsksNobody() *core.Error {
	return &core.Error{Status: http.StatusConflict, Code: "conflict", Message: "this server asks nobody for credentials, so there is nothing to ask for"}
}

// browserName says which browser a User-Agent header stands for, in a few fixed words. The
// human reads it when deciding whom to let in, so nothing of the header itself is shown.
func browserName(userAgent string) string {
	pick := func(words ...[2]string) string {
		for _, w := range words {
			if strings.Contains(userAgent, w[0]) {
				return w[1]
			}
		}
		return ""
	}
	app := pick([2]string{"Edg", "Edge"}, [2]string{"OPR/", "Opera"}, [2]string{"SamsungBrowser/", "Samsung Internet"},
		[2]string{"FxiOS/", "Firefox"}, [2]string{"Firefox/", "Firefox"}, [2]string{"CriOS/", "Chrome"}, [2]string{"Chrome/", "Chrome"},
		[2]string{"Safari/", "Safari"})
	if app == "" {
		app = "A browser"
	}
	device := pick([2]string{"iPhone", "iPhone"}, [2]string{"iPad", "iPad"}, [2]string{"Android", "Android"}, [2]string{"CrOS", "Chromebook"},
		[2]string{"Macintosh", "Mac"}, [2]string{"Windows", "Windows"}, [2]string{"Linux", "Linux"})
	if device == "" {
		return app
	}
	return app + " on " + device
}

// browser says which browser a request comes from.
func (a *api) browser(ctx context.Context) core.Browser {
	r := requestOf(ctx)
	if r == nil {
		return core.Browser{}
	}
	return core.Browser{Name: browserName(r.UserAgent()), Address: clientAddress(r)}
}

func notePairing(ctx context.Context, p gen.Pairing) {
	if p.Id != "" {
		note(ctx, "pairing", map[string]any{"id": p.Id, "kind": p.Kind, "name": p.Name, "address": p.Address, "state": p.State})
	}
}

// onPublicAddress reports whether a request came to the server's public address, or to this
// machine itself. With no public address set every name will do.
func (s *Server) onPublicAddress(r *http.Request) bool {
	public, err := url.Parse(s.opts.PublicURL)
	if s.opts.PublicURL == "" || err != nil || r == nil || isLoopbackName(r.Host) {
		return true
	}
	here, err := url.Parse("//" + r.Host)
	return err == nil && strings.EqualFold(here.Hostname(), public.Hostname())
}

func (a *api) CreatePairing(ctx context.Context, r gen.CreatePairingRequestObject) (gen.CreatePairingResponseObject, error) {
	if !a.s.opts.Auth {
		return nil, errAsksNobody()
	}
	body, from := val(r.Body), a.browser(ctx)
	name := val(body.Name)
	if body.Kind == gen.PairingBrowser {
		// A page on a name that was pointed at this server (DNS rebinding over plain HTTP) runs in
		// the human's own browser, and its request would come from the human's own address.
		if !a.s.onPublicAddress(requestOf(ctx)) {
			return nil, core.Forbidden("open AIPM at " + a.s.opts.PublicURL + " to sign in there")
		}
		name = from.Name
	}
	asked, err := a.s.svc.AskPairing(body.Kind, name, from.Address)
	if err != nil {
		return nil, err
	}
	notePairing(ctx, gen.Pairing{Id: asked.Id, Kind: asked.Kind, Name: asked.Name, Address: from.Address, State: gen.PairingWaiting})
	return gen.CreatePairing201JSONResponse(asked), nil
}

func (a *api) ListPairings(ctx context.Context, _ gen.ListPairingsRequestObject) (gen.ListPairingsResponseObject, error) {
	return gen.ListPairings200JSONResponse(a.s.svc.ListPairings()), nil
}

func (a *api) ApprovePairing(ctx context.Context, r gen.ApprovePairingRequestObject) (gen.ApprovePairingResponseObject, error) {
	p, err := a.s.svc.ApprovePairing(r.Pairing)
	notePairing(ctx, p)
	if err != nil {
		return nil, err
	}
	return gen.ApprovePairing204Response{}, nil
}

func (a *api) RefusePairing(ctx context.Context, r gen.RefusePairingRequestObject) (gen.RefusePairingResponseObject, error) {
	p, err := a.s.svc.RefusePairing(r.Pairing)
	notePairing(ctx, p)
	if err != nil {
		return nil, err
	}
	return gen.RefusePairing204Response{}, nil
}

func (a *api) CancelPairing(ctx context.Context, r gen.CancelPairingRequestObject) (gen.CancelPairingResponseObject, error) {
	if p, ok := a.s.svc.CancelPairing(val(r.Body).Secret); ok {
		notePairing(ctx, p)
	}
	return gen.CancelPairing204Response{}, nil
}

// collected is the answer to the one who asked. It is written by hand because the generated
// one sends a Set-Cookie header with every answer, and an empty one would do harm.
type collected struct {
	outcome gen.PairingOutcome
	cookie  string
}

func (c collected) VisitCollectPairingResponse(w http.ResponseWriter) error {
	if c.cookie != "" {
		w.Header().Set("Set-Cookie", c.cookie)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	return json.NewEncoder(w).Encode(c.outcome)
}

func (a *api) CollectPairing(ctx context.Context, r gen.CollectPairingRequestObject) (gen.CollectPairingResponseObject, error) {
	if !a.s.opts.Auth {
		return nil, errAsksNobody()
	}
	body := val(r.Body)
	wait := time.Duration(min(max(val(body.Wait), 0), 60)) * time.Second
	out, err := a.s.svc.CollectPairing(ctx, a.s.opts.AdminToken, body.Secret, wait, a.browser(ctx))
	notePairing(ctx, out.Request)
	if err != nil {
		return nil, err
	}
	answer := collected{outcome: out.PairingOutcome}
	if out.Session != "" {
		answer.cookie = sessionCookie(ctx, out.Session, int(core.HumanSessionTTL.Seconds()))
	}
	return answer, nil
}

// CreateLoginLink makes a link that signs one browser in. The secret is in the fragment: a
// browser does not send that part, so it reaches no proxy log and no Referer header.
func (a *api) CreateLoginLink(ctx context.Context, _ gen.CreateLoginLinkRequestObject) (gen.CreateLoginLinkResponseObject, error) {
	if !a.s.opts.Auth {
		return nil, errAsksNobody()
	}
	made, err := a.s.svc.NewLoginSecret()
	if err != nil {
		return nil, err
	}
	base := a.s.opts.PublicURL
	if r := requestOf(ctx); base == "" && r != nil {
		base = "http://" + r.Host
		if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
			base = "https://" + r.Host
		}
	}
	return gen.CreateLoginLink201JSONResponse{Url: base + "/#login=" + made.Secret, ExpiresAt: made.ExpiresAt, ExpiresIn: made.ExpiresIn}, nil
}

func (a *api) ListBrowsers(ctx context.Context, _ gen.ListBrowsersRequestObject) (gen.ListBrowsersResponseObject, error) {
	current := ""
	if r := requestOf(ctx); r != nil {
		current = a.s.signedIn(r)
	}
	out, err := a.s.svc.ListBrowsers(ctx, a.s.opts.AdminToken, current)
	if err != nil {
		return nil, err
	}
	return gen.ListBrowsers200JSONResponse(out), nil
}

func (a *api) SignOutBrowser(ctx context.Context, r gen.SignOutBrowserRequestObject) (gen.SignOutBrowserResponseObject, error) {
	if err := a.s.svc.SignOutBrowser(ctx, a.s.opts.AdminToken, r.Browser); err != nil {
		return nil, err
	}
	return gen.SignOutBrowser204Response{}, nil
}
