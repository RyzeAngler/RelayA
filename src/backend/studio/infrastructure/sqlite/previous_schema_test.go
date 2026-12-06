package sqlite

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenPreservesPreviousWorkspaceAndPendingWAL(t *testing.T) {
	previous := strings.Replace(schema, "    content_markdown TEXT", "    no_file_edit_requested INTEGER NOT NULL DEFAULT 0,\n    content_markdown TEXT", 1)
	source := filepath.Join(t.TempDir(), "studio.db")
	db, err := sql.Open("sqlite", source)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(t.Context(), previous); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), `PRAGMA wal_checkpoint(TRUNCATE);
INSERT INTO projects(id,name,root_path,created_at,updated_at) VALUES('p','Original','/project','now','now');
INSERT INTO rooms(id,project_id,title,created_at,updated_at) VALUES('r','p','Room','now','now');
INSERT INTO room_messages(id,room_id,seq,sender_kind,no_file_edit_requested,content_markdown,created_at) VALUES('m','r',1,'user',1,'previous message','now');`); err != nil {
		t.Fatal(err)
	}
	// A previous process can exit after committing records to its WAL. Keep
	// every writer idle while copying the main file and the committed WAL.
	target := filepath.Join(t.TempDir(), "studio.db")
	files := map[string][]byte{}
	for _, suffix := range []string{"", "-wal"} {
		data, err := os.ReadFile(source + suffix)
		if err != nil || len(data) == 0 {
			t.Fatalf("read fixture %q: %v", suffix, err)
		}
		files[suffix] = data
		if err := os.WriteFile(target+suffix, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	opened, err := Open(t.Context(), target)
	if !errors.Is(err, ErrIncompatibleSchema) || opened != nil {
		t.Fatalf("previous schema open = %v, %v", opened, err)
	}
	for suffix, before := range files {
		after, err := os.ReadFile(target + suffix)
		if err != nil || !bytes.Equal(before, after) {
			t.Fatalf("previous database %q changed on rejection: %v", suffix, err)
		}
	}
	raw, err := sql.Open("sqlite", target)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	var body string
	var flag bool
	err = raw.QueryRowContext(t.Context(), "SELECT content_markdown,no_file_edit_requested FROM room_messages WHERE id='m'").Scan(&body, &flag)
	if err != nil || !flag || body != "previous message" {
		t.Fatalf("original record = %q, %t, %v", body, flag, err)
	}
}
