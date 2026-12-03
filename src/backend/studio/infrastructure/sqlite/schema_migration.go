package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"strings"
)

const roomAgentTable = "table:room_agents"
const projectTable = "table:projects"
const gitRepoColumn = "is_git_repo INTEGER NOT NULL DEFAULT 0"

func ensureSchema(ctx context.Context, db *sql.DB, actual map[string]string) error {
	expected, err := referenceSchema(ctx)
	if err != nil {
		return err
	}
	if maps.Equal(actual, expected) {
		return nil
	}
	previous := maps.Clone(expected)
	needsPlans := actual["table:rooms"] != expected["table:rooms"]
	if needsPlans {
		prefix, _, found := strings.Cut(previous["table:rooms"], ", active_session_id TEXT")
		if !found {
			return errors.New("invalid reference room schema")
		}
		previous["table:rooms"] = prefix + " )"
		previous[roomAgentTable] = strings.Replace(previous[roomAgentTable], "protocol_session_id TEXT NOT NULL DEFAULT '', ", "", 1)
		for _, key := range planSchemaObjects {
			delete(previous, key)
		}
	}
	const messagesTable = "table:room_messages"
	const committedIndex = "index:idx_room_messages_committed"
	needsMessages := actual[messagesTable] != expected[messagesTable]
	if needsMessages {
		previous[messagesTable] = strings.NewReplacer("'queued','streaming'", "'streaming'", "reply_to_message_id TEXT NOT NULL DEFAULT '', request_digest TEXT NOT NULL DEFAULT '', ", "").Replace(expected[messagesTable])
		previous[committedIndex] = strings.Replace(expected[committedIndex], "status NOT IN ('queued','streaming')", "status!='streaming'", 1)
	}
	previous[projectTable] = strings.Replace(expected[projectTable], ", "+gitRepoColumn, "", 1)
	needsProjects := actual[projectTable] == previous[projectTable]
	if !needsProjects {
		previous[projectTable] = expected[projectTable]
	}
	if maps.Equal(actual, previous) {
		return migrateWorkspace(ctx, db, expected, needsProjects, false, needsMessages, needsPlans)
	}
	previous[roomAgentTable] = strings.NewReplacer(
		"reasoning_effort TEXT NOT NULL DEFAULT '', ", "",
		"fast_mode INTEGER NOT NULL DEFAULT 0 CHECK (fast_mode IN (0, 1)), ", "",
		"display_order INTEGER NOT NULL DEFAULT 0 CHECK (display_order >= 0), ", "",
		", 'tui_attached'", "",
	).Replace(previous[roomAgentTable])
	if !maps.Equal(actual, previous) {
		return fmt.Errorf("%w: existing schema differs from current and supported predecessor", ErrIncompatibleSchema)
	}
	return migrateWorkspace(ctx, db, expected, needsProjects, true, needsMessages, needsPlans)
}

func migrateWorkspace(ctx context.Context, db *sql.DB, expected map[string]string, projects, agents, messages, plans bool) (err error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() {
		_, restoreErr := conn.ExecContext(context.WithoutCancel(ctx), "PRAGMA legacy_alter_table=OFF; PRAGMA foreign_keys=ON")
		err = errors.Join(err, restoreErr, conn.Close())
	}()
	if _, err = conn.ExecContext(ctx, "PRAGMA foreign_keys=OFF; PRAGMA legacy_alter_table=ON"); err != nil {
		return fmt.Errorf("prepare Studio schema migration: %w", err)
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if rollbackErr := tx.Rollback(); !errors.Is(rollbackErr, sql.ErrTxDone) {
			err = errors.Join(err, rollbackErr)
		}
	}()
	if projects {
		if _, err = tx.ExecContext(ctx, "ALTER TABLE projects ADD COLUMN "+gitRepoColumn+"; UPDATE projects SET is_git_repo=1 WHERE git_branch<>''"); err != nil {
			return fmt.Errorf("migrate Studio projects: %w", err)
		}
	}
	if agents || plans {
		if err = rebuildRoomAgents(ctx, tx, expected, agents); err != nil {
			return fmt.Errorf("migrate Studio room agents: %w", err)
		}
	}
	if messages {
		const columns = "id,room_id,seq,sender_kind,sender_agent_id,no_file_edit_requested,content_markdown,trace_steps_json,touched_files_json,conflict_alert_json,git_diff_stat,status,created_at"
		statements := []string{"DROP INDEX idx_room_messages_committed", "ALTER TABLE room_messages RENAME TO previous_room_messages",
			tableDDL("room_messages"), "INSERT INTO room_messages (" + columns + ") SELECT " + columns + " FROM previous_room_messages",
			"DROP TABLE previous_room_messages", expected["index:idx_room_messages_committed"]}
		for _, statement := range statements {
			if _, err = tx.ExecContext(ctx, statement); err != nil {
				return fmt.Errorf("migrate room messages: %w", err)
			}
		}
	}
	if plans {
		if err = migratePlans(ctx, tx, expected); err != nil {
			return fmt.Errorf("migrate Studio execution plans: %w", err)
		}
	}
	if err = validateMigratedSchema(ctx, tx, expected); err != nil {
		return err
	}
	return tx.Commit()
}

func rebuildRoomAgents(ctx context.Context, tx *sql.Tx, expected map[string]string, legacySettings bool) error {
	const existingColumns = `id,room_id,agent_type,display_name,model_name,provider_session_id,native_storage_hint,
active_checkpoint_id,last_synced_seq,last_cumulative_input_tokens,last_cumulative_output_tokens,turn_status,active_pid,
context_limit_tokens,last_context_tokens,context_occupancy_status,last_error,updated_at`
	columns, sourceColumns := existingColumns+",reasoning_effort,fast_mode,display_order", existingColumns+",reasoning_effort,fast_mode,display_order"
	if legacySettings {
		columns = existingColumns + ",display_order"
		sourceColumns = existingColumns + ",row_number() OVER (PARTITION BY room_id ORDER BY id)-1"
	}
	index := expected["index:idx_room_agents_room"]
	ddl := []string{
		"DROP INDEX idx_room_agents_room",
		"ALTER TABLE room_agents RENAME TO room_agents_v2",
		tableDDL("room_agents"),
		"INSERT INTO room_agents (" + columns + ") SELECT " + sourceColumns + " FROM room_agents_v2",
		"DROP TABLE room_agents_v2",
		index,
	}
	for _, statement := range ddl {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

func validateMigratedSchema(ctx context.Context, tx *sql.Tx, expected map[string]string) error {
	actual, err := schemaObjects(ctx, tx)
	if err != nil {
		return err
	}
	if !maps.Equal(actual, expected) {
		return fmt.Errorf("%w: migrated schema differs", ErrIncompatibleSchema)
	}
	var violations int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM pragma_foreign_key_check").Scan(&violations); err != nil {
		return err
	}
	if violations != 0 {
		return fmt.Errorf("foreign key violations after migration: %d", violations)
	}
	return nil
}

func tableDDL(name string) string {
	prefix := "CREATE TABLE " + name + " ("
	_, remainder, _ := strings.Cut(schema, prefix)
	definition, _, _ := strings.Cut(remainder, "\n);")
	return prefix + definition + "\n)"
}

var planSchemaObjects = []string{"table:studio_execution_plans", "table:studio_plan_nodes", "index:idx_studio_plan_nodes_state", "index:idx_studio_plan_artifact", "index:idx_rooms_active_session"}

func migratePlans(ctx context.Context, tx *sql.Tx, expected map[string]string) error {
	const roomColumns = "id,project_id,title,max_handoff_hops,next_seq,created_at,updated_at"
	statements := []string{
		"DROP INDEX idx_rooms_project_updated",
		"ALTER TABLE rooms RENAME TO previous_rooms",
		tableDDL("rooms"),
		"INSERT INTO rooms (" + roomColumns + ",active_session_id) SELECT " + roomColumns + ",'sess_' || lower(hex(randomblob(16))) FROM previous_rooms",
		"DROP TABLE previous_rooms",
		expected["index:idx_rooms_project_updated"],
	}
	for _, object := range planSchemaObjects {
		statements = append(statements, expected[object])
	}
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}
