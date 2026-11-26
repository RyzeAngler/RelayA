package sqlite_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/relaya/relaya/src/backend/infrastructure/outbound/sqlite"
)

func TestMigrateRejectsIncompatibleDatabaseBeforeSchemaExecution(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "relaya.db")

	raw, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}
	if _, err := raw.ExecContext(ctx, `CREATE TABLE wire_messages (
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
		_ = raw.Close()
		t.Fatalf("create old schema fixture: %v", err)
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("close raw sqlite: %v", err)
	}

	store, err := sqlite.Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	err = store.Migrate(ctx)
	if !errors.Is(err, sqlite.ErrIncompatibleSchema) {
		t.Fatalf("Migrate error = %v, want ErrIncompatibleSchema", err)
	}
	if !strings.Contains(err.Error(), `missing column "stream_key"`) {
		t.Fatalf("Migrate error = %v, want missing stream_key diagnostic", err)
	}

	verify, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open verify sqlite: %v", err)
	}
	defer verify.Close()
	var tableCount int
	if err := verify.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'`).Scan(&tableCount); err != nil {
		t.Fatalf("count schema tables: %v", err)
	}
	if tableCount != 1 {
		t.Fatalf("schema table count = %d, want 1; incompatible database was mutated", tableCount)
	}
}
