package application

import "github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"

// PlanArtifacts owns all interaction with a project's session directory.
type PlanArtifacts interface {
	EnsureSnapshot(projectRoot string, plan chatroom.ExecutionPlan) error
	RequireNewOutput(projectRoot, sessionID, outputFile string) error
	Capture(projectRoot string, plan chatroom.ExecutionPlan, node chatroom.PlanNode, reply string) (chatroom.NodeVerdict, error)
	ReadPlanArtifact(projectRoot string, plan chatroom.ExecutionPlan, nodeID string) (string, error)
}
