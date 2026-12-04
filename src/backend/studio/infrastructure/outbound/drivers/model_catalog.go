package drivers

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

type modelCacheKey struct {
	inventory  *inventory
	kind       agentruntime.AgentType
	executable string
}

type cachedModelCatalog struct {
	value   agentruntime.ModelCatalog
	expires time.Time
}

func (registry *DiscoveredDriverRegistry) cachedModels(key modelCacheKey) (cachedModelCatalog, bool) {
	item, ok := registry.modelCache.Load(key)
	if !ok {
		return cachedModelCatalog{}, false
	}
	return item.(cachedModelCatalog), true
}

func (registry *DiscoveredDriverRegistry) nativeModels(ctx context.Context, snapshot *inventory, kind agentruntime.AgentType, refresh bool) (agentruntime.ModelCatalog, error) {
	_, ok := agentruntime.AgentInfo(kind)
	if !ok {
		return agentruntime.ModelCatalog{}, fmt.Errorf("%w: unknown agent type", chatroom.ErrInvalidArgument)
	}
	command, _, err := registry.commandFor(snapshot, kind)
	if err != nil {
		return agentruntime.ModelCatalog{}, err
	}
	key := modelCacheKey{inventory: snapshot, kind: kind, executable: command.Executable}
	if !refresh {
		if catalog, ok := registry.cachedModels(key); ok && time.Now().Before(catalog.expires) {
			return catalog.value, nil
		}
	}
	probeCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	value := agentruntime.ModelCatalog{Models: []agentruntime.ModelOption{}, ReasoningEfforts: []string{}, CustomAllowed: true}
	if err := populateModels(probeCtx, command, kind, &value); err != nil {
		if ctx.Err() != nil {
			return agentruntime.ModelCatalog{}, ctx.Err()
		}
		value.Diagnostic = err.Error()
		value.ProbeFailed = true
		// The CLI's own offline catalog still describes individual models.
		// An empty expiry keeps the next live probe eligible for retry.
		if len(value.Models) > 0 {
			registry.modelCache.Store(key, cachedModelCatalog{value: value})
		}
		return value, nil
	}
	registry.modelCache.Store(key, cachedModelCatalog{value, time.Now().Add(5 * time.Minute)})
	return value, nil
}

func populateModels(ctx context.Context, command CommandConfig, kind agentruntime.AgentType, value *agentruntime.ModelCatalog) error {
	switch kind {
	case agentruntime.Codex:
		return discoverCodexModels(ctx, command, value)
	case agentruntime.Antigravity:
		return discoverAntigravityModels(ctx, command, value)
	case agentruntime.Claude:
		return nil
	case agentruntime.DeepSeekHarness:
		return discoverDeepSeekModel(ctx, command, value)
	default:
		return errors.New("该驱动没有模型探测接口")
	}
}

func discoverAntigravityModels(ctx context.Context, command CommandConfig, value *agentruntime.ModelCatalog) error {
	var options []agentruntime.ModelOption
	err := runCommand(ctx, processRequest{config: command, args: []string{"models"}}, func(reader io.Reader) error {
		var err error
		options, err = parseAntigravityModels(reader)
		return err
	})
	if err != nil {
		return fmt.Errorf("agy models 未返回可识别的模型目录: %w", err)
	}
	value.Models = options
	for _, option := range options {
		addEfforts(value, option.ReasoningEfforts)
	}
	return nil
}

func parseAntigravityModels(reader io.Reader) ([]agentruntime.ModelOption, error) {
	var options []agentruntime.ModelOption
	scanner := bufio.NewScanner(io.LimitReader(reader, 2<<20))
	for scanner.Scan() {
		modelID, displayName, ok := strings.Cut(scanner.Text(), "\t")
		modelID, displayName = strings.TrimSpace(modelID), strings.TrimSpace(displayName)
		if !ok || modelID == "" || displayName == "" || strings.ContainsAny(modelID, " \t") {
			continue
		}
		option := agentruntime.ModelOption{ID: modelID, DisplayName: displayName, ReasoningEfforts: []string{}}
		for _, effort := range antigravityEfforts() {
			if strings.HasSuffix(modelID, "-"+effort) {
				option.ReasoningEfforts = append(option.ReasoningEfforts, effort)
			}
		}
		options = append(options, option)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if len(options) == 0 {
		return nil, errors.New("agy models 未返回模型")
	}
	return options, nil
}

// The SDK accepts an explicit route, but does not advertise a model catalog.
// Resolve the same native route that will be sent to initialize.
func discoverDeepSeekModel(ctx context.Context, command CommandConfig, value *agentruntime.ModelCatalog) error {
	_, model, err := deepSeekRoute(ctx, command, "", "")
	if err != nil {
		return err
	}
	value.DefaultModel = model
	value.ReasoningEfforts = deepSeekEfforts()
	return nil
}

func addEfforts(value *agentruntime.ModelCatalog, options []string) {
	for _, option := range options {
		if option != "" && !slices.Contains(value.ReasoningEfforts, option) {
			value.ReasoningEfforts = append(value.ReasoningEfforts, option)
		}
	}
}

func isFastTier(id string) bool {
	return strings.EqualFold(id, "fast") || strings.EqualFold(id, "priority")
}
