package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

const nodeColumns = `node_id,title,agent_id,role,mode,task,depends_on_json,input_files_json,output_file,loop_policy_json,status,round,verdict,message_id,error_text`

func insertPlanNodes(ctx context.Context, tx *sql.Tx, plan chatroom.ExecutionPlan) error {
	for sequence, node := range plan.Nodes {
		dependencies, err := encodeStringList(node.DependsOn)
		if err != nil {
			return err
		}
		inputs, err := encodeStringList(node.InputFiles)
		if err != nil {
			return err
		}
		policy, err := json.Marshal(node.OnNeedsFix)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO studio_plan_nodes (plan_id,seq,"+nodeColumns+") VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
			plan.ID, sequence, node.ID, node.Title, node.AgentID, node.Role, node.Mode, node.Task, dependencies, inputs, node.OutputFile, string(policy), node.Status, node.Round, node.Verdict, node.MessageID, node.ErrorText)
		if err != nil {
			return fmt.Errorf("persist node %q with artifact %q: %w", node.ID, node.OutputFile, chatWriteError(err))
		}
	}
	return nil
}

func encodeStringList(values []string) (string, error) {
	if values == nil {
		return "[]", nil
	}
	encoded, err := json.Marshal(values)
	return string(encoded), err
}

func readPlanNodes(ctx context.Context, tx *sql.Tx, planID string) (_ []chatroom.PlanNode, err error) {
	rows, err := tx.QueryContext(ctx, "SELECT "+nodeColumns+" FROM studio_plan_nodes WHERE plan_id=? ORDER BY seq", planID)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	nodes := []chatroom.PlanNode{}
	for rows.Next() {
		var node chatroom.PlanNode
		var dependencies, inputs, policy []byte
		err := rows.Scan(&node.ID, &node.Title, &node.AgentID, &node.Role, &node.Mode, &node.Task, &dependencies, &inputs, &node.OutputFile, &policy, &node.Status, &node.Round, &node.Verdict, &node.MessageID, &node.ErrorText)
		if err != nil {
			return nil, err
		}
		if err = json.Unmarshal(dependencies, &node.DependsOn); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(inputs, &node.InputFiles); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(policy, &node.OnNeedsFix); err != nil {
			return nil, err
		}
		nodes = append(nodes, node)
	}
	return nodes, rows.Err()
}
