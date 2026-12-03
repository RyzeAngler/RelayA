package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

type MessagesRepository struct{ db *sql.DB }

func NewMessagesRepository(db *sql.DB) (*MessagesRepository, error) {
	if db == nil {
		return nil, errors.New("studio messages database is required")
	}
	return &MessagesRepository{db: db}, nil
}

const messageColumns = `id,room_id,seq,sender_kind,COALESCE(sender_agent_id,''),no_file_edit_requested,content_markdown,
trace_steps_json,touched_files_json,conflict_alert_json,git_diff_stat,status,created_at,reply_to_message_id,request_digest`

func (r *MessagesRepository) MessageByID(ctx context.Context, roomID, id string) (chatroom.RoomMessage, error) {
	return scanMessage(r.db.QueryRowContext(ctx, "SELECT "+messageColumns+" FROM room_messages WHERE room_id=? AND id=?", roomID, id))
}

func (r *MessagesRepository) AppendMessage(ctx context.Context, v chatroom.RoomMessage) (chatroom.RoomMessage, error) {
	rows, err := r.AppendMessages(ctx, []chatroom.RoomMessage{v})
	if err != nil {
		return v, err
	}
	return rows[0], nil
}

// AppendMessages commits the user input and all delivery placeholders together.
func (r *MessagesRepository) AppendMessages(ctx context.Context, messages []chatroom.RoomMessage) (_ []chatroom.RoomMessage, err error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			err = rollbackError(tx, err)
		}
	}()
	rows := make([]chatroom.RoomMessage, 0, len(messages))
	for _, v := range messages {
		saved, err := appendMessage(ctx, tx, v)
		if err != nil {
			return nil, err
		}
		rows = append(rows, saved)
	}
	return rows, tx.Commit()
}

func appendMessage(ctx context.Context, tx *sql.Tx, v chatroom.RoomMessage) (chatroom.RoomMessage, error) {
	if v.ID == "" {
		v.ID = uuid.NewString()
	}
	if v.Status == "" {
		v.Status = "completed"
	}
	v.CreatedAt = time.Now().UTC()
	trace, touched, conflict, err := encodeMessage(&v)
	if err != nil {
		return v, err
	}
	var title string
	if v.SenderKind == "user" {
		title = chatroom.TitleFromMessage(v.ContentMarkdown)
	}
	err = tx.QueryRowContext(ctx, `UPDATE rooms SET next_seq=next_seq+1,updated_at=?,
title=CASE WHEN title='' THEN ? ELSE title END WHERE id=? RETURNING next_seq-1`, chatTime(v.CreatedAt), title, v.RoomID).Scan(&v.Seq)
	if err != nil {
		return v, chatReadError(err)
	}
	if v.SenderAgentID != "" {
		var id string
		if err = tx.QueryRowContext(ctx, "SELECT id FROM room_agents WHERE id=? AND room_id=?", v.SenderAgentID, v.RoomID).Scan(&id); err != nil {
			return v, chatReadError(err)
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO room_messages(id,room_id,seq,sender_kind,sender_agent_id,no_file_edit_requested,
content_markdown,trace_steps_json,touched_files_json,conflict_alert_json,git_diff_stat,status,created_at,reply_to_message_id,request_digest) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		v.ID, v.RoomID, v.Seq, v.SenderKind, nullableChatID(v.SenderAgentID), v.NoFileEditRequested, v.ContentMarkdown, trace, touched, conflict, v.GitDiffStat, v.Status, chatTime(v.CreatedAt), v.ReplyToMessageID, v.RequestDigest)
	if err != nil {
		return v, chatWriteError(err)
	}
	return v, nil
}

func (r *MessagesRepository) UpdateMessage(ctx context.Context, v chatroom.RoomMessage) (_ chatroom.RoomMessage, err error) {
	trace, touched, conflict, err := encodeMessage(&v)
	if err != nil {
		return v, err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return v, err
	}
	defer func() {
		if err != nil {
			err = rollbackError(tx, err)
		}
	}()
	var previousStatus, previousContent string
	originalSeq := v.Seq
	// Acquire the SQLite writer before inspecting the transition. Streaming
	// placeholders are visible, but only a terminal transition commits history.
	err = tx.QueryRowContext(ctx, `UPDATE room_messages SET seq=seq WHERE id=? AND room_id=? AND seq=? AND sender_kind=? AND COALESCE(sender_agent_id,'')=? RETURNING status,content_markdown`,
		v.ID, v.RoomID, v.Seq, v.SenderKind, v.SenderAgentID).Scan(&previousStatus, &previousContent)
	if err != nil {
		return v, chatReadError(err)
	}
	if previousStatus != "queued" && previousStatus != "streaming" && (v.Status != previousStatus || v.ContentMarkdown != previousContent) {
		return v, chatroom.ErrConflict
	}
	if previousStatus == "streaming" && v.Status == "queued" {
		return v, chatroom.ErrConflict
	}
	if (previousStatus == "streaming" || previousStatus == "queued") && !v.InProgress() {
		err = tx.QueryRowContext(ctx, `UPDATE rooms SET next_seq=next_seq+1,updated_at=? WHERE id=? RETURNING next_seq-1`, chatTime(time.Now().UTC()), v.RoomID).Scan(&v.Seq)
		if err != nil {
			return v, chatReadError(err)
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE room_messages SET seq=?,content_markdown=?,trace_steps_json=?,touched_files_json=?,
conflict_alert_json=?,git_diff_stat=?,status=? WHERE id=? AND room_id=? AND seq=? AND sender_kind=? AND COALESCE(sender_agent_id,'')=?`,
		v.Seq, v.ContentMarkdown, trace, touched, conflict, v.GitDiffStat, v.Status, v.ID, v.RoomID, originalSeq, v.SenderKind, v.SenderAgentID)
	if err != nil {
		return v, chatWriteError(err)
	}
	return v, tx.Commit()
}

func (r *MessagesRepository) MessagesAfter(ctx context.Context, roomID string, after int64) ([]chatroom.RoomMessage, error) {
	if after < 0 {
		return nil, fmt.Errorf("%w: negative message cursor", chatroom.ErrInvalidArgument)
	}
	return queryMessages(ctx, r.db, "SELECT "+messageColumns+" FROM room_messages WHERE room_id=? AND seq>max(?,(SELECT session_start_seq FROM rooms WHERE id=room_id)) ORDER BY seq", roomID, after)
}

func (r *MessagesRepository) MaxMessageSeq(ctx context.Context, roomID string) (int64, error) {
	var seq int64
	err := r.db.QueryRowContext(ctx, `SELECT COALESCE((SELECT MAX(seq) FROM room_messages WHERE room_id=rooms.id AND status NOT IN ('queued','streaming')),0) FROM rooms WHERE id=?`, roomID).Scan(&seq)
	return seq, chatReadError(err)
}

func encodeMessage(v *chatroom.RoomMessage) (string, string, string, error) {
	if v.TraceSteps == nil {
		v.TraceSteps = []agentruntime.NormalizedStreamEvent{}
	}
	if v.TouchedFiles == nil {
		v.TouchedFiles = []string{}
	}
	trace, err := json.Marshal(v.TraceSteps)
	if err != nil {
		return "", "", "", err
	}
	touched, err := json.Marshal(v.TouchedFiles)
	if err != nil {
		return "", "", "", err
	}
	conflict := ""
	if v.ConflictAlert != nil {
		encoded, err := json.Marshal(v.ConflictAlert)
		if err != nil {
			return "", "", "", err
		}
		conflict = string(encoded)
	}
	return string(trace), string(touched), conflict, nil
}

type messageQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func queryMessages(ctx context.Context, db messageQueryer, query string, args ...any) (_ []chatroom.RoomMessage, err error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	values := []chatroom.RoomMessage{}
	for rows.Next() {
		v, e := scanMessage(rows)
		if e != nil {
			return nil, e
		}
		values = append(values, v)
	}
	return values, rows.Err()
}

func scanMessage(row rowScanner) (chatroom.RoomMessage, error) {
	var v chatroom.RoomMessage
	var trace, touched, conflict, created string
	err := row.Scan(&v.ID, &v.RoomID, &v.Seq, &v.SenderKind, &v.SenderAgentID, &v.NoFileEditRequested, &v.ContentMarkdown, &trace, &touched, &conflict, &v.GitDiffStat, &v.Status, &created, &v.ReplyToMessageID, &v.RequestDigest)
	if err != nil {
		return v, chatReadError(err)
	}
	if err := json.Unmarshal([]byte(trace), &v.TraceSteps); err != nil {
		return v, fmt.Errorf("decode stored trace steps: %w", err)
	}
	if err := json.Unmarshal([]byte(touched), &v.TouchedFiles); err != nil {
		return v, fmt.Errorf("decode stored touched files: %w", err)
	}
	if v.TraceSteps == nil || v.TouchedFiles == nil {
		return v, errors.New("stored message arrays must not be null")
	}
	if conflict != "" {
		if err := json.Unmarshal([]byte(conflict), &v.ConflictAlert); err != nil {
			return v, fmt.Errorf("decode stored conflict alert: %w", err)
		}
	}
	v.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
	return v, err
}

var _ application.MessageStore = (*MessagesRepository)(nil)
