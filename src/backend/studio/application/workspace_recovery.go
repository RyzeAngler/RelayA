package application

import (
	"context"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

func (s *WorkspaceService) recoverRoom(ctx context.Context, id string) error {
	messages, err := s.MessagesAfter(ctx, id, 0)
	if err != nil {
		return err
	}
	for _, message := range messages {
		if !message.InProgress() {
			continue
		}
		message.Status = "failed"
		message.TraceSteps = append(message.TraceSteps, agentruntime.NormalizedStreamEvent{Type: agentruntime.Failed, Error: "Studio 已重新启动，本轮生成已中断"})
		if _, err := s.UpdateMessage(ctx, message); err != nil {
			return err
		}
	}
	agents, err := s.ListRoomAgents(ctx, id)
	if err != nil {
		return err
	}
	for _, agent := range agents {
		switch agent.TurnStatus {
		case "tui_attached":
			agent.TurnStatus, agent.ActivePID, agent.LastError = "idle", 0, ""
		case "running", "stopping":
			agent.TurnStatus, agent.ActivePID, agent.LastError = "error", 0, "Studio 已重新启动，本轮生成已中断"
		default:
			continue
		}
		if err := s.UpdateRoomAgent(ctx, agent); err != nil {
			return err
		}
	}
	return nil
}
