package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

type ConsensusRepository struct{ repositoryDB }

func NewConsensusRepository(db *sql.DB) (*ConsensusRepository, error) {
	if db == nil {
		return nil, errors.New("studio consensus database is required")
	}
	return &ConsensusRepository{repositoryDB: repositoryDB{db: db, reader: db}}, nil
}

const consensusColumns = `id,project_id,category,title,content,COALESCE(source_message_id,''),pinned,revision,updated_at`

func (r *ConsensusRepository) ListConsensus(ctx context.Context, projectID string) (_ []chatroom.ConsensusItem, err error) {
	rows, err := r.reader.QueryContext(ctx, "SELECT "+consensusColumns+" FROM project_consensus_items WHERE project_id=? ORDER BY pinned DESC,updated_at DESC,id", projectID)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	values := []chatroom.ConsensusItem{}
	for rows.Next() {
		v, e := scanConsensus(rows)
		if e != nil {
			return nil, e
		}
		values = append(values, v)
	}
	return values, rows.Err()
}

func (r *ConsensusRepository) GetConsensus(ctx context.Context, id string) (chatroom.ConsensusItem, error) {
	return scanConsensus(r.reader.QueryRowContext(ctx, "SELECT "+consensusColumns+" FROM project_consensus_items WHERE id=?", id))
}

func (r *ConsensusRepository) SaveConsensus(ctx context.Context, v chatroom.ConsensusItem) (chatroom.ConsensusItem, error) {
	if strings.TrimSpace(v.Title) == "" || strings.TrimSpace(v.Content) == "" {
		return v, fmt.Errorf("%w: consensus title and content are required", chatroom.ErrInvalidArgument)
	}
	if v.Revision < 0 {
		return v, fmt.Errorf("%w: negative consensus revision", chatroom.ErrInvalidArgument)
	}
	if v.Revision > 0 {
		return r.updateConsensus(ctx, v)
	}
	if v.ID == "" {
		v.ID = uuid.NewString()
	}
	v.UpdatedAt = time.Now().UTC()
	err := r.db.QueryRowContext(ctx, `INSERT INTO project_consensus_items(id,project_id,category,title,content,source_message_id,pinned,revision,updated_at)
VALUES(?,?,?,?,?,?,?,1,?) RETURNING revision`,
		v.ID, v.ProjectID, v.Category, v.Title, v.Content, nullableChatID(v.SourceMessageID), v.Pinned, chatTime(v.UpdatedAt)).Scan(&v.Revision)
	return v, chatWriteError(err)
}

func (r *ConsensusRepository) updateConsensus(ctx context.Context, v chatroom.ConsensusItem) (chatroom.ConsensusItem, error) {
	v.UpdatedAt = time.Now().UTC()
	err := r.db.QueryRowContext(ctx, `UPDATE project_consensus_items SET category=?,title=?,content=?,source_message_id=?,
pinned=?,revision=revision+1,updated_at=? WHERE id=? AND project_id=? AND revision=? RETURNING revision`,
		v.Category, v.Title, v.Content, nullableChatID(v.SourceMessageID), v.Pinned, chatTime(v.UpdatedAt),
		v.ID, v.ProjectID, v.Revision).Scan(&v.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return v, chatroom.ErrConflict
	}
	return v, chatWriteError(err)
}

func (r *ConsensusRepository) DeleteConsensus(ctx context.Context, id string) error {
	result, err := r.db.ExecContext(ctx, "DELETE FROM project_consensus_items WHERE id=?", id)
	return chatAffected(result, err)
}

func scanConsensus(row rowScanner) (chatroom.ConsensusItem, error) {
	var v chatroom.ConsensusItem
	var updated string
	err := row.Scan(&v.ID, &v.ProjectID, &v.Category, &v.Title, &v.Content, &v.SourceMessageID, &v.Pinned, &v.Revision, &updated)
	if err != nil {
		return v, chatReadError(err)
	}
	v.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated)
	return v, err
}

var _ application.ConsensusStore = (*ConsensusRepository)(nil)
