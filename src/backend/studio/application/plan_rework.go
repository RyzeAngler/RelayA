package application

import (
	"fmt"
	"path"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

func replaceReferences(values []string, previous, next string) {
	for i, value := range values {
		if value == previous {
			values[i] = next
		}
	}
}

func freshOutput(plan chatroom.ExecutionPlan, kind string) string {
	return path.Join("docs", ".suxuan", plan.SessionID, fmt.Sprintf("plan-%02d-%s-%s.md", plan.PlanSeq, kind, uuid.NewString()))
}

func appendReworkPair(plan *chatroom.ExecutionPlan, review chatroom.PlanNode) error {
	upstream := planNode(plan, review.OnNeedsFix.ReturnToNodeID)
	if upstream == nil {
		return fmt.Errorf("missing rework target %s", review.OnNeedsFix.ReturnToNodeID)
	}
	round := review.Round + 1
	fix := chatroom.PlanNode{
		ID: "fix_" + uuid.NewString(), Title: fmt.Sprintf("修订 · %s（%d）", upstream.Title, round),
		AgentID: upstream.AgentID, Role: upstream.Role, Mode: upstream.Mode,
		Task:       "根据核验意见修订原任务成果：" + upstream.Task,
		DependsOn:  []string{review.ID},
		InputFiles: mergeStrings(upstream.InputFiles, []string{upstream.OutputFile, review.OutputFile}),
		OutputFile: freshOutput(*plan, "fix"), Round: round, Status: chatroom.NodeStatusPending,
	}
	verify := chatroom.PlanNode{
		ID: "verify_" + uuid.NewString(), Title: fmt.Sprintf("复核 · %s（%d）", review.Title, round),
		AgentID: review.AgentID, Role: review.Role, Mode: review.Mode, Task: review.Task,
		DependsOn:  []string{fix.ID},
		InputFiles: mergeStrings(review.InputFiles, []string{fix.OutputFile, review.OutputFile}),
		OutputFile: freshOutput(*plan, "verify"), Round: round, Status: chatroom.NodeStatusPending,
		OnNeedsFix: &chatroom.LoopPolicy{ReturnToNodeID: fix.ID, MaxRounds: review.OnNeedsFix.MaxRounds},
	}

	redirected := map[string]bool{review.ID: true}
	for changed := true; changed; {
		changed = false
		for _, candidate := range plan.Nodes {
			if redirected[candidate.ID] {
				continue
			}
			for _, dep := range candidate.DependsOn {
				if redirected[dep] {
					redirected[candidate.ID] = true
					changed = true
					break
				}
			}
		}
	}
	for i := range plan.Nodes {
		node := &plan.Nodes[i]
		if node.ID == review.ID || !redirected[node.ID] {
			continue
		}
		replaceReferences(node.DependsOn, review.ID, verify.ID)
		replaceReferences(node.InputFiles, review.OutputFile, verify.OutputFile)
		replaceReferences(node.InputFiles, upstream.OutputFile, fix.OutputFile)
		if policy := node.OnNeedsFix; policy != nil {
			switch policy.ReturnToNodeID {
			case review.ID:
				policy.ReturnToNodeID = verify.ID
			case upstream.ID:
				policy.ReturnToNodeID = fix.ID
			}
		}
	}
	plan.Nodes = append(plan.Nodes, fix, verify)
	return nil
}
