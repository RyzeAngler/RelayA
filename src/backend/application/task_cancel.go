package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/suxuan/suxuan/src/backend/domain/event"
	"github.com/suxuan/suxuan/src/backend/domain/identity"
	"github.com/suxuan/suxuan/src/backend/domain/task"
	"github.com/suxuan/suxuan/src/backend/domain/wire"
	"github.com/suxuan/suxuan/src/backend/pkg/hubprotocol"
)

// Cancel records a local cancellation request. A delivered task is not moved
// to cancelled until the target Hub confirms that its provider has stopped.
func (s *TaskService) Cancel(ctx context.Context, cmd CancelTaskCommand) error {
	current, err := s.tx.Repositories().Tasks.Get(ctx, cmd.TaskID)
	if err != nil {
		return err
	}
	if current.Status == task.StatusCancelled || current.CancelRequestedAt != nil {
		return nil
	}
	if current.Status == task.StatusQueued {
		return s.cancelQueued(ctx, current.ID, cmd.ActorID)
	}
	return s.requestCancellation(ctx, current.ID, cmd.ActorID)
}

func (s *TaskService) cancelQueued(ctx context.Context, taskID identity.TaskID, actorID string) error {
	now := s.clock.Now()
	var record *event.Event
	if err := s.tx.WithinTx(ctx, func(repos Repositories) error {
		current, err := repos.Tasks.Get(ctx, taskID)
		if err != nil {
			return err
		}
		if current.Status == task.StatusCancelled {
			return nil
		}
		if current.Status != task.StatusQueued {
			return task.ErrInvalidTransition
		}
		if err := current.Transition(task.StatusCancelled, now); err != nil {
			return err
		}
		record = newTaskEvent(current, "task.cancelled", "person", actorID, nil, now)
		messages, err := repos.Wire.ListByAggregate(ctx, string(taskID))
		if err != nil {
			return err
		}
		for _, message := range messages {
			if message.Direction != wire.DirectionOutbound || message.Type != string(hubprotocol.MessageTaskCreate) || message.Status == wire.StatusAcknowledged || message.Status == wire.StatusFailed {
				continue
			}
			if err := repos.Wire.MarkRetry(ctx, message.ID, message.Attempts, nil, wire.StatusFailed); err != nil {
				return err
			}
		}
		if err := repos.Tasks.Update(ctx, current); err != nil {
			return err
		}
		if err := enqueueTerminalReturn(ctx, repos, current); err != nil {
			return err
		}
		if err := repos.Events.Insert(ctx, record); err != nil {
			return err
		}
		return nil
	}); err != nil {
		return err
	}
	s.publish(record)
	return nil
}

func (s *TaskService) requestCancellation(ctx context.Context, taskID identity.TaskID, actorID string) error {
	now := s.clock.Now()
	current, err := s.tx.Repositories().Tasks.Get(ctx, taskID)
	if err != nil {
		return err
	}
	hubID, err := s.routes.HubForDevice(ctx, current.TargetDeviceID)
	if err != nil {
		return err
	}
	var record *event.Event
	if err := s.tx.WithinTx(ctx, func(repos Repositories) error {
		current, err := repos.Tasks.Get(ctx, taskID)
		if err != nil {
			return err
		}
		if current.Status == task.StatusCancelled || current.CancelRequestedAt != nil {
			return nil
		}
		if current.Status == task.StatusCompleted || current.Status == task.StatusRejected {
			return task.ErrInvalidTransition
		}
		current.CancelRequestedAt = new(now.UTC())
		record = newTaskEvent(current, "task.cancel.requested", "person", actorID, nil, now)
		wireRecord, err := newTaskWireForHub(ctx, repos, hubID, current, hubprotocol.MessageTaskCancelRequest, record, now)
		if err != nil {
			return err
		}
		if err := repos.Tasks.Update(ctx, current); err != nil {
			return err
		}
		if err := repos.Events.Insert(ctx, record); err != nil {
			return err
		}
		return repos.Wire.Insert(ctx, wireRecord)
	}); err != nil {
		return err
	}
	s.publish(record)
	return nil
}

// ApplyInboundCancel handles the only remote command in the task protocol.
// The target Hub owns the cancellation transition and emits task.cancelled
// only after the local provider supervisor has accepted the stop request.
func (s *TaskService) ApplyInboundCancel(ctx context.Context, envelope wire.Envelope, localPersonID identity.PersonID, localDeviceID identity.DeviceID) (wire.Ack, error) {
	if envelope.ID == "" || envelope.AggregateID == "" {
		return wire.Ack{}, errors.New("cancel envelope requires id and aggregate_id")
	}
	var payload wire.TaskStatePayload
	if err := json.Unmarshal(envelope.Payload, &payload); err != nil {
		return wire.Ack{}, fmt.Errorf("decode cancel envelope %s: %w", envelope.ID, err)
	}
	if payload.Task == nil || string(payload.Task.ID) != envelope.AggregateID || payload.Task.ID == "" {
		return rejectedAck(envelope, "INVALID_CANCEL", "cancel request contains an invalid task"), nil
	}
	previous, found, err := s.tx.Repositories().Wire.GetInboundAck(ctx, envelope.ID)
	if err != nil {
		return wire.Ack{}, err
	}
	if found {
		return previous, nil
	}
	current, err := s.tx.Repositories().Tasks.Get(ctx, payload.Task.ID)
	if errors.Is(err, ErrNotFound) {
		return revisionGapAck(envelope, "TASK_NOT_FOUND", "task.create must be delivered before cancellation", 0), nil
	}
	if err != nil {
		return wire.Ack{}, err
	}
	if current.TargetPersonID != localPersonID || current.TargetDeviceID != localDeviceID || current.OriginPersonID != payload.Task.OriginPersonID || current.OriginDeviceID != payload.Task.OriginDeviceID {
		return rejectedAckAt(envelope, current.Revision, "TASK_TARGET_MISMATCH", "cancel request does not match the local task"), nil
	}
	originHub, err := s.routes.HubForDevice(ctx, current.OriginDeviceID)
	if err != nil {
		return wire.Ack{}, err
	}
	if originHub != envelope.FromHubID {
		return rejectedAckAt(envelope, current.Revision, "CANCEL_ORIGIN_MISMATCH", "cancel request did not come from the task origin Hub"), nil
	}
	if current.Status == task.StatusCancelled {
		ack := wire.Ack{MessageID: envelope.ID, Status: wire.AckDuplicate, AggregateRevision: current.Revision}
		return ack, s.persistInboundAck(ctx, envelope, ack)
	}
	if current.Status == task.StatusCompleted || current.Status == task.StatusRejected {
		return rejectedAckAt(envelope, current.Revision, "TASK_NOT_CANCELLABLE", "task is already terminal"), nil
	}
	if current.CurrentAttemptID != nil {
		attempt, err := s.tx.Repositories().Attempts.Get(ctx, *current.CurrentAttemptID)
		if err != nil {
			return wire.Ack{}, err
		}
		if attempt.SessionID != nil {
			session, err := s.tx.Repositories().Sessions.Get(ctx, *attempt.SessionID)
			if err != nil {
				return wire.Ack{}, err
			}
			if err := s.canceller.Cancel(ctx, *session); err != nil {
				code := "PROVIDER_CANCEL_FAILED"
				if errors.Is(err, ErrSessionNotActive) {
					code = "PROVIDER_SESSION_NOT_ACTIVE"
				}
				if errors.Is(err, ErrSessionProcessUntracked) {
					code = "SESSION_PROCESS_UNTRACKED"
				}
				return retryLaterAckAt(envelope, current.Revision, code, err.Error()), nil
			}
		}
	}
	if err := s.mutateTerminal(ctx, current.ID, task.StatusCancelled, hubprotocol.MessageTaskCancelled, string(envelope.FromHubID), 0); err != nil {
		if errors.Is(err, task.ErrInvalidTransition) {
			return rejectedAckAt(envelope, current.Revision, "TASK_NOT_CANCELLABLE", err.Error()), nil
		}
		return retryLaterAckAt(envelope, current.Revision, "TASK_CANCEL_PERSIST_FAILED", err.Error()), nil
	}
	updated, err := s.tx.Repositories().Tasks.Get(ctx, current.ID)
	if err != nil {
		return wire.Ack{}, err
	}
	ack := wire.Ack{MessageID: envelope.ID, Status: wire.AckProcessed, AggregateRevision: updated.Revision}
	return ack, s.persistInboundAck(ctx, envelope, ack)
}

func (s *TaskService) persistInboundAck(ctx context.Context, envelope wire.Envelope, acknowledgement wire.Ack) error {
	now := s.clock.Now()
	return s.tx.WithinTx(ctx, func(repos Repositories) error {
		_, found, err := repos.Wire.GetInboundAck(ctx, envelope.ID)
		if err != nil {
			return err
		}
		if found {
			return nil
		}
		if existing, err := repos.Wire.Get(ctx, envelope.ID); err != nil {
			if !errors.Is(err, ErrNotFound) {
				return err
			}
			if err := repos.Wire.Insert(ctx, inboundWireMessage(envelope, now)); err != nil {
				return err
			}
		} else if existing.Direction != wire.DirectionInbound {
			return fmt.Errorf("wire message %s already belongs to outbound delivery", envelope.ID)
		}
		return repos.Wire.SaveInboundAck(ctx, envelope.ID, acknowledgement)
	})
}
