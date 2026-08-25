package sqlite

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/relaya/relaya/src/backend/application"
)

// ConnectionKey returns the locally persisted LAN namespace key. It is only
// consumed by the peer transport and is never serialized into a REST view.
func (s *Store) ConnectionKey(ctx context.Context) (string, uint64, error) {
	var key string
	var revision uint64
	if err := s.db.QueryRowContext(ctx, `SELECT connection_key, connection_revision FROM app_settings WHERE id=1`).Scan(&key, &revision); err != nil {
		if err == sql.ErrNoRows {
			return "", 1, nil
		}
		return "", 0, err
	}
	return key, revision, nil
}

// SetConnectionKey atomically persists a new LAN namespace key.
func (s *Store) SetConnectionKey(ctx context.Context, key string) error {
	key = strings.TrimSpace(key)
	_, err := s.db.ExecContext(ctx, `UPDATE app_settings SET connection_key=?, connection_revision=connection_revision+1, last_saved_at=? WHERE id=1`, key, formatTime(time.Now().UTC()))
	return err
}

// UpsertDiscoveredPeer projects a verified LAN peer into the existing
// Person→Device→RelayA registry used by Team and task routing.
func (s *Store) UpsertDiscoveredPeer(ctx context.Context, value application.ConnectionPeerView) error {
	now := time.Now().UTC()
	deviceID := strings.TrimSpace(value.DeviceID)
	if deviceID == "" {
		deviceID = "peer-device-" + value.HubID
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO persons (id, display_name, avatar_uri, timezone, created_at, updated_at) VALUES (?, ?, '', 'UTC', ?, ?) ON CONFLICT(id) DO UPDATE SET display_name=excluded.display_name, updated_at=excluded.updated_at`, value.PersonID, value.DisplayName, formatTime(now), formatTime(now)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO devices (id, person_id, name, hostname, os, arch, created_at, updated_at) VALUES (?, ?, ?, ?, '', '', ?, ?) ON CONFLICT(id) DO UPDATE SET person_id=excluded.person_id, name=excluded.name, updated_at=excluded.updated_at`, deviceID, value.PersonID, value.DeviceName, value.Address, formatTime(now), formatTime(now)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO hubs (id, device_id, name, address, port, app_version, protocol_version, status, network_status, latency_ms, last_seen_at, updated_at) VALUES (?, ?, 'RelayA', ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET device_id=excluded.device_id, address=excluded.address, port=excluded.port, app_version=excluded.app_version, protocol_version=excluded.protocol_version, status=excluded.status, network_status=excluded.network_status, latency_ms=excluded.latency_ms, last_seen_at=excluded.last_seen_at, updated_at=excluded.updated_at`, value.HubID, deviceID, value.Address, value.Port, value.AppVersion, value.ProtocolVersion, value.Status, value.NetworkStatus, value.LatencyMS, optionalTime(value.LastSeenAt), formatTime(now)); err != nil {
		return err
	}
	return tx.Commit()
}

// MarkDiscoveredPeerOffline keeps the peer in Team history while removing it
// from online routing candidates after a channel closes.
func (s *Store) MarkDiscoveredPeerOffline(ctx context.Context, hubID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE hubs SET status='offline', network_status='disconnected', updated_at=? WHERE id=?`, formatTime(time.Now().UTC()), hubID)
	return err
}
