package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/suxuan/suxuan/src/backend/application"
	"github.com/suxuan/suxuan/src/backend/domain/identity"
)

type scanner interface{ Scan(...any) error }

func (s *Store) GetLocalProfile(ctx context.Context) (identity.PersonID, identity.DeviceID, identity.HubID, error) {
	var personID, deviceID, hubID string
	if err := s.db.QueryRowContext(ctx, `SELECT person_id, device_id, hub_id FROM local_profile LIMIT 1`).Scan(&personID, &deviceID, &hubID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", "", "", application.ErrNotFound
		}
		return "", "", "", err
	}
	return identity.PersonID(personID), identity.DeviceID(deviceID), identity.HubID(hubID), nil
}

func (s *Store) GetLocalNode(ctx context.Context) (application.LocalNodeView, error) {
	row := s.db.QueryRowContext(ctx, `SELECT p.id, p.display_name, p.avatar_uri,
		d.id, d.name, h.id, h.name, h.status, h.network_status, h.latency_ms,
		h.address, h.port, h.app_version, h.protocol_version
		FROM local_profile lp
		JOIN persons p ON p.id = lp.person_id
		JOIN devices d ON d.id = lp.device_id
		JOIN hubs h ON h.id = lp.hub_id LIMIT 1`)
	var value application.LocalNodeView
	var avatar string
	var address string
	var port int
	if err := row.Scan(&value.Person.PersonID, &value.Person.DisplayName, &avatar,
		&value.Device.DeviceID, &value.Device.Name, &value.Suxuan.HubID, &value.Suxuan.Name,
		&value.Suxuan.Status, &value.Suxuan.NetworkStatus, &value.Suxuan.LatencyMS,
		&address, &port, &value.Suxuan.AppVersion, &value.Suxuan.ProtocolVersion); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return value, application.ErrNotFound
		}
		return value, err
	}
	value.Person.AvatarURL = application.FormatMediaURL(avatar)
	value.Suxuan.ListenAddress = joinAddress(address, port)
	return value, nil
}

func (s *Store) GetOverview(ctx context.Context, personID identity.PersonID, recentLimit, onlineLimit int, now time.Time) (application.OverviewView, error) {
	local, err := s.GetLocalNode(ctx)
	if err != nil {
		return application.OverviewView{}, err
	}
	settings, err := s.GetSettings(ctx)
	if err != nil {
		return application.OverviewView{}, err
	}
	location, err := time.LoadLocation(settings.Timezone)
	if err != nil {
		location = time.UTC
	}
	localNow := now.In(location)
	dayStartLocal := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, location)
	dayStart := dayStartLocal.UTC()

	counts := application.TaskCounts{Timezone: location.String(), DayStartedAt: dayStart}
	if err := s.db.QueryRowContext(ctx, `SELECT
		COALESCE(SUM(CASE WHEN target_person_id = ? AND status = 'pending_acceptance' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN target_person_id = ? AND status IN ('accepted','starting','running') THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN target_person_id = ? AND status = 'completed' AND completed_at >= ? THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN origin_person_id = ? AND created_at >= ? THEN 1 ELSE 0 END), 0)
		FROM tasks`, string(personID), string(personID), string(personID), formatTime(dayStart), string(personID), formatTime(dayStart)).Scan(
		&counts.PendingInbox, &counts.Running, &counts.CompletedToday, &counts.SentToday,
	); err != nil {
		return application.OverviewView{}, err
	}

	recent, err := s.listRecentTasks(ctx, personID, recentLimit)
	if err != nil {
		return application.OverviewView{}, err
	}
	online, totalOnline, err := s.listOnlinePeople(ctx, onlineLimit)
	if err != nil {
		return application.OverviewView{}, err
	}
	_, deviceID, _, err := s.GetLocalProfile(ctx)
	if err != nil {
		return application.OverviewView{}, err
	}
	agents, err := s.ListLocalAgents(ctx, deviceID, "", false)
	if err != nil {
		return application.OverviewView{}, err
	}
	return application.OverviewView{
		Suxuan: local.Suxuan, TaskCounts: counts, RecentTasks: recent,
		OnlineMembers: application.OnlineMembersView{Total: totalOnline, Items: online},
		LocalAgents:   agents, GeneratedAt: now.UTC(),
	}, nil
}

func (s *Store) listRecentTasks(ctx context.Context, personID identity.PersonID, limit int) ([]application.TaskSummary, error) {
	rows, err := s.db.QueryContext(ctx, taskSummarySelect+`
		WHERE t.origin_person_id = ? OR t.target_person_id = ?
		ORDER BY t.updated_at DESC LIMIT ?`, string(personID), string(personID), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanTaskSummaries(rows)
}

func (s *Store) listOnlinePeople(ctx context.Context, limit int) ([]application.PersonRef, int, error) {
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(DISTINCT p.id) FROM persons p JOIN devices d ON d.person_id=p.id JOIN hubs h ON h.device_id=d.id WHERE h.status='online'`).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT p.id, p.display_name, p.avatar_uri
		FROM persons p JOIN devices d ON d.person_id=p.id JOIN hubs h ON h.device_id=d.id
		WHERE h.status='online' ORDER BY h.last_seen_at DESC, p.display_name LIMIT ?`, limit)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := make([]application.PersonRef, 0)
	for rows.Next() {
		var value application.PersonRef
		var avatar string
		if err := rows.Scan(&value.PersonID, &value.DisplayName, &avatar); err != nil {
			return nil, 0, err
		}
		value.AvatarURL = application.FormatMediaURL(avatar)
		items = append(items, value)
	}
	return items, total, rows.Err()
}

func (s *Store) personRef(ctx context.Context, personID identity.PersonID) (application.PersonRef, error) {
	var value application.PersonRef
	var avatar string
	if err := s.db.QueryRowContext(ctx, `SELECT id, display_name, avatar_uri FROM persons WHERE id=?`, string(personID)).Scan(&value.PersonID, &value.DisplayName, &avatar); err != nil {
		return value, err
	}
	value.AvatarURL = application.FormatMediaURL(avatar)
	return value, nil
}

func joinAddress(address string, port int) string {
	if port <= 0 {
		return address
	}
	return fmt.Sprintf("%s:%d", address, port)
}

func optionalString[T ~string](value *T) *string {
	if value == nil {
		return nil
	}
	return new(string(*value))
}

var _ application.DesktopRepository = (*Store)(nil)
