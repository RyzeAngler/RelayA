package application

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/suxuan/suxuan/src/backend/domain/contextbundle"
	"github.com/suxuan/suxuan/src/backend/domain/event"
	"github.com/suxuan/suxuan/src/backend/domain/identity"
	"github.com/suxuan/suxuan/src/backend/domain/task"
	"github.com/suxuan/suxuan/src/backend/domain/wire"
	"github.com/suxuan/suxuan/src/backend/pkg/hubprotocol"
)

// Create persists a task, its context, trace event, and outbox message atomically.
func (s *TaskService) Create(ctx context.Context, cmd CreateTaskCommand) (*task.Task, error) {
	if existing, err := findTaskCreation(ctx, s.tx.Repositories(), cmd); err != nil || existing != nil {
		return existing, err
	}
	if cmd.TargetPersonID == "" || cmd.Title == "" {
		return nil, errors.New("target person and title are required")
	}
	route, err := s.routes.ResolveTaskRoute(ctx, cmd.TargetPersonID, cmd.PreferredProvider, cmd.PreferredAgentID)
	if err != nil {
		if errors.Is(err, ErrTargetNotFound) {
			return nil, err
		}
		return nil, fmt.Errorf("resolve task route: %w", err)
	}

	now := s.clock.Now()
	if cmd.Context.ID == "" {
		cmd.Context = contextbundle.NewBundle(cmd.Context.Summary, cmd.Context.Items, now)
	} else if cmd.Context.CreatedAt.IsZero() {
		cmd.Context.CreatedAt = now.UTC()
	}
	created := newTaskDraft(cmd, route, now)
	eventRecord := newTaskEvent(created, "task.created", "origin", string(cmd.OriginPersonID), nil, now)
	wireRecord, err := newTaskWire(route.HubID, hubprotocol.MessageTaskCreate, created, cmd.Context, now)
	if err != nil {
		return nil, err
	}

	if err := s.tx.WithinTx(ctx, func(repos Repositories) error {
		if existing, err := findTaskCreation(ctx, repos, cmd); err != nil || existing != nil {
			created, eventRecord = existing, nil
			return err
		}
		return persistTaskCreation(ctx, repos, cmd, created, eventRecord, wireRecord, now)
	}); err != nil {
		return nil, err
	}
	s.publish(eventRecord)
	return created, nil
}

func findTaskCreation(ctx context.Context, repos Repositories, cmd CreateTaskCommand) (*task.Task, error) {
	if cmd.Creation == nil {
		return nil, nil
	}
	existing, found, err := repos.Returns.FindCreation(ctx, cmd.Creation.Scope, cmd.Creation.Key)
	if err != nil || !found {
		return nil, err
	}
	if existing.Hash != cmd.Creation.Hash {
		return nil, fmt.Errorf("idempotency_key already used with different task content: %w", ErrInvalidArgument)
	}
	return repos.Tasks.Get(ctx, existing.TaskID)
}

func newTaskDraft(cmd CreateTaskCommand, route Route, now time.Time) *task.Task {
	created := task.New(task.NewParams{
		ID:                identity.NewTaskID(),
		TraceID:           identity.NewTraceID(),
		OriginPersonID:    cmd.OriginPersonID,
		OriginDeviceID:    cmd.OriginDeviceID,
		TargetPersonID:    cmd.TargetPersonID,
		TargetDeviceID:    route.DeviceID,
		PreferredProvider: cmd.PreferredProvider,
		PreferredAgentID:  cmd.PreferredAgentID,
		Title:             cmd.Title,
		Description:       cmd.Description,
		ExpectedOutput:    cmd.ExpectedOutput,
		Execution:         cmd.Execution,
		ContextID:         cmd.Context.ID,
		Now:               now,
	})
	created.OriginAgentID = cmd.OriginAgentID
	created.OriginSessionID = cmd.OriginSessionID
	return created
}

func persistTaskCreation(ctx context.Context, repos Repositories, cmd CreateTaskCommand, created *task.Task, eventRecord *event.Event, wireRecord wire.Message, now time.Time) error {
	if err := repos.Contexts.Insert(ctx, cmd.Context); err != nil {
		return err
	}
	if err := repos.Tasks.Insert(ctx, created); err != nil {
		return err
	}
	if err := bindTaskContextArtifacts(ctx, repos, created.ID, cmd.OriginPersonID, cmd.Context.Items, now); err != nil {
		return err
	}
	if err := repos.Events.Insert(ctx, eventRecord); err != nil {
		return err
	}
	if cmd.ClientBinding != nil {
		binding := *cmd.ClientBinding
		binding.TaskID = created.ID
		if err := repos.Returns.Bind(ctx, binding); err != nil {
			return err
		}
	}
	if cmd.Creation != nil {
		creation := *cmd.Creation
		creation.TaskID = created.ID
		if err := repos.Returns.SaveCreation(ctx, creation); err != nil {
			return err
		}
	}
	return repos.Wire.Insert(ctx, wireRecord)
}
