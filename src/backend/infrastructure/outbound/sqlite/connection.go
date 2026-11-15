package sqlite

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/relaya/relaya/src/backend/application"
	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/domain/profile"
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

// LocalIdentity loads the persistent Ed25519 installation identity. A key is
// generated exactly once when the current schema has no identity material;
// partial or corrupted material is a hard error.
func (s *Store) LocalIdentity(ctx context.Context) (identity.KeyPair, error) {
	var privateBytes, publicBytes []byte
	if err := s.db.QueryRowContext(ctx, `SELECT identity_private_key, identity_public_key FROM app_settings WHERE id=1`).Scan(&privateBytes, &publicBytes); err != nil {
		return identity.KeyPair{}, fmt.Errorf("load local identity: %w", err)
	}
	if len(privateBytes) == 0 && len(publicBytes) == 0 {
		publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return identity.KeyPair{}, fmt.Errorf("generate local identity: %w", err)
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE app_settings SET identity_private_key=?, identity_public_key=?, last_saved_at=? WHERE id=1`, []byte(privateKey), []byte(publicKey), formatTime(time.Now().UTC())); err != nil {
			return identity.KeyPair{}, fmt.Errorf("persist local identity: %w", err)
		}
		return identity.KeyPair{PrivateKey: append([]byte(nil), privateKey...), PublicKey: append([]byte(nil), publicKey...)}, nil
	}
	if len(privateBytes) != ed25519.PrivateKeySize || len(publicBytes) != ed25519.PublicKeySize {
		return identity.KeyPair{}, errors.New("local identity key material has invalid length")
	}
	privateKey := ed25519.PrivateKey(append([]byte(nil), privateBytes...))
	publicKey := ed25519.PublicKey(append([]byte(nil), publicBytes...))
	derived, ok := privateKey.Public().(ed25519.PublicKey)
	if !ok || !bytes.Equal(derived, publicKey) {
		return identity.KeyPair{}, errors.New("local identity public key does not match private key")
	}
	return identity.KeyPair{PrivateKey: privateKey, PublicKey: publicKey}, nil
}

func (s *Store) TrustedPeerIdentity(ctx context.Context, hubID string) ([]byte, bool, error) {
	var publicKey []byte
	err := s.db.QueryRowContext(ctx, `SELECT public_key FROM peer_identities WHERE hub_id=?`, hubID).Scan(&publicKey)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("load trusted peer identity %s: %w", hubID, err)
	}
	if len(publicKey) != ed25519.PublicKeySize {
		return nil, false, errors.New("trusted peer identity key has invalid length")
	}
	return append([]byte(nil), publicKey...), true, nil
}

func (s *Store) TrustPeerIdentity(ctx context.Context, hubID string, publicKey []byte) error {
	if hubID == "" {
		return errors.New("peer Hub ID is required")
	}
	if len(publicKey) != ed25519.PublicKeySize {
		return errors.New("peer identity public key has invalid length")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin peer identity transaction: %w", err)
	}
	defer tx.Rollback()
	now := formatTime(time.Now().UTC())
	if _, err := tx.ExecContext(ctx, `INSERT INTO peer_identities (hub_id, public_key, created_at, updated_at) VALUES (?, ?, ?, ?) ON CONFLICT(hub_id) DO NOTHING`, hubID, publicKey, now, now); err != nil {
		return fmt.Errorf("trust peer identity %s: %w", hubID, err)
	}
	var existing []byte
	if err := tx.QueryRowContext(ctx, `SELECT public_key FROM peer_identities WHERE hub_id=?`, hubID).Scan(&existing); err != nil {
		return fmt.Errorf("read trusted peer identity %s: %w", hubID, err)
	}
	if !bytes.Equal(existing, publicKey) {
		return fmt.Errorf("peer identity %s changed", hubID)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE peer_identities SET updated_at=? WHERE hub_id=?`, now, hubID); err != nil {
		return fmt.Errorf("touch trusted peer identity %s: %w", hubID, err)
	}
	return tx.Commit()
}

func (s *Store) NextSnapshotRevision(ctx context.Context, hubID identity.HubID) (uint64, error) {
	if hubID == "" {
		return 0, errors.New("Hub ID is required for snapshot revision")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin snapshot revision transaction: %w", err)
	}
	defer tx.Rollback()
	now := formatTime(time.Now().UTC())
	if _, err := tx.ExecContext(ctx, `INSERT INTO local_snapshot_revisions (hub_id, revision, updated_at) VALUES (?, 1, ?) ON CONFLICT(hub_id) DO UPDATE SET revision=revision+1, updated_at=excluded.updated_at`, string(hubID), now); err != nil {
		return 0, fmt.Errorf("advance snapshot revision for %s: %w", hubID, err)
	}
	var revision uint64
	if err := tx.QueryRowContext(ctx, `SELECT revision FROM local_snapshot_revisions WHERE hub_id=?`, string(hubID)).Scan(&revision); err != nil {
		return 0, fmt.Errorf("read snapshot revision for %s: %w", hubID, err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit snapshot revision for %s: %w", hubID, err)
	}
	return revision, nil
}

// UpsertDiscoveredPeer projects a verified LAN peer into the existing
// Person→Device→RelayA registry used by Team and task routing.
func (s *Store) UpsertDiscoveredPeer(ctx context.Context, value application.ConnectionPeerView) error {
	now := time.Now().UTC()
	if value.ConnectionState == "" {
		value.ConnectionState = "discovered"
	}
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

// LocalPeerSnapshot returns only the local shared Agent projection. Provider
// commands and local working directories never cross the authenticated Hub
// boundary.
func (s *Store) LocalPeerSnapshot(ctx context.Context) (profile.PeerSnapshot, error) {
	personID, deviceID, hubID, err := s.GetLocalProfile(ctx)
	if err != nil {
		return profile.PeerSnapshot{}, err
	}
	var person profile.PeerPerson
	if err := s.db.QueryRowContext(ctx, `SELECT id, display_name, timezone FROM persons WHERE id=?`, string(personID)).Scan(&person.ID, &person.DisplayName, &person.Timezone); err != nil {
		return profile.PeerSnapshot{}, err
	}
	var device profile.PeerDevice
	if err := s.db.QueryRowContext(ctx, `SELECT id, name, hostname, os, arch FROM devices WHERE id=? AND person_id=?`, string(deviceID), string(personID)).Scan(&device.ID, &device.Name, &device.Hostname, &device.OS, &device.Arch); err != nil {
		return profile.PeerSnapshot{}, err
	}
	if err := s.db.QueryRowContext(ctx, `SELECT app_version FROM hubs WHERE id=? AND device_id=?`, string(hubID), string(deviceID)).Scan(&device.AppVersion); err != nil {
		return profile.PeerSnapshot{}, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, provider, display_name, version, status, shared, capabilities_json, last_heartbeat_at, probe_latency_ms FROM agents WHERE device_id=? AND shared=1 ORDER BY provider, id`, string(deviceID))
	if err != nil {
		return profile.PeerSnapshot{}, err
	}
	defer rows.Close()
	agents := make([]profile.PeerAgent, 0)
	for rows.Next() {
		var item profile.PeerAgent
		var capabilitiesJSON string
		var shared int
		var heartbeat sql.NullString
		if err := rows.Scan(&item.ID, &item.Provider, &item.DisplayName, &item.Version, &item.Status, &shared, &capabilitiesJSON, &heartbeat, &item.ProbeLatencyMS); err != nil {
			return profile.PeerSnapshot{}, err
		}
		if err := json.Unmarshal([]byte(capabilitiesJSON), &item.Capabilities); err != nil {
			return profile.PeerSnapshot{}, fmt.Errorf("decode Agent %s capabilities: %w", item.ID, err)
		}
		item.Shared = shared != 0
		if heartbeat.Valid {
			parsed := parseTime(heartbeat.String)
			item.LastHeartbeatAt = &parsed
		}
		agents = append(agents, item)
	}
	if err := rows.Err(); err != nil {
		return profile.PeerSnapshot{}, err
	}
	return profile.PeerSnapshot{HubID: hubID, Person: person, Device: device, Agents: agents, GeneratedAt: time.Now().UTC()}, nil
}

// ApplyPeerSnapshot atomically applies an authenticated peer's identity and
// shared Agent projection. The caller has already verified the TCP session;
// this method still checks the snapshot identities before mutating SQLite.
func (s *Store) ApplyPeerSnapshot(ctx context.Context, snapshot profile.PeerSnapshot, peer application.ConnectionPeerView) (bool, error) {
	if snapshot.SnapshotRevision == 0 {
		return false, errors.New("peer snapshot revision must be positive")
	}
	if snapshot.HubID == "" || snapshot.HubID != identity.HubID(peer.HubID) || snapshot.Person.ID == "" || snapshot.Person.ID != identity.PersonID(peer.PersonID) || snapshot.Device.ID == "" || snapshot.Device.ID != identity.DeviceID(peer.DeviceID) {
		return false, fmt.Errorf("peer snapshot identity does not match authenticated peer")
	}
	now := time.Now().UTC()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var currentRevision uint64
	err = tx.QueryRowContext(ctx, `SELECT revision FROM peer_snapshot_revisions WHERE hub_id=?`, string(snapshot.HubID)).Scan(&currentRevision)
	if errors.Is(err, sql.ErrNoRows) {
		currentRevision = 0
	} else if err != nil {
		return false, fmt.Errorf("read peer snapshot revision %s: %w", snapshot.HubID, err)
	}
	if snapshot.SnapshotRevision <= currentRevision {
		return false, nil
	}
	timezone := snapshot.Person.Timezone
	if timezone == "" {
		timezone = "UTC"
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO persons (id, display_name, avatar_uri, timezone, created_at, updated_at) VALUES (?, ?, '', ?, ?, ?) ON CONFLICT(id) DO UPDATE SET display_name=excluded.display_name, timezone=excluded.timezone, updated_at=excluded.updated_at`, string(snapshot.Person.ID), snapshot.Person.DisplayName, timezone, formatTime(now), formatTime(now)); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO devices (id, person_id, name, hostname, os, arch, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET person_id=excluded.person_id, name=excluded.name, hostname=excluded.hostname, os=excluded.os, arch=excluded.arch, updated_at=excluded.updated_at`, string(snapshot.Device.ID), string(snapshot.Person.ID), snapshot.Device.Name, snapshot.Device.Hostname, snapshot.Device.OS, snapshot.Device.Arch, formatTime(now), formatTime(now)); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO hubs (id, device_id, name, address, port, app_version, protocol_version, status, network_status, latency_ms, last_seen_at, updated_at) VALUES (?, ?, 'RelayA', ?, ?, ?, ?, 'online', 'connected', ?, ?, ?) ON CONFLICT(id) DO UPDATE SET device_id=excluded.device_id, address=excluded.address, port=excluded.port, app_version=excluded.app_version, protocol_version=excluded.protocol_version, status='online', network_status='connected', latency_ms=excluded.latency_ms, last_seen_at=excluded.last_seen_at, updated_at=excluded.updated_at`, string(snapshot.HubID), string(snapshot.Device.ID), peer.Address, peer.Port, snapshot.Device.AppVersion, peer.ProtocolVersion, peer.LatencyMS, optionalTime(peer.LastSeenAt), formatTime(now)); err != nil {
		return false, err
	}
	seenAgents := make([]string, 0, len(snapshot.Agents))
	for _, item := range snapshot.Agents {
		if item.ID == "" || item.Provider == "" || item.DisplayName == "" {
			return false, fmt.Errorf("peer snapshot contains an incomplete Agent")
		}
		capabilities, err := json.Marshal(item.Capabilities)
		if err != nil {
			return false, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO agents (id, device_id, provider, display_name, command, version, default_cwd, status, shared, capabilities_json, last_heartbeat_at, probe_latency_ms, is_default, created_at, updated_at) VALUES (?, ?, ?, ?, '', ?, '', ?, ?, ?, ?, ?, 0, ?, ?) ON CONFLICT(id) DO UPDATE SET device_id=excluded.device_id, provider=excluded.provider, display_name=excluded.display_name, version=excluded.version, status=excluded.status, shared=excluded.shared, capabilities_json=excluded.capabilities_json, last_heartbeat_at=excluded.last_heartbeat_at, probe_latency_ms=excluded.probe_latency_ms, updated_at=excluded.updated_at`, string(item.ID), string(snapshot.Device.ID), string(item.Provider), item.DisplayName, item.Version, item.Status, boolInt(item.Shared), string(capabilities), optionalTime(item.LastHeartbeatAt), item.ProbeLatencyMS, formatTime(now), formatTime(now)); err != nil {
			return false, err
		}
		seenAgents = append(seenAgents, string(item.ID))
	}
	if len(seenAgents) == 0 {
		if _, err := tx.ExecContext(ctx, `UPDATE agents SET status='offline', updated_at=? WHERE device_id=? AND shared=1`, formatTime(now), string(snapshot.Device.ID)); err != nil {
			return false, err
		}
	} else {
		placeholders := strings.TrimRight(strings.Repeat("?,", len(seenAgents)), ",")
		args := make([]any, 0, len(seenAgents)+2)
		args = append(args, formatTime(now), string(snapshot.Device.ID))
		for _, id := range seenAgents {
			args = append(args, id)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE agents SET status='offline', updated_at=? WHERE device_id=? AND shared=1 AND id NOT IN (`+placeholders+`)`, args...); err != nil {
			return false, err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO peer_snapshot_revisions (hub_id, revision, updated_at) VALUES (?, ?, ?) ON CONFLICT(hub_id) DO UPDATE SET revision=excluded.revision, updated_at=excluded.updated_at`, string(snapshot.HubID), snapshot.SnapshotRevision, formatTime(now)); err != nil {
		return false, fmt.Errorf("persist peer snapshot revision %s: %w", snapshot.HubID, err)
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

// MarkDiscoveredPeerOffline keeps the peer in Team history while removing it
// from online routing candidates after a channel closes.
func (s *Store) MarkDiscoveredPeerOffline(ctx context.Context, hubID string) error {
	now := formatTime(time.Now().UTC())
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE hubs SET status='offline', network_status='disconnected', updated_at=? WHERE id=?`, now, hubID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE agents SET status='offline', updated_at=? WHERE device_id=(SELECT device_id FROM hubs WHERE id=?) AND shared=1`, now, hubID); err != nil {
		return err
	}
	return tx.Commit()
}
