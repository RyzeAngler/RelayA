package sqlite

import (
	"context"
	"database/sql"
	_ "embed"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

//go:embed legacy_9364bde.sql
var legacyStudioSchema string

type legacySessionMapping struct {
	RoomID   string `json:"room_id"`
	Previous string `json:"previous"`
	Current  string `json:"current"`
}

func matchesLegacyStudioSchema(ctx context.Context, actual map[string]string) (bool, error) {
	expected, err := referenceSchema(ctx, legacyStudioSchema)
	if err != nil {
		return false, err
	}
	if len(actual) != len(expected) {
		return false, nil
	}
	for name, ddl := range expected {
		if ddl == actual[name] {
			continue
		}
		// The legacy initializer could create these two tables with the same
		// DDL on one line. Keep the exception specific to the shipped format.
		switch name {
		case "table:studio_execution_plans", "table:studio_plan_nodes":
			if strings.Join(strings.Fields(ddl), " ") == actual[name] {
				continue
			}
		}
		return false, nil
	}
	return true, nil
}

func copyLegacyStudioData(ctx context.Context, tx *sql.Tx) ([]legacySessionMapping, error) {
	var unsupportedCheckpoint bool
	if err := tx.QueryRowContext(ctx, `
		SELECT EXISTS(SELECT 1 FROM legacy.agent_rollover_checkpoints)
		    OR EXISTS(SELECT 1 FROM legacy.room_agents WHERE coalesce(active_checkpoint_id, '') <> '')
	`).Scan(&unsupportedCheckpoint); err != nil {
		return nil, fmt.Errorf("inspect legacy Studio checkpoints: %w", err)
	}
	if unsupportedCheckpoint {
		return nil, fmt.Errorf("%w: legacy Studio contains rollover checkpoints without file references", ErrIncompatibleSchema)
	}
	if err := validateLegacyWorkspace(ctx, tx); err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx, copyLegacyWorkspaceSQL); err != nil {
		return nil, fmt.Errorf("copy legacy Studio workspace records: %w", err)
	}
	mappings, err := legacySessionMappings(ctx, tx)
	if err != nil {
		return nil, err
	}
	for _, mapping := range mappings {
		if _, err := tx.ExecContext(ctx, "UPDATE main.rooms SET active_session_id=? WHERE id=?", mapping.Current, mapping.RoomID); err != nil {
			return nil, fmt.Errorf("set upgraded Studio session: %w", err)
		}
	}
	if err := reserveLegacyMemberDirectories(ctx, tx); err != nil {
		return nil, err
	}
	if err := verifyLegacyRowCounts(ctx, tx); err != nil {
		return nil, err
	}
	return mappings, nil
}

func validateLegacyWorkspace(ctx context.Context, tx *sql.Tx) error {
	var invalidSequence, invalidHost, invalidCursor, crossRoomReply bool
	err := tx.QueryRowContext(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM legacy.rooms r
			WHERE next_seq < 1 OR session_start_seq < 0 OR session_start_seq >= next_seq
			   OR next_seq <= coalesce((SELECT max(seq) FROM legacy.room_messages WHERE room_id=r.id), 0)
		), EXISTS(
			SELECT 1 FROM legacy.rooms r
			WHERE (host_agent_id <> '' AND NOT EXISTS(
				SELECT 1 FROM legacy.room_agents a WHERE a.id=r.host_agent_id AND a.room_id=r.id))
			   OR (host_agent_id = '' AND (always_use_host <> 0 OR host_provider_session_id <> ''))
			   OR (host_provider_session_id <> '' AND EXISTS(
				SELECT 1 FROM legacy.room_agents a WHERE a.room_id=r.id AND a.provider_session_id=r.host_provider_session_id))
		), EXISTS(
			SELECT 1 FROM legacy.room_agents a JOIN legacy.rooms r ON r.id=a.room_id
			WHERE a.last_synced_seq < 0 OR a.last_synced_seq >= r.next_seq
		), EXISTS(
			SELECT 1 FROM legacy.room_messages m JOIN legacy.room_messages parent ON parent.id=m.reply_to_message_id
			WHERE m.room_id <> parent.room_id
		)
	`).Scan(&invalidSequence, &invalidHost, &invalidCursor, &crossRoomReply)
	if err != nil {
		return fmt.Errorf("validate legacy Studio workspace: %w", err)
	}
	switch {
	case invalidSequence:
		return fmt.Errorf("%w: legacy Studio has inconsistent room message sequences", ErrIncompatibleSchema)
	case invalidHost:
		return fmt.Errorf("%w: legacy Studio has an invalid host session binding", ErrIncompatibleSchema)
	case invalidCursor:
		return fmt.Errorf("%w: legacy Studio has an out-of-range member sync cursor", ErrIncompatibleSchema)
	case crossRoomReply:
		return fmt.Errorf("%w: legacy Studio has a reply referencing another room", ErrIncompatibleSchema)
	default:
		return nil
	}
}

func legacySessionMappings(ctx context.Context, tx *sql.Tx) ([]legacySessionMapping, error) {
	rows, err := tx.QueryContext(ctx, "SELECT id,active_session_id FROM main.rooms ORDER BY id")
	if err != nil {
		return nil, fmt.Errorf("read legacy Studio sessions: %w", err)
	}
	defer rows.Close()

	mappings := []legacySessionMapping{}
	for rows.Next() {
		var mapping legacySessionMapping
		if err := rows.Scan(&mapping.RoomID, &mapping.Previous); err != nil {
			return nil, fmt.Errorf("scan legacy Studio session: %w", err)
		}
		if chatroom.IsFileSession(mapping.Previous) {
			continue
		}
		key := "suxuan/studio/legacy-session/" + mapping.RoomID + "\x00" + mapping.Previous
		mapping.Current = uuid.NewSHA1(uuid.NameSpaceURL, []byte(key)).String()
		mappings = append(mappings, mapping)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read legacy Studio sessions: %w", err)
	}
	return mappings, nil
}

func reserveLegacyMemberDirectories(ctx context.Context, tx *sql.Tx) error {
	type member struct {
		room, id, kind string
	}
	rows, err := tx.QueryContext(ctx, "SELECT room_id,id,agent_type FROM main.room_agents ORDER BY room_id,display_order,id")
	if err != nil {
		return fmt.Errorf("read legacy Studio members: %w", err)
	}
	defer rows.Close()
	var members []member
	for rows.Next() {
		var item member
		if err := rows.Scan(&item.room, &item.id, &item.kind); err != nil {
			return fmt.Errorf("scan legacy Studio member: %w", err)
		}
		members = append(members, item)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read legacy Studio members: %w", err)
	}
	for _, item := range members {
		if err := ReserveMemberDirectory(ctx, tx, item.room, item.id, item.kind); err != nil {
			return fmt.Errorf("reserve migrated Studio member directory: %w", err)
		}
	}
	return nil
}

func verifyLegacyRowCounts(ctx context.Context, tx *sql.Tx) error {
	for _, table := range []string{
		"projects", "rooms", "room_agents", "room_messages", "project_consensus_items",
		"background_services", "usage_records", "usage_capability_events", "quota_snapshots",
	} {
		var oldCount, newCount int
		query := fmt.Sprintf("SELECT (SELECT count(*) FROM legacy.%s), (SELECT count(*) FROM main.%s)", table, table)
		if err := tx.QueryRowContext(ctx, query).Scan(&oldCount, &newCount); err != nil {
			return fmt.Errorf("count migrated Studio %s: %w", table, err)
		}
		if oldCount != newCount {
			return fmt.Errorf("migrated Studio %s: expected %d records, got %d", table, oldCount, newCount)
		}
	}
	return nil
}

const copyLegacyWorkspaceSQL = `
INSERT INTO main.projects
(id,name,root_path,git_branch,budget_limit_usd,created_at,updated_at,is_git_repo)
SELECT id,name,root_path,git_branch,budget_limit_usd,created_at,updated_at,is_git_repo
FROM legacy.projects;

INSERT INTO main.rooms
(id,project_id,title,next_seq,created_at,updated_at,active_session_id,session_start_seq,
 host_agent_id,host_provider_session_id,always_use_host)
SELECT id,project_id,title,next_seq,created_at,updated_at,active_session_id,session_start_seq,
       host_agent_id,host_provider_session_id,always_use_host
FROM legacy.rooms;

INSERT INTO main.room_agents
(id,room_id,agent_type,display_name,model_name,reasoning_effort,fast_mode,display_order,
 protocol_session_id,provider_session_id,native_storage_hint,last_synced_seq,
 last_cumulative_input_tokens,last_cumulative_output_tokens,context_limit_tokens,
 last_context_tokens,context_occupancy_status,last_error,updated_at)
SELECT id,room_id,agent_type,display_name,model_name,reasoning_effort,fast_mode,display_order,
       protocol_session_id,provider_session_id,native_storage_hint,last_synced_seq,
       last_cumulative_input_tokens,last_cumulative_output_tokens,context_limit_tokens,
       last_context_tokens,context_occupancy_status,last_error,updated_at
FROM legacy.room_agents;

INSERT INTO main.room_messages
(id,room_id,seq,sender_kind,sender_agent_id,content_markdown,trace_steps_json,touched_files_json,
 conflict_alert_json,git_diff_stat,status,created_at,reply_to_message_id,request_digest)
SELECT id,room_id,seq,sender_kind,sender_agent_id,content_markdown,trace_steps_json,touched_files_json,
       conflict_alert_json,git_diff_stat,
       CASE WHEN status IN ('queued','streaming') THEN 'failed' ELSE status END,
       created_at,reply_to_message_id,request_digest
FROM legacy.room_messages;

INSERT INTO main.project_consensus_items
(id,project_id,category,title,content,source_message_id,pinned,revision,updated_at)
SELECT id,project_id,category,title,content,source_message_id,pinned,revision,updated_at
FROM legacy.project_consensus_items;

INSERT INTO main.background_services
(id,name,command,args_json,working_dir,port_hint,status,started_at,last_error,updated_at)
SELECT id,name,command,args_json,working_dir,port_hint,
       CASE WHEN status IN ('starting','running','stopping') THEN 'crashed' ELSE status END,
       started_at,last_error,updated_at
FROM legacy.background_services;

INSERT INTO main.usage_records
(id,execution_id,project_id,room_id,room_agent_id,message_id,provider,model,data_source,
 usage_granularity,uncached_input_tokens,cached_input_tokens,cache_write_tokens,output_tokens,
 reasoning_tokens,last_request_context_tokens,estimated_cost_usd,pricing_kind,latency_ms,
 ttft_ms,tps,context_breakdown_json,created_at)
SELECT id,execution_id,project_id,room_id,room_agent_id,message_id,provider,model,data_source,
       usage_granularity,uncached_input_tokens,cached_input_tokens,cache_write_tokens,output_tokens,
       reasoning_tokens,last_request_context_tokens,estimated_cost_usd,pricing_kind,latency_ms,
       ttft_ms,tps,context_breakdown_json,created_at
FROM legacy.usage_records;

INSERT INTO main.usage_capability_events
(id,usage_record_id,project_id,agent_type,room_agent_id,capability_kind,server_or_namespace,
 name,call_count,duration_ms,estimated_tokens,created_at)
SELECT id,usage_record_id,project_id,agent_type,room_agent_id,capability_kind,server_or_namespace,
       name,call_count,duration_ms,estimated_tokens,created_at
FROM legacy.usage_capability_events;

INSERT INTO main.quota_snapshots
(id,provider,pool_name,remaining_percent,reset_at,stale,source_note,observed_at)
SELECT id,provider,pool_name,remaining_percent,reset_at,stale,source_note,observed_at
FROM legacy.quota_snapshots;
`
