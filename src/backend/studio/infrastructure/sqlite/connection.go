// Package sqlite owns the independent Studio database and schema validation.
package sqlite

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

//go:embed session_files.sql
var sessionFilesSchema string

// ErrIncompatibleSchema rejects databases without a supported schema.
var ErrIncompatibleSchema = errors.New("incompatible studio sqlite schema")

// Open initializes an empty file or validates an existing current schema.
// Connection pragmas are encoded in the DSN so replacement connections also
// enforce foreign keys. File-backed storage is required for WAL durability.
func Open(ctx context.Context, path string) (_ *sql.DB, err error) {
	if path == "" || path == ":memory:" || strings.HasPrefix(path, "file:") {
		return nil, errors.New("studio database must be a filesystem path")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve studio database: %w", err)
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(absolute)}
	query := u.Query()
	query.Add("_pragma", "foreign_keys(1)")
	query.Add("_pragma", "busy_timeout(5000)")
	u.RawQuery = query.Encode()
	if info, statErr := os.Stat(absolute); statErr == nil && info.Size() > 0 {
		// Closing even an idle writable SQLite connection can checkpoint an
		// abandoned WAL. Check the contract before opening one on existing data.
		if err := validateExistingFile(ctx, u); err != nil {
			return nil, err
		}
	} else if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return nil, fmt.Errorf("inspect studio database file: %w", statErr)
	}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, fmt.Errorf("open studio sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)
	defer func() {
		if err != nil {
			err = errors.Join(err, db.Close())
		}
	}()
	if err = initialize(ctx, db); err != nil {
		return nil, err
	}
	return db, nil
}

func validateExistingFile(ctx context.Context, uri url.URL) (err error) {
	query := uri.Query()
	query.Set("mode", "ro")
	uri.RawQuery = query.Encode()
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	_, err = inspectSchema(ctx, db)
	if errors.Is(err, errSessionMigration) {
		return nil
	}
	return err
}

func inspectSchema(ctx context.Context, db *sql.DB) (empty bool, err error) {
	objects, err := schemaObjects(ctx, db)
	if err != nil {
		return false, fmt.Errorf("inspect studio schema: %w", err)
	}
	if len(objects) == 0 {
		return true, nil
	}
	err = validateSchema(ctx, objects)
	return false, err
}

func initialize(ctx context.Context, db *sql.DB) error {
	if err := checkIntegrity(ctx, db); err != nil {
		return err
	}
	empty, err := inspectSchema(ctx, db)
	migrate := errors.Is(err, errSessionMigration)
	if err != nil && !migrate {
		return err
	}
	var journal string
	if err := db.QueryRowContext(ctx, "PRAGMA journal_mode = WAL").Scan(&journal); err != nil {
		return fmt.Errorf("enable studio WAL: %w", err)
	}
	if journal != "wal" {
		return fmt.Errorf("studio WAL mode unavailable: %s", journal)
	}
	if empty {
		return applySchema(ctx, db, schema+sessionFilesSchema)
	}
	if migrate {
		return applySchema(ctx, db, sessionFilesSchema)
	}
	return nil
}

func checkIntegrity(ctx context.Context, db *sql.DB) error {
	var result string
	if err := db.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&result); err != nil {
		return fmt.Errorf("inspect studio database integrity: %w", err)
	}
	if result != "ok" {
		return fmt.Errorf("studio database integrity check failed: %s", result)
	}
	return nil
}

func applySchema(ctx context.Context, db *sql.DB, ddl string) (err error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin studio schema: %w", err)
	}
	defer func() {
		if err != nil {
			rollbackErr := tx.Rollback()
			if !errors.Is(rollbackErr, sql.ErrTxDone) {
				err = errors.Join(err, rollbackErr)
			}
		}
	}()
	// Journal mode is selected before the transaction, not inside schema DDL.
	ddl = strings.ReplaceAll(ddl, "PRAGMA journal_mode = WAL;", "")
	if _, err = tx.ExecContext(ctx, ddl); err != nil {
		return fmt.Errorf("create studio schema: %w", err)
	}
	if err = backfillMemberDirectories(ctx, tx); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("commit studio schema: %w", err)
	}
	return nil
}
