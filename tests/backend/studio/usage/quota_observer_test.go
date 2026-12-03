package usage_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/quota"
)

func TestQuotaFileObserverReadsOnlyExplicitLocalSourceWithoutChangingIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "quota-source.json")
	source := []byte(`{"pools":[{"provider":"codex","pool_name":"five-hour","remaining_percent":65,"reset_at":"2026-11-27T15:00:00Z","observed_at":"2026-11-27T12:00:00Z"}]}`)
	mustUsage(t, os.WriteFile(path, source, 0o600))
	observer, err := quota.NewFileObserver(path)
	mustUsage(t, err)
	first, err := observer.ObserveQuotas(t.Context())
	mustUsage(t, err)
	second, err := observer.ObserveQuotas(t.Context())
	mustUsage(t, err)
	if len(first) != 1 || first[0].ID == "" || first[0].ID != second[0].ID || first[0].Stale || first[0].SourceNote == "" || first[0].RemainingPercent == nil || *first[0].RemainingPercent != 65 {
		t.Fatalf("quota source projection=%+v", first)
	}
	after, err := os.ReadFile(path)
	mustUsage(t, err)
	if !bytes.Equal(source, after) {
		t.Fatal("read-only quota observer changed the source file")
	}
}

func TestQuotaFileObserverRejectsMissingMalformedAndInvalidPoolSources(t *testing.T) {
	if _, err := quota.NewFileObserver("relative.json"); err == nil {
		t.Fatal("relative quota path accepted")
	}
	unconfigured, err := quota.NewFileObserver("")
	mustUsage(t, err)
	if _, err := unconfigured.ObserveQuotas(t.Context()); err == nil {
		t.Fatal("unconfigured observer fabricated an available source")
	}
	for _, source := range []string{`not JSON`, `{"pools":[],"unexpected":true}`, `{"pools":[{"provider":"codex","pool_name":"main","remaining_percent":100.1}]}`, `{"pools":[{"provider":"codex","pool_name":"main","remaining_percent":-0.1}]}`, `{"pools":[{"provider":"codex","pool_name":"main"}]}`, `{"pools":[]} {}`} {
		path := filepath.Join(t.TempDir(), "quota.json")
		mustUsage(t, os.WriteFile(path, []byte(source), 0o600))
		observer, err := quota.NewFileObserver(path)
		mustUsage(t, err)
		if _, err := observer.ObserveQuotas(t.Context()); err == nil {
			t.Fatalf("invalid quota feed accepted: %s", source)
		}
	}
}
