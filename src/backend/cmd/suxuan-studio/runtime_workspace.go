package main

import (
	"database/sql"
	"log/slog"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/gitinspect"
	servicesqlite "github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/sqlite"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/terminal"
)

func (s *runtimeServices) buildWorkspace(db *sql.DB, logger *slog.Logger) error {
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
	consensus, err := servicesqlite.NewConsensusRepository(db)
	if err != nil {
		return err
	}
	rollovers, err := servicesqlite.NewRolloverRepository(db)
	if err != nil {
		return err
	}

	gate := application.NewRoomAgentGate()
	git := gitinspect.New()
	s.turns, err = application.NewRoomOrchestrator(application.RoomOrchestratorConfig{Projects: projects, Rooms: rooms, Messages: messages, Gate: gate, Drivers: s.registry, Git: git, Registrar: s.registry, Events: s.events, Observer: s.usage, Clock: wallClock{}, Logger: logger})
	if err != nil {
		return err
	}
	summary, err := application.NewDriverSummaryGenerator(s.registry, s.usage, logger)
	if err != nil {
		return err
	}
	sessions, err := application.NewNewSessionService(rollovers, projects, consensus, summary, gate)
	if err != nil {
		return err
	}
	s.workspace, err = application.NewWorkspaceService(projects, rooms, messages, consensus, s.turns, sessions, git, s.events)
	if err != nil {
		return err
	}
	s.reader, err = application.NewStudioReader(projects, rooms, messages, consensus, git)
	if err != nil {
		return err
	}
	s.terminals, err = application.NewTerminalSessionManager(s.turns, s.registry, terminal.Launcher{}, logger)
	return err
}
