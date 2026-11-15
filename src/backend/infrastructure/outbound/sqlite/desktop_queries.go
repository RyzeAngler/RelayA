package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/relaya/relaya/src/backend/application"
	"github.com/relaya/relaya/src/backend/domain/agent"
	"github.com/relaya/relaya/src/backend/domain/artifact"
	"github.com/relaya/relaya/src/backend/domain/contextbundle"
	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/domain/task"
)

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
		&value.Device.DeviceID, &value.Device.Name, &value.RelayA.HubID, &value.RelayA.Name,
		&value.RelayA.Status, &value.RelayA.NetworkStatus, &value.RelayA.LatencyMS,
		&address, &port, &value.RelayA.AppVersion, &value.RelayA.ProtocolVersion); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return value, application.ErrNotFound
		}
		return value, err
	}
	value.Person.AvatarURL = mediaURL(avatar)
	value.RelayA.ListenAddress = joinAddress(address, port)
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
		RelayA: local.RelayA, TaskCounts: counts, RecentTasks: recent,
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
		value.AvatarURL = mediaURL(avatar)
		items = append(items, value)
	}
	return items, total, rows.Err()
}

func (s *Store) ListTeamMembers(ctx context.Context, filter application.TeamMemberFilter) (application.TeamMemberPage, error) {
	where, args := teamWhere(filter)
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM persons p WHERE `+where, args...).Scan(&total); err != nil {
		return application.TeamMemberPage{}, err
	}
	order := teamOrder(filter.Sort)
	query := `SELECT p.id, p.display_name, p.avatar_uri, p.timezone,
		(SELECT d.id FROM devices d JOIN hubs h ON h.device_id=d.id WHERE d.person_id=p.id ORDER BY CASE WHEN h.status='online' THEN 0 ELSE 1 END, h.last_seen_at DESC, h.updated_at DESC LIMIT 1)
		FROM persons p WHERE ` + where + ` ORDER BY ` + order + ` LIMIT ? OFFSET ?`
	queryArgs := append(append([]any(nil), args...), filter.PageSize, (filter.Page-1)*filter.PageSize)
	rows, err := s.db.QueryContext(ctx, query, queryArgs...)
	if err != nil {
		return application.TeamMemberPage{}, err
	}
	items := make([]application.TeamMemberView, 0)
	deviceIDs := make([]string, 0)
	for rows.Next() {
		var value application.TeamMemberView
		var avatar string
		var currentDevice sql.NullString
		if err := rows.Scan(&value.PersonID, &value.DisplayName, &avatar, &value.Timezone, &currentDevice); err != nil {
			rows.Close()
			return application.TeamMemberPage{}, err
		}
		value.AvatarURL = mediaURL(avatar)
		items = append(items, value)
		deviceIDs = append(deviceIDs, currentDevice.String)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return application.TeamMemberPage{}, err
	}
	if err := rows.Close(); err != nil {
		return application.TeamMemberPage{}, err
	}
	// Do not issue nested queries while rows is open. Store intentionally uses
	// one SQLite connection so transactions and in-memory test databases have
	// deterministic semantics.
	for index := range items {
		if deviceIDs[index] == "" {
			setMemberOffline(&items[index], "no_compatible_device")
			continue
		}
		device, err := s.getTeamDevice(ctx, deviceIDs[index])
		if err != nil {
			return application.TeamMemberPage{}, err
		}
		items[index].CurrentDevice = &device
		items[index].CurrentDeviceID = stringPtr(device.DeviceID)
		items[index].LastSeenAt = device.LastSeenAt
		applyPresence(&items[index], device)
	}
	return application.TeamMemberPage{Items: items, Pagination: application.NewPagination(filter.Page, filter.PageSize, total)}, nil
}

func teamWhere(filter application.TeamMemberFilter) (string, []any) {
	conditions := []string{"1=1"}
	args := make([]any, 0)
	if query := strings.TrimSpace(filter.Query); query != "" {
		like := "%" + strings.ToLower(query) + "%"
		conditions = append(conditions, `(lower(p.display_name) LIKE ? OR lower(p.id) LIKE ? OR EXISTS (SELECT 1 FROM devices sd WHERE sd.person_id=p.id AND lower(sd.name) LIKE ?))`)
		args = append(args, like, like, like)
	}
	online := `EXISTS (SELECT 1 FROM devices pd JOIN hubs ph ON ph.device_id=pd.id WHERE pd.person_id=p.id AND ph.status='online')`
	receivable := `EXISTS (SELECT 1 FROM devices rd JOIN hubs rh ON rh.device_id=rd.id WHERE rd.person_id=p.id AND rh.status='online' AND rh.network_status='connected' AND rh.protocol_version='1' AND EXISTS (SELECT 1 FROM agents ra WHERE ra.device_id=rd.id AND ra.shared=1 AND ra.status IN ('online','degraded') AND json_extract(ra.capabilities_json, '$.start') = 1))`
	if filter.PresenceStatus == "online" {
		conditions = append(conditions, online)
	} else if filter.PresenceStatus == "offline" {
		conditions = append(conditions, "NOT "+online)
	}
	if filter.CanReceiveTasks != nil {
		if *filter.CanReceiveTasks {
			conditions = append(conditions, receivable)
		} else {
			conditions = append(conditions, "NOT "+receivable)
		}
	}
	return strings.Join(conditions, " AND "), args
}

func teamOrder(value string) string {
	switch value {
	case "display_name":
		return "p.display_name ASC"
	case "-display_name":
		return "p.display_name DESC"
	case "last_seen_at":
		return `(SELECT MAX(h.updated_at) FROM devices d JOIN hubs h ON h.device_id=d.id WHERE d.person_id=p.id) ASC`
	case "-last_seen_at":
		return `(SELECT MAX(h.updated_at) FROM devices d JOIN hubs h ON h.device_id=d.id WHERE d.person_id=p.id) DESC`
	case "latency_ms":
		return `(SELECT MIN(h.latency_ms) FROM devices d JOIN hubs h ON h.device_id=d.id WHERE d.person_id=p.id AND h.status='online') ASC`
	case "-latency_ms":
		return `(SELECT MAX(h.latency_ms) FROM devices d JOIN hubs h ON h.device_id=d.id WHERE d.person_id=p.id AND h.status='online') DESC`
	default:
		return `CASE WHEN EXISTS (SELECT 1 FROM devices d JOIN hubs h ON h.device_id=d.id WHERE d.person_id=p.id AND h.status='online') THEN 0 ELSE 1 END, (SELECT MAX(h.updated_at) FROM devices d JOIN hubs h ON h.device_id=d.id WHERE d.person_id=p.id) DESC, p.display_name`
	}
}

func (s *Store) GetTeamMember(ctx context.Context, personID identity.PersonID) (application.TeamMemberView, error) {
	var value application.TeamMemberView
	var avatar string
	if err := s.db.QueryRowContext(ctx, `SELECT id, display_name, avatar_uri, timezone FROM persons WHERE id=?`, string(personID)).Scan(&value.PersonID, &value.DisplayName, &avatar, &value.Timezone); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return value, application.ErrNotFound
		}
		return value, err
	}
	value.AvatarURL = mediaURL(avatar)
	rows, err := s.db.QueryContext(ctx, `SELECT d.id FROM devices d WHERE d.person_id=? ORDER BY d.updated_at DESC`, string(personID))
	if err != nil {
		return value, err
	}
	deviceIDs := make([]string, 0)
	for rows.Next() {
		var deviceID string
		if err := rows.Scan(&deviceID); err != nil {
			rows.Close()
			return value, err
		}
		deviceIDs = append(deviceIDs, deviceID)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return value, err
	}
	if err := rows.Close(); err != nil {
		return value, err
	}
	for _, deviceID := range deviceIDs {
		device, err := s.getTeamDevice(ctx, deviceID)
		if err != nil {
			return value, err
		}
		value.Devices = append(value.Devices, device)
	}
	sort.SliceStable(value.Devices, func(i, j int) bool {
		return value.Devices[i].RelayA != nil && value.Devices[i].RelayA.Status == "online" && (value.Devices[j].RelayA == nil || value.Devices[j].RelayA.Status != "online")
	})
	if len(value.Devices) > 0 {
		value.CurrentDevice = &value.Devices[0]
		value.CurrentDeviceID = stringPtr(value.Devices[0].DeviceID)
		value.LastSeenAt = value.Devices[0].LastSeenAt
		applyPresence(&value, value.Devices[0])
	} else {
		setMemberOffline(&value, "no_compatible_device")
	}
	return value, nil
}

func (s *Store) getTeamDevice(ctx context.Context, deviceID string) (application.TeamDeviceView, error) {
	var value application.TeamDeviceView
	var hubID, hubName, status, networkStatus, address, appVersion, protocolVersion sql.NullString
	var port, latency sql.NullInt64
	var lastSeen sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT d.id, d.name, d.hostname, d.os, d.arch,
		h.id, h.name, h.status, h.network_status, h.latency_ms, h.address, h.port, h.app_version, h.protocol_version, h.last_seen_at,
		EXISTS (SELECT 1 FROM agents a WHERE a.device_id=d.id AND a.shared=1 AND a.status IN ('online','degraded') AND json_extract(a.capabilities_json, '$.start') = 1)
		FROM devices d LEFT JOIN hubs h ON h.device_id=d.id WHERE d.id=?`, deviceID).Scan(
		&value.DeviceID, &value.Name, &value.Hostname, &value.OS, &value.Arch,
		&hubID, &hubName, &status, &networkStatus, &latency, &address, &port, &appVersion, &protocolVersion, &lastSeen, &value.HasSupportedAgent,
	)
	if err != nil {
		return value, err
	}
	if hubID.Valid {
		value.RelayAVersion = appVersion.String
		value.RelayA = &application.RelayAState{HubID: hubID.String, Name: hubName.String, Status: status.String, NetworkStatus: networkStatus.String, LatencyMS: int(latency.Int64), ListenAddress: joinAddress(address.String, int(port.Int64)), AppVersion: appVersion.String, ProtocolVersion: protocolVersion.String}
		if lastSeen.Valid {
			seen := parseTime(lastSeen.String)
			value.LastSeenAt = &seen
			value.RelayA.LastSeenAt = &seen
		}
	}
	return value, nil
}

func applyPresence(member *application.TeamMemberView, device application.TeamDeviceView) {
	if device.RelayA == nil || device.RelayA.Status != "online" {
		setMemberOffline(member, "offline")
		return
	}
	member.PresenceStatus = "online"
	latency := device.RelayA.LatencyMS
	member.LatencyMS = &latency
	member.CanReceiveTasks = device.RelayA.NetworkStatus == "connected" && device.RelayA.ProtocolVersion == "1" && device.HasSupportedAgent
	if !member.CanReceiveTasks {
		reason := "protocol_incompatible"
		if device.RelayA.NetworkStatus != "connected" {
			reason = "receive_disabled"
		} else if !device.HasSupportedAgent {
			reason = "no_supported_agent"
		}
		member.CannotReceiveReason = &reason
	}
	// The Hub's latest observation is used as the member presence timestamp.
	member.LastSeenAt = device.LastSeenAt
}

func setMemberOffline(member *application.TeamMemberView, reasonValue string) {
	member.PresenceStatus = "offline"
	member.CanReceiveTasks = false
	member.LatencyMS = nil
	member.CannotReceiveReason = stringPtr(reasonValue)
}

func (s *Store) ListTaskViews(ctx context.Context, personID identity.PersonID, filter application.TaskListFilter) (application.TaskPage, error) {
	column := "t.target_person_id"
	if filter.Mailbox == "sent" {
		column = "t.origin_person_id"
	}
	conditions := []string{column + " = ?"}
	args := []any{string(personID)}
	if len(filter.StatusGroups) > 0 {
		placeholders := make([]string, 0, len(filter.StatusGroups))
		for _, group := range filter.StatusGroups {
			placeholders = append(placeholders, "?")
			args = append(args, group)
		}
		conditions = append(conditions, taskStatusGroupSQL("t.status")+" IN ("+strings.Join(placeholders, ",")+")")
	}
	where := strings.Join(conditions, " AND ")
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks t WHERE `+where, args...).Scan(&total); err != nil {
		return application.TaskPage{}, err
	}
	order := taskOrder(filter.Sort, filter.Mailbox)
	queryArgs := append(append([]any(nil), args...), filter.PageSize, (filter.Page-1)*filter.PageSize)
	rows, err := s.db.QueryContext(ctx, taskSummarySelect+` WHERE `+where+` ORDER BY `+order+` LIMIT ? OFFSET ?`, queryArgs...)
	if err != nil {
		return application.TaskPage{}, err
	}
	defer rows.Close()
	items, err := scanTaskSummaries(rows)
	if err != nil {
		return application.TaskPage{}, err
	}
	return application.TaskPage{Items: items, Pagination: application.NewPagination(filter.Page, filter.PageSize, total)}, nil
}

const taskSummarySelect = `SELECT t.id, t.title,
	op.id, op.display_name, op.avatar_uri,
	rp.id, rp.display_name, rp.avatar_uri,
	t.created_at, t.received_at, t.updated_at, t.status, t.revision
	FROM tasks t
	JOIN persons op ON op.id=t.origin_person_id
	JOIN persons rp ON rp.id=t.target_person_id`

func scanTaskSummaries(rows *sql.Rows) ([]application.TaskSummary, error) {
	items := make([]application.TaskSummary, 0)
	for rows.Next() {
		var value application.TaskSummary
		var senderAvatar, recipientAvatar string
		var created, updated string
		var received sql.NullString
		if err := rows.Scan(&value.TaskID, &value.Title,
			&value.Sender.PersonID, &value.Sender.DisplayName, &senderAvatar,
			&value.Recipient.PersonID, &value.Recipient.DisplayName, &recipientAvatar,
			&created, &received, &updated, &value.Status, &value.Revision); err != nil {
			return nil, err
		}
		value.Sender.AvatarURL = mediaURL(senderAvatar)
		value.Recipient.AvatarURL = mediaURL(recipientAvatar)
		value.CreatedAt = parseTime(created)
		value.ReceivedAt = parseNullableTime(received)
		value.UpdatedAt = parseTime(updated)
		value.StatusGroup = application.TaskStatusGroup(task.Status(value.Status))
		items = append(items, value)
	}
	return items, rows.Err()
}

func taskStatusGroupSQL(column string) string {
	return `CASE WHEN ` + column + ` IN ('queued','pending_acceptance') THEN 'pending' WHEN ` + column + ` IN ('accepted','starting','running') THEN 'running' WHEN ` + column + `='completed' THEN 'completed' WHEN ` + column + `='rejected' THEN 'rejected' WHEN ` + column + `='failed' THEN 'failed' WHEN ` + column + `='cancelled' THEN 'cancelled' ELSE 'failed' END`
}

func taskOrder(value, mailbox string) string {
	allowed := map[string]string{"created_at": "t.created_at ASC", "-created_at": "t.created_at DESC", "received_at": "t.received_at ASC", "-received_at": "t.received_at DESC", "updated_at": "t.updated_at ASC", "-updated_at": "t.updated_at DESC"}
	if order, ok := allowed[value]; ok {
		return order
	}
	if mailbox == "inbox" {
		return "t.received_at DESC, t.created_at DESC"
	}
	return "t.created_at DESC"
}

func (s *Store) GetTaskDetail(ctx context.Context, taskID identity.TaskID, personID identity.PersonID, includeEligible bool) (application.TaskDetailView, error) {
	value, err := s.Repositories().Tasks.Get(ctx, taskID)
	if err != nil {
		if errors.Is(err, application.ErrNotFound) {
			return application.TaskDetailView{}, application.ErrNotFound
		}
		return application.TaskDetailView{}, err
	}
	if value.OriginPersonID != personID && value.TargetPersonID != personID {
		return application.TaskDetailView{}, application.ErrForbidden
	}
	sender, err := s.personRef(ctx, value.OriginPersonID)
	if err != nil {
		return application.TaskDetailView{}, err
	}
	recipient, err := s.personRef(ctx, value.TargetPersonID)
	if err != nil {
		return application.TaskDetailView{}, err
	}
	bundle, err := s.Repositories().Contexts.Get(ctx, value.ContextBundleID)
	if err != nil {
		return application.TaskDetailView{}, err
	}
	assigned := optionalString(value.AssignedAgentID)
	files, err := inputFiles(bundle)
	if err != nil {
		return application.TaskDetailView{}, err
	}
	detail := application.TaskDetailView{
		TaskID: string(value.ID), Payload: application.TaskPayloadView{Title: value.Title, Description: value.Description, ExpectedResult: value.ExpectedOutput, InputFiles: files, ContextItems: contextItems(bundle)},
		Sender: sender, Recipient: recipient, CreatedAt: value.CreatedAt, ReceivedAt: value.ReceivedAt, UpdatedAt: value.UpdatedAt,
		Status: string(value.Status), StatusGroup: application.TaskStatusGroup(value.Status), AssignedAgentID: assigned,
		AcceptedAt: value.AcceptedAt, CancelRequestedAt: value.CancelRequestedAt, Revision: value.Revision,
	}
	if value.ResultBundleID != nil {
		storedResult, resultErr := s.Repositories().Results.Get(ctx, *value.ResultBundleID)
		if resultErr != nil {
			return application.TaskDetailView{}, fmt.Errorf("load task result: %w", resultErr)
		}
		outcome := &application.TaskOutcomeView{
			Status: string(value.Status), Summary: storedResult.Summary,
			StartedAt: value.StartedAt, CompletedAt: value.CompletedAt,
			Items:     make([]application.ResultItemView, 0, len(storedResult.Items)),
			Artifacts: make([]application.ResultArtifact, 0),
		}
		seenArtifacts := make(map[identity.ArtifactID]struct{})
		for _, item := range storedResult.Items {
			itemView := application.ResultItemView{ID: item.ID, Ordinal: item.Ordinal, Kind: string(item.Kind), Title: item.Title, Content: item.Content, ArtifactID: optionalString(item.ArtifactID)}
			outcome.Items = append(outcome.Items, itemView)
			if item.ArtifactID == nil {
				continue
			}
			if _, seen := seenArtifacts[*item.ArtifactID]; seen {
				continue
			}
			seenArtifacts[*item.ArtifactID] = struct{}{}
			storedArtifact, artifactErr := s.Repositories().Artifacts.Get(ctx, *item.ArtifactID)
			if artifactErr != nil {
				return application.TaskDetailView{}, fmt.Errorf("load result artifact %s: %w", *item.ArtifactID, artifactErr)
			}
			outcome.Artifacts = append(outcome.Artifacts, application.ResultArtifact{ArtifactID: string(storedArtifact.ID), Name: storedArtifact.Name, MIMEType: storedArtifact.MIMEType, SizeBytes: storedArtifact.SizeBytes, Availability: string(storedArtifact.Status)})
		}
		detail.Outcome = outcome
	}
	if value.Status == task.StatusFailed {
		detail.Outcome = &application.TaskOutcomeView{Status: string(value.Status), Failure: &application.FailureView{Code: value.FailureCode, Message: value.FailureMessage}, StartedAt: value.StartedAt, CompletedAt: value.CompletedAt}
	}
	fileIndex := 0
	for _, item := range bundle.Items {
		if item.Kind != contextbundle.KindFileReference && item.Kind != contextbundle.KindArtifact {
			continue
		}
		if item.ArtifactID != nil {
			stored, artifactErr := s.Repositories().Artifacts.Get(ctx, *item.ArtifactID)
			if artifactErr != nil {
				if errors.Is(artifactErr, application.ErrNotFound) {
					detail.Payload.InputFiles[fileIndex].Availability = "missing"
				} else {
					return application.TaskDetailView{}, fmt.Errorf("load input artifact %s: %w", *item.ArtifactID, artifactErr)
				}
			} else {
				detail.Payload.InputFiles[fileIndex].Availability = string(stored.Status)
			}
		}
		fileIndex++
	}
	detail.Permissions.CanAccept = value.TargetPersonID == personID && value.Status == task.StatusPendingAcceptance
	detail.Permissions.CanReject = detail.Permissions.CanAccept
	detail.Permissions.CanExecute = value.TargetPersonID == personID && value.Status == task.StatusAccepted && value.CurrentAttemptID == nil
	if includeEligible && (detail.Permissions.CanAccept || detail.Permissions.CanExecute) {
		_, deviceID, _, err := s.GetLocalProfile(ctx)
		if err != nil {
			return application.TaskDetailView{}, err
		}
		detail.EligibleAgents, err = s.ListLocalAgents(ctx, deviceID, "", true)
		if err != nil {
			return application.TaskDetailView{}, err
		}
		for index := range detail.EligibleAgents {
			agentValue := &detail.EligibleAgents[index]
			agentValue.Selectable = agentValue.Status == "online" && agentValue.Availability == "idle" && agentValue.Capabilities != nil && agentValue.Capabilities.Start
			if !agentValue.Selectable {
				reason := agentValue.Availability
				if agentValue.Status != "online" {
					reason = "offline"
				} else if agentValue.Capabilities == nil || !agentValue.Capabilities.Start {
					reason = "start_unsupported"
				}
				agentValue.UnavailableReason = &reason
			}
		}
	}
	return detail, nil
}

func contextItems(bundle contextbundle.Bundle) []application.TaskContextItemView {
	items := make([]application.TaskContextItemView, 0, len(bundle.Items))
	for _, item := range bundle.Items {
		view := application.TaskContextItemView{Kind: string(item.Kind), Title: item.Title, Text: item.Text, URI: item.URI}
		if item.Kind == contextbundle.KindFileReference || item.Kind == contextbundle.KindArtifact {
			view.Text = ""
			view.URI = ""
		}
		items = append(items, view)
	}
	return items
}

func inputFiles(bundle contextbundle.Bundle) ([]application.TaskInputFileView, error) {
	items := make([]application.TaskInputFileView, 0)
	for _, item := range bundle.Items {
		if item.Kind != contextbundle.KindFileReference && item.Kind != contextbundle.KindArtifact {
			continue
		}
		metadata := struct {
			FileID       string `json:"file_id"`
			Name         string `json:"name"`
			MIMEType     string `json:"mime_type"`
			SizeBytes    int64  `json:"size_bytes"`
			Availability string `json:"availability"`
		}{}
		if len(item.MetadataJSON) > 0 {
			if err := json.Unmarshal(item.MetadataJSON, &metadata); err != nil {
				return nil, fmt.Errorf("decode input file metadata %q: %w", item.Title, err)
			}
		}
		if metadata.FileID == "" {
			metadata.FileID = item.ID
			if item.ArtifactID != nil {
				metadata.FileID = string(*item.ArtifactID)
			}
		}
		if metadata.Name == "" {
			metadata.Name = item.Title
		}
		if metadata.MIMEType == "" {
			metadata.MIMEType = "application/octet-stream"
		}
		if metadata.Availability == "" {
			metadata.Availability = "missing"
		}
		items = append(items, application.TaskInputFileView{FileID: metadata.FileID, Name: metadata.Name, MIMEType: metadata.MIMEType, SizeBytes: metadata.SizeBytes, Availability: metadata.Availability})
	}
	return items, nil
}

func (s *Store) TaskInputFilesReady(ctx context.Context, taskID identity.TaskID) (bool, error) {
	value, err := s.Repositories().Tasks.Get(ctx, taskID)
	if err != nil {
		return false, err
	}
	bundle, err := s.Repositories().Contexts.Get(ctx, value.ContextBundleID)
	if err != nil {
		return false, err
	}
	files, err := inputFiles(bundle)
	if err != nil {
		return false, err
	}
	for _, file := range files {
		if file.Availability != "ready" {
			return false, nil
		}
	}
	for _, item := range bundle.Items {
		if item.ArtifactID == nil {
			continue
		}
		stored, artifactErr := s.Repositories().Artifacts.Get(ctx, *item.ArtifactID)
		if artifactErr != nil {
			if errors.Is(artifactErr, application.ErrNotFound) {
				return false, nil
			}
			return false, fmt.Errorf("load input artifact %s: %w", *item.ArtifactID, artifactErr)
		}
		if stored.Status != artifact.StatusReady {
			return false, nil
		}
	}
	return true, nil
}

func (s *Store) personRef(ctx context.Context, personID identity.PersonID) (application.PersonRef, error) {
	var value application.PersonRef
	var avatar string
	if err := s.db.QueryRowContext(ctx, `SELECT id, display_name, avatar_uri FROM persons WHERE id=?`, string(personID)).Scan(&value.PersonID, &value.DisplayName, &avatar); err != nil {
		return value, err
	}
	value.AvatarURL = mediaURL(avatar)
	return value, nil
}

func (s *Store) ListLocalAgents(ctx context.Context, deviceID identity.DeviceID, agentType string, includeCapabilities bool) ([]application.LocalAgentView, error) {
	conditions := "a.device_id=?"
	args := []any{string(deviceID)}
	if agentType != "" {
		provider := agentType
		if agentType == "claude" {
			provider = "claude-code"
		}
		conditions += " AND a.provider=?"
		args = append(args, provider)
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

type scanner interface{ Scan(...any) error }

func scanAgent(row scanner, includeCapabilities bool) (application.LocalAgentView, error) {
	var value application.LocalAgentView
	var provider, capabilities string
	var heartbeat, taskID, taskTitle sql.NullString
	var isDefault int
	if err := row.Scan(&value.AgentID, &provider, &value.DisplayName, &value.Version, &value.Status,
		&heartbeat, &value.ProbeLatencyMS, &isDefault, &capabilities, &taskID, &taskTitle); err != nil {
		return value, err
	}
	value.AgentType = externalAgentType(provider)
	value.CapabilityLabel = capabilityLabel(value.AgentType)
	value.LastHeartbeatAt = parseNullableTime(heartbeat)
	value.IsDefault = isDefault != 0
	value.Availability = "idle"
	if value.Status != "online" {
		value.Availability = "unavailable"
	}
	if taskID.Valid {
		value.Availability = "busy"
		value.CurrentTaskID = stringPtr(taskID.String)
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

func (s *Store) GetSettings(ctx context.Context) (application.SettingsView, error) {
	local, err := s.GetLocalNode(ctx)
	if err != nil {
		return application.SettingsView{}, err
	}
	var value application.SettingsView
	value.Profile = local.Person
	value.RelayA = local.RelayA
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
		value.DefaultAgentID = stringPtr(defaultAgent.String)
		var provider string
		if err := s.db.QueryRowContext(ctx, `SELECT provider FROM agents WHERE id=?`, defaultAgent.String).Scan(&provider); err != nil {
			return value, fmt.Errorf("load default Agent %s: %w", defaultAgent.String, err)
		}
		external := externalAgentType(provider)
		value.DefaultAgentType = &external
	}
	return value, nil
}

func (s *Store) UpdateSettings(ctx context.Context, expectedRevision uint64, patch application.SettingsPatch, now time.Time) (application.SettingsUpdateResult, error) {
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
	if patch.RelayA != nil && patch.RelayA.Name != nil && strings.TrimSpace(*patch.RelayA.Name) == "" {
		return result, application.ErrSettingsInvalid
	}
	if patch.Storage != nil {
		for name, path := range map[string]*string{"storage.data_directory": patch.Storage.DataDirectory, "storage.file_directory": patch.Storage.FileDirectory} {
			if path != nil {
				if err := validateDirectory(*path); err != nil {
					return result, application.ErrSettingsPathInvalid
				}
				var previous string
				if name == "storage.data_directory" {
					previous = current.Storage.DataDirectory
				} else {
					previous = current.Storage.FileDirectory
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
	defer tx.Rollback()
	if patch.Profile != nil && patch.Profile.DisplayName != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE persons SET display_name=?, updated_at=? WHERE id=?`, strings.TrimSpace(*patch.Profile.DisplayName), formatTime(now), string(personID)); err != nil {
			return result, err
		}
	}
	if patch.RelayA != nil && patch.RelayA.Name != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE hubs SET name=?, updated_at=? WHERE id=?`, strings.TrimSpace(*patch.RelayA.Name), formatTime(now), string(hubID)); err != nil {
			return result, err
		}
	}
	var defaultID any
	if current.DefaultAgentID != nil {
		defaultID = *current.DefaultAgentID
	} else {
		defaultID = nil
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

func validateDirectory(path string) error {
	path = strings.TrimSpace(path)
	if !filepath.IsAbs(path) {
		return application.ErrSettingsPathInvalid
	}
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0o200 == 0 {
		return application.ErrSettingsPathInvalid
	}
	return nil
}

func (s *Store) PutAvatar(ctx context.Context, personID identity.PersonID, mimeType string, content []byte, now time.Time) (application.MediaView, error) {
	digest := sha256.Sum256(content)
	id := string(identity.NewArtifactID())
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return application.MediaView{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO media (id, owner_person_id, kind, mime_type, size_bytes, sha256, content, created_at, updated_at) VALUES (?, ?, 'avatar', ?, ?, ?, ?, ?, ?)`, id, string(personID), mimeType, len(content), hex.EncodeToString(digest[:]), content, formatTime(now), formatTime(now)); err != nil {
		return application.MediaView{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE persons SET avatar_uri=?, updated_at=? WHERE id=?`, id, formatTime(now), string(personID)); err != nil {
		return application.MediaView{}, err
	}
	if err := tx.Commit(); err != nil {
		return application.MediaView{}, err
	}
	return application.MediaView{MediaID: id, AvatarURL: "/api/v1/media/" + id, MIMEType: mimeType, SizeBytes: int64(len(content)), UpdatedAt: now.UTC()}, nil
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

func (s *Store) OpenArtifact(ctx context.Context, artifactID identity.ArtifactID, personID identity.PersonID) (application.ArtifactDownload, error) {
	var value application.ArtifactDownload
	var path, status, updated string
	err := s.db.QueryRowContext(ctx, `
		SELECT a.id, a.name, a.mime_type, a.size_bytes, a.sha256, a.path, a.status, a.updated_at
		FROM artifacts a
		JOIN tasks t ON t.id = a.task_id
		WHERE a.id=? AND (t.origin_person_id=? OR t.target_person_id=?)
		  AND EXISTS (
			SELECT 1 FROM result_bundles rb
			JOIN result_items ri ON ri.bundle_id=rb.id
			WHERE rb.id=t.result_bundle_id AND ri.artifact_id=a.id
		  )`,
		string(artifactID), string(personID), string(personID)).Scan(
		&value.ID, &value.Name, &value.MIMEType, &value.SizeBytes, &value.SHA256, &path, &status, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return application.ArtifactDownload{}, application.ErrNotFound
	}
	if err != nil {
		return application.ArtifactDownload{}, err
	}
	if artifact.Status(status) != artifact.StatusReady {
		return application.ArtifactDownload{}, application.ErrArtifactNotReady
	}
	lstat, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return application.ArtifactDownload{}, application.ErrArtifactIntegrity
		}
		return application.ArtifactDownload{}, fmt.Errorf("inspect artifact %s: %w", artifactID, err)
	}
	if !lstat.Mode().IsRegular() {
		return application.ArtifactDownload{}, application.ErrArtifactIntegrity
	}
	file, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return application.ArtifactDownload{}, application.ErrArtifactIntegrity
		}
		return application.ArtifactDownload{}, fmt.Errorf("open artifact %s: %w", artifactID, err)
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return application.ArtifactDownload{}, fmt.Errorf("stat artifact %s: %w", artifactID, err)
	}
	if !info.Mode().IsRegular() || info.Size() != value.SizeBytes {
		_ = file.Close()
		return application.ArtifactDownload{}, application.ErrArtifactIntegrity
	}
	digest := sha256.New()
	if _, err := io.Copy(digest, file); err != nil {
		_ = file.Close()
		return application.ArtifactDownload{}, fmt.Errorf("hash artifact %s: %w", artifactID, err)
	}
	if hex.EncodeToString(digest.Sum(nil)) != value.SHA256 {
		_ = file.Close()
		return application.ArtifactDownload{}, application.ErrArtifactIntegrity
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		_ = file.Close()
		return application.ArtifactDownload{}, fmt.Errorf("rewind artifact %s: %w", artifactID, err)
	}
	value.UpdatedAt = parseTime(updated)
	value.Content = file
	return value, nil
}

func (s *Store) UpsertDetection(ctx context.Context, deviceID identity.DeviceID, detection application.DetectionResult, now time.Time) (application.DetectionResult, error) {
	provider := detection.AgentType
	if provider == "claude" {
		provider = string(agent.ProviderClaudeCode)
	}
	var existingID string
	err := s.db.QueryRowContext(ctx, `SELECT id FROM agents WHERE device_id=? AND provider=? LIMIT 1`, string(deviceID), provider).Scan(&existingID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return detection, err
	}
	if errors.Is(err, sql.ErrNoRows) {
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
	displayName := "Codex"
	if detection.AgentType == "claude" {
		displayName = "Claude"
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO agents (id, device_id, provider, display_name, command, version, default_cwd, status, shared, capabilities_json, last_heartbeat_at, probe_latency_ms, is_default, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, '', ?, 1, ?, ?, ?, 0, ?, ?)
		ON CONFLICT(id) DO UPDATE SET command=excluded.command, version=excluded.version, status=excluded.status, shared=1, capabilities_json=excluded.capabilities_json, last_heartbeat_at=excluded.last_heartbeat_at, probe_latency_ms=excluded.probe_latency_ms, updated_at=excluded.updated_at`,
		existingID, string(deviceID), provider, displayName, detection.Command, detection.Version, status, string(encoded), heartbeat, detection.ProbeLatencyMS, formatTime(now), formatTime(now))
	if err != nil {
		return detection, err
	}
	detection.AgentID = stringPtr(existingID)
	detection.Status = status
	var defaultCount int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM agents WHERE device_id=? AND is_default=1`, string(deviceID)).Scan(&defaultCount); err != nil {
		return detection, fmt.Errorf("check default Agent: %w", err)
	}
	if defaultCount == 0 {
		if _, err := s.db.ExecContext(ctx, `UPDATE agents SET is_default=CASE WHEN id=? THEN 1 ELSE 0 END WHERE device_id=?`, existingID, string(deviceID)); err != nil {
			return detection, fmt.Errorf("set default Agent: %w", err)
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE app_settings SET default_agent_id=? WHERE id=1 AND default_agent_id IS NULL`, existingID); err != nil {
			return detection, fmt.Errorf("set default app Agent: %w", err)
		}
	}
	return detection, nil
}

func mediaURL(value string) *string {
	if value == "" {
		return nil
	}
	if strings.HasPrefix(value, "http://") || strings.HasPrefix(value, "https://") || strings.HasPrefix(value, "/api/") {
		return stringPtr(value)
	}
	return stringPtr("/api/v1/media/" + value)
}

func joinAddress(address string, port int) string {
	if port <= 0 {
		return address
	}
	return fmt.Sprintf("%s:%d", address, port)
}

func stringPtr(value string) *string { return &value }

func optionalString[T ~string](value *T) *string {
	if value == nil {
		return nil
	}
	converted := string(*value)
	return &converted
}

func externalAgentType(provider string) string {
	if provider == string(agent.ProviderClaudeCode) {
		return "claude"
	}
	return provider
}

func capabilityLabel(agentType string) string {
	if agentType == "claude" {
		return "conversation_reasoning"
	}
	return "code_execution"
}

var _ application.DesktopRepository = (*Store)(nil)
