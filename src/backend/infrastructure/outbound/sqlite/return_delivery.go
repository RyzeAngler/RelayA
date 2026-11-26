package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/relaya/relaya/src/backend/application"
	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/domain/task"
)

type returnRepository struct{ db executor }

func (r returnRepository) FindCreation(ctx context.Context, scope, key string) (application.TaskCreationRecord, bool, error) {
	var value application.TaskCreationRecord
	err := r.db.QueryRowContext(ctx, `SELECT scope,business_key,request_hash,task_id FROM mcp_task_creations WHERE scope=? AND business_key=?`, scope, key).Scan(&value.Scope, &value.Key, &value.Hash, &value.TaskID)
	if errors.Is(err, sql.ErrNoRows) {
		return value, false, nil
	}
	return value, err == nil, err
}
func (r returnRepository) SaveCreation(ctx context.Context, value application.TaskCreationRecord) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO mcp_task_creations(scope,business_key,request_hash,task_id) VALUES(?,?,?,?)`, value.Scope, value.Key, value.Hash, string(value.TaskID))
	return err
}
func (r returnRepository) Bind(ctx context.Context, value application.ClientBinding) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO client_bindings(id,task_id,client_kind,thread_id,call_id,profile_ref,mode,reason) VALUES(?,?,?,?,?,?,?,?)`, value.ID, string(value.TaskID), value.ClientKind, value.ThreadID, value.CallID, value.ProfileRef, value.Mode, value.Reason)
	return err
}
func (r returnRepository) Binding(ctx context.Context, id identity.TaskID) (application.ClientBinding, bool, error) {
	var value application.ClientBinding
	err := r.db.QueryRowContext(ctx, `SELECT id,task_id,client_kind,thread_id,call_id,profile_ref,mode,reason FROM client_bindings WHERE task_id=?`, string(id)).Scan(&value.ID, &value.TaskID, &value.ClientKind, &value.ThreadID, &value.CallID, &value.ProfileRef, &value.Mode, &value.Reason)
	if errors.Is(err, sql.ErrNoRows) {
		return value, false, nil
	}
	return value, err == nil, err
}

func (r returnRepository) EnqueueTerminal(ctx context.Context, value *task.Task) error {
	switch value.Status {
	case task.StatusCompleted, task.StatusRejected, task.StatusFailed, task.StatusCancelled:
	default:
		return nil
	}
	_, err := r.db.ExecContext(ctx, `INSERT INTO return_outbox(id,task_id,terminal_revision,binding_id,state,reason,next_attempt_at)
 SELECT ?,task_id,?,id,CASE WHEN mode='automatic' THEN 'pending' ELSE 'blocked' END,reason,? FROM client_bindings WHERE task_id=?
 ON CONFLICT(task_id,terminal_revision,binding_id) DO NOTHING`, uuid.NewString(), value.Revision, formatTime(value.UpdatedAt), string(value.ID))
	return err
}

const returnSelect = `SELECT o.id,o.task_id,o.terminal_revision,o.binding_id,o.state,o.submission_id,o.reason,o.attempts,o.next_attempt_at,b.id,b.task_id,b.client_kind,b.thread_id,b.call_id,b.profile_ref,b.mode,b.reason FROM return_outbox o JOIN client_bindings b ON b.id=o.binding_id`

func scanReturn(row scanner) (application.ReturnNotification, error) {
	var value application.ReturnNotification
	var next string
	b := &value.Binding
	err := row.Scan(&value.ID, &value.TaskID, &value.Revision, &value.BindingID, &value.State, &value.SubmissionID, &value.Reason, &value.Attempts, &next, &b.ID, &b.TaskID, &b.ClientKind, &b.ThreadID, &b.CallID, &b.ProfileRef, &b.Mode, &b.Reason)
	value.NextAttempt = parseTime(next)
	value.ExpectedState = value.State
	return value, err
}
func (r returnRepository) ListDue(ctx context.Context, now time.Time) ([]application.ReturnNotification, error) {
	// Result files must be completely verified before a completion notification is sent.
	rows, err := r.db.QueryContext(ctx, returnSelect+` WHERE o.state IN ('pending','blocked','delivery_unknown') AND b.thread_id<>'' AND o.next_attempt_at<=? AND EXISTS(SELECT 1 FROM tasks current WHERE current.id=o.task_id AND current.revision=o.terminal_revision AND current.status IN ('completed','rejected','failed','cancelled')) AND NOT EXISTS (
 SELECT 1 FROM result_items ri JOIN result_bundles rb ON rb.id=ri.bundle_id LEFT JOIN artifacts a ON a.id=ri.artifact_id
 JOIN tasks t ON t.result_bundle_id=rb.id WHERE t.id=o.task_id AND ri.artifact_id IS NOT NULL AND (a.id IS NULL OR a.status<>'ready')) ORDER BY o.next_attempt_at LIMIT 32`, formatTime(now))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []application.ReturnNotification{}
	for rows.Next() {
		value, err := scanReturn(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, value)
	}
	return items, rows.Err()
}
func (r returnRepository) Claim(ctx context.Context, id, state string, next time.Time) (bool, error) {
	result, err := r.db.ExecContext(ctx, `UPDATE return_outbox SET state='delivery_unknown',attempts=attempts+1,next_attempt_at=? WHERE id=? AND state=?`, formatTime(next), id, state)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count == 1, err
}
func (r returnRepository) Update(ctx context.Context, value application.ReturnNotification) error {
	_, err := r.db.ExecContext(ctx, `UPDATE return_outbox SET state=?,submission_id=?,reason=?,attempts=?,next_attempt_at=? WHERE id=? AND state=? AND state<>'retrieved'`, value.State, value.SubmissionID, value.Reason, value.Attempts, formatTime(value.NextAttempt), value.ID, value.ExpectedState)
	return err
}
func (r returnRepository) Acknowledge(ctx context.Context, id identity.TaskID, revision uint64, clientKind, thread, notificationID string) error {
	if clientKind == "" || thread == "" {
		return application.ErrForbidden
	}
	result, err := r.db.ExecContext(ctx, `UPDATE return_outbox SET state='retrieved',reason='' WHERE task_id=? AND terminal_revision=? AND id=? AND binding_id IN(SELECT id FROM client_bindings WHERE task_id=? AND client_kind=? AND thread_id=?)`, string(id), revision, notificationID, string(id), clientKind, thread)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return application.ErrForbidden
	}
	return nil
}
func (r returnRepository) Status(ctx context.Context, id identity.TaskID) (*application.ReturnNotification, error) {
	value, err := scanReturn(r.db.QueryRowContext(ctx, returnSelect+` WHERE o.task_id=? ORDER BY o.terminal_revision DESC LIMIT 1`, string(id)))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &value, err
}
