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
var preMemoryEditingSchema string

//go:embed session_content.sql
var sessionContentSchema string

var schema = preMemoryEditingSchema + sessionContentSchema

// ErrIncompatibleSchema rejects databases without a supported schema.
var ErrIncompatibleSchema = errors.New("incompatible studio sqlite schema")

// Open initializes an empty file, upgrades a recognized release, or validates
// the existing current schema.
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
		state, err := inspectExistingFile(ctx, u)
		if err != nil {
			return nil, err
		}
		if state == schemaLegacy || state == schemaBeforeMemoryEditing {
			if err := upgradeStudio(ctx, u, absolute); err != nil {
				return nil, err
			}
		}
	} else if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return nil, fmt.Errorf("inspect studio database file: %w", statErr)
	}
	query.Set("_txlock", "immediate")
	query.Add("_pragma", "synchronous(NORMAL)")
	u.RawQuery = query.Encode()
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

type schemaState int

const (
	schemaEmpty schemaState = iota
	schemaCurrent
	schemaLegacy
	schemaBeforeMemoryEditing
)

func inspectExistingFile(ctx context.Context, uri url.URL) (_ schemaState, err error) {
	query := uri.Query()
	query.Set("mode", "ro")
	uri.RawQuery = query.Encode()
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return 0, err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	objects, err := schemaObjects(ctx, db)
	if err != nil {
		return 0, fmt.Errorf("inspect existing studio database: %w", err)
	}
	return identifySchema(ctx, objects)
}

func identifySchema(ctx context.Context, objects map[string]string) (schemaState, error) {
	if len(objects) == 0 {
		return schemaEmpty, nil
	}
	if err := validateSchema(ctx, objects); err == nil {
		return schemaCurrent, nil
	} else if !errors.Is(err, ErrIncompatibleSchema) {
		return 0, err
	}
	matches, err := matchesSchema(ctx, objects, preMemoryEditingSchema)
	if err != nil {
		return 0, err
	}
	if matches {
		return schemaBeforeMemoryEditing, nil
	}
	matches, err = matchesLegacyStudioSchema(ctx, objects)
	if err != nil {
		return 0, err
	}
	if matches {
		return schemaLegacy, nil
	}
	return 0, ErrIncompatibleSchema
}

func initialize(ctx context.Context, db *sql.DB) error {
	if err := checkIntegrity(ctx, db); err != nil {
		return err
	}
	objects, err := schemaObjects(ctx, db)
	if err != nil {
		return fmt.Errorf("inspect studio schema: %w", err)
	}
	if len(objects) > 0 {
		if err := validateSchema(ctx, objects); err != nil {
			return err
		}
	}
	var journal string
	if err := db.QueryRowContext(ctx, "PRAGMA journal_mode = WAL").Scan(&journal); err != nil {
		return fmt.Errorf("enable studio WAL: %w", err)
	}
	if journal != "wal" {
		return fmt.Errorf("studio WAL mode unavailable: %s", journal)
	}
	if len(objects) == 0 {
		return applySchema(ctx, db, schema)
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
	if err = createTables(ctx, tx, ddl); err != nil {
		return err
	}
	if err = setSchemaVersion(ctx, tx); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("commit studio schema: %w", err)
	}
	return nil
}

func createTables(ctx context.Context, tx *sql.Tx, ddl string) error {
	ddl = strings.ReplaceAll(ddl, "PRAGMA journal_mode = WAL;", "")
	if _, err := tx.ExecContext(ctx, ddl); err != nil {
		return fmt.Errorf("create studio schema: %w", err)
	}
	return nil
}

// Pools separates serialized immediate write transactions from concurrent WAL snapshots.
type Pools struct {
	WriterDB *sql.DB
	ReaderDB *sql.DB
}

func OpenPools(ctx context.Context, path string) (*Pools, error) {
	writer, err := Open(ctx, path)
	if err != nil {
		return nil, err
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, errors.Join(err, writer.Close())
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(absolute)}
	query := u.Query()
	query.Set("mode", "ro")
	query.Add("_pragma", "foreign_keys(1)")
	query.Add("_pragma", "busy_timeout(5000)")
	u.RawQuery = query.Encode()
	reader, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, errors.Join(err, writer.Close())
	}
	reader.SetMaxOpenConns(8)
	if err = reader.PingContext(ctx); err != nil {
		return nil, errors.Join(err, reader.Close(), writer.Close())
	}
	return &Pools{WriterDB: writer, ReaderDB: reader}, nil
}

func (p *Pools) Close() error { return errors.Join(p.ReaderDB.Close(), p.WriterDB.Close()) }
