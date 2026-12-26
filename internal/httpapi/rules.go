package httpapi

import (
	"context"

	"github.com/7c/aipm/internal/api/gen"
)

// ---- house rules ----

func (a *api) GetRules(ctx context.Context, r gen.GetRulesRequestObject) (gen.GetRulesResponseObject, error) {
	out, err := a.s.svc.GetRules(ctx, string(val(r.Params.Agent)))
	if err != nil {
		return nil, err
	}
	return gen.GetRules200JSONResponse(out), nil
}

func (a *api) SaveRules(ctx context.Context, r gen.SaveRulesRequestObject) (gen.SaveRulesResponseObject, error) {
	out, err := a.s.svc.SaveRules(ctx, val(r.Body))
	if err != nil {
		return nil, err
	}
	return gen.SaveRules200JSONResponse(out), nil
}

func (a *api) ListRuleVersions(ctx context.Context, _ gen.ListRuleVersionsRequestObject) (gen.ListRuleVersionsResponseObject, error) {
	out, err := a.s.svc.ListRuleVersions(ctx)
	if err != nil {
		return nil, err
	}
	return gen.ListRuleVersions200JSONResponse(out), nil
}

func (a *api) RestoreRules(ctx context.Context, r gen.RestoreRulesRequestObject) (gen.RestoreRulesResponseObject, error) {
	out, err := a.s.svc.RestoreRules(ctx, r.Version)
	if err != nil {
		return nil, err
	}
	return gen.RestoreRules200JSONResponse(out), nil
}

func (a *api) ListRulesByProject(ctx context.Context, _ gen.ListRulesByProjectRequestObject) (gen.ListRulesByProjectResponseObject, error) {
	out, err := a.s.svc.ListRulesByProject(ctx)
	if err != nil {
		return nil, err
	}
	return gen.ListRulesByProject200JSONResponse(out), nil
}

func (a *api) TellRules(ctx context.Context, r gen.TellRulesRequestObject) (gen.TellRulesResponseObject, error) {
	out, err := a.s.svc.TellRules(ctx, val(val(r.Body).Projects))
	if err != nil {
		return nil, err
	}
	return gen.TellRules200JSONResponse{Told: out}, nil
}

func (a *api) ListRuleSuggestions(ctx context.Context, _ gen.ListRuleSuggestionsRequestObject) (gen.ListRuleSuggestionsResponseObject, error) {
	out, err := a.s.svc.ListRuleSuggestions(ctx)
	if err != nil {
		return nil, err
	}
	return gen.ListRuleSuggestions200JSONResponse(out), nil
}

func (a *api) DismissRuleSuggestion(ctx context.Context, r gen.DismissRuleSuggestionRequestObject) (gen.DismissRuleSuggestionResponseObject, error) {
	if err := a.s.svc.DismissRuleSuggestion(ctx, r.Suggestion); err != nil {
		return nil, err
	}
	return gen.DismissRuleSuggestion204Response{}, nil
}

func (a *api) GetProjectRules(ctx context.Context, r gen.GetProjectRulesRequestObject) (gen.GetProjectRulesResponseObject, error) {
	out, err := a.s.svc.GetProjectRules(ctx, r.Project)
	if err != nil {
		return nil, err
	}
	return gen.GetProjectRules200JSONResponse(out), nil
}

func (a *api) PatchProjectRules(ctx context.Context, r gen.PatchProjectRulesRequestObject) (gen.PatchProjectRulesResponseObject, error) {
	out, err := a.s.svc.PatchProjectRules(ctx, r.Project, val(r.Body))
	if err != nil {
		return nil, err
	}
	return gen.PatchProjectRules200JSONResponse(out), nil
}

func (a *api) ReportRulesFiles(ctx context.Context, r gen.ReportRulesFilesRequestObject) (gen.ReportRulesFilesResponseObject, error) {
	out, err := a.s.svc.ReportRulesFiles(ctx, r.Project, val(r.Body).Files, coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	return gen.ReportRulesFiles200JSONResponse(out), nil
}

// ---- servers that projects reach ----

func (a *api) ListServers(ctx context.Context, r gen.ListServersRequestObject) (gen.ListServersResponseObject, error) {
	out, err := a.s.svc.ListServersFor(ctx, coreCaller(ctx), val(r.Params.Name))
	if err != nil {
		return nil, err
	}
	return gen.ListServers200JSONResponse(out), nil
}
