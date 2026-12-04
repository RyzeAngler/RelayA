package main

import (
	"context"
	"database/sql"
	"log/slog"
	"os"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/drivers"
	daemonprocess "github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/process"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/procscan"
	servicesqlite "github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/sqlite"
	"github.com/suxuan/suxuan/src/backend/studio/platform/eventbus"
)

type wallClock struct{}

func (wallClock) Now() time.Time { return time.Now() }

type runtimeServices struct {
	memory     *application.SessionMemoryService
	supervisor *application.DaemonSupervisor
	registry   *drivers.DiscoveredDriverRegistry
	events     *eventbus.Bus
	workspace  *application.WorkspaceService
	turns      *application.RoomOrchestrator
	terminals  *application.TerminalSessionManager
	planning   *application.PlanService
	scheduler  *application.PlanScheduler
	usage      *application.UsageService
	poller     *application.QuotaPoller
}

func buildRuntime(ctx context.Context, db *sql.DB, logger *slog.Logger, cfg config) (runtimeServices, error) {
	services := runtimeServices{}
	store, err := servicesqlite.NewServicesRepository(db)
	if err != nil {
		return services, err
	}
	runner, err := daemonprocess.NewRunner(2*time.Second, 10*time.Second)
	if err != nil {
		return services, err
	}
	scanner, err := procscan.NewDefault()
	if err != nil {
		return services, err
	}
	services.events, err = eventbus.New(128, logger)
	if err != nil {
		return services, err
	}
	services.supervisor, err = application.NewDaemonSupervisor(store, runner, scanner, services.events, wallClock{}, logger)
	if err != nil {
		return services, err
	}
	services.registry, err = drivers.NewDiscoveredRegistry(ctx, drivers.CommandConfig{UserAdapterDir: cfg.userAdapterDir, BundledAdapterDir: cfg.bundledAdapterDir, ThreadSource: os.Getenv("SUXUAN_STUDIO_THREAD_SOURCE")})
	if err != nil {
		return services, err
	}
	if err = services.buildUsage(db, logger); err != nil {
		return services, err
	}
	err = services.buildWorkspace(ctx, db, logger)
	return services, err
}
