package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"runtime"

	driver "modernc.org/sqlite"
)

func upgradeLegacyStudio(ctx context.Context, source url.URL, path string) (err error) {
	// This pool lives only for the upgrade. Closing it also detaches the
	// read-only backup before the normal Studio writer is opened.
	writer := source
	options := writer.Query()
	options.Set("mode", "rw")
	options.Set("_txlock", "immediate")
	options.Add("_pragma", "synchronous(FULL)")
	writer.RawQuery = options.Encode()
	db, err := sql.Open("sqlite", writer.String())
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("lock studio database for upgrade: %w", err)
	}
	defer func() {
		if rollback := tx.Rollback(); rollback != nil && !errors.Is(rollback, sql.ErrTxDone) {
			err = errors.Join(err, rollback)
		}
	}()

	// The read-only preflight and the writer lock are separate operations.
	// Recheck here in case another opener already completed the upgrade.
	objects, err := schemaObjects(ctx, tx)
	if err != nil {
		return err
	}
	state, err := identifySchema(ctx, objects)
	if err != nil {
		return err
	}
	if state == schemaCurrent {
		return nil
	}
	if state != schemaLegacy {
		return ErrIncompatibleSchema
	}

	archive, err := createLegacyBackup(ctx, source, filepath.Dir(path))
	if err != nil {
		return fmt.Errorf("back up studio database before upgrade: %w", err)
	}
	defer func() {
		if err != nil {
			err = fmt.Errorf("upgrade studio database from release 9364bde (backup %s): %w", archive, err)
		}
	}()
	if _, err = tx.ExecContext(ctx, "ATTACH DATABASE ? AS legacy", immutableBackupURI(archive)); err != nil {
		return err
	}
	// The supported release has twelve tables. Remove children first while
	// foreign key enforcement stays enabled throughout the transaction.
	if _, err = tx.ExecContext(ctx, `
		DROP TABLE main.studio_plan_nodes;
		DROP TABLE main.studio_execution_plans;
		DROP TABLE main.agent_rollover_checkpoints;
		DROP TABLE main.room_messages;
		DROP TABLE main.room_agents;
		DROP TABLE main.rooms;
		DROP TABLE main.project_consensus_items;
		DROP TABLE main.projects;
		DROP TABLE main.background_services;
		DROP TABLE main.usage_capability_events;
		DROP TABLE main.usage_records;
		DROP TABLE main.quota_snapshots;`); err != nil {
		return err
	}
	if err = createTables(ctx, tx, schema); err != nil {
		return err
	}
	mapping, err := copyLegacyStudioData(ctx, tx)
	if err != nil {
		return err
	}
	objects, err = schemaObjects(ctx, tx)
	if err != nil {
		return err
	}
	if err = validateSchema(ctx, objects); err != nil {
		return err
	}
	if err = verifyUpgradeData(ctx, tx); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "PRAGMA main.user_version = 1"); err != nil {
		return err
	}
	var rooms, messages int
	if err = tx.QueryRowContext(ctx, "SELECT (SELECT count(*) FROM main.rooms), (SELECT count(*) FROM main.room_messages)").Scan(&rooms, &messages); err != nil {
		return err
	}
	if err = writeSessionMapping(filepath.Dir(archive), mapping); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	slog.InfoContext(ctx, "upgraded Studio database", "source_release", "9364bde", "version", 1,
		"backup", archive, "rooms", rooms, "messages", messages)
	return nil
}

func immutableBackupURI(path string) string {
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: "mode=ro&immutable=1"}
	return u.String()
}

// BEGIN IMMEDIATE on the source remains held by the caller. A separate read
// connection takes a consistent SQLite snapshot including all committed WAL
// frames. No live database file or sidecar is moved.
func createLegacyBackup(ctx context.Context, source url.URL, parent string) (_ string, err error) {
	dir, err := os.MkdirTemp(parent, "studio-upgrade-")
	if err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.RemoveAll(dir))
		}
	}()
	const name = "studio-before-upgrade.db"
	if err := publishArchiveFile(dir, name, func(file *os.File) error {
		if err := snapshotDatabase(ctx, source, file.Name()); err != nil {
			return err
		}
		return verifyBackup(ctx, file.Name())
	}); err != nil {
		return "", err
	}
	if err := syncUpgradeDirectory(parent); err != nil {
		return "", err
	}
	return filepath.Join(dir, name), nil
}

func snapshotDatabase(ctx context.Context, source url.URL, target string) (err error) {
	options := source.Query()
	options.Set("mode", "ro")
	source.RawQuery = options.Encode()
	db, err := sql.Open("sqlite", source.String())
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, conn.Close()) }()
	return conn.Raw(func(raw any) (err error) {
		backuper, ok := raw.(interface {
			NewBackup(string) (*driver.Backup, error)
		})
		if !ok {
			return errors.New("studio SQLite driver does not support online backups")
		}
		dest := url.URL{Scheme: "file", Path: filepath.ToSlash(target), RawQuery: "mode=rw"}
		backup, err := backuper.NewBackup(dest.String())
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, backup.Finish()) }()
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			more, err := backup.Step(128)
			if !more || err != nil {
				return err
			}
		}
	})
}

func verifyBackup(ctx context.Context, path string) (err error) {
	db, err := sql.Open("sqlite", immutableBackupURI(path))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	return verifyUpgradeData(ctx, db)
}

func verifyUpgradeData(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) error {
	var diagnostic string
	if err := db.QueryRowContext(ctx, "PRAGMA main.integrity_check").Scan(&diagnostic); err != nil {
		return err
	}
	if diagnostic != "ok" {
		return fmt.Errorf("studio upgrade integrity check: %s", diagnostic)
	}
	var table, referenced string
	var row sql.NullInt64
	var key int
	err := db.QueryRowContext(ctx, "PRAGMA main.foreign_key_check").Scan(&table, &row, &referenced, &key)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("studio upgrade foreign key check: table %s references %s (constraint %d)", table, referenced, key)
}

func writeSessionMapping(dir string, mapping []legacySessionMapping) error {
	if mapping == nil {
		mapping = []legacySessionMapping{}
	}
	return publishArchiveFile(dir, "session-mapping.json", func(file *os.File) error {
		return json.NewEncoder(file).Encode(mapping)
	})
}

// A killed upgrader can leave a private staging file, but only complete,
// flushed archive files receive the filenames advertised for recovery.
func publishArchiveFile(dir, name string, write func(*os.File) error) error {
	file, err := os.CreateTemp(dir, "."+name+"-")
	if err != nil {
		return err
	}
	if err = write(file); err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return errors.Join(err, os.Remove(file.Name()))
	}
	if err = os.Rename(file.Name(), filepath.Join(dir, name)); err != nil {
		return errors.Join(err, os.Remove(file.Name()))
	}
	return syncUpgradeDirectory(dir)
}

func syncUpgradeDirectory(path string) error {
	// Windows does not support FlushFileBuffers on directory handles.
	if runtime.GOOS == "windows" {
		return nil
	}
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}
