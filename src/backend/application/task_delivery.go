package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/relaya/relaya/src/backend/domain/event"
	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/domain/result"
	"github.com/relaya/relaya/src/backend/domain/task"
	"github.com/relaya/relaya/src/backend/domain/wire"
)

// ApplyInboundTask applies one authenticated, durably delivered task message
// to the local task projection. The caller is responsible for sending the
// returned acknowledgement over the already authenticated peer session.
func (s *TaskService) ApplyInboundTask(ctx context.Context, envelope wire.Envelope, localPersonID identity.PersonID, localDeviceID identity.DeviceID) (wire.Ack, error) {
	if envelope.ID == "" || envelope.AggregateID == "" {
		return wire.Ack{}, errors.New("task envelope requires id and aggregate_id")
	}

	var payload wire.TaskStatePayload
	if err := json.Unmarshal(envelope.Payload, &payload); err != nil {
		return wire.Ack{}, fmt.Errorf("decode task envelope %s: %w", envelope.ID, err)
	}
	if payload.Task == nil || string(payload.Task.ID) != envelope.AggregateID || payload.Task.ID == "" {
		return wire.Ack{}, errors.New("task envelope contains an invalid task snapshot")
	}

	now := s.clock.Now()
	var acknowledgement wire.Ack
	var record *event.Event
	if err := s.tx.WithinTx(ctx, func(repos Repositories) error {
		if previous, found := repos.Wire.GetInboundAck(ctx, envelope.ID); found {
			acknowledgement = previous
			return nil
		}

		if err := repos.Wire.Insert(ctx, inboundWireMessage(envelope, now)); err != nil {
			return err
		}

		if envelope.Type == "task.create" {
			acknowledgement, record = applyInboundCreate(ctx, repos, envelope, payload, localPersonID, localDeviceID, now)
		} else {
			acknowledgement, record = applyInboundState(ctx, repos, envelope, payload, localPersonID, now)
		}
		if acknowledgement.Status == wire.AckRejected || acknowledgement.Status == wire.AckFailed {
			return nil
		}
		return repos.Wire.SaveInboundAck(ctx, envelope.ID, acknowledgement)
	}); err != nil {
		return wire.Ack{}, err
	}
	if record != nil {
		s.publish(record)
	}
	return acknowledgement, nil
}

func applyInboundCreate(ctx context.Context, repos Repositories, envelope wire.Envelope, payload wire.TaskStatePayload, localPersonID identity.PersonID, localDeviceID identity.DeviceID, now time.Time) (wire.Ack, *event.Event) {
	remote := payload.Task
	if remote.TargetPersonID != localPersonID || remote.TargetDeviceID != localDeviceID {
		return rejectedAck(envelope, "TASK_TARGET_MISMATCH", "task target does not belong to this Hub"), nil
	}
	if remote.Status != task.StatusQueued || payload.Context == nil {
		return rejectedAck(envelope, "INVALID_TASK_CREATE", "task.create requires a queued task and context"), nil
	}
	if existing, err := repos.Tasks.Get(ctx, remote.ID); err == nil {
		return wire.Ack{MessageID: envelope.ID, Status: wire.AckDuplicate, AggregateRevision: existing.Revision}, nil
	} else if !errors.Is(err, ErrNotFound) {
		return failedAck(envelope, "TASK_LOOKUP_FAILED", err.Error()), nil
	}

	received := *remote
	if err := received.Transition(task.StatusPendingAcceptance, now); err != nil {
		return rejectedAck(envelope, "INVALID_TASK_STATE", err.Error()), nil
	}
	received.ReceivedAt = timestampPtr(now)
	record := event.New(received.ID, received.TraceID, received.Revision, "task.received", "hub", string(envelope.FromHubID), nil, now)
	if err := repos.Contexts.Insert(ctx, *payload.Context); err != nil {
		return failedAck(envelope, "CONTEXT_PERSIST_FAILED", err.Error()), nil
	}
	if err := repos.Tasks.Insert(ctx, &received); err != nil {
		return failedAck(envelope, "TASK_PERSIST_FAILED", err.Error()), nil
	}
	if err := repos.Events.Insert(ctx, record); err != nil {
		return failedAck(envelope, "EVENT_PERSIST_FAILED", err.Error()), nil
	}
	return wire.Ack{MessageID: envelope.ID, Status: wire.AckProcessed, AggregateRevision: received.Revision}, record
}

func applyInboundState(ctx context.Context, repos Repositories, envelope wire.Envelope, payload wire.TaskStatePayload, localPersonID identity.PersonID, now time.Time) (wire.Ack, *event.Event) {
	remote := payload.Task
	if remote.OriginPersonID != localPersonID && remote.TargetPersonID != localPersonID {
		return rejectedAck(envelope, "TASK_ACCESS_DENIED", "task is not visible to this Hub"), nil
	}
	current, err := repos.Tasks.Get(ctx, remote.ID)
	if errors.Is(err, ErrNotFound) {
		return failedAck(envelope, "TASK_NOT_FOUND", "task.create must be delivered before task state messages"), nil
	}
	if err != nil {
		return failedAck(envelope, "TASK_LOOKUP_FAILED", err.Error()), nil
	}
	if remote.Revision <= current.Revision {
		return wire.Ack{MessageID: envelope.ID, Status: wire.AckDuplicate, AggregateRevision: current.Revision}, nil
	}
	if remote.Revision != current.Revision+1 {
		return failedAck(envelope, "REVISION_GAP", fmt.Sprintf("received revision %d after local revision %d", remote.Revision, current.Revision)), nil
	}
	if payload.Event == nil || payload.Event.Revision != remote.Revision {
		return rejectedAck(envelope, "INVALID_TASK_EVENT", "task event revision does not match task snapshot"), nil
	}
	if payload.Event.TaskID != remote.ID {
		return rejectedAck(envelope, "INVALID_TASK_EVENT", "task event aggregate does not match task snapshot"), nil
	}

	if payload.Attempt != nil {
		attempt, getErr := repos.Attempts.Get(ctx, payload.Attempt.ID)
		if errors.Is(getErr, ErrNotFound) {
			if insertErr := repos.Attempts.Insert(ctx, payload.Attempt); insertErr != nil {
				return failedAck(envelope, "ATTEMPT_PERSIST_FAILED", insertErr.Error()), nil
			}
		} else if getErr != nil {
			return failedAck(envelope, "ATTEMPT_LOOKUP_FAILED", getErr.Error()), nil
		} else {
			if updateErr := repos.Attempts.Update(ctx, payload.Attempt); updateErr != nil {
				return failedAck(envelope, "ATTEMPT_UPDATE_FAILED", updateErr.Error()), nil
			}
			_ = attempt
		}
	}
	if payload.Event.Type == "task.completed" && len(payload.Event.Payload) > 0 {
		var bundle result.Bundle
		if err := json.Unmarshal(payload.Event.Payload, &bundle); err != nil {
			return rejectedAck(envelope, "INVALID_RESULT", err.Error()), nil
		}
		if bundle.ID == "" && remote.ResultBundleID != nil {
			bundle.ID = *remote.ResultBundleID
		}
		if bundle.ID == "" {
			return rejectedAck(envelope, "INVALID_RESULT", "completed task has no result bundle id"), nil
		}
		if err := repos.Results.Insert(ctx, bundle); err != nil {
			return failedAck(envelope, "RESULT_PERSIST_FAILED", err.Error()), nil
		}
	}

	updated := *remote
	if err := repos.Tasks.Update(ctx, &updated); err != nil {
		return failedAck(envelope, "TASK_UPDATE_FAILED", err.Error()), nil
	}
	if err := repos.Events.Insert(ctx, payload.Event); err != nil {
		return failedAck(envelope, "EVENT_PERSIST_FAILED", err.Error()), nil
	}
	return wire.Ack{MessageID: envelope.ID, Status: wire.AckProcessed, AggregateRevision: remote.Revision}, payload.Event
}

func inboundWireMessage(envelope wire.Envelope, now time.Time) wire.Message {
	return wire.Message{ID: envelope.ID, PeerHubID: envelope.FromHubID, Direction: "inbound", Type: envelope.Type, AggregateID: envelope.AggregateID, AggregateRevision: envelope.AggregateRevision, Payload: append([]byte(nil), envelope.Payload...), Status: wire.StatusReceived, CreatedAt: now}
}

func rejectedAck(envelope wire.Envelope, code, message string) wire.Ack {
	return wire.Ack{MessageID: envelope.ID, Status: wire.AckRejected, AggregateRevision: envelope.AggregateRevision, ErrorCode: code, Error: message}
}

func failedAck(envelope wire.Envelope, code, message string) wire.Ack {
	return wire.Ack{MessageID: envelope.ID, Status: wire.AckFailed, AggregateRevision: envelope.AggregateRevision, ErrorCode: code, Error: message}
}
