package sqlite

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/relaya/relaya/src/backend/application"
	"github.com/relaya/relaya/src/backend/domain/agent"
	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/domain/task"
)

func (s *Store) LoadExecution(ctx context.Context, request application.DispatchRequest) (application.ExecutionJob, error) {
	taskValue, err := s.Repositories().Tasks.Get(ctx, request.TaskID)
	if err != nil {
		return application.ExecutionJob{}, err
	}
	if taskValue.CurrentAttemptID == nil || *taskValue.CurrentAttemptID != request.AttemptID || taskValue.AssignedAgentID == nil || *taskValue.AssignedAgentID != request.AgentID {
		return application.ExecutionJob{}, application.ErrExecutionNotRunnable
	}
	if taskValue.Status != task.StatusStarting && taskValue.Status != task.StatusRunning {
		return application.ExecutionJob{}, application.ErrExecutionNotRunnable
	}
	attempt, err := s.Repositories().Attempts.Get(ctx, request.AttemptID)
	if err != nil {
		return application.ExecutionJob{}, err
	}
	if attempt.TaskID != request.TaskID || attempt.AgentID == nil || *attempt.AgentID != request.AgentID {
		return application.ExecutionJob{}, fmt.Errorf("execution assignment mismatch")
	}
	var provider, command string
	if err := s.db.QueryRowContext(ctx, `SELECT provider, command FROM agents WHERE id=?`, string(request.AgentID)).Scan(&provider, &command); err != nil {
		return application.ExecutionJob{}, err
	}
	bundle, err := s.Repositories().Contexts.Get(ctx, taskValue.ContextBundleID)
	if err != nil {
		return application.ExecutionJob{}, err
	}
	artifactPaths := make(map[identity.ArtifactID]string)
	for _, item := range bundle.Items {
		if item.ArtifactID == nil {
			continue
		}
		artifactValue, artifactErr := s.Repositories().Artifacts.Get(ctx, *item.ArtifactID)
		if artifactErr != nil {
			return application.ExecutionJob{}, fmt.Errorf("load artifact %s for execution: %w", *item.ArtifactID, artifactErr)
		}
		artifactPaths[*item.ArtifactID] = artifactValue.Path
	}
	timeout := time.Duration(taskValue.Execution.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 30 * time.Minute
	}
	var sessionValue *agent.Session
	if attempt.SessionID != nil {
		sessionValue, err = s.Repositories().Sessions.Get(ctx, *attempt.SessionID)
		if err != nil {
			return application.ExecutionJob{}, err
		}
	}
	return application.ExecutionJob{
		TaskID:         request.TaskID,
		AttemptID:      request.AttemptID,
		AgentID:        request.AgentID,
		Provider:       agent.Provider(provider),
		Command:        command,
		WorkingDir:     strings.TrimSpace(attempt.LocalWorkingDir),
		Title:          taskValue.Title,
		Description:    taskValue.Description,
		ExpectedOutput: taskValue.ExpectedOutput,
		Context:        bundle,
		ArtifactPaths:  artifactPaths,
		Timeout:        timeout,
		Session:        sessionValue,
	}, nil
}

func (s *Store) ListPendingExecutions(ctx context.Context) ([]application.DispatchRequest, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT t.id, t.current_attempt_id, t.assigned_agent_id
		FROM tasks t JOIN task_attempts a ON a.id=t.current_attempt_id
		LEFT JOIN agent_sessions s ON s.id=a.session_id
		WHERE t.status IN ('starting','running')
		  AND t.assignment_mode='agent' AND t.current_attempt_id IS NOT NULL AND t.assigned_agent_id IS NOT NULL
		  AND a.status IN ('starting','running')
		  AND (a.session_id IS NULL OR s.status IN ('starting','running'))
		ORDER BY t.accepted_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := make([]application.DispatchRequest, 0)
	for rows.Next() {
		var taskID, attemptID, agentID string
		if err := rows.Scan(&taskID, &attemptID, &agentID); err != nil {
			return nil, err
		}
		values = append(values, application.DispatchRequest{TaskID: identity.TaskID(taskID), AttemptID: identity.AttemptID(attemptID), AgentID: identity.AgentID(agentID)})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return values, nil
}

func (s *Store) ClaimExecution(ctx context.Context, request application.DispatchRequest, ownerID string, now time.Time, leaseTTL time.Duration) (bool, error) {
	if ownerID == "" {
		return false, fmt.Errorf("execution lease owner is required")
	}
	if leaseTTL <= 0 {
		return false, fmt.Errorf("execution lease duration must be positive")
	}
	result, err := s.db.ExecContext(ctx, `INSERT INTO execution_leases (attempt_id, owner_id, acquired_at, heartbeat_at)
		SELECT ?, ?, ?, ?
		WHERE EXISTS (
			SELECT 1 FROM tasks t JOIN task_attempts a ON a.id=t.current_attempt_id
			WHERE t.id=? AND t.current_attempt_id=? AND t.assigned_agent_id=?
			  AND t.status IN ('starting','running')
			  AND a.status IN ('starting','running')
		)
		ON CONFLICT(attempt_id) DO UPDATE SET owner_id=excluded.owner_id, acquired_at=excluded.acquired_at, heartbeat_at=excluded.heartbeat_at
		WHERE execution_leases.owner_id=? OR execution_leases.heartbeat_at < ?`,
		string(request.AttemptID), ownerID, formatTime(now.UTC()), formatTime(now.UTC()),
		string(request.TaskID), string(request.AttemptID), string(request.AgentID), ownerID, formatTime(now.Add(-leaseTTL).UTC()))
	if err != nil {
		return false, fmt.Errorf("claim execution lease for %s: %w", request.AttemptID, err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("inspect execution lease claim for %s: %w", request.AttemptID, err)
	}
	return affected == 1, nil
}

func (s *Store) RenewExecution(ctx context.Context, attemptID identity.AttemptID, ownerID string, now time.Time) error {
	result, err := s.db.ExecContext(ctx, `UPDATE execution_leases SET heartbeat_at=? WHERE attempt_id=? AND owner_id=?`, formatTime(now.UTC()), string(attemptID), ownerID)
	if err != nil {
		return fmt.Errorf("renew execution lease for %s: %w", attemptID, err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("inspect execution lease renewal for %s: %w", attemptID, err)
	}
	if affected != 1 {
		return fmt.Errorf("renew execution lease for %s: %w", attemptID, application.ErrExecutionLeaseLost)
	}
	return nil
}

func (s *Store) ReleaseExecution(ctx context.Context, attemptID identity.AttemptID, ownerID string) error {
	result, err := s.db.ExecContext(ctx, `DELETE FROM execution_leases WHERE attempt_id=? AND owner_id=?`, string(attemptID), ownerID)
	if err != nil {
		return fmt.Errorf("release execution lease for %s: %w", attemptID, err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("inspect execution lease release for %s: %w", attemptID, err)
	}
	if affected != 1 {
		var exists int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM execution_leases WHERE attempt_id=?`, string(attemptID)).Scan(&exists); err != nil {
			return fmt.Errorf("check execution lease for %s: %w", attemptID, err)
		}
		if exists != 0 {
			return fmt.Errorf("release execution lease for %s: %w", attemptID, application.ErrExecutionLeaseLost)
		}
	}
	return nil
}

var _ application.ExecutionRepository = (*Store)(nil)
