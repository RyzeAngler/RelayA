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
	request, timestamp, agent, digest string
	aliases                           []string
	offset, length                    int64
	committed                         bool
}

func (r *MemoryRepository) intents(ctx context.Context, room, session string) ([]appendIntent, error) {
	rows, err := r.reader.QueryContext(ctx, `SELECT request_id,retry_ids,created_at,agent,digest,file_offset,byte_length,committed FROM studio_memory_appends WHERE room_id=? AND session_id=? ORDER BY file_offset`, room, session)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var intents []appendIntent
	for rows.Next() {
		var row appendIntent
		var aliases string
		if err = rows.Scan(&row.request, &aliases, &row.timestamp, &row.agent, &row.digest, &row.offset, &row.length, &row.committed); err != nil {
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
	data, err := json.Marshal(e)
	return append(data, '\n'), err
}
func lineHash(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

func (r *MemoryRepository) commit(ctx context.Context, room, session string, intent appendIntent) error {
	result, err := r.db.ExecContext(ctx, `UPDATE studio_memory_appends SET committed=1 WHERE room_id=? AND session_id=? AND request_id=? AND digest=?`, room, session, intent.request, intent.digest)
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

// The lock covers file validation, append intent, fsync and confirmation. A
// second process can finish a durable append without receiving its body again.
func (r *MemoryRepository) access(ctx context.Context, root, room, session, request string, entry application.MemoryEntry) (entries []application.MemoryEntry, out application.MemoryEntry, err error) {
	unlock, err := (sessionfiles.Store{}).LockSession(root, session)
	if err != nil {
		return nil, out, err
	}
	defer func() { err = errors.Join(err, unlock()) }()
	dir, err := sessionfiles.OpenSessionDirectory(root, session, true)
	if err != nil {
		return nil, out, err
	}
	defer dir.Close()
	file, err := sessionfiles.OpenMemoryFile(dir, true)
	if err != nil {
		return nil, out, err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	info, err := file.Stat()
	if err != nil {
		return nil, out, err
	}
	intents, err := r.intents(ctx, room, session)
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
		if in.offset != offset || in.length <= 0 || in.length > 512<<10 {
			return nil, out, errors.New("共享记忆偏移无效，已保留原件")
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
			return nil, out, errors.New("共享记忆文件已变化，已保留原件")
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
		if request == in.request || slices.Contains(in.aliases, request) {
			if entry.Agent != record.Agent || entry.Content != record.Content {
				return nil, out, chatroom.ErrConflict
			}
			replay = true
			out = record
		}
		if request == "" {
			entries = append(entries, record)
		}
		offset += in.length
	}
	if offset < info.Size() {
		return nil, out, errors.New("共享记忆含来源未知的尾段，已保留原件")
	}
	if replay || request == "" {
		return entries, out, nil
	}
	entry.Timestamp = time.Now().UTC().Format(time.RFC3339Nano)
	line, err := memoryLine(entry)
	if err != nil {
		return nil, out, err
	}
	intent := appendIntent{request: request, timestamp: entry.Timestamp, agent: entry.Agent, digest: lineHash(line), offset: offset, length: int64(len(line))}
	result, err := r.db.ExecContext(ctx, `INSERT INTO studio_memory_appends(room_id,session_id,request_id,created_at,agent,file_offset,byte_length,digest)
	SELECT id,active_session_id,?,?,?,?,?,? FROM rooms WHERE id=? AND active_session_id=?`, request, entry.Timestamp, entry.Agent, offset, len(line), intent.digest, room, session)
	if err = requireCurrentRow(result, err); err != nil {
		return nil, out, err
	}
	if err = writeMemoryLine(file, line, offset); err != nil {
		return nil, out, err
	}
	if err = r.commit(ctx, room, session, intent); err != nil {
		return nil, out, err
	}
	return entries, entry, nil
}
func writeMemoryLine(file *os.File, line []byte, offset int64) error {
	if _, err := file.WriteAt(line, offset); err != nil {
		return err
	}
	return file.Sync()
}
