package sqlite

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/relaya/relaya/src/backend/application"
	"github.com/relaya/relaya/src/backend/domain/agent"
	"github.com/relaya/relaya/src/backend/domain/identity"
)

func (s *Store) LoadExecution(ctx context.Context, request application.DispatchRequest) (application.ExecutionJob, error) {
	taskValue, err := s.Repositories().Tasks.Get(ctx, request.TaskID)
	if err != nil {
		return application.ExecutionJob{}, err
	}
	attempt, err := s.Repositories().Attempts.Get(ctx, request.AttemptID)
	if err != nil {
		return application.ExecutionJob{}, err
	}
	if attempt.TaskID != request.TaskID || attempt.AgentID == nil || *attempt.AgentID != request.AgentID {
		return application.ExecutionJob{}, fmt.Errorf("execution assignment mismatch")
	}
	var provider, command, defaultCWD string
	if err := s.db.QueryRowContext(ctx, `SELECT provider, command, default_cwd FROM agents WHERE id=?`, string(request.AgentID)).Scan(&provider, &command, &defaultCWD); err != nil {
		return application.ExecutionJob{}, err
	}
	bundle, err := s.Repositories().Contexts.Get(ctx, taskValue.ContextBundleID)
	if err != nil {
		return application.ExecutionJob{}, err
	}
	workingDir := taskValue.Execution.WorkingDir
	if workingDir == "" {
		workingDir = defaultCWD
	}
	timeout := time.Duration(taskValue.Execution.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 30 * time.Minute
	}
	prompt := strings.TrimSpace(taskValue.Description) + "\n\nExpected result:\n" + strings.TrimSpace(taskValue.ExpectedOutput)
	if bundle.Summary != "" {
		prompt += "\n\nContext summary:\n" + bundle.Summary
	}
	resumePrompt := "Continue the RelayA task associated with this session. Finish the requested work and return the final result."
	var sessionValue *agent.Session
	if attempt.SessionID != nil {
		sessionValue, err = s.Repositories().Sessions.Get(ctx, *attempt.SessionID)
		if err != nil {
			return application.ExecutionJob{}, err
		}
	}
	return application.ExecutionJob{TaskID: request.TaskID, AttemptID: request.AttemptID, AgentID: request.AgentID, AgentType: externalAgentType(provider), Command: command, WorkingDir: workingDir, Prompt: prompt, ResumePrompt: resumePrompt, Timeout: timeout, Session: sessionValue}, nil
}

func (s *Store) ListPendingExecutions(ctx context.Context) ([]application.DispatchRequest, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT t.id, t.current_attempt_id, t.assigned_agent_id
		FROM tasks t JOIN task_attempts a ON a.id=t.current_attempt_id
		LEFT JOIN agent_sessions s ON s.id=a.session_id
		WHERE t.status IN ('accepted','starting','running','waiting_input')
		  AND t.assignment_mode='agent' AND t.current_attempt_id IS NOT NULL AND t.assigned_agent_id IS NOT NULL
		  AND a.status IN ('accepted','starting','running','waiting_input')
		  AND (a.session_id IS NULL OR s.status IN ('starting','running','waiting_input'))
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

var _ application.ExecutionRepository = (*Store)(nil)
