package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

func newRoomSessionID() string { return "sess_" + uuid.NewString() }

func (r *RoomsRepository) UpdateOrchestration(ctx context.Context, roomID, hostAgentID string, alwaysUseHost bool, maxHandoffHops int) (chatroom.Room, error) {
	if maxHandoffHops < 0 || (alwaysUseHost && hostAgentID == "") {
		return chatroom.Room{}, fmt.Errorf("%w: invalid host or handoff limit", chatroom.ErrInvalidArgument)
	}
	room, err := scanRoom(r.db.QueryRowContext(ctx, `UPDATE rooms SET
host_provider_session_id=CASE WHEN host_agent_id=? THEN host_provider_session_id ELSE '' END,
host_agent_id=?,always_use_host=?,max_handoff_hops=?,updated_at=?
WHERE id=? AND (?='' OR EXISTS(SELECT 1 FROM room_agents WHERE room_id=? AND id=?)) RETURNING `+roomColumns,
		hostAgentID, hostAgentID, alwaysUseHost, maxHandoffHops, chatTime(time.Now()), roomID, hostAgentID, roomID, hostAgentID))
	return room, err
}

func (r *RoomsRepository) BindHostSession(ctx context.Context, roomID, sessionID, hostAgentID, providerSessionID string) error {
	if hostAgentID == "" || providerSessionID == "" {
		return fmt.Errorf("%w: host member and provider session are required", chatroom.ErrInvalidArgument)
	}
	result, err := r.db.ExecContext(ctx, `UPDATE rooms SET host_provider_session_id=?,updated_at=? WHERE id=? AND active_session_id=? AND host_agent_id=?
AND (host_provider_session_id='' OR host_provider_session_id=?)
AND NOT EXISTS (SELECT 1 FROM room_agents WHERE room_id=? AND provider_session_id=?)`, providerSessionID, chatTime(time.Now()), roomID, sessionID, hostAgentID, providerSessionID, roomID, providerSessionID)
	return requireCurrentRow(result, err)
}

// ResetRoomSession detaches provider bindings together and prevents late
// callbacks or an attached terminal from populating the new conversation.
func (r *RoomsRepository) ResetRoomSession(ctx context.Context, roomID, sessionID string) (_ chatroom.Room, err error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return chatroom.Room{}, err
	}
	defer func() {
		if err != nil {
			err = rollbackError(tx, err)
		}
	}()
	now := chatTime(time.Now())
	room, err := scanRoom(tx.QueryRowContext(ctx, `UPDATE rooms SET active_session_id=?,session_start_seq=next_seq-1,host_provider_session_id='',updated_at=?
WHERE id=? AND active_session_id=? AND NOT EXISTS(SELECT 1 FROM room_agents WHERE room_id=? AND turn_status NOT IN ('idle','error'))
AND NOT EXISTS(SELECT 1 FROM room_messages WHERE room_id=? AND status IN ('queued','streaming'))
AND NOT EXISTS(SELECT 1 FROM studio_execution_plans WHERE room_id=? AND status='running') RETURNING `+roomColumns,
		newRoomSessionID(), now, roomID, sessionID, roomID, roomID, roomID))
	if errors.Is(err, chatroom.ErrNotFound) {
		return room, chatroom.ErrConflict
	}
	if err != nil {
		return room, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE room_agents SET provider_session_id='',protocol_session_id='',native_storage_hint='',active_checkpoint_id=NULL,last_synced_seq=?,
last_cumulative_input_tokens=0,last_cumulative_output_tokens=0,turn_status='idle',active_pid=0,last_context_tokens=0,context_occupancy_status='unknown',last_error='',updated_at=? WHERE room_id=?`,
		room.NextSeq-1, now, roomID)
	if err != nil {
		return room, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE studio_execution_plans SET status='canceled',revision=revision+1,updated_at=? WHERE room_id=? AND session_id=? AND status IN ('draft','paused')`, now, roomID, sessionID)
	if err != nil {
		return room, err
	}
	return room, tx.Commit()
}

func requireCurrentRow(result sql.Result, err error) error {
	if err != nil {
		return chatWriteError(err)
	}
	affected, err := result.RowsAffected()
	if err == nil && affected == 0 {
		return chatroom.ErrConflict
	}
	return err
}
