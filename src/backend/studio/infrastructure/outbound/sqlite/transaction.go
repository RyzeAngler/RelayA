package sqlite

import (
	"database/sql"
	"errors"
)

func rollbackError(tx *sql.Tx, cause error) error {
	rollbackErr := tx.Rollback()
	if rollbackErr == nil || errors.Is(rollbackErr, sql.ErrTxDone) {
		return cause
	}
	return errors.Join(cause, rollbackErr)
}
