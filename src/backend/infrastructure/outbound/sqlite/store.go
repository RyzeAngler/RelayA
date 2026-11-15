// Package sqlite provides the local SQLite repository implementation.
package sqlite

import (
	"context"
	"database/sql"
	"embed"
	"errors"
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

// ErrIncompatibleSchema means that an existing database was created with a
// different RelayA schema. The first-version product deliberately rejects it
// instead of changing or guessing the user's data.
var ErrIncompatibleSchema = errors.New("incompatible sqlite schema")

type schemaRequirement struct {
	table   string
	columns []string
}

var currentSchemaRequirements = []schemaRequirement{
	{table: "wire_messages", columns: []string{"stream_key"}},
	{table: "app_settings", columns: []string{"identity_private_key", "identity_public_key"}},
	{table: "execution_leases"},
	{table: "peer_identities"},
	{table: "peer_snapshot_revisions"},
	{table: "local_snapshot_revisions"},
	{table: "idempotency_keys", columns: []string{"state"}},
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

// Migrate creates the current local schema. The pre-1.0 application has no
// legacy schema migration path; a development database is recreated when the
// schema changes.
func (s *Store) Migrate(ctx context.Context) error {
	if err := s.validateCurrentSchema(ctx); err != nil {
		return fmt.Errorf("migrate sqlite: %w", err)
	}
	schema, err := schemaFS.ReadFile("schema.sql")
	if err != nil {
		return fmt.Errorf("read embedded schema: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, string(schema)); err != nil {
		return fmt.Errorf("migrate sqlite: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO app_settings (id, last_saved_at) VALUES (1, ?)`, formatTime(time.Now().UTC())); err != nil {
		return fmt.Errorf("initialize app settings: %w", err)
	}
	return nil
}

// validateCurrentSchema rejects a non-empty database before schema.sql can
// partially execute against it. This is a structural check only; it does not
// alter, migrate, or delete an existing database.
func (s *Store) validateCurrentSchema(ctx context.Context) error {
	var tableCount int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'`).Scan(&tableCount); err != nil {
		return fmt.Errorf("inspect sqlite schema: %w", err)
	}
	if tableCount == 0 {
		return nil
	}
	for _, requirement := range currentSchemaRequirements {
		columns, err := s.tableColumns(ctx, requirement.table)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: required table %q is missing; this build does not migrate older databases", ErrIncompatibleSchema, requirement.table)
		}
		if err != nil {
			return fmt.Errorf("inspect sqlite table %q: %w", requirement.table, err)
		}
		for _, column := range requirement.columns {
			if _, ok := columns[column]; !ok {
				return fmt.Errorf("%w: table %q is missing column %q; this build does not migrate older databases", ErrIncompatibleSchema, requirement.table, column)
			}
		}
	}
	return nil
}

func (s *Store) tableColumns(ctx context.Context, table string) (map[string]struct{}, error) {
	query := fmt.Sprintf(`PRAGMA table_info("%s")`, table)
	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	columns := make(map[string]struct{})
	for rows.Next() {
		var cid, notNull, primaryKey int
		var name, columnType string
		var defaultValue sql.NullString
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			return nil, err
		}
		columns[name] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(columns) == 0 {
		return nil, sql.ErrNoRows
	}
	return columns, nil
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
		if rollbackErr := tx.Rollback(); rollbackErr != nil {
			return errors.Join(err, fmt.Errorf("rollback sqlite transaction: %w", rollbackErr))
		}
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit sqlite transaction: %w", err)
	}
	return nil
}
