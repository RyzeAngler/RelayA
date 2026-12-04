package drivers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/suxuan/suxuan/src/backend/pkg/processenv"
	"github.com/suxuan/suxuan/src/backend/platform/runtimepath"
	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/adapters"
)

// A scan publishes the catalog and its pinned launch paths together. Existing
// turns keep their driver, even if the next scan finds a different installation.
type installation struct {
	entry agentruntime.CatalogEntry
	file  os.FileInfo
}

type inventory struct {
	external                 map[agentruntime.AgentType]*adapters.ExternalAdapter
	directories, diagnostics []string
	entries                  []agentruntime.CatalogEntry
	studio                   map[agentruntime.AgentType]installation
}

type DiscoveredDriverRegistry struct {
	macApplications []string
	base            CommandConfig
	current         atomic.Pointer[inventory]
	scanLock        chan struct{}
	modelCache      sync.Map
	codexServers    *CodexAppServers
}

func NewDiscoveredRegistry(ctx context.Context, base CommandConfig) (*DiscoveredDriverRegistry, error) {
	var apps []string
	// An explicitly supplied process environment scopes discovery to that
	// environment. A normal desktop scan also searches macOS app installations.
	if runtime.GOOS == "darwin" && len(base.Environment) == 0 {
		if home, err := os.UserHomeDir(); err == nil {
			apps = append(apps, filepath.Join(home, "Applications"))
		}
		apps = append(apps, "/Applications")
	}
	base.Environment = processenv.WithoutManagementTokens(base.Environment)
	r := &DiscoveredDriverRegistry{macApplications: apps, base: base, scanLock: make(chan struct{}, 1), codexServers: NewCodexAppServers()}
	_, err := r.Refresh(ctx)
	if err != nil {
		return nil, err
	}
	return r, nil
}

func (r *DiscoveredDriverRegistry) Shutdown(ctx context.Context) error {
	return r.codexServers.Shutdown(ctx)
}

func (r *DiscoveredDriverRegistry) Refresh(ctx context.Context) ([]agentruntime.CatalogEntry, error) {
	select {
	case r.scanLock <- struct{}{}:
		defer func() { <-r.scanLock }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	next := &inventory{entries: []agentruntime.CatalogEntry{}, studio: make(map[agentruntime.AgentType]installation)}
	kinds := agentruntime.AgentTypes()
	roots := []adapters.Root{}
	if r.base.BundledAdapterDir != "" {
		roots = append(roots, adapters.Root{Path: r.base.BundledAdapterDir, Source: agentruntime.Bundled})
	}
	user := r.base.UserAdapterDir
	if user == "" {
		base, err := runtimepath.UserDataDir()
		if err != nil {
			return nil, err
		}
		user = filepath.Join(base, "adapters")
	}
	roots = append(roots, adapters.Root{Path: user, Source: agentruntime.User})
	for _, dir := range filepath.SplitList(environmentValue(r.base.Environment, "SUXUAN_ADAPTER_DIRS")) {
		roots = append(roots, adapters.Root{Path: dir, Source: agentruntime.Env})
	}
	var discovery adapters.Discovery
	results := make([]agentruntime.CatalogEntry, len(kinds))
	var group sync.WaitGroup
	group.Go(func() {
		discovery = adapters.Discover(ctx, roots, func(key string) string { return environmentValue(r.base.Environment, key) }, func(ctx context.Context, exe, dir, input string, read func(io.Reader) error) error {
			cfg := r.base
			cfg.Executable = exe
			return runCommand(ctx, processRequest{config: cfg, workingDir: dir, input: input, direct: true}, read)
		})
	})
	failures := make([]error, len(kinds))
	for i, kind := range kinds {
		group.Go(func() {
			results[i], failures[i] = r.probe(ctx, kind)
		})
	}
	group.Wait()
	if err := errors.Join(failures...); err != nil {
		return nil, err
	}
	for _, entry := range results {
		if entry.Executable == "" {
			continue
		}
		entry.Capabilities.NativeTUI = entry.NativeTUI
		if entry.Available {
			info, err := os.Stat(entry.Executable)
			if err != nil {
				entry.Available, entry.NativeTUI, entry.HubAvailable, entry.Diagnostic = false, false, false, err.Error()
			} else {
				next.studio[entry.AgentType] = installation{entry: entry, file: info}
			}
		}
		next.entries = append(next.entries, entry)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	next.external = make(map[agentruntime.AgentType]*adapters.ExternalAdapter)
	next.directories, next.diagnostics = discovery.Directories, discovery.Diagnostics
	for _, adapter := range discovery.Adapters {
		entry, err := adapter.Describe(ctx)
		if err != nil {
			return nil, err
		}
		next.entries = append(next.entries, entry)
		if adapter.Probed() {
			next.external[entry.AgentType] = adapter
		}
	}
	r.current.Store(next)
	r.modelCache.Clear()
	return slices.Clone(next.entries), nil
}

func (r *DiscoveredDriverRegistry) probe(ctx context.Context, kind agentruntime.AgentType) (agentruntime.CatalogEntry, error) {
	meta, ok := agentruntime.AgentInfo(kind)
	if !ok {
		return agentruntime.CatalogEntry{}, fmt.Errorf("unrecognized builtin adapter %q", kind)
	}
	candidates := []string{meta.DefaultExecutable}
	if kind == agentruntime.DeepSeekHarness {
		for _, dir := range r.macApplications {
			candidates = append(candidates, filepath.Join(dir, "DeepSeek Harness.app", "Contents", "Resources", "runtime", "cli", "bin", "dsh"))
		}
	}
	if hint := environmentValue(r.base.Environment, meta.ExecutableEnv); filepath.IsAbs(hint) {
		candidates = append([]string{hint}, candidates...)
	}
	seen := make(map[string]bool)
	var incompatible agentruntime.CatalogEntry
	// Share one deadline across all candidates for a provider.
	probe, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	for _, name := range candidates {
		command := r.base
		command.Executable = name
		path, err := resolveExecutable(command)
		if err != nil || seen[path] {
			continue
		}
		seen[path] = true
		command.Executable = path
		entry, err := r.probeInstallation(probe, kind, command)
		if ctx.Err() != nil {
			return entry, ctx.Err()
		}
		if err != nil {
			return entry, err
		}
		if entry.Available || entry.HubAvailable {
			return entry, nil
		}
		if incompatible.Executable == "" {
			incompatible = entry
		}
	}
	return incompatible, nil
}

func (r *DiscoveredDriverRegistry) probeInstallation(probe context.Context, kind agentruntime.AgentType, command CommandConfig) (agentruntime.CatalogEntry, error) {
	driver, err := r.driver(kind, command)
	if err != nil {
		return agentruntime.CatalogEntry{}, err
	}
	entry, err := driver.Describe(probe)
	if err != nil {
		entry.Available, entry.Diagnostic = false, err.Error()
		return entry, nil
	}
	if !entry.Available {
		return entry, nil
	}
	if err := probeChatProtocol(probe, kind, command); err != nil {
		entry.Available, entry.NativeTUI, entry.Diagnostic = false, false, err.Error()
		return entry, nil
	}
	if kind == agentruntime.Codex || kind == agentruntime.Claude {
		hub := r.base
		hub.Executable = string(kind)
		hubPath, err := resolveExecutable(hub)
		entry.HubAvailable = err == nil && hubPath == entry.Executable
	}
	return entry, nil
}

func (r *DiscoveredDriverRegistry) Catalog(ctx context.Context) ([]agentruntime.CatalogEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return slices.Clone(r.current.Load().entries), nil
}

func (r *DiscoveredDriverRegistry) commandFor(snapshot *inventory, kind agentruntime.AgentType) (CommandConfig, agentruntime.CatalogEntry, error) {
	value, ok := snapshot.studio[kind]
	if !ok {
		return CommandConfig{}, agentruntime.CatalogEntry{}, fmt.Errorf("%w: %s 当前不可用于会话，请重新扫描本机 Agent", chatroom.ErrInvalidArgument, kind)
	}
	info, err := os.Stat(value.entry.Executable)
	if err != nil || !os.SameFile(value.file, info) || value.file.ModTime() != info.ModTime() || value.file.Size() != info.Size() || !executableFile(value.entry.Executable) {
		return CommandConfig{}, agentruntime.CatalogEntry{}, fmt.Errorf("%w: %s 安装已变化，请重新扫描本机 Agent", chatroom.ErrInvalidArgument, kind)
	}
	command := r.base
	command.Executable = value.entry.Executable
	return command, value.entry, nil
}

func (r *DiscoveredDriverRegistry) Lookup(kind agentruntime.AgentType) (application.StudioDriver, error) {
	snapshot := r.current.Load()
	if adapter := snapshot.external[kind]; adapter != nil {
		if err := adapter.RequireStudioChat(); err != nil {
			return nil, err
		}
	}
	return r.resolve(snapshot, kind)
}

func (r *DiscoveredDriverRegistry) driver(kind agentruntime.AgentType, command CommandConfig) (nativeDriver, error) {
	switch kind {
	case agentruntime.Codex:
		return NewSharedCodex(command, r.codexServers)
	case agentruntime.Antigravity:
		return NewAntigravity(command)
	case agentruntime.Claude:
		return NewClaude(command)
	case agentruntime.DeepSeekHarness:
		return NewDeepSeekHarness(command)
	default:
		return nil, fmt.Errorf("%w: unsupported Studio driver %q", chatroom.ErrInvalidArgument, kind)
	}
}

func (r *DiscoveredDriverRegistry) CatalogSnapshot(ctx context.Context, refresh bool) (agentruntime.CatalogSnapshot, error) {
	if refresh {
		if _, err := r.Refresh(ctx); err != nil {
			return agentruntime.CatalogSnapshot{}, err
		}
	}
	if err := ctx.Err(); err != nil {
		return agentruntime.CatalogSnapshot{}, err
	}
	snapshot := r.current.Load()
	return agentruntime.CatalogSnapshot{Agents: slices.Clone(snapshot.entries), AdapterDirs: slices.Clone(snapshot.directories), Diagnostics: slices.Clone(snapshot.diagnostics)}, nil
}
