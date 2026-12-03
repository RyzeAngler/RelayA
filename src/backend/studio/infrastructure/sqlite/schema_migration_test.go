package sqlite

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateRoomAgentsPreservesSessionsAndCheckpoints(t *testing.T) {
	path := filepath.Join(t.TempDir(), "studio.db")
	// Reconstruct the actual predecessor without execution plans or session fields.
	workspaceSchema, _, _ := strings.Cut(schema, "CREATE TABLE studio_execution_plans")
	workspaceSchema = strings.Replace(workspaceSchema, tableDDL("rooms"), strings.Split(tableDDL("rooms"), ",\n    active_session_id")[0]+"\n)", 1)
	previous := strings.NewReplacer(
		"    protocol_session_id TEXT NOT NULL DEFAULT '',\n", "",
		"    reply_to_message_id TEXT NOT NULL DEFAULT '',\n", "",
		"    request_digest TEXT NOT NULL DEFAULT '',\n", "",
		"'queued','streaming'", "'streaming'",
		"status NOT IN ('queued','streaming')", "status!='streaming'",
		"    reasoning_effort TEXT NOT NULL DEFAULT '',\n", "",
		"    fast_mode INTEGER NOT NULL DEFAULT 0 CHECK (fast_mode IN (0, 1)),\n", "",
		"    display_order INTEGER NOT NULL DEFAULT 0 CHECK (display_order >= 0),\n", "",
		",\n    "+gitRepoColumn, "",
		", 'tui_attached'", "",
	).Replace(workspaceSchema)
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(previous + `
INSERT INTO projects(id,name,root_path,git_branch,created_at,updated_at) VALUES('project','Project','/project','main','now','now'),('local','Local','/local','','now','now');
INSERT INTO rooms(id,project_id,title,created_at,updated_at) VALUES('room','project','Room','now','now');
INSERT INTO room_agents(id,room_id,agent_type,display_name,provider_session_id,active_checkpoint_id,updated_at)
VALUES('beta','room','codex','Beta','session-beta','checkpoint','now'),('alpha','room','codex','Alpha','session-alpha',NULL,'now');
INSERT INTO agent_rollover_checkpoints(id,room_agent_id,previous_session_id,covered_through_seq,summary_markdown,created_at)
VALUES('checkpoint','beta','previous',8,'original summary','now');
INSERT INTO room_messages(id,room_id,seq,sender_kind,content_markdown,created_at) VALUES('history','room',1,'user','existing conversation','now');`); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	var activeSession string
	if err := db.QueryRow("SELECT active_session_id FROM rooms WHERE id='room'").Scan(&activeSession); err != nil || !strings.HasPrefix(activeSession, "sess_") {
		t.Fatalf("migrated room session = %q, err=%v", activeSession, err)
	}
	var body, reply, digest string
	if err := db.QueryRow("SELECT content_markdown,reply_to_message_id,request_digest FROM room_messages WHERE id='history'").Scan(&body, &reply, &digest); err != nil || body != "existing conversation" || reply != "" || digest != "" {
		t.Fatalf("migrated history: %q %q %q %v", body, reply, digest, err)
	}
	var session, summary, effort string
	var order, fast int
	err = db.QueryRow(`SELECT provider_session_id, summary_markdown, reasoning_effort, display_order, fast_mode
FROM room_agents JOIN agent_rollover_checkpoints ON active_checkpoint_id=agent_rollover_checkpoints.id WHERE room_agents.id='beta'`).Scan(&session, &summary, &effort, &order, &fast)
	if err != nil || session != "session-beta" || summary != "original summary" || effort != "" || order != 1 || fast != 0 {
		t.Fatalf("migrated session=%q summary=%q effort=%q order=%d fast=%d err=%v", session, summary, effort, order, fast, err)
	}
	if _, err := db.Exec(`UPDATE room_agents SET turn_status='tui_attached' WHERE id='beta'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE agent_rollover_checkpoints SET room_agent_id='missing'`); err == nil {
		t.Fatal("foreign keys were not restored")
	}
	for id, want := range map[string]bool{"project": true, "local": false} {
		var actual bool
		if err := db.QueryRow(`SELECT is_git_repo FROM projects WHERE id=?`, id).Scan(&actual); err != nil || actual != want {
			t.Fatalf("migrated project %s: is_git_repo=%v, want %v, err=%v", id, actual, want, err)
		}
	}
}
