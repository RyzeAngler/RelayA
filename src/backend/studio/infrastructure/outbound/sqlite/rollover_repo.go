package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/planfiles"
)

type checkpointFile struct {
	Session string               `json:"session"`
	Ref     chatroom.DeliveryRef `json:"file"`
}

type RolloverRepository struct{ db *sql.DB }

func NewRolloverRepository(db *sql.DB) (*RolloverRepository, error) {
	if db == nil {
		return nil, errors.New("studio rollover database is required")
	}
	return &RolloverRepository{db: db}, nil
}

func (r *RolloverRepository) SnapshotRollover(ctx context.Context, agentID string) (_ chatroom.RolloverSnapshot, err error) {
	var snapshot chatroom.RolloverSnapshot
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return snapshot, err
	}
	defer func() {
		if err != nil {
			err = rollbackError(tx, err)
		}
	}()
	snapshot.Agent, err = scanRoomAgent(tx.QueryRowContext(ctx, "SELECT "+roomAgentColumns+" FROM room_agents WHERE id=?", agentID))
	if err != nil {
		return snapshot, err
	}
	if snapshot.Agent.TurnStatus == "running" || snapshot.Agent.TurnStatus == "stopping" {
		return snapshot, chatroom.ErrAgentBusy
	}
	snapshot.Room, err = scanRoom(tx.QueryRowContext(ctx, "SELECT "+roomColumns+" FROM rooms WHERE id=?", snapshot.Agent.RoomID))
	if err != nil {
		return snapshot, err
	}
	err = tx.QueryRowContext(ctx, "SELECT MAX(session_start_seq,COALESCE((SELECT MAX(seq) FROM room_messages WHERE room_id=rooms.id AND status NOT IN ('queued','streaming')),0)) FROM rooms WHERE id=?", snapshot.Room.ID).Scan(&snapshot.CutoffSeq)
	if err != nil {
		return snapshot, err
	}
	snapshot.Messages, err = queryMessages(ctx, tx, "SELECT "+messageColumns+" FROM room_messages WHERE room_id=? AND seq<=? AND seq>(SELECT session_start_seq FROM rooms WHERE id=room_id) AND status NOT IN ('queued','streaming') ORDER BY seq", snapshot.Room.ID, snapshot.CutoffSeq)
	if err != nil {
		return snapshot, err
	}
	return snapshot, tx.Commit()
}

func (r *RolloverRepository) CommitRollover(ctx context.Context, snapshot chatroom.RolloverSnapshot, checkpoint chatroom.RolloverCheckpoint) (err error) {
	if checkpoint.ID == "" || checkpoint.RoomAgentID != snapshot.Agent.ID || checkpoint.PreviousSessionID != snapshot.Agent.ProviderSessionID ||
		checkpoint.CoveredThroughSeq != snapshot.CutoffSeq || snapshot.CutoffSeq < snapshot.Agent.LastSyncedSeq || strings.TrimSpace(checkpoint.SummaryMarkdown) == "" {
		return fmt.Errorf("%w: rollover checkpoint does not match frozen snapshot", chatroom.ErrInvalidArgument)
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = rollbackError(tx, err)
		}
	}()
	result, err := tx.ExecContext(ctx, `UPDATE room_agents SET provider_session_id='',protocol_session_id='',active_checkpoint_id=?,last_synced_seq=?,
last_cumulative_input_tokens=0,last_cumulative_output_tokens=0,turn_status='idle',active_pid=0,last_context_tokens=0,
context_occupancy_status='unknown',last_error='',updated_at=? WHERE id=? AND room_id=? AND provider_session_id=? AND last_synced_seq=?
AND COALESCE(active_checkpoint_id,'')=? AND updated_at=? AND turn_status NOT IN ('running','stopping')`, checkpoint.ID, snapshot.CutoffSeq, chatTime(checkpoint.CreatedAt),
		snapshot.Agent.ID, snapshot.Room.ID, snapshot.Agent.ProviderSessionID, snapshot.Agent.LastSyncedSeq, snapshot.Agent.ActiveCheckpointID, chatTime(snapshot.Agent.UpdatedAt))
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return chatroom.ErrRolloverConflict
	}
	summary := checkpoint.SummaryMarkdown
	fileSession := chatroom.IsFileSession(snapshot.Room.ActiveSessionID)
	if fileSession {
		summary = ""
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO agent_rollover_checkpoints(id,room_agent_id,previous_session_id,covered_through_seq,summary_markdown,created_at)
VALUES(?,?,?,?,?,?)`, checkpoint.ID, checkpoint.RoomAgentID, checkpoint.PreviousSessionID, checkpoint.CoveredThroughSeq, summary, chatTime(checkpoint.CreatedAt))
	if err != nil {
		return chatWriteError(err)
	}
	if fileSession {
		var root string
		if err = tx.QueryRowContext(ctx, "SELECT root_path FROM projects WHERE id=?", snapshot.Room.ProjectID).Scan(&root); err != nil {
			return err
		}
		ref, err := (planfiles.Store{}).WriteCheckpoint(root, snapshot.Room.ActiveSessionID, snapshot.Agent.ArtifactDir, checkpoint.SummaryMarkdown, checkpoint.CreatedAt)
		if err != nil {
			return err
		}
		raw, err := json.Marshal(checkpointFile{snapshot.Room.ActiveSessionID, ref})
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE agent_rollover_checkpoints SET summary_file=? WHERE id=?", string(raw), checkpoint.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (r *RolloverRepository) GetCheckpoint(ctx context.Context, id string) (chatroom.RolloverCheckpoint, error) {
	var v chatroom.RolloverCheckpoint
	var created, file, root string
	err := r.db.QueryRowContext(ctx, `SELECT c.id,c.room_agent_id,c.previous_session_id,c.covered_through_seq,c.summary_markdown,c.created_at,c.summary_file,p.root_path FROM agent_rollover_checkpoints c JOIN room_agents a ON a.id=c.room_agent_id JOIN rooms r ON r.id=a.room_id JOIN projects p ON p.id=r.project_id WHERE c.id=?`, id).
		Scan(&v.ID, &v.RoomAgentID, &v.PreviousSessionID, &v.CoveredThroughSeq, &v.SummaryMarkdown, &created, &file, &root)
	if err != nil {
		return v, chatReadError(err)
	}
	if file != "" {
		var ref checkpointFile
		if err = json.Unmarshal([]byte(file), &ref); err != nil {
			return v, err
		}
		v.SummaryFile = ref.Ref.Path
		v.SummaryMarkdown, err = (planfiles.Store{}).ReadDelivery(root, ref.Session, ref.Ref)
		if err != nil {
			return v, err
		}
	}
	v.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
	return v, err
}

var _ application.RolloverStore = (*RolloverRepository)(nil)
