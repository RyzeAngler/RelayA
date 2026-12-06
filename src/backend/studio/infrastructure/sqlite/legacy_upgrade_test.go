package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

const (
	oldSessionID  = "sess_2f761aa3-a3eb-4bbb-a054-2ecd3a0e3a51"
	keptSessionID = "24463a72-9412-4521-a0eb-61b239034b35"
)

func TestOpenUpgradesLegacyStudioAndArchivesCommittedWAL(t *testing.T) {
	t.Parallel()
	path := stageOldStudio(t, compactOldStudioDDL(t), "")
	db, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	var converted string
	if err := db.QueryRowContext(t.Context(), "SELECT active_session_id FROM rooms WHERE id='room'").Scan(&converted); err != nil {
		t.Fatal(err)
	}
	if id, err := uuid.Parse(converted); err != nil || id.String() != converted || converted == keptSessionID {
		t.Fatalf("new session id = %q, want a distinct canonical UUID", converted)
	}
	assertStudioValue(t, db, "SELECT active_session_id FROM rooms WHERE id='second'", keptSessionID)
	assertStudioValue(t, db, "SELECT title||'/'||session_start_seq||'/'||next_seq FROM rooms WHERE id='room' AND project_id='project'", "Studio chat/1/5")
	assertStudioValue(t, db, "SELECT name FROM projects WHERE id='project'", "Test project")
	assertStudioValue(t, db, "SELECT group_concat(id, ',' ORDER BY seq) FROM room_messages WHERE room_id='room'", "before,request,reply,partial")
	assertStudioValue(t, db, "SELECT content_markdown||'/'||reply_to_message_id||'/'||created_at FROM room_messages WHERE id='reply'", "Completed answer/request/2026-12-01T11:10:09Z")
	assertStudioValue(t, db, "SELECT status||'/'||content_markdown FROM room_messages WHERE id='partial'", "failed/Partial output")
	assertStudioValue(t, db, "SELECT provider_session_id||'/'||protocol_session_id||'/'||last_synced_seq||'/'||active_pid FROM room_agents WHERE id='agent'", "native-thread/protocol-thread/3/0")
	assertStudioValue(t, db, "SELECT group_concat(directory, ',' ORDER BY directory) FROM studio_member_directories WHERE room_id='room' AND member_id IN ('agent','peer')", "codex,codex-2")
	assertStudioValue(t, db, "SELECT output_tokens FROM usage_records WHERE id='usage' AND room_agent_id='agent' AND message_id='reply'", 37)
	assertStudioValue(t, db, "SELECT count(*) FROM pragma_foreign_key_check", 0)
	assertStudioValue(t, db, "SELECT (SELECT count(*) FROM runs)+(SELECT count(*) FROM turns)+(SELECT count(*) FROM turn_edges)", 0)
	assertStudioValue(t, db, "SELECT count(*) FROM sqlite_master WHERE name IN ('studio_execution_plans','studio_plan_nodes')", 0)

	backupPath := onlyUpgradeBackup(t, path)
	if runtime.GOOS != "windows" {
		for _, path := range []string{filepath.Dir(backupPath), backupPath} {
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm()&0o077 != 0 {
				t.Errorf("backup %s is accessible outside the owner: %s", path, info.Mode())
			}
		}
	}
	backup := readOnlyStudio(t, backupPath)
	assertStudioValue(t, backup, "PRAGMA integrity_check", "ok")
	assertStudioValue(t, backup, "SELECT active_session_id FROM rooms WHERE id='room'", oldSessionID)
	assertStudioValue(t, backup, "SELECT status||'/'||revision FROM studio_execution_plans WHERE id='old-plan'", "paused/3")
	assertStudioValue(t, backup, "SELECT status||'/'||round||'/'||mode FROM studio_plan_nodes WHERE plan_id='old-plan' AND node_id='old-node'", "ready/2/read_only")
	assertStudioValue(t, backup, "SELECT status||'/'||content_markdown FROM room_messages WHERE id='partial'", "streaming/Partial output")
	assertStudioValue(t, backup, "SELECT no_file_edit_requested FROM room_messages WHERE id='request'", 1)
	assertStudioValue(t, backup, "SELECT output_tokens FROM usage_records WHERE id='usage'", 37)

	data, err := os.ReadFile(filepath.Join(filepath.Dir(backupPath), "session-mapping.json"))
	if err != nil {
		t.Fatal(err)
	}
	var mapping []struct {
		RoomID   string `json:"room_id"`
		Previous string `json:"previous"`
		Current  string `json:"current"`
	}
	if err := json.Unmarshal(data, &mapping); err != nil {
		t.Fatal(err)
	}
	if len(mapping) != 1 || mapping[0].RoomID != "room" || mapping[0].Previous != oldSessionID || mapping[0].Current != converted {
		t.Fatalf("unexpected session mapping: %+v", mapping)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reopened.Close() })
	assertStudioValue(t, reopened, "SELECT active_session_id FROM rooms WHERE id='room'", converted)
	assertStudioValue(t, reopened, "SELECT count(*) FROM room_messages", 4)
	if again := onlyUpgradeBackup(t, path); again != backupPath {
		t.Fatalf("reopening changed the backup: %s -> %s", backupPath, again)
	}
}

func TestOpenRetainsLegacyStudioOnUnconvertibleCheckpoint(t *testing.T) {
	t.Parallel()
	path := stageOldStudio(t, legacyStudioSchema, `
INSERT INTO agent_rollover_checkpoints(id,room_agent_id,previous_session_id,covered_through_seq,summary_markdown,created_at)
VALUES ('checkpoint','agent','prior-session',1,'Earlier handoff','2026-12-01T11:10:09Z');
UPDATE room_agents SET active_checkpoint_id='checkpoint' WHERE id='agent';`)
	db, err := Open(t.Context(), path)
	if db != nil || err == nil {
		t.Fatalf("upgrading an inline checkpoint returned %v, %v", db, err)
	}
	for _, copy := range []string{path, onlyUpgradeBackup(t, path)} {
		old := readOnlyStudio(t, copy)
		assertStudioValue(t, old, "SELECT summary_markdown FROM agent_rollover_checkpoints WHERE id='checkpoint'", "Earlier handoff")
		assertStudioValue(t, old, "SELECT active_session_id FROM rooms WHERE id='room'", oldSessionID)
		assertStudioValue(t, old, "SELECT status FROM studio_execution_plans WHERE id='old-plan'", "paused")
		assertStudioValue(t, old, "SELECT status FROM room_messages WHERE id='partial'", "streaming")
		assertStudioValue(t, old, "SELECT count(*) FROM sqlite_master WHERE name='turns'", 0)
	}
}

func TestOpenRetriesLegacyStudioAfterWriterReleasesLock(t *testing.T) {
	t.Parallel()
	path := stageOldStudio(t, legacyStudioSchema, "")
	writer, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	tx, err := writer.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(t.Context(), "UPDATE rooms SET title='uncommitted' WHERE id='room'"); err != nil {
		t.Fatal(err)
	}
	// While the old process owns the writer lock, an upgrader cannot finalize a backup or a new schema.
	ctx, cancel := context.WithTimeout(t.Context(), 350*time.Millisecond)
	defer cancel()
	upgraded, err := Open(ctx, path)
	if upgraded != nil || err == nil {
		t.Fatalf("upgrade during external write: %v, %v", upgraded, err)
	}
	if archives, err := filepath.Glob(filepath.Join(filepath.Dir(path), "studio-upgrade-*")); err != nil || len(archives) != 0 {
		t.Fatalf("locked database created upgrade artifacts: %v (%v)", archives, err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	retried, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { retried.Close() })
	assertStudioValue(t, retried, "SELECT title FROM rooms WHERE id='room'", "Studio chat")
	assertStudioValue(t, readOnlyStudio(t, onlyUpgradeBackup(t, path)), "SELECT count(*) FROM studio_plan_nodes", 1)
}

func TestOpenRejectsAlteredLegacyStudioConstraint(t *testing.T) {
	t.Parallel()
	changed := strings.Replace(legacyStudioSchema, "'read_only','write_shared'", "'read_only','write_shared','extra'", 1)
	if changed == legacyStudioSchema {
		t.Fatal("expected old mode constraint")
	}
	path := stageOldStudio(t, changed, "")
	db, err := Open(t.Context(), path)
	if db != nil || !errors.Is(err, ErrIncompatibleSchema) {
		t.Fatalf("upgrading an unrecognized legacy schema returned %v, %v", db, err)
	}
	old := readOnlyStudio(t, path)
	assertStudioValue(t, old, "SELECT status FROM studio_plan_nodes WHERE node_id='old-node'", "ready")
}

func compactOldStudioDDL(t *testing.T) string {
	t.Helper()
	// The old in-place initializer could create these tables with single-line DDL.
	stmts := strings.Split(legacyStudioSchema, ";")
	for i, s := range stmts {
		if strings.HasPrefix(strings.TrimSpace(s), "CREATE TABLE studio_execution_plans") || strings.HasPrefix(strings.TrimSpace(s), "CREATE TABLE studio_plan_nodes") {
			stmts[i] = "\n" + strings.Join(strings.Fields(s), " ")
		}
	}
	return strings.Join(stmts, ";")
}

func stageOldStudio(t *testing.T, ddl, extraSQL string) string {
	t.Helper()
	source := filepath.Join(t.TempDir(), "source.db")
	db, err := sql.Open("sqlite", source)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(t.Context(), ddl); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), "PRAGMA wal_checkpoint(TRUNCATE); PRAGMA wal_autocheckpoint=0"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), `
BEGIN;
INSERT INTO projects(id,name,root_path,created_at,updated_at) VALUES ('project','Test project',:root,'2026-12-01T11:10:09Z','2026-12-01T11:10:09Z');
INSERT INTO rooms(id,project_id,title,next_seq,session_start_seq,active_session_id,created_at,updated_at) VALUES
 ('room','project','Studio chat',5,1,:old,'2026-12-01T11:10:09Z','2026-12-01T11:10:09Z'),
 ('second','project','Second room',1,0,:kept,'2026-12-01T11:10:09Z','2026-12-01T11:10:09Z');
INSERT INTO room_agents(id,room_id,agent_type,display_name,display_order,provider_session_id,protocol_session_id,last_synced_seq,turn_status,active_pid,updated_at) VALUES
 ('agent','room','codex','Alice',0,'native-thread','protocol-thread',3,'running',49999,'2026-12-01T11:10:09Z'),
 ('peer','room','codex','Bob',1,'','',0,'idle',0,'2026-12-01T11:10:09Z');
INSERT INTO room_messages(id,room_id,seq,sender_kind,sender_agent_id,no_file_edit_requested,content_markdown,status,reply_to_message_id,created_at) VALUES
 ('before','room',1,'user',NULL,0,'Earlier chat','completed','','2026-12-01T11:10:09Z'),
 ('request','room',2,'user',NULL,1,'Request','completed','','2026-12-01T11:10:09Z'),
 ('reply','room',3,'agent','agent',0,'Completed answer','completed','request','2026-12-01T11:10:09Z'),
 ('partial','room',4,'agent','peer',0,'Partial output','streaming','request','2026-12-01T11:10:09Z');
INSERT INTO studio_execution_plans(id,session_id,plan_seq,room_id,source_msg_id,client_submission_id,created_by_host,auto_confirm,status,revision,created_at,updated_at)
 VALUES ('old-plan',:old,1,'room','request','submission',0,0,'paused',3,'2026-12-01T11:10:09Z','2026-12-01T11:10:09Z');
INSERT INTO studio_plan_nodes(plan_id,node_id,seq,title,agent_id,role,mode,task,depends_on_json,input_files_json,output_file,loop_policy_json,status,round)
 VALUES ('old-plan','old-node',1,'Pending step','peer','verifier','read_only','Verify','[]','[]','review.md','{}','ready',2);
INSERT INTO usage_records(id,execution_id,project_id,room_id,room_agent_id,message_id,provider,model,data_source,usage_granularity,output_tokens,created_at)
 VALUES ('usage','execution','project','room','agent','reply','codex','model','cli_stream','turn_aggregate',37,'2026-12-01T11:10:09Z');
`+extraSQL+"\nCOMMIT;", sql.Named("root", t.TempDir()), sql.Named("old", oldSessionID), sql.Named("kept", keptSessionID)); err != nil {
		t.Fatal(err)
	}

	target := filepath.Join(t.TempDir(), "studio.db")
	// Copy before closing the last writer so committed fixture records remain exclusively in the WAL.
	for _, suffix := range []string{"", "-wal"} {
		data, err := os.ReadFile(source + suffix)
		if err != nil || len(data) == 0 {
			t.Fatalf("opening source database component %q: %v", suffix, err)
		}
		if err := os.WriteFile(target+suffix, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return target
}

func onlyUpgradeBackup(t *testing.T, path string) string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(filepath.Dir(path), "studio-upgrade-*", "studio-before-upgrade.db"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("expected one complete backup, got %v (%v)", matches, err)
	}
	return matches[0]
}

func readOnlyStudio(t *testing.T, path string) *sql.DB {
	t.Helper()
	uri := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func assertStudioValue[T comparable](t *testing.T, db *sql.DB, query string, want T) {
	t.Helper()
	var got T
	if err := db.QueryRowContext(t.Context(), query).Scan(&got); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	if got != want {
		t.Errorf("%s returned %v, want %v", query, got, want)
	}
}
