package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

func (r *RunsRepository) ClaimReadyTurns(ctx context.Context, runID string) ([]chatroom.Turn, error) {
	tx, err := r.writer.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	ids, err := queryIDs(ctx, tx, `UPDATE turns SET status='queued' WHERE run_id=? AND status='pending'
	AND NOT EXISTS(SELECT 1 FROM turn_edges e JOIN turns p ON p.id=e.from_turn_id WHERE e.run_id=turns.run_id AND e.to_turn_id=turns.id AND p.status<>'completed') RETURNING id`, runID)
	if err != nil {
		return nil, err
	}
	// SQLite RETURNING has no order. Preserve the submission order for multiple
	// ready tasks addressed to the same member.
	var turns []chatroom.Turn
	if len(ids) > 0 {
		encoded, err := json.Marshal(ids)
		if err != nil {
			return nil, err
		}
		turns, err = queryTurns(ctx, tx, "SELECT "+turnColumns+" FROM turns WHERE id IN(SELECT value FROM json_each(?)) ORDER BY seq", string(encoded))
		if err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return turns, nil
}

func (r *RunsRepository) StartTurn(ctx context.Context, id string) (chatroom.Turn, error) {
	t, err := scanTurn(r.writer.QueryRowContext(ctx, "UPDATE turns SET status='running',started_at=? WHERE id=? AND status='queued' RETURNING "+turnColumns, time.Now().UnixMicro(), id))
	if errors.Is(err, chatroom.ErrNotFound) {
		return t, chatroom.ErrConflict
	}
	return t, err
}

func (r *RunsRepository) CancelUnstartedTurn(ctx context.Context, id string) ([]chatroom.Turn, error) {
	return r.finish(ctx, id, chatroom.TurnCancelled, "", nil, nil, "status IN ('pending','queued')")
}

func (r *RunsRepository) FinishTurn(ctx context.Context, id string, status chatroom.TurnStatus, errorText string, deliveries []chatroom.DeliveryRef, reply *chatroom.RoomMessage, reported ...chatroom.ReportedFile) ([]chatroom.Turn, error) {
	var allowed string
	switch status {
	case chatroom.TurnCompleted:
		allowed = "status='running'"
	case chatroom.TurnFailed:
		allowed = "status IN ('queued','running')"
	case chatroom.TurnCancelled:
		allowed = "status IN ('pending','queued','running')"
	default:
		return nil, fmt.Errorf("%w: invalid terminal status %q", chatroom.ErrInvalidArgument, status)
	}
	return r.finish(ctx, id, status, errorText, deliveries, reply, allowed, reported...)
}

func (r *RunsRepository) finish(ctx context.Context, id string, status chatroom.TurnStatus, errorText string, deliveries []chatroom.DeliveryRef, reply *chatroom.RoomMessage, allowed string, reported ...chatroom.ReportedFile) ([]chatroom.Turn, error) {
	tx, err := r.writer.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	changed, err := finishTurn(ctx, tx, id, status, errorText, deliveries, allowed)
	if err != nil {
		return nil, err
	}
	if status == chatroom.TurnCompleted {
		for _, item := range reported {
			if _, err := tx.ExecContext(ctx, "INSERT INTO studio_reported_files(turn_id,path,error_text) VALUES(?,?,?)", id, item.Path, item.Error); err != nil {
				return nil, err
			}
		}
		changed[0].ReportedFiles = reported
	}
	var final chatroom.RoomMessage
	var cache []chatroom.RoomMessage
	for i, t := range changed {
		if i == 0 && reply != nil {
			if reply.ID != t.MessageID || reply.SenderAgentID != t.AgentID {
				return nil, chatroom.ErrConflict
			}
			final = *reply
			final.Status = string(t.Status)
			var live bool
			final, live, err = updateMessage(ctx, tx, final)
			if err != nil {
				return nil, err
			}
			if live {
				cache = append(cache, final)
			}
		} else if err = projectTerminalStatus(ctx, tx, t); err != nil {
			return nil, err
		}
	}
	if err = r.messages.live.commit(tx, cache); err != nil {
		return nil, err
	}
	if reply != nil {
		*reply = final
	}
	return changed, nil
}

func finishTurn(ctx context.Context, tx *sql.Tx, id string, status chatroom.TurnStatus, errorText string, deliveries []chatroom.DeliveryRef, allowed string) ([]chatroom.Turn, error) {
	refs, err := json.Marshal(deliveries)
	if err != nil {
		return nil, err
	}
	now := time.Now().UnixMicro()
	t, err := scanTurn(tx.QueryRowContext(ctx, `UPDATE turns SET status=?,finished_at=?,error_text=?,deliveries=? WHERE id=? AND `+allowed+" RETURNING "+turnColumns, status, now, errorText, string(refs), id))
	if errors.Is(err, chatroom.ErrNotFound) {
		return nil, chatroom.ErrConflict
	}
	if err != nil {
		return nil, err
	}
	changed := []chatroom.Turn{t}
	if status != chatroom.TurnCompleted {
		skipped, err := queryTurns(ctx, tx, `WITH RECURSIVE children(id) AS (
			SELECT to_turn_id FROM turn_edges WHERE run_id=? AND from_turn_id=?
			UNION SELECT e.to_turn_id FROM turn_edges e JOIN children c ON e.from_turn_id=c.id WHERE e.run_id=?
		) UPDATE turns SET status='skipped',blocked_by=?,finished_at=? WHERE run_id=? AND status='pending' AND id IN (SELECT id FROM children) RETURNING `+turnColumns, t.RunID, id, t.RunID, id, now, t.RunID)
		if err != nil {
			return nil, err
		}
		changed = append(changed, skipped...)
	}
	return changed, nil
}

// A new sequence number makes an interrupted or skipped reply visible to a
// consumer already past its original placeholder.
func projectTerminalStatus(ctx context.Context, tx *sql.Tx, t chatroom.Turn) error {
	var seq int64
	err := tx.QueryRowContext(ctx, `UPDATE rooms SET next_seq=next_seq+1,updated_at=? WHERE id=(SELECT room_id FROM runs WHERE id=?) RETURNING next_seq-1`, chatTime(time.Now()), t.RunID).Scan(&seq)
	if err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, "UPDATE room_messages SET status=?,seq=? WHERE id=? AND status IN ('queued','streaming')", t.Status, seq, t.MessageID)
	return requireCurrentRow(res, err)
}

// ReconcileInterruptedTurns runs before new submissions. Only claimed work
// may have had side effects. Return the remaining pending runs for dispatch.
func (r *RunsRepository) ReconcileInterruptedTurns(ctx context.Context) ([]string, error) {
	tx, err := r.writer.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// Keep native resume identities and synchronized cursors. Process IDs
	// only identify live workers in this instance.
	if _, err = tx.ExecContext(ctx, `UPDATE room_agents SET active_pid=0,last_error='studio process restarted',updated_at=?
		WHERE id IN (SELECT agent_id FROM turns WHERE status IN ('queued','running'))`, chatTime(time.Now())); err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE room_agents SET active_pid=0 WHERE active_pid<>0`); err != nil {
		return nil, err
	}
	ids, err := queryIDs(ctx, tx, "SELECT id FROM turns WHERE status IN ('queued','running') ORDER BY run_id,seq")
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		changed, err := finishTurn(ctx, tx, id, chatroom.TurnFailed, "studio process restarted", nil, "status IN ('queued','running')")
		if err != nil {
			return nil, err
		}
		for _, t := range changed {
			if err := projectTerminalStatus(ctx, tx, t); err != nil {
				return nil, err
			}
		}
	}
	pending, err := queryIDs(ctx, tx, "SELECT DISTINCT run_id FROM turns WHERE status='pending' ORDER BY run_id")
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return pending, nil
}
