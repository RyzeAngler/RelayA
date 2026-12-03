package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/suxuan/suxuan/src/backend/domain/artifact"
	"github.com/suxuan/suxuan/src/backend/domain/event"
	"github.com/suxuan/suxuan/src/backend/domain/identity"
	"github.com/suxuan/suxuan/src/backend/domain/result"
	"github.com/suxuan/suxuan/src/backend/domain/task"
	"github.com/suxuan/suxuan/src/backend/domain/wire"
	"github.com/suxuan/suxuan/src/backend/pkg/hubprotocol"
)

// Complete stores the result bundle and marks the current attempt completed.
func (s *TaskService) Complete(ctx context.Context, cmd CompleteTaskCommand) error {
	return s.mutateExecutionState(ctx, cmd.TaskID, task.StatusCompleted, "task.completed", hubprotocol.MessageTaskResult, cmd.ActorID, &cmd.Result, cmd.Artifacts)
}

// Fail records provider failure and makes the attempt eligible for a later retry.
func (s *TaskService) Fail(ctx context.Context, cmd FailTaskCommand) error {
	now := s.clock.Now()
	current, err := s.tx.Repositories().Tasks.Get(ctx, cmd.TaskID)
	if err != nil {
		return err
	}
	if current.Status == task.StatusCancelled {
		return nil
	}
	hubID, err := s.routes.HubForDevice(ctx, current.OriginDeviceID)
	if err != nil {
		return err
	}
	var eventRecord *event.Event
	if err := s.tx.WithinTx(ctx, func(repos Repositories) error {
		current, err := repos.Tasks.Get(ctx, cmd.TaskID)
		if err != nil {
			return err
		}
		if current.Status == task.StatusCancelled {
			return nil
		}
		if err := current.Transition(task.StatusFailed, now); err != nil {
			return err
		}
		current.FailureCode = cmd.Code
		current.FailureMessage = cmd.Message
		if err := closeTaskAttempt(ctx, repos, current, task.StatusFailed, cmd.Code, cmd.Message, now); err != nil {
			return err
		}
		payload, err := json.Marshal(map[string]string{"code": cmd.Code, "message": cmd.Message})
		if err != nil {
			return fmt.Errorf("encode task failure event: %w", err)
		}
		eventRecord = newTaskEvent(current, "task.failed", "agent", cmd.ActorID, payload, now)
		wireRecord, err := newTaskWireForHub(ctx, repos, hubID, current, hubprotocol.MessageTaskFailed, eventRecord, now)
		if err != nil {
			return err
		}
		return persistTaskOutcome(ctx, repos, current, eventRecord, wireRecord)
	}); err != nil {
		return err
	}
	s.publish(eventRecord)
	return nil
}

func (s *TaskService) mutateExecutionState(ctx context.Context, taskID identity.TaskID, next task.Status, eventType string, wireType hubprotocol.MessageType, actorID string, resultBundle *result.Bundle, resultArtifacts []artifact.Artifact) error {
	now := s.clock.Now()
	current, err := s.tx.Repositories().Tasks.Get(ctx, taskID)
	if err != nil {
		return err
	}
	hubID, err := s.routes.HubForDevice(ctx, current.OriginDeviceID)
	if err != nil {
		return err
	}
	var eventRecord *event.Event
	if err := s.tx.WithinTx(ctx, func(repos Repositories) error {
		current, err := repos.Tasks.Get(ctx, taskID)
		if err != nil {
			return err
		}
		if err := current.Transition(next, now); err != nil {
			return err
		}
		if err := persistExecutionAttempt(ctx, repos, current, next, resultBundle, resultArtifacts, now); err != nil {
			return err
		}
		payload, err := json.Marshal(resultBundle)
		if err != nil {
			return fmt.Errorf("encode task result event: %w", err)
		}
		eventRecord = newTaskEvent(current, eventType, "agent", actorID, payload, now)
		wireRecord, err := newTaskWireForHub(ctx, repos, hubID, current, wireType, eventRecord, now)
		if err != nil {
			return err
		}
		return persistTaskOutcome(ctx, repos, current, eventRecord, wireRecord)
	}); err != nil {
		return err
	}
	s.publish(eventRecord)
	return nil
}

func (s *TaskService) mutateTerminal(ctx context.Context, taskID identity.TaskID, next task.Status, wireType hubprotocol.MessageType, actorID string, expectedRevision uint64) error {
	now := s.clock.Now()
	current, err := s.tx.Repositories().Tasks.Get(ctx, taskID)
	if err != nil {
		return err
	}
	if expectedRevision != 0 && current.Revision != expectedRevision {
		return ErrRevisionConflict
	}
	if err := current.Transition(next, now); err != nil {
		return err
	}
	destination := current.OriginDeviceID
	if wireType == hubprotocol.MessageTaskCancelRequest {
		destination = current.TargetDeviceID
	}
	hubID, err := s.routes.HubForDevice(ctx, destination)
	if err != nil {
		return err
	}
	var eventRecord *event.Event
	if err := s.tx.WithinTx(ctx, func(repos Repositories) error {
		current, err := repos.Tasks.Get(ctx, taskID)
		if err != nil {
			return err
		}
		if expectedRevision != 0 && current.Revision != expectedRevision {
			return ErrRevisionConflict
		}
		if err := current.Transition(next, now); err != nil {
			return err
		}
		eventRecord = newTaskEvent(current, "task."+string(next), "person", actorID, nil, now)
		wireRecord, err := newTaskWireForHub(ctx, repos, hubID, current, wireType, eventRecord, now)
		if err != nil {
			return err
		}
		if err := closeTaskAttempt(ctx, repos, current, next, "", "", now); err != nil {
			return err
		}
		return persistTaskOutcome(ctx, repos, current, eventRecord, wireRecord)
	}); err != nil {
		return err
	}
	s.publish(eventRecord)
	return nil
}

func persistExecutionAttempt(ctx context.Context, repos Repositories, current *task.Task, next task.Status, resultBundle *result.Bundle, resultArtifacts []artifact.Artifact, now time.Time) error {
	if current.CurrentAttemptID == nil {
		return task.ErrInvalidAssignment
	}
	attempt, err := repos.Attempts.Get(ctx, *current.CurrentAttemptID)
	if err != nil {
		return err
	}
	attempt.Status = string(next)
	if next == task.StatusStarting && attempt.StartedAt == nil {
		attempt.StartedAt = new(now.UTC())
	}
	if next == task.StatusCompleted {
		attempt.EndedAt = new(now.UTC())
		if resultBundle == nil {
			return errors.New("result bundle is required")
		}
		if err := persistResultArtifacts(ctx, repos, current, *resultBundle, resultArtifacts); err != nil {
			return err
		}
		resultBundle.AttemptID = attempt.ID
		if resultBundle.ID == "" {
			resultBundle.ID = identity.NewBundleID()
		}
		if resultBundle.CreatedAt.IsZero() {
			resultBundle.CreatedAt = now.UTC()
		}
		if err := repos.Results.Insert(ctx, *resultBundle); err != nil {
			return err
		}
		current.ResultBundleID = &resultBundle.ID
	}
	if err := updateTaskSession(ctx, repos, attempt, next, next == task.StatusCompleted, now); err != nil {
		return err
	}
	return repos.Attempts.Update(ctx, attempt)
}

func closeTaskAttempt(ctx context.Context, repos Repositories, current *task.Task, next task.Status, code string, message string, now time.Time) error {
	if current.CurrentAttemptID == nil {
		return nil
	}
	attempt, err := repos.Attempts.Get(ctx, *current.CurrentAttemptID)
	if err != nil {
		return err
	}
	attempt.Status = string(next)
	if next == task.StatusFailed {
		attempt.FailureCode, attempt.FailureMessage = code, message
	}
	attempt.EndedAt = new(now.UTC())
	if err := updateTaskSession(ctx, repos, attempt, next, true, now); err != nil {
		return err
	}
	return repos.Attempts.Update(ctx, attempt)
}

func updateTaskSession(ctx context.Context, repos Repositories, attempt *task.Attempt, next task.Status, ended bool, now time.Time) error {
	if attempt.SessionID == nil {
		return nil
	}
	session, err := repos.Sessions.Get(ctx, *attempt.SessionID)
	if err != nil {
		return err
	}
	session.Status = string(next)
	session.LastEventAt = now.UTC()
	if ended {
		session.EndedAt = new(now.UTC())
	}
	return repos.Sessions.Update(ctx, session)
}

func persistTaskOutcome(ctx context.Context, repos Repositories, current *task.Task, eventRecord *event.Event, wireRecord wire.Message) error {
	if err := repos.Tasks.Update(ctx, current); err != nil {
		return err
	}
	if err := enqueueTerminalReturn(ctx, repos, current); err != nil {
		return err
	}
	if err := repos.Events.Insert(ctx, eventRecord); err != nil {
		return err
	}
	return repos.Wire.Insert(ctx, wireRecord)
}
