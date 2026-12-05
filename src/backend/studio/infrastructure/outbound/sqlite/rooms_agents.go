package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	studiodb "github.com/suxuan/suxuan/src/backend/studio/infrastructure/sqlite"
)

const roomAgentColumns = `id,room_id,agent_type,display_name,model_name,reasoning_effort,fast_mode,display_order,provider_session_id,native_storage_hint,
COALESCE(active_checkpoint_id,''),last_synced_seq,last_cumulative_input_tokens,last_cumulative_output_tokens,
COALESCE((SELECT CASE t.status WHEN 'running' THEN 'running' WHEN 'failed' THEN 'error' ELSE 'idle' END
 FROM turns t JOIN runs r ON r.id=t.run_id JOIN rooms ON rooms.id=r.room_id AND rooms.active_session_id=r.session_id
 WHERE t.agent_id=room_agents.id AND t.status IN ('running','completed','cancelled','failed')
 ORDER BY (t.status='running') DESC,t.finished_at DESC,t.rowid DESC LIMIT 1),'idle'),
active_pid,context_limit_tokens,last_context_tokens,context_occupancy_status,last_error,updated_at,protocol_session_id,COALESCE((SELECT directory FROM studio_member_directories WHERE member_id=room_agents.id),'')`

func (r *RoomsRepository) ListRoomAgents(ctx context.Context, roomID string) (_ []chatroom.RoomAgent, err error) {
	rows, err := r.reader.QueryContext(ctx, "SELECT "+roomAgentColumns+" FROM room_agents WHERE room_id=? ORDER BY display_order,id", roomID)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	values := []chatroom.RoomAgent{}
	for rows.Next() {
		v, e := scanRoomAgent(rows)
		if e != nil {
			return nil, e
		}
		values = append(values, v)
	}
	return values, rows.Err()
}

func (r *RoomsRepository) GetRoomAgent(ctx context.Context, id string) (chatroom.RoomAgent, error) {
	return scanRoomAgent(r.reader.QueryRowContext(ctx, "SELECT "+roomAgentColumns+" FROM room_agents WHERE id=?", id))
}

type roomWriter interface {
	ExecContext(context.Context, string, ...interface{}) (sql.Result, error)
	QueryRowContext(context.Context, string, ...interface{}) *sql.Row
}

func (r *RoomsRepository) CreateRoomAgent(ctx context.Context, agent chatroom.RoomAgent) (chatroom.RoomAgent, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return agent, err
	}
	defer tx.Rollback()
	agent, err = insertRoomAgent(ctx, tx, agent)
	if err != nil {
		return agent, err
	}
	return agent, tx.Commit()
}

func insertRoomAgent(ctx context.Context, writer *sql.Tx, agent chatroom.RoomAgent) (chatroom.RoomAgent, error) {
	if agent.RoomID == "" || agent.AgentType == "" || strings.TrimSpace(agent.DisplayName) == "" {
		return agent, fmt.Errorf("%w: room agent requires room, type and display name", chatroom.ErrInvalidArgument)
	}
	if agent.ID == "" {
		agent.ID = uuid.NewString()
	}
	if err := studiodb.ReserveMemberDirectory(ctx, writer, agent.RoomID, agent.ID, string(agent.AgentType)); err != nil {
		return agent, chatWriteError(err)
	}
	inserted, err := scanRoomAgent(writer.QueryRowContext(ctx, `INSERT INTO room_agents
(id,room_id,agent_type,display_name,model_name,reasoning_effort,fast_mode,display_order,updated_at)
VALUES (?,?,?,?,?,?,?,(SELECT COALESCE(MAX(display_order)+1,0) FROM room_agents WHERE room_id=?),?)
RETURNING `+roomAgentColumns, agent.ID, agent.RoomID, agent.AgentType, agent.DisplayName, agent.ModelName,
		agent.ReasoningEffort, agent.FastMode, agent.RoomID, chatTime(time.Now().UTC())))
	return inserted, chatWriteError(err)
}

func (r *RoomsRepository) UpdateRoomAgent(ctx context.Context, v chatroom.RoomAgent) error {
	if v.LastSyncedSeq < 0 {
		return fmt.Errorf("%w: negative context cursor", chatroom.ErrInvalidArgument)
	}
	result, err := r.db.ExecContext(ctx, `UPDATE room_agents SET display_name=?,model_name=?,reasoning_effort=?,fast_mode=?,provider_session_id=?,native_storage_hint=?,
active_checkpoint_id=?,last_synced_seq=?,last_cumulative_input_tokens=?,last_cumulative_output_tokens=?,active_pid=?,
context_limit_tokens=?,last_context_tokens=?,context_occupancy_status=?,last_error=?,updated_at=?,protocol_session_id=? WHERE id=? AND room_id=?
AND (?='' OR NOT EXISTS(SELECT 1 FROM rooms WHERE id=? AND host_provider_session_id=?))`,
		v.DisplayName, v.ModelName, v.ReasoningEffort, v.FastMode, v.ProviderSessionID, v.NativeStorageHint, nullableChatID(v.ActiveCheckpointID), v.LastSyncedSeq,
		v.LastCumulativeInputTokens, v.LastCumulativeOutputTokens, v.ActivePID, v.ContextLimitTokens, v.LastContextTokens,
		v.ContextOccupancyStatus, v.LastError, chatTime(time.Now().UTC()), v.ProtocolSessionID, v.ID, v.RoomID, v.ProviderSessionID, v.RoomID, v.ProviderSessionID)
	err = chatAffected(result, err)
	if errors.Is(err, chatroom.ErrNotFound) && v.ProviderSessionID != "" {
		// Distinguish a deleted member from a collision with the host's binding.
		var collision bool
		checkErr := r.reader.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM rooms WHERE id=? AND host_provider_session_id=?)`, v.RoomID, v.ProviderSessionID).Scan(&collision)
		if checkErr != nil {
			return checkErr
		}
		if collision {
			return fmt.Errorf("%w: worker and host cannot share a native session", chatroom.ErrConflict)
		}
	}
	return err
}

func nullableChatID(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func (r *RoomsRepository) DeleteRoomAgent(ctx context.Context, id string) (err error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = rollbackError(tx, err)
		}
	}()
	if err = checkIdle(ctx, tx, "t.agent_id", id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE rooms SET host_agent_id='', host_provider_session_id='', always_use_host=0, updated_at=? WHERE host_agent_id=?", chatTime(time.Now()), id); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, "DELETE FROM room_agents WHERE id=?", id)
	if err = chatAffected(result, err); err != nil {
		return err
	}
	return tx.Commit()
}

func scanRoomAgent(row rowScanner) (chatroom.RoomAgent, error) {
	var v chatroom.RoomAgent
	var updated string
	err := row.Scan(&v.ID, &v.RoomID, &v.AgentType, &v.DisplayName, &v.ModelName, &v.ReasoningEffort, &v.FastMode, &v.DisplayOrder, &v.ProviderSessionID, &v.NativeStorageHint, &v.ActiveCheckpointID,
		&v.LastSyncedSeq, &v.LastCumulativeInputTokens, &v.LastCumulativeOutputTokens, &v.TurnStatus, &v.ActivePID, &v.ContextLimitTokens,
		&v.LastContextTokens, &v.ContextOccupancyStatus, &v.LastError, &updated, &v.ProtocolSessionID, &v.ArtifactDir)
	if err != nil {
		return v, chatReadError(err)
	}
	v.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated)
	return v, err
}

// UpdateMemberSettings checks for a committed turn even during the short gap
// between SQLite claiming it and registration with its in-memory worker.
func (r *RoomsRepository) UpdateMemberSettings(ctx context.Context, v chatroom.RoomAgent) (chatroom.RoomAgent, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return v, err
	}
	defer tx.Rollback()
	if err = checkIdle(ctx, tx, "t.agent_id", v.ID); err != nil {
		return v, err
	}
	v, err = scanRoomAgent(tx.QueryRowContext(ctx, `UPDATE room_agents SET model_name=?,reasoning_effort=?,fast_mode=?,updated_at=? WHERE id=? AND room_id=? RETURNING `+roomAgentColumns, v.ModelName, v.ReasoningEffort, v.FastMode, chatTime(time.Now()), v.ID, v.RoomID))
	if err != nil {
		return v, err
	}
	return v, tx.Commit()
}
