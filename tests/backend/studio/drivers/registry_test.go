package drivers_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/drivers"
)

func TestRegistryPreservesRegistrationOrderAndRejectsDuplicates(t *testing.T) {
	t.Parallel()
	codex, _ := fixtureDriver(t, "codex", "success")
	agy, _ := fixtureDriver(t, "antigravity", "success")
	registry, err := drivers.NewRegistry(codex, agy)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := registry.Catalog(t.Context())
	if err != nil || len(entries) != 2 || entries[0].AgentType != agentruntime.Codex || entries[1].AgentType != agentruntime.Antigravity || !entries[0].Available || !entries[1].Available {
		t.Fatalf("catalog entries = %+v, err = %v", entries, err)
	}
	if got, err := registry.Lookup(agentruntime.Codex); err != nil || got != codex {
		t.Fatalf("lookup = %v, %v", got, err)
	}
	if _, err := registry.Lookup("unsupported"); err == nil {
		t.Fatal("missing driver lookup succeeded")
	}
	if _, err := drivers.NewRegistry(codex, codex); err == nil {
		t.Fatal("duplicate driver accepted")
	}
	var absent *drivers.CodexDriver
	if _, err := drivers.NewRegistry(absent); err == nil {
		t.Fatal("nil driver accepted")
	}
}

func TestDriverCatalogReportsMissingAndProbeFailureHonestly(t *testing.T) {
	t.Parallel()
	for _, provider := range []string{"codex", "antigravity"} {
		t.Run(provider, func(t *testing.T) {
			t.Parallel()
			driver, _ := fixtureDriver(t, provider, "version_error")
			entry, err := driver.Describe(t.Context())
			if err != nil || entry.Available || entry.Diagnostic == "" || entry.InstallHint == "" || entry.VisibilityBoundary == "" {
				t.Fatalf("failed-probe entry = %+v, err = %v", entry, err)
			}
			missing, err := drivers.NewAntigravity(drivers.CommandConfig{Executable: filepath.Join(t.TempDir(), "missing-agy")})
			if err != nil {
				t.Fatal(err)
			}
			entry, err = missing.Describe(t.Context())
			if err != nil || entry.Available || entry.Executable != "" || entry.Diagnostic == "" {
				t.Fatalf("missing-command entry = %+v, err = %v", entry, err)
			}
		})
	}
}

func TestCatalogCancellationIsNotReportedAsMissingCLI(t *testing.T) {
	t.Parallel()
	driver, _ := fixtureDriver(t, "codex", "success")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := driver.Describe(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("catalog swallowed cancellation: %v", err)
	}
}
