package application

import (
	"context"
	"fmt"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

type memberDispatcher interface {
	dispatchMessage(context.Context, chatroom.Room, []chatroom.RoomAgent, PostMessageRequest) (chatroom.RoomMessage, error)
	acquireWriter(root, session string) (func() error, error)
}

func (s *PlanScheduler) acquireWriter(root, session string) (func() error, error) {
	files, err := s.sessionFiles()
	if err != nil {
		return nil, err
	}
	return s.writers.acquire(files, root, session)
}

// REST submissions and the native viewer share the same member queue and durable
// submission identity. Both can resume the existing native conversation.
func (s *PlanScheduler) dispatchMessage(ctx context.Context, room chatroom.Room, agents []chatroom.RoomAgent, request PostMessageRequest) (chatroom.RoomMessage, error) {
	id, digest, err := directMessageIdentity(room.ID, request)
	if err != nil {
		return chatroom.RoomMessage{}, err
	}
	if err = s.turns.validateRecipientsAvailable(agents); err != nil {
		return chatroom.RoomMessage{}, err
	}
	msg := chatroom.RoomMessage{ID: id, RoomID: room.ID, SenderKind: "user", Status: "completed", ContentMarkdown: request.ContentMarkdown, RequestDigest: digest}
	key := request.ClientSubmissionID
	if key == "" {
		key = id
	}
	plan := chatroom.ExecutionPlan{RoomID: room.ID, SessionID: room.ActiveSessionID, SourceMsgID: id, ClientSubmissionID: key, AutoConfirm: true, Status: chatroom.PlanStatusDraft, Summary: request.ContentMarkdown}
	for i, agent := range agents {
		plan.Nodes = append(plan.Nodes, chatroom.PlanNode{ID: fmt.Sprintf("n%d", i+1), AgentID: agent.ID, Title: agent.DisplayName, Task: request.ContentMarkdown, Role: "developer", DeliveryMode: "auto", Status: chatroom.NodeStatusPending})
	}
	plan, err = s.plans.CreatePlan(ctx, plan, msg, "")
	if err != nil {
		return msg, err
	}
	msg, err = s.turns.config.Messages.MessageByID(ctx, room.ID, plan.SourceMsgID)
	if err != nil {
		return msg, err
	}
	if plan.Status == chatroom.PlanStatusDraft {
		if err := s.turns.publish(ctx, "message.created", room.ProjectID, room.ID, "", &msg, nil, nil, nil); err != nil {
			return msg, err
		}
		_, err = s.Confirm(ctx, room.ID, plan.ID)
	}
	return msg, err
}
