package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"github.com/suxuan/suxuan/src/backend/studio/domain/usage"
)

type InstallationCatalog interface {
	Catalog(context.Context) ([]agentruntime.CatalogEntry, error)
}

type UsageService struct {
	catalog     InstallationCatalog
	store       UsageStore
	quotas      QuotaStore
	poller      *QuotaPoller
	normalizers *usage.NormalizerRegistry
	mu          sync.Mutex
	observeMu   sync.Mutex
	failures    map[string]string
}

func NewUsageService(store UsageStore, quotas QuotaStore, poller *QuotaPoller, normalizers *usage.NormalizerRegistry, catalog InstallationCatalog) (*UsageService, error) {
	if store == nil || quotas == nil || poller == nil || normalizers == nil || catalog == nil {
		return nil, errors.New("usage service dependencies are required")
	}
	return &UsageService{catalog: catalog, store: store, quotas: quotas, poller: poller, normalizers: normalizers, failures: make(map[string]string)}, nil
}
func (s *UsageService) Observe(ctx context.Context, observation TurnObservation) error {
	recorded, err := s.observe(ctx, observation)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.failures[string(observation.AgentType)] = "部分用量记录采集失败"
	} else if recorded && observation.Event.Type == agentruntime.RawUsage && observation.Event.UsageKind != "step_reported" {
		delete(s.failures, string(observation.AgentType))
	}
	return err
}
func (s *UsageService) observe(ctx context.Context, o TurnObservation) (bool, error) {
	event := o.Event
	if o.RoomAgentID == "" || o.ProjectID == "" || o.ExecutionID == "" {
		return false, errors.New("usage observation requires execution, project and room agent identity")
	}
	prefix := o.RoomAgentID + "/" + o.ProviderSessionID + "/"
	execution := prefix + o.ExecutionID
	if event.Type == agentruntime.RawUsage {
		return s.recordUsage(ctx, o, prefix, execution)
	}
	item, ok, err := usage.ExtractCapability(event)
	if err != nil || !ok {
		return false, err
	}
	if !nativeCapabilityIdentity(event) {
		item.ID = observationIdentity(o)
	}
	item.ID = execution + "/cap/" + item.CapabilityKind + "/" + item.ID
	item.AgentType, item.RoomAgentID, item.CreatedAt = string(o.AgentType), o.RoomAgentID, time.Now().UTC()
	return false, s.store.SaveCapability(ctx, o.ProjectID, item)
}

func (s *UsageService) recordUsage(ctx context.Context, o TurnObservation, prefix, execution string) (bool, error) {
	if o.Event.UsageKind == "step_reported" {
		return false, nil
	} // agy result is the accounting authority.
	// Only short accounting reads/writes share this lock. Model execution,
	// capability observation and quota sources retain independent lifetimes.
	s.observeMu.Lock()
	defer s.observeMu.Unlock()
	id := execution + "/usage/" + observationIdentity(o)
	exists, err := s.store.HasUsage(ctx, id)
	if err != nil || exists {
		return false, err
	}
	report, err := usage.ParseReport(o.Event.RawJSON, o.Event.UsageKind)
	if err != nil {
		return false, err
	}
	previous := usage.Counters{}
	if report.Granularity == "session_cumulative" {
		previous, err = s.store.CumulativeUsage(ctx, prefix)
		if err != nil {
			return false, err
		}
	}
	var normalized usage.NormalizedUsage
	if _, builtin := agentruntime.AgentInfo(o.AgentType); builtin {
		normalized, err = s.normalizers.Normalize(string(o.AgentType), report, previous)
	} else {
		switch report.Granularity {
		case "single_request", "turn_total", "turn_aggregate":
			normalized, err = (usage.OpenAINormalizer{}).Normalize(report, previous)
		default:
			return false, fmt.Errorf("unsupported external usage granularity %q", report.Granularity)
		}
	}
	if err != nil {
		return false, err
	}
	err = s.store.SaveUsage(ctx, usage.Record{ID: id, ExecutionID: execution, ProjectID: o.ProjectID, RoomID: o.RoomID, RoomAgentID: o.RoomAgentID, Provider: string(o.AgentType), Model: o.Model, Usage: normalized, CreatedAt: time.Now().UTC()})
	return err == nil, err
}
func (s *UsageService) Summary(ctx context.Context, filter usage.Filter) (usage.AgentSummary, error) {
	if err := s.validateAgent(ctx, filter.AgentType); err != nil {
		return usage.AgentSummary{}, err
	}
	return s.summary(ctx, filter)
}
func (s *UsageService) summary(ctx context.Context, filter usage.Filter) (usage.AgentSummary, error) {
	a, err := s.store.AggregateUsage(ctx, filter)
	if err != nil {
		return usage.AgentSummary{}, err
	}
	quotas, err := s.quotas.ListQuotas(ctx, filter.AgentType)
	if err != nil {
		return usage.AgentSummary{}, err
	}
	input := a.UncachedInputTokens + a.CachedInputTokens + a.CacheWriteTokens
	result := usage.AgentSummary{AgentType: filter.AgentType, DisplayName: filter.AgentType, UncachedInputTokens: a.UncachedInputTokens, CachedInputTokens: a.CachedInputTokens, CacheWriteTokens: a.CacheWriteTokens, OutputTokens: a.OutputTokens, ReasoningTokens: a.ReasoningTokens, TotalInputTokens: input, TotalTokens: input + a.OutputTokens, Requests: a.Requests, TTFTMS: a.TTFTMS, LatencyMS: a.LatencyMS, Context: usage.ContextOccupancy{Status: "unknown"}, Breakdown: usage.UnknownBreakdown(), QuotaPools: quotas, DataSource: "cli_stream", UsageGranularity: a.Granularity}
	if input > 0 {
		rate := float64(a.CachedInputTokens) / float64(input)
		result.CacheHitRate = &rate
	}
	s.mu.Lock()
	failure := s.failures[filter.AgentType]
	s.mu.Unlock()
	result.Diagnostic = strings.TrimSpace(strings.Join([]string{failure, s.poller.Diagnostic()}, " "))
	return result, nil
}
func (s *UsageService) Overview(ctx context.Context) (usage.Overview, error) {
	result := usage.Overview{Agents: []usage.AgentSummary{}, ObservedAt: time.Now().UTC()}
	entries, err := s.catalog.Catalog(ctx)
	if err != nil {
		return result, err
	}
	history, err := s.store.HistoricalAgentTypes(ctx)
	if err != nil {
		return result, err
	}
	installed := map[string]agentruntime.CatalogEntry{}
	for _, entry := range entries {
		kind := string(entry.AgentType)
		installed[kind] = entry
		if entry.Available {
			history = append(history, kind)
		}
	}
	slices.Sort(history)
	for _, kind := range slices.Compact(history) {
		item, err := s.summary(ctx, usage.Filter{AgentType: kind})
		if err != nil {
			return result, err
		}
		entry := installed[kind]
		available := entry.Available
		item.Installed = &available
		if entry.DisplayName != "" {
			item.DisplayName = entry.DisplayName
		}
		result.Agents = append(result.Agents, item)
		result.TotalTokens += item.TotalTokens
	}
	return result, nil
}
func (s *UsageService) Capabilities(ctx context.Context, filter usage.Filter) ([]usage.CapabilityUsageItem, error) {
	if err := s.validateAgent(ctx, filter.AgentType); err != nil {
		return nil, err
	}
	if filter.Kind != "" && !map[string]bool{"tool": true, "mcp": true, "skill": true, "rule": true}[filter.Kind] {
		return nil, errors.New("invalid capability kind")
	}
	return s.store.ListCapabilities(ctx, filter)
}
func (s *UsageService) Refresh(ctx context.Context) (usage.Overview, error) {
	if err := s.poller.Refresh(ctx); err != nil {
		return usage.Overview{}, err
	}
	return s.Overview(ctx)
}
func (s *UsageService) validateAgent(ctx context.Context, kind string) error {
	id := agentruntime.AgentType(kind)
	if err := agentruntime.ValidateAgentType(id); err != nil {
		return fmt.Errorf("%w: %w", chatroom.ErrInvalidArgument, err)
	}
	if _, ok := agentruntime.AgentInfo(id); ok {
		return nil
	}
	entries, err := s.catalog.Catalog(ctx)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.AgentType == id {
			return nil
		}
	}
	history, err := s.store.HistoricalAgentTypes(ctx)
	if err != nil {
		return err
	}
	if slices.Contains(history, kind) {
		return nil
	}
	return fmt.Errorf("%w: unknown usage agent %q", chatroom.ErrInvalidArgument, kind)
}

// Idempotency requires a stable producer identity; equal token counts do not
// prove that two independent provider requests are the same occurrence.
func observationIdentity(o TurnObservation) string {
	if o.EventID != "" {
		return "id/" + o.EventID
	}
	if o.Sequence > 0 {
		return "seq/" + strconv.FormatInt(o.Sequence, 10)
	}
	return "occurrence/" + uuid.NewString()
}
func nativeCapabilityIdentity(event agentruntime.NormalizedStreamEvent) bool {
	var raw struct {
		Item struct {
			ID string `json:"id"`
		} `json:"item"`
		Step struct {
			Index *int64 `json:"step_index"`
		} `json:"step_update"`
	}
	if err := json.Unmarshal(event.RawJSON, &raw); err != nil {
		return false
	}
	return raw.Item.ID != "" || raw.Step.Index != nil
}
