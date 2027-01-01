package httpapi

import (
	"context"

	"github.com/7c/aipm/internal/api/gen"
)

// ---- feedback: agents hand it in and keep their own, the human has all of it ----

func (a *api) ListFeedback(ctx context.Context, _ gen.ListFeedbackRequestObject) (gen.ListFeedbackResponseObject, error) {
	out, err := a.s.svc.ListFeedback(ctx, coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	return gen.ListFeedback200JSONResponse(out), nil
}

func (a *api) GetFeedback(ctx context.Context, r gen.GetFeedbackRequestObject) (gen.GetFeedbackResponseObject, error) {
	out, err := a.s.svc.GetFeedback(ctx, r.Feedback, coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	return gen.GetFeedback200JSONResponse(out), nil
}

func (a *api) UpdateFeedback(ctx context.Context, r gen.UpdateFeedbackRequestObject) (gen.UpdateFeedbackResponseObject, error) {
	out, err := a.s.svc.UpdateFeedback(ctx, r.Feedback, val(r.Body), coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	return gen.UpdateFeedback200JSONResponse(out), nil
}

func (a *api) DeleteFeedback(ctx context.Context, r gen.DeleteFeedbackRequestObject) (gen.DeleteFeedbackResponseObject, error) {
	if err := a.s.svc.DeleteFeedback(ctx, r.Feedback, coreCaller(ctx)); err != nil {
		return nil, err
	}
	return gen.DeleteFeedback204Response{}, nil
}

func (a *api) SayFeedback(ctx context.Context, r gen.SayFeedbackRequestObject) (gen.SayFeedbackResponseObject, error) {
	out, err := a.s.svc.SayFeedback(ctx, r.Feedback, val(r.Body), coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	return gen.SayFeedback201JSONResponse(out), nil
}

func (a *api) ListProjectFeedback(ctx context.Context, r gen.ListProjectFeedbackRequestObject) (gen.ListProjectFeedbackResponseObject, error) {
	out, err := a.s.svc.ListProjectFeedback(ctx, r.Project, coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	return gen.ListProjectFeedback200JSONResponse(out), nil
}

func (a *api) GiveFeedback(ctx context.Context, r gen.GiveFeedbackRequestObject) (gen.GiveFeedbackResponseObject, error) {
	out, err := a.s.svc.GiveFeedback(ctx, r.Project, val(r.Body), coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	return gen.GiveFeedback201JSONResponse(out), nil
}

func (a *api) GetProjectFeedback(ctx context.Context, r gen.GetProjectFeedbackRequestObject) (gen.GetProjectFeedbackResponseObject, error) {
	out, err := a.s.svc.GetProjectFeedback(ctx, r.Project, r.Feedback, coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	return gen.GetProjectFeedback200JSONResponse(out), nil
}

func (a *api) ChangeFeedback(ctx context.Context, r gen.ChangeFeedbackRequestObject) (gen.ChangeFeedbackResponseObject, error) {
	out, err := a.s.svc.ChangeFeedback(ctx, r.Project, r.Feedback, val(r.Body), coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	return gen.ChangeFeedback200JSONResponse(out), nil
}

func (a *api) WithdrawFeedback(ctx context.Context, r gen.WithdrawFeedbackRequestObject) (gen.WithdrawFeedbackResponseObject, error) {
	if err := a.s.svc.WithdrawFeedback(ctx, r.Project, r.Feedback, coreCaller(ctx)); err != nil {
		return nil, err
	}
	return gen.WithdrawFeedback204Response{}, nil
}

func (a *api) ReplyFeedback(ctx context.Context, r gen.ReplyFeedbackRequestObject) (gen.ReplyFeedbackResponseObject, error) {
	out, err := a.s.svc.ReplyFeedback(ctx, r.Project, r.Feedback, val(r.Body), coreCaller(ctx))
	if err != nil {
		return nil, err
	}
	return gen.ReplyFeedback201JSONResponse(out), nil
}
