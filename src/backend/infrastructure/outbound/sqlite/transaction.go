package sqlite

import (
	"database/sql"
	"errors"
	"fmt"
)

func rollbackError(tx *sql.Tx, cause error) error {
	err := tx.Rollback()
	if err == nil || errors.Is(err, sql.ErrTxDone) {
		return cause
	}
	return errors.Join(cause, fmt.Errorf("rollback sqlite transaction: %w", err))
}
