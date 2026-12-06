package sqlite

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestOpenUpgradesExistingMemoryIndexesAndPreservesAppendReceipts(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "studio.db")
	previous, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { previous.Close() })
	previous.SetMaxOpenConns(1)
	if _, err := previous.ExecContext(t.Context(), preMemoryEditingSchema); err != nil {
		t.Fatal(err)
	}
	if _, err := previous.ExecContext(t.Context(), `
		PRAGMA wal_checkpoint(TRUNCATE);
		PRAGMA wal_autocheckpoint=0;
		INSERT INTO projects(id,name,root_path,created_at,updated_at)
		VALUES ('p','Project','/project','now','now');
		INSERT INTO rooms(id,project_id,title,active_session_id,created_at,updated_at)
		VALUES ('r','p','Room',:session,'now','now');
		INSERT INTO studio_memory_appends(room_id,session_id,request_id,retry_ids,created_at,agent,file_offset,byte_length,digest,committed)
		VALUES ('r',:session,'saved','["retry"]','now','codex',0,75,'saved-digest',1),
		       ('r',:session,'pending','[]','now','user',75,32,'pending-digest',0);
		INSERT INTO room_messages(id,room_id,seq,sender_kind,sender_agent_id,content_markdown,created_at,live_body_digest)
		VALUES ('prompt','r',1,'user',NULL,'Question','now',''),
		       ('reply','r',2,'agent','codex','','now','body-digest'),
		       ('other-reply','r',3,'agent','codex','','now','');
		INSERT INTO runs(id,room_id,session_id,trigger_msg_id,created_at)
		VALUES ('run','r',:session,'prompt',1);
		INSERT INTO turns(id,run_id,seq,agent_id,message_id,title,task,input_files,output_file,delivery_mode,outputs,status)
		VALUES ('old-chat','run',1,'codex','reply','title','task','[]','','chat','[]','completed'),
		       ('unprovable','run',2,'codex','other-reply','title','task','[]','','chat','[]','completed');`,
		sql.Named("session", keptSessionID)); err != nil {
		t.Fatal(err)
	}

	current, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { current.Close() })
	assertStudioValue(t, current, `SELECT group_concat(request_id||':'||revision||':'||file_offset||':'||byte_length||':'||digest||':'||deleted, ',' ORDER BY file_offset)
		FROM studio_memory_entries`, "saved:1:0:75:saved-digest:0,pending:1:75:32:pending-digest:0")
	assertStudioValue(t, current, "SELECT retry_ids FROM studio_memory_appends WHERE request_id='saved'", `["retry"]`)
	assertStudioValue(t, current, "SELECT committed FROM studio_memory_appends WHERE request_id='pending'", 0)
	assertStudioValue(t, current, "SELECT group_concat(turn_id) FROM studio_legacy_artifact_turns", "old-chat")
	assertStudioValue(t, current, "SELECT count(*) FROM pragma_foreign_key_check", 0)
	assertStudioValue(t, current, "PRAGMA user_version", studioSchemaVersion)

	archive := onlyUpgradeBackup(t, path)
	backup := readOnlyStudio(t, archive)
	assertStudioValue(t, backup, "SELECT count(*) FROM studio_memory_appends", 2)
	assertStudioValue(t, backup, "SELECT count(*) FROM sqlite_master WHERE name='studio_memory_entries'", 0)
	if err := current.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reopened.Close() })
	assertStudioValue(t, reopened, "SELECT count(*) FROM studio_memory_entries", 2)
	if again := onlyUpgradeBackup(t, path); again != archive {
		t.Fatalf("reopening created another backup: %s", again)
	}
}
