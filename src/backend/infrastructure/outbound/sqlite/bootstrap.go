package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/suxuan/suxuan/src/backend/domain/identity"
)

type BootstrapConfig struct {
	DisplayName     string
	Timezone        string
	DeviceName      string
	Hostname        string
	OS              string
	Arch            string
	SuxuanName      string
	ListenAddress   string
	Port            int
	AppVersion      string
	ProtocolVersion string
	DataDirectory   string
	FileDirectory   string
}

// EnsureLocalNode creates the stable local Person -> Device -> Hub identity once.
// Subsequent starts only refresh the runtime fields and preserve stable IDs.
func (s *Store) EnsureLocalNode(ctx context.Context, config BootstrapConfig, now time.Time) (err error) {
	if config.DisplayName == "" {
		config.DisplayName = "Local User"
	}
	if config.Timezone == "" {
		config.Timezone = "UTC"
	}
	if config.DeviceName == "" {
		config.DeviceName = "Local Device"
	}
	if config.SuxuanName == "" {
		config.SuxuanName = "Suxuan"
	}
	if config.ProtocolVersion == "" {
		config.ProtocolVersion = "1"
	}

	var personID, deviceID, hubID string
	err = s.db.QueryRowContext(ctx, `SELECT person_id, device_id, hub_id FROM local_profile LIMIT 1`).Scan(&personID, &deviceID, &hubID)
	if err == nil {
		_, err = s.db.ExecContext(ctx, `UPDATE hubs SET name=?, address=?, port=?, app_version=?, protocol_version=?, status='online', network_status='connected', last_seen_at=?, updated_at=? WHERE id=?`, config.SuxuanName, config.ListenAddress, config.Port, config.AppVersion, config.ProtocolVersion, formatTime(now), formatTime(now), hubID)
		if err != nil {
			return err
		}
		_, err = s.db.ExecContext(ctx, `UPDATE app_settings SET data_directory=CASE WHEN data_directory='' THEN ? ELSE data_directory END, file_directory=CASE WHEN file_directory='' THEN ? ELSE file_directory END, timezone=CASE WHEN timezone='UTC' THEN ? ELSE timezone END WHERE id=1`, config.DataDirectory, config.FileDirectory, config.Timezone)
		return err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}

	personID = string(identity.NewPersonID())
	deviceID = string(identity.NewDeviceID())
	hubID = string(identity.NewHubID())
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { err = rollbackError(tx, err) }()
	if _, err := tx.ExecContext(ctx, `INSERT INTO persons (id, display_name, avatar_uri, timezone, created_at, updated_at) VALUES (?, ?, '', ?, ?, ?)`, personID, config.DisplayName, config.Timezone, formatTime(now), formatTime(now)); err != nil {
		return fmt.Errorf("bootstrap person: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO devices (id, person_id, name, hostname, os, arch, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, deviceID, personID, config.DeviceName, config.Hostname, config.OS, config.Arch, formatTime(now), formatTime(now)); err != nil {
		return fmt.Errorf("bootstrap device: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO hubs (id, device_id, name, address, port, app_version, protocol_version, status, network_status, latency_ms, last_seen_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, 'online', 'connected', 0, ?, ?)`, hubID, deviceID, config.SuxuanName, config.ListenAddress, config.Port, config.AppVersion, config.ProtocolVersion, formatTime(now), formatTime(now)); err != nil {
		return fmt.Errorf("bootstrap hub: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO local_profile (person_id, device_id, hub_id) VALUES (?, ?, ?)`, personID, deviceID, hubID); err != nil {
		return fmt.Errorf("bootstrap local profile: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE app_settings SET suxuan_name=?, data_directory=?, file_directory=?, timezone=?, last_saved_at=? WHERE id=1`, config.SuxuanName, config.DataDirectory, config.FileDirectory, config.Timezone, formatTime(now)); err != nil {
		return fmt.Errorf("bootstrap settings: %w", err)
	}
	return tx.Commit()
}
