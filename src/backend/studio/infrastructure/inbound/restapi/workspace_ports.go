package restapi

import (
	"context"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"github.com/suxuan/suxuan/src/backend/studio/domain/usage"
)

type Workspace interface {
	application.ProjectStore
	application.RoomStore
	application.MessageStore
	application.ConsensusStore
	PatchRoomAgent(context.Context, string, application.RoomAgentSettings) (chatroom.RoomAgent, error)
	PostMessage(context.Context, string, application.PostMessageRequest) (chatroom.RoomMessage, error)
	CancelRoom(context.Context, string) error
	CancelAgent(context.Context, string) error
	NewSession(context.Context, string) (application.SessionRolloverResult, error)
}
type UsageMonitor interface {
	Overview(context.Context) (usage.Overview, error)
	Summary(context.Context, usage.Filter) (usage.AgentSummary, error)
	Capabilities(context.Context, usage.Filter) ([]usage.CapabilityUsageItem, error)
	Refresh(context.Context) (usage.Overview, error)
}
