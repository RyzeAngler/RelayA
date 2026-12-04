package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

type RoomsRepository struct{ db *sql.DB }

func NewRoomsRepository(db *sql.DB) (*RoomsRepository, error) {
	if db == nil {
		return nil, errors.New("studio rooms database is required")
	}
	return &RoomsRepository{db: db}, nil
}

const roomColumns = `id,project_id,title,max_handoff_hops,next_seq,created_at,updated_at,active_session_id,host_agent_id,host_provider_session_id,always_use_host`

func (r *RoomsRepository) ListRooms(ctx context.Context, projectID string) (_ []chatroom.RoomSummary, err error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+roomColumns+`,
		(SELECT json_group_array(agent_type ORDER BY display_order,id) FROM room_agents WHERE room_id=rooms.id)
		FROM rooms WHERE project_id=? ORDER BY updated_at DESC,id`, projectID)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	values := []chatroom.RoomSummary{}
	for rows.Next() {
		var memberTypes []byte
		room, err := scanRoom(rows, &memberTypes)
		if err != nil {
			return nil, err
		}
		summary := chatroom.RoomSummary{Room: room}
		if err := json.Unmarshal(memberTypes, &summary.MemberAgentTypes); err != nil {
			return nil, fmt.Errorf("decode room member types: %w", err)
		}
		values = append(values, summary)
	}
	return values, rows.Err()
}

func (r *RoomsRepository) GetRoom(ctx context.Context, id string) (chatroom.Room, error) {
	return scanRoom(r.db.QueryRowContext(ctx, "SELECT "+roomColumns+" FROM rooms WHERE id=?", id))
}

func (r *RoomsRepository) CreateRoom(ctx context.Context, v chatroom.Room) (chatroom.Room, error) {
	return insertRoom(ctx, r.db, v)
}

func (r *RoomsRepository) CreateRoomWithAgents(ctx context.Context, room chatroom.Room, agents []chatroom.RoomAgent) (_ chatroom.Room, err error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return room, err
	}
	defer func() {
		if rollbackErr := tx.Rollback(); !errors.Is(rollbackErr, sql.ErrTxDone) {
			err = errors.Join(err, rollbackErr)
		}
	}()
	room, err = insertRoom(ctx, tx, room)
	if err != nil {
		return room, err
	}
	for _, agent := range agents {
		agent.RoomID = room.ID
		if _, err = insertRoomAgent(ctx, tx, agent); err != nil {
			return room, err
		}
	}
	return room, tx.Commit()
}

func (r *RoomsRepository) RenameRoom(ctx context.Context, id, title string) (chatroom.Room, error) {
	if strings.TrimSpace(title) == "" {
		return chatroom.Room{}, fmt.Errorf("%w: room title is required", chatroom.ErrInvalidArgument)
	}
	return scanRoom(r.db.QueryRowContext(ctx, "UPDATE rooms SET title=?,updated_at=? WHERE id=? RETURNING "+roomColumns,
		strings.TrimSpace(title), chatTime(time.Now().UTC()), id))
}

func insertRoom(ctx context.Context, writer roomWriter, v chatroom.Room) (chatroom.Room, error) {
	if v.ProjectID == "" || v.MaxHandoffHops < 0 {
		return v, fmt.Errorf("%w: room requires project and nonnegative handoff limit", chatroom.ErrInvalidArgument)
	}
	v.Title = strings.TrimSpace(v.Title)
	if v.ID == "" {
		v.ID = uuid.NewString()
	}
	v.ActiveSessionID = newRoomSessionID()
	v.NextSeq = 1
	v.CreatedAt, v.UpdatedAt = time.Now().UTC(), time.Now().UTC()
	_, err := writer.ExecContext(ctx, "INSERT INTO rooms ("+roomColumns+") VALUES (?,?,?,?,?,?,?,?,?,?,?)", v.ID, v.ProjectID, v.Title, v.MaxHandoffHops, v.NextSeq, chatTime(v.CreatedAt), chatTime(v.UpdatedAt), v.ActiveSessionID, v.HostAgentID, v.HostProviderSessionID, v.AlwaysUseHost)
	v.Title = chatroom.DisplayRoomTitle(v.Title)
	return v, chatWriteError(err)
}

func (r *RoomsRepository) DeleteRoom(ctx context.Context, id string) error {
	result, err := r.db.ExecContext(ctx, "DELETE FROM rooms WHERE id=?", id)
	return chatAffected(result, err)
}

func scanRoom(row rowScanner, extra ...any) (chatroom.Room, error) {
	var v chatroom.Room
	var created, updated string
	columns := []any{&v.ID, &v.ProjectID, &v.Title, &v.MaxHandoffHops, &v.NextSeq, &created, &updated, &v.ActiveSessionID, &v.HostAgentID, &v.HostProviderSessionID, &v.AlwaysUseHost}
	if err := row.Scan(append(columns, extra...)...); err != nil {
		return v, chatReadError(err)
	}
	v.Title = chatroom.DisplayRoomTitle(v.Title)
	var err error
	v.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
	if err != nil {
		return v, fmt.Errorf("decode room created_at: %w", err)
	}
	v.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated)
	return v, err
}

var _ application.RoomStore = (*RoomsRepository)(nil)
