// Package sqlite provides the local SQLite repository implementation.
package sqlite

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"time"

	_ "modernc.org/sqlite"

	"github.com/relaya/relaya/src/backend/application"
)

//go:embed schema.sql
var schemaFS embed.FS

// Store owns the local SQLite connection and transaction boundary.
type Store struct {
	db *sql.DB
}

// Open opens a SQLite database at path and applies connection pragmas.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)
	store := &Store{db: db}
	if _, err := db.Exec(`PRAGMA busy_timeout = 5000; PRAGMA foreign_keys = ON;`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("configure sqlite: %w", err)
	}
	return store, nil
}

// Close releases the SQLite connection.
func (s *Store) Close() error { return s.db.Close() }

// Migrate creates the current local schema.
func (s *Store) Migrate(ctx context.Context) error {
	schema, err := schemaFS.ReadFile("schema.sql")
	if err != nil {
		return fmt.Errorf("read embedded schema: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, string(schema)); err != nil {
		return fmt.Errorf("migrate sqlite: %w", err)
	}
	columns := []struct {
		table      string
		name       string
		definition string
	}{
		{"persons", "timezone", `TEXT NOT NULL DEFAULT 'UTC'`},
		{"hubs", "name", `TEXT NOT NULL DEFAULT 'RelayA'`},
		{"hubs", "network_status", `TEXT NOT NULL DEFAULT 'disconnected'`},
		{"hubs", "latency_ms", `INTEGER NOT NULL DEFAULT 0`},
		{"agents", "last_heartbeat_at", `TEXT`},
		{"agents", "probe_latency_ms", `INTEGER NOT NULL DEFAULT 0`},
		{"agents", "is_default", `INTEGER NOT NULL DEFAULT 0`},
		{"tasks", "received_at", `TEXT`},
		{"app_settings", "connection_key", `TEXT NOT NULL DEFAULT ''`},
		{"app_settings", "connection_revision", `INTEGER NOT NULL DEFAULT 1`},
	}
	for _, column := range columns {
		if err := s.ensureColumn(ctx, column.table, column.name, column.definition); err != nil {
			return err
		}
	}
	if _, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO app_settings (id, last_saved_at) VALUES (1, ?)`, formatTime(time.Now().UTC())); err != nil {
		return fmt.Errorf("initialize app settings: %w", err)
	}
	return nil
}

func (s *Store) ensureColumn(ctx context.Context, table, name, definition string) error {
	rows, err := s.db.QueryContext(ctx, `PRAGMA table_info(`+table+`)`)
	if err != nil {
		return fmt.Errorf("inspect %s columns: %w", table, err)
	}
	found := false
	for rows.Next() {
		var cid int
		var columnName, columnType string
		var notNull, primaryKey int
		var defaultValue sql.NullString
		if err := rows.Scan(&cid, &columnName, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			rows.Close()
			return err
		}
		if columnName == name {
			found = true
		}
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if found {
		return nil
	}
	if _, err := s.db.ExecContext(ctx, `ALTER TABLE `+table+` ADD COLUMN `+name+` `+definition); err != nil {
		return fmt.Errorf("add %s.%s: %w", table, name, err)
	}
	return nil
}

// Repositories returns repositories backed by the store connection.
func (s *Store) Repositories() application.Repositories {
	return repositories(s.db)
}

// WithinTx executes fn atomically and rolls back when fn returns an error.
func (s *Store) WithinTx(ctx context.Context, fn func(application.Repositories) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin sqlite transaction: %w", err)
	}
	if err := fn(repositories(tx)); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit sqlite transaction: %w", err)
	}
	return nil
}
