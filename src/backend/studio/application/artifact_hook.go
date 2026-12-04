package application

import "github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"

// PlanArtifacts owns all interaction with a project's session directory.
type PlanArtifacts interface {
	EnsureSnapshot(projectRoot string, plan chatroom.ExecutionPlan) error
	RequireNewOutput(projectRoot, sessionID, outputFile string) error
	Capture(projectRoot string, plan chatroom.ExecutionPlan, node chatroom.PlanNode, reply string) (chatroom.NodeVerdict, error)
	ReadPlanArtifact(projectRoot string, plan chatroom.ExecutionPlan, nodeID string) (string, error)
}

// SessionFiles is the on-disk delivery boundary for UUID sessions.
type SessionFiles interface {
	LockDispatch(root, session string) (func() error, error)
	EnsureMember(root, session, dir string) error
	SnapshotMember(root, session, dir string) ([]string, error)
	InspectDelivery(root, session, file, format string) (chatroom.DeliveryRef, error)
	VerifyDelivery(root, session string, ref chatroom.DeliveryRef) error
	ReadDelivery(root, session string, ref chatroom.DeliveryRef) (string, error)
	SyncGraph(root string, plans []chatroom.ExecutionPlan) error
}
