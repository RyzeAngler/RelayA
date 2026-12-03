package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/suxuan/suxuan/src/backend/domain/event"
	"github.com/suxuan/suxuan/src/backend/domain/identity"
	"github.com/suxuan/suxuan/src/backend/domain/task"
	"github.com/suxuan/suxuan/src/backend/domain/wire"
	"github.com/suxuan/suxuan/src/backend/pkg/hubprotocol"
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
	messageType := hubprotocol.MessageType(envelope.Type)
	if messageType == hubprotocol.MessageTaskCancelRequest {
		return s.ApplyInboundCancel(ctx, envelope, localPersonID, localDeviceID)
	}

	now := s.clock.Now()
	var acknowledgement wire.Ack
	var record *event.Event
	if err := s.tx.WithinTx(ctx, func(repos Repositories) error {
		previous, found, ackErr := repos.Wire.GetInboundAck(ctx, envelope.ID)
		if ackErr != nil {
			return ackErr
		}
		if found {
			acknowledgement = previous
			return nil
		}

		if existing, getErr := repos.Wire.Get(ctx, envelope.ID); getErr == nil {
			if existing.Direction != wire.DirectionInbound {
				return fmt.Errorf("wire message %s already belongs to outbound delivery", envelope.ID)
			}
		} else {
			if !errors.Is(getErr, ErrNotFound) {
				return getErr
			}
			if err := repos.Wire.Insert(ctx, inboundWireMessage(envelope, now)); err != nil {
				return err
			}
		}

		if messageType == hubprotocol.MessageTaskCreate {
			acknowledgement, record = applyInboundCreate(ctx, repos, envelope, payload, localPersonID, localDeviceID, now)
		} else {
			acknowledgement, record = applyInboundState(ctx, repos, envelope, payload, localPersonID, localDeviceID, now)
		}
		if acknowledgement.Status == wire.AckRetryLater || acknowledgement.Status == wire.AckRevisionGap {
			return &inboundApplyDeferredError{acknowledgement: acknowledgement}
		}
		return repos.Wire.SaveInboundAck(ctx, envelope.ID, acknowledgement)
	}); err != nil {
		deferred, ok := errors.AsType[*inboundApplyDeferredError](err)
		if !ok {
			return wire.Ack{}, err
		}
		acknowledgement = deferred.acknowledgement
	}
	if record != nil {
		s.publish(record)
	}
	return acknowledgement, nil
}

type inboundApplyDeferredError struct {
	acknowledgement wire.Ack
}

func (e *inboundApplyDeferredError) Error() string {
	return fmt.Sprintf("inbound task apply deferred: %s", e.acknowledgement.ErrorCode)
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
		return retryLaterAck(envelope, "TASK_LOOKUP_FAILED", err.Error()), nil
	}

	received := *remote
	if err := received.Transition(task.StatusPendingAcceptance, now); err != nil {
		return rejectedAck(envelope, "INVALID_TASK_STATE", err.Error()), nil
	}
	received.ReceivedAt = new(now.UTC())
	record := event.New(received.ID, received.TraceID, received.Revision, "task.received", "hub", string(envelope.FromHubID), nil, now)
	if err := ensureInboundContext(ctx, repos, *payload.Context); err != nil {
		return retryLaterAck(envelope, "CONTEXT_PERSIST_FAILED", err.Error()), nil
	}
	if err := repos.Tasks.Insert(ctx, &received); err != nil {
		return retryLaterAck(envelope, "TASK_PERSIST_FAILED", err.Error()), nil
	}
	if err := repos.Events.Insert(ctx, record); err != nil {
		return retryLaterAck(envelope, "EVENT_PERSIST_FAILED", err.Error()), nil
	}
	return wire.Ack{MessageID: envelope.ID, Status: wire.AckProcessed, AggregateRevision: received.Revision}, record
}

func applyInboundState(ctx context.Context, repos Repositories, envelope wire.Envelope, payload wire.TaskStatePayload, localPersonID identity.PersonID, localDeviceID identity.DeviceID, now time.Time) (wire.Ack, *event.Event) {
	messageType := hubprotocol.MessageType(envelope.Type)
	switch messageType {
	case hubprotocol.MessageTaskAccept, hubprotocol.MessageTaskReject, hubprotocol.MessageTaskStart,
		hubprotocol.MessageTaskResult, hubprotocol.MessageTaskCancelled, hubprotocol.MessageTaskFailed,
		hubprotocol.MessageTaskSnapshot:
	default:
		return rejectedAck(envelope, "UNSUPPORTED_TASK_MESSAGE", "unsupported task message type"), nil
	}
	remote := payload.Task
	if !isLocalTaskParticipant(remote, localPersonID, localDeviceID) {
		return rejectedAck(envelope, "TASK_ACCESS_DENIED", "task is not visible to this Hub"), nil
	}
	if remote.Revision == 0 || remote.Revision != envelope.AggregateRevision {
		return rejectedAck(envelope, "INVALID_TASK_REVISION", "task revision does not match the envelope"), nil
	}
	current, err := repos.Tasks.Get(ctx, remote.ID)
	if errors.Is(err, ErrNotFound) {
		if messageType != hubprotocol.MessageTaskSnapshot {
			return revisionGapAck(envelope, "TASK_NOT_FOUND", "task.create must be delivered before task state messages", 0), nil
		}
		return applyMissingTaskSnapshot(ctx, repos, envelope, payload, now)
	}
	if err != nil {
		return retryLaterAck(envelope, "TASK_LOOKUP_FAILED", err.Error()), nil
	}
	if !sameTaskParticipants(current, remote) {
		return rejectedAckAt(envelope, current.Revision, "TASK_IDENTITY_CONFLICT", "task participants or context do not match the local task"), nil
	}
	if remote.Revision <= current.Revision {
		return wire.Ack{MessageID: envelope.ID, Status: wire.AckDuplicate, AggregateRevision: current.Revision}, nil
	}
	if messageType != hubprotocol.MessageTaskSnapshot && remote.Revision != current.Revision+1 {
		return revisionGapAck(envelope, "REVISION_GAP", fmt.Sprintf("received revision %d after local revision %d", remote.Revision, current.Revision), current.Revision), nil
	}
	if messageType == hubprotocol.MessageTaskSnapshot {
		if err := validateTaskSnapshot(envelope, payload); err != nil {
			return rejectedAckAt(envelope, current.Revision, "INVALID_TASK_SNAPSHOT", err.Error()), nil
		}
		return applyExistingTaskSnapshot(ctx, repos, envelope, payload, current)
	}
	if payload.Event == nil || payload.Event.Revision != remote.Revision {
		return rejectedAckAt(envelope, current.Revision, "INVALID_TASK_EVENT", "task event revision does not match task snapshot"), nil
	}
	if payload.Event.TaskID != remote.ID || payload.Event.TraceID != remote.TraceID {
		return rejectedAckAt(envelope, current.Revision, "INVALID_TASK_EVENT", "task event aggregate does not match task snapshot"), nil
	}
	if err := validateInboundExecutionState(remote, payload); err != nil {
		return rejectedAckAt(envelope, current.Revision, "INVALID_EXECUTION_STATE", err.Error()), nil
	}
	if err := validateInboundResultState(remote, payload); err != nil {
		return rejectedAckAt(envelope, current.Revision, "INVALID_RESULT", err.Error()), nil
	}
	if payload.Attempt != nil {
		if err := ensureInboundAttempt(ctx, repos, payload.Attempt); err != nil {
			return retryLaterAckAt(envelope, current.Revision, "ATTEMPT_PERSIST_FAILED", err.Error()), nil
		}
	}
	if payload.Session != nil {
		if err := ensureInboundSession(ctx, repos, payload.Session); err != nil {
			return retryLaterAckAt(envelope, current.Revision, "SESSION_PERSIST_FAILED", err.Error()), nil
		}
	}
	if payload.Result != nil {
		if err := ensureInboundResult(ctx, repos, *payload.Result, payload.Task.ID); err != nil {
			return retryLaterAckAt(envelope, current.Revision, "RESULT_PERSIST_FAILED", err.Error()), nil
		}
	}

	updated := *remote
	if err := repos.Tasks.Update(ctx, &updated); err != nil {
		return retryLaterAckAt(envelope, current.Revision, "TASK_UPDATE_FAILED", err.Error()), nil
	}
	if err := enqueueTerminalReturn(ctx, repos, &updated); err != nil {
		return retryLaterAckAt(envelope, current.Revision, "RETURN_OUTBOX_FAILED", err.Error()), nil
	}
	if err := repos.Events.Insert(ctx, payload.Event); err != nil {
		return retryLaterAckAt(envelope, current.Revision, "EVENT_PERSIST_FAILED", err.Error()), nil
	}
	return wire.Ack{MessageID: envelope.ID, Status: wire.AckProcessed, AggregateRevision: remote.Revision}, payload.Event
}

func applyMissingTaskSnapshot(ctx context.Context, repos Repositories, envelope wire.Envelope, payload wire.TaskStatePayload, now time.Time) (wire.Ack, *event.Event) {
	if err := validateTaskSnapshot(envelope, payload); err != nil {
		return rejectedAck(envelope, "INVALID_TASK_SNAPSHOT", err.Error()), nil
	}
	remote := payload.Task
	if remote.Status == task.StatusCompleted && payload.Result == nil {
		return rejectedAck(envelope, "INVALID_RESULT", "completed task has no result bundle"), nil
	}
	if err := ensureInboundContext(ctx, repos, *payload.Context); err != nil {
		return retryLaterAck(envelope, "CONTEXT_PERSIST_FAILED", err.Error()), nil
	}
	restored := *remote
	if restored.ReceivedAt == nil && restored.Status != task.StatusQueued {
		restored.ReceivedAt = new(now.UTC())
	}
	if err := repos.Tasks.Insert(ctx, &restored); err != nil {
		return retryLaterAck(envelope, "TASK_PERSIST_FAILED", err.Error()), nil
	}
	if payload.Session != nil {
		if err := ensureInboundSession(ctx, repos, payload.Session); err != nil {
			return retryLaterAck(envelope, "SESSION_PERSIST_FAILED", err.Error()), nil
		}
	}
	if payload.Attempt != nil {
		if err := ensureInboundAttempt(ctx, repos, payload.Attempt); err != nil {
			return retryLaterAck(envelope, "ATTEMPT_PERSIST_FAILED", err.Error()), nil
		}
	}
	if payload.Result != nil {
		if err := ensureInboundResult(ctx, repos, *payload.Result, remote.ID); err != nil {
			return retryLaterAck(envelope, "RESULT_PERSIST_FAILED", err.Error()), nil
		}
	}
	if err := enqueueTerminalReturn(ctx, repos, &restored); err != nil {
		return retryLaterAck(envelope, "RETURN_OUTBOX_FAILED", err.Error()), nil
	}
	if err := repos.Events.Insert(ctx, payload.Event); err != nil {
		return retryLaterAck(envelope, "EVENT_PERSIST_FAILED", err.Error()), nil
	}
	return wire.Ack{MessageID: envelope.ID, Status: wire.AckProcessed, AggregateRevision: restored.Revision}, payload.Event
}

func applyExistingTaskSnapshot(ctx context.Context, repos Repositories, envelope wire.Envelope, payload wire.TaskStatePayload, current *task.Task) (wire.Ack, *event.Event) {
	if err := ensureInboundContext(ctx, repos, *payload.Context); err != nil {
		return retryLaterAckAt(envelope, current.Revision, "CONTEXT_PERSIST_FAILED", err.Error()), nil
	}
	if payload.Session != nil {
		if err := ensureInboundSession(ctx, repos, payload.Session); err != nil {
			return retryLaterAckAt(envelope, current.Revision, "SESSION_PERSIST_FAILED", err.Error()), nil
		}
	}
	if payload.Attempt != nil {
		if err := ensureInboundAttempt(ctx, repos, payload.Attempt); err != nil {
			return retryLaterAckAt(envelope, current.Revision, "ATTEMPT_PERSIST_FAILED", err.Error()), nil
		}
	}
	if payload.Result != nil {
		if err := ensureInboundResult(ctx, repos, *payload.Result, payload.Task.ID); err != nil {
			return retryLaterAckAt(envelope, current.Revision, "RESULT_PERSIST_FAILED", err.Error()), nil
		}
	}
	updated := *payload.Task
	if err := repos.Tasks.Update(ctx, &updated); err != nil {
		return retryLaterAckAt(envelope, current.Revision, "TASK_UPDATE_FAILED", err.Error()), nil
	}
	if err := enqueueTerminalReturn(ctx, repos, &updated); err != nil {
		return retryLaterAckAt(envelope, current.Revision, "RETURN_OUTBOX_FAILED", err.Error()), nil
	}
	if err := repos.Events.Insert(ctx, payload.Event); err != nil {
		return retryLaterAckAt(envelope, current.Revision, "EVENT_PERSIST_FAILED", err.Error()), nil
	}
	return wire.Ack{MessageID: envelope.ID, Status: wire.AckProcessed, AggregateRevision: updated.Revision}, payload.Event
}

func isLocalTaskParticipant(value *task.Task, personID identity.PersonID, deviceID identity.DeviceID) bool {
	return (value.OriginPersonID == personID && value.OriginDeviceID == deviceID) || (value.TargetPersonID == personID && value.TargetDeviceID == deviceID)
}

func sameTaskParticipants(left, right *task.Task) bool {
	return left.ID == right.ID && left.TraceID == right.TraceID && left.OriginPersonID == right.OriginPersonID && left.OriginDeviceID == right.OriginDeviceID && left.TargetPersonID == right.TargetPersonID && left.TargetDeviceID == right.TargetDeviceID && left.ContextBundleID == right.ContextBundleID
}

func validateInboundExecutionState(remote *task.Task, payload wire.TaskStatePayload) error {
	if remote.CurrentAttemptID == nil {
		if payload.Attempt != nil || payload.Session != nil {
			return errors.New("execution state exists without a current attempt")
		}
		return nil
	}
	if payload.Attempt == nil || payload.Attempt.ID != *remote.CurrentAttemptID || payload.Attempt.TaskID != remote.ID {
		return errors.New("attempt does not match the current task attempt")
	}
	if payload.Attempt.LocalWorkingDir != "" {
		return errors.New("remote task state contains a local working directory")
	}
	if remote.AssignmentMode == nil || *remote.AssignmentMode != payload.Attempt.Mode || !sameOptionalAgentID(remote.AssignedAgentID, payload.Attempt.AgentID) {
		return errors.New("attempt assignment does not match the task")
	}
	if payload.Attempt.SessionID == nil {
		if payload.Session != nil {
			return errors.New("session exists without an attempt session")
		}
		return nil
	}
	if payload.Session == nil || payload.Session.ID != *payload.Attempt.SessionID || payload.Session.CWD != "" || payload.Session.PID != 0 || !sameOptionalAgentID(payload.Attempt.AgentID, &payload.Session.AgentID) {
		return errors.New("session does not match the attempt or contains local state")
	}
	return nil
}

func inboundWireMessage(envelope wire.Envelope, now time.Time) wire.Message {
	return wire.Message{ID: envelope.ID, PeerHubID: envelope.FromHubID, StreamKey: wire.StreamKey(envelope.FromHubID, envelope.AggregateID), Direction: wire.DirectionInbound, Type: envelope.Type, AggregateID: envelope.AggregateID, AggregateRevision: envelope.AggregateRevision, Payload: append([]byte(nil), envelope.Payload...), Status: wire.StatusReceived, CreatedAt: now}
}

func rejectedAck(envelope wire.Envelope, code, message string) wire.Ack {
	return rejectedAckAt(envelope, 0, code, message)
}

func retryLaterAck(envelope wire.Envelope, code, message string) wire.Ack {
	return retryLaterAckAt(envelope, 0, code, message)
}

func rejectedAckAt(envelope wire.Envelope, revision uint64, code, message string) wire.Ack {
	return wire.Ack{MessageID: envelope.ID, Status: wire.AckRejected, AggregateRevision: revision, ErrorCode: code, Error: message}
}

func retryLaterAckAt(envelope wire.Envelope, revision uint64, code, message string) wire.Ack {
	return wire.Ack{MessageID: envelope.ID, Status: wire.AckRetryLater, AggregateRevision: revision, ErrorCode: code, Error: message}
}

func revisionGapAck(envelope wire.Envelope, code, message string, revision uint64) wire.Ack {
	return wire.Ack{MessageID: envelope.ID, Status: wire.AckRevisionGap, AggregateRevision: revision, ErrorCode: code, Error: message}
}
