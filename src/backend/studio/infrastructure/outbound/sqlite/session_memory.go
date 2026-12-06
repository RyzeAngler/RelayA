package sqlite

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/sessionfiles"
)

type MemoryRepository struct{ repositoryDB }

func NewMemoryRepository(db *sql.DB) *MemoryRepository {
	return &MemoryRepository{repositoryDB{db: db, reader: db}}
}

type appendIntent struct {
	request, timestamp, digest, originalDigest string
	aliases                                    []string
	offset, length                             int64
	committed, deleted                         bool
	revision                                   int
}

func (r *MemoryRepository) intents(ctx context.Context, room, session string) ([]appendIntent, error) {
	rows, err := r.reader.QueryContext(ctx, `SELECT a.request_id,a.retry_ids,a.created_at,a.digest,e.digest,e.file_offset,e.byte_length,a.committed,e.revision,e.deleted
        FROM studio_memory_appends a LEFT JOIN studio_memory_entries e USING(session_id,request_id)
        WHERE a.room_id=? AND a.session_id=? ORDER BY e.file_offset`, room, session)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var intents []appendIntent
	for rows.Next() {
		var row appendIntent
		var aliases string
		if err = rows.Scan(&row.request, &aliases, &row.timestamp, &row.originalDigest, &row.digest, &row.offset, &row.length, &row.committed, &row.revision, &row.deleted); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(aliases), &row.aliases); err != nil {
			return nil, err
		}
		intents = append(intents, row)
	}
	return intents, rows.Err()
}

func memoryLine(e application.MemoryEntry) ([]byte, error) {
	e.ID, e.Version = "", 0 // The public file always has exactly three fields.
	data, err := json.Marshal(e)
	return append(data, '\n'), err
}
func lineHash(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

func (r *MemoryRepository) commit(ctx context.Context, room, session string, intent appendIntent) error {
	result, err := r.db.ExecContext(ctx, `UPDATE studio_memory_appends SET committed=1 WHERE room_id=? AND session_id=? AND request_id=? AND digest=?`, room, session, intent.request, intent.originalDigest)
	return requireCurrentRow(result, err)
}

func (r *MemoryRepository) ListMemory(ctx context.Context, root, room, session string) ([]application.MemoryEntry, error) {
	entries, _, err := r.access(ctx, root, room, session, "", application.MemoryEntry{})
	return entries, err
}

func (r *MemoryRepository) AppendMemory(ctx context.Context, root, room, session, request string, entry application.MemoryEntry) (application.MemoryEntry, error) {
	_, out, err := r.access(ctx, root, room, session, request, entry)
	return out, err
}

// withSession serializes file and index changes across Studio processes.
func (r *MemoryRepository) withSession(ctx context.Context, root, room, session string, use func(*os.Root) error) (err error) {
	unlock, err := (sessionfiles.Store{}).LockSession(root, session)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, unlock()) }()
	var active string
	if err = r.reader.QueryRowContext(ctx, "SELECT active_session_id FROM rooms WHERE id=?", room).Scan(&active); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return chatroom.ErrNotFound
		}
		return err
	}
	if active != session {
		return chatroom.ErrConflict
	}
	dir, err := sessionfiles.OpenSessionDirectory(root, session, true)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, dir.Close()) }()
	if err = r.recoverRewrite(ctx, dir, session); err != nil {
		return err
	}
	return use(dir)
}

func (r *MemoryRepository) access(ctx context.Context, root, room, session, request string, entry application.MemoryEntry) (entries []application.MemoryEntry, out application.MemoryEntry, err error) {
	err = r.withSession(ctx, root, room, session, func(dir *os.Root) error {
		var readErr error
		entries, out, readErr = r.readMemory(ctx, dir, room, session, request, entry, nil)
		return readErr
	})
	return
}

// When visiting a rewrite, pass each verified physical line to the caller so
// untouched entries are copied byte for byte.
func (r *MemoryRepository) readMemory(ctx context.Context, dir *os.Root, room, session, request string, entry application.MemoryEntry, visit func([]byte, application.MemoryEntry) error) (entries []application.MemoryEntry, out application.MemoryEntry, err error) {
	intents, err := r.intents(ctx, room, session)
	if err != nil {
		return nil, out, err
	}
	file, err := sessionfiles.OpenMemoryWriter(dir, len(intents) == 0)
	if err != nil {
		return nil, out, err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	info, err := file.Stat()
	if err != nil {
		return nil, out, err
	}
	entries = []application.MemoryEntry{}
	var offset int64
	var replay bool
	for _, in := range intents {
		if err = ctx.Err(); err != nil {
			return nil, out, err
		}
		matches := request != "" && (request == in.request || slices.Contains(in.aliases, request))
		if in.deleted {
			if matches {
				return nil, out, fmt.Errorf("%w: 共享记忆已删除", chatroom.ErrConflict)
			}
			continue
		}
		if in.offset != offset || in.length <= 0 || in.length > 512<<10 {
			return nil, out, fmt.Errorf("%w: 共享记忆偏移无效，已保留原件", chatroom.ErrConflict)
		}
		line := make([]byte, in.length)
		n, readErr := file.ReadAt(line, offset)
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return nil, out, readErr
		}
		if n < len(line) {
			if in.committed || request == "" {
				return nil, out, fmt.Errorf("%w: 上一次共享记忆写入未完成，请重新提交原内容", chatroom.ErrConflict)
			}
			entry.Timestamp = in.timestamp
			expected, err := memoryLine(entry)
			if err != nil {
				return nil, out, err
			}
			if in.digest != lineHash(expected) || int64(len(expected)) != in.length || !bytes.Equal(line[:n], expected[:n]) {
				return nil, out, fmt.Errorf("%w: 共享记忆尾段与本次请求不符，已保留原件", chatroom.ErrConflict)
			}
			if request != in.request && !slices.Contains(in.aliases, request) {
				for _, other := range intents {
					if other.request == request || slices.Contains(other.aliases, request) {
						return nil, out, chatroom.ErrConflict
					}
				}
				matches = true
				in.aliases = append(in.aliases, request)
				aliases, err := json.Marshal(in.aliases)
				if err != nil {
					return nil, out, err
				}
				if _, err = r.db.ExecContext(ctx, `UPDATE studio_memory_appends SET retry_ids=? WHERE session_id=? AND request_id=? AND committed=0`, string(aliases), session, in.request); err != nil {
					return nil, out, err
				}
			}
			if _, err = file.WriteAt(expected[n:], offset+int64(n)); err != nil {
				return nil, out, err
			}
			line = expected
		}
		if lineHash(line) != in.digest {
			return nil, out, fmt.Errorf("%w: 共享记忆文件已变化，已保留原件", chatroom.ErrConflict)
		}
		var record application.MemoryEntry
		if err = json.Unmarshal(line, &record); err != nil {
			return nil, out, err
		}
		if !in.committed {
			if err = file.Sync(); err != nil {
				return nil, out, err
			}
			if err = r.commit(ctx, room, session, in); err != nil {
				return nil, out, err
			}
		}
		record.ID, record.Version = in.request, in.revision
		if visit != nil {
			if err = visit(line, record); err != nil {
				return nil, out, err
			}
		}
		if matches {
			original := entry
			original.Timestamp = in.timestamp
			candidate, err := memoryLine(original)
			if err != nil {
				return nil, out, err
			}
			if lineHash(candidate) != in.originalDigest {
				return nil, out, chatroom.ErrConflict
			}
			replay = true
			out = record
		}
		if request == "" && visit == nil {
			entries = append(entries, record)
		}
		offset += in.length
	}
	if offset < info.Size() {
		return nil, out, fmt.Errorf("%w: 共享记忆含来源未知的尾段，已保留原件", chatroom.ErrConflict)
	}
	if replay || request == "" {
		return entries, out, nil
	}
	entry.Timestamp = time.Now().UTC().Format(time.RFC3339Nano)
	line, err := memoryLine(entry)
	if err != nil {
		return nil, out, err
	}
	intent := appendIntent{request: request, timestamp: entry.Timestamp, originalDigest: lineHash(line), offset: offset, length: int64(len(line))}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, out, err
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO studio_memory_appends(room_id,session_id,request_id,created_at,agent,file_offset,byte_length,digest)
	SELECT id,active_session_id,?,?,?,?,?,? FROM rooms WHERE id=? AND active_session_id=?`, request, entry.Timestamp, entry.Agent, offset, len(line), intent.originalDigest, room, session)
	if err = requireCurrentRow(result, err); err != nil {
		return nil, out, rollbackError(tx, err)
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO studio_memory_entries(session_id,request_id,revision,file_offset,byte_length,digest,deleted) VALUES(?,?,1,?,?,?,0)`, session, request, offset, len(line), intent.originalDigest); err != nil {
		return nil, out, rollbackError(tx, err)
	}
	if err = tx.Commit(); err != nil {
		return nil, out, err
	}
	if err = writeMemoryLine(file, line, offset); err != nil {
		return nil, out, err
	}
	if err = r.commit(ctx, room, session, intent); err != nil {
		return nil, out, err
	}
	entry.ID, entry.Version = request, 1
	return entries, entry, nil
}
func writeMemoryLine(file *os.File, line []byte, offset int64) error {
	if _, err := file.WriteAt(line, offset); err != nil {
		return err
	}
	return file.Sync()
}
