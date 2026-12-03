package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/suxuan/suxuan/src/backend/domain/artifact"
	"github.com/suxuan/suxuan/src/backend/domain/contextbundle"
	"github.com/suxuan/suxuan/src/backend/domain/event"
	"github.com/suxuan/suxuan/src/backend/domain/identity"
	"github.com/suxuan/suxuan/src/backend/domain/task"
	"github.com/suxuan/suxuan/src/backend/pkg/hubprotocol"
)

func (service *TaskService) AcceptAndStart(ctx context.Context, command StartTaskCommand, personID identity.PersonID) (*task.Task, error) {
	if command.AgentID == "" || command.LocalWorkingDir == "" {
		return nil, fmt.Errorf("execution agent and project directory are required: %w", ErrInvalidArgument)
	}
	if command.ExpectedRevision == 0 {
		return nil, ErrRevisionConflict
	}
	workingDir, err := service.dirs.ValidateReadableDir(command.LocalWorkingDir)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidArgument, err)
	}
	current, err := service.Get(ctx, command.TaskID)
	if err != nil {
		return nil, err
	}
	if current.TargetPersonID != personID || current.TargetDeviceID != command.DeviceID {
		return nil, ErrTaskNotRecipient
	}
	hubID, err := service.routes.HubForDevice(ctx, current.OriginDeviceID)
	if err != nil {
		return nil, err
	}
	now := service.clock.Now()
	var acceptedEvent, startedEvent *event.Event
	err = service.tx.WithinTx(ctx, func(repos Repositories) error {
		var transactionErr error
		current, transactionErr = repos.Tasks.Get(ctx, command.TaskID)
		if transactionErr != nil {
			return transactionErr
		}
		if transactionErr = validatePendingExecution(ctx, repos, current, command, personID); transactionErr != nil {
			return transactionErr
		}
		if transactionErr = current.Transition(task.StatusAccepted, now); transactionErr != nil {
			return transactionErr
		}
		acceptedEvent = newTaskEvent(current, "task.accepted", "person", string(personID), nil, now)
		if transactionErr = persistTaskLifecycle(ctx, repos, hubID, current, acceptedEvent, hubprotocol.MessageTaskAccept, now); transactionErr != nil {
			return transactionErr
		}
		startedEvent, transactionErr = startTaskAttempt(ctx, repos, hubID, current, command.AgentID, workingDir, now)
		return transactionErr
	})
	if err != nil {
		return nil, err
	}
	service.publish(acceptedEvent)
	service.publish(startedEvent)
	return current, nil
}

func validatePendingExecution(ctx context.Context, repos Repositories, current *task.Task, command StartTaskCommand, personID identity.PersonID) error {
	if current.TargetPersonID != personID || current.TargetDeviceID != command.DeviceID {
		return ErrTaskNotRecipient
	}
	if current.Revision != command.ExpectedRevision {
		return ErrRevisionConflict
	}
	if current.Status != task.StatusPendingAcceptance || current.CurrentAttemptID != nil {
		return task.ErrInvalidTransition
	}
	if err := repos.Agents.EnsureExecutionAvailable(ctx, command.AgentID, command.DeviceID); err != nil {
		return err
	}
	ready, err := TaskInputsReady(ctx, repos, current.ContextBundleID)
	if err != nil {
		return err
	}
	if !ready {
		return ErrTaskFilesUnavailable
	}
	return nil
}

func startTaskAttempt(ctx context.Context, repos Repositories, hubID identity.HubID, current *task.Task, agentID identity.AgentID, workingDir string, now time.Time) (*event.Event, error) {
	number, err := repos.Attempts.NextNumber(ctx, current.ID)
	if err != nil {
		return nil, err
	}
	attempt := task.NewAttempt(current.ID, number, task.AssignmentAgent, &agentID, now)
	attempt.LocalWorkingDir, attempt.Status = workingDir, string(task.StatusStarting)
	if err := current.Start(task.AssignmentAgent, &agentID, attempt.ID, now); err != nil {
		return nil, err
	}
	if err := repos.Attempts.Insert(ctx, attempt); err != nil {
		return nil, err
	}
	record := newTaskEvent(current, "task.starting", "agent", string(agentID), nil, now)
	return record, persistTaskLifecycle(ctx, repos, hubID, current, record, hubprotocol.MessageTaskStart, now)
}

func persistTaskLifecycle(ctx context.Context, repos Repositories, hubID identity.HubID, current *task.Task, record *event.Event, kind hubprotocol.MessageType, now time.Time) error {
	message, err := newTaskWireForHub(ctx, repos, hubID, current, kind, record, now)
	if err != nil {
		return err
	}
	if err := repos.Tasks.Update(ctx, current); err != nil {
		return err
	}
	if err := repos.Events.Insert(ctx, record); err != nil {
		return err
	}
	return repos.Wire.Insert(ctx, message)
}

func TaskInputsReady(ctx context.Context, repos Repositories, bundleID identity.BundleID) (bool, error) {
	bundle, err := repos.Contexts.Get(ctx, bundleID)
	if err != nil {
		return false, err
	}
	for _, item := range bundle.Items {
		if item.Kind == contextbundle.KindFileReference || item.Kind == contextbundle.KindArtifact {
			var metadata struct {
				Availability string `json:"availability"`
			}
			if len(item.MetadataJSON) > 0 {
				if err := json.Unmarshal(item.MetadataJSON, &metadata); err != nil {
					return false, fmt.Errorf("decode input file metadata %q: %w", item.Title, err)
				}
			}
			if metadata.Availability != "ready" {
				return false, nil
			}
		}
		if item.ArtifactID == nil {
			continue
		}
		stored, err := repos.Artifacts.Get(ctx, *item.ArtifactID)
		if errors.Is(err, ErrNotFound) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("load input artifact %s: %w", *item.ArtifactID, err)
		}
		if stored.Status != artifact.StatusReady {
			return false, nil
		}
	}
	return true, nil
}
