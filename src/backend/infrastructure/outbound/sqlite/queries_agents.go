package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/suxuan/suxuan/src/backend/application"
	"github.com/suxuan/suxuan/src/backend/domain/agent"
	"github.com/suxuan/suxuan/src/backend/domain/identity"
)

func (s *Store) ListLocalAgents(ctx context.Context, deviceID identity.DeviceID, agentType string, includeCapabilities bool) ([]application.LocalAgentView, error) {
	conditions := "a.device_id=? AND (a.command <> '' OR a.status = 'online')"
	args := []any{string(deviceID)}
	if agentType != "" {
		provider := agent.Provider(agentType)
		if parsed, ok := agent.ParseExternalType(agentType); ok {
			provider = parsed
		}
		conditions += " AND a.provider=?"
		args = append(args, string(provider))
	}
	rows, err := s.db.QueryContext(ctx, `SELECT a.id, a.provider, a.display_name, a.version, a.status,
		a.last_heartbeat_at, a.probe_latency_ms, a.is_default, a.capabilities_json,
		(SELECT t.id FROM tasks t WHERE t.assigned_agent_id=a.id AND t.status IN ('starting','running') ORDER BY t.updated_at DESC LIMIT 1),
		(SELECT t.title FROM tasks t WHERE t.assigned_agent_id=a.id AND t.status IN ('starting','running') ORDER BY t.updated_at DESC LIMIT 1)
		FROM agents a WHERE `+conditions+` ORDER BY a.provider`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]application.LocalAgentView, 0)
	for rows.Next() {
		value, err := scanAgent(rows, includeCapabilities)
		if err != nil {
			return nil, err
		}
		items = append(items, value)
	}
	return items, rows.Err()
}

func scanAgent(row scanner, includeCapabilities bool) (application.LocalAgentView, error) {
	var value application.LocalAgentView
	var provider, capabilities string
	var heartbeat, taskID, taskTitle sql.NullString
	var isDefault int
	if err := row.Scan(&value.AgentID, &provider, &value.DisplayName, &value.Version, &value.Status,
		&heartbeat, &value.ProbeLatencyMS, &isDefault, &capabilities, &taskID, &taskTitle); err != nil {
		return value, err
	}
	providerValue := agent.Provider(provider)
	value.AgentType = providerValue.ExternalType()
	value.CapabilityLabel = providerValue.CapabilityLabel()
	value.LastHeartbeatAt = parseNullableTime(heartbeat)
	value.IsDefault = isDefault != 0
	value.Availability = "idle"
	if value.Status != "online" {
		value.Availability = "unavailable"
	}
	if taskID.Valid {
		value.Availability = "busy"
		value.CurrentTaskID = new(taskID.String)
		value.CurrentTask = &application.CurrentTaskRef{TaskID: taskID.String, Title: taskTitle.String}
	}
	if includeCapabilities {
		var parsed application.AgentCapabilitiesView
		if err := json.Unmarshal([]byte(capabilities), &parsed); err != nil {
			return value, fmt.Errorf("decode Agent capabilities for %s: %w", value.AgentID, err)
		}
		value.Capabilities = &parsed
	}
	return value, nil
}

func (s *Store) GetLocalAgent(ctx context.Context, agentID identity.AgentID, deviceID identity.DeviceID, includeCapabilities bool) (application.LocalAgentView, error) {
	row := s.db.QueryRowContext(ctx, `SELECT a.id, a.provider, a.display_name, a.version, a.status,
		a.last_heartbeat_at, a.probe_latency_ms, a.is_default, a.capabilities_json,
		(SELECT t.id FROM tasks t WHERE t.assigned_agent_id=a.id AND t.status IN ('starting','running') ORDER BY t.updated_at DESC LIMIT 1),
		(SELECT t.title FROM tasks t WHERE t.assigned_agent_id=a.id AND t.status IN ('starting','running') ORDER BY t.updated_at DESC LIMIT 1)
		FROM agents a WHERE a.id=? AND a.device_id=?`, string(agentID), string(deviceID))
	value, err := scanAgent(row, includeCapabilities)
	if errors.Is(err, sql.ErrNoRows) {
		var exists int
		if lookupErr := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM agents WHERE id=?`, string(agentID)).Scan(&exists); lookupErr == nil && exists > 0 {
			return value, application.ErrAgentNotLocal
		}
		return value, application.ErrAgentNotFound
	}
	return value, err
}

func (s *Store) UpsertDetection(ctx context.Context, deviceID identity.DeviceID, detection application.DetectionResult, now time.Time) (application.DetectionResult, error) {
	providerValue := agent.Provider(detection.AgentType)
	if parsed, ok := agent.ParseExternalType(detection.AgentType); ok {
		providerValue = parsed
	}
	var existingID string
	err := s.db.QueryRowContext(ctx, `SELECT id FROM agents WHERE device_id=? AND provider=? LIMIT 1`, string(deviceID), string(providerValue)).Scan(&existingID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return detection, err
	}
	if errors.Is(err, sql.ErrNoRows) {
		if !detection.Detected && detection.Command == "" {
			return detection, nil
		}
		existingID = string(identity.NewAgentID())
	}
	status := "offline"
	var heartbeat any
	if detection.Detected {
		status = "online"
		heartbeat = formatTime(now)
	}
	encoded, err := json.Marshal(detection.Capabilities)
	if err != nil {
		return detection, fmt.Errorf("encode Agent capabilities: %w", err)
	}
	displayName := providerValue.DisplayName()
	_, err = s.db.ExecContext(ctx, `INSERT INTO agents (id, device_id, provider, display_name, command, version, default_cwd, status, shared, capabilities_json, last_heartbeat_at, probe_latency_ms, is_default, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, '', ?, 1, ?, ?, ?, 0, ?, ?)
		ON CONFLICT(id) DO UPDATE SET command=excluded.command, version=excluded.version, status=excluded.status, shared=1, capabilities_json=excluded.capabilities_json, last_heartbeat_at=excluded.last_heartbeat_at, probe_latency_ms=excluded.probe_latency_ms, updated_at=excluded.updated_at`,
		existingID, string(deviceID), string(providerValue), displayName, detection.Command, detection.Version, status, string(encoded), heartbeat, detection.ProbeLatencyMS, formatTime(now), formatTime(now))
	if err != nil {
		return detection, err
	}
	detection.AgentID = new(existingID)
	detection.Status = status
	var defaultCount int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM agents WHERE device_id=? AND is_default=1`, string(deviceID)).Scan(&defaultCount); err != nil {
		return detection, fmt.Errorf("check default Agent: %w", err)
	}
	if defaultCount == 0 && detection.Detected {
		if _, err := s.db.ExecContext(ctx, `UPDATE agents SET is_default=CASE WHEN id=? THEN 1 ELSE 0 END WHERE device_id=?`, existingID, string(deviceID)); err != nil {
			return detection, fmt.Errorf("set default Agent: %w", err)
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE app_settings SET default_agent_id=? WHERE id=1 AND default_agent_id IS NULL`, existingID); err != nil {
			return detection, fmt.Errorf("set default app Agent: %w", err)
		}
	}
	return detection, nil
}
