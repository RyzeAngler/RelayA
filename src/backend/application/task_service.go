package application

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/relaya/relaya/src/backend/domain/agent"
	"github.com/relaya/relaya/src/backend/domain/artifact"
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

// RetryTaskCommand describes a new attempt after a failed attempt.
type RetryTaskCommand struct {
	TaskID  identity.TaskID
	AgentID *identity.AgentID
	Mode    task.AssignmentMode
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
}

// Get returns one task projection without mutating it.
func (s *TaskService) Get(ctx context.Context, taskID identity.TaskID) (*task.Task, error) {
	return s.tx.Repositories().Tasks.Get(ctx, taskID)
}

// NewTaskService constructs the task application service.
func NewTaskService(tx TransactionManager, routes RouteResolver, clock Clock, events EventBus, canceller ExecutionCanceller) (*TaskService, error) {
	if tx == nil || routes == nil || canceller == nil {
		return nil, errors.New("task service dependencies are required")
	}
	if clock == nil {
		clock = SystemClock{}
	}
	return &TaskService{tx: tx, routes: routes, clock: clock, events: events, canceller: canceller}, nil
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

func bindTaskContextArtifacts(ctx context.Context, repos Repositories, taskID identity.TaskID, ownerPersonID identity.PersonID, items []contextbundle.Item, now time.Time) error {
	seen := make(map[identity.ArtifactID]struct{})
	for _, item := range items {
		if item.ArtifactID == nil {
			continue
		}
		if item.Kind != contextbundle.KindArtifact {
			return fmt.Errorf("context item %q has an artifact id but is not an artifact", item.Title)
		}
		if _, exists := seen[*item.ArtifactID]; exists {
			continue
		}
		seen[*item.ArtifactID] = struct{}{}
		value, err := repos.Artifacts.Get(ctx, *item.ArtifactID)
		if errors.Is(err, ErrNotFound) {
			return fmt.Errorf("context artifact %s is not registered: %w", *item.ArtifactID, ErrNotFound)
		}
		if err != nil {
			return fmt.Errorf("load context artifact %s: %w", *item.ArtifactID, err)
		}
		if value.OwnerPersonID != ownerPersonID || value.Status != artifact.StatusReady {
			return fmt.Errorf("context artifact %s is not owned by the task origin or ready", value.ID)
		}
		if value.TaskID != nil {
			return fmt.Errorf("context artifact %s is already bound to task %s", value.ID, *value.TaskID)
		}
		value.TaskID = taskIDPtr(taskID)
		value.UpdatedAt = now.UTC()
		if err := repos.Artifacts.Update(ctx, value); err != nil {
			return fmt.Errorf("bind context artifact %s to task %s: %w", value.ID, taskID, err)
		}
	}
	return nil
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

// Start creates a receiver-local execution attempt for an accepted task. The
// selected project directory is never included in the task wire snapshot.
func (s *TaskService) Start(ctx context.Context, cmd StartTaskCommand) (*task.Task, error) {
	if cmd.AgentID == "" {
		return nil, fmt.Errorf("execution agent is required: %w", ErrInvalidArgument)
	}
	workingDir, err := validateLocalWorkingDirectory(cmd.LocalWorkingDir)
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
		eventRecord := newTaskEvent(current, "task.starting", "agent", string(cmd.AgentID), nil, now)
		wireRecord, err := newTaskWireForHub(ctx, repos, hubID, current, "task.start", eventRecord, now)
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
	return started, nil
}

// Reject marks a pending task rejected and sends the lifecycle event to its origin.
func (s *TaskService) Reject(ctx context.Context, cmd RejectTaskCommand) error {
	if cmd.ExpectedRevision == 0 {
		return ErrRevisionConflict
	}
	return s.mutateTerminal(ctx, cmd.TaskID, task.StatusRejected, "task.reject", cmd.ActorID, cmd.ExpectedRevision)
}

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
			if message.Direction != "outbound" || message.Type != "task.create" || message.Status == wire.StatusAcknowledged || message.Status == wire.StatusFailed {
				continue
			}
			if err := repos.Wire.MarkRetry(ctx, message.ID, message.Attempts, nil, wire.StatusFailed); err != nil {
				return err
			}
		}
		if err := repos.Tasks.Update(ctx, current); err != nil {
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
		requestedAt := now.UTC()
		current.CancelRequestedAt = &requestedAt
		record = newTaskEvent(current, "task.cancel.requested", "person", actorID, nil, now)
		wireRecord, err := newTaskWireForHub(ctx, repos, hubID, current, "task.cancel.request", record, now)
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
	if err := s.mutateTerminal(ctx, current.ID, task.StatusCancelled, "task.cancelled", string(envelope.FromHubID), 0); err != nil {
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
		} else if existing.Direction != "inbound" {
			return fmt.Errorf("wire message %s already belongs to outbound delivery", envelope.ID)
		}
		return repos.Wire.SaveInboundAck(ctx, envelope.ID, acknowledgement)
	})
}

// BeginExecutionSession atomically creates the durable provider session and
// binds it to a starting attempt. The row is committed before a child process
// is launched, so a crash cannot leave an untracked Codex or Claude execution.
func (s *TaskService) BeginExecutionSession(ctx context.Context, taskID identity.TaskID, attemptID identity.AttemptID, agentID identity.AgentID, cwd string) (*agent.Session, error) {
	now := s.clock.Now()
	var session *agent.Session
	if err := s.tx.WithinTx(ctx, func(repos Repositories) error {
		current, err := repos.Tasks.Get(ctx, taskID)
		if err != nil {
			return err
		}
		if current.Status != task.StatusStarting || current.CurrentAttemptID == nil || *current.CurrentAttemptID != attemptID {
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
		if err := repos.Sessions.Insert(ctx, session); err != nil {
			return err
		}
		if err := repos.Attempts.Update(ctx, attempt); err != nil {
			return err
		}
		return nil
	}); err != nil {
		return nil, err
	}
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
	if current.Status == task.StatusCancelled {
		return nil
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

// Complete stores the result bundle and marks the current attempt completed.
func (s *TaskService) Complete(ctx context.Context, cmd CompleteTaskCommand) error {
	return s.mutateExecutionState(ctx, cmd.TaskID, task.StatusCompleted, "task.completed", "task.result", cmd.ActorID, &cmd.Result, cmd.Artifacts)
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
		payload, err := json.Marshal(map[string]string{"code": cmd.Code, "message": cmd.Message})
		if err != nil {
			return fmt.Errorf("encode task failure event: %w", err)
		}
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

func (s *TaskService) mutateExecutionState(ctx context.Context, taskID identity.TaskID, next task.Status, eventType, wireType, actorID string, resultBundle *result.Bundle, resultArtifacts []artifact.Artifact) error {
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
				session.EndedAt = timestampPtr(now)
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

func persistResultArtifacts(ctx context.Context, repos Repositories, current *task.Task, bundle result.Bundle, values []artifact.Artifact) error {
	declared := make(map[identity.ArtifactID]struct{}, len(values))
	for index := range values {
		value := values[index]
		if value.ID == "" || value.OwnerPersonID != current.TargetPersonID || value.TaskID == nil || *value.TaskID != current.ID || value.Status != artifact.StatusReady {
			return fmt.Errorf("result artifact %q has invalid ownership or state", value.ID)
		}
		if value.Path == "" || !filepath.IsAbs(value.Path) || value.SizeBytes < 0 || len(value.SHA256) != 64 || value.Name == "" || value.MIMEType == "" {
			return fmt.Errorf("result artifact %q has invalid metadata", value.ID)
		}
		if _, err := hex.DecodeString(value.SHA256); err != nil {
			return fmt.Errorf("result artifact %q has invalid sha-256: %w", value.ID, err)
		}
		if _, exists := declared[value.ID]; exists {
			return fmt.Errorf("result artifact %q is declared more than once", value.ID)
		}
		declared[value.ID] = struct{}{}
		if err := repos.Artifacts.Insert(ctx, &value); err != nil {
			return fmt.Errorf("persist result artifact %s: %w", value.ID, err)
		}
	}
	for _, item := range bundle.Items {
		if item.ArtifactID == nil && item.Kind == result.KindArtifact {
			return fmt.Errorf("result item %s is an artifact without an artifact id", item.ID)
		}
		if item.ArtifactID == nil {
			continue
		}
		if *item.ArtifactID == "" {
			return fmt.Errorf("result item %s has an empty artifact id", item.ID)
		}
		if item.Kind != result.KindArtifact {
			return fmt.Errorf("result item %s references an artifact without artifact kind", item.ID)
		}
		if _, exists := declared[*item.ArtifactID]; !exists {
			return fmt.Errorf("result item %s references an unregistered artifact %s", item.ID, *item.ArtifactID)
		}
	}
	if len(declared) != countResultArtifacts(bundle.Items) {
		return errors.New("result contains an artifact that is not referenced by an item")
	}
	return nil
}

func countResultArtifacts(items []result.Item) int {
	count := 0
	seen := make(map[identity.ArtifactID]struct{})
	for _, item := range items {
		if item.ArtifactID == nil {
			continue
		}
		if _, exists := seen[*item.ArtifactID]; exists {
			continue
		}
		seen[*item.ArtifactID] = struct{}{}
		count++
	}
	return count
}

func (s *TaskService) mutateTerminal(ctx context.Context, taskID identity.TaskID, next task.Status, wireType, actorID string, expectedRevision uint64) error {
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
	sanitizedBundle, err := sanitizeWireContext(bundle)
	if err != nil {
		return wire.Message{}, err
	}
	payload, err := json.Marshal(wire.TaskStatePayload{Task: t, Context: &sanitizedBundle})
	if err != nil {
		return wire.Message{}, err
	}
	return wire.NewOutbound(peerHubID, messageType, string(t.ID), t.Revision, payload, now), nil
}

func sanitizeWireContext(bundle contextbundle.Bundle) (contextbundle.Bundle, error) {
	sanitized := bundle
	sanitized.Items = append([]contextbundle.Item(nil), bundle.Items...)
	for index := range sanitized.Items {
		item := &sanitized.Items[index]
		if item.ArtifactID != nil && item.Kind != contextbundle.KindArtifact {
			return contextbundle.Bundle{}, fmt.Errorf("context item %q has an artifact id but is not an artifact", item.Title)
		}
		if item.Kind != contextbundle.KindArtifact {
			continue
		}
		if item.ArtifactID == nil {
			return contextbundle.Bundle{}, fmt.Errorf("artifact context item %q must reference a registered artifact", item.Title)
		}
		// Artifact content is transferred through the file protocol. Never put
		// the originating machine's URI, text annotation, or path-shaped
		// metadata on the Hub wire.
		item.Text = ""
		item.URI = ""
		var metadata struct {
			FileID       string `json:"file_id,omitempty"`
			Name         string `json:"name,omitempty"`
			MIMEType     string `json:"mime_type,omitempty"`
			SizeBytes    int64  `json:"size_bytes,omitempty"`
			SHA256       string `json:"sha256,omitempty"`
			Availability string `json:"availability,omitempty"`
		}
		if len(item.MetadataJSON) > 0 {
			if err := json.Unmarshal(item.MetadataJSON, &metadata); err != nil {
				return contextbundle.Bundle{}, fmt.Errorf("artifact context item %q has invalid metadata: %w", item.Title, err)
			}
		}
		metadata.FileID = string(*item.ArtifactID)
		encoded, err := json.Marshal(metadata)
		if err != nil {
			return contextbundle.Bundle{}, err
		}
		item.MetadataJSON = encoded
	}
	return sanitized, nil
}

func newTaskWireForHub(ctx context.Context, repos Repositories, hubID identity.HubID, t *task.Task, messageType string, record *event.Event, now time.Time) (wire.Message, error) {
	state := wire.TaskStatePayload{Task: t, Event: record}
	if t.CurrentAttemptID != nil {
		attempt, err := repos.Attempts.Get(ctx, *t.CurrentAttemptID)
		if err != nil {
			return wire.Message{}, fmt.Errorf("load attempt %s for task %s wire message: %w", *t.CurrentAttemptID, t.ID, err)
		}
		wireAttempt := *attempt
		wireAttempt.LocalWorkingDir = ""
		state.Attempt = &wireAttempt
		if attempt.SessionID != nil {
			session, sessionErr := repos.Sessions.Get(ctx, *attempt.SessionID)
			if sessionErr != nil {
				return wire.Message{}, fmt.Errorf("load session %s for task %s wire message: %w", *attempt.SessionID, t.ID, sessionErr)
			}
			wireSession := *session
			wireSession.CWD = ""
			wireSession.PID = 0
			state.Session = &wireSession
		}
	}
	if t.ResultBundleID != nil {
		bundle, err := repos.Results.Get(ctx, *t.ResultBundleID)
		if err != nil {
			return wire.Message{}, fmt.Errorf("load result %s for task %s wire message: %w", *t.ResultBundleID, t.ID, err)
		}
		state.Result = &bundle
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
