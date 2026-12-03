package restapi_test

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/inbound/restapi"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/drivers"
	daemonprocess "github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/process"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/procscan"
	servicesqlite "github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/sqlite"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/sqlite"
	"github.com/suxuan/suxuan/src/backend/studio/platform/eventbus"
)

type realClock struct{}

func (realClock) Now() time.Time { return time.Now() }

func runtimeFixture(t *testing.T) restapi.Runtime {
	t.Helper()
	return runtimeFixtureWithCapacity(t, 64)
}

func runtimeFixtureWithCapacity(t *testing.T, capacity int) restapi.Runtime {
	runtime, _ := runtimeFixtureState(t, capacity)
	return runtime
}
func runtimeFixtureState(t *testing.T, capacity int) (restapi.Runtime, *application.InMemoryRoomAgentGate) {
	return runtimeFixtureStateWithSummary(t, capacity, nil)
}
func runtimeFixtureStateWithSummary(t *testing.T, capacity int, summary application.SummaryGenerator) (restapi.Runtime, *application.InMemoryRoomAgentGate) {
	t.Helper()
	return runtimeFixtureWithCodex(t, capacity, summary, drivers.CommandConfig{Executable: filepath.Join(t.TempDir(), "missing-codex")})
}

func runtimeFixtureWithCodex(t *testing.T, capacity int, summary application.SummaryGenerator, command drivers.CommandConfig) (restapi.Runtime, *application.InMemoryRoomAgentGate) {
	t.Helper()
	return runtimeFixtureWithCommands(t, capacity, summary, command, drivers.CommandConfig{Executable: filepath.Join(t.TempDir(), "missing-agy")})
}

func runtimeFixtureWithCommands(t *testing.T, capacity int, summary application.SummaryGenerator, command, agCommand drivers.CommandConfig) (restapi.Runtime, *application.InMemoryRoomAgentGate) {
	t.Helper()
	db, err := sqlite.Open(t.Context(), filepath.Join(t.TempDir(), "studio.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	store, err := servicesqlite.NewServicesRepository(db)
	if err != nil {
		t.Fatal(err)
	}
	runner, err := daemonprocess.NewRunner(100*time.Millisecond, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	scanner, err := procscan.New(map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	events, err := eventbus.New(capacity, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	supervisor, err := application.NewDaemonSupervisor(store, runner, scanner, events, realClock{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := supervisor.Shutdown(ctx); err != nil {
			t.Error(err)
		}
	})
	codex, err := drivers.NewCodex(command)
	if err != nil {
		t.Fatal(err)
	}
	agy, err := drivers.NewAntigravity(agCommand)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := drivers.NewRegistry(codex, agy)
	if err != nil {
		t.Fatal(err)
	}
	runtime := restapi.Runtime{Catalog: registry, Services: supervisor, Events: events}
	return completeRuntimeFixture(t, db, runtime, registry, events, summary)
}
