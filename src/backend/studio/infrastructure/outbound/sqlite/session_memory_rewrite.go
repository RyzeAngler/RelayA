package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/sessionfiles"
)

type memoryRewrite struct {
	operation, entry, kind, requestDigest string
	revision                              int
	before, after, lineDigest             string
	length                                int64
}

func (op memoryRewrite) receipt() application.MemoryChangeReceipt {
	status := "edited"
	if op.kind == "delete" {
		status = "deleted"
	}
	return application.MemoryChangeReceipt{ID: op.entry, Version: op.revision + 1, Digest: op.lineDigest, Status: status}
}

const selectRewrite = `SELECT operation_id,request_id,kind,request_digest,expected_revision,before_digest,after_digest,line_digest,byte_length
    FROM studio_memory_rewrites WHERE session_id=?`

func scanRewrite(row *sql.Row) (memoryRewrite, error) {
	var op memoryRewrite
	err := row.Scan(&op.operation, &op.entry, &op.kind, &op.requestDigest, &op.revision, &op.before, &op.after, &op.lineDigest, &op.length)
	return op, err
}

func (r *MemoryRepository) ChangeMemory(ctx context.Context, root, room, session, item, kind string, req application.MemoryChangeRequest) (application.MemoryChangeReceipt, error) {
	op := memoryRewrite{operation: req.RequestID, entry: item, kind: kind, revision: req.ExpectedVersion, requestDigest: lineHash([]byte(req.Content))}
	err := r.withSession(ctx, root, room, session, func(dir *os.Root) error {
		previous, err := scanRewrite(r.reader.QueryRowContext(ctx, selectRewrite+" AND operation_id=?", session, op.operation))
		if err == nil {
			if previous.entry != op.entry || previous.kind != op.kind || previous.revision != op.revision || previous.requestDigest != op.requestDigest {
				return chatroom.ErrConflict
			}
			op = previous
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}

		var revision int
		err = r.reader.QueryRowContext(ctx, `SELECT revision FROM studio_memory_entries WHERE session_id=? AND request_id=? AND deleted=0`, session, item).Scan(&revision)
		if errors.Is(err, sql.ErrNoRows) {
			return chatroom.ErrNotFound
		}
		if err != nil {
			return err
		}
		if revision != op.revision {
			return fmt.Errorf("%w: 共享记忆版本已变化，请刷新", chatroom.ErrConflict)
		}
		source, err := r.stageRewrite(ctx, dir, room, session, &op, req.Content)
		if err != nil {
			return err
		}
		if err = r.registerRewrite(ctx, room, session, op, source); err != nil {
			return err
		}
		return r.publishRewrite(ctx, dir, session, op)
	})
	if err != nil {
		return application.MemoryChangeReceipt{}, err
	}
	return op.receipt(), nil
}

func (r *MemoryRepository) stageRewrite(ctx context.Context, dir *os.Root, room, session string, op *memoryRewrite, content string) (application.MemoryEntry, error) {
	var source application.MemoryEntry
	before, after := sha256.New(), sha256.New()
	err := sessionfiles.StageMemory(dir, func(w io.Writer) error {
		dst := io.MultiWriter(w, after)
		_, _, err := r.readMemory(ctx, dir, room, session, "", application.MemoryEntry{}, func(line []byte, record application.MemoryEntry) error {
			before.Write(line)
			if record.ID == op.entry {
				source = record
				if record.Version != op.revision {
					return chatroom.ErrConflict
				}
				if op.kind == "edit" {
					record.Agent, record.Content = "user", content
					var err error
					line, err = memoryLine(record)
					if err != nil {
						return err
					}
				} else {
					line = nil
				}
				op.lineDigest, op.length = lineHash(line), int64(len(line))
			}
			_, err := dst.Write(line)
			return err
		})
		if err != nil {
			return err
		}
		if source.ID == "" {
			return chatroom.ErrNotFound
		}
		return nil
	})
	op.before, op.after = hex.EncodeToString(before.Sum(nil)), hex.EncodeToString(after.Sum(nil))
	return source, err
}

func (r *MemoryRepository) registerRewrite(ctx context.Context, room, session string, op memoryRewrite, source application.MemoryEntry) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if source.Agent != "user" {
		if err = preserveMemoryArtifactLinks(ctx, tx, room, session, source.Agent, source.Content); err != nil {
			return rollbackError(tx, err)
		}
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO studio_memory_rewrites(session_id,operation_id,request_id,expected_revision,kind,request_digest,before_digest,after_digest,line_digest,byte_length,committed)
        SELECT active_session_id,?,?,?,?,?,?,?,?,?,0 FROM rooms WHERE id=? AND active_session_id=?`, op.operation, op.entry, op.revision, op.kind, op.requestDigest, op.before, op.after, op.lineDigest, op.length, room, session)
	if err = requireCurrentRow(result, err); err != nil {
		return rollbackError(tx, err)
	}
	return tx.Commit()
}

func (r *MemoryRepository) recoverRewrite(ctx context.Context, dir *os.Root, session string) error {
	op, err := scanRewrite(r.reader.QueryRowContext(ctx, selectRewrite+" AND committed=0", session))
	if errors.Is(err, sql.ErrNoRows) {
		// A writer can die after staging but before registering its intent.
		return sessionfiles.RemoveMemoryStage(dir)
	}
	if err != nil {
		return err
	}
	return r.publishRewrite(ctx, dir, session, op)
}

func (r *MemoryRepository) publishRewrite(ctx context.Context, dir *os.Root, session string, op memoryRewrite) error {
	if err := sessionfiles.PublishMemory(dir, op.before, op.after); err != nil {
		return err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	var offset, length int64
	err = tx.QueryRowContext(ctx, `SELECT file_offset,byte_length FROM studio_memory_entries WHERE session_id=? AND request_id=? AND revision=? AND deleted=0`, session, op.entry, op.revision).Scan(&offset, &length)
	if err != nil {
		return rollbackError(tx, err)
	}
	if _, err = tx.ExecContext(ctx, `UPDATE studio_memory_entries SET file_offset=file_offset+? WHERE session_id=? AND deleted=0 AND file_offset>?`, op.length-length, session, offset); err != nil {
		return rollbackError(tx, err)
	}
	result, err := tx.ExecContext(ctx, `UPDATE studio_memory_entries SET revision=revision+1,byte_length=?,digest=?,deleted=? WHERE session_id=? AND request_id=? AND revision=? AND deleted=0`, op.length, op.lineDigest, op.kind == "delete", session, op.entry, op.revision)
	if err = requireCurrentRow(result, err); err != nil {
		return rollbackError(tx, err)
	}
	result, err = tx.ExecContext(ctx, `UPDATE studio_memory_rewrites SET committed=1 WHERE session_id=? AND operation_id=? AND committed=0`, session, op.operation)
	if err = requireCurrentRow(result, err); err != nil {
		return rollbackError(tx, err)
	}
	return tx.Commit()
}
