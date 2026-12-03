package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"

	"github.com/suxuan/suxuan/src/backend/application"
	"github.com/suxuan/suxuan/src/backend/domain/identity"
)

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
		value.AvatarURL = application.FormatMediaURL(avatar)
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
		items[index].CurrentDeviceID = new(device.DeviceID)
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
	case "presence_status,-last_seen_at":
		return `CASE WHEN EXISTS (SELECT 1 FROM devices d JOIN hubs h ON h.device_id=d.id WHERE d.person_id=p.id AND h.status='online') THEN 1 ELSE 0 END, (SELECT MAX(h.updated_at) FROM devices d JOIN hubs h ON h.device_id=d.id WHERE d.person_id=p.id) DESC, p.display_name ASC`
	case "-presence_status,-last_seen_at", "":
		return `CASE WHEN EXISTS (SELECT 1 FROM devices d JOIN hubs h ON h.device_id=d.id WHERE d.person_id=p.id AND h.status='online') THEN 0 ELSE 1 END, (SELECT MAX(h.updated_at) FROM devices d JOIN hubs h ON h.device_id=d.id WHERE d.person_id=p.id) DESC, p.display_name ASC`
	default:
		return `CASE WHEN EXISTS (SELECT 1 FROM devices d JOIN hubs h ON h.device_id=d.id WHERE d.person_id=p.id AND h.status='online') THEN 0 ELSE 1 END, (SELECT MAX(h.updated_at) FROM devices d JOIN hubs h ON h.device_id=d.id WHERE d.person_id=p.id) DESC, p.display_name ASC`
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
	value.AvatarURL = application.FormatMediaURL(avatar)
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
		return value.Devices[i].Suxuan != nil && value.Devices[i].Suxuan.Status == "online" && (value.Devices[j].Suxuan == nil || value.Devices[j].Suxuan.Status != "online")
	})
	if len(value.Devices) > 0 {
		value.CurrentDevice = &value.Devices[0]
		value.CurrentDeviceID = new(value.Devices[0].DeviceID)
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
		value.SuxuanVersion = appVersion.String
		value.Suxuan = &application.SuxuanState{HubID: hubID.String, Name: hubName.String, Status: status.String, NetworkStatus: networkStatus.String, LatencyMS: int(latency.Int64), ListenAddress: joinAddress(address.String, int(port.Int64)), AppVersion: appVersion.String, ProtocolVersion: protocolVersion.String}
		if lastSeen.Valid {
			seen := parseTime(lastSeen.String)
			value.LastSeenAt = &seen
			value.Suxuan.LastSeenAt = &seen
		}
	}
	return value, nil
}

func applyPresence(member *application.TeamMemberView, device application.TeamDeviceView) {
	if device.Suxuan == nil || device.Suxuan.Status != "online" {
		setMemberOffline(member, "offline")
		return
	}
	member.PresenceStatus = "online"
	member.LatencyMS = new(device.Suxuan.LatencyMS)
	member.CanReceiveTasks = device.Suxuan.NetworkStatus == "connected" && device.Suxuan.ProtocolVersion == "1" && device.HasSupportedAgent
	if !member.CanReceiveTasks {
		reason := "protocol_incompatible"
		if device.Suxuan.NetworkStatus != "connected" {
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
	member.CannotReceiveReason = new(reasonValue)
}
