package codexreturn

import (
	"context"
	"errors"
	"fmt"
)

const (
	StatePending         = "pending"
	StateQueued          = "queued"
	StateBlocked         = "blocked"
	StateDeliveryUnknown = "delivery_unknown"
)

type Capability struct {
	Available  bool
	Reason     string
	ProfileRef string
}

type Request struct {
	ThreadID       string
	ProfileRef     string
	NotificationID string
	TaskID         string
	Revision       uint64
}

type Receipt struct {
	State        string
	SubmissionID string
	Reason       string
}

// TextInput is one text element submitted to a Codex thread queue.
type TextInput struct {
	Type         string `json:"type"`
	Text         string `json:"text"`
	TextElements []any  `json:"text_elements"`
}

// QueuedSubmission represents one entry in a Codex thread queue.
type QueuedSubmission struct {
	ID                  string      `json:"id"`
	ClientUserMessageID string      `json:"clientUserMessageId"`
	Input               []TextInput `json:"input"`
}

// DefaultNotificationText renders the standard fixed notification queued to Codex.
func DefaultNotificationText(request Request) string {
	return fmt.Sprintf(
		"Suxuan 任务 %s 已结束，结果版本 %d。\n请通过 Suxuan 读取该任务结果，并依据原任务要求继续处理。\n通知标识：%s",
		request.TaskID, request.Revision, request.NotificationID,
	)
}

// Check probes the registered server without loading, resuming or starting the
// thread. A successful list checks queue availability, never execution success.
func (a *Adapter) Check(ctx context.Context, threadID string) (Capability, error) {
	profile, err := a.profile(threadID)
	if err != nil {
		return Capability{Reason: failureReason(err)}, errForTransient(err)
	}
	capability := Capability{ProfileRef: profile}
	ctx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	client, err := a.connect(ctx, threadID, profile)
	if err != nil {
		capability.Reason = failureReason(err)
		return capability, errForTransient(err)
	}
	defer client.close()
	_, _, err = queuePage(ctx, client, threadID, "")
	if err != nil {
		capability.Reason = failureReason(err)
		return capability, errForTransient(err)
	}
	capability.Available = true
	return capability, nil
}

// Enqueue is an initial delivery attempt. The caller must durably mark its
// outbox delivery_unknown before calling, then persist this receipt. After a
// crash or unknown receipt use Lookup exclusively. Client message IDs do not
// give Codex deduplication and a consumed queue entry cannot prove non-delivery.
func (a *Adapter) Enqueue(ctx context.Context, request Request) (Receipt, error) {
	if err := validateRequest(request); err != nil {
		return Receipt{State: StateBlocked, Reason: "invalid_notification"}, err
	}
	if a == nil || a.socket == "" {
		return Receipt{State: StateBlocked, Reason: "endpoint_not_configured"}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	client, err := a.connect(ctx, request.ThreadID, request.ProfileRef)
	if err != nil {
		return beforeSendFailure(err)
	}
	defer client.close()
	// A persisted matching entry can reconcile a prior acknowledgement without
	// writing again. Absence is safe only for this initial-attempt API contract.
	receipt, err := a.lookupQueue(ctx, client, request)
	if err != nil {
		return beforeSendFailure(err)
	}
	if receipt.State == StateQueued || receipt.State == StateBlocked {
		return receipt, nil
	}
	var response struct {
		Submission QueuedSubmission `json:"queuedSubmission"`
	}
	err = client.call(ctx, "thread/queue/add", map[string]any{
		"threadId": request.ThreadID, "clientUserMessageId": request.NotificationID,
		"input": a.notificationInput(request),
	}, &response)
	if err != nil {
		if permanentlyBlocked(err) {
			return Receipt{State: StateBlocked, Reason: failureReason(err)}, nil
		}
		// Transport errors and internal server errors can follow a durable enqueue.
		return Receipt{State: StateDeliveryUnknown, Reason: "queue_acknowledgement_lost"}, err
	}
	if !a.matchesNotification(response.Submission, request) {
		return Receipt{State: StateDeliveryUnknown, Reason: "queue_acknowledgement_mismatch"}, nil
	}
	return Receipt{State: StateQueued, SubmissionID: response.Submission.ID}, nil
}

// Lookup performs no mutations. Missing or inaccessible entries retain unknown
// delivery because consumption and deletion both remove entries from the queue.
func (a *Adapter) Lookup(ctx context.Context, request Request) (Receipt, error) {
	if err := validateRequest(request); err != nil {
		return Receipt{State: StateDeliveryUnknown, Reason: "invalid_notification"}, err
	}
	if a == nil || a.socket == "" {
		return Receipt{State: StateDeliveryUnknown, Reason: "endpoint_not_configured"}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	client, err := a.connect(ctx, request.ThreadID, request.ProfileRef)
	if err != nil {
		return Receipt{State: StateDeliveryUnknown, Reason: failureReason(err)}, errForTransient(err)
	}
	defer client.close()
	receipt, err := a.lookupQueue(ctx, client, request)
	if err != nil {
		return Receipt{State: StateDeliveryUnknown, Reason: failureReason(err)}, errForTransient(err)
	}
	if receipt.State == StateBlocked {
		receipt.State = StateDeliveryUnknown
	}
	return receipt, nil
}

func (a *Adapter) lookupQueue(ctx context.Context, client *rpcClient, request Request) (Receipt, error) {
	cursor := ""
	seen := make(map[string]bool)
	for range 100 {
		items, next, err := queuePage(ctx, client, request.ThreadID, cursor)
		if err != nil {
			return Receipt{}, err
		}
		for _, item := range items {
			if item.ClientUserMessageID == request.NotificationID {
				if !a.matchesNotification(item, request) {
					return Receipt{State: StateBlocked, Reason: "notification_identity_conflict"}, nil
				}
				return Receipt{State: StateQueued, SubmissionID: item.ID}, nil
			}
		}
		if next == "" {
			return Receipt{State: StateDeliveryUnknown, Reason: "queue_entry_not_observed"}, nil
		}
		if seen[next] {
			return Receipt{}, errors.New("Codex queue pagination cursor repeated")
		}
		seen[next] = true
		cursor = next
	}
	return Receipt{}, errors.New("Codex queue pagination limit exceeded")
}

func queuePage(ctx context.Context, client *rpcClient, threadID, cursor string) ([]QueuedSubmission, string, error) {
	var response struct {
		Data       []QueuedSubmission `json:"data"`
		NextCursor string             `json:"nextCursor"`
	}
	params := map[string]any{"threadId": threadID, "limit": 100}
	if cursor != "" {
		params["cursor"] = cursor
	}
	if err := client.call(ctx, "thread/queue/list", params, &response); err != nil {
		return nil, "", err
	}
	if response.Data == nil {
		return nil, "", errors.New("Codex queue list response is missing data")
	}
	return response.Data, response.NextCursor, nil
}

func (a *Adapter) notificationInput(request Request) []TextInput {
	formatter := DefaultNotificationText
	if a != nil && a.formatNotification != nil {
		formatter = a.formatNotification
	}
	return []TextInput{{Type: "text", Text: formatter(request), TextElements: []any{}}}
}

func (a *Adapter) matchesNotification(item QueuedSubmission, request Request) bool {
	expected := a.notificationInput(request)
	return item.ID != "" && item.ClientUserMessageID == request.NotificationID &&
		len(item.Input) == 1 && item.Input[0].Type == "text" &&
		item.Input[0].Text == expected[0].Text && len(item.Input[0].TextElements) == 0
}

func validateRequest(request Request) error {
	if !validThreadID(request.ThreadID) || request.ProfileRef == "" ||
		!validToken(request.NotificationID) || !validToken(request.TaskID) || request.Revision == 0 {
		return errors.New("invalid Codex return notification identifiers or revision")
	}
	return nil
}

func beforeSendFailure(err error) (Receipt, error) {
	if permanentlyBlocked(err) {
		return Receipt{State: StateBlocked, Reason: failureReason(err)}, nil
	}
	return Receipt{State: StatePending, Reason: failureReason(err)}, err
}

func errForTransient(err error) error {
	if permanentlyBlocked(err) {
		return nil
	}
	return err
}
