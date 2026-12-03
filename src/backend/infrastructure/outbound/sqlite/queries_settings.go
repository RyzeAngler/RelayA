package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/suxuan/suxuan/src/backend/application"
	"github.com/suxuan/suxuan/src/backend/domain/agent"
	"github.com/suxuan/suxuan/src/backend/domain/identity"
)

func (s *Store) GetSettings(ctx context.Context) (application.SettingsView, error) {
	local, err := s.GetLocalNode(ctx)
	if err != nil {
		return application.SettingsView{}, err
	}
	var value application.SettingsView
	value.Profile = local.Person
	value.Suxuan = local.Suxuan
	var defaultAgent sql.NullString
	var received, completed int
	var saved string
	if err := s.db.QueryRowContext(ctx, `SELECT default_agent_id, data_directory, file_directory, notify_task_received, notify_task_completed, timezone, revision, last_saved_at FROM app_settings WHERE id=1`).Scan(
		&defaultAgent, &value.Storage.DataDirectory, &value.Storage.FileDirectory, &received, &completed, &value.Timezone, &value.Revision, &saved,
	); err != nil {
		return value, err
	}
	value.Notifications.TaskReceived = received != 0
	value.Notifications.TaskCompleted = completed != 0
	value.LastSavedAt = parseTime(saved)
	if defaultAgent.Valid {
		value.DefaultAgentID = new(defaultAgent.String)
		var provider string
		if err := s.db.QueryRowContext(ctx, `SELECT provider FROM agents WHERE id=?`, defaultAgent.String).Scan(&provider); err != nil {
			return value, fmt.Errorf("load default Agent %s: %w", defaultAgent.String, err)
		}
		value.DefaultAgentType = new(agent.Provider(provider).ExternalType())
	}
	return value, nil
}

func (s *Store) UpdateSettings(ctx context.Context, expectedRevision uint64, patch application.SettingsPatch, now time.Time) (_ application.SettingsUpdateResult, err error) {
	current, err := s.GetSettings(ctx)
	if err != nil {
		return application.SettingsUpdateResult{}, err
	}
	if current.Revision != expectedRevision {
		return application.SettingsUpdateResult{}, application.ErrRevisionConflict
	}
	result := application.SettingsUpdateResult{RestartFields: make([]string, 0)}
	if patch.Profile != nil && patch.Profile.DisplayName != nil && strings.TrimSpace(*patch.Profile.DisplayName) == "" {
		return result, application.ErrSettingsInvalid
	}
	if patch.Suxuan != nil && patch.Suxuan.Name != nil && strings.TrimSpace(*patch.Suxuan.Name) == "" {
		return result, application.ErrSettingsInvalid
	}
	if patch.Storage != nil {
		for name, path := range map[string]*string{"storage.data_directory": patch.Storage.DataDirectory, "storage.file_directory": patch.Storage.FileDirectory} {
			if path != nil {
				previous := current.Storage.FileDirectory
				if name == "storage.data_directory" {
					previous = current.Storage.DataDirectory
				}
				if *path != previous {
					result.RestartFields = append(result.RestartFields, name)
				}
			}
		}
	}
	personID, deviceID, hubID, err := s.GetLocalProfile(ctx)
	if err != nil {
		return result, err
	}
	if patch.DefaultAgentID != nil {
		var count int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM agents WHERE id=? AND device_id=?`, *patch.DefaultAgentID, string(deviceID)).Scan(&count); err != nil {
			return result, err
		}
		if count == 0 {
			return result, application.ErrAgentNotLocal
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer func() { err = rollbackError(tx, err) }()
	if patch.Profile != nil && patch.Profile.DisplayName != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE persons SET display_name=?, updated_at=? WHERE id=?`, strings.TrimSpace(*patch.Profile.DisplayName), formatTime(now), string(personID)); err != nil {
			return result, err
		}
	}
	if patch.Suxuan != nil && patch.Suxuan.Name != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE hubs SET name=?, updated_at=? WHERE id=?`, strings.TrimSpace(*patch.Suxuan.Name), formatTime(now), string(hubID)); err != nil {
			return result, err
		}
	}
	var defaultID any
	if current.DefaultAgentID != nil {
		defaultID = *current.DefaultAgentID
	}
	dataDirectory := current.Storage.DataDirectory
	fileDirectory := current.Storage.FileDirectory
	notifyReceived := current.Notifications.TaskReceived
	notifyCompleted := current.Notifications.TaskCompleted
	if patch.DefaultAgentID != nil {
		defaultID = *patch.DefaultAgentID
		if _, err := tx.ExecContext(ctx, `UPDATE agents SET is_default=CASE WHEN id=? THEN 1 ELSE 0 END WHERE device_id=?`, *patch.DefaultAgentID, string(deviceID)); err != nil {
			return result, err
		}
	}
	if patch.Storage != nil {
		if patch.Storage.DataDirectory != nil {
			dataDirectory = *patch.Storage.DataDirectory
		}
		if patch.Storage.FileDirectory != nil {
			fileDirectory = *patch.Storage.FileDirectory
		}
	}
	if dataDirectory == fileDirectory && dataDirectory != "" {
		return result, application.ErrSettingsInvalid
	}
	if patch.Notifications != nil {
		if patch.Notifications.TaskReceived != nil {
			notifyReceived = *patch.Notifications.TaskReceived
		}
		if patch.Notifications.TaskCompleted != nil {
			notifyCompleted = *patch.Notifications.TaskCompleted
		}
	}
	updateResult, err := tx.ExecContext(ctx, `UPDATE app_settings SET default_agent_id=?, data_directory=?, file_directory=?, notify_task_received=?, notify_task_completed=?, revision=revision+1, last_saved_at=? WHERE id=1 AND revision=?`, defaultID, dataDirectory, fileDirectory, boolInt(notifyReceived), boolInt(notifyCompleted), formatTime(now), expectedRevision)
	if err != nil {
		return result, err
	}
	affected, err := updateResult.RowsAffected()
	if err != nil {
		return result, err
	}
	if affected != 1 {
		return result, application.ErrRevisionConflict
	}
	if err := tx.Commit(); err != nil {
		return result, err
	}
	updated, err := s.GetSettings(ctx)
	if err != nil {
		return result, err
	}
	result.Settings = updated
	sort.Strings(result.RestartFields)
	result.RestartRequired = len(result.RestartFields) > 0
	return result, nil
}

func (s *Store) PutAvatar(ctx context.Context, personID identity.PersonID, mimeType string, content []byte, now time.Time) (_ application.MediaView, err error) {
	digest := sha256.Sum256(content)
	id := string(identity.NewArtifactID())
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return application.MediaView{}, err
	}
	defer func() { err = rollbackError(tx, err) }()
	if _, err := tx.ExecContext(ctx, `INSERT INTO media (id, owner_person_id, kind, mime_type, size_bytes, sha256, content, created_at, updated_at) VALUES (?, ?, 'avatar', ?, ?, ?, ?, ?, ?)`, id, string(personID), mimeType, len(content), hex.EncodeToString(digest[:]), content, formatTime(now), formatTime(now)); err != nil {
		return application.MediaView{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE persons SET avatar_uri=?, updated_at=? WHERE id=?`, id, formatTime(now), string(personID)); err != nil {
		return application.MediaView{}, err
	}
	if err := tx.Commit(); err != nil {
		return application.MediaView{}, err
	}
	return application.MediaView{MediaID: id, AvatarURL: application.MediaURLPrefix + id, MIMEType: mimeType, SizeBytes: int64(len(content)), UpdatedAt: now.UTC()}, nil
}

func (s *Store) GetMedia(ctx context.Context, mediaID string) (application.Media, error) {
	var value application.Media
	var updated string
	if err := s.db.QueryRowContext(ctx, `SELECT id, mime_type, size_bytes, sha256, content, updated_at FROM media WHERE id=?`, mediaID).Scan(&value.ID, &value.MIMEType, &value.SizeBytes, &value.SHA256, &value.Content, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return value, application.ErrNotFound
		}
		return value, err
	}
	value.UpdatedAt = parseTime(updated)
	digest := sha256.Sum256(value.Content)
	if hex.EncodeToString(digest[:]) != value.SHA256 {
		return application.Media{}, application.ErrMediaIntegrity
	}
	return value, nil
}
