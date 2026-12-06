package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

type RunsRepository struct {
	writer, reader *sql.DB
	messages       *MessagesRepository
}

func NewRunsRepository(writer, reader *sql.DB, messages *MessagesRepository) (*RunsRepository, error) {
	if writer == nil || reader == nil || messages == nil || messages.db != writer {
		return nil, errors.New("run repository requires writer, reader and shared message repository")
	}
	return &RunsRepository{writer: writer, reader: reader, messages: messages}, nil
}

const runColumns = "id,room_id,session_id,trigger_msg_id,created_at"
const turnColumns = "id,run_id,agent_id,message_id,submission_id,title,task,input_files,output_file,delivery_mode,outputs,deliveries,status,blocked_by,error_text,started_at,finished_at"

func (r *RunsRepository) CreateRunAtomic(ctx context.Context, user chatroom.RoomMessage, run chatroom.Run) (chatroom.Run, bool, error) {
	if run.ID == "" || !chatroom.IsFileSession(run.SessionID) || user.ID == "" || user.ID != run.TriggerMsgID || user.SenderKind != "user" || user.RoomID == "" || user.RoomID != run.RoomID || strings.TrimSpace(user.ContentMarkdown) == "" {
		return chatroom.Run{}, false, fmt.Errorf("%w: invalid source message for run", chatroom.ErrInvalidArgument)
	}
	if err := run.Validate(); err != nil {
		return chatroom.Run{}, false, err
	}
	tx, err := r.writer.BeginTx(ctx, nil)
	if err != nil {
		return chatroom.Run{}, false, err
	}
	defer tx.Rollback()
	var current string
	if err = tx.QueryRowContext(ctx, "SELECT active_session_id FROM rooms WHERE id=?", run.RoomID).Scan(&current); err != nil {
		return chatroom.Run{}, false, chatReadError(err)
	}
	if current != run.SessionID {
		return chatroom.Run{}, false, chatroom.ErrConflict
	}
	var id, body, digest string
	err = tx.QueryRowContext(ctx, `SELECT r.id,m.content_markdown,m.request_digest FROM runs r JOIN room_messages m ON m.id=r.trigger_msg_id WHERE r.trigger_msg_id=? AND r.room_id=? AND r.session_id=?`, user.ID, run.RoomID, run.SessionID).Scan(&id, &body, &digest)
	if err == nil {
		if body != user.ContentMarkdown || digest != user.RequestDigest {
			return chatroom.Run{}, false, chatroom.ErrConflict
		}
		existing, err := loadRun(ctx, tx, id)
		if err != nil {
			return chatroom.Run{}, false, err
		}
		return existing, false, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return chatroom.Run{}, false, err
	}
	if _, err = appendMessage(ctx, tx, user); err != nil {
		return chatroom.Run{}, false, err
	}
	run.CreatedAt = time.Now().UTC()
	if _, err = tx.ExecContext(ctx, "INSERT INTO runs("+runColumns+") VALUES(?,?,?,?,?)", run.ID, run.RoomID, run.SessionID, user.ID, run.CreatedAt.UnixMicro()); err != nil {
		return chatroom.Run{}, false, chatWriteError(err)
	}
	for i, turn := range run.Turns {
		if err = insertTurn(ctx, tx, run, i, turn); err != nil {
			return chatroom.Run{}, false, err
		}
	}
	for _, e := range run.Edges {
		if _, err = tx.ExecContext(ctx, "INSERT INTO turn_edges VALUES(?,?,?)", run.ID, e.FromTurnID, e.ToTurnID); err != nil {
			return chatroom.Run{}, false, chatWriteError(err)
		}
	}
	created, err := loadRun(ctx, tx, run.ID)
	if err != nil {
		return chatroom.Run{}, false, err
	}
	if err = tx.Commit(); err != nil {
		return chatroom.Run{}, false, err
	}
	return created, true, nil
}

func insertTurn(ctx context.Context, tx *sql.Tx, run chatroom.Run, i int, t chatroom.Turn) error {
	if t.MessageID == "" || (t.RunID != "" && t.RunID != run.ID) {
		return fmt.Errorf("%w: invalid turn %q", chatroom.ErrInvalidArgument, t.ID)
	}
	reply := chatroom.RoomMessage{ID: t.MessageID, RoomID: run.RoomID, SenderKind: "agent", SenderAgentID: t.AgentID, ReplyToMessageID: run.TriggerMsgID, Status: "queued"}
	if _, err := appendMessage(ctx, tx, reply); err != nil {
		return err
	}
	inputs, err := json.Marshal(t.InputFiles)
	if err != nil {
		return err
	}
	outputs, err := json.Marshal(t.Outputs)
	if err != nil {
		return err
	}
	if len(t.Outputs) > 0 {
		// A user-specified filename is a delivery contract. Reserve every
		// path inside the same writer transaction, including secondary files.
		var path string
		err := tx.QueryRowContext(ctx, `SELECT json_extract(proposed.value,'$.path')
				FROM runs r JOIN turns t ON t.run_id=r.id, json_each(t.outputs) reserved, json_each(?) proposed
				WHERE r.room_id=? AND r.session_id=? AND json_extract(proposed.value,'$.path')=json_extract(reserved.value,'$.path') COLLATE NOCASE
				LIMIT 1`, string(outputs), run.RoomID, run.SessionID).Scan(&path)
		if err == nil {
			return fmt.Errorf("%w: output already reserved: %s", chatroom.ErrConflict, path)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO turns(id,run_id,seq,agent_id,message_id,submission_id,title,task,input_files,output_file,delivery_mode,outputs,status) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,'pending')`, t.ID, run.ID, i, t.AgentID, t.MessageID, t.SubmissionID, t.Title, t.Task, string(inputs), t.OutputFile, t.DeliveryMode, string(outputs))
	if err != nil {
		return chatWriteError(err)
	}
	return nil
}

func scanTurn(row rowScanner) (chatroom.Turn, error) {
	var t chatroom.Turn
	var inputs, outputs, deliveries []byte
	var started, finished sql.NullInt64
	err := row.Scan(&t.ID, &t.RunID, &t.AgentID, &t.MessageID, &t.SubmissionID, &t.Title, &t.Task, &inputs, &t.OutputFile, &t.DeliveryMode, &outputs, &deliveries, &t.Status, &t.BlockedBy, &t.ErrorText, &started, &finished)
	if err != nil {
		return t, chatReadError(err)
	}
	if err := json.Unmarshal(inputs, &t.InputFiles); err != nil {
		return t, err
	}
	if err := json.Unmarshal(outputs, &t.Outputs); err != nil {
		return t, err
	}
	if err := json.Unmarshal(deliveries, &t.Deliveries); err != nil {
		return t, err
	}
	if started.Valid {
		at := time.UnixMicro(started.Int64).UTC()
		t.StartedAt = &at
	}
	if finished.Valid {
		at := time.UnixMicro(finished.Int64).UTC()
		t.FinishedAt = &at
	}
	return t, nil
}

func queryTurns(ctx context.Context, tx *sql.Tx, query string, args ...any) ([]chatroom.Turn, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []chatroom.Turn{}
	for rows.Next() {
		t, err := scanTurn(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, t)
	}
	return result, rows.Err()
}

func loadRun(ctx context.Context, tx *sql.Tx, id string) (chatroom.Run, error) {
	var run chatroom.Run
	var created int64
	err := tx.QueryRowContext(ctx, "SELECT "+runColumns+" FROM runs WHERE id=?", id).Scan(&run.ID, &run.RoomID, &run.SessionID, &run.TriggerMsgID, &created)
	if err != nil {
		return run, chatReadError(err)
	}
	run.CreatedAt = time.UnixMicro(created).UTC()
	run.Turns, err = queryTurns(ctx, tx, "SELECT "+turnColumns+" FROM turns WHERE run_id=? ORDER BY seq", run.ID)
	if err != nil {
		return run, err
	}
	if err = loadReportedFiles(ctx, tx, &run); err != nil {
		return run, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT from_turn_id,to_turn_id FROM turn_edges WHERE run_id=? ORDER BY from_turn_id,to_turn_id", id)
	if err != nil {
		return run, err
	}
	defer rows.Close()
	run.Edges = []chatroom.TurnEdge{}
	for rows.Next() {
		var e chatroom.TurnEdge
		if err = rows.Scan(&e.FromTurnID, &e.ToTurnID); err != nil {
			return run, err
		}
		run.Edges = append(run.Edges, e)
	}
	return run, rows.Err()
}

func (r *RunsRepository) GetRun(ctx context.Context, id string) (chatroom.Run, error) {
	tx, err := r.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return chatroom.Run{}, err
	}
	defer tx.Rollback()
	run, err := loadRun(ctx, tx, id)
	if err != nil {
		return run, err
	}
	return run, tx.Commit()
}

func queryIDs(ctx context.Context, tx *sql.Tx, query string, args ...any) ([]string, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (r *RunsRepository) ListRuns(ctx context.Context, roomID, sessionID string) ([]chatroom.Run, error) {
	tx, err := r.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	ids, err := queryIDs(ctx, tx, "SELECT id FROM runs WHERE room_id=? AND session_id=? ORDER BY created_at,id", roomID, sessionID)
	if err != nil {
		return nil, err
	}
	result := make([]chatroom.Run, 0, len(ids))
	for _, id := range ids {
		run, err := loadRun(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		result = append(result, run)
	}
	return result, tx.Commit()
}
