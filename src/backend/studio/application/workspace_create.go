package application

import (
	"context"
	"fmt"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

func (s *WorkspaceService) CreateRoom(ctx context.Context, value chatroom.Room) (chatroom.Room, error) {
	lock := s.projectLifecycle(value.ProjectID)
	if err := lock.Acquire(ctx, 1); err != nil {
		return value, err
	}
	defer lock.Release(1)
	return s.RoomStore.CreateRoom(ctx, value)
}

func (s *WorkspaceService) CreateRoomWithAgents(ctx context.Context, room chatroom.Room, agents []chatroom.RoomAgent) (chatroom.Room, error) {
	lock := s.projectLifecycle(room.ProjectID)
	if err := lock.Acquire(ctx, 1); err != nil {
		return room, err
	}
	defer lock.Release(1)
	for _, agent := range agents {
		if err := s.validateRoomAgentSettings(ctx, agent); err != nil {
			return room, err
		}
		if room.HostAgentID != "" && agent.ID == room.HostAgentID {
			if _, err := resolveHostDriver(ctx, s.turns.config.Drivers, agent.AgentType); err != nil {
				return room, fmt.Errorf("%w: %s 无法担任默认主持人: %w", chatroom.ErrInvalidArgument, agent.DisplayName, err)
			}
		}
	}
	if err := s.turns.validateRecipientsAvailable(agents); err != nil {
		return room, err
	}
	syncs, err := s.registerRoomProjects(ctx, room.ProjectID, agents)
	if err != nil {
		return room, err
	}
	room, err = s.RoomStore.CreateRoomWithAgents(ctx, room, agents)
	room.ProjectSync = syncs
	return room, err
}

func (s *WorkspaceService) registerRoomProjects(ctx context.Context, id string, agents []chatroom.RoomAgent) (map[agentruntime.AgentType]chatroom.ProjectSync, error) {
	if len(agents) == 0 || s.registrar == nil {
		return nil, nil
	}
	project, err := s.GetProject(ctx, id)
	if err != nil {
		return nil, err
	}
	results := make(map[agentruntime.AgentType]chatroom.ProjectSync)
	for _, agent := range agents {
		if _, done := results[agent.AgentType]; done {
			continue
		}
		result, err := registerProject(ctx, s.registrar, agent.AgentType, project.RootPath)
		if err != nil {
			return nil, err
		}
		results[agent.AgentType] = result
	}
	return results, nil
}

func (s *WorkspaceService) RenameRoom(ctx context.Context, id, title string) (chatroom.Room, error) {
	lock, err := s.roomLifecycle(ctx, id)
	if err != nil {
		return chatroom.Room{}, err
	}
	if err := lock.Acquire(ctx, 1); err != nil {
		return chatroom.Room{}, err
	}
	defer lock.Release(1)
	return s.RoomStore.RenameRoom(ctx, id, title)
}

func (s *WorkspaceService) CreateRoomAgent(ctx context.Context, value chatroom.RoomAgent) (chatroom.RoomAgent, error) {
	if err := s.validateRoomAgentSettings(ctx, value); err != nil {
		return value, err
	}
	if err := s.turns.validateRecipientsAvailable([]chatroom.RoomAgent{value}); err != nil {
		return value, err
	}
	lock, err := s.roomLifecycle(ctx, value.RoomID)
	if err != nil {
		return value, err
	}
	if err := lock.Acquire(ctx, 1); err != nil {
		return value, err
	}
	defer lock.Release(1)
	room, err := s.GetRoom(ctx, value.RoomID)
	if err != nil {
		return value, err
	}
	results, err := s.registerRoomProjects(ctx, room.ProjectID, []chatroom.RoomAgent{value})
	if err != nil {
		return value, err
	}
	value, err = s.RoomStore.CreateRoomAgent(ctx, value)
	if sync, ok := results[value.AgentType]; ok {
		value.ProjectSync = &sync
	}
	return value, err
}

func registerProject(ctx context.Context, registrar NativeProjectRegistrar, agent agentruntime.AgentType, root string) (chatroom.ProjectSync, error) {
	result, err := registrar.EnsureProject(ctx, agent, root)
	if err != nil {
		return result, fmt.Errorf("%w: %s 项目同步失败: %w", chatroom.ErrInvalidArgument, agent, err)
	}
	return result, nil
}
