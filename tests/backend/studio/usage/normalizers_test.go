package usage_test

import (
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/domain/usage"
)

func TestProviderNormalizationUsesInclusiveAndExclusiveCacheCorrectly(t *testing.T) {
	for _, test := range []struct {
		name            string
		normalizer      usage.Normalizer
		report          usage.Report
		uncached, total int64
		percent         float64
	}{
		{"OpenAI inclusive cache", usage.OpenAINormalizer{}, usage.Report{Counters: usage.Counters{Input: 100000, Cached: 80000}, Granularity: "single_request", ContextLimit: 200000}, 20000, 100000, 50},
		{"DeepSeek inclusive cache", usage.DeepSeekNormalizer{}, usage.Report{Counters: usage.Counters{Input: 100000, Cached: 80000}, Granularity: "single_request", ContextLimit: 200000}, 20000, 100000, 50},
		{"Anthropic exclusive cache", usage.AnthropicNormalizer{}, usage.Report{Counters: usage.Counters{Input: 20000, Cached: 80000, CacheWrite: 10000}, Granularity: "single_request", ContextLimit: 200000}, 20000, 110000, 55},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := test.normalizer.Normalize(test.report, usage.Counters{})
			if err != nil {
				t.Fatal(err)
			}
			if got.UncachedInputTokens != test.uncached || got.TotalInputTokens != test.total || got.Context.Status != "exact" || got.Context.Percent == nil || *got.Context.Percent != test.percent || got.Context.Tokens == nil || *got.Context.Tokens != test.total {
				t.Fatalf("normalization = %+v, context %+v", got, got.Context)
			}
		})
	}
}

func TestAggregateAndUnknownLimitNeverInventContextOccupancy(t *testing.T) {
	for _, report := range []usage.Report{
		{Counters: usage.Counters{Input: 100000, Cached: 80000}, Granularity: "turn_aggregate", ContextLimit: 200000},
		{Counters: usage.Counters{Input: 100000, Cached: 80000}, Granularity: "session_delta", ContextLimit: 200000},
		{Counters: usage.Counters{Input: 100000, Cached: 80000}, Granularity: "single_request"},
	} {
		got, err := (usage.OpenAINormalizer{}).Normalize(report, usage.Counters{})
		if err != nil {
			t.Fatal(err)
		}
		if got.Context.Status != "unknown" || got.Context.Tokens != nil || got.Context.LimitTokens != nil || got.Context.Percent != nil {
			t.Fatalf("aggregate/unknown source fabricated context: %+v", got.Context)
		}
	}
	breakdown := usage.UnknownBreakdown()
	seen := make(map[string]bool)
	if len(breakdown) != 10 {
		t.Fatalf("breakdown categories=%d", len(breakdown))
	}
	for _, item := range breakdown {
		if item.Tokens != nil || seen[item.Category] {
			t.Fatalf("breakdown fabricated tokens or repeated a category: %+v", breakdown)
		}
		seen[item.Category] = true
	}
}

func TestAntigravity4500To9200Is4700AndCounterResetIsAnError(t *testing.T) {
	first, err := (usage.AntigravityNormalizer{}).Normalize(usage.Report{Counters: usage.Counters{Input: 4500}, Granularity: "session_cumulative", ContextLimit: 200000}, usage.Counters{})
	if err != nil {
		t.Fatal(err)
	}
	second, err := (usage.AntigravityNormalizer{}).Normalize(usage.Report{Counters: usage.Counters{Input: 9200}, Granularity: "session_cumulative", ContextLimit: 200000}, usage.Counters{Input: first.TotalInputTokens})
	if err != nil {
		t.Fatal(err)
	}
	if second.TotalInputTokens != 4700 || second.Granularity != "session_delta" || second.Context.Status != "unknown" || second.Context.Percent != nil {
		t.Fatalf("session delta = %+v", second)
	}
	for _, report := range []usage.Report{{Counters: usage.Counters{Input: 4000}, Granularity: "session_cumulative"}, {Counters: usage.Counters{Input: 10000, Cached: 100}, Granularity: "session_cumulative"}, {Counters: usage.Counters{Input: 10000}, Granularity: "single_request"}} {
		_, err := (usage.AntigravityNormalizer{}).Normalize(report, usage.Counters{Input: 9200, Cached: 200})
		if err == nil {
			t.Fatalf("accepted reset/incompatible cumulative report: %+v", report)
		}
	}
}

func TestNormalizerRejectsInvalidCountersAndUnsupportedProvider(t *testing.T) {
	for _, counters := range []usage.Counters{{Input: -1}, {Input: 1, Cached: 2}, {Input: 1, Output: -1}, {Input: 1, CacheWrite: -1}, {Input: 1, Reasoning: -1}} {
		if _, err := (usage.DeepSeekNormalizer{}).Normalize(usage.Report{Counters: counters}, usage.Counters{}); err == nil {
			t.Fatalf("accepted invalid counters: %+v", counters)
		}
	}
	registry, err := usage.NewNormalizerRegistry(map[string]usage.Normalizer{"codex": usage.OpenAINormalizer{}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Normalize("unsupported", usage.Report{}, usage.Counters{}); err == nil {
		t.Fatal("unknown provider silently used another provider's token semantics")
	}
}
