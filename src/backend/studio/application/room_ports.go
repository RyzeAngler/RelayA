package application

import (
	"context"
	"log/slog"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

type GitInspector interface {
	Snapshot(context.Context, string) (chatroom.GitSnapshot, error)
	CanonicalPath(string, string) (string, error)
}
type NativeProjectRegistrar interface {
	EnsureProject(context.Context, agentruntime.AgentType, string) (chatroom.ProjectSync, error)
}
type RoomEvents interface {
	PublishRoomEvent(context.Context, chatroom.RoomEvent) error
}
type TurnObservation struct {
	EventID                                                        string
	Sequence                                                       int64
	ProjectID, RoomID, RoomAgentID, ExecutionID, ProviderSessionID string
	AgentType                                                      agentruntime.AgentType
	Model                                                          string
	Event                                                          agentruntime.NormalizedStreamEvent
}
type TurnObserver interface {
	Observe(context.Context, TurnObservation) error
}

type PlanContextReader interface {
	Compose(context.Context, string, chatroom.RoomAgent) (string, error)
}

type RoomOrchestratorConfig struct {
	PlanContext   PlanContextReader
	WorkspaceLock *WorkspaceLock
	Projects      ProjectStore
	Rooms         RoomStore
	Messages      MessageStore
	Gate          RoomAgentGate
	Drivers       StudioDriverRegistry
	Git           GitInspector
	Registrar     NativeProjectRegistrar
	Events        RoomEvents
	Observer      TurnObserver
	Clock         Clock
	Logger        *slog.Logger
}
type PostMessageRequest struct {
	ClientSubmissionID string   `json:"client_submission_id,omitempty"`
	ContentMarkdown    string   `json:"content_markdown"`
	AgentIDs           []string `json:"agent_ids"`
	MentionAll         bool     `json:"mention_all"`
}
