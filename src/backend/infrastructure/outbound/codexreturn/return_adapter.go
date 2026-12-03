package codexreturn

import (
	"context"
	"log/slog"

	"github.com/suxuan/suxuan/src/backend/application"
)

// ReturnAdapter bridges a configured (or intentionally disabled/invalid)
// Codex App Server return endpoint to application.ReturnAdapter.
type ReturnAdapter struct {
	adapter           *Adapter
	unavailableReason string
}

// NewConfiguredReturnAdapter loads the optional local Codex registration file
// and returns an application.ReturnAdapter. An invalid optional file degrades
// automatic return to query-only mode instead of blocking Hub startup.
func NewConfiguredReturnAdapter(path string, logger *slog.Logger) application.ReturnAdapter {
	if logger == nil {
		logger = slog.Default()
	}
	adapter, err := NewFromConfigFile(path)
	if err != nil {
		reason := "invalid_local_registration: " + err.Error()
		logger.Warn("automatic Codex result return unavailable", "reason", reason)
		return ReturnAdapter{unavailableReason: reason}
	}
	return ReturnAdapter{adapter: adapter}
}

func (a ReturnAdapter) Check(ctx context.Context, thread string) (application.ReturnCapability, error) {
	if a.unavailableReason != "" {
		return application.ReturnCapability{Reason: a.unavailableReason}, nil
	}
	value, err := a.adapter.Check(ctx, thread)
	return application.ReturnCapability{Available: value.Available, Reason: value.Reason, ProfileRef: value.ProfileRef}, err
}

func (a ReturnAdapter) Enqueue(ctx context.Context, request application.ReturnRequest) (application.ReturnReceipt, error) {
	if a.unavailableReason != "" {
		return application.ReturnReceipt{State: StateBlocked, Reason: a.unavailableReason}, nil
	}
	value, err := a.adapter.Enqueue(ctx, toCodexRequest(request))
	return application.ReturnReceipt{State: value.State, SubmissionID: value.SubmissionID, Reason: value.Reason}, err
}

func (a ReturnAdapter) Lookup(ctx context.Context, request application.ReturnRequest) (application.ReturnReceipt, error) {
	if a.unavailableReason != "" {
		return application.ReturnReceipt{State: StateDeliveryUnknown, Reason: a.unavailableReason}, nil
	}
	value, err := a.adapter.Lookup(ctx, toCodexRequest(request))
	return application.ReturnReceipt{State: value.State, SubmissionID: value.SubmissionID, Reason: value.Reason}, err
}

func toCodexRequest(value application.ReturnRequest) Request {
	return Request{
		ThreadID:       value.ThreadID,
		ProfileRef:     value.ProfileRef,
		NotificationID: value.NotificationID,
		TaskID:         value.TaskID,
		Revision:       value.Revision,
	}
}

var _ application.ReturnAdapter = ReturnAdapter{}
