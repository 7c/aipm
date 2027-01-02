package httpapi

import (
	"context"
	"crypto/subtle"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/core"
)

// api implements the generated strict server interface by delegating to the core service.
// Errors are returned as Go errors and turned into JSON by the response error handler.
type api struct{ s *Server }

var _ gen.StrictServerInterface = (*api)(nil)

func val[T any](p *T) (v T) {
	if p != nil {
		v = *p
	}
	return v
}

// apiLevel is what clients can rely on (Health.level in the API contract says what each is).
const apiLevel = 3

func (a *api) GetHealth(ctx context.Context, _ gen.GetHealthRequestObject) (gen.GetHealthResponseObject, error) {
	level := apiLevel
	out := gen.GetHealth200JSONResponse{Status: "ok", Version: a.s.svc.Version, Time: time.Now().UTC(), Level: &level}
	// Which command has all there is for its agents: one that asks does not call itself behind for
	// a version that changed only the board.
	if enough := a.s.svc.EnoughForCommands(); enough != "" {
		out.Enough = &enough
	}
	if a.s.build != "" {
		out.UiBuild = &a.s.build
	}
	return out, nil
}

func (a *api) GetOverview(ctx context.Context, _ gen.GetOverviewRequestObject) (gen.GetOverviewResponseObject, error) {
	out, err := a.s.svc.Overview(ctx)
	if err != nil {
		return nil, err
	}
	// How much of the Security list waits is for the human and for nobody else.
	if out.SecurityWaiting, err = a.s.svc.SecurityWaiting(ctx, coreCaller(ctx)); err != nil {
		return nil, err
	}
	// So is how much feedback is new to them.
	if out.FeedbackNew, err = a.s.svc.FeedbackNew(ctx, coreCaller(ctx)); err != nil {
		return nil, err
	}
	return gen.GetOverview200JSONResponse(out), nil
}

func (a *api) GetBoard(ctx context.Context, _ gen.GetBoardRequestObject) (gen.GetBoardResponseObject, error) {
	out, err := a.s.svc.Board(ctx)
	if err != nil {
		return nil, err
	}
	return gen.GetBoard200JSONResponse(out), nil
}

func (a *api) GetHeatmap(ctx context.Context, r gen.GetHeatmapRequestObject) (gen.GetHeatmapResponseObject, error) {
	step, steps := 60, 24
	if r.Params.StepMinutes != nil {
		step = int(*r.Params.StepMinutes)
	}
	if r.Params.Steps != nil {
		steps = *r.Params.Steps
	}
	var (
		out gen.Heatmap
		err error
	)
	if r.Params.Edges != nil {
		// The steps are named one way or the other.
		if r.Params.Until != nil || r.Params.Steps != nil {
			return nil, &core.Error{Status: http.StatusBadRequest, Code: "bad_request", Message: "edges name every step: leave out until and steps beside them"}
		}
		out, err = a.s.svc.HeatmapBetween(ctx, *r.Params.Edges, step)
	} else {
		out, err = a.s.svc.Heatmap(ctx, val(r.Params.Until), step, steps)
	}
	if err != nil {
		return nil, err
	}
	return gen.GetHeatmap200JSONResponse(out), nil
}

func (a *api) GetVersionMap(ctx context.Context, r gen.GetVersionMapRequestObject) (gen.GetVersionMapResponseObject, error) {
	days := 28
	if r.Params.Days != nil {
		days = *r.Params.Days
	}
	var (
		out gen.VersionMap
		err error
	)
	if r.Params.Edges != nil {
		if r.Params.Until != nil || r.Params.Days != nil {
			return nil, &core.Error{Status: http.StatusBadRequest, Code: "bad_request", Message: "edges name every day: leave out until and days beside them"}
		}
		out, err = a.s.svc.VersionMapBetween(ctx, *r.Params.Edges)
	} else {
		out, err = a.s.svc.VersionMap(ctx, val(r.Params.Until), days)
	}
	if err != nil {
		return nil, err
	}
	return gen.GetVersionMap200JSONResponse(out), nil
}

func (a *api) Resolve(ctx context.Context, r gen.ResolveRequestObject) (gen.ResolveResponseObject, error) {
	out, err := a.s.svc.ResolveFor(ctx, coreCaller(ctx), r.Params.Q, val(r.Params.Project))
	if err != nil {
		return nil, err
	}
	return gen.Resolve200JSONResponse(out), nil
}

// ---- projects ----

func (a *api) ListProjects(ctx context.Context, r gen.ListProjectsRequestObject) (gen.ListProjectsResponseObject, error) {
	out, err := a.s.svc.ListProjectsFor(ctx, coreCaller(ctx), val(r.Params.Archived))
	if err != nil {
		return nil, err
	}
	return gen.ListProjects200JSONResponse(out), nil
}

func (a *api) EnsureProject(ctx context.Context, r gen.EnsureProjectRequestObject) (gen.EnsureProjectResponseObject, error) {
	out, err := a.s.svc.EnsureProjectFor(ctx, val(r.Body), coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	return gen.EnsureProject200JSONResponse(out), nil
}

func (a *api) GetProject(ctx context.Context, r gen.GetProjectRequestObject) (gen.GetProjectResponseObject, error) {
	out, err := a.s.svc.GetProject(ctx, r.Project)
	if err != nil {
		return nil, err
	}
	return gen.GetProject200JSONResponse(out), nil
}

func (a *api) GetProjectBrief(ctx context.Context, r gen.GetProjectBriefRequestObject) (gen.GetProjectBriefResponseObject, error) {
	text, err := a.s.svc.StatusText(ctx, r.Project)
	if err != nil {
		return nil, err
	}
	return gen.GetProjectBrief200JSONResponse{Text: text}, nil
}

func (a *api) PatchProject(ctx context.Context, r gen.PatchProjectRequestObject) (gen.PatchProjectResponseObject, error) {
	out, err := a.s.svc.PatchProject(ctx, r.Project, val(r.Body))
	if err != nil {
		return nil, err
	}
	return gen.PatchProject200JSONResponse(out), nil
}

func (a *api) RenameProject(ctx context.Context, r gen.RenameProjectRequestObject) (gen.RenameProjectResponseObject, error) {
	out, err := a.s.svc.RenameProject(ctx, r.Project, val(r.Body).Name, coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	return gen.RenameProject200JSONResponse(out), nil
}

func (a *api) DeleteProject(ctx context.Context, r gen.DeleteProjectRequestObject) (gen.DeleteProjectResponseObject, error) {
	if err := a.s.svc.DeleteProject(ctx, r.Project); err != nil {
		return nil, err
	}
	return gen.DeleteProject204Response{}, nil
}

// ---- plans and items ----

func (a *api) ListPlans(ctx context.Context, r gen.ListPlansRequestObject) (gen.ListPlansResponseObject, error) {
	out, err := a.s.svc.ListPlans(ctx, r.Project)
	if err != nil {
		return nil, err
	}
	return gen.ListPlans200JSONResponse(out), nil
}

func (a *api) CreatePlan(ctx context.Context, r gen.CreatePlanRequestObject) (gen.CreatePlanResponseObject, error) {
	out, err := a.s.svc.CreatePlan(ctx, r.Project, val(r.Body), val(r.Params.XAIPMSession))
	if err != nil {
		return nil, err
	}
	return gen.CreatePlan201JSONResponse(out), nil
}

func (a *api) GetPlan(ctx context.Context, r gen.GetPlanRequestObject) (gen.GetPlanResponseObject, error) {
	out, err := a.s.svc.GetPlan(ctx, r.Plan)
	if err != nil {
		return nil, err
	}
	return gen.GetPlan200JSONResponse(out), nil
}

func (a *api) PatchPlan(ctx context.Context, r gen.PatchPlanRequestObject) (gen.PatchPlanResponseObject, error) {
	out, err := a.s.svc.PatchPlan(ctx, r.Plan, val(r.Body), coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	return gen.PatchPlan200JSONResponse(out), nil
}

func (a *api) GetPlanDocument(ctx context.Context, r gen.GetPlanDocumentRequestObject) (gen.GetPlanDocumentResponseObject, error) {
	out, err := a.s.svc.GetPlanDocument(ctx, r.Plan, val(r.Params.Version))
	if err != nil {
		return nil, err
	}
	return gen.GetPlanDocument200JSONResponse(out), nil
}

func (a *api) PutPlanDocument(ctx context.Context, r gen.PutPlanDocumentRequestObject) (gen.PutPlanDocumentResponseObject, error) {
	out, err := a.s.svc.PutPlanDocument(ctx, r.Plan, val(r.Body).Document, val(r.Params.XAIPMSession))
	if err != nil {
		return nil, err
	}
	return gen.PutPlanDocument200JSONResponse(out), nil
}

func (a *api) SyncItems(ctx context.Context, r gen.SyncItemsRequestObject) (gen.SyncItemsResponseObject, error) {
	out, err := a.s.svc.SyncItems(ctx, r.Plan, val(r.Body), val(r.Params.XAIPMSession))
	if err != nil {
		return nil, err
	}
	return gen.SyncItems200JSONResponse(out), nil
}

func (a *api) PatchItem(ctx context.Context, r gen.PatchItemRequestObject) (gen.PatchItemResponseObject, error) {
	out, err := a.s.svc.PatchItem(ctx, r.Item, val(r.Body), val(r.Params.XAIPMSession))
	if err != nil {
		return nil, err
	}
	return gen.PatchItem200JSONResponse(out), nil
}

func (a *api) ReportProgress(ctx context.Context, r gen.ReportProgressRequestObject) (gen.ReportProgressResponseObject, error) {
	out, err := a.s.svc.ReportProgress(ctx, r.Project, val(r.Body), val(r.Params.XAIPMSession))
	if err != nil {
		return nil, err
	}
	return gen.ReportProgress200JSONResponse(out), nil
}

func (a *api) ReportActivity(ctx context.Context, r gen.ReportActivityRequestObject) (gen.ReportActivityResponseObject, error) {
	if err := a.s.svc.ReportActivity(ctx, r.Project, val(r.Body).Text, val(r.Params.XAIPMSession)); err != nil {
		return nil, err
	}
	return gen.ReportActivity204Response{}, nil
}

// ---- decisions ----

func (a *api) ListDecisions(ctx context.Context, r gen.ListDecisionsRequestObject) (gen.ListDecisionsResponseObject, error) {
	out, err := a.s.svc.ListDecisionsFor(ctx, coreCaller(ctx), string(val(r.Params.Status)))
	if err != nil {
		return nil, err
	}
	return gen.ListDecisions200JSONResponse(out), nil
}

func (a *api) ListProjectDecisions(ctx context.Context, r gen.ListProjectDecisionsRequestObject) (gen.ListProjectDecisionsResponseObject, error) {
	out, err := a.s.svc.ListDecisions(ctx, r.Project, string(val(r.Params.Status)))
	if err != nil {
		return nil, err
	}
	return gen.ListProjectDecisions200JSONResponse(out), nil
}

func (a *api) AskDecision(ctx context.Context, r gen.AskDecisionRequestObject) (gen.AskDecisionResponseObject, error) {
	out, err := a.s.svc.AskDecision(ctx, r.Project, val(r.Body), val(r.Params.XAIPMSession))
	if err != nil {
		return nil, err
	}
	return gen.AskDecision201JSONResponse(out), nil
}

func (a *api) GetDecision(ctx context.Context, r gen.GetDecisionRequestObject) (gen.GetDecisionResponseObject, error) {
	out, err := a.s.svc.GetDecision(ctx, r.Decision)
	if err != nil {
		return nil, err
	}
	return gen.GetDecision200JSONResponse(out), nil
}

func (a *api) AnswerDecision(ctx context.Context, r gen.AnswerDecisionRequestObject) (gen.AnswerDecisionResponseObject, error) {
	out, err := a.s.svc.AnswerDecision(ctx, r.Decision, val(r.Body))
	if err != nil {
		return nil, err
	}
	return gen.AnswerDecision200JSONResponse(out), nil
}

func (a *api) DismissDecisions(ctx context.Context, r gen.DismissDecisionsRequestObject) (gen.DismissDecisionsResponseObject, error) {
	out, err := a.s.svc.DismissDecisions(ctx, val(r.Body))
	if err != nil {
		return nil, err
	}
	return gen.DismissDecisions200JSONResponse(out), nil
}

func (a *api) RecordChatAnswer(ctx context.Context, r gen.RecordChatAnswerRequestObject) (gen.RecordChatAnswerResponseObject, error) {
	out, err := a.s.svc.RecordChatAnswer(ctx, r.Decision, val(r.Body), val(r.Params.XAIPMSession))
	if err != nil {
		return nil, err
	}
	return gen.RecordChatAnswer200JSONResponse(out), nil
}

func (a *api) AskRevision(ctx context.Context, r gen.AskRevisionRequestObject) (gen.AskRevisionResponseObject, error) {
	out, err := a.s.svc.AskRevision(ctx, r.Decision, val(r.Body))
	if err != nil {
		return nil, err
	}
	return gen.AskRevision200JSONResponse(out), nil
}

func (a *api) ReviseDecision(ctx context.Context, r gen.ReviseDecisionRequestObject) (gen.ReviseDecisionResponseObject, error) {
	out, err := a.s.svc.ReviseDecision(ctx, r.Decision, val(r.Body), val(r.Params.XAIPMSession))
	if err != nil {
		return nil, err
	}
	return gen.ReviseDecision200JSONResponse(out), nil
}

func (a *api) WithdrawDecision(ctx context.Context, r gen.WithdrawDecisionRequestObject) (gen.WithdrawDecisionResponseObject, error) {
	out, err := a.s.svc.WithdrawDecision(ctx, r.Decision, val(r.Params.XAIPMSession))
	if err != nil {
		return nil, err
	}
	return gen.WithdrawDecision200JSONResponse(out), nil
}

// ---- inbox ----

func (a *api) GetInbox(ctx context.Context, r gen.GetInboxRequestObject) (gen.GetInboxResponseObject, error) {
	wait := time.Duration(val(r.Params.Wait)) * time.Second
	out, err := a.s.svc.GetInbox(ctx, r.Project, val(r.Params.XAIPMSession), wait, val(r.Params.Via))
	if err != nil {
		return nil, err
	}
	return gen.GetInbox200JSONResponse(out), nil
}

func (a *api) AckInbox(ctx context.Context, r gen.AckInboxRequestObject) (gen.AckInboxResponseObject, error) {
	in := val(r.Body)
	out, err := a.s.svc.AckInbox(ctx, r.Project, in.Ids, val(in.Reply), val(r.Params.XAIPMSession))
	if err != nil {
		return nil, err
	}
	return gen.AckInbox200JSONResponse(out), nil
}

func (a *api) ListMessages(ctx context.Context, r gen.ListMessagesRequestObject) (gen.ListMessagesResponseObject, error) {
	out, err := a.s.svc.ListMessages(ctx, r.Project)
	if err != nil {
		return nil, err
	}
	return gen.ListMessages200JSONResponse(out), nil
}

func (a *api) CreateNote(ctx context.Context, r gen.CreateNoteRequestObject) (gen.CreateNoteResponseObject, error) {
	out, err := a.s.svc.CreateNote(ctx, r.Project, val(r.Body))
	if err != nil {
		return nil, err
	}
	return gen.CreateNote201JSONResponse(out), nil
}

// ---- sessions, hooks, events ----

func (a *api) ListSessions(ctx context.Context, r gen.ListSessionsRequestObject) (gen.ListSessionsResponseObject, error) {
	out, err := a.s.svc.ListSessionsFor(ctx, coreCaller(ctx), val(r.Params.Project), val(r.Params.IncludeEnded))
	if err != nil {
		return nil, err
	}
	return gen.ListSessions200JSONResponse(out), nil
}

func (a *api) WakeSession(ctx context.Context, r gen.WakeSessionRequestObject) (gen.WakeSessionResponseObject, error) {
	out, err := a.s.svc.WakeSession(ctx, r.Session)
	if err != nil {
		return nil, err
	}
	return gen.WakeSession202JSONResponse(out), nil
}

func (a *api) IngestHook(ctx context.Context, r gen.IngestHookRequestObject) (gen.IngestHookResponseObject, error) {
	out, err := a.s.svc.HandleHook(ctx, string(r.Agent), val(r.Body))
	if err != nil {
		return nil, err
	}
	return gen.IngestHook200JSONResponse(out), nil
}

func (a *api) ListEvents(ctx context.Context, r gen.ListEventsRequestObject) (gen.ListEventsResponseObject, error) {
	out, err := a.s.svc.ListEventsFor(ctx, coreCaller(ctx), val(r.Params.Project), val(r.Params.Before), val(r.Params.Limit))
	if err != nil {
		return nil, err
	}
	return gen.ListEvents200JSONResponse(out), nil
}

func (a *api) GetSettings(ctx context.Context, _ gen.GetSettingsRequestObject) (gen.GetSettingsResponseObject, error) {
	out, err := a.s.svc.GetSettings(ctx)
	if err != nil {
		return nil, err
	}
	return gen.GetSettings200JSONResponse(out), nil
}

func (a *api) PatchSettings(ctx context.Context, r gen.PatchSettingsRequestObject) (gen.PatchSettingsResponseObject, error) {
	out, err := a.s.svc.PatchSettings(ctx, val(r.Body))
	if err != nil {
		return nil, err
	}
	return gen.PatchSettings200JSONResponse(out), nil
}

// ---- who is calling, signing in, agent tokens ----

func (a *api) me(c caller) gen.Me {
	me := gen.Me{Role: c.role, AuthRequired: a.s.opts.Auth}
	if c.security != nil {
		scopes := []string{}
		if c.security.Read {
			scopes = append(scopes, string(gen.SecurityScopeRead))
		}
		if c.security.Write {
			scopes = append(scopes, string(gen.SecurityScopeWrite))
		}
		me.Scopes = &scopes
	}
	if c.name != "" {
		me.Name = &c.name
	}
	return me
}

func (a *api) GetMe(ctx context.Context, _ gen.GetMeRequestObject) (gen.GetMeResponseObject, error) {
	return gen.GetMe200JSONResponse(a.me(callerOf(ctx))), nil
}

// sessionCookie builds the cookie of a signed-in browser. It is out of reach of page
// scripts, never sent along with requests from other sites, and kept to TLS when the
// browser reached the server over TLS (directly or through a proxy).
func sessionCookie(ctx context.Context, value string, maxAge int) string {
	c := http.Cookie{Name: SessionCookie, Value: value, Path: "/", MaxAge: maxAge, HttpOnly: true, SameSite: http.SameSiteStrictMode}
	if r := requestOf(ctx); r != nil {
		c.Secure = r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	}
	return c.String()
}

func (a *api) Login(ctx context.Context, r gen.LoginRequestObject) (gen.LoginResponseObject, error) {
	token, admin := strings.TrimSpace(val(r.Body).Token), a.s.opts.AdminToken
	if admin == "" || token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(admin)) != 1 {
		return nil, core.Unauthorized("that is not the admin token of this server")
	}
	value, _, err := a.s.svc.NewHumanSession(ctx, admin, a.browser(ctx))
	if err != nil {
		return nil, err
	}
	return gen.Login200JSONResponse{
		Body:    a.me(caller{role: gen.MeRoleHuman}),
		Headers: gen.Login200ResponseHeaders{SetCookie: sessionCookie(ctx, value, int(core.HumanSessionTTL.Seconds()))},
	}, nil
}

func (a *api) Logout(ctx context.Context, _ gen.LogoutRequestObject) (gen.LogoutResponseObject, error) {
	if r := requestOf(ctx); r != nil {
		if value := a.s.signedIn(r); value != "" {
			if err := a.s.svc.EndHumanSession(ctx, a.s.opts.AdminToken, value); err != nil {
				return nil, err
			}
		}
	}
	return gen.Logout204Response{Headers: gen.Logout204ResponseHeaders{SetCookie: sessionCookie(ctx, "", -1)}}, nil
}

func (a *api) ListTokens(ctx context.Context, _ gen.ListTokensRequestObject) (gen.ListTokensResponseObject, error) {
	out, err := a.s.svc.ListAgentTokens(ctx)
	if err != nil {
		return nil, err
	}
	return gen.ListTokens200JSONResponse(out), nil
}

func (a *api) CreateToken(ctx context.Context, r gen.CreateTokenRequestObject) (gen.CreateTokenResponseObject, error) {
	out, err := a.s.svc.CreateAgentToken(ctx, val(r.Body).Name)
	if err != nil {
		return nil, err
	}
	return gen.CreateToken201JSONResponse(out), nil
}

func (a *api) RevokeToken(ctx context.Context, r gen.RevokeTokenRequestObject) (gen.RevokeTokenResponseObject, error) {
	if err := a.s.svc.RevokeAgentToken(ctx, r.Token); err != nil {
		return nil, err
	}
	return gen.RevokeToken204Response{}, nil
}

// ---- rounds: catching up and going through what needs the human ----

func (a *api) GetCatchup(ctx context.Context, _ gen.GetCatchupRequestObject) (gen.GetCatchupResponseObject, error) {
	out, err := a.s.svc.GetCatchup(ctx)
	if err != nil {
		return nil, err
	}
	return gen.GetCatchup200JSONResponse(out), nil
}

func (a *api) MarkCaughtUp(ctx context.Context, r gen.MarkCaughtUpRequestObject) (gen.MarkCaughtUpResponseObject, error) {
	in := val(r.Body)
	mark := a.s.svc.MarkCaughtUp
	if in.Project != nil {
		mark = func(ctx context.Context, seq *int64) (gen.Catchup, error) {
			return a.s.svc.MarkProjectCaughtUp(ctx, *in.Project, seq)
		}
	}
	out, err := mark(ctx, in.Seq)
	if err != nil {
		return nil, err
	}
	return gen.MarkCaughtUp200JSONResponse(out), nil
}

func (a *api) GetProjectNews(ctx context.Context, r gen.GetProjectNewsRequestObject) (gen.GetProjectNewsResponseObject, error) {
	out, err := a.s.svc.GetProjectNews(ctx, r.Project)
	if err != nil {
		return nil, err
	}
	return gen.GetProjectNews200JSONResponse(out), nil
}

func (a *api) GetNeeds(ctx context.Context, _ gen.GetNeedsRequestObject) (gen.GetNeedsResponseObject, error) {
	out, err := a.s.svc.Needs(ctx)
	if err != nil {
		return nil, err
	}
	return gen.GetNeeds200JSONResponse(out), nil
}

func (a *api) ListUnheeded(ctx context.Context, _ gen.ListUnheededRequestObject) (gen.ListUnheededResponseObject, error) {
	out, err := a.s.svc.ListUnheeded(ctx)
	if err != nil {
		return nil, err
	}
	return gen.ListUnheeded200JSONResponse(out), nil
}

func (a *api) SettleUnheeded(ctx context.Context, r gen.SettleUnheededRequestObject) (gen.SettleUnheededResponseObject, error) {
	out, err := a.s.svc.SettleUnheeded(ctx, r.Message, val(r.Body).Action)
	if err != nil {
		return nil, err
	}
	return gen.SettleUnheeded200JSONResponse(out), nil
}

func (a *api) ReviewItem(ctx context.Context, r gen.ReviewItemRequestObject) (gen.ReviewItemResponseObject, error) {
	in := val(r.Body)
	out, err := a.s.svc.ReviewItem(ctx, r.Item, in.Accept, val(in.Note))
	if err != nil {
		return nil, err
	}
	return gen.ReviewItem200JSONResponse(out), nil
}

func (a *api) GetRounds(ctx context.Context, _ gen.GetRoundsRequestObject) (gen.GetRoundsResponseObject, error) {
	out, err := a.s.svc.GetRounds(ctx)
	if err != nil {
		return nil, err
	}
	return gen.GetRounds200JSONResponse(out), nil
}

func (a *api) GetTodoRounds(ctx context.Context, r gen.GetTodoRoundsRequestObject) (gen.GetTodoRoundsResponseObject, error) {
	project := ""
	if r.Params.Project != nil {
		project = *r.Params.Project
	}
	out, err := a.s.svc.GetTodoRounds(ctx, project)
	if err != nil {
		return nil, err
	}
	return gen.GetTodoRounds200JSONResponse(out), nil
}

func (a *api) GetSendoff(ctx context.Context, _ gen.GetSendoffRequestObject) (gen.GetSendoffResponseObject, error) {
	out, err := a.s.svc.GetSendoff(ctx)
	if err != nil {
		return nil, err
	}
	// The outlook is for everyone who works here; what the human said before is theirs, as in
	// GetSaidBefore.
	if callerOf(ctx).role != gen.MeRoleHuman {
		out.SaidBefore = []gen.SaidBefore{}
	}
	return gen.GetSendoff200JSONResponse(out), nil
}

func (a *api) GetSaidBefore(ctx context.Context, r gen.GetSaidBeforeRequestObject) (gen.GetSaidBeforeResponseObject, error) {
	project := ""
	if r.Params.Project != nil {
		project = *r.Params.Project
	}
	out, err := a.s.svc.SaidBefore(ctx, project)
	if err != nil {
		return nil, err
	}
	return gen.GetSaidBefore200JSONResponse(out), nil
}

func (a *api) SendOff(ctx context.Context, r gen.SendOffRequestObject) (gen.SendOffResponseObject, error) {
	out, err := a.s.svc.SendOff(ctx, val(r.Body))
	if err != nil {
		return nil, err
	}
	return gen.SendOff201JSONResponse(out), nil
}

func (a *api) SnoozeDecision(ctx context.Context, r gen.SnoozeDecisionRequestObject) (gen.SnoozeDecisionResponseObject, error) {
	minutes := 60
	if r.Body != nil && r.Body.Minutes != nil {
		minutes = *r.Body.Minutes
	}
	out, err := a.s.svc.SnoozeDecision(ctx, r.Decision, minutes)
	if err != nil {
		return nil, err
	}
	return gen.SnoozeDecision200JSONResponse(out), nil
}

// ---- up next: what the human lined up for a project ----

func (a *api) GetQueue(ctx context.Context, r gen.GetQueueRequestObject) (gen.GetQueueResponseObject, error) {
	out, err := a.s.svc.GetQueue(ctx, r.Project)
	if err != nil {
		return nil, err
	}
	return gen.GetQueue200JSONResponse(out), nil
}

func (a *api) AddToQueue(ctx context.Context, r gen.AddToQueueRequestObject) (gen.AddToQueueResponseObject, error) {
	out, err := a.s.svc.AddToQueue(ctx, r.Project, val(r.Body))
	if err != nil {
		return nil, err
	}
	return gen.AddToQueue201JSONResponse(out), nil
}

func (a *api) PatchQueue(ctx context.Context, r gen.PatchQueueRequestObject) (gen.PatchQueueResponseObject, error) {
	out, err := a.s.svc.PatchQueue(ctx, r.Project, val(r.Body))
	if err != nil {
		return nil, err
	}
	return gen.PatchQueue200JSONResponse(out), nil
}

func (a *api) PatchQueueEntry(ctx context.Context, r gen.PatchQueueEntryRequestObject) (gen.PatchQueueEntryResponseObject, error) {
	out, err := a.s.svc.PatchQueueEntry(ctx, r.Entry, val(r.Body))
	if err != nil {
		return nil, err
	}
	return gen.PatchQueueEntry200JSONResponse(out), nil
}

func (a *api) RemoveQueueEntry(ctx context.Context, r gen.RemoveQueueEntryRequestObject) (gen.RemoveQueueEntryResponseObject, error) {
	out, err := a.s.svc.RemoveQueueEntry(ctx, r.Entry)
	if err != nil {
		return nil, err
	}
	return gen.RemoveQueueEntry200JSONResponse(out), nil
}

// ---- todos ----

func (a *api) ListTodos(ctx context.Context, r gen.ListTodosRequestObject) (gen.ListTodosResponseObject, error) {
	state := ""
	if r.Params.State != nil {
		state = string(*r.Params.State)
	}
	out, err := a.s.svc.ListTodos(ctx, r.Project, val(r.Params.Owner), state)
	if err != nil {
		return nil, err
	}
	return gen.ListTodos200JSONResponse(out), nil
}

func (a *api) CreateTodo(ctx context.Context, r gen.CreateTodoRequestObject) (gen.CreateTodoResponseObject, error) {
	out, err := a.s.svc.CreateTodo(ctx, r.Project, val(r.Body), coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	return gen.CreateTodo201JSONResponse(out), nil
}

func (a *api) SyncTodos(ctx context.Context, r gen.SyncTodosRequestObject) (gen.SyncTodosResponseObject, error) {
	out, err := a.s.svc.SyncTodos(ctx, r.Project, val(r.Body), coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	return gen.SyncTodos200JSONResponse(out), nil
}

func (a *api) UpdateTodo(ctx context.Context, r gen.UpdateTodoRequestObject) (gen.UpdateTodoResponseObject, error) {
	out, err := a.s.svc.UpdateTodo(ctx, r.Todo, val(r.Body), coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	return gen.UpdateTodo200JSONResponse(out), nil
}

func (a *api) AddPicture(ctx context.Context, r gen.AddPictureRequestObject) (gen.AddPictureResponseObject, error) {
	out, err := a.s.svc.AddPicture(ctx, r.Project, r.Body)
	if err != nil {
		return nil, err
	}
	return gen.AddPicture201JSONResponse(out), nil
}

func (a *api) GetPicture(ctx context.Context, r gen.GetPictureRequestObject) (gen.GetPictureResponseObject, error) {
	p, data, err := a.s.svc.GetPicture(ctx, r.Picture)
	if err != nil {
		return nil, err
	}
	return pictureResponse{p, data}, nil
}

// pictureResponse hands a picture out under its own type, and so that a browser shows it and does
// nothing else with it: it does not guess another type, runs nothing in it, and loads nothing for it.
type pictureResponse struct {
	picture gen.Picture
	data    []byte
}

func (r pictureResponse) VisitGetPictureResponse(w http.ResponseWriter) error {
	h := w.Header()
	h.Set("Content-Type", r.picture.Type)
	h.Set("Content-Length", strconv.Itoa(len(r.data)))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Content-Disposition", `inline; filename="`+r.picture.Id+"."+strings.TrimPrefix(r.picture.Type, "image/")+`"`)
	// It never changes, and it is the human's: a browser may keep it, nothing between it and the server may.
	h.Set("Cache-Control", "private, max-age=86400, immutable")
	w.WriteHeader(http.StatusOK)
	_, err := w.Write(r.data)
	return err
}

func (a *api) UndoTodo(ctx context.Context, r gen.UndoTodoRequestObject) (gen.UndoTodoResponseObject, error) {
	out, err := a.s.svc.UndoTodo(ctx, r.Todo, coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	return gen.UndoTodo200JSONResponse(out), nil
}

func (a *api) DeleteTodo(ctx context.Context, r gen.DeleteTodoRequestObject) (gen.DeleteTodoResponseObject, error) {
	if err := a.s.svc.DeleteTodo(ctx, r.Todo, coreCaller(ctx)); err != nil {
		return nil, err
	}
	return gen.DeleteTodo204Response{}, nil
}

// ---- the Security list: agents write, only the human reads ----

func (a *api) ListSecurity(ctx context.Context, _ gen.ListSecurityRequestObject) (gen.ListSecurityResponseObject, error) {
	out, err := a.s.svc.ListSecurity(ctx, coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	return gen.ListSecurity200JSONResponse(out), nil
}

func (a *api) UpdateSecurity(ctx context.Context, r gen.UpdateSecurityRequestObject) (gen.UpdateSecurityResponseObject, error) {
	out, err := a.s.svc.UpdateSecurity(ctx, r.Finding, val(r.Body), coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	return gen.UpdateSecurity200JSONResponse(out), nil
}

func (a *api) AskSecurity(ctx context.Context, r gen.AskSecurityRequestObject) (gen.AskSecurityResponseObject, error) {
	out, err := a.s.svc.AskSecurity(ctx, r.Finding, val(r.Body), coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	return gen.AskSecurity201JSONResponse(out), nil
}

func (a *api) ReportSecurity(ctx context.Context, r gen.ReportSecurityRequestObject) (gen.ReportSecurityResponseObject, error) {
	out, created, err := a.s.svc.ReportSecurity(ctx, r.Project, val(r.Body), coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	// What a request that is not logged was about, as far as the log may say.
	note(ctx, "finding", out.Code)
	if !created {
		return gen.ReportSecurity200JSONResponse(out), nil
	}
	return gen.ReportSecurity201JSONResponse(out), nil
}

func (a *api) AnswerSecurity(ctx context.Context, r gen.AnswerSecurityRequestObject) (gen.AnswerSecurityResponseObject, error) {
	out, err := a.s.svc.AnswerSecurity(ctx, r.Project, r.Finding, val(r.Body), coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	return gen.AnswerSecurity201JSONResponse(out), nil
}

func (a *api) AddSecurityNote(ctx context.Context, r gen.AddSecurityNoteRequestObject) (gen.AddSecurityNoteResponseObject, error) {
	out, err := a.s.svc.AddSecurityNote(ctx, r.Finding, val(r.Body), coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	return gen.AddSecurityNote201JSONResponse(out), nil
}

func (a *api) UpdateSecurityNote(ctx context.Context, r gen.UpdateSecurityNoteRequestObject) (gen.UpdateSecurityNoteResponseObject, error) {
	out, err := a.s.svc.UpdateSecurityNote(ctx, r.Finding, r.Note, val(r.Body), coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	return gen.UpdateSecurityNote200JSONResponse(out), nil
}

func (a *api) DeleteSecurityNote(ctx context.Context, r gen.DeleteSecurityNoteRequestObject) (gen.DeleteSecurityNoteResponseObject, error) {
	out, err := a.s.svc.DeleteSecurityNote(ctx, r.Finding, r.Note, coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	return gen.DeleteSecurityNote200JSONResponse(out), nil
}

// ---- one finding and the tokens for the Security list ----

func (a *api) GetSecurity(ctx context.Context, r gen.GetSecurityRequestObject) (gen.GetSecurityResponseObject, error) {
	out, err := a.s.svc.GetSecurity(ctx, r.Finding, coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	return gen.GetSecurity200JSONResponse(out), nil
}

func (a *api) CommentSecurity(ctx context.Context, r gen.CommentSecurityRequestObject) (gen.CommentSecurityResponseObject, error) {
	out, err := a.s.svc.CommentSecurity(ctx, r.Finding, val(r.Body), coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	return gen.CommentSecurity201JSONResponse(out), nil
}

func (a *api) CreateSecurity(ctx context.Context, r gen.CreateSecurityRequestObject) (gen.CreateSecurityResponseObject, error) {
	out, created, err := a.s.svc.CreateSecurity(ctx, val(r.Body), coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	if !created {
		return gen.CreateSecurity200JSONResponse(out), nil
	}
	return gen.CreateSecurity201JSONResponse(out), nil
}

func (a *api) RemoveSecurity(ctx context.Context, r gen.RemoveSecurityRequestObject) (gen.RemoveSecurityResponseObject, error) {
	out, err := a.s.svc.RemoveSecurity(ctx, r.Finding, coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	return gen.RemoveSecurity200JSONResponse(out), nil
}

func (a *api) UpdateSecurityComment(ctx context.Context, r gen.UpdateSecurityCommentRequestObject) (gen.UpdateSecurityCommentResponseObject, error) {
	out, err := a.s.svc.UpdateSecurityComment(ctx, r.Finding, r.Comment, val(r.Body), coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	return gen.UpdateSecurityComment200JSONResponse(out), nil
}

func (a *api) DeleteSecurityComment(ctx context.Context, r gen.DeleteSecurityCommentRequestObject) (gen.DeleteSecurityCommentResponseObject, error) {
	out, err := a.s.svc.DeleteSecurityComment(ctx, r.Finding, r.Comment, coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	return gen.DeleteSecurityComment200JSONResponse(out), nil
}

func (a *api) AddSecurityTag(ctx context.Context, r gen.AddSecurityTagRequestObject) (gen.AddSecurityTagResponseObject, error) {
	out, err := a.s.svc.AddSecurityTag(ctx, r.Finding, r.Tag, coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	return gen.AddSecurityTag200JSONResponse(out), nil
}

func (a *api) RemoveSecurityTag(ctx context.Context, r gen.RemoveSecurityTagRequestObject) (gen.RemoveSecurityTagResponseObject, error) {
	out, err := a.s.svc.RemoveSecurityTag(ctx, r.Finding, r.Tag, coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	return gen.RemoveSecurityTag200JSONResponse(out), nil
}

func (a *api) ListSecurityTags(ctx context.Context, _ gen.ListSecurityTagsRequestObject) (gen.ListSecurityTagsResponseObject, error) {
	out, err := a.s.svc.ListSecurityTags(ctx, coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	return gen.ListSecurityTags200JSONResponse(out), nil
}

func (a *api) RenameSecurityTag(ctx context.Context, r gen.RenameSecurityTagRequestObject) (gen.RenameSecurityTagResponseObject, error) {
	out, err := a.s.svc.RenameSecurityTag(ctx, r.Tag, val(r.Body), coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	return gen.RenameSecurityTag200JSONResponse(out), nil
}

func (a *api) DeleteSecurityTag(ctx context.Context, r gen.DeleteSecurityTagRequestObject) (gen.DeleteSecurityTagResponseObject, error) {
	out, err := a.s.svc.DeleteSecurityTag(ctx, r.Tag, coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	return gen.DeleteSecurityTag200JSONResponse(out), nil
}

// boardAddress is the address the board is reached by: the one it was told people use, or else
// the one this request came to.
func (a *api) boardAddress(ctx context.Context) string {
	base := a.s.opts.PublicURL
	if r := requestOf(ctx); base == "" && r != nil {
		base = "http://" + r.Host
		if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
			base = "https://" + r.Host
		}
	}
	return base
}

// withPrompt gives a token what the human hands to the agent that gets it.
func (a *api) withPrompt(ctx context.Context, t gen.SecurityToken) gen.SecurityToken {
	t.Prompt = core.SecurityTokenPrompt(t, a.boardAddress(ctx))
	return t
}

func (a *api) ListSecurityTokens(ctx context.Context, _ gen.ListSecurityTokensRequestObject) (gen.ListSecurityTokensResponseObject, error) {
	out, err := a.s.svc.ListSecurityTokens(ctx, coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i] = a.withPrompt(ctx, out[i])
	}
	return gen.ListSecurityTokens200JSONResponse(out), nil
}

func (a *api) CreateSecurityToken(ctx context.Context, r gen.CreateSecurityTokenRequestObject) (gen.CreateSecurityTokenResponseObject, error) {
	out, err := a.s.svc.CreateSecurityToken(ctx, val(r.Body), coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	return gen.CreateSecurityToken201JSONResponse(a.withPrompt(ctx, out)), nil
}

func (a *api) UpdateSecurityToken(ctx context.Context, r gen.UpdateSecurityTokenRequestObject) (gen.UpdateSecurityTokenResponseObject, error) {
	out, err := a.s.svc.UpdateSecurityToken(ctx, r.Token, val(r.Body), coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	return gen.UpdateSecurityToken200JSONResponse(a.withPrompt(ctx, out)), nil
}

func (a *api) DeleteSecurityToken(ctx context.Context, r gen.DeleteSecurityTokenRequestObject) (gen.DeleteSecurityTokenResponseObject, error) {
	if err := a.s.svc.DeleteSecurityToken(ctx, r.Token, coreCaller(ctx)); err != nil {
		return nil, err
	}
	return gen.DeleteSecurityToken204Response{}, nil
}
