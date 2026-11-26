package application

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/relaya/relaya/src/backend/domain/agent"
	"github.com/relaya/relaya/src/backend/domain/contextbundle"
	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/domain/result"
	"github.com/relaya/relaya/src/backend/domain/task"
)

type ExecutionJob struct {
	TaskID     identity.TaskID
	AttemptID  identity.AttemptID
	AgentID    identity.AgentID
	Provider   agent.Provider
	Command    string
	WorkingDir string
	// ResultDirectory is created by RelayA for this attempt. Providers may
	// write result files only below this directory and must create the result
	// manifest there before emitting their terminal event.
	ResultDirectory string
	Title           string
	Description     string
	ExpectedOutput  string
	Context         contextbundle.Bundle
	ArtifactPaths   map[identity.ArtifactID]string
	Prompt          string
	Timeout         time.Duration
	Session         *agent.Session
}

type ExecutionRepository interface {
	LoadExecution(context.Context, DispatchRequest) (ExecutionJob, error)
	ListPendingExecutions(context.Context) ([]DispatchRequest, error)
	ClaimExecution(context.Context, DispatchRequest, string, time.Time, time.Duration) (bool, error)
	RenewExecution(context.Context, identity.AttemptID, string, time.Time) error
	ReleaseExecution(context.Context, identity.AttemptID, string) error
}

type ProviderEventType string

const (
	ProviderSessionStarted ProviderEventType = "session_started"
	ProviderProgress       ProviderEventType = "progress"
	ProviderCompleted      ProviderEventType = "completed"
	ProviderFailed         ProviderEventType = "failed"
	ProviderCancelled      ProviderEventType = "cancelled"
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

// ResultOutputCollector owns the controlled result filesystem contract for a
// Provider execution. It is defined at the consumer boundary so execution can
// be tested without depending on a concrete collector implementation.
type ResultOutputCollector interface {
	StagingDirectory(context.Context, identity.AttemptID) (string, error)
	Collect(context.Context, identity.TaskID, identity.AttemptID, result.Bundle) (CollectedResult, error)
}

// ExecutionSupervisor is the single owner of active provider sessions. It
// keeps the persisted RelayA session identity paired with the live provider
// process so cancellation can never degrade to a database-only state change.
type ExecutionSupervisor struct {
	provider ProviderAdapter
	mu       sync.RWMutex
	active   map[identity.SessionID]agent.Session
}

func NewExecutionSupervisor(provider ProviderAdapter) (*ExecutionSupervisor, error) {
	if provider == nil {
		return nil, errors.New("execution supervisor provider is required")
	}
	return &ExecutionSupervisor{provider: provider, active: make(map[identity.SessionID]agent.Session)}, nil
}

func (s *ExecutionSupervisor) Register(session agent.Session) {
	s.mu.Lock()
	s.active[session.ID] = session
	s.mu.Unlock()
}

func (s *ExecutionSupervisor) Update(session agent.Session) {
	s.mu.Lock()
	if _, ok := s.active[session.ID]; ok {
		s.active[session.ID] = session
	}
	s.mu.Unlock()
}

func (s *ExecutionSupervisor) Unregister(sessionID identity.SessionID) {
	s.mu.Lock()
	delete(s.active, sessionID)
	s.mu.Unlock()
}

func (s *ExecutionSupervisor) Start(ctx context.Context, job ExecutionJob, sessionID identity.SessionID) (ProviderSessionHandle, <-chan ProviderEvent, error) {
	return s.provider.Start(ctx, job, sessionID)
}

func (s *ExecutionSupervisor) Resume(ctx context.Context, job ExecutionJob, session agent.Session) (ProviderSessionHandle, <-chan ProviderEvent, error) {
	return s.provider.Resume(ctx, job, session)
}

func (s *ExecutionSupervisor) Cancel(ctx context.Context, session agent.Session) error {
	s.mu.RLock()
	active, ok := s.active[session.ID]
	s.mu.RUnlock()
	if ok {
		session = active
	}
	if err := s.provider.Cancel(ctx, session); err != nil {
		return err
	}
	s.Unregister(session.ID)
	return nil
}

type ExecutionCoordinator struct {
	tasks      ExecutionTaskCommands
	loader     ExecutionRepository
	supervisor ExecutionSupervisorPort
	results    ResultOutputCollector
	dirs       DirectoryValidator
}

func (c *ExecutionCoordinator) failTask(ctx context.Context, request DispatchRequest, code, message, actorID string) error {
	return c.tasks.Fail(context.WithoutCancel(ctx), FailTaskCommand{TaskID: request.TaskID, Code: code, Message: message, ActorID: actorID})
}

func NewExecutionCoordinator(tasks ExecutionTaskCommands, loader ExecutionRepository, supervisor ExecutionSupervisorPort, results ResultOutputCollector, dirs DirectoryValidator) (*ExecutionCoordinator, error) {
	if tasks == nil || loader == nil || supervisor == nil || results == nil || dirs == nil {
		return nil, errors.New("execution coordinator dependencies are required")
	}
	return &ExecutionCoordinator{tasks: tasks, loader: loader, supervisor: supervisor, results: results, dirs: dirs}, nil
}

func (c *ExecutionCoordinator) Execute(ctx context.Context, request DispatchRequest) error {
	job, err := c.loader.LoadExecution(ctx, request)
	if err != nil {
		if errors.Is(err, ErrExecutionNotRunnable) {
			return nil
		}
		code := "EXECUTION_LOAD_FAILED"
		if errors.Is(err, ErrLocalStateLost) {
			code = task.RecoveryLocalStateLostCode
		}
		failErr := c.failTask(ctx, request, code, err.Error(), string(request.AgentID))
		if failErr != nil {
			return errors.Join(err, failErr)
		}
		return err
	}
	if strings.TrimSpace(job.WorkingDir) == "" {
		lostErr := fmt.Errorf("agent %s has no local working directory: %w", request.AgentID, ErrLocalStateLost)
		if failErr := c.failTask(ctx, request, task.RecoveryLocalStateLostCode, lostErr.Error(), string(request.AgentID)); failErr != nil {
			return errors.Join(lostErr, failErr)
		}
		return lostErr
	}
	workingDir, dirErr := c.dirs.ValidateReadableDir(job.WorkingDir)
	if dirErr != nil {
		lostErr := fmt.Errorf("execution working directory is unavailable: %s: %w", job.WorkingDir, ErrLocalStateLost)
		if failErr := c.failTask(ctx, request, task.RecoveryLocalStateLostCode, lostErr.Error(), string(request.AgentID)); failErr != nil {
			return errors.Join(lostErr, failErr)
		}
		return lostErr
	}
	job.WorkingDir = workingDir
	if strings.TrimSpace(job.Prompt) == "" {
		job.Prompt = BuildExecutionPrompt(job.Title, job.Description, job.ExpectedOutput, job.Context, job.ArtifactPaths)
	}
	if strings.TrimSpace(job.Prompt) == "" {
		promptErr := fmt.Errorf("task %s has no executable prompt", job.TaskID)
		if failErr := c.failTask(ctx, request, "EXECUTION_LOAD_FAILED", promptErr.Error(), string(request.AgentID)); failErr != nil {
			return errors.Join(promptErr, failErr)
		}
		return promptErr
	}
	resultDirectory, err := c.results.StagingDirectory(ctx, request.AttemptID)
	if err != nil {
		if failErr := c.failTask(ctx, request, "RESULT_STAGING_FAILED", err.Error(), string(request.AgentID)); failErr != nil {
			return errors.Join(err, failErr)
		}
		return err
	}
	job.ResultDirectory = resultDirectory
	job.Prompt = AppendPromptContract(job.Prompt, resultDirectory)
	actorID := string(request.AgentID)
	session := job.Session
	var handle ProviderSessionHandle
	var events <-chan ProviderEvent
	if session == nil {
		session, err = c.tasks.BeginExecutionSession(ctx, request.TaskID, request.AttemptID, request.AgentID, job.WorkingDir)
		if err != nil {
			return err
		}
		job.Session = session
		c.supervisor.Register(*session)
		handle, events, err = c.supervisor.Start(ctx, job, session.ID)
	} else {
		if session.ProviderSessionID == "" {
			if failErr := c.failTask(ctx, request, "SESSION_NOT_RESUMABLE", ErrSessionNotResumable.Error(), actorID); failErr != nil {
				return errors.Join(ErrSessionNotResumable, failErr)
			}
			return ErrSessionNotResumable
		}
		c.supervisor.Register(*session)
		handle, events, err = c.supervisor.Resume(ctx, job, *session)
	}
	defer c.supervisor.Unregister(session.ID)
	if err != nil {
		if failErr := c.failTask(ctx, request, "AGENT_START_FAILED", err.Error(), actorID); failErr != nil {
			return errors.Join(err, failErr)
		}
		return err
	}
	if err := c.tasks.RecordSessionProcess(ctx, request.TaskID, request.AttemptID, session.ID, handle.ProviderSessionID, handle.PID); err != nil {
		cancelErr := c.supervisor.Cancel(context.WithoutCancel(ctx), *session)
		failErr := c.failTask(ctx, request, "SESSION_BIND_FAILED", err.Error(), actorID)
		return errors.Join(err, cancelErr, failErr)
	}
	session.ProviderSessionID = handle.ProviderSessionID
	session.PID = handle.PID
	c.supervisor.Update(*session)
	running := false
	boundProviderSessionID := handle.ProviderSessionID
	if handle.ProviderSessionID != "" {
		if err := c.tasks.MarkSessionRunning(ctx, request.TaskID, request.AttemptID, session.ID, handle.ProviderSessionID, handle.PID, actorID); err != nil {
			cancelErr := c.supervisor.Cancel(context.WithoutCancel(ctx), *session)
			failErr := c.failTask(ctx, request, "SESSION_START_FAILED", err.Error(), actorID)
			return errors.Join(err, cancelErr, failErr)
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
				cancelErr := c.supervisor.Cancel(context.WithoutCancel(ctx), *session)
				failErr := c.failTask(ctx, request, "SESSION_EVENT_FAILED", err.Error(), actorID)
				return errors.Join(err, cancelErr, failErr)
			}
		case ProviderCompleted:
			if err := ensureRunning(event); err != nil {
				if failErr := c.failTask(ctx, request, "SESSION_EVENT_FAILED", err.Error(), actorID); failErr != nil {
					return errors.Join(err, failErr)
				}
				return err
			}
			collected, collectErr := c.results.Collect(ctx, request.TaskID, request.AttemptID, event.Result)
			if collectErr != nil {
				if failErr := c.failTask(ctx, request, "RESULT_COLLECTION_FAILED", collectErr.Error(), actorID); failErr != nil {
					return errors.Join(collectErr, failErr)
				}
				return collectErr
			}
			if err := c.tasks.Complete(ctx, CompleteTaskCommand{TaskID: request.TaskID, Result: collected.Bundle, Artifacts: collected.Artifacts, ActorID: actorID}); err != nil {
				if failErr := c.failTask(ctx, request, "RESULT_PERSIST_FAILED", err.Error(), actorID); failErr != nil {
					return errors.Join(err, failErr)
				}
				return err
			}
			return nil
		case ProviderFailed:
			code := event.Code
			if code == "" {
				code = "PROVIDER_FAILED"
			}
			message := strings.TrimSpace(event.Message)
			if message == "" {
				message = code
			}
			if err := c.failTask(ctx, request, code, message, actorID); err != nil {
				return errors.Join(errors.New(message), err)
			}
			if current, getErr := c.tasks.Get(ctx, request.TaskID); getErr == nil && current.Status == task.StatusCancelled {
				return nil
			}
			return errors.New(message)
		case ProviderCancelled:
			return nil
		}
	}
	if ctx.Err() == nil {
		if current, getErr := c.tasks.Get(ctx, request.TaskID); getErr == nil && current.Status == task.StatusCancelled {
			return nil
		}
		streamErr := errors.New("provider event stream closed without a terminal event")
		if failErr := c.failTask(ctx, request, "PROVIDER_STREAM_CLOSED", streamErr.Error(), actorID); failErr != nil {
			return errors.Join(streamErr, failErr)
		}
		return streamErr
	}
	return ctx.Err()
}

// ExecutionQueue is an in-process wake-up queue backed by durable attempts and
// provider sessions. Startup re-enqueues accepted work and resumable
// starting/running sessions.
type ExecutionQueue struct {
	coordinator ExecutionRunner
	repository  ExecutionRepository
	queue       chan DispatchRequest
	clock       Clock
	logger      *slog.Logger
	ownerID     string
	mu          sync.RWMutex
	closed      bool
}

func NewExecutionQueue(coordinator ExecutionRunner, repository ExecutionRepository, capacity int, clock Clock, logger *slog.Logger) (*ExecutionQueue, error) {
	if coordinator == nil || repository == nil {
		return nil, errors.New("execution coordinator and repository are required")
	}
	if capacity < 1 {
		capacity = 64
	}
	if clock == nil {
		clock = SystemClock{}
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &ExecutionQueue{coordinator: coordinator, repository: repository, queue: make(chan DispatchRequest, capacity), clock: clock, logger: logger, ownerID: string(identity.NewHubID())}, nil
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
			if err := q.Enqueue(ctx, request); err != nil {
				q.logger.Error("recover execution enqueue failed", "task_id", request.TaskID, "attempt_id", request.AttemptID, "error", err)
			}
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
					claimed, claimErr := q.repository.ClaimExecution(ctx, request, q.ownerID, q.clock.Now().UTC(), executionLeaseTTL)
					if claimErr != nil {
						if ctx.Err() == nil {
							q.logger.Error("execution lease claim failed", "task_id", request.TaskID, "attempt_id", request.AttemptID, "error", claimErr)
						}
						continue
					}
					if !claimed {
						q.retryClaim(ctx, request)
						continue
					}
					if err := q.executeClaimed(ctx, request); err != nil && ctx.Err() == nil {
						q.logger.Error("execution failed", "task_id", request.TaskID, "attempt_id", request.AttemptID, "agent_id", request.AgentID, "error", err)
					}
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

const (
	executionLeaseTTL             = 15 * time.Second
	executionLeaseHeartbeatPeriod = 5 * time.Second
	executionLeaseRetryPeriod     = time.Second
)

func (q *ExecutionQueue) retryClaim(ctx context.Context, request DispatchRequest) {
	timer := time.NewTimer(executionLeaseRetryPeriod)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
		if err := q.Enqueue(ctx, request); err != nil && ctx.Err() == nil {
			q.logger.Error("retry execution lease claim failed", "task_id", request.TaskID, "attempt_id", request.AttemptID, "error", err)
		}
	}
}

func (q *ExecutionQueue) executeClaimed(ctx context.Context, request DispatchRequest) error {
	leaseCtx, cancel := context.WithCancel(ctx)
	renewResult := make(chan error, 1)
	go q.renewLease(leaseCtx, cancel, request.AttemptID, renewResult)
	executionErr := q.coordinator.Execute(leaseCtx, request)
	cancel()
	renewErr := <-renewResult
	releaseErr := q.repository.ReleaseExecution(context.WithoutCancel(ctx), request.AttemptID, q.ownerID)
	return errors.Join(executionErr, renewErr, releaseErr)
}

func (q *ExecutionQueue) renewLease(ctx context.Context, cancel context.CancelFunc, attemptID identity.AttemptID, result chan<- error) {
	ticker := time.NewTicker(executionLeaseHeartbeatPeriod)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			result <- nil
			return
		case now := <-ticker.C:
			if err := q.repository.RenewExecution(ctx, attemptID, q.ownerID, now.UTC()); err != nil {
				cancel()
				result <- fmt.Errorf("renew execution lease: %w", err)
				return
			}
		}
	}
}

var _ AttemptDispatcher = (*ExecutionQueue)(nil)
