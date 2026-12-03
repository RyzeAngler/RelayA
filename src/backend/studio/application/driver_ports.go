package application

import (
	"context"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

// StudioDriver preserves the supplied native session identity across turns.
// RunTurn returns only after its child process tree and stream readers stop.
type StudioDriver interface {
	AgentType() agentruntime.AgentType
	RunTurn(context.Context, agentruntime.TurnRequest, func(agentruntime.NormalizedStreamEvent) error) error
	Describe(context.Context) (agentruntime.CatalogEntry, error)
}

type StudioDriverRegistry interface {
	Lookup(agentruntime.AgentType) (StudioDriver, error)
	Catalog(context.Context) ([]agentruntime.CatalogEntry, error)
}

type StudioAdapter interface {
	StudioDriver
	PrepareProject(context.Context, string) (chatroom.ProjectSync, error)
	Models(context.Context, bool) (agentruntime.ModelCatalog, error)
	TerminalCommandResolver
}
