package sqlite

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"sync"
	"testing"
)

var rollbackDriverOnce sync.Once
var driverRollbackFailure = errors.New("driver rollback I/O failure")

type rollbackDriver struct{}

func (rollbackDriver) Open(string) (driver.Conn, error) { return rollbackConn{}, nil }

type rollbackConn struct{}

func (rollbackConn) Close() error { return nil }
func (rollbackConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("unexpected prepare")
}
func (rollbackConn) Begin() (driver.Tx, error) { return failingRollback{}, nil }

type failingRollback struct{}

func (failingRollback) Commit() error   { return nil }
func (failingRollback) Rollback() error { return driverRollbackFailure }

func TestHubRollbackIgnoresFinishedTransactionAndPreservesRealFailure(t *testing.T) {
	rollbackDriverOnce.Do(func() { sql.Register("suxuan-test-rollback-failure", rollbackDriver{}) })
	db, err := sql.Open("suxuan-test-rollback-failure", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	cause := errors.New("original business failure")
	got := rollbackError(tx, cause)
	if !errors.Is(got, cause) || !errors.Is(got, driverRollbackFailure) {
		t.Fatalf("rollback cause lost: %v", got)
	}
	if got := rollbackError(tx, cause); got != cause {
		t.Fatalf("finished transaction polluted business error: %v", got)
	}
}
