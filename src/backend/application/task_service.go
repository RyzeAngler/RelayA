package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/relaya/relaya/src/backend/domain/agent"
	"github.com/relaya/relaya/src/backend/domain/artifact"
	"github.com/relaya/relaya/src/backend/domain/contextbundle"
	"github.com/relaya/relaya/src/backend/domain/event"
	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/domain/result"
	"github.com/relaya/relaya/src/backend/domain/task"
	"github.com/relaya/relaya/src/backend/pkg/hubprotocol"
)

// CreateTaskCommand contains the user or Agent input needed to create a task.
type CreateTaskCommand struct {
	OriginPersonID    identity.PersonID
	OriginDeviceID    identity.DeviceID
	OriginAgentID     *identity.AgentID
	OriginSessionID   *identity.SessionID
	TargetPersonID    identity.PersonID
	PreferredProvider *agent.Provider
	PreferredAgentID  *identity.AgentID
	Title             string
	Description       string
	ExpectedOutput    string
	Execution         task.ExecutionSpec
	Context           contextbundle.Bundle
	ClientBinding     *ClientBinding
	Creation          *TaskCreationRecord
}

// AcceptTaskCommand describes a target person's acceptance decision. Accepting
// a task only claims it; it does not choose a local Agent or start a process.
type AcceptTaskCommand struct {
	TaskID           identity.TaskID
	DeviceID         identity.DeviceID
	ExpectedRevision uint64
	ActorID          string
}

// StartTaskCommand contains the receiver-local inputs needed to create an
// execution attempt after a task has been accepted.
type StartTaskCommand struct {
	TaskID           identity.TaskID
	DeviceID         identity.DeviceID
	AgentID          identity.AgentID
	LocalWorkingDir  string
	ExpectedRevision uint64
}

// RejectTaskCommand describes a target person's rejection decision.
type RejectTaskCommand struct {
	TaskID           identity.TaskID
	ExpectedRevision uint64
	ActorID          string
}

// CancelTaskCommand describes a cancellation request.
type CancelTaskCommand struct {
	TaskID  identity.TaskID
	ActorID string
}

type CompleteTaskCommand struct {
	TaskID    identity.TaskID
	Result    result.Bundle
	Artifacts []artifact.Artifact
	ActorID   string
}

type FailTaskCommand struct {
	TaskID  identity.TaskID
	Code    string
	Message string
	ActorID string
}

// ExecutionCanceller is implemented by the execution supervisor. It is kept
// as an application interface so task cancellation does not depend on a
// concrete provider or process implementation.
type ExecutionCanceller interface {
	Cancel(context.Context, agent.Session) error
}

// ExecutionCancellerFunc adapts a cancellation function to the application
// boundary. It is useful for focused tests and small embeddings.
type ExecutionCancellerFunc func(context.Context, agent.Session) error

func (f ExecutionCancellerFunc) Cancel(ctx context.Context, session agent.Session) error {
	return f(ctx, session)
}

// TaskService owns all task aggregate mutations.
type TaskService struct {
	tx        TransactionManager
	routes    RouteResolver
	clock     Clock
	events    EventBus
	canceller ExecutionCanceller
	dirs      DirectoryValidator
}

// Get returns one task projection without mutating it.
func (s *TaskService) Get(ctx context.Context, taskID identity.TaskID) (*task.Task, error) {
	return s.tx.Repositories().Tasks.Get(ctx, taskID)
}

// NewTaskService constructs the task application service.
func NewTaskService(tx TransactionManager, routes RouteResolver, clock Clock, events EventBus, canceller ExecutionCanceller, dirs DirectoryValidator) (*TaskService, error) {
	if tx == nil || routes == nil || canceller == nil || dirs == nil {
		return nil, errors.New("task service dependencies are required")
	}
	if clock == nil {
		clock = SystemClock{}
	}
	return &TaskService{tx: tx, routes: routes, clock: clock, events: events, canceller: canceller, dirs: dirs}, nil
}

// Create persists a task, its context, trace event, and outbox message atomically.
func (s *TaskService) Create(ctx context.Context, cmd CreateTaskCommand) (*task.Task, error) {
	if cmd.Creation != nil {
		existing, found, err := s.tx.Repositories().Returns.FindCreation(ctx, cmd.Creation.Scope, cmd.Creation.Key)
		if err != nil {
			return nil, err
		}
		if found {
			if existing.Hash != cmd.Creation.Hash {
				return nil, fmt.Errorf("idempotency_key already used with different task content: %w", ErrInvalidArgument)
			}
			return s.Get(ctx, existing.TaskID)
		}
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
	eventRecord := newTaskEvent(created, "task.created", "origin", string(cmd.OriginPersonID), nil, now)
	wireRecord, err := newTaskWire(route.HubID, hubprotocol.MessageTaskCreate, created, cmd.Context, now)
	if err != nil {
		return nil, err
	}

	if err := s.tx.WithinTx(ctx, func(repos Repositories) error {
		if cmd.Creation != nil {
			existing, found, err := repos.Returns.FindCreation(ctx, cmd.Creation.Scope, cmd.Creation.Key)
			if err != nil {
				return err
			}
			if found {
				if existing.Hash != cmd.Creation.Hash {
					return fmt.Errorf("idempotency_key already used with different task content: %w", ErrInvalidArgument)
				}
				created, err = repos.Tasks.Get(ctx, existing.TaskID)
				eventRecord = nil
				return err
			}
		}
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
	}); err != nil {
		return nil, err
	}
	s.publish(eventRecord)
	return created, nil
}

// MarkDelivered advances an origin task after the target Hub durably accepted
// task.create. The transition is local bookkeeping and deliberately does not
// create another wire message, otherwise the delivery acknowledgement would
// loop back to the target Hub.
func (s *TaskService) MarkDelivered(ctx context.Context, taskID identity.TaskID, revision uint64, actorID string) error {
	now := s.clock.Now()
	var record *event.Event
	if err := s.tx.WithinTx(ctx, func(repos Repositories) error {
		current, err := repos.Tasks.Get(ctx, taskID)
		if err != nil {
			return err
		}
		if current.Status != task.StatusQueued || revision <= current.Revision {
			return nil
		}
		if revision != current.Revision+1 {
			return fmt.Errorf("task delivery revision %d does not follow local revision %d: %w", revision, current.Revision, ErrRevisionConflict)
		}
		if err := current.Transition(task.StatusPendingAcceptance, now); err != nil {
			return err
		}
		record = newTaskEvent(current, "task.delivered", "hub", actorID, nil, now)
		if err := repos.Tasks.Update(ctx, current); err != nil {
			return err
		}
		return repos.Events.Insert(ctx, record)
	}); err != nil {
		return err
	}
	s.publish(record)
	return nil
}

// Accept claims a pending task and emits the acceptance command. Provider
// assignment and local filesystem selection happen separately in Start.
func (s *TaskService) Accept(ctx context.Context, cmd AcceptTaskCommand) (*task.Task, error) {
	if cmd.ExpectedRevision == 0 {
		return nil, ErrRevisionConflict
	}
	now := s.clock.Now()
	current, err := s.tx.Repositories().Tasks.Get(ctx, cmd.TaskID)
	if err != nil {
		return nil, err
	}
	if current.Status != task.StatusPendingAcceptance || current.TargetDeviceID != cmd.DeviceID {
		return nil, task.ErrInvalidTransition
	}
	hubID, err := s.routes.HubForDevice(ctx, current.OriginDeviceID)
	if err != nil {
		return nil, err
	}
	var updated *task.Task
	var eventRecord *event.Event
	if err := s.tx.WithinTx(ctx, func(repos Repositories) error {
		current, err := repos.Tasks.Get(ctx, cmd.TaskID)
		if err != nil {
			return err
		}
		if current.Status != task.StatusPendingAcceptance || current.TargetDeviceID != cmd.DeviceID || current.CurrentAttemptID != nil {
			return task.ErrInvalidTransition
		}
		if current.Revision != cmd.ExpectedRevision {
			return ErrRevisionConflict
		}
		if err := current.Transition(task.StatusAccepted, now); err != nil {
			return err
		}
		updated = current
		eventRecord = newTaskEvent(current, "task.accepted", "person", cmd.ActorID, nil, now)
		wireRecord, err := newTaskWireForHub(ctx, repos, hubID, current, hubprotocol.MessageTaskAccept, eventRecord, now)
		if err != nil {
			return err
		}
		if err := repos.Tasks.Update(ctx, current); err != nil {
			return err
		}
		if err := repos.Events.Insert(ctx, eventRecord); err != nil {
			return err
		}
		return repos.Wire.Insert(ctx, wireRecord)
	}); err != nil {
		return nil, err
	}
	s.publish(eventRecord)
	return updated, nil
}

// Start creates a receiver-local execution attempt for an accepted task. The
// selected project directory is never included in the task wire snapshot.
func (s *TaskService) Start(ctx context.Context, cmd StartTaskCommand) (*task.Task, error) {
	if cmd.AgentID == "" {
		return nil, fmt.Errorf("execution agent is required: %w", ErrInvalidArgument)
	}
	workingDir, err := s.dirs.ValidateReadableDir(cmd.LocalWorkingDir)
	if err != nil {
		return nil, err
	}
	if cmd.ExpectedRevision == 0 {
		return nil, ErrRevisionConflict
	}
	now := s.clock.Now()
	current, err := s.tx.Repositories().Tasks.Get(ctx, cmd.TaskID)
	if err != nil {
		return nil, err
	}
	hubID, err := s.routes.HubForDevice(ctx, current.OriginDeviceID)
	if err != nil {
		return nil, err
	}
	var started *task.Task
	var eventRecord *event.Event
	if err := s.tx.WithinTx(ctx, func(repos Repositories) error {
		current, err := repos.Tasks.Get(ctx, cmd.TaskID)
		if err != nil {
			return err
		}
		if current.TargetDeviceID != cmd.DeviceID {
			return ErrTaskNotRecipient
		}
		if current.Revision != cmd.ExpectedRevision {
			return ErrRevisionConflict
		}
		if current.Status != task.StatusAccepted {
			return task.ErrInvalidTransition
		}
		if current.CurrentAttemptID != nil {
			return ErrExecutionAlreadyStarted
		}
		if err := repos.Agents.EnsureExecutionAvailable(ctx, cmd.AgentID, cmd.DeviceID); err != nil {
			return err
		}
		number, err := repos.Attempts.NextNumber(ctx, current.ID)
		if err != nil {
			return err
		}
		attempt := task.NewAttempt(current.ID, number, task.AssignmentAgent, &cmd.AgentID, now)
		attempt.LocalWorkingDir = workingDir
		attempt.Status = string(task.StatusStarting)
		if err := current.Start(task.AssignmentAgent, &cmd.AgentID, attempt.ID, now); err != nil {
			return err
		}
		if err := repos.Attempts.Insert(ctx, attempt); err != nil {
			return err
		}
		eventRecord = newTaskEvent(current, "task.starting", "agent", string(cmd.AgentID), nil, now)
		wireRecord, err := newTaskWireForHub(ctx, repos, hubID, current, hubprotocol.MessageTaskStart, eventRecord, now)
		if err != nil {
			return err
		}
		if err := repos.Tasks.Update(ctx, current); err != nil {
			return err
		}
		if err := repos.Events.Insert(ctx, eventRecord); err != nil {
			return err
		}
		if err := repos.Wire.Insert(ctx, wireRecord); err != nil {
			return err
		}
		started = current
		return nil
	}); err != nil {
		return nil, err
	}
	s.publish(eventRecord)
	return started, nil
}

// Reject marks a pending task rejected and sends the lifecycle event to its origin.
func (s *TaskService) Reject(ctx context.Context, cmd RejectTaskCommand) error {
	if cmd.ExpectedRevision == 0 {
		return ErrRevisionConflict
	}
	return s.mutateTerminal(ctx, cmd.TaskID, task.StatusRejected, hubprotocol.MessageTaskReject, cmd.ActorID, cmd.ExpectedRevision)
}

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
		if current.CurrentAttemptID != nil {
			attempt, err := repos.Attempts.Get(ctx, *current.CurrentAttemptID)
			if err != nil {
				return err
			}
			attempt.Status = string(task.StatusFailed)
			attempt.FailureCode = cmd.Code
			attempt.FailureMessage = cmd.Message
			attempt.EndedAt = new(now.UTC())
			if attempt.SessionID != nil {
				session, err := repos.Sessions.Get(ctx, *attempt.SessionID)
				if err != nil {
					return err
				}
				session.Status = string(task.StatusFailed)
				session.LastEventAt = now.UTC()
				session.EndedAt = new(now.UTC())
				if err := repos.Sessions.Update(ctx, session); err != nil {
					return err
				}
			}
			if err := repos.Attempts.Update(ctx, attempt); err != nil {
				return err
			}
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
		if attempt.SessionID != nil {
			session, err := repos.Sessions.Get(ctx, *attempt.SessionID)
			if err != nil {
				return err
			}
			session.Status = string(next)
			session.LastEventAt = now.UTC()
			if next == task.StatusCompleted {
				session.EndedAt = new(now.UTC())
			}
			if err := repos.Sessions.Update(ctx, session); err != nil {
				return err
			}
		}
		if err := repos.Attempts.Update(ctx, attempt); err != nil {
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
		if current.CurrentAttemptID != nil {
			attempt, err := repos.Attempts.Get(ctx, *current.CurrentAttemptID)
			if err != nil {
				return err
			}
			attempt.Status = string(next)
			attempt.EndedAt = new(now.UTC())
			if attempt.SessionID != nil {
				session, err := repos.Sessions.Get(ctx, *attempt.SessionID)
				if err != nil {
					return err
				}
				session.Status = string(next)
				session.LastEventAt = now.UTC()
				session.EndedAt = new(now.UTC())
				if err := repos.Sessions.Update(ctx, session); err != nil {
					return err
				}
			}
			if err := repos.Attempts.Update(ctx, attempt); err != nil {
				return err
			}
		}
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
	}); err != nil {
		return err
	}
	s.publish(eventRecord)
	return nil
}

func (s *TaskService) publish(record *event.Event) {
	if s.events != nil && record != nil {
		s.events.Publish(record)
	}
}
