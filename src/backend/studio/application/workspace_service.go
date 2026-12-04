package application

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

// WorkspaceService coordinates durable workspace changes without exposing SQL.
type WorkspaceService struct {
	ProjectStore
	RoomStore
	MessageStore
	ConsensusStore
	turns     *RoomOrchestrator
	sessions  *SessionRolloverService
	git       GitInspector
	registrar NativeProjectRegistrar
	events    RoomEvents
	lifecycle sync.Map
}

func NewWorkspaceService(projects ProjectStore, rooms RoomStore, messages MessageStore, consensus ConsensusStore, turns *RoomOrchestrator, sessions *SessionRolloverService, git GitInspector, events RoomEvents) (*WorkspaceService, error) {
	if projects == nil || rooms == nil || messages == nil || consensus == nil || turns == nil || sessions == nil || git == nil || events == nil {
		return nil, errors.New("workspace service dependencies are required")
	}
	return &WorkspaceService{ProjectStore: projects, RoomStore: rooms, MessageStore: messages, ConsensusStore: consensus, turns: turns, sessions: sessions, git: git, registrar: turns.config.Registrar, events: events}, nil
}
func (s *WorkspaceService) CreateProject(ctx context.Context, project chatroom.Project) (chatroom.Project, error) {
	if !filepath.IsAbs(project.RootPath) {
		return project, fmt.Errorf("%w: project directory must be absolute", chatroom.ErrInvalidArgument)
	}
	snapshot, err := s.git.Snapshot(ctx, project.RootPath)
	if err != nil && !errors.Is(err, chatroom.ErrNotGitRepository) {
		return project, fmt.Errorf("%w: 无法检查项目目录: %w", chatroom.ErrInvalidArgument, err)
	}
	project.IsGitRepo = err == nil
	project.GitBranch = ""
	if project.IsGitRepo {
		project.GitBranch = snapshot.Branch
	}
	return s.ProjectStore.CreateProject(ctx, project)
}
func (s *WorkspaceService) DeleteProject(ctx context.Context, id string) error {
	lock := s.projectLifecycle(id)
	if !lock.TryLock() {
		return chatroom.ErrAgentBusy
	}
	defer lock.Unlock()
	if _, err := s.GetProject(ctx, id); err != nil {
		return err
	}
	rooms, err := s.ListRooms(ctx, id)
	if err != nil {
		return err
	}
	ids := []string{}
	for _, room := range rooms {
		agents, err := s.ListRoomAgents(ctx, room.ID)
		if err != nil {
			return err
		}
		for _, agent := range agents {
			ids = append(ids, agent.ID)
		}
	}
	return s.turns.WithIdleAgents(ctx, ids, func() error { return s.ProjectStore.DeleteProject(ctx, id) })
}
func (s *WorkspaceService) projectLifecycle(id string) *sync.RWMutex {
	value, _ := s.lifecycle.LoadOrStore(id, new(sync.RWMutex))
	return value.(*sync.RWMutex)
}
func (s *WorkspaceService) roomLifecycle(ctx context.Context, id string) (*sync.RWMutex, error) {
	room, err := s.GetRoom(ctx, id)
	if err != nil {
		return nil, err
	}
	return s.projectLifecycle(room.ProjectID), nil
}
func (s *WorkspaceService) agentLifecycle(ctx context.Context, id string) (*sync.RWMutex, error) {
	agent, err := s.GetRoomAgent(ctx, id)
	if err != nil {
		return nil, err
	}
	return s.roomLifecycle(ctx, agent.RoomID)
}
func (s *WorkspaceService) DeleteRoom(ctx context.Context, id string) error {
	lock, err := s.roomLifecycle(ctx, id)
	if err != nil {
		return err
	}
	if !lock.TryLock() {
		return chatroom.ErrAgentBusy
	}
	defer lock.Unlock()
	agents, err := s.ListRoomAgents(ctx, id)
	if err != nil {
		return err
	}
	ids := []string{}
	for _, agent := range agents {
		ids = append(ids, agent.ID)
	}
	return s.turns.WithIdleAgents(ctx, ids, func() error { return s.RoomStore.DeleteRoom(ctx, id) })
}
func (s *WorkspaceService) DeleteRoomAgent(ctx context.Context, id string) error {
	lock, err := s.agentLifecycle(ctx, id)
	if err != nil {
		return err
	}
	if !lock.TryLock() {
		return chatroom.ErrAgentBusy
	}
	defer lock.Unlock()
	return s.turns.WithIdleAgents(ctx, []string{id}, func() error { return s.RoomStore.DeleteRoomAgent(ctx, id) })
}
func (s *WorkspaceService) PostMessage(ctx context.Context, id string, input PostMessageRequest) (chatroom.RoomMessage, error) {
	lock, err := s.roomLifecycle(ctx, id)
	if err != nil {
		return chatroom.RoomMessage{}, err
	}
	lock.RLock()
	defer lock.RUnlock()
	return s.turns.PostMessage(ctx, id, input)
}
func (s *WorkspaceService) CancelRoom(ctx context.Context, id string) error {
	return s.turns.CancelRoom(ctx, id)
}
func (s *WorkspaceService) CancelAgent(ctx context.Context, id string) error {
	return s.turns.CancelAgent(ctx, id)
}
func (s *WorkspaceService) NewSession(ctx context.Context, id string) (SessionRolloverResult, error) {
	lock, err := s.agentLifecycle(ctx, id)
	if err != nil {
		return SessionRolloverResult{}, err
	}
	lock.RLock()
	defer lock.RUnlock()
	result, err := s.sessions.Start(ctx, id)
	if err != nil {
		return result, err
	}
	room, err := s.GetRoom(ctx, result.Agent.RoomID)
	if err != nil {
		return result, err
	}
	err = s.events.PublishRoomEvent(ctx, chatroom.RoomEvent{ID: uuid.NewString(), Type: "agent.updated", ProjectID: room.ProjectID, RoomID: room.ID, RoomAgentID: id, Agent: &result.Agent, OccurredAt: time.Now().UTC()})
	return result, err
}

// Recover records interrupted turns after a daemon restart without advancing
// session cursors or pretending an unfinished provider response completed.
func (s *WorkspaceService) Recover(ctx context.Context) error {
	projects, err := s.ListProjects(ctx)
	if err != nil {
		return err
	}
	for _, project := range projects {
		rooms, err := s.ListRooms(ctx, project.ID)
		if err != nil {
			return err
		}
		for _, room := range rooms {
			if err := s.recoverRoom(ctx, room.ID); err != nil {
				return err
			}
		}
	}
	return nil
}
