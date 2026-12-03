package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	_ "modernc.org/sqlite"
)

func TestRollbackErrorIgnoresErrTxDoneAndPreservesCause(t *testing.T) {
	for _, state := range []string{"active", "committed", "rolled-back"} {
		t.Run(state, func(t *testing.T) {
			db, err := sql.Open("sqlite", ":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := db.Close(); err != nil {
					t.Error(err)
				}
			}()
			tx, err := db.BeginTx(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			if state == "committed" {
				err = tx.Commit()
			}
			if state == "rolled-back" {
				err = tx.Rollback()
			}
			if err != nil {
				t.Fatal(err)
			}
			cause := context.Canceled
			got := rollbackError(tx, cause)
			if got != cause || errors.Is(got, sql.ErrTxDone) {
				t.Fatalf("rollback polluted the original cancellation: %v", got)
			}
		})
	}
}
