package restapi

import (
	"context"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"github.com/suxuan/suxuan/src/backend/studio/domain/studioevent"
)

// AgentCatalog is the discovery capability consumed by this transport.
type AgentCatalog interface {
	CatalogSnapshot(context.Context, bool) (agentruntime.CatalogSnapshot, error)
}

type ModelCatalog interface {
	Models(context.Context, agentruntime.AgentType, bool) (agentruntime.ModelCatalog, error)
}

type BackgroundServices interface {
	Register(context.Context, agentruntime.BackgroundService) (agentruntime.BackgroundService, error)
	List(context.Context) ([]agentruntime.BackgroundService, error)
	Get(context.Context, string) (agentruntime.BackgroundService, error)
	Start(context.Context, string) (agentruntime.BackgroundService, error)
	Stop(context.Context, string) (agentruntime.BackgroundService, error)
	Restart(context.Context, string) (agentruntime.BackgroundService, error)
	Delete(context.Context, string) error
	Discover(context.Context) ([]agentruntime.DiscoveredProcess, error)
	TerminateDiscovered(context.Context, int, string, bool) error
}

type EventSource interface {
	Subscribe() (<-chan studioevent.Event, func())
}

type ReleaseChecker interface {
	Check(context.Context, agentruntime.CatalogEntry) (agentruntime.ReleaseComparison, error)
}

type Runtime struct {
	Interactions NativeInteractionService
	Memory       SessionMemory
	Releases     ReleaseChecker
	Planning     PlanEditor
	Scheduler    PlanExecution
	Catalog      AgentCatalog
	Models       ModelCatalog
	Terminals    TerminalSessions
	Services     BackgroundServices
	Events       EventSource
	Workspace    Workspace
	Usage        UsageMonitor
	Diffs        interface {
		ReadDiff(context.Context, string) (chatroom.GitDiff, error)
	}
}
