package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/sessionfiles"
)

func loadReportedFiles(ctx context.Context, tx *sql.Tx, run *chatroom.Run) error {
	rows, err := tx.QueryContext(ctx, `SELECT f.turn_id,f.path,f.error_text FROM studio_reported_files f
		JOIN turns t ON t.id=f.turn_id WHERE t.run_id=? ORDER BY t.seq,f.path`, run.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	index := make(map[string]*chatroom.Turn, len(run.Turns))
	for i := range run.Turns {
		index[run.Turns[i].ID] = &run.Turns[i]
	}
	for rows.Next() {
		var id string
		var item chatroom.ReportedFile
		if err := rows.Scan(&id, &item.Path, &item.Error); err != nil {
			return err
		}
		index[id].ReportedFiles = append(index[id].ReportedFiles, item)
	}
	return rows.Err()
}

// Both the author attribution and the digest originate in the finished Turn.
// Existing receipts/failed validations already determine that Turn's policy.
const historicalSource = `
	FROM studio_legacy_artifact_turns old JOIN turns t ON t.id=old.turn_id JOIN runs g ON t.run_id=g.id
	JOIN rooms r ON r.id=g.room_id AND r.active_session_id=g.session_id
	JOIN room_messages m ON m.id=t.message_id AND m.room_id=r.id AND m.sender_agent_id=t.agent_id
	JOIN studio_member_directories d ON d.room_id=r.id AND d.member_id=t.agent_id
	JOIN projects p ON p.id=r.project_id
	WHERE r.id=? AND g.session_id=? AND m.seq>r.session_start_seq
	AND t.status='completed' AND m.status='completed' AND m.sender_kind='agent'
	AND m.live_body_digest<>'' AND t.delivery_mode IN ('chat','auto')
	AND coalesce(json_array_length(t.outputs),0)=0 AND coalesce(json_array_length(t.deliveries),0)=0
	AND NOT EXISTS (SELECT 1 FROM studio_reported_files f WHERE f.turn_id=t.id)`

// Bookmarked agent excerpts must still match the immutable final-body digest.
// Only the paths are preserved, never the source text or a delivery-time hash.
func preserveMemoryArtifactLinks(ctx context.Context, tx *sql.Tx, room, session, agent, content string) error {
	paths := chatroom.ReportedPaths(content, session, agent)
	var supported []string
	for _, name := range paths {
		if chatroom.ReportedFormat(name) != "" {
			supported = append(supported, name)
		}
	}
	if len(supported) == 0 {
		return nil
	}
	rows, err := tx.QueryContext(ctx, "SELECT t.id"+historicalSource+" AND d.directory=? AND m.live_body_digest=?", room, session, agent, liveBodyDigest(true, content))
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, id := range ids {
		for _, name := range supported {
			if _, err := tx.ExecContext(ctx, "INSERT INTO studio_reported_files(turn_id,path,error_text) VALUES(?,?,'')", id, name); err != nil {
				return err
			}
		}
	}
	return nil
}

type excerptKey struct{ agent, digest string }

// RestoreReportedFiles is only used by the room UI. Dispatch reads never scan
// the memory journal and only registered deliveries are valid dependency input.
func (r *RunsRepository) RestoreReportedFiles(ctx context.Context, room, session string) error {
	rows, err := r.reader.QueryContext(ctx, "SELECT m.id,m.seq,d.directory,m.live_body_digest,p.root_path"+historicalSource, room, session)
	if err != nil {
		return err
	}
	wanted := map[excerptKey]bool{}
	bodies := map[excerptKey]string{}
	var root string
	for rows.Next() {
		m := chatroom.RoomMessage{SenderKind: "agent", Status: "completed"}
		var key excerptKey
		if err = rows.Scan(&m.ID, &m.Seq, &key.agent, &key.digest, &root); err != nil {
			rows.Close()
			return err
		}
		r.messages.live.restore(&m)
		if m.ContentMarkdown != "" && liveBodyDigest(true, m.ContentMarkdown) == key.digest {
			bodies[key] = m.ContentMarkdown
		} else {
			wanted[key] = true
		}
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	if len(wanted) > 0 {
		if err := r.readSavedExcerpts(ctx, root, room, session, wanted, bodies); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// Unavailable shared memory must not hide chat history. Without a
			// verified body no filesystem preview is authorized.
			slog.WarnContext(ctx, "could not verify saved Studio artifact excerpts", "room", room, "error", err)
		}
	}
	for key, body := range bodies {
		if len(chatroom.ReportedPaths(body, session, key.agent)) == 0 {
			delete(bodies, key)
		}
	}
	if len(bodies) == 0 {
		return nil
	}
	tx, err := r.writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for key, body := range bodies {
		if err := preserveMemoryArtifactLinks(ctx, tx, room, session, key.agent, body); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Read only indexed, unedited member excerpts. If an edit replaces the file
// during this read, the indexed length and line checksum must still match.
func (r *RunsRepository) readSavedExcerpts(ctx context.Context, root, room, session string, wanted map[excerptKey]bool, bodies map[excerptKey]string) error {
	rows, err := r.reader.QueryContext(ctx, `SELECT a.agent,e.file_offset,e.byte_length,e.digest
		FROM studio_memory_entries e JOIN studio_memory_appends a USING(session_id,request_id)
		WHERE a.room_id=? AND a.session_id=? AND a.committed=1 AND e.deleted=0 AND e.revision=1 AND a.agent<>'user'`, room, session)
	if err != nil {
		return err
	}
	defer rows.Close()
	if !rows.Next() {
		return rows.Err()
	}
	dir, err := sessionfiles.OpenSessionDirectory(root, session, false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer dir.Close()
	file, err := sessionfiles.OpenMemoryFile(dir, false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		var agent, hash string
		var offset, length int64
		if err := rows.Scan(&agent, &offset, &length, &hash); err != nil {
			return err
		}
		if offset < 0 || length < 1 || length > 512<<10 {
			return fmt.Errorf("invalid shared memory index")
		}
		data := make([]byte, length)
		if _, err = file.ReadAt(data, offset); err != nil {
			return err
		}
		if lineHash(data) != hash {
			return fmt.Errorf("shared memory row checksum mismatch")
		}
		var entry application.MemoryEntry
		if err = json.Unmarshal(data, &entry); err != nil {
			return err
		}
		key := excerptKey{agent, liveBodyDigest(true, entry.Content)}
		if entry.Agent == agent && wanted[key] {
			bodies[key] = entry.Content
		}
		if !rows.Next() {
			return rows.Err()
		}
	}
}
