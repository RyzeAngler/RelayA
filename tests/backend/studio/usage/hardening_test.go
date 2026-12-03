package usage_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/usage"
)

func TestUsageCacheWriteTotalsAndMixedGranularityAreExplicit(t *testing.T) {
	f := newUsageFixture(t, nil)
	record := usage.Record{ID: "cache-write", Provider: "codex", ProjectID: "project", RoomAgentID: "agent",
		CreatedAt: time.Now(), Usage: usage.NormalizedUsage{UncachedInputTokens: 20, CachedInputTokens: 80,
			CacheWriteTokens: 10, OutputTokens: 7, Granularity: "single_request"}}
	mustUsage(t, f.repo.SaveUsage(t.Context(), record))
	summary, err := f.service.Summary(t.Context(), usage.Filter{AgentType: "codex"})
	mustUsage(t, err)
	if summary.TotalInputTokens != 110 || summary.TotalTokens != 117 || summary.CacheHitRate == nil || *summary.CacheHitRate != float64(80)/110 || summary.UsageGranularity != "single_request" {
		t.Fatalf("cache writes omitted from totals or denominator: %+v", summary)
	}
	overview, err := f.service.Overview(t.Context())
	mustUsage(t, err)
	if overview.TotalTokens != 117 {
		t.Fatalf("overview omitted cache writes: %+v", overview)
	}
	record.ID, record.Usage.Granularity = "aggregate", "turn_aggregate"
	mustUsage(t, f.repo.SaveUsage(t.Context(), record))
	summary, err = f.service.Summary(t.Context(), usage.Filter{AgentType: "codex"})
	mustUsage(t, err)
	if summary.UsageGranularity != "mixed" || summary.TotalTokens != 234 {
		t.Fatalf("mixed source chosen by lexical MAX: %+v", summary)
	}
}

func TestIdenticalUsageAndToolsNeedStableOccurrenceIdentityForDedup(t *testing.T) {
	f := newUsageFixture(t, nil)
	event := observation(agentruntime.Codex, "agent", "native", "execution", "single_request", 100, 20, 5)
	event.EventID = ""
	for range 2 {
		mustUsage(t, f.service.Observe(t.Context(), event))
	}
	event.Sequence = 7
	for range 2 {
		mustUsage(t, f.service.Observe(t.Context(), event))
	}
	event.Sequence = 8
	mustUsage(t, f.service.Observe(t.Context(), event))
	event.EventID = "transport-event"
	for range 2 {
		mustUsage(t, f.service.Observe(t.Context(), event))
	}
	summary, err := f.service.Summary(t.Context(), usage.Filter{AgentType: "codex"})
	mustUsage(t, err)
	if summary.Requests != 5 || summary.TotalTokens != 525 {
		t.Fatalf("independent identical calls collapsed or stable replay counted: %+v", summary)
	}
	event.EventID, event.Sequence = "", 0
	event.Event = agentruntime.NormalizedStreamEvent{Type: agentruntime.ToolStep, CapabilityKind: "tool", Name: "read", RawJSON: json.RawMessage(`{"type":"completed"}`)}
	for range 2 {
		mustUsage(t, f.service.Observe(t.Context(), event))
	}
	event.Sequence = 9
	for range 2 {
		mustUsage(t, f.service.Observe(t.Context(), event))
	}
	items, err := f.service.Capabilities(t.Context(), usage.Filter{AgentType: "codex"})
	mustUsage(t, err)
	if len(items) != 1 || items[0].CallCount != 3 {
		t.Fatalf("identical tools miscounted: %+v", items)
	}
}
