package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

const nodeColumns = `node_id,title,agent_id,role,task,depends_on_json,input_files_json,output_file,loop_policy_json,status,round,verdict,message_id,error_text,artifact_contract`

type nodeArtifactContract struct {
	NativeCompleted bool                    `json:"native_completed,omitempty"`
	Candidates      []string                `json:"candidates,omitempty"`
	DeliveryMode    string                  `json:"mode,omitempty"`
	OutputSHA256    string                  `json:"sha256,omitempty"`
	OutputBytes     int64                   `json:"bytes,omitempty"`
	OutputFormat    string                  `json:"format,omitempty"`
	Deliveries      []chatroom.DeliveryRef  `json:"deliveries,omitempty"`
	Outputs         []chatroom.DeliverySpec `json:"outputs,omitempty"`
}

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
		contract, err := json.Marshal(nodeArtifactContract{NativeCompleted: node.NativeCompleted, Candidates: node.Candidates, DeliveryMode: node.DeliveryMode, OutputSHA256: node.OutputSHA256, OutputBytes: node.OutputBytes, OutputFormat: node.OutputFormat, Deliveries: node.Deliveries, Outputs: node.Outputs})
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO studio_plan_nodes (plan_id,seq,"+nodeColumns+") VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
			plan.ID, sequence, node.ID, node.Title, node.AgentID, node.Role, node.Task, dependencies, inputs, node.OutputFile, string(policy), node.Status, node.Round, node.Verdict, node.MessageID, node.ErrorText, string(contract))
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
		var dependencies, inputs, policy, contract []byte
		err := rows.Scan(&node.ID, &node.Title, &node.AgentID, &node.Role, &node.Task, &dependencies, &inputs, &node.OutputFile, &policy, &node.Status, &node.Round, &node.Verdict, &node.MessageID, &node.ErrorText, &contract)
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
		var c nodeArtifactContract
		if err = json.Unmarshal(contract, &c); err != nil {
			return nil, err
		}
		node.NativeCompleted, node.Candidates = c.NativeCompleted, c.Candidates
		node.DeliveryMode = c.DeliveryMode
		node.OutputSHA256, node.OutputBytes, node.OutputFormat, node.Deliveries, node.Outputs = c.OutputSHA256, c.OutputBytes, c.OutputFormat, c.Deliveries, c.Outputs
		nodes = append(nodes, node)
	}
	return nodes, rows.Err()
}
