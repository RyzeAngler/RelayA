package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

type PlansRepository struct{ db *sql.DB }

func NewPlansRepository(db *sql.DB) (*PlansRepository, error) {
	if db == nil {
		return nil, errors.New("studio plans database is required")
	}
	return &PlansRepository{db: db}, nil
}

const planColumns = `id,session_id,plan_seq,room_id,source_msg_id,client_submission_id,created_by_host,auto_confirm,summary,status,revision,created_at,updated_at`

func (r *PlansRepository) CreatePlan(ctx context.Context, plan chatroom.ExecutionPlan, message chatroom.RoomMessage, temporaryHostAgentID string) (_ chatroom.ExecutionPlan, err error) {
	if plan.ClientSubmissionID == "" || plan.SessionID == "" || plan.RoomID == "" || message.SenderKind != "user" || message.RoomID != plan.RoomID || strings.TrimSpace(message.ContentMarkdown) == "" {
		return plan, fmt.Errorf("%w: missing plan or source message attributes", chatroom.ErrInvalidArgument)
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return plan, err
	}
	defer func() {
		if err != nil {
			err = rollbackError(tx, err)
		}
	}()
	// Acquire the writer and reject a stale composer after a room reset.
	result, err := tx.ExecContext(ctx, "UPDATE rooms SET active_session_id=active_session_id WHERE id=? AND active_session_id=?", plan.RoomID, plan.SessionID)
	if err = requireCurrentRow(result, err); err != nil {
		return plan, err
	}
	existing, err := readPlan(ctx, tx, "room_id=? AND session_id=? AND client_submission_id=?", plan.RoomID, plan.SessionID, plan.ClientSubmissionID)
	if err == nil {
		original, err := scanMessage(tx.QueryRowContext(ctx, "SELECT "+messageColumns+" FROM room_messages WHERE id=?", existing.SourceMsgID))
		if err != nil {
			return plan, err
		}
		if original.ContentMarkdown != message.ContentMarkdown || original.RequestDigest != message.RequestDigest || original.NoFileEditRequested != message.NoFileEditRequested {
			return plan, chatroom.ErrConflict
		}
		return existing, tx.Commit()
	}
	if !errors.Is(err, chatroom.ErrNotFound) {
		return plan, err
	}
	if plan.ID == "" {
		plan.ID = uuid.NewString()
	}
	if message.ID == "" {
		message.ID = plan.SourceMsgID
	}
	saved, err := appendMessage(ctx, tx, message)
	if err != nil {
		return plan, err
	}
	plan.SourceMsgID = saved.ID
	plan.CreatedAt = time.Now().UTC()
	plan.UpdatedAt = plan.CreatedAt
	plan.Revision = 1
	err = tx.QueryRowContext(ctx, `INSERT INTO studio_execution_plans (`+planColumns+`) VALUES(?,?,(SELECT coalesce(max(plan_seq),0)+1 FROM studio_execution_plans WHERE session_id=?),?,?,?,?,?,?,?,?,?,?) RETURNING plan_seq`,
		plan.ID, plan.SessionID, plan.SessionID, plan.RoomID, plan.SourceMsgID, plan.ClientSubmissionID, plan.CreatedByHost, plan.AutoConfirm, plan.Summary, plan.Status, plan.Revision, chatTime(plan.CreatedAt), chatTime(plan.UpdatedAt)).Scan(&plan.PlanSeq)
	if err != nil {
		return plan, chatWriteError(err)
	}
	// A room member can leave while the host is producing its draft.
	// Recheck at commit, while the writer excludes concurrent removals.
	if plan.CreatedByHost {
		var hostAssigned bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (
SELECT 1 FROM room_agents a JOIN rooms r ON r.id=a.room_id
WHERE r.id=? AND a.id=COALESCE(NULLIF(?, ''),r.host_agent_id))`, plan.RoomID, temporaryHostAgentID).Scan(&hostAssigned); err != nil {
			return plan, err
		}
		if !hostAssigned {
			return plan, fmt.Errorf("%w: room host changed during planning", chatroom.ErrConflict)
		}
	}
	for _, node := range plan.Nodes {
		var assigned bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM room_agents WHERE id=? AND room_id=?)", node.AgentID, plan.RoomID).Scan(&assigned); err != nil {
			return plan, err
		}
		if !assigned {
			return plan, fmt.Errorf("%w: room member %q changed during planning", chatroom.ErrConflict, node.AgentID)
		}
	}
	if err = insertPlanNodes(ctx, tx, plan); err != nil {
		return plan, err
	}
	return plan, tx.Commit()
}

// SavePlan uses the loaded revision as a compare-and-swap on the whole graph.
func (r *PlansRepository) SavePlan(ctx context.Context, plan chatroom.ExecutionPlan) (_ chatroom.ExecutionPlan, err error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return plan, err
	}
	defer func() {
		if err != nil {
			err = rollbackError(tx, err)
		}
	}()
	plan.UpdatedAt = time.Now().UTC()
	result, err := tx.ExecContext(ctx, `UPDATE studio_execution_plans SET summary=?,status=?,revision=revision+1,updated_at=?
WHERE id=? AND room_id=? AND session_id=? AND revision=? AND EXISTS (SELECT 1 FROM rooms WHERE id=? AND active_session_id=?)`,
		plan.Summary, plan.Status, chatTime(plan.UpdatedAt), plan.ID, plan.RoomID, plan.SessionID, plan.Revision, plan.RoomID, plan.SessionID)
	if err = requireCurrentRow(result, err); err != nil {
		return plan, err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM studio_plan_nodes WHERE plan_id=?", plan.ID); err != nil {
		return plan, err
	}
	if err = insertPlanNodes(ctx, tx, plan); err != nil {
		return plan, err
	}
	plan.Revision++
	return plan, tx.Commit()
}

func (r *PlansRepository) GetPlan(ctx context.Context, id string) (chatroom.ExecutionPlan, error) {
	return r.lookup(ctx, "id=?", id)
}

func (r *PlansRepository) PlanBySubmission(ctx context.Context, roomID, sessionID, submissionID string) (chatroom.ExecutionPlan, error) {
	return r.lookup(ctx, "room_id=? AND session_id=? AND client_submission_id=?", roomID, sessionID, submissionID)
}

func (r *PlansRepository) lookup(ctx context.Context, where string, args ...any) (_ chatroom.ExecutionPlan, err error) {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return chatroom.ExecutionPlan{}, err
	}
	defer func() {
		if err != nil {
			err = rollbackError(tx, err)
		}
	}()
	plan, err := readPlan(ctx, tx, where, args...)
	if err != nil {
		return plan, err
	}
	return plan, tx.Commit()
}

func readPlan(ctx context.Context, tx *sql.Tx, where string, args ...any) (chatroom.ExecutionPlan, error) {
	plan, err := scanPlan(tx.QueryRowContext(ctx, "SELECT "+planColumns+" FROM studio_execution_plans WHERE "+where, args...))
	if err != nil {
		return plan, err
	}
	plan.Nodes, err = readPlanNodes(ctx, tx, plan.ID)
	return plan, err
}

func scanPlan(row rowScanner) (chatroom.ExecutionPlan, error) {
	var plan chatroom.ExecutionPlan
	var created, updated string
	err := row.Scan(&plan.ID, &plan.SessionID, &plan.PlanSeq, &plan.RoomID, &plan.SourceMsgID, &plan.ClientSubmissionID, &plan.CreatedByHost, &plan.AutoConfirm, &plan.Summary, &plan.Status, &plan.Revision, &created, &updated)
	if err != nil {
		return plan, chatReadError(err)
	}
	plan.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
	if err != nil {
		return plan, err
	}
	plan.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated)
	return plan, err
}

func (r *PlansRepository) ListPlans(ctx context.Context, roomID, sessionID string) (_ []chatroom.ExecutionPlan, err error) {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			err = rollbackError(tx, err)
		}
	}()
	rows, err := tx.QueryContext(ctx, "SELECT "+planColumns+" FROM studio_execution_plans WHERE room_id=? AND session_id=? ORDER BY plan_seq", roomID, sessionID)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	plans := []chatroom.ExecutionPlan{}
	for rows.Next() {
		plan, err := scanPlan(rows)
		if err != nil {
			return nil, err
		}
		plans = append(plans, plan)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	for index := range plans {
		plans[index].Nodes, err = readPlanNodes(ctx, tx, plans[index].ID)
		if err != nil {
			return nil, err
		}
	}
	return plans, tx.Commit()
}

// RecoverInterruptedPlans leaves the decision to retry side-effecting tasks to
// the user. A crash may occur before the first pending node has been claimed.
func (r *PlansRepository) RecoverInterruptedPlans(ctx context.Context) (err error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = rollbackError(tx, err)
		}
	}()
	_, err = tx.ExecContext(ctx, `UPDATE studio_plan_nodes SET status='failed',error_text='Studio restarted during execution' WHERE status IN ('ready','running')
AND plan_id IN(SELECT id FROM studio_execution_plans WHERE status IN ('running','paused'))`)
	if err != nil {
		return err
	}
	// A crash can also occur between saving a running plan and dispatching a
	// ready node. Surface a runnable node as a manual retry in that case.
	_, err = tx.ExecContext(ctx, `WITH interrupted AS MATERIALIZED (
        SELECT p.id FROM studio_execution_plans p WHERE p.status='running' AND NOT EXISTS(
            SELECT 1 FROM studio_plan_nodes n WHERE n.plan_id=p.id AND n.status IN ('failed','blocked'))
    )
    UPDATE studio_plan_nodes AS n SET status='failed',error_text='Studio restarted before dispatch'
    WHERE status='pending' AND plan_id IN(SELECT id FROM interrupted) AND NOT EXISTS(
        SELECT 1 FROM json_each(n.depends_on_json) dep JOIN studio_plan_nodes prerequisite
        ON prerequisite.plan_id=n.plan_id AND prerequisite.node_id=dep.value
        WHERE prerequisite.status NOT IN ('completed','skipped'))`)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE studio_execution_plans AS p SET
status=CASE WHEN EXISTS(SELECT 1 FROM studio_plan_nodes n WHERE n.plan_id=p.id AND n.status NOT IN ('completed','skipped')) THEN 'paused' ELSE 'completed' END,
revision=revision+1,updated_at=? WHERE status='running'`, chatTime(time.Now()))
	if err != nil {
		return err
	}
	return tx.Commit()
}

var _ application.PlanStore = (*PlansRepository)(nil)
