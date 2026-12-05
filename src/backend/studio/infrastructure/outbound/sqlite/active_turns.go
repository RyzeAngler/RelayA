package sqlite

import (
	"context"
	"database/sql"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

// checkIdle runs inside the same immediate writer transaction as the removal.
// A pending dependency can have no worker or cancellation handle yet.
func checkIdle(ctx context.Context, tx *sql.Tx, scope, id string) error {
	var busy bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM turns t
		JOIN runs r ON r.id=t.run_id JOIN rooms ON rooms.id=r.room_id
		WHERE t.status IN ('pending','queued','running') AND `+scope+"=?)", id).Scan(&busy)
	if err != nil {
		return err
	}
	if busy {
		return chatroom.ErrAgentBusy
	}
	return nil
}

func deleteIdle(ctx context.Context, db *sql.DB, table, scope, id string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = checkIdle(ctx, tx, scope, id); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE id=?", id)
	if err = chatAffected(result, err); err != nil {
		return err
	}
	return tx.Commit()
}
