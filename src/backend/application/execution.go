package application

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/relaya/relaya/src/backend/domain/agent"
	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/domain/result"
)

type ExecutionJob struct {
	TaskID       identity.TaskID
	AttemptID    identity.AttemptID
	AgentID      identity.AgentID
	AgentType    string
	Command      string
	WorkingDir   string
	Prompt       string
	ResumePrompt string
	Timeout      time.Duration
	Session      *agent.Session
}

type ExecutionRepository interface {
	LoadExecution(context.Context, DispatchRequest) (ExecutionJob, error)
	ListPendingExecutions(context.Context) ([]DispatchRequest, error)
}

type ProviderEventType string

const (
	ProviderSessionStarted ProviderEventType = "session_started"
	ProviderProgress       ProviderEventType = "progress"
	ProviderWaitingInput   ProviderEventType = "waiting_input"
	ProviderCompleted      ProviderEventType = "completed"
	ProviderFailed         ProviderEventType = "failed"
)

type ProviderSessionHandle struct {
	ProviderSessionID string
	PID               int
}

type ProviderEvent struct {
	Type              ProviderEventType
	ProviderSessionID string
	Message           string
	Code              string
	Result            result.Bundle
	OccurredAt        time.Time
}

// ProviderAdapter owns the provider process and exposes its native session as
// a normalized stream. Resume must use the exact persisted provider session ID
// and must never fall back to "most recent" semantics.
type ProviderAdapter interface {
	Start(context.Context, ExecutionJob, identity.SessionID) (ProviderSessionHandle, <-chan ProviderEvent, error)
	Resume(context.Context, ExecutionJob, agent.Session) (ProviderSessionHandle, <-chan ProviderEvent, error)
	Cancel(context.Context, agent.Session) error
}

// AgentRunner is retained as a compatibility boundary for simple test or
// third-party runners. Production adapters should implement ProviderAdapter.
type AgentRunner interface {
	Run(context.Context, ExecutionJob) (result.Bundle, error)
}

type ExecutionCoordinator struct {
	tasks    *TaskService
	loader   ExecutionRepository
	provider ProviderAdapter
}

func NewExecutionCoordinator(tasks *TaskService, loader ExecutionRepository, runner any) *ExecutionCoordinator {
	var provider ProviderAdapter
	switch value := runner.(type) {
	case ProviderAdapter:
		provider = value
	case AgentRunner:
		provider = legacyRunnerAdapter{runner: value}
	}
	return &ExecutionCoordinator{tasks: tasks, loader: loader, provider: provider}
}

func (c *ExecutionCoordinator) Execute(ctx context.Context, request DispatchRequest) {
	if c.tasks == nil || c.loader == nil || c.provider == nil {
		return
	}
	job, err := c.loader.LoadExecution(ctx, request)
	if err != nil {
		return
	}
	actorID := string(request.AgentID)
	session := job.Session
	var handle ProviderSessionHandle
	var events <-chan ProviderEvent
	if session == nil {
		session, err = c.tasks.BeginExecutionSession(ctx, request.TaskID, request.AttemptID, request.AgentID, job.WorkingDir, actorID)
		if err != nil {
			return
		}
		job.Session = session
		handle, events, err = c.provider.Start(ctx, job, session.ID)
	} else {
		if session.ProviderSessionID == "" {
			_ = c.tasks.Fail(ctx, FailTaskCommand{TaskID: request.TaskID, Code: "SESSION_NOT_RESUMABLE", Message: ErrSessionNotResumable.Error(), ActorID: actorID})
			return
		}
		handle, events, err = c.provider.Resume(ctx, job, *session)
	}
	if err != nil {
		_ = c.tasks.Fail(ctx, FailTaskCommand{TaskID: request.TaskID, Code: "AGENT_START_FAILED", Message: err.Error(), ActorID: actorID})
		return
	}
	if err := c.tasks.RecordSessionProcess(ctx, request.TaskID, request.AttemptID, session.ID, handle.ProviderSessionID, handle.PID); err != nil {
		_ = c.provider.Cancel(context.WithoutCancel(ctx), *session)
		_ = c.tasks.Fail(ctx, FailTaskCommand{TaskID: request.TaskID, Code: "SESSION_BIND_FAILED", Message: err.Error(), ActorID: actorID})
		return
	}
	running := false
	boundProviderSessionID := handle.ProviderSessionID
	if handle.ProviderSessionID != "" {
		if err := c.tasks.MarkSessionRunning(ctx, request.TaskID, request.AttemptID, session.ID, handle.ProviderSessionID, handle.PID, actorID); err != nil {
			_ = c.provider.Cancel(context.WithoutCancel(ctx), *session)
			_ = c.tasks.Fail(ctx, FailTaskCommand{TaskID: request.TaskID, Code: "SESSION_START_FAILED", Message: err.Error(), ActorID: actorID})
			return
		}
		running = true
	}

	ensureRunning := func(event ProviderEvent) error {
		if running {
			if event.ProviderSessionID != "" && boundProviderSessionID != "" && event.ProviderSessionID != boundProviderSessionID {
				return ErrSessionMismatch
			}
			return c.tasks.TouchSession(ctx, session.ID)
		}
		providerSessionID := event.ProviderSessionID
		if providerSessionID == "" {
			providerSessionID = handle.ProviderSessionID
		}
		if providerSessionID == "" {
			return ErrSessionMismatch
		}
		if err := c.tasks.MarkSessionRunning(ctx, request.TaskID, request.AttemptID, session.ID, providerSessionID, handle.PID, actorID); err != nil {
			return err
		}
		running = true
		boundProviderSessionID = providerSessionID
		return nil
	}

	for event := range events {
		switch event.Type {
		case ProviderSessionStarted, ProviderProgress:
			if err := ensureRunning(event); err != nil {
				_ = c.provider.Cancel(context.WithoutCancel(ctx), *session)
				_ = c.tasks.Fail(ctx, FailTaskCommand{TaskID: request.TaskID, Code: "SESSION_EVENT_FAILED", Message: err.Error(), ActorID: actorID})
				return
			}
		case ProviderWaitingInput:
			if err := ensureRunning(event); err != nil {
				_ = c.tasks.Fail(ctx, FailTaskCommand{TaskID: request.TaskID, Code: "SESSION_EVENT_FAILED", Message: err.Error(), ActorID: actorID})
				return
			}
			if err := c.tasks.MarkSessionWaitingInput(ctx, request.TaskID, request.AttemptID, session.ID, actorID); err != nil {
				_ = c.tasks.Fail(ctx, FailTaskCommand{TaskID: request.TaskID, Code: "SESSION_EVENT_FAILED", Message: err.Error(), ActorID: actorID})
				return
			}
			running = false
		case ProviderCompleted:
			if err := ensureRunning(event); err != nil {
				_ = c.tasks.Fail(ctx, FailTaskCommand{TaskID: request.TaskID, Code: "SESSION_EVENT_FAILED", Message: err.Error(), ActorID: actorID})
				return
			}
			if err := c.tasks.Complete(ctx, CompleteTaskCommand{TaskID: request.TaskID, Result: event.Result, ActorID: actorID}); err != nil {
				_ = c.tasks.Fail(ctx, FailTaskCommand{TaskID: request.TaskID, Code: "RESULT_PERSIST_FAILED", Message: err.Error(), ActorID: actorID})
			}
			return
		case ProviderFailed:
			code := event.Code
			if code == "" {
				code = "PROVIDER_FAILED"
			}
			_ = c.tasks.Fail(ctx, FailTaskCommand{TaskID: request.TaskID, Code: code, Message: event.Message, ActorID: actorID})
			return
		}
	}
	if ctx.Err() == nil {
		_ = c.tasks.Fail(ctx, FailTaskCommand{TaskID: request.TaskID, Code: "PROVIDER_STREAM_CLOSED", Message: "provider event stream closed without a terminal event", ActorID: actorID})
	}
}

type legacyRunnerAdapter struct{ runner AgentRunner }

func (a legacyRunnerAdapter) Start(ctx context.Context, job ExecutionJob, sessionID identity.SessionID) (ProviderSessionHandle, <-chan ProviderEvent, error) {
	return a.run(ctx, job, string(sessionID))
}

func (a legacyRunnerAdapter) Resume(ctx context.Context, job ExecutionJob, session agent.Session) (ProviderSessionHandle, <-chan ProviderEvent, error) {
	return a.run(ctx, job, session.ProviderSessionID)
}

func (a legacyRunnerAdapter) Cancel(context.Context, agent.Session) error { return nil }

func (a legacyRunnerAdapter) run(ctx context.Context, job ExecutionJob, providerSessionID string) (ProviderSessionHandle, <-chan ProviderEvent, error) {
	events := make(chan ProviderEvent, 2)
	go func() {
		defer close(events)
		events <- ProviderEvent{Type: ProviderSessionStarted, ProviderSessionID: providerSessionID, OccurredAt: time.Now().UTC()}
		bundle, err := a.runner.Run(ctx, job)
		if err != nil {
			events <- ProviderEvent{Type: ProviderFailed, ProviderSessionID: providerSessionID, Code: "PROVIDER_FAILED", Message: err.Error(), OccurredAt: time.Now().UTC()}
			return
		}
		events <- ProviderEvent{Type: ProviderCompleted, ProviderSessionID: providerSessionID, Result: bundle, OccurredAt: time.Now().UTC()}
	}()
	return ProviderSessionHandle{ProviderSessionID: providerSessionID}, events, nil
}

// ExecutionQueue is an in-process wake-up queue backed by durable attempts and
// provider sessions. Startup re-enqueues accepted work and resumable
// starting/running sessions.
type ExecutionQueue struct {
	coordinator *ExecutionCoordinator
	repository  ExecutionRepository
	queue       chan DispatchRequest
	mu          sync.RWMutex
	closed      bool
}

func NewExecutionQueue(coordinator *ExecutionCoordinator, repository ExecutionRepository, capacity int) *ExecutionQueue {
	if capacity < 1 {
		capacity = 64
	}
	return &ExecutionQueue{coordinator: coordinator, repository: repository, queue: make(chan DispatchRequest, capacity)}
}

func (q *ExecutionQueue) Enqueue(ctx context.Context, request DispatchRequest) error {
	q.mu.RLock()
	closed := q.closed
	q.mu.RUnlock()
	if closed {
		return errors.New("execution queue is closed")
	}
	select {
	case q.queue <- request:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (q *ExecutionQueue) Run(ctx context.Context, workers int) error {
	if q.coordinator == nil || q.repository == nil {
		return errors.New("execution coordinator and repository are required")
	}
	if workers < 1 {
		workers = 1
	}
	pending, err := q.repository.ListPendingExecutions(ctx)
	if err != nil {
		return fmt.Errorf("recover executions: %w", err)
	}
	go func() {
		for _, request := range pending {
			_ = q.Enqueue(ctx, request)
		}
	}()

	var group sync.WaitGroup
	for range workers {
		group.Add(1)
		go func() {
			defer group.Done()
			for {
				select {
				case <-ctx.Done():
					return
				case request := <-q.queue:
					q.coordinator.Execute(ctx, request)
				}
			}
		}()
	}
	<-ctx.Done()
	q.mu.Lock()
	q.closed = true
	q.mu.Unlock()
	group.Wait()
	return ctx.Err()
}

var _ AttemptDispatcher = (*ExecutionQueue)(nil)
