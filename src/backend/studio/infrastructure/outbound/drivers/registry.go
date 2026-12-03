// Package drivers adapts native coding-agent commands without replacing their
// configuration homes or splitting a conversation into new native sessions.
package drivers

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

// Registry is immutable after construction and safe for concurrent readers.
type Registry struct {
	drivers map[agentruntime.AgentType]application.StudioDriver
	order   []agentruntime.AgentType
}

func NewRegistry(drivers ...application.StudioDriver) (*Registry, error) {
	registry := &Registry{drivers: make(map[agentruntime.AgentType]application.StudioDriver)}
	for _, driver := range drivers {
		if driver == nil || (reflect.ValueOf(driver).Kind() == reflect.Pointer && reflect.ValueOf(driver).IsNil()) {
			return nil, errors.New("studio driver is required")
		}
		kind := driver.AgentType()
		if kind == "" {
			return nil, errors.New("studio driver agent type is required")
		}
		if _, exists := registry.drivers[kind]; exists {
			return nil, fmt.Errorf("studio driver %q is already registered", kind)
		}
		registry.drivers[kind] = driver
		registry.order = append(registry.order, kind)
	}
	return registry, nil
}

func (r *Registry) Lookup(kind agentruntime.AgentType) (application.StudioDriver, error) {
	driver, exists := r.drivers[kind]
	if !exists {
		return nil, fmt.Errorf("studio driver %q is not registered", kind)
	}
	return driver, nil
}

func (r *Registry) Catalog(ctx context.Context) ([]agentruntime.CatalogEntry, error) {
	entries := make([]agentruntime.CatalogEntry, 0, len(r.order))
	for _, kind := range r.order {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		entry, err := r.drivers[kind].Describe(ctx)
		if err != nil {
			return nil, fmt.Errorf("describe studio driver %q: %w", kind, err)
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func (r *Registry) Refresh(ctx context.Context) ([]agentruntime.CatalogEntry, error) {
	return r.Catalog(ctx)
}

var _ application.StudioDriverRegistry = (*Registry)(nil)

func (r *Registry) CatalogSnapshot(ctx context.Context, _ bool) (agentruntime.CatalogSnapshot, error) {
	entries, err := r.Catalog(ctx)
	return agentruntime.CatalogSnapshot{Agents: entries, AdapterDirs: []string{}, Diagnostics: []string{}}, err
}
