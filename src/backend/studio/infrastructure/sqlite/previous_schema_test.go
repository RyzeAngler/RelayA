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
	// Restore the two previous DDL columns at their original positions.
	previous := strings.NewReplacer(
		"    content_markdown TEXT", "    no_file_edit_requested INTEGER NOT NULL DEFAULT 0,\n    content_markdown TEXT",
		"    role TEXT NOT NULL,", "    role TEXT NOT NULL,\n    mode TEXT NOT NULL CHECK (mode IN ('read_only','write_shared')),",
	).Replace(schema)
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

func TestFileSessionMigrationPreservesOldMessagesAndReservesMemberFolders(t *testing.T) {
	path := filepath.Join(t.TempDir(), "studio.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.ExecContext(t.Context(), schema+`
	INSERT INTO projects(id,name,root_path,created_at,updated_at) VALUES('p','Project','/project','now','now');
	INSERT INTO rooms(id,project_id,title,active_session_id,created_at,updated_at) VALUES('r','p','Room','sess_fixture','now','now');
	INSERT INTO room_agents(id,room_id,agent_type,display_name,display_order,updated_at) VALUES('a','r','codex','A',0,'now'),('b','r','codex','B',1,'now'),('c','r','antigravity','C',2,'now');
	INSERT INTO room_messages(id,room_id,seq,sender_kind,sender_agent_id,content_markdown,created_at) VALUES('m','r',1,'agent','a','historical response','now');`)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	upgraded, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer upgraded.Close()
	for id, want := range map[string]string{"a": "codex", "b": "codex-2", "c": "agy"} {
		var dir string
		if err = upgraded.QueryRow("SELECT directory FROM studio_member_directories WHERE member_id=?", id).Scan(&dir); err != nil || dir != want {
			t.Fatalf("folder for %s = %q: %v", id, dir, err)
		}
	}
	var session, content string
	if err = upgraded.QueryRow("SELECT active_session_id,content_markdown FROM rooms JOIN room_messages ON rooms.id=room_messages.room_id WHERE room_messages.id='m'").Scan(&session, &content); err != nil || session != "sess_fixture" || content != "historical response" {
		t.Fatalf("lost historical session or message: %v", err)
	}
}
