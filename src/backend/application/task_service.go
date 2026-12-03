package application

import (
	"context"
	"errors"
	"fmt"

	"github.com/suxuan/suxuan/src/backend/domain/agent"
	"github.com/suxuan/suxuan/src/backend/domain/artifact"
	"github.com/suxuan/suxuan/src/backend/domain/contextbundle"
	"github.com/suxuan/suxuan/src/backend/domain/event"
	"github.com/suxuan/suxuan/src/backend/domain/identity"
	"github.com/suxuan/suxuan/src/backend/domain/result"
	"github.com/suxuan/suxuan/src/backend/domain/task"
	"github.com/suxuan/suxuan/src/backend/pkg/hubprotocol"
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
		started = current
		eventRecord, err = startTaskAttempt(ctx, repos, hubID, current, cmd.AgentID, workingDir, now)
		return err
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

func (s *TaskService) publish(record *event.Event) {
	if s.events != nil && record != nil {
		s.events.Publish(record)
	}
}
