package usage_test

import (
	"context"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/domain/usage"
)

func TestQuotaTimeoutRetainsLastSnapshotMarksStaleAndRecovers(t *testing.T) {
	remaining := 65.0
	observed := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	reset := observed.Add(time.Hour)
	value := usage.QuotaPoolSnapshot{ID: "codex-main", Provider: "codex", PoolName: "main", RemainingPercent: &remaining, ResetAt: &reset, ObservedAt: observed}
	calls := 0
	f := newUsageFixture(t, quotaObserverFunc(func(context.Context) ([]usage.QuotaPoolSnapshot, error) {
		calls++
		if calls == 2 {
			return nil, context.DeadlineExceeded
		}
		return []usage.QuotaPoolSnapshot{value}, nil
	}))
	mustUsage(t, f.poller.Refresh(t.Context()))
	mustUsage(t, f.poller.Refresh(t.Context()))
	got, err := f.repo.ListQuotas(t.Context(), "codex")
	mustUsage(t, err)
	if len(got) != 1 || !got[0].Stale || got[0].RemainingPercent == nil || *got[0].RemainingPercent != 65 || got[0].ResetAt == nil || !got[0].ResetAt.Equal(reset) || !got[0].ObservedAt.Equal(observed) || got[0].SourceNote == "" || f.poller.Diagnostic() == "" {
		t.Fatalf("timeout erased or refreshed old quota: %+v diagnostic=%q", got, f.poller.Diagnostic())
	}
	remaining = 55
	value.ObservedAt = observed.Add(time.Minute)
	mustUsage(t, f.poller.Refresh(t.Context()))
	got, err = f.repo.ListQuotas(t.Context(), "codex")
	mustUsage(t, err)
	if got[0].Stale || *got[0].RemainingPercent != 55 || !got[0].ObservedAt.Equal(value.ObservedAt) || f.poller.Diagnostic() != "" {
		t.Fatalf("recovery did not replace stale snapshot: %+v", got)
	}
}

func TestQuotaPartialAndEmptySourcesMarkMissingPoolsStale(t *testing.T) {
	remaining := 70.0
	observed := time.Now().UTC()
	pools := []usage.QuotaPoolSnapshot{
		{ID: "codex-main", Provider: "codex", PoolName: "main", RemainingPercent: &remaining, ObservedAt: observed},
		{ID: "agy-main", Provider: "antigravity", PoolName: "main", RemainingPercent: &remaining, ObservedAt: observed},
	}
	f := newUsageFixture(t, quotaObserverFunc(func(context.Context) ([]usage.QuotaPoolSnapshot, error) { return pools, nil }))
	mustUsage(t, f.poller.Refresh(t.Context()))
	pools = pools[:1]
	mustUsage(t, f.poller.Refresh(t.Context()))
	missing, err := f.repo.ListQuotas(t.Context(), "antigravity")
	mustUsage(t, err)
	if len(missing) != 1 || !missing[0].Stale || !missing[0].ObservedAt.Equal(observed) {
		t.Fatalf("missing provider pool falsely remained fresh: %+v", missing)
	}
	current, err := f.repo.ListQuotas(t.Context(), "codex")
	mustUsage(t, err)
	if len(current) != 1 || current[0].Stale {
		t.Fatalf("present provider pool incorrectly marked stale: %+v", current)
	}
	pools = []usage.QuotaPoolSnapshot{}
	mustUsage(t, f.poller.Refresh(t.Context()))
	all, err := f.repo.ListQuotas(t.Context(), "")
	mustUsage(t, err)
	if len(all) != 2 {
		t.Fatal("empty source removed old snapshots")
	}
	for _, pool := range all {
		if !pool.Stale {
			t.Fatalf("empty source falsely left quota fresh: %+v", pool)
		}
	}
}
