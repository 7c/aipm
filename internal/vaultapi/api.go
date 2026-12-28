package vaultapi

import (
	"context"
	"net/http"

	"github.com/7c/aipm/internal/api/vaultgen"
)

// api answers the operations of the contract with what the vault does.
type api struct{ *Server }

var _ vaultgen.StrictServerInterface = (*api)(nil)

func or[T any](p *T) T {
	if p == nil {
		return *new(T)
	}
	return *p
}

// signedIn is an empty answer that gives the browser its cookie, or takes it away.
type signedIn struct {
	s     *Server
	token string
}

func (a signedIn) write(w http.ResponseWriter) error {
	c := &http.Cookie{Name: a.s.cookie(), Value: a.token, Path: "/", Secure: a.s.https, HttpOnly: true, SameSite: http.SameSiteStrictMode}
	if a.token == "" {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a signedIn) VisitSetUpResponse(w http.ResponseWriter) error   { return a.write(w) }
func (a signedIn) VisitSignInResponse(w http.ResponseWriter) error  { return a.write(w) }
func (a signedIn) VisitSignOutResponse(w http.ResponseWriter) error { return a.write(w) }

func (s *api) SetUp(ctx context.Context, r vaultgen.SetUpRequestObject) (vaultgen.SetUpResponseObject, error) {
	token, err := s.v.SetUp(ctx, r.Body.Code, r.Body.Passphrase)
	if err != nil {
		return nil, err
	}
	return signedIn{s.Server, token}, nil
}

func (s *api) SignIn(ctx context.Context, r vaultgen.SignInRequestObject) (vaultgen.SignInResponseObject, error) {
	token, err := s.v.SignIn(ctx, *r.Body)
	if err != nil {
		return nil, err
	}
	return signedIn{s.Server, token}, nil
}

func (s *api) SignOut(ctx context.Context, _ vaultgen.SignOutRequestObject) (vaultgen.SignOutResponseObject, error) {
	if token, ok := ctx.Value(cookieKey).(string); ok {
		s.v.SignOut(token)
	}
	return signedIn{s.Server, ""}, nil
}

func (s *api) Unlock(ctx context.Context, r vaultgen.UnlockRequestObject) (vaultgen.UnlockResponseObject, error) {
	if err := s.v.Unlock(ctx, callerOf(ctx), r.Body.Passphrase); err != nil {
		return nil, err
	}
	return vaultgen.Unlock204Response{}, nil
}

func (s *api) Lock(ctx context.Context, _ vaultgen.LockRequestObject) (vaultgen.LockResponseObject, error) {
	if err := s.v.Lock(ctx, callerOf(ctx)); err != nil {
		return nil, err
	}
	return vaultgen.Lock204Response{}, nil
}

func (s *api) GetState(ctx context.Context, _ vaultgen.GetStateRequestObject) (vaultgen.GetStateResponseObject, error) {
	return vaultgen.GetState200JSONResponse(s.v.State(ctx)), nil
}

func (s *api) GetMe(ctx context.Context, _ vaultgen.GetMeRequestObject) (vaultgen.GetMeResponseObject, error) {
	out, err := s.v.Me(ctx, callerOf(ctx))
	if err != nil {
		return nil, err
	}
	return vaultgen.GetMe200JSONResponse(out), nil
}

func (s *api) StartSignIn(ctx context.Context, _ vaultgen.StartSignInRequestObject) (vaultgen.StartSignInResponseObject, error) {
	out, err := s.v.StartSignIn(ctx)
	if err != nil {
		return nil, err
	}
	return vaultgen.StartSignIn200JSONResponse(out), nil
}

func (s *api) StartPasskey(ctx context.Context, _ vaultgen.StartPasskeyRequestObject) (vaultgen.StartPasskeyResponseObject, error) {
	out, err := s.v.StartPasskey(callerOf(ctx))
	if err != nil {
		return nil, err
	}
	return vaultgen.StartPasskey200JSONResponse(out), nil
}

func (s *api) Confirm(ctx context.Context, r vaultgen.ConfirmRequestObject) (vaultgen.ConfirmResponseObject, error) {
	out, err := s.v.Confirm(ctx, callerOf(ctx), r.Confirmation, *r.Body)
	if err != nil {
		return nil, err
	}
	return vaultgen.Confirm200JSONResponse(out), nil
}

func (s *api) ListPasskeys(ctx context.Context, _ vaultgen.ListPasskeysRequestObject) (vaultgen.ListPasskeysResponseObject, error) {
	out, err := s.v.ListPasskeys(ctx, callerOf(ctx))
	if err != nil {
		return nil, err
	}
	return vaultgen.ListPasskeys200JSONResponse(out), nil
}

func (s *api) AddPasskey(ctx context.Context, r vaultgen.AddPasskeyRequestObject) (vaultgen.AddPasskeyResponseObject, error) {
	out, err := s.v.AddPasskey(ctx, callerOf(ctx), *r.Body)
	if err != nil {
		return nil, err
	}
	return vaultgen.AddPasskey201JSONResponse(out), nil
}

func (s *api) RemovePasskey(ctx context.Context, r vaultgen.RemovePasskeyRequestObject) (vaultgen.RemovePasskeyResponseObject, error) {
	out, err := s.v.RemovePasskey(ctx, callerOf(ctx), r.Passkey)
	if err != nil {
		return nil, err
	}
	return vaultgen.RemovePasskey200JSONResponse(out), nil
}

func (s *api) ListDrivers(ctx context.Context, _ vaultgen.ListDriversRequestObject) (vaultgen.ListDriversResponseObject, error) {
	out, err := s.v.ListDrivers(callerOf(ctx))
	if err != nil {
		return nil, err
	}
	return vaultgen.ListDrivers200JSONResponse(out), nil
}

func (s *api) ServiceKey(ctx context.Context, r vaultgen.ServiceKeyRequestObject) (vaultgen.ServiceKeyResponseObject, error) {
	out, err := s.v.ServiceKey(callerOf(ctx), r.Driver, r.Params.Address)
	if err != nil {
		return nil, err
	}
	return vaultgen.ServiceKey200JSONResponse(out), nil
}

func (s *api) ListServices(ctx context.Context, _ vaultgen.ListServicesRequestObject) (vaultgen.ListServicesResponseObject, error) {
	out, err := s.v.ListServices(ctx, callerOf(ctx))
	if err != nil {
		return nil, err
	}
	return vaultgen.ListServices200JSONResponse(out), nil
}

func (s *api) AddService(ctx context.Context, r vaultgen.AddServiceRequestObject) (vaultgen.AddServiceResponseObject, error) {
	out, err := s.v.AddService(ctx, callerOf(ctx), *r.Body)
	if err != nil {
		return nil, err
	}
	return vaultgen.AddService201JSONResponse(out), nil
}

func (s *api) ChangeService(ctx context.Context, r vaultgen.ChangeServiceRequestObject) (vaultgen.ChangeServiceResponseObject, error) {
	out, err := s.v.ChangeService(ctx, callerOf(ctx), r.Service, *r.Body)
	if err != nil {
		return nil, err
	}
	return vaultgen.ChangeService200JSONResponse(out), nil
}

func (s *api) RemoveService(ctx context.Context, r vaultgen.RemoveServiceRequestObject) (vaultgen.RemoveServiceResponseObject, error) {
	out, err := s.v.RemoveService(ctx, callerOf(ctx), r.Service, or(r.Params.LeaveAccounts))
	if err != nil {
		return nil, err
	}
	return vaultgen.RemoveService200JSONResponse(out), nil
}

func (s *api) SetPassword(ctx context.Context, r vaultgen.SetPasswordRequestObject) (vaultgen.SetPasswordResponseObject, error) {
	out, err := s.v.SetPassword(ctx, callerOf(ctx), r.Service, *r.Body)
	if err != nil {
		return nil, err
	}
	return vaultgen.SetPassword200JSONResponse(out), nil
}

func (s *api) CheckService(ctx context.Context, r vaultgen.CheckServiceRequestObject) (vaultgen.CheckServiceResponseObject, error) {
	out, err := s.v.CheckService(ctx, callerOf(ctx), r.Service)
	if err != nil {
		return nil, err
	}
	return vaultgen.CheckService200JSONResponse(out), nil
}

func (s *api) ListPackages(ctx context.Context, _ vaultgen.ListPackagesRequestObject) (vaultgen.ListPackagesResponseObject, error) {
	out, err := s.v.ListPackages(ctx, callerOf(ctx))
	if err != nil {
		return nil, err
	}
	return vaultgen.ListPackages200JSONResponse(out), nil
}

func (s *api) AddPackage(ctx context.Context, r vaultgen.AddPackageRequestObject) (vaultgen.AddPackageResponseObject, error) {
	out, err := s.v.AddPackage(ctx, callerOf(ctx), *r.Body)
	if err != nil {
		return nil, err
	}
	return vaultgen.AddPackage201JSONResponse(out), nil
}

func (s *api) ChangePackage(ctx context.Context, r vaultgen.ChangePackageRequestObject) (vaultgen.ChangePackageResponseObject, error) {
	out, err := s.v.ChangePackage(ctx, callerOf(ctx), r.Package, *r.Body)
	if err != nil {
		return nil, err
	}
	return vaultgen.ChangePackage200JSONResponse(out), nil
}

func (s *api) RemovePackage(ctx context.Context, r vaultgen.RemovePackageRequestObject) (vaultgen.RemovePackageResponseObject, error) {
	out, err := s.v.RemovePackage(ctx, callerOf(ctx), r.Package)
	if err != nil {
		return nil, err
	}
	return vaultgen.RemovePackage200JSONResponse(out), nil
}

func (s *api) ListRequests(ctx context.Context, r vaultgen.ListRequestsRequestObject) (vaultgen.ListRequestsResponseObject, error) {
	out, err := s.v.ListRequests(ctx, callerOf(ctx), or(r.Params.Status), or(r.Params.Project))
	if err != nil {
		return nil, err
	}
	return vaultgen.ListRequests200JSONResponse(out), nil
}

func (s *api) Ask(ctx context.Context, r vaultgen.AskRequestObject) (vaultgen.AskResponseObject, error) {
	out, err := s.v.Ask(ctx, callerOf(ctx), *r.Body)
	if err != nil {
		return nil, err
	}
	return vaultgen.Ask201JSONResponse(out), nil
}

func (s *api) GetRequest(ctx context.Context, r vaultgen.GetRequestRequestObject) (vaultgen.GetRequestResponseObject, error) {
	out, err := s.v.GetRequest(ctx, callerOf(ctx), r.RequestId)
	if err != nil {
		return nil, err
	}
	return vaultgen.GetRequest200JSONResponse(out), nil
}

func (s *api) Approve(ctx context.Context, r vaultgen.ApproveRequestObject) (vaultgen.ApproveResponseObject, error) {
	out, err := s.v.Approve(ctx, callerOf(ctx), r.RequestId, *r.Body)
	if err != nil {
		return nil, err
	}
	return vaultgen.Approve200JSONResponse(out), nil
}

func (s *api) Decline(ctx context.Context, r vaultgen.DeclineRequestObject) (vaultgen.DeclineResponseObject, error) {
	out, err := s.v.Decline(ctx, callerOf(ctx), r.RequestId, r.Body.Note)
	if err != nil {
		return nil, err
	}
	return vaultgen.Decline200JSONResponse(out), nil
}

func (s *api) ListAccesses(ctx context.Context, r vaultgen.ListAccessesRequestObject) (vaultgen.ListAccessesResponseObject, error) {
	out, err := s.v.ListAccesses(ctx, callerOf(ctx), or(r.Params.Open), or(r.Params.Project))
	if err != nil {
		return nil, err
	}
	return vaultgen.ListAccesses200JSONResponse(out), nil
}

func (s *api) EndAccesses(ctx context.Context, r vaultgen.EndAccessesRequestObject) (vaultgen.EndAccessesResponseObject, error) {
	out, err := s.v.EndAccesses(ctx, callerOf(ctx), *r.Body)
	if err != nil {
		return nil, err
	}
	return vaultgen.EndAccesses200JSONResponse(out), nil
}

func (s *api) EndAccess(ctx context.Context, r vaultgen.EndAccessRequestObject) (vaultgen.EndAccessResponseObject, error) {
	out, err := s.v.EndAccess(ctx, callerOf(ctx), r.Access)
	if err != nil {
		return nil, err
	}
	return vaultgen.EndAccess200JSONResponse(out), nil
}

func (s *api) CollectLogin(ctx context.Context, r vaultgen.CollectLoginRequestObject) (vaultgen.CollectLoginResponseObject, error) {
	out, err := s.v.CollectLogin(ctx, callerOf(ctx), r.Access)
	if err != nil {
		return nil, err
	}
	return vaultgen.CollectLogin200JSONResponse(out), nil
}

func (s *api) EnterLogin(ctx context.Context, r vaultgen.EnterLoginRequestObject) (vaultgen.EnterLoginResponseObject, error) {
	out, err := s.v.EnterLogin(ctx, callerOf(ctx), r.Access, r.Body.Login)
	if err != nil {
		return nil, err
	}
	return vaultgen.EnterLogin200JSONResponse(out), nil
}

func (s *api) MarkRemoved(ctx context.Context, r vaultgen.MarkRemovedRequestObject) (vaultgen.MarkRemovedResponseObject, error) {
	out, err := s.v.MarkRemoved(ctx, callerOf(ctx), r.Access)
	if err != nil {
		return nil, err
	}
	return vaultgen.MarkRemoved200JSONResponse(out), nil
}

func (s *api) ListStanding(ctx context.Context, _ vaultgen.ListStandingRequestObject) (vaultgen.ListStandingResponseObject, error) {
	out, err := s.v.ListStanding(ctx, callerOf(ctx))
	if err != nil {
		return nil, err
	}
	return vaultgen.ListStanding200JSONResponse(out), nil
}

func (s *api) AddStanding(ctx context.Context, r vaultgen.AddStandingRequestObject) (vaultgen.AddStandingResponseObject, error) {
	out, err := s.v.AddStanding(ctx, callerOf(ctx), *r.Body)
	if err != nil {
		return nil, err
	}
	return vaultgen.AddStanding201JSONResponse(out), nil
}

func (s *api) RemoveStanding(ctx context.Context, r vaultgen.RemoveStandingRequestObject) (vaultgen.RemoveStandingResponseObject, error) {
	out, err := s.v.RemoveStanding(ctx, callerOf(ctx), r.Standing, or(r.Params.EndAccesses))
	if err != nil {
		return nil, err
	}
	return vaultgen.RemoveStanding200JSONResponse(out), nil
}

func (s *api) ListCoadmins(ctx context.Context, _ vaultgen.ListCoadminsRequestObject) (vaultgen.ListCoadminsResponseObject, error) {
	out, err := s.v.ListCoadmins(ctx, callerOf(ctx))
	if err != nil {
		return nil, err
	}
	return vaultgen.ListCoadmins200JSONResponse(out), nil
}

func (s *api) AddCoadmin(ctx context.Context, r vaultgen.AddCoadminRequestObject) (vaultgen.AddCoadminResponseObject, error) {
	out, err := s.v.AddCoadmin(ctx, callerOf(ctx), *r.Body)
	if err != nil {
		return nil, err
	}
	return vaultgen.AddCoadmin201JSONResponse(out), nil
}

func (s *api) ChangeCoadmin(ctx context.Context, r vaultgen.ChangeCoadminRequestObject) (vaultgen.ChangeCoadminResponseObject, error) {
	out, err := s.v.ChangeCoadmin(ctx, callerOf(ctx), r.Coadmin, *r.Body)
	if err != nil {
		return nil, err
	}
	return vaultgen.ChangeCoadmin200JSONResponse(out), nil
}

func (s *api) RemoveCoadmin(ctx context.Context, r vaultgen.RemoveCoadminRequestObject) (vaultgen.RemoveCoadminResponseObject, error) {
	out, err := s.v.RemoveCoadmin(ctx, callerOf(ctx), r.Coadmin, or(r.Params.EndAccesses))
	if err != nil {
		return nil, err
	}
	return vaultgen.RemoveCoadmin200JSONResponse(out), nil
}

func (s *api) ListClients(ctx context.Context, _ vaultgen.ListClientsRequestObject) (vaultgen.ListClientsResponseObject, error) {
	out, err := s.v.ListClients(ctx, callerOf(ctx))
	if err != nil {
		return nil, err
	}
	return vaultgen.ListClients200JSONResponse(out), nil
}

func (s *api) AddClient(ctx context.Context, r vaultgen.AddClientRequestObject) (vaultgen.AddClientResponseObject, error) {
	out, err := s.v.AddClient(ctx, callerOf(ctx), *r.Body)
	if err != nil {
		return nil, err
	}
	return vaultgen.AddClient201JSONResponse(out), nil
}

func (s *api) RemoveClient(ctx context.Context, r vaultgen.RemoveClientRequestObject) (vaultgen.RemoveClientResponseObject, error) {
	out, err := s.v.RemoveClient(ctx, callerOf(ctx), r.Client, or(r.Params.EndAccesses))
	if err != nil {
		return nil, err
	}
	return vaultgen.RemoveClient200JSONResponse(out), nil
}

func (s *api) ListLog(ctx context.Context, r vaultgen.ListLogRequestObject) (vaultgen.ListLogResponseObject, error) {
	out, err := s.v.Log(ctx, callerOf(ctx), or(r.Params.Before), or(r.Params.Limit))
	if err != nil {
		return nil, err
	}
	return vaultgen.ListLog200JSONResponse(out), nil
}
