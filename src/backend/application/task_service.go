package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/relaya/relaya/src/backend/domain/agent"
	"github.com/relaya/relaya/src/backend/domain/contextbundle"
	"github.com/relaya/relaya/src/backend/domain/event"
	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/domain/result"
	"github.com/relaya/relaya/src/backend/domain/task"
	"github.com/relaya/relaya/src/backend/domain/wire"
)

// ErrTargetNotFound indicates that no known target device can receive a task.
var ErrTargetNotFound = errors.New("target person has no routable device")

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
}

// AcceptTaskCommand describes a target person's acceptance decision.
type AcceptTaskCommand struct {
	TaskID   identity.TaskID
	DeviceID identity.DeviceID
	AgentID  *identity.AgentID
	Mode     task.AssignmentMode
	ActorID  string
}

// RejectTaskCommand describes a target person's rejection decision.
type RejectTaskCommand struct {
	TaskID  identity.TaskID
	ActorID string
}

// CancelTaskCommand describes a cancellation request.
type CancelTaskCommand struct {
	TaskID  identity.TaskID
	ActorID string
}

// RetryTaskCommand describes a new attempt after a failed attempt.
type RetryTaskCommand struct {
	TaskID  identity.TaskID
	AgentID *identity.AgentID
	Mode    task.AssignmentMode
	ActorID string
}

type CompleteTaskCommand struct {
	TaskID  identity.TaskID
	Result  result.Bundle
	ActorID string
}

type FailTaskCommand struct {
	TaskID  identity.TaskID
	Code    string
	Message string
	ActorID string
}

// TaskService owns all task aggregate mutations.
type TaskService struct {
	tx     TransactionManager
	routes RouteResolver
	clock  Clock
	events EventBus
}

// Get returns one task projection without mutating it.
func (s *TaskService) Get(ctx context.Context, taskID identity.TaskID) (*task.Task, error) {
	return s.tx.Repositories().Tasks.Get(ctx, taskID)
}

// NewTaskService constructs the task application service.
func NewTaskService(tx TransactionManager, routes RouteResolver, clock Clock, events EventBus) *TaskService {
	if clock == nil {
		clock = SystemClock{}
	}
	return &TaskService{tx: tx, routes: routes, clock: clock, events: events}
}

// Create persists a task, its context, trace event, and outbox message atomically.
func (s *TaskService) Create(ctx context.Context, cmd CreateTaskCommand) (*task.Task, error) {
	if cmd.TargetPersonID == "" || cmd.Title == "" {
		return nil, errors.New("target person and title are required")
	}
	route, err := s.routes.ResolveTaskRoute(ctx, cmd.TargetPersonID, cmd.PreferredAgentID)
	if err != nil {
		return nil, ErrTargetNotFound
	}

	now := s.clock.Now()
	if cmd.Context.ID == "" {
		cmd.Context = contextbundle.NewBundle(cmd.Context.Summary, cmd.Context.Items, now)
	} else if cmd.Context.CreatedAt.IsZero() {
		cmd.Context.CreatedAt = now.UTC()
	}
	created := task.New(
		identity.NewTaskID(), identity.NewTraceID(), cmd.OriginPersonID, cmd.OriginDeviceID,
		cmd.TargetPersonID, route.DeviceID, cmd.PreferredProvider, cmd.PreferredAgentID,
		cmd.Title, cmd.Description, cmd.ExpectedOutput, cmd.Execution, cmd.Context.ID, now,
	)
	created.OriginAgentID = cmd.OriginAgentID
	created.OriginSessionID = cmd.OriginSessionID
	eventRecord := newTaskEvent(created, "task.created", "origin", string(cmd.OriginPersonID), nil, now)
	wireRecord, err := newTaskWire(route.HubID, "task.create", created, cmd.Context, now)
	if err != nil {
		return nil, err
	}

	if err := s.tx.WithinTx(ctx, func(repos Repositories) error {
		if err := repos.Contexts.Insert(ctx, cmd.Context); err != nil {
			return err
		}
		if err := repos.Tasks.Insert(ctx, created); err != nil {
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

// Accept binds a task to an Agent or human and emits the acceptance command.
func (s *TaskService) Accept(ctx context.Context, cmd AcceptTaskCommand) (*task.Task, error) {
	return s.mutateAssignment(ctx, cmd)
}

// Reject marks a pending task rejected and sends the lifecycle event to its origin.
func (s *TaskService) Reject(ctx context.Context, cmd RejectTaskCommand) error {
	return s.mutateTerminal(ctx, cmd.TaskID, task.StatusRejected, "task.reject", cmd.ActorID)
}

// Cancel marks an active task cancelled and sends the cancellation command.
func (s *TaskService) Cancel(ctx context.Context, cmd CancelTaskCommand) error {
	return s.mutateTerminal(ctx, cmd.TaskID, task.StatusCancelled, "task.cancel.request", cmd.ActorID)
}

// BeginExecutionSession atomically creates the durable provider session,
// binds it to the current attempt, and moves the task to starting. The row is
// committed before a child process is launched, so a crash cannot leave an
// untracked Codex or Claude execution.
func (s *TaskService) BeginExecutionSession(ctx context.Context, taskID identity.TaskID, attemptID identity.AttemptID, agentID identity.AgentID, cwd, actorID string) (*agent.Session, error) {
	now := s.clock.Now()
	current, err := s.tx.Repositories().Tasks.Get(ctx, taskID)
	if err != nil {
		return nil, err
	}
	hubID, err := s.routes.HubForDevice(ctx, current.OriginDeviceID)
	if err != nil {
		return nil, err
	}
	var session *agent.Session
	var eventRecord *event.Event
	if err := s.tx.WithinTx(ctx, func(repos Repositories) error {
		current, err := repos.Tasks.Get(ctx, taskID)
		if err != nil {
			return err
		}
		if current.Status != task.StatusAccepted || current.CurrentAttemptID == nil || *current.CurrentAttemptID != attemptID {
			return task.ErrInvalidTransition
		}
		attempt, err := repos.Attempts.Get(ctx, attemptID)
		if err != nil {
			return err
		}
		if attempt.AgentID == nil || *attempt.AgentID != agentID || attempt.SessionID != nil {
			return ErrSessionMismatch
		}
		session = &agent.Session{
			ID: identity.NewSessionID(), AgentID: agentID, CWD: cwd, Status: string(task.StatusStarting),
			StartedAt: now.UTC(), LastEventAt: now.UTC(),
		}
		attempt.SessionID = &session.ID
		attempt.Status = string(task.StatusStarting)
		if attempt.StartedAt == nil {
			attempt.StartedAt = timestampPtr(now)
		}
		if err := current.Transition(task.StatusStarting, now); err != nil {
			return err
		}
		eventRecord = newTaskEvent(current, "task.starting", "agent", actorID, nil, now)
		wireRecord, err := newTaskWireForHub(ctx, repos, hubID, current, "task.start", eventRecord, now)
		if err != nil {
			return err
		}
		if err := repos.Sessions.Insert(ctx, session); err != nil {
			return err
		}
		if err := repos.Attempts.Update(ctx, attempt); err != nil {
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
	return session, nil
}

// RecordSessionProcess stores the OS process and provider-native session ID as
// soon as exec.Cmd.Start succeeds. Task state remains starting until the
// provider confirms its session through a stream event.
func (s *TaskService) RecordSessionProcess(ctx context.Context, taskID identity.TaskID, attemptID identity.AttemptID, sessionID identity.SessionID, providerSessionID string, pid int) error {
	now := s.clock.Now()
	return s.tx.WithinTx(ctx, func(repos Repositories) error {
		current, err := repos.Tasks.Get(ctx, taskID)
		if err != nil {
			return err
		}
		if current.CurrentAttemptID == nil || *current.CurrentAttemptID != attemptID {
			return ErrSessionMismatch
		}
		attempt, err := repos.Attempts.Get(ctx, attemptID)
		if err != nil {
			return err
		}
		if attempt.SessionID == nil || *attempt.SessionID != sessionID {
			return ErrSessionMismatch
		}
		session, err := repos.Sessions.Get(ctx, sessionID)
		if err != nil {
			return err
		}
		if session.ProviderSessionID != "" && providerSessionID != "" && session.ProviderSessionID != providerSessionID {
			return ErrSessionMismatch
		}
		if providerSessionID != "" {
			session.ProviderSessionID = providerSessionID
		}
		if pid > 0 {
			session.PID = pid
		}
		session.LastEventAt = now.UTC()
		return repos.Sessions.Update(ctx, session)
	})
}

// MarkSessionRunning binds the provider ID (when Codex reports it) and moves
// Task, Attempt, and Session to running in one transaction.
func (s *TaskService) MarkSessionRunning(ctx context.Context, taskID identity.TaskID, attemptID identity.AttemptID, sessionID identity.SessionID, providerSessionID string, pid int, actorID string) error {
	return s.mutateSessionState(ctx, taskID, attemptID, sessionID, task.StatusRunning, "task.running", "task.start", providerSessionID, pid, actorID)
}

// MarkSessionWaitingInput records a provider pause without losing its
// resumable session identity.
func (s *TaskService) MarkSessionWaitingInput(ctx context.Context, taskID identity.TaskID, attemptID identity.AttemptID, sessionID identity.SessionID, actorID string) error {
	return s.mutateSessionState(ctx, taskID, attemptID, sessionID, task.StatusWaitingInput, "task.waiting_input", "task.waiting_input", "", 0, actorID)
}

// TouchSession advances the provider heartbeat without incrementing Task
// revision for every streamed progress item.
func (s *TaskService) TouchSession(ctx context.Context, sessionID identity.SessionID) error {
	now := s.clock.Now()
	return s.tx.WithinTx(ctx, func(repos Repositories) error {
		session, err := repos.Sessions.Get(ctx, sessionID)
		if err != nil {
			return err
		}
		session.LastEventAt = now.UTC()
		return repos.Sessions.Update(ctx, session)
	})
}

func (s *TaskService) mutateSessionState(ctx context.Context, taskID identity.TaskID, attemptID identity.AttemptID, sessionID identity.SessionID, next task.Status, eventType, wireType, providerSessionID string, pid int, actorID string) error {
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
		if current.CurrentAttemptID == nil || *current.CurrentAttemptID != attemptID {
			return ErrSessionMismatch
		}
		attempt, err := repos.Attempts.Get(ctx, attemptID)
		if err != nil {
			return err
		}
		if attempt.SessionID == nil || *attempt.SessionID != sessionID {
			return ErrSessionMismatch
		}
		session, err := repos.Sessions.Get(ctx, sessionID)
		if err != nil {
			return err
		}
		if session.ProviderSessionID != "" && providerSessionID != "" && session.ProviderSessionID != providerSessionID {
			return ErrSessionMismatch
		}
		if providerSessionID != "" {
			session.ProviderSessionID = providerSessionID
		}
		if pid > 0 {
			session.PID = pid
		}
		if current.Status == next && attempt.Status == string(next) && session.Status == string(next) {
			session.LastEventAt = now.UTC()
			return repos.Sessions.Update(ctx, session)
		}
		if err := current.Transition(next, now); err != nil {
			return err
		}
		attempt.Status = string(next)
		session.Status = string(next)
		session.LastEventAt = now.UTC()
		eventRecord = newTaskEvent(current, eventType, "agent", actorID, nil, now)
		wireRecord, err := newTaskWireForHub(ctx, repos, hubID, current, wireType, eventRecord, now)
		if err != nil {
			return err
		}
		if err := repos.Sessions.Update(ctx, session); err != nil {
			return err
		}
		if err := repos.Attempts.Update(ctx, attempt); err != nil {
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
		return err
	}
	s.publish(eventRecord)
	return nil
}

// MarkStarting records that the selected provider is being launched.
func (s *TaskService) MarkStarting(ctx context.Context, taskID identity.TaskID, actorID string) error {
	return s.mutateExecutionState(ctx, taskID, task.StatusStarting, "task.starting", "task.start", actorID, nil)
}

// MarkRunning records that the provider accepted the execution request.
func (s *TaskService) MarkRunning(ctx context.Context, taskID identity.TaskID, actorID string) error {
	return s.mutateExecutionState(ctx, taskID, task.StatusRunning, "task.running", "task.start", actorID, nil)
}

// Complete stores the result bundle and marks the current attempt completed.
func (s *TaskService) Complete(ctx context.Context, cmd CompleteTaskCommand) error {
	return s.mutateExecutionState(ctx, cmd.TaskID, task.StatusCompleted, "task.completed", "task.result", cmd.ActorID, &cmd.Result)
}

// Fail records provider failure and makes the attempt eligible for a later retry.
func (s *TaskService) Fail(ctx context.Context, cmd FailTaskCommand) error {
	now := s.clock.Now()
	current, err := s.tx.Repositories().Tasks.Get(ctx, cmd.TaskID)
	if err != nil {
		return err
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
			attempt.EndedAt = timestampPtr(now)
			if attempt.SessionID != nil {
				session, err := repos.Sessions.Get(ctx, *attempt.SessionID)
				if err != nil {
					return err
				}
				session.Status = string(task.StatusFailed)
				session.LastEventAt = now.UTC()
				session.EndedAt = timestampPtr(now)
				if err := repos.Sessions.Update(ctx, session); err != nil {
					return err
				}
			}
			if err := repos.Attempts.Update(ctx, attempt); err != nil {
				return err
			}
		}
		payload, _ := json.Marshal(map[string]string{"code": cmd.Code, "message": cmd.Message})
		eventRecord = newTaskEvent(current, "task.failed", "agent", cmd.ActorID, payload, now)
		wireRecord, err := newTaskWireForHub(ctx, repos, hubID, current, "task.failed", eventRecord, now)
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
		return err
	}
	s.publish(eventRecord)
	return nil
}

func (s *TaskService) mutateExecutionState(ctx context.Context, taskID identity.TaskID, next task.Status, eventType, wireType, actorID string, resultBundle *result.Bundle) error {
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
			attempt.StartedAt = timestampPtr(now)
		}
		if next == task.StatusCompleted {
			attempt.EndedAt = timestampPtr(now)
			if resultBundle == nil {
				return errors.New("result bundle is required")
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
				session.EndedAt = timestampPtr(now)
			}
			if err := repos.Sessions.Update(ctx, session); err != nil {
				return err
			}
		}
		if err := repos.Attempts.Update(ctx, attempt); err != nil {
			return err
		}
		payload, _ := json.Marshal(resultBundle)
		eventRecord = newTaskEvent(current, eventType, "agent", actorID, payload, now)
		wireRecord, err := newTaskWireForHub(ctx, repos, hubID, current, wireType, eventRecord, now)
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
		return err
	}
	s.publish(eventRecord)
	return nil
}

func (s *TaskService) mutateAssignment(ctx context.Context, cmd AcceptTaskCommand) (*task.Task, error) {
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
		if current.Status != task.StatusPendingAcceptance || current.TargetDeviceID != cmd.DeviceID {
			return task.ErrInvalidTransition
		}
		number, err := repos.Attempts.NextNumber(ctx, current.ID)
		if err != nil {
			return err
		}
		attempt := task.NewAttempt(current.ID, number, cmd.Mode, cmd.AgentID, now)
		if err := current.Assign(cmd.Mode, cmd.AgentID, attempt.ID); err != nil {
			return err
		}
		if err := current.Transition(task.StatusAccepted, now); err != nil {
			return err
		}
		updated = current
		eventRecord = newTaskEvent(current, "task.accepted", "person", cmd.ActorID, nil, now)
		if err := repos.Attempts.Insert(ctx, attempt); err != nil {
			return err
		}
		wireRecord, err := newTaskWireForHub(ctx, repos, hubID, current, "task.accept", eventRecord, now)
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

func (s *TaskService) mutateTerminal(ctx context.Context, taskID identity.TaskID, next task.Status, wireType, actorID string) error {
	now := s.clock.Now()
	current, err := s.tx.Repositories().Tasks.Get(ctx, taskID)
	if err != nil {
		return err
	}
	if err := current.Transition(next, now); err != nil {
		return err
	}
	destination := current.OriginDeviceID
	if wireType == "task.cancel.request" {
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
			attempt.EndedAt = timestampPtr(now)
			if attempt.SessionID != nil {
				session, err := repos.Sessions.Get(ctx, *attempt.SessionID)
				if err != nil {
					return err
				}
				session.Status = string(next)
				session.LastEventAt = now.UTC()
				session.EndedAt = timestampPtr(now)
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

func newTaskEvent(t *task.Task, eventType, actorType, actorID string, payload json.RawMessage, now time.Time) *event.Event {
	return event.New(t.ID, t.TraceID, t.Revision, eventType, actorType, actorID, payload, now)
}

func newTaskWire(peerHubID identity.HubID, messageType string, t *task.Task, bundle contextbundle.Bundle, now time.Time) (wire.Message, error) {
	payload, err := json.Marshal(wire.TaskStatePayload{Task: t, Context: &bundle})
	if err != nil {
		return wire.Message{}, err
	}
	return wire.NewOutbound(peerHubID, messageType, string(t.ID), t.Revision, payload, now), nil
}

func newTaskWireForHub(ctx context.Context, repos Repositories, hubID identity.HubID, t *task.Task, messageType string, record *event.Event, now time.Time) (wire.Message, error) {
	state := wire.TaskStatePayload{Task: t, Event: record}
	if t.CurrentAttemptID != nil {
		attempt, err := repos.Attempts.Get(ctx, *t.CurrentAttemptID)
		if err != nil {
			return wire.Message{}, err
		}
		state.Attempt = attempt
	}
	payload, err := json.Marshal(state)
	if err != nil {
		return wire.Message{}, err
	}
	return wire.NewOutbound(hubID, messageType, string(t.ID), t.Revision, payload, now), nil
}

func timestampPtr(value time.Time) *time.Time {
	value = value.UTC()
	return &value
}
