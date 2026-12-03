package application

import (
	"context"
	"errors"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

type TerminalTarget struct {
	Agent   chatroom.RoomAgent
	Project chatroom.Project
	Submit  func(context.Context, string, string) error
}

func (o *RoomOrchestrator) terminalAttached(id string) bool { return o.terminals[id] > 0 }

// Viewers only protect the room against deletion. A viewer never owns the turn gate.
func (o *RoomOrchestrator) AcquireTerminal(ctx context.Context, id string) (TerminalTarget, func() error, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed {
		return TerminalTarget{}, nil, errors.New("room orchestrator is shutting down")
	}
	agent, err := o.config.Rooms.GetRoomAgent(ctx, id)
	if err != nil {
		return TerminalTarget{}, nil, err
	}
	if agent.ProviderSessionID == "" {
		return TerminalTarget{}, nil, chatroom.ErrSessionUnbound
	}
	room, err := o.config.Rooms.GetRoom(ctx, agent.RoomID)
	if err != nil {
		return TerminalTarget{}, nil, err
	}
	project, err := o.config.Projects.GetProject(ctx, room.ProjectID)
	if err != nil {
		return TerminalTarget{}, nil, err
	}
	target := TerminalTarget{Agent: agent, Project: project, Submit: func(ctx context.Context, submissionID, content string) error {
		_, err := o.PostMessage(ctx, room.ID, PostMessageRequest{ClientSubmissionID: submissionID, ContentMarkdown: content, AgentIDs: []string{id}})
		return err
	}}
	o.terminals[id]++
	return target, func() error {
		o.mu.Lock()
		defer o.mu.Unlock()
		o.terminals[id]--
		if o.terminals[id] == 0 {
			delete(o.terminals, id)
		}
		return nil
	}, nil
}
