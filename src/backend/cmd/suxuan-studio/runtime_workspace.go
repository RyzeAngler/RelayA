package main

import (
	"log/slog"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/gitinspect"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/sessionfiles"
	servicesqlite "github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/sqlite"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/terminal"
)

func (s *runtimeServices) buildWorkspace(store *servicesqlite.StudioStore, logger *slog.Logger) error {
	s.memory = application.NewSessionMemoryService(store.Rooms, store.Projects, store.Messages, store.Memory)
	composer, err := application.NewTurnContextComposer(store.Consensus, store.Rollovers)
	if err != nil {
		return err
	}
	gate := application.NewRoomAgentGate()
	git := gitinspect.New()
	s.turns, err = application.NewRoomService(application.RoomServiceConfig{Runs: store.Runs, Files: sessionfiles.Store{}, Context: composer, WorkspaceLock: application.NewWorkspaceLock(), Projects: store.Projects, Rooms: store.Rooms, Messages: store.Messages, Gate: gate, Drivers: s.registry, Git: git, Registrar: s.registry, Events: s.events, Observer: s.usage, Clock: wallClock{}, Logger: logger})
	if err != nil {
		return err
	}
	summary, err := application.NewDriverSummaryGenerator(s.registry, s.usage, logger)
	if err != nil {
		return err
	}
	sessions, err := application.NewSessionRolloverService(store.Rollovers, store.Projects, store.Consensus, summary, gate)
	if err != nil {
		return err
	}
	s.workspace, err = application.NewWorkspaceService(store.Projects, store.Rooms, store.Messages, store.Consensus, s.turns, sessions, git, s.events)
	if err != nil {
		return err
	}
	s.terminals, err = application.NewTerminalSessionManager(s.turns, s.registry, terminal.Launcher{}, logger)
	return err
}
