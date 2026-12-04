package drivers

import (
	"context"
	"slices"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/adapters"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/projectregister"
)

type nativeDriver interface {
	application.StudioDriver
	application.ModelSettingsProvider
}

type builtinAdapter struct {
	nativeDriver
	registry *DiscoveredDriverRegistry
	snapshot *inventory
}

func (adapter builtinAdapter) Describe(ctx context.Context) (agentruntime.CatalogEntry, error) {
	return adapter.snapshot.studio[adapter.AgentType()].entry, ctx.Err()
}

func (adapter builtinAdapter) check() error {
	_, _, err := adapter.registry.commandFor(adapter.snapshot, adapter.AgentType())
	return err
}
func (adapter builtinAdapter) RunTurn(ctx context.Context, request agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
	if err := adapter.check(); err != nil {
		return err
	}
	return adapter.nativeDriver.RunTurn(ctx, request, emit)
}
func (adapter builtinAdapter) PrepareProject(ctx context.Context, root string) (chatroom.ProjectSync, error) {
	if err := adapter.check(); err != nil {
		return chatroom.ProjectSync{}, err
	}
	return projectregister.New().EnsureProject(ctx, adapter.AgentType(), root)
}
func (adapter builtinAdapter) Models(ctx context.Context, refresh bool) (agentruntime.ModelCatalog, error) {
	return adapter.registry.nativeModels(ctx, adapter.snapshot, adapter.AgentType(), refresh)
}

// A save validates the installed CLI's accepted flags without starting a
// model-list subprocess. A catalog from this installation narrows the options
// for each model it advertised; a custom model keeps the CLI-level contract.
func (adapter builtinAdapter) ModelSettingsCatalog(ctx context.Context) (agentruntime.ModelCatalog, error) {
	contract, err := adapter.nativeDriver.ModelSettingsCatalog(ctx)
	if err != nil {
		return contract, err
	}
	entry := adapter.snapshot.studio[adapter.AgentType()].entry
	key := modelCacheKey{inventory: adapter.snapshot, kind: entry.AgentType, executable: entry.Executable}
	if cached, ok := adapter.registry.cachedModels(key); ok {
		contract.Models, contract.DefaultModel = cached.value.Models, cached.value.DefaultModel
	}
	return contract, nil
}

func (adapter builtinAdapter) ResolveTerminal(ctx context.Context, target application.TerminalTarget) (application.TerminalCommand, error) {
	return adapter.registry.nativeTerminal(ctx, adapter.snapshot, target)
}

type externalBinding struct {
	*adapters.ExternalAdapter
	environment []string
}

func (adapter externalBinding) ResolveTerminal(ctx context.Context, target application.TerminalTarget) (application.TerminalCommand, error) {
	return adapter.Terminal(ctx, target, slices.Clone(adapter.environment))
}
func (adapter externalBinding) Models(ctx context.Context, _ bool) (agentruntime.ModelCatalog, error) {
	return adapter.ExternalAdapter.Models(ctx)
}
func (adapter externalBinding) ModelSettingsCatalog(ctx context.Context) (agentruntime.ModelCatalog, error) {
	return adapter.ExternalAdapter.Models(ctx)
}

func (registry *DiscoveredDriverRegistry) resolve(snapshot *inventory, kind agentruntime.AgentType) (application.StudioAdapter, error) {
	if external := snapshot.external[kind]; external != nil {
		if err := external.Check(); err != nil {
			return nil, err
		}
		return externalBinding{external, registry.base.Environment}, nil
	}
	command, entry, err := registry.commandFor(snapshot, kind)
	if err != nil {
		return nil, err
	}
	var driver nativeDriver
	if kind == agentruntime.Codex && !entry.NativeTUI {
		driver, err = NewCodex(command)
	} else {
		driver, err = registry.driver(kind, command)
	}
	if err != nil {
		return nil, err
	}
	return builtinAdapter{driver, registry, snapshot}, nil
}
func (registry *DiscoveredDriverRegistry) EnsureProject(ctx context.Context, kind agentruntime.AgentType, root string) (chatroom.ProjectSync, error) {
	adapter, err := registry.resolve(registry.current.Load(), kind)
	if err != nil {
		return chatroom.ProjectSync{}, err
	}
	return adapter.PrepareProject(ctx, root)
}
func (registry *DiscoveredDriverRegistry) Models(ctx context.Context, kind agentruntime.AgentType, refresh bool) (agentruntime.ModelCatalog, error) {
	adapter, err := registry.resolve(registry.current.Load(), kind)
	if err != nil {
		return agentruntime.ModelCatalog{}, err
	}
	return adapter.Models(ctx, refresh)
}
func (registry *DiscoveredDriverRegistry) ResolveTerminal(ctx context.Context, target application.TerminalTarget) (application.TerminalCommand, error) {
	adapter, err := registry.resolve(registry.current.Load(), target.Agent.AgentType)
	if err != nil {
		return application.TerminalCommand{}, err
	}
	return adapter.ResolveTerminal(ctx, target)
}
