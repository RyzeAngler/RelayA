package application

import (
	"context"

	"github.com/suxuan/suxuan/src/backend/domain/agent"
	"github.com/suxuan/suxuan/src/backend/domain/event"
	"github.com/suxuan/suxuan/src/backend/domain/identity"
	"github.com/suxuan/suxuan/src/backend/domain/task"
	"github.com/suxuan/suxuan/src/backend/pkg/hubprotocol"
)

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
			attempt.StartedAt = new(now.UTC())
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
	return s.mutateSessionState(ctx, taskID, attemptID, sessionID, task.StatusRunning, "task.running", hubprotocol.MessageTaskStart, providerSessionID, pid, actorID)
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

func (s *TaskService) mutateSessionState(ctx context.Context, taskID identity.TaskID, attemptID identity.AttemptID, sessionID identity.SessionID, next task.Status, eventType string, wireType hubprotocol.MessageType, providerSessionID string, pid int, actorID string) error {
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
