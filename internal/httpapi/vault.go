package httpapi

import (
	"context"

	"github.com/7c/aipm/internal/api/gen"
)

// GetVault says which vault this server passes requests on to.
func (a *api) GetVault(ctx context.Context, _ gen.GetVaultRequestObject) (gen.GetVaultResponseObject, error) {
	return gen.GetVault200JSONResponse(a.s.svc.VaultLink(ctx)), nil
}

func (a *api) ConnectVault(ctx context.Context, r gen.ConnectVaultRequestObject) (gen.ConnectVaultResponseObject, error) {
	out, err := a.s.svc.ConnectVault(ctx, val(r.Body))
	if err != nil {
		return nil, err
	}
	note(ctx, "address", val(out.Address)) // the body is not logged, for its key
	return gen.ConnectVault200JSONResponse(out), nil
}

func (a *api) DisconnectVault(ctx context.Context, _ gen.DisconnectVaultRequestObject) (gen.DisconnectVaultResponseObject, error) {
	out, err := a.s.svc.DisconnectVault(ctx)
	if err != nil {
		return nil, err
	}
	return gen.DisconnectVault200JSONResponse(out), nil
}

func (a *api) GetProjectVault(ctx context.Context, r gen.GetProjectVaultRequestObject) (gen.GetProjectVaultResponseObject, error) {
	out, err := a.s.svc.ProjectVault(ctx, r.Project)
	if err != nil {
		return nil, err
	}
	return gen.GetProjectVault200JSONResponse(out), nil
}

func (a *api) AskVault(ctx context.Context, r gen.AskVaultRequestObject) (gen.AskVaultResponseObject, error) {
	out, err := a.s.svc.AskVault(ctx, r.Project, val(r.Body), val(r.Params.XAIPMSession))
	if err != nil {
		return nil, err
	}
	return gen.AskVault201JSONResponse(out), nil
}

func (a *api) CollectVaultLogin(ctx context.Context, r gen.CollectVaultLoginRequestObject) (gen.CollectVaultLoginResponseObject, error) {
	out, err := a.s.svc.CollectVaultLogin(ctx, r.Project, r.Ask)
	if err != nil {
		return nil, err
	}
	return gen.CollectVaultLogin200JSONResponse(out), nil
}

func (a *api) EndVaultAsk(ctx context.Context, r gen.EndVaultAskRequestObject) (gen.EndVaultAskResponseObject, error) {
	out, err := a.s.svc.EndVaultAsk(ctx, r.Project, r.Ask, coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	return gen.EndVaultAsk200JSONResponse(out), nil
}
