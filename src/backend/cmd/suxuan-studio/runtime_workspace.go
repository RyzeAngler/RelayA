package main

import (
	"context"
	"database/sql"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/planfiles"
	"log/slog"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/gitinspect"
	servicesqlite "github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/sqlite"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/terminal"
)

func (s *runtimeServices) buildWorkspace(ctx context.Context, db *sql.DB, logger *slog.Logger) error {
	projects, err := servicesqlite.NewProjectsRepository(db)
	if err != nil {
		return err
	}
	rooms, err := servicesqlite.NewRoomsRepository(db)
	if err != nil {
		return err
	}
	messages, err := servicesqlite.NewMessagesRepository(db)
	if err != nil {
		return err
	}
	s.memory = application.NewSessionMemoryService(rooms, projects, messages, servicesqlite.NewMemoryRepository(db))
	consensus, err := servicesqlite.NewConsensusRepository(db)
	if err != nil {
		return err
	}
	rollovers, err := servicesqlite.NewRolloverRepository(db)
	if err != nil {
		return err
	}

	composer, err := application.NewPlanContextComposer(consensus, rollovers)
	if err != nil {
		return err
	}
	gate := application.NewRoomAgentGate()
	git := gitinspect.New()
	s.turns, err = application.NewRoomOrchestrator(application.RoomOrchestratorConfig{PlanContext: composer, WorkspaceLock: application.NewWorkspaceLock(), Projects: projects, Rooms: rooms, Messages: messages, Gate: gate, Drivers: s.registry, Git: git, Registrar: s.registry, Events: s.events, Observer: s.usage, Clock: wallClock{}, Logger: logger})
	if err != nil {
		return err
	}
	summary, err := application.NewDriverSummaryGenerator(s.registry, s.usage, logger)
	if err != nil {
		return err
	}
	sessions, err := application.NewSessionRolloverService(rollovers, projects, consensus, summary, gate)
	if err != nil {
		return err
	}
	s.workspace, err = application.NewWorkspaceService(projects, rooms, messages, consensus, s.turns, sessions, git, s.events)
	if err != nil {
		return err
	}
	plans, err := servicesqlite.NewPlansRepository(db)
	if err != nil {
		return err
	}
	if err := plans.RecoverInterruptedPlans(ctx); err != nil {
		return err
	}
	s.scheduler = application.NewPlanScheduler(plans, s.turns, planfiles.Store{})
	s.planning = application.NewPlanService(plans, rooms, projects, messages, s.registry, s.events, s.scheduler)
	s.terminals, err = application.NewTerminalSessionManager(s.turns, s.registry, terminal.Launcher{}, logger)
	return err
}
