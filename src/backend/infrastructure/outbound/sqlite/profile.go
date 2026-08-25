package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/relaya/relaya/src/backend/application"
	"github.com/relaya/relaya/src/backend/domain/agent"
	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/domain/profile"
)

// UpsertPerson stores a local or discovered person.
func (s *Store) UpsertPerson(ctx context.Context, value profile.Person) error {
	if value.Timezone == "" {
		value.Timezone = "UTC"
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO persons (id, display_name, avatar_uri, timezone, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET display_name=excluded.display_name, avatar_uri=excluded.avatar_uri, timezone=excluded.timezone, updated_at=excluded.updated_at`, string(value.ID), value.DisplayName, value.AvatarURI, value.Timezone, formatTime(value.CreatedAt), formatTime(value.UpdatedAt))
	return err
}

// UpsertDevice stores a local or discovered device.
func (s *Store) UpsertDevice(ctx context.Context, value profile.Device) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO devices (id, person_id, name, hostname, os, arch, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET person_id=excluded.person_id, name=excluded.name, hostname=excluded.hostname, os=excluded.os, arch=excluded.arch, updated_at=excluded.updated_at`, string(value.ID), string(value.PersonID), value.Name, value.Hostname, value.OS, value.Arch, formatTime(value.CreatedAt), formatTime(value.UpdatedAt))
	return err
}

// UpsertHub stores a local or discovered hub.
func (s *Store) UpsertHub(ctx context.Context, value profile.Hub) error {
	if value.Name == "" {
		value.Name = "RelayA"
	}
	if value.NetworkStatus == "" {
		value.NetworkStatus = "disconnected"
		if value.Status == "online" {
			value.NetworkStatus = "connected"
		}
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO hubs (id, device_id, name, address, port, app_version, protocol_version, status, network_status, latency_ms, last_seen_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET name=excluded.name, address=excluded.address, port=excluded.port, app_version=excluded.app_version, protocol_version=excluded.protocol_version, status=excluded.status, network_status=excluded.network_status, latency_ms=excluded.latency_ms, last_seen_at=excluded.last_seen_at, updated_at=excluded.updated_at`, string(value.ID), string(value.DeviceID), value.Name, value.Address, value.Port, value.AppVersion, value.ProtocolVersion, value.Status, value.NetworkStatus, value.LatencyMS, optionalTime(value.LastSeenAt), formatTime(value.UpdatedAt))
	return err
}

// UpsertAgent stores a local or discovered agent endpoint.
func (s *Store) UpsertAgent(ctx context.Context, value agent.Endpoint) error {
	capabilities, err := jsonMarshal(value.Capabilities)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO agents (id, device_id, provider, display_name, command, version, default_cwd, status, shared, capabilities_json, last_heartbeat_at, probe_latency_ms, is_default, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET display_name=excluded.display_name, command=excluded.command, version=excluded.version, default_cwd=excluded.default_cwd, status=excluded.status, shared=excluded.shared, capabilities_json=excluded.capabilities_json, last_heartbeat_at=excluded.last_heartbeat_at, probe_latency_ms=excluded.probe_latency_ms, is_default=excluded.is_default, updated_at=excluded.updated_at`, string(value.ID), string(value.DeviceID), string(value.Provider), value.DisplayName, value.Command, value.Version, value.DefaultCWD, value.Status, boolInt(value.Shared), string(capabilities), optionalTime(value.LastHeartbeatAt), value.ProbeLatencyMS, boolInt(value.IsDefault), formatTime(value.CreatedAt), formatTime(value.UpdatedAt))
	return err
}

// SetLocalProfile records which profile entities belong to this process.
func (s *Store) SetLocalProfile(ctx context.Context, value profile.LocalProfile) error {
	_, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS local_profile (person_id TEXT NOT NULL, device_id TEXT NOT NULL, hub_id TEXT NOT NULL)`)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM local_profile`)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO local_profile (person_id, device_id, hub_id) VALUES (?, ?, ?)`, string(value.PersonID), string(value.DeviceID), string(value.HubID))
	return err
}

// ResolveTaskRoute chooses one deterministic device and hub for a target person.
func (s *Store) ResolveTaskRoute(ctx context.Context, personID identity.PersonID, preferredAgentID *identity.AgentID) (application.Route, error) {
	if preferredAgentID != nil {
		var deviceID, hubID string
		err := s.db.QueryRowContext(ctx, `SELECT a.device_id, h.id FROM agents a JOIN hubs h ON h.device_id = a.device_id JOIN devices d ON d.id = a.device_id WHERE a.id = ? AND d.person_id = ? AND h.status = 'online'`, string(*preferredAgentID), string(personID)).Scan(&deviceID, &hubID)
		if err == nil {
			return application.Route{PersonID: personID, DeviceID: identity.DeviceID(deviceID), HubID: identity.HubID(hubID)}, nil
		}
		if err != sql.ErrNoRows {
			return application.Route{}, err
		}
	}

	var deviceID, hubID string
	err := s.db.QueryRowContext(ctx, `SELECT d.id, h.id FROM devices d JOIN hubs h ON h.device_id = d.id WHERE d.person_id = ? AND h.status='online' AND h.network_status='connected' AND h.protocol_version='1' ORDER BY CASE WHEN h.last_seen_at IS NULL THEN 1 ELSE 0 END, h.last_seen_at DESC, h.updated_at DESC LIMIT 1`, string(personID)).Scan(&deviceID, &hubID)
	if err != nil {
		return application.Route{}, fmt.Errorf("resolve target route for %s: %w", personID, err)
	}
	return application.Route{PersonID: personID, DeviceID: identity.DeviceID(deviceID), HubID: identity.HubID(hubID)}, nil
}

// HubForDevice returns the stable hub associated with a device.
func (s *Store) HubForDevice(ctx context.Context, deviceID identity.DeviceID) (identity.HubID, error) {
	var hubID string
	if err := s.db.QueryRowContext(ctx, `SELECT id FROM hubs WHERE device_id = ?`, string(deviceID)).Scan(&hubID); err != nil {
		return "", err
	}
	return identity.HubID(hubID), nil
}

func jsonMarshal(value any) ([]byte, error) {
	return json.Marshal(value)
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
