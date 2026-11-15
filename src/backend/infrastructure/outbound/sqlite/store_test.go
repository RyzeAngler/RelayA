package sqlite

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateRejectsIncompatibleDatabaseBeforeSchemaExecution(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "relaya.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if _, err := store.db.ExecContext(ctx, `CREATE TABLE wire_messages (
		id TEXT PRIMARY KEY,
		peer_hub_id TEXT NOT NULL,
		direction TEXT NOT NULL,
		type TEXT NOT NULL,
		aggregate_id TEXT NOT NULL,
		aggregate_revision INTEGER NOT NULL,
		payload TEXT NOT NULL,
		status TEXT NOT NULL,
		attempts INTEGER NOT NULL DEFAULT 0,
		next_retry_at TEXT,
		created_at TEXT NOT NULL,
		acknowledged_at TEXT
	)`); err != nil {
		t.Fatalf("create old schema fixture: %v", err)
	}

	err = store.Migrate(ctx)
	if !errors.Is(err, ErrIncompatibleSchema) {
		t.Fatalf("Migrate error = %v, want ErrIncompatibleSchema", err)
	}
	if !strings.Contains(err.Error(), `missing column "stream_key"`) {
		t.Fatalf("Migrate error = %v, want missing stream_key diagnostic", err)
	}
	var tableCount int
	if err := store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'`).Scan(&tableCount); err != nil {
		t.Fatalf("count schema tables: %v", err)
	}
	if tableCount != 1 {
		t.Fatalf("schema table count = %d, want 1; incompatible database was mutated", tableCount)
	}
}
