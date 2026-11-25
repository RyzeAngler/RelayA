package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/relaya/relaya/src/backend/application"
	"github.com/relaya/relaya/src/backend/domain/agent"
	"github.com/relaya/relaya/src/backend/domain/artifact"
	"github.com/relaya/relaya/src/backend/domain/contextbundle"
	"github.com/relaya/relaya/src/backend/domain/event"
	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/domain/result"
	"github.com/relaya/relaya/src/backend/domain/task"
	"github.com/relaya/relaya/src/backend/domain/wire"
)

type executor interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

type repositorySet struct{ db executor }

func repositories(db executor) application.Repositories {
	r := repositorySet{db: db}
	return application.Repositories{
		Tasks:     taskRepository{db: r.db},
		Attempts:  attemptRepository{db: r.db},
		Agents:    agentRepository{db: r.db},
		Sessions:  sessionRepository{db: r.db},
		Contexts:  contextRepository{db: r.db},
		Results:   resultRepository{db: r.db},
		Artifacts: artifactRepository{db: r.db},
		Events:    eventRepository{db: r.db},
		Wire:      wireRepository{db: r.db},
		Returns:   returnRepository{db: r.db},
	}
}

type agentRepository struct{ db executor }

func (r agentRepository) EnsureExecutionAvailable(ctx context.Context, agentID identity.AgentID, deviceID identity.DeviceID) error {
	var status string
	var canStart, busy int
	err := r.db.QueryRowContext(ctx, `SELECT a.status,
		COALESCE(json_extract(a.capabilities_json, '$.start'), 0),
		CASE WHEN EXISTS (
			SELECT 1 FROM tasks t
			WHERE t.assigned_agent_id = a.id AND t.status IN ('starting', 'running')
		) THEN 1 ELSE 0 END
		FROM agents a WHERE a.id=? AND a.device_id=?`, string(agentID), string(deviceID)).Scan(&status, &canStart, &busy)
	if errors.Is(err, sql.ErrNoRows) {
		var exists int
		if lookupErr := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM agents WHERE id=?`, string(agentID)).Scan(&exists); lookupErr != nil {
			return fmt.Errorf("check Agent %s ownership: %w", agentID, lookupErr)
		}
		if exists > 0 {
			return application.ErrAgentNotLocal
		}
		return application.ErrAgentNotFound
	}
	if err != nil {
		return fmt.Errorf("check Agent %s availability: %w", agentID, err)
	}
	if status != "online" {
		return application.ErrAgentOffline
	}
	if busy != 0 {
		return application.ErrAgentBusy
	}
	if canStart == 0 {
		return application.ErrAgentUnavailable
	}
	return nil
}

type sessionRepository struct{ db executor }

func (r sessionRepository) Insert(ctx context.Context, value *agent.Session) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO agent_sessions (
        id, agent_id, provider_session_id, pid, cwd, status, started_at, last_event_at, ended_at
    ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		string(value.ID), string(value.AgentID), value.ProviderSessionID, value.PID, value.CWD,
		value.Status, formatTime(value.StartedAt), formatTime(value.LastEventAt), optionalTime(value.EndedAt),
	)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `UPDATE agents SET status='online', last_heartbeat_at=?, updated_at=? WHERE id=?`, formatTime(value.LastEventAt), formatTime(value.LastEventAt), string(value.AgentID))
	return err
}

func (r sessionRepository) Get(ctx context.Context, id identity.SessionID) (*agent.Session, error) {
	row := r.db.QueryRowContext(ctx, `SELECT id, agent_id, provider_session_id, pid, cwd, status, started_at, last_event_at, ended_at FROM agent_sessions WHERE id=?`, string(id))
	var value agent.Session
	var startedAt, lastEventAt string
	var endedAt sql.NullString
	if err := row.Scan(&value.ID, &value.AgentID, &value.ProviderSessionID, &value.PID, &value.CWD, &value.Status, &startedAt, &lastEventAt, &endedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("session %s: %w", id, application.ErrNotFound)
		}
		return nil, err
	}
	value.ID = identity.SessionID(value.ID)
	value.AgentID = identity.AgentID(value.AgentID)
	value.StartedAt = parseTime(startedAt)
	value.LastEventAt = parseTime(lastEventAt)
	value.EndedAt = parseNullableTime(endedAt)
	return &value, nil
}

func (r sessionRepository) Update(ctx context.Context, value *agent.Session) error {
	result, err := r.db.ExecContext(ctx, `UPDATE agent_sessions SET provider_session_id=?, pid=?, cwd=?, status=?, last_event_at=?, ended_at=? WHERE id=?`,
		value.ProviderSessionID, value.PID, value.CWD, value.Status, formatTime(value.LastEventAt), optionalTime(value.EndedAt), string(value.ID),
	)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected != 1 {
		return fmt.Errorf("session %s: %w", value.ID, application.ErrNotFound)
	}
	_, err = r.db.ExecContext(ctx, `UPDATE agents SET last_heartbeat_at=?, updated_at=? WHERE id=?`, formatTime(value.LastEventAt), formatTime(value.LastEventAt), string(value.AgentID))
	return err
}

type taskRepository struct{ db executor }

func (r taskRepository) Insert(ctx context.Context, value *task.Task) error {
	execution, err := json.Marshal(value.Execution)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `INSERT INTO tasks (
        id, trace_id, origin_person_id, origin_device_id, origin_agent_id, origin_session_id,
        target_person_id, target_device_id, preferred_provider, preferred_agent_id, assigned_agent_id,
        assignment_mode, current_attempt_id, title, description, expected_output, execution_json,
        context_bundle_id, result_bundle_id, status, revision, failure_code, failure_message,
        created_at, received_at, updated_at, accepted_at, started_at, completed_at, cancel_requested_at
    ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		string(value.ID), value.TraceID, string(value.OriginPersonID), string(value.OriginDeviceID), optionalID(value.OriginAgentID), optionalID(value.OriginSessionID),
		string(value.TargetPersonID), string(value.TargetDeviceID), optionalProvider(value.PreferredProvider), optionalID(value.PreferredAgentID), optionalID(value.AssignedAgentID),
		optionalMode(value.AssignmentMode), optionalID(value.CurrentAttemptID), value.Title, value.Description, value.ExpectedOutput, string(execution),
		string(value.ContextBundleID), optionalID(value.ResultBundleID), string(value.Status), value.Revision, value.FailureCode, value.FailureMessage,
		formatTime(value.CreatedAt), optionalTime(value.ReceivedAt), formatTime(value.UpdatedAt), optionalTime(value.AcceptedAt), optionalTime(value.StartedAt), optionalTime(value.CompletedAt), optionalTime(value.CancelRequestedAt),
	)
	if err != nil {
		return fmt.Errorf("insert task %s: %w", value.ID, err)
	}
	return nil
}

func (r taskRepository) Get(ctx context.Context, id identity.TaskID) (*task.Task, error) {
	row := r.db.QueryRowContext(ctx, `SELECT
        id, trace_id, origin_person_id, origin_device_id, origin_agent_id, origin_session_id,
        target_person_id, target_device_id, preferred_provider, preferred_agent_id, assigned_agent_id,
        assignment_mode, current_attempt_id, title, description, expected_output, execution_json,
        context_bundle_id, result_bundle_id, status, revision, failure_code, failure_message,
        created_at, received_at, updated_at, accepted_at, started_at, completed_at, cancel_requested_at
        FROM tasks WHERE id = ?`, string(id))

	var value task.Task
	var originAgent, originSession, preferredProvider, preferredAgent, assignedAgent, assignmentMode, currentAttempt, resultBundle sql.NullString
	var execution string
	var created, updated string
	var received, accepted, started, completed, cancelRequested sql.NullString
	if err := row.Scan(
		&value.ID, &value.TraceID, &value.OriginPersonID, &value.OriginDeviceID, &originAgent, &originSession,
		&value.TargetPersonID, &value.TargetDeviceID, &preferredProvider, &preferredAgent, &assignedAgent,
		&assignmentMode, &currentAttempt, &value.Title, &value.Description, &value.ExpectedOutput, &execution,
		&value.ContextBundleID, &resultBundle, &value.Status, &value.Revision, &value.FailureCode, &value.FailureMessage,
		&created, &received, &updated, &accepted, &started, &completed, &cancelRequested,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("task %s: %w", id, application.ErrNotFound)
		}
		return nil, fmt.Errorf("scan task %s: %w", id, err)
	}
	value.OriginPersonID = identity.PersonID(value.OriginPersonID)
	value.OriginDeviceID = identity.DeviceID(value.OriginDeviceID)
	value.TargetPersonID = identity.PersonID(value.TargetPersonID)
	value.TargetDeviceID = identity.DeviceID(value.TargetDeviceID)
	if originAgent.Valid {
		value.OriginAgentID = idPtr[identity.AgentID](originAgent.String)
	}
	if originSession.Valid {
		value.OriginSessionID = idPtr[identity.SessionID](originSession.String)
	}
	if preferredProvider.Valid {
		p := agentProvider(preferredProvider.String)
		value.PreferredProvider = &p
	}
	if preferredAgent.Valid {
		value.PreferredAgentID = idPtr[identity.AgentID](preferredAgent.String)
	}
	if assignedAgent.Valid {
		value.AssignedAgentID = idPtr[identity.AgentID](assignedAgent.String)
	}
	if assignmentMode.Valid {
		m := task.AssignmentMode(assignmentMode.String)
		value.AssignmentMode = &m
	}
	if currentAttempt.Valid {
		value.CurrentAttemptID = idPtr[identity.AttemptID](currentAttempt.String)
	}
	if resultBundle.Valid {
		value.ResultBundleID = idPtr[identity.BundleID](resultBundle.String)
	}
	value.CreatedAt = parseTime(created)
	value.ReceivedAt = parseNullableTime(received)
	value.UpdatedAt = parseTime(updated)
	value.AcceptedAt = parseNullableTime(accepted)
	value.StartedAt = parseNullableTime(started)
	value.CompletedAt = parseNullableTime(completed)
	value.CancelRequestedAt = parseNullableTime(cancelRequested)
	if err := json.Unmarshal([]byte(execution), &value.Execution); err != nil {
		return nil, fmt.Errorf("decode task execution %s: %w", id, err)
	}
	return &value, nil
}

func (r taskRepository) Update(ctx context.Context, value *task.Task) error {
	execution, err := json.Marshal(value.Execution)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `UPDATE tasks SET
        assigned_agent_id = ?, assignment_mode = ?, current_attempt_id = ?, result_bundle_id = ?,
        status = ?, revision = ?, failure_code = ?, failure_message = ?, updated_at = ?,
		received_at = ?, accepted_at = ?, started_at = ?, completed_at = ?, cancel_requested_at = ?, execution_json = ? WHERE id = ?`,
		optionalID(value.AssignedAgentID), optionalMode(value.AssignmentMode), optionalID(value.CurrentAttemptID), optionalID(value.ResultBundleID),
		string(value.Status), value.Revision, value.FailureCode, value.FailureMessage, formatTime(value.UpdatedAt),
		optionalTime(value.ReceivedAt), optionalTime(value.AcceptedAt), optionalTime(value.StartedAt), optionalTime(value.CompletedAt), optionalTime(value.CancelRequestedAt), string(execution), string(value.ID),
	)
	if err != nil {
		return err
	}
	return (returnRepository{db: r.db}).enqueueTerminal(ctx, value)
}

type attemptRepository struct{ db executor }

func (r attemptRepository) Insert(ctx context.Context, value *task.Attempt) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO task_attempts (
		id, task_id, number, mode, agent_id, local_working_dir, session_id, status, failure_code, failure_message,
		created_at, started_at, ended_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		string(value.ID), string(value.TaskID), value.Number, string(value.Mode), optionalID(value.AgentID), value.LocalWorkingDir, optionalID(value.SessionID), value.Status,
		value.FailureCode, value.FailureMessage, formatTime(value.CreatedAt), optionalTime(value.StartedAt), optionalTime(value.EndedAt),
	)
	return err
}

func (r attemptRepository) Get(ctx context.Context, id identity.AttemptID) (*task.Attempt, error) {
	row := r.db.QueryRowContext(ctx, `SELECT id, task_id, number, mode, agent_id, local_working_dir, session_id, status, failure_code, failure_message, created_at, started_at, ended_at FROM task_attempts WHERE id = ?`, string(id))
	var value task.Attempt
	var agentID, sessionID sql.NullString
	var localWorkingDir string
	var created string
	var started, ended sql.NullString
	if err := row.Scan(&value.ID, &value.TaskID, &value.Number, &value.Mode, &agentID, &localWorkingDir, &sessionID, &value.Status, &value.FailureCode, &value.FailureMessage, &created, &started, &ended); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("attempt %s: %w", id, application.ErrNotFound)
		}
		return nil, err
	}
	value.ID = identity.AttemptID(value.ID)
	value.TaskID = identity.TaskID(value.TaskID)
	value.Mode = task.AssignmentMode(value.Mode)
	value.LocalWorkingDir = localWorkingDir
	if agentID.Valid {
		value.AgentID = idPtr[identity.AgentID](agentID.String)
	}
	if sessionID.Valid {
		value.SessionID = idPtr[identity.SessionID](sessionID.String)
	}
	value.CreatedAt = parseTime(created)
	value.StartedAt = parseNullableTime(started)
	value.EndedAt = parseNullableTime(ended)
	return &value, nil
}

func (r attemptRepository) Update(ctx context.Context, value *task.Attempt) error {
	_, err := r.db.ExecContext(ctx, `UPDATE task_attempts SET local_working_dir = ?, session_id = ?, status = ?, failure_code = ?, failure_message = ?, started_at = ?, ended_at = ? WHERE id = ?`, value.LocalWorkingDir, optionalID(value.SessionID), value.Status, value.FailureCode, value.FailureMessage, optionalTime(value.StartedAt), optionalTime(value.EndedAt), string(value.ID))
	return err
}

func (r attemptRepository) NextNumber(ctx context.Context, taskID identity.TaskID) (int, error) {
	var number int
	if err := r.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(number), 0) + 1 FROM task_attempts WHERE task_id = ?`, string(taskID)).Scan(&number); err != nil {
		return 0, err
	}
	return number, nil
}

type contextRepository struct{ db executor }

func (r contextRepository) Insert(ctx context.Context, value contextbundle.Bundle) error {
	if _, err := r.db.ExecContext(ctx, `INSERT INTO context_bundles (id, summary, created_at) VALUES (?, ?, ?)`, string(value.ID), value.Summary, formatTime(value.CreatedAt)); err != nil {
		return err
	}
	for _, item := range value.Items {
		if _, err := r.db.ExecContext(ctx, `INSERT INTO context_items (id, bundle_id, ordinal, kind, title, text, uri, artifact_id, metadata_json) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, item.ID, string(value.ID), item.Ordinal, string(item.Kind), item.Title, item.Text, item.URI, optionalID(item.ArtifactID), string(item.MetadataJSON)); err != nil {
			return err
		}
	}
	return nil
}

func (r contextRepository) Get(ctx context.Context, id identity.BundleID) (contextbundle.Bundle, error) {
	var value contextbundle.Bundle
	var created string
	if err := r.db.QueryRowContext(ctx, `SELECT id, summary, created_at FROM context_bundles WHERE id = ?`, string(id)).Scan(&value.ID, &value.Summary, &created); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return contextbundle.Bundle{}, fmt.Errorf("context bundle %s: %w", id, application.ErrNotFound)
		}
		return contextbundle.Bundle{}, err
	}
	value.ID = identity.BundleID(value.ID)
	value.CreatedAt = parseTime(created)
	rows, err := r.db.QueryContext(ctx, `SELECT id, ordinal, kind, title, text, uri, artifact_id, metadata_json FROM context_items WHERE bundle_id = ? ORDER BY ordinal`, string(id))
	if err != nil {
		return contextbundle.Bundle{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var item contextbundle.Item
		var artifactID, metadata sql.NullString
		if err := rows.Scan(&item.ID, &item.Ordinal, &item.Kind, &item.Title, &item.Text, &item.URI, &artifactID, &metadata); err != nil {
			return contextbundle.Bundle{}, err
		}
		if artifactID.Valid {
			item.ArtifactID = idPtr[identity.ArtifactID](artifactID.String)
		}
		if metadata.Valid {
			item.MetadataJSON = json.RawMessage(metadata.String)
		}
		value.Items = append(value.Items, item)
	}
	if err := rows.Err(); err != nil {
		return contextbundle.Bundle{}, err
	}
	return value, nil
}

type resultRepository struct{ db executor }

func (r resultRepository) Insert(ctx context.Context, value result.Bundle) error {
	if _, err := r.db.ExecContext(ctx, `INSERT INTO result_bundles (id, attempt_id, summary, created_at) VALUES (?, ?, ?, ?)`, string(value.ID), string(value.AttemptID), value.Summary, formatTime(value.CreatedAt)); err != nil {
		return err
	}
	for _, item := range value.Items {
		if _, err := r.db.ExecContext(ctx, `INSERT INTO result_items (id, bundle_id, ordinal, kind, title, content, artifact_id) VALUES (?, ?, ?, ?, ?, ?, ?)`, item.ID, string(value.ID), item.Ordinal, string(item.Kind), item.Title, item.Content, optionalID(item.ArtifactID)); err != nil {
			return err
		}
	}
	return nil
}

func (r resultRepository) Get(ctx context.Context, id identity.BundleID) (result.Bundle, error) {
	row := r.db.QueryRowContext(ctx, `SELECT id, attempt_id, summary, created_at FROM result_bundles WHERE id = ?`, string(id))
	var value result.Bundle
	var created string
	if err := row.Scan(&value.ID, &value.AttemptID, &value.Summary, &created); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return result.Bundle{}, fmt.Errorf("result bundle %s: %w", id, application.ErrNotFound)
		}
		return result.Bundle{}, err
	}
	value.ID = identity.BundleID(value.ID)
	value.AttemptID = identity.AttemptID(value.AttemptID)
	value.CreatedAt = parseTime(created)
	rows, err := r.db.QueryContext(ctx, `SELECT id, ordinal, kind, title, content, artifact_id FROM result_items WHERE bundle_id = ? ORDER BY ordinal`, string(id))
	if err != nil {
		return result.Bundle{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var item result.Item
		var artifactID sql.NullString
		if err := rows.Scan(&item.ID, &item.Ordinal, &item.Kind, &item.Title, &item.Content, &artifactID); err != nil {
			return result.Bundle{}, err
		}
		if artifactID.Valid {
			item.ArtifactID = idPtr[identity.ArtifactID](artifactID.String)
		}
		value.Items = append(value.Items, item)
	}
	if err := rows.Err(); err != nil {
		return result.Bundle{}, err
	}
	return value, nil
}

type artifactRepository struct{ db executor }

func (r artifactRepository) Insert(ctx context.Context, value *artifact.Artifact) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO artifacts (id, owner_person_id, task_id, name, mime_type, size_bytes, sha256, path, status, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, string(value.ID), string(value.OwnerPersonID), optionalID(value.TaskID), value.Name, value.MIMEType, value.SizeBytes, value.SHA256, value.Path, string(value.Status), formatTime(value.CreatedAt), formatTime(value.UpdatedAt))
	return err
}

func (r artifactRepository) Get(ctx context.Context, id identity.ArtifactID) (*artifact.Artifact, error) {
	row := r.db.QueryRowContext(ctx, `SELECT id, owner_person_id, task_id, name, mime_type, size_bytes, sha256, path, status, created_at, updated_at FROM artifacts WHERE id=?`, string(id))
	var value artifact.Artifact
	var taskID sql.NullString
	var created, updated string
	if err := row.Scan(&value.ID, &value.OwnerPersonID, &taskID, &value.Name, &value.MIMEType, &value.SizeBytes, &value.SHA256, &value.Path, &value.Status, &created, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("artifact %s: %w", id, application.ErrNotFound)
		}
		return nil, err
	}
	value.ID = identity.ArtifactID(value.ID)
	value.OwnerPersonID = identity.PersonID(value.OwnerPersonID)
	if taskID.Valid {
		value.TaskID = idPtr[identity.TaskID](taskID.String)
	}
	value.Status = artifact.Status(value.Status)
	value.CreatedAt = parseTime(created)
	value.UpdatedAt = parseTime(updated)
	return &value, nil
}

func (r artifactRepository) Update(ctx context.Context, value *artifact.Artifact) error {
	_, err := r.db.ExecContext(ctx, `UPDATE artifacts SET task_id=?, name=?, mime_type=?, size_bytes=?, sha256=?, path=?, status=?, updated_at=? WHERE id=?`, optionalID(value.TaskID), value.Name, value.MIMEType, value.SizeBytes, value.SHA256, value.Path, string(value.Status), formatTime(value.UpdatedAt), string(value.ID))
	return err
}

func (r artifactRepository) Delete(ctx context.Context, id identity.ArtifactID) error {
	result, err := r.db.ExecContext(ctx, `DELETE FROM artifacts WHERE id=?`, string(id))
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected != 1 {
		return fmt.Errorf("artifact %s: %w", id, application.ErrNotFound)
	}
	return nil
}

type eventRepository struct{ db executor }

func (r eventRepository) Insert(ctx context.Context, value *event.Event) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO task_events (id, task_id, trace_id, revision, type, actor_type, actor_id, payload, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, string(value.ID), string(value.TaskID), value.TraceID, value.Revision, value.Type, value.ActorType, value.ActorID, string(value.Payload), formatTime(value.CreatedAt))
	return err
}

func (r eventRepository) Get(ctx context.Context, taskID identity.TaskID, revision uint64) (*event.Event, error) {
	row := r.db.QueryRowContext(ctx, `SELECT id, task_id, trace_id, revision, type, actor_type, actor_id, payload, created_at FROM task_events WHERE task_id=? AND revision=?`, string(taskID), revision)
	var value event.Event
	var payload, created string
	if err := row.Scan(&value.ID, &value.TaskID, &value.TraceID, &value.Revision, &value.Type, &value.ActorType, &value.ActorID, &payload, &created); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("task event %s revision %d: %w", taskID, revision, application.ErrNotFound)
		}
		return nil, fmt.Errorf("scan task event %s revision %d: %w", taskID, revision, err)
	}
	value.ID = identity.EventID(value.ID)
	value.TaskID = identity.TaskID(value.TaskID)
	if payload != "" {
		value.Payload = json.RawMessage(payload)
	}
	value.CreatedAt = parseTime(created)
	return &value, nil
}

type wireRepository struct{ db executor }

const wireColumns = `id, peer_hub_id, stream_key, direction, type, aggregate_id, aggregate_revision, payload, status, attempts, next_retry_at, created_at, acknowledged_at`

func (r wireRepository) Insert(ctx context.Context, value wire.Message) error {
	if value.StreamKey == "" {
		value.StreamKey = wire.StreamKey(value.PeerHubID, value.AggregateID)
	}
	_, err := r.db.ExecContext(ctx, `INSERT INTO wire_messages (id, peer_hub_id, stream_key, direction, type, aggregate_id, aggregate_revision, payload, status, attempts, next_retry_at, created_at, acknowledged_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, value.ID, string(value.PeerHubID), value.StreamKey, value.Direction, value.Type, value.AggregateID, value.AggregateRevision, string(value.Payload), string(value.Status), value.Attempts, optionalTime(value.NextRetryAt), formatTime(value.CreatedAt), optionalTime(value.AcknowledgedAt))
	return err
}

func (r wireRepository) Get(ctx context.Context, messageID string) (wire.Message, error) {
	row := r.db.QueryRowContext(ctx, `SELECT `+wireColumns+` FROM wire_messages WHERE id=?`, messageID)
	value, err := scanWire(row)
	if errors.Is(err, sql.ErrNoRows) {
		return wire.Message{}, fmt.Errorf("wire message %s: %w", messageID, application.ErrNotFound)
	}
	return value, err
}

func (r wireRepository) ListByAggregate(ctx context.Context, aggregateID string) ([]wire.Message, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+wireColumns+` FROM wire_messages WHERE aggregate_id = ? ORDER BY rowid`, aggregateID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var values []wire.Message
	for rows.Next() {
		value, scanErr := scanWire(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return values, nil
}

func (r wireRepository) ListDue(ctx context.Context, now time.Time, limit int) ([]wire.Message, error) {
	if limit < 1 {
		limit = 100
	}
	rows, err := r.db.QueryContext(ctx, `WITH stream_heads AS (
		SELECT `+wireColumns+`, ROW_NUMBER() OVER (PARTITION BY peer_hub_id, stream_key ORDER BY aggregate_revision, created_at, id) AS stream_position
		FROM wire_messages
		WHERE direction='outbound' AND status IN ('pending', 'sent')
	)
	SELECT `+wireColumns+` FROM stream_heads
	WHERE stream_position=1 AND (next_retry_at IS NULL OR next_retry_at <= ?)
	ORDER BY created_at, id LIMIT ?`, formatTime(now), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := make([]wire.Message, 0)
	for rows.Next() {
		value, scanErr := scanWire(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (r wireRepository) MarkSent(ctx context.Context, messageID string, attempts int, nextRetry time.Time) error {
	_, err := r.db.ExecContext(ctx, `UPDATE wire_messages SET status='sent', attempts=?, next_retry_at=? WHERE id=? AND status IN ('pending', 'sent')`, attempts, formatTime(nextRetry), messageID)
	return err
}

func (r wireRepository) MarkRetry(ctx context.Context, messageID string, attempts int, nextRetry *time.Time, status wire.Status) error {
	_, err := r.db.ExecContext(ctx, `UPDATE wire_messages SET status=?, attempts=?, next_retry_at=? WHERE id=? AND status IN ('pending', 'sent')`, string(status), attempts, optionalTime(nextRetry), messageID)
	return err
}

func (r wireRepository) MarkAcknowledged(ctx context.Context, messageID string, acknowledgedAt time.Time) error {
	_, err := r.db.ExecContext(ctx, `UPDATE wire_messages SET status='acknowledged', next_retry_at=NULL, acknowledged_at=? WHERE id=? AND status IN ('pending', 'sent')`, formatTime(acknowledgedAt), messageID)
	return err
}

func (r wireRepository) SupersedeStream(ctx context.Context, peerHubID identity.HubID, aggregateID, keepMessageID string) error {
	_, err := r.db.ExecContext(ctx, `UPDATE wire_messages SET status='superseded', next_retry_at=NULL WHERE direction='outbound' AND peer_hub_id=? AND stream_key=? AND status IN ('pending', 'sent') AND id<>?`, string(peerHubID), wire.StreamKey(peerHubID, aggregateID), keepMessageID)
	return err
}

func scanWire(row scanner) (wire.Message, error) {
	var value wire.Message
	var peerHubID, streamKey, payload, status string
	var nextRetry, created, acknowledged sql.NullString
	if err := row.Scan(&value.ID, &peerHubID, &streamKey, &value.Direction, &value.Type, &value.AggregateID, &value.AggregateRevision, &payload, &status, &value.Attempts, &nextRetry, &created, &acknowledged); err != nil {
		return wire.Message{}, err
	}
	value.PeerHubID = identity.HubID(peerHubID)
	value.StreamKey = streamKey
	value.Payload = json.RawMessage(payload)
	value.Status = wire.Status(status)
	value.NextRetryAt = parseNullableTime(nextRetry)
	value.CreatedAt = parseTime(created.String)
	value.AcknowledgedAt = parseNullableTime(acknowledged)
	return value, nil
}

func (r wireRepository) SaveInboundAck(ctx context.Context, messageID string, value wire.Ack) error {
	_, err := r.db.ExecContext(ctx, `INSERT OR REPLACE INTO inbound_acks (message_id, status, aggregate_revision, error_code, error_message) VALUES (?, ?, ?, ?, ?)`, messageID, value.Status, value.AggregateRevision, value.ErrorCode, value.Error)
	return err
}

func (r wireRepository) GetInboundAck(ctx context.Context, messageID string) (wire.Ack, bool, error) {
	var value wire.Ack
	if err := r.db.QueryRowContext(ctx, `SELECT message_id, status, aggregate_revision, error_code, error_message FROM inbound_acks WHERE message_id = ?`, messageID).Scan(&value.MessageID, &value.Status, &value.AggregateRevision, &value.ErrorCode, &value.Error); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return wire.Ack{}, false, nil
		}
		return wire.Ack{}, false, fmt.Errorf("load inbound acknowledgement %s: %w", messageID, err)
	}
	return value, true, nil
}

func optionalID[T ~string](value *T) any {
	if value == nil {
		return nil
	}
	return string(*value)
}

func optionalProvider(value *agent.Provider) any {
	if value == nil {
		return nil
	}
	return string(*value)
}

func optionalMode(value *task.AssignmentMode) any {
	if value == nil {
		return nil
	}
	return string(*value)
}

func formatTime(value time.Time) string { return value.UTC().Format(time.RFC3339Nano) }

func optionalTime(value *time.Time) any {
	if value == nil {
		return nil
	}
	return formatTime(*value)
}

func parseTime(value string) time.Time {
	parsed, _ := time.Parse(time.RFC3339Nano, value)
	return parsed
}

func parseNullableTime(value sql.NullString) *time.Time {
	if !value.Valid || value.String == "" {
		return nil
	}
	parsed := parseTime(value.String)
	return &parsed
}

func idPtr[T ~string](value string) *T {
	converted := T(value)
	return &converted
}

func agentProvider(value string) agent.Provider { return agent.Provider(value) }
