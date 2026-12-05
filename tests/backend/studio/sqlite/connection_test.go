package sqlite_test

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	studiosqlite "github.com/suxuan/suxuan/src/backend/studio/infrastructure/sqlite"
)

func TestOpenInitializesStudioSchemaWALAndForeignKeys(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "studio.db")
	db, err := studiosqlite.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeDB(t, db) })
	assertPragma(t, db, "journal_mode", "wal")
	assertPragma(t, db, "foreign_keys", "1")
	var tables int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'`).Scan(&tables); err != nil {
		t.Fatal(err)
	}
	if tables != 15 {
		t.Fatalf("table count = %d, want all 15 approved tables", tables)
	}
	for _, field := range []struct{ table, column string }{
		{"room_messages", "no_file_edit_requested"}, {"runs", "status"},
	} {
		var count int
		err := db.QueryRowContext(ctx, "SELECT count(*) FROM pragma_table_info(?) WHERE name=?", field.table, field.column).Scan(&count)
		if err != nil || count != 0 {
			t.Fatalf("retired field %s.%s: %d, %v", field.table, field.column, count, err)
		}
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO rooms(id,project_id,title,created_at,updated_at) VALUES('r','missing','Room','now','now')`); err == nil {
		t.Fatal("foreign key accepted a room without a project")
	}
	// Force a replacement connection: DSN pragmas must apply beyond startup.
	db.SetMaxIdleConns(0)
	assertPragma(t, db, "foreign_keys", "1")
}

func TestOpenCurrentSchemaPreservesProjectOnRestart(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "studio.db")
	db, err := studiosqlite.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO projects(id,name,root_path,created_at,updated_at) VALUES('p','Project','/project','now','now')`); err != nil {
		closeDB(t, db)
		t.Fatal(err)
	}
	closeDB(t, db)
	db, err = studiosqlite.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer closeDB(t, db)
	var name string
	if err := db.QueryRowContext(ctx, "SELECT name FROM projects WHERE id='p'").Scan(&name); err != nil || name != "Project" {
		t.Fatalf("persisted project = %q, error = %v", name, err)
	}
}

func TestOpenRejectsOldSchemaBeforeChangingDatabase(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "studio.db")
	raw := rawDB(t, path)
	if _, err := raw.Exec(`CREATE TABLE projects(id TEXT PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	closeDB(t, raw)
	before := readFile(t, path)
	db, err := studiosqlite.Open(t.Context(), path)
	if db != nil || !errors.Is(err, studiosqlite.ErrIncompatibleSchema) {
		t.Fatalf("Open = %v, %v; want incompatible schema", db, err)
	}
	if !bytes.Equal(before, readFile(t, path)) {
		t.Fatal("incompatible database was modified")
	}
}

func TestOpenRejectsIncompleteOrWeakenedCurrentSchema(t *testing.T) {
	for _, test := range []struct{ name, mutation string }{
		{"missing index", `DROP INDEX idx_usage_cap_agent`},
		{"missing new query index", `DROP INDEX idx_rooms_project_updated`},
		{"missing column", `ALTER TABLE rooms DROP COLUMN next_seq`},
		{"extra table", `CREATE TABLE legacy_records(id TEXT PRIMARY KEY)`},
		{"extra object resembling a SQLite table", `CREATE TABLE sqliteXrecords(id TEXT PRIMARY KEY)`},
		{"missing constraint", `PRAGMA writable_schema=ON; UPDATE sqlite_master SET sql=replace(sql, 'CHECK (status IN (''queued'',''streaming'',''completed'',''failed'',''cancelled'',''skipped''))', 'CHECK(1)') WHERE name='room_messages'; PRAGMA writable_schema=OFF;`},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "studio.db")
			db, err := studiosqlite.Open(t.Context(), path)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.ExecContext(t.Context(), test.mutation); err != nil {
				t.Fatal(err)
			}
			closeDB(t, db)
			db, err = studiosqlite.Open(t.Context(), path)
			if db != nil || !errors.Is(err, studiosqlite.ErrIncompatibleSchema) {
				t.Fatalf("Open = %v, %v; want incompatible schema", db, err)
			}
		})
	}
}

func TestOpenRejectsCorruptDatabaseAndNonFileStorage(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "studio.db")
	before := []byte("not a SQLite database")
	if err := os.WriteFile(path, before, 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := studiosqlite.Open(t.Context(), path)
	if err == nil || db != nil {
		t.Fatalf("Open corrupt database = %v, %v", db, err)
	}
	if !bytes.Equal(before, readFile(t, path)) {
		t.Fatal("corrupt database was modified")
	}
	for _, value := range []string{"", ":memory:", "file:studio.db?mode=memory"} {
		db, err := studiosqlite.Open(t.Context(), value)
		if err == nil || db != nil {
			t.Fatalf("Open(%q) = %v, %v", value, db, err)
		}
	}
}

func assertPragma(t *testing.T, db *sql.DB, name, expected string) {
	t.Helper()
	var got string
	if err := db.QueryRowContext(context.Background(), "PRAGMA "+name).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != expected {
		t.Fatalf("PRAGMA %s = %q, want %q", name, got, expected)
	}
}

func closeDB(t *testing.T, db *sql.DB) {
	t.Helper()
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

func rawDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestReaderPoolRetainsWALSnapshotDuringImmediateWrite(t *testing.T) {
	p, err := studiosqlite.OpenPools(t.Context(), filepath.Join(t.TempDir(), "studio.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if p.WriterDB.Stats().MaxOpenConnections != 1 || p.ReaderDB.Stats().MaxOpenConnections < 2 {
		t.Fatal("invalid pool sizes")
	}
	assertPragma(t, p.WriterDB, "synchronous", "1")
	w, err := p.WriterDB.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Rollback()
	if _, err = w.Exec(`INSERT INTO projects(id,name,root_path,created_at,updated_at) VALUES('p','project','/p','now','now')`); err != nil {
		t.Fatal(err)
	}
	var count int
	if err = p.ReaderDB.QueryRow("SELECT count(*) FROM projects").Scan(&count); err != nil || count != 0 {
		t.Fatalf("uncommitted read: %d %v", count, err)
	}
	if err = w.Commit(); err != nil {
		t.Fatal(err)
	}
	if err = p.ReaderDB.QueryRow("SELECT count(*) FROM projects").Scan(&count); err != nil || count != 1 {
		t.Fatalf("committed read: %d %v", count, err)
	}
	if _, err = p.ReaderDB.Exec("DELETE FROM projects"); err == nil {
		t.Fatal("reader accepted write")
	}
}
