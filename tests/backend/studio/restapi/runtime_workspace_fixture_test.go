package restapi_test

import (
	"context"
	"database/sql"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/planfiles"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/usage"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/inbound/restapi"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/gitinspect"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/projectregister"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/quota"
	repo "github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/sqlite"
	"github.com/suxuan/suxuan/src/backend/studio/platform/eventbus"
)

func completeRuntimeFixture(t *testing.T, db *sql.DB, runtime restapi.Runtime, registry application.StudioDriverRegistry, events *eventbus.Bus, override application.SummaryGenerator) (restapi.Runtime, *application.InMemoryRoomAgentGate) {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	directory := t.TempDir()
	usageStore, err := repo.NewUsageRepository(db)
	if err != nil {
		t.Fatal(err)
	}
	feed := filepath.Join(directory, "quotas.json")
	if err := os.WriteFile(feed, []byte(`{"pools":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	quotaObserver, err := quota.NewFileObserver(feed)
	if err != nil {
		t.Fatal(err)
	}
	poller, err := application.NewQuotaPoller(usageStore, quotaObserver, logger)
	if err != nil {
		t.Fatal(err)
	}
	normalizers, err := usage.NewNormalizerRegistry(map[string]usage.Normalizer{"codex": usage.OpenAINormalizer{}, "deepseek-harness": usage.DeepSeekNormalizer{}, "antigravity": usage.AntigravityNormalizer{}})
	if err != nil {
		t.Fatal(err)
	}
	monitor, err := application.NewUsageService(usageStore, usageStore, poller, normalizers, registry)
	if err != nil {
		t.Fatal(err)
	}
	projects, err := repo.NewProjectsRepository(db)
	if err != nil {
		t.Fatal(err)
	}
	rooms, err := repo.NewRoomsRepository(db)
	if err != nil {
		t.Fatal(err)
	}
	messages, err := repo.NewMessagesRepository(db)
	if err != nil {
		t.Fatal(err)
	}
	consensus, err := repo.NewConsensusRepository(db)
	if err != nil {
		t.Fatal(err)
	}
	rollover, err := repo.NewRolloverRepository(db)
	if err != nil {
		t.Fatal(err)
	}

	composer, err := application.NewPlanContextComposer(consensus, rollover)
	if err != nil {
		t.Fatal(err)
	}
	gate := application.NewRoomAgentGate()
	git := gitinspect.New()
	registrar := projectregister.NewWithConfigPath(filepath.Join(directory, "codex", "config.toml"))
	turns, err := application.NewRoomOrchestrator(application.RoomOrchestratorConfig{PlanContext: composer, WorkspaceLock: application.NewWorkspaceLock(), Projects: projects, Rooms: rooms, Messages: messages, Gate: gate, Drivers: registry, Git: git, Registrar: registrar, Events: events, Observer: monitor, Clock: realClock{}, Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := turns.Shutdown(ctx); err != nil {
			t.Error(err)
		}
	})
	summary, err := application.NewDriverSummaryGenerator(registry, monitor, logger)
	if err != nil {
		t.Fatal(err)
	}
	var summaryGenerator application.SummaryGenerator = summary
	if override != nil {
		summaryGenerator = override
	}
	sessions, err := application.NewSessionRolloverService(rollover, projects, consensus, summaryGenerator, gate)
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := application.NewWorkspaceService(projects, rooms, messages, consensus, turns, sessions, git, events)
	if err != nil {
		t.Fatal(err)
	}
	planRepo, err := repo.NewPlansRepository(db)
	if err != nil {
		t.Fatal(err)
	}
	scheduler := application.NewPlanScheduler(planRepo, turns, planfiles.Store{})
	runtime.Memory = application.NewSessionMemoryService(rooms, projects, messages, repo.NewMemoryRepository(db))
	runtime.Planning = application.NewPlanService(planRepo, rooms, projects, messages, registry, events, scheduler)
	runtime.Scheduler = scheduler
	runtime.Workspace, runtime.Usage, runtime.Diffs = workspace, monitor, git
	return runtime, gate
}
