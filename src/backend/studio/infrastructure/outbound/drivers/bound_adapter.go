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

type builtinAdapter struct {
	application.StudioDriver
	registry *ConfiguredDriverRegistry
	snapshot *inventory
}

func (adapter builtinAdapter) check() error {
	_, _, err := adapter.registry.commandFor(adapter.snapshot, adapter.AgentType())
	return err
}
func (adapter builtinAdapter) RunTurn(ctx context.Context, request agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
	if err := adapter.check(); err != nil {
		return err
	}
	return adapter.StudioDriver.RunTurn(ctx, request, emit)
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
func (registry *ConfiguredDriverRegistry) resolve(snapshot *inventory, kind agentruntime.AgentType) (application.StudioAdapter, error) {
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
	var driver application.StudioDriver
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
func (registry *ConfiguredDriverRegistry) EnsureProject(ctx context.Context, kind agentruntime.AgentType, root string) (chatroom.ProjectSync, error) {
	adapter, err := registry.resolve(registry.current.Load(), kind)
	if err != nil {
		return chatroom.ProjectSync{}, err
	}
	return adapter.PrepareProject(ctx, root)
}
func (registry *ConfiguredDriverRegistry) Models(ctx context.Context, kind agentruntime.AgentType, refresh bool) (agentruntime.ModelCatalog, error) {
	adapter, err := registry.resolve(registry.current.Load(), kind)
	if err != nil {
		return agentruntime.ModelCatalog{}, err
	}
	return adapter.Models(ctx, refresh)
}
func (registry *ConfiguredDriverRegistry) ResolveTerminal(ctx context.Context, target application.TerminalTarget) (application.TerminalCommand, error) {
	adapter, err := registry.resolve(registry.current.Load(), target.Agent.AgentType)
	if err != nil {
		return application.TerminalCommand{}, err
	}
	return adapter.ResolveTerminal(ctx, target)
}
