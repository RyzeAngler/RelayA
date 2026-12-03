package usage_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/usage"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/sqlite"
	studiodb "github.com/suxuan/suxuan/src/backend/studio/infrastructure/sqlite"
)

type quotaObserverFunc func(context.Context) ([]usage.QuotaPoolSnapshot, error)

func (f quotaObserverFunc) ObserveQuotas(ctx context.Context) ([]usage.QuotaPoolSnapshot, error) {
	return f(ctx)
}

type emptyInventory struct{}

func (emptyInventory) Catalog(context.Context) ([]agentruntime.CatalogEntry, error) { return nil, nil }

type usageFixture struct {
	db      *sql.DB
	repo    *sqlite.UsageRepository
	service *application.UsageService
	poller  *application.QuotaPoller
}

func newUsageFixture(t *testing.T, observer application.QuotaObserver) *usageFixture {
	t.Helper()
	db, err := studiodb.Open(t.Context(), filepath.Join(t.TempDir(), "studio.db"))
	mustUsage(t, err)
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	repo, err := sqlite.NewUsageRepository(db)
	mustUsage(t, err)
	if observer == nil {
		observer = quotaObserverFunc(func(context.Context) ([]usage.QuotaPoolSnapshot, error) { return []usage.QuotaPoolSnapshot{}, nil })
	}
	poller, err := application.NewQuotaPoller(repo, observer, slog.New(slog.NewTextHandler(io.Discard, nil)))
	mustUsage(t, err)
	normalizers, err := usage.NewNormalizerRegistry(map[string]usage.Normalizer{"codex": usage.OpenAINormalizer{}, "antigravity": usage.AntigravityNormalizer{}, "deepseek-harness": usage.DeepSeekNormalizer{}})
	mustUsage(t, err)
	service, err := application.NewUsageService(repo, repo, poller, normalizers, emptyInventory{})
	mustUsage(t, err)
	return &usageFixture{db: db, repo: repo, service: service, poller: poller}
}

func mustUsage(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func observation(kind agentruntime.AgentType, agent, session, execution, granularity string, input, cached, output int64) application.TurnObservation {
	return application.TurnObservation{EventID: "usage", ProjectID: "project", RoomID: "room", RoomAgentID: agent, ExecutionID: execution, ProviderSessionID: session, AgentType: kind, Model: "test-model",
		Event: agentruntime.NormalizedStreamEvent{Type: agentruntime.RawUsage, UsageKind: granularity, RawJSON: json.RawMessage(fmt.Sprintf(`{"usage":{"input_tokens":%d,"cached_input_tokens":%d,"output_tokens":%d}}`, input, cached, output))}}
}

func TestUsageServiceRealSQLiteAgentIsolationAndIdempotentRawUsage(t *testing.T) {
	f := newUsageFixture(t, nil)
	codex := observation(agentruntime.Codex, "codex-agent", "native-one", "turn-one", "turn_aggregate", 100000, 80000, 300)
	mustUsage(t, f.service.Observe(t.Context(), codex))
	mustUsage(t, f.service.Observe(t.Context(), codex))
	deepseek := observation(agentruntime.DeepSeekHarness, "deepseek-agent", "native-two", "turn-one", "single_request", 4000, 1000, 40)
	mustUsage(t, f.service.Observe(t.Context(), deepseek))
	otherProject := codex
	otherProject.ProjectID = "other-project"
	otherProject.RoomAgentID = "other-codex-agent"
	otherProject.ExecutionID = "another-turn"
	mustUsage(t, f.service.Observe(t.Context(), otherProject))
	got, err := f.service.Summary(t.Context(), usage.Filter{AgentType: "codex", ProjectID: "project", RoomAgentID: "codex-agent"})
	mustUsage(t, err)
	if got.Requests != 1 || got.UncachedInputTokens != 20000 || got.CachedInputTokens != 80000 || got.TotalInputTokens != 100000 || got.TotalTokens != 100300 {
		t.Fatalf("dedup or agent/project filter failed: %+v", got)
	}
	if got.Context.Status != "unknown" || got.Context.Percent != nil || got.EstimatedCostUSD != nil || got.TPS != nil || got.TTFTMS != nil {
		t.Fatalf("summary fabricated unavailable telemetry: %+v", got)
	}
	if got.CacheHitRate == nil || *got.CacheHitRate != 0.8 || len(got.Breakdown) != 10 {
		t.Fatalf("known cache/unknown context were not separated: %+v", got)
	}
	other, err := f.service.Summary(t.Context(), usage.Filter{AgentType: "deepseek-harness"})
	mustUsage(t, err)
	if other.TotalTokens != 4040 || other.CachedInputTokens != 1000 || other.Requests != 1 {
		t.Fatalf("other agent data mixed: %+v", other)
	}
	// The same provider payload in a different execution is a distinct turn.
	codex.ExecutionID = "turn-two"
	mustUsage(t, f.service.Observe(t.Context(), codex))
	got, err = f.service.Summary(t.Context(), usage.Filter{AgentType: "codex", RoomAgentID: "codex-agent"})
	mustUsage(t, err)
	if got.Requests != 2 || got.TotalTokens != 200600 {
		t.Fatalf("distinct turns collapsed: %+v", got)
	}
	overview, err := f.service.Overview(t.Context())
	mustUsage(t, err)
	if len(overview.Agents) != 2 || overview.TotalTokens != 304940 {
		t.Fatalf("agent overview did not aggregate isolated sources: %+v", overview)
	}
}

func TestAntigravityReplayAfter9200DoesNotRecountOrRejectPrior4500(t *testing.T) {
	f := newUsageFixture(t, nil)
	first := observation(agentruntime.Antigravity, "agy-agent", "native-fixed", "first", "session_cumulative", 4500, 0, 0)
	second := observation(agentruntime.Antigravity, "agy-agent", "native-fixed", "second", "session_cumulative", 9200, 0, 0)
	mustUsage(t, f.service.Observe(t.Context(), first))
	mustUsage(t, f.service.Observe(t.Context(), second))
	var delta int64
	mustUsage(t, f.db.QueryRow(`SELECT uncached_input_tokens FROM usage_records WHERE execution_id=?`, "agy-agent/native-fixed/second").Scan(&delta))
	if delta != 4700 {
		t.Fatalf("second cumulative delta=%d, want4700", delta)
	}
	mustUsage(t, f.service.Observe(t.Context(), first))
	mustUsage(t, f.service.Observe(t.Context(), second))
	step := second
	step.ExecutionID = "step-report"
	step.Event.UsageKind = "step_reported"
	mustUsage(t, f.service.Observe(t.Context(), step))
	got, err := f.service.Summary(t.Context(), usage.Filter{AgentType: "antigravity"})
	mustUsage(t, err)
	if got.TotalInputTokens != 9200 || got.Requests != 2 || got.Context.Status != "unknown" {
		t.Fatalf("duplicate/step result was counted twice: %+v", got)
	}
	decreased := observation(agentruntime.Antigravity, "agy-agent", "native-fixed", "third", "session_cumulative", 9000, 0, 0)
	if err := f.service.Observe(t.Context(), decreased); err == nil {
		t.Fatal("native cumulative counter decrease was silently accepted")
	}
	mustUsage(t, f.service.Observe(t.Context(), step))
	got, err = f.service.Summary(t.Context(), usage.Filter{AgentType: "antigravity"})
	mustUsage(t, err)
	if got.Diagnostic == "" || got.TotalInputTokens != 9200 {
		t.Fatalf("skipped step cleared accounting failure or changed totals: %+v", got)
	}
	reset := observation(agentruntime.Antigravity, "agy-agent", "new-native", "new-first", "session_cumulative", 1500, 0, 0)
	mustUsage(t, f.service.Observe(t.Context(), reset))
	got, err = f.service.Summary(t.Context(), usage.Filter{AgentType: "antigravity"})
	mustUsage(t, err)
	if got.TotalInputTokens != 10700 {
		t.Fatalf("new native session reused old cumulative baseline: %+v", got)
	}
}

func TestCumulativeUsagePrefixEscapesSQLWildcards(t *testing.T) {
	f := newUsageFixture(t, nil)
	a := observation(agentruntime.Antigravity, "agent_%", "session_1", "one", "session_cumulative", 4500, 0, 0)
	b := observation(agentruntime.Antigravity, "agent_XX", "session_1", "one", "session_cumulative", 12000, 0, 0)
	mustUsage(t, f.service.Observe(t.Context(), a))
	mustUsage(t, f.service.Observe(t.Context(), b))
	a.ExecutionID = "two"
	a.Event.RawJSON = json.RawMessage(`{"usage":{"input_tokens":9200,"output_tokens":0}}`)
	mustUsage(t, f.service.Observe(t.Context(), a))
	got, err := f.service.Summary(t.Context(), usage.Filter{AgentType: "antigravity", RoomAgentID: "agent_%"})
	mustUsage(t, err)
	if got.TotalInputTokens != 9200 || got.Requests != 2 {
		t.Fatalf("SQL wildcard agent prefix crossed native agents: %+v", got)
	}
}

func TestConcurrentUsageReplayIsAtomicAndDuplicateDoesNotClearFailure(t *testing.T) {
	f := newUsageFixture(t, nil)
	event := observation(agentruntime.Codex, "agent", "session", "execution", "turn_aggregate", 1000, 200, 50)
	var group sync.WaitGroup
	results := make(chan error, 20)
	for range 20 {
		group.Add(1)
		go func() { defer group.Done(); results <- f.service.Observe(t.Context(), event) }()
	}
	group.Wait()
	close(results)
	for err := range results {
		mustUsage(t, err)
	}
	got, err := f.service.Summary(t.Context(), usage.Filter{AgentType: "codex"})
	mustUsage(t, err)
	if got.Requests != 1 || got.TotalTokens != 1050 {
		t.Fatalf("concurrent duplicate accounting was not atomic: %+v", got)
	}
	bad := event
	bad.ExecutionID = "invalid-counter"
	bad.Event.RawJSON = json.RawMessage(`{"usage":{"input_tokens":-1}}`)
	if err := f.service.Observe(t.Context(), bad); err == nil {
		t.Fatal("invalid observation accepted")
	}
	mustUsage(t, f.service.Observe(t.Context(), event))
	got, err = f.service.Summary(t.Context(), usage.Filter{AgentType: "codex"})
	mustUsage(t, err)
	if got.Diagnostic == "" {
		t.Fatal("idempotent no-op replay falsely cleared an unresolved accounting failure")
	}
}
