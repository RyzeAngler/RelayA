package usage_test

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/usage"
)

func nativeAntigravityResults(t *testing.T) []json.RawMessage {
	t.Helper()
	// These cumulative result counters were observed in three real CLI rounds.
	data, err := os.ReadFile("testdata/antigravity-native-results.json")
	mustUsage(t, err)
	var results []json.RawMessage
	mustUsage(t, json.Unmarshal(data, &results))
	if len(results) != 3 {
		t.Fatalf("native result rounds=%d, want3", len(results))
	}
	return results
}

func TestAntigravityNativeThreeRoundsUseExclusiveCacheDeltas(t *testing.T) {
	previous := usage.Counters{}
	wantInput := []int64{12074, 2590, 2576}
	wantCache := []int64{0, 12075, 13474}
	wantOutput := []int64{1308, 209, 86}
	for i, raw := range nativeAntigravityResults(t) {
		report, err := usage.ParseReport(raw, "session_cumulative")
		mustUsage(t, err)
		got, err := (usage.AntigravityNormalizer{}).Normalize(report, previous)
		mustUsage(t, err)
		if got.UncachedInputTokens != wantInput[i] || got.CachedInputTokens != wantCache[i] || got.OutputTokens != wantOutput[i] || got.TotalInputTokens != wantInput[i]+wantCache[i] {
			t.Fatalf("round%d normalized=%+v", i+1, got)
		}
		if got.Context.Status != "unknown" || got.Context.Percent != nil {
			t.Fatalf("cumulative report invented request occupancy: %+v", got.Context)
		}
		previous = report.Counters
	}
}

func TestAntigravityNativeThreeRoundsSQLiteTotalsAndReplay(t *testing.T) {
	f := newUsageFixture(t, nil)
	wantCache := []int64{0, 12075, 13474}
	for i, raw := range nativeAntigravityResults(t) {
		event := observation(agentruntime.Antigravity, "native-agy", "fixed-session", fmt.Sprintf("round-%d", i+1), "session_cumulative", 0, 0, 0)
		event.Event.RawJSON = raw
		mustUsage(t, f.service.Observe(t.Context(), event))
		var cached int64
		mustUsage(t, f.db.QueryRow(`SELECT cached_input_tokens FROM usage_records WHERE execution_id=?`, fmt.Sprintf("native-agy/fixed-session/round-%d", i+1)).Scan(&cached))
		if cached != wantCache[i] {
			t.Fatalf("round%d cache delta=%d, want%d", i+1, cached, wantCache[i])
		}
	}
	for i, raw := range nativeAntigravityResults(t) {
		event := observation(agentruntime.Antigravity, "native-agy", "fixed-session", fmt.Sprintf("round-%d", i+1), "session_cumulative", 0, 0, 0)
		event.Event.RawJSON = raw
		mustUsage(t, f.service.Observe(t.Context(), event))
	}
	got, err := f.service.Summary(t.Context(), usage.Filter{AgentType: "antigravity"})
	mustUsage(t, err)
	if got.UncachedInputTokens != 17240 || got.CachedInputTokens != 25549 || got.TotalInputTokens != 42789 || got.OutputTokens != 1603 || got.TotalTokens != 44392 || got.Requests != 3 || got.Diagnostic != "" {
		t.Fatalf("native cumulative totals or idempotent replay failed: %+v", got)
	}
	previous, err := f.repo.CumulativeUsage(t.Context(), "native-agy/fixed-session/")
	mustUsage(t, err)
	if previous.Input != 17240 || previous.Cached != 25549 || previous.Output != 1603 {
		t.Fatalf("repository did not restore native exclusive counters: %+v", previous)
	}
}
