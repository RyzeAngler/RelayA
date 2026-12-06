package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

type MessagesRepository struct {
	repositoryDB
	live liveMessages
}

func NewMessagesRepository(db *sql.DB) (*MessagesRepository, error) {
	if db == nil {
		return nil, errors.New("studio messages database is required")
	}
	return &MessagesRepository{repositoryDB: repositoryDB{db: db, reader: db}}, nil
}

const messageColumns = `id,room_id,seq,sender_kind,COALESCE(sender_agent_id,''),content_markdown,
trace_steps_json,touched_files_json,conflict_alert_json,git_diff_stat,status,created_at,reply_to_message_id,request_digest,live_body_digest<>'' AND content_markdown=''`

func (r *MessagesRepository) MessageByID(ctx context.Context, roomID, id string) (chatroom.RoomMessage, error) {
	v, err := scanMessage(r.reader.QueryRowContext(ctx, "SELECT "+messageColumns+" FROM room_messages WHERE room_id=? AND id=?", roomID, id))
	if err == nil {
		r.live.restore(&v)
	}
	return v, err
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
	var liveRows []chatroom.RoomMessage
	for _, m := range rows {
		if m.SenderKind == "agent" && (m.ContentMarkdown != "" || len(m.TraceSteps) > 0) {
			liveRows = append(liveRows, m)
		}
	}
	if err = r.live.commit(tx, liveRows); err != nil {
		return nil, err
	}
	return rows, nil
}

func appendMessage(ctx context.Context, tx *sql.Tx, v chatroom.RoomMessage) (chatroom.RoomMessage, error) {
	if v.ID == "" {
		v.ID = uuid.NewString()
	}
	if v.Status == "" {
		v.Status = "completed"
	}
	v.CreatedAt = time.Now().UTC()
	disk, live := messageForDisk(v)
	normalizeMessageArrays(&v)
	trace, touched, conflict, err := encodeMessage(&disk)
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
	_, err = tx.ExecContext(ctx, `INSERT INTO room_messages(id,room_id,seq,sender_kind,sender_agent_id,
content_markdown,trace_steps_json,touched_files_json,conflict_alert_json,git_diff_stat,status,created_at,reply_to_message_id,request_digest,live_body_digest) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		v.ID, v.RoomID, v.Seq, v.SenderKind, nullableChatID(v.SenderAgentID), disk.ContentMarkdown, trace, touched, conflict, disk.GitDiffStat, v.Status, chatTime(v.CreatedAt), v.ReplyToMessageID, v.RequestDigest, liveBodyDigest(live, v.ContentMarkdown))
	if err != nil {
		return v, chatWriteError(err)
	}
	return v, nil
}

func (r *MessagesRepository) UpdateMessage(ctx context.Context, v chatroom.RoomMessage) (_ chatroom.RoomMessage, err error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return v, err
	}
	defer func() {
		if err != nil {
			err = rollbackError(tx, err)
		}
	}()
	v, live, err := updateMessage(ctx, tx, v)
	if err != nil {
		return v, err
	}
	if live {
		return v, r.live.commit(tx, []chatroom.RoomMessage{v})
	}
	return v, tx.Commit()
}

func updateMessage(ctx context.Context, tx *sql.Tx, v chatroom.RoomMessage) (chatroom.RoomMessage, bool, error) {
	disk, live := messageForDisk(v)
	normalizeMessageArrays(&v)
	trace, touched, conflict, err := encodeMessage(&disk)
	if err != nil {
		return v, false, err
	}
	var previousStatus, previousContent, previousDigest string
	originalSeq := v.Seq
	// Acquire the SQLite writer before inspecting the transition. Streaming
	// placeholders are visible, but only a terminal transition commits history.
	err = tx.QueryRowContext(ctx, `UPDATE room_messages SET seq=seq WHERE id=? AND room_id=? AND seq=? AND sender_kind=? AND COALESCE(sender_agent_id,'')=? RETURNING status,content_markdown,live_body_digest`,
		v.ID, v.RoomID, v.Seq, v.SenderKind, v.SenderAgentID).Scan(&previousStatus, &previousContent, &previousDigest)
	if err != nil {
		return v, false, chatReadError(err)
	}
	if previousStatus != "queued" && previousStatus != "streaming" && (v.Status != previousStatus || disk.ContentMarkdown != previousContent || (previousDigest != "" && previousDigest != liveBodyDigest(live, v.ContentMarkdown))) {
		return v, false, chatroom.ErrConflict
	}
	if previousStatus == "streaming" && v.Status == "queued" {
		return v, false, chatroom.ErrConflict
	}
	if (previousStatus == "streaming" || previousStatus == "queued") && !v.InProgress() {
		err = tx.QueryRowContext(ctx, `UPDATE rooms SET next_seq=next_seq+1,updated_at=? WHERE id=? RETURNING next_seq-1`, chatTime(time.Now().UTC()), v.RoomID).Scan(&v.Seq)
		if err != nil {
			return v, false, chatReadError(err)
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE room_messages SET seq=?,content_markdown=?,trace_steps_json=?,touched_files_json=?,
conflict_alert_json=?,git_diff_stat=?,status=?,live_body_digest=? WHERE id=? AND room_id=? AND seq=? AND sender_kind=? AND COALESCE(sender_agent_id,'')=?`,
		v.Seq, disk.ContentMarkdown, trace, touched, conflict, disk.GitDiffStat, v.Status, liveBodyDigest(live, v.ContentMarkdown), v.ID, v.RoomID, originalSeq, v.SenderKind, v.SenderAgentID)
	if err != nil {
		return v, false, chatWriteError(err)
	}
	return v, live, nil
}

func (r *MessagesRepository) MessagesAfter(ctx context.Context, roomID string, after int64) ([]chatroom.RoomMessage, error) {
	if after < 0 {
		return nil, fmt.Errorf("%w: negative message cursor", chatroom.ErrInvalidArgument)
	}
	rows, err := queryMessages(ctx, r.reader, "SELECT "+messageColumns+" FROM room_messages WHERE room_id=? AND seq>max(?,(SELECT session_start_seq FROM rooms WHERE id=room_id)) ORDER BY seq", roomID, after)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		r.live.restore(&rows[i])
	}
	return rows, nil
}

// MemoryAuthor verifies a confirmed excerpt against the final message digest.
// It remains usable after restart without restoring the reply body to SQLite.
func (r *MessagesRepository) MemoryAuthor(ctx context.Context, room, session, id, content string) (string, error) {
	var source string
	err := r.reader.QueryRowContext(ctx, `SELECT d.directory FROM room_messages m
    JOIN rooms r ON r.id=m.room_id JOIN studio_member_directories d ON d.room_id=m.room_id AND d.member_id=m.sender_agent_id
    WHERE m.room_id=? AND r.active_session_id=? AND m.seq>r.session_start_seq AND m.id=? AND m.sender_kind='agent'
    AND m.status='completed' AND m.live_body_digest=?`, room, session, id, liveBodyDigest(true, content)).Scan(&source)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("%w: 无法核实这段记忆的成员来源", chatroom.ErrConflict)
	}
	return source, err
}

func liveBodyDigest(live bool, body string) string {
	if !live || body == "" {
		return ""
	}
	hash := sha256.Sum256([]byte(body))
	return hex.EncodeToString(hash[:])
}

func normalizeMessageArrays(v *chatroom.RoomMessage) {
	if v.TraceSteps == nil {
		v.TraceSteps = []agentruntime.NormalizedStreamEvent{}
	}
	if v.TouchedFiles == nil {
		v.TouchedFiles = []string{}
	}
}

func encodeMessage(v *chatroom.RoomMessage) (string, string, string, error) {
	normalizeMessageArrays(v)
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
	err := row.Scan(&v.ID, &v.RoomID, &v.Seq, &v.SenderKind, &v.SenderAgentID, &v.ContentMarkdown, &trace, &touched, &conflict, &v.GitDiffStat, &v.Status, &created, &v.ReplyToMessageID, &v.RequestDigest, &v.BodyUnavailable)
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
