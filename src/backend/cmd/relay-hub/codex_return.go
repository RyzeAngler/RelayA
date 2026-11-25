package main

import (
	"context"
	"log/slog"

	"github.com/relaya/relaya/src/backend/application"
	"github.com/relaya/relaya/src/backend/infrastructure/outbound/codexreturn"
)

type codexReturnAdapter struct {
	adapter           *codexreturn.Adapter
	unavailableReason string
}

func (a codexReturnAdapter) Check(ctx context.Context, thread string) (application.ReturnCapability, error) {
	if a.unavailableReason != "" {
		return application.ReturnCapability{Reason: a.unavailableReason}, nil
	}
	value, err := a.adapter.Check(ctx, thread)
	return application.ReturnCapability{Available: value.Available, Reason: value.Reason, ProfileRef: value.ProfileRef}, err
}
func (a codexReturnAdapter) Enqueue(ctx context.Context, request application.ReturnRequest) (application.ReturnReceipt, error) {
	if a.unavailableReason != "" {
		return application.ReturnReceipt{State: "blocked", Reason: a.unavailableReason}, nil
	}
	value, err := a.adapter.Enqueue(ctx, codexReturnRequest(request))
	return application.ReturnReceipt{State: value.State, SubmissionID: value.SubmissionID, Reason: value.Reason}, err
}
func (a codexReturnAdapter) Lookup(ctx context.Context, request application.ReturnRequest) (application.ReturnReceipt, error) {
	if a.unavailableReason != "" {
		return application.ReturnReceipt{State: "delivery_unknown", Reason: a.unavailableReason}, nil
	}
	value, err := a.adapter.Lookup(ctx, codexReturnRequest(request))
	return application.ReturnReceipt{State: value.State, SubmissionID: value.SubmissionID, Reason: value.Reason}, err
}
func codexReturnRequest(value application.ReturnRequest) codexreturn.Request {
	return codexreturn.Request{ThreadID: value.ThreadID, ProfileRef: value.ProfileRef, NotificationID: value.NotificationID, TaskID: value.TaskID, Revision: value.Revision}
}

func configuredCodexReturnAdapter(path string, logger *slog.Logger) codexReturnAdapter {
	adapter, err := codexreturn.NewFromConfigFile(path)
	if err != nil {
		reason := "invalid_local_registration: " + err.Error()
		logger.Warn("automatic Codex result return unavailable", "reason", reason)
		return codexReturnAdapter{unavailableReason: reason}
	}
	return codexReturnAdapter{adapter: adapter}
}
