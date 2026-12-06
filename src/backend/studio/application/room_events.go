package application

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

func (o *TurnRunner) publish(ctx context.Context, kind, projectID, roomID, agentID string, message *chatroom.RoomMessage, agent *chatroom.RoomAgent, conflict *chatroom.FileConflictAlert, stream *agentruntime.NormalizedStreamEvent) error {
	event := chatroom.RoomEvent{ID: uuid.NewString(), Type: kind, ProjectID: projectID, RoomID: roomID, RoomAgentID: agentID, Message: message, Agent: agent, Conflict: conflict, StreamEvent: stream, OccurredAt: o.config.Clock.Now().UTC()}
	if err := o.config.Events.PublishRoomEvent(ctx, event); err != nil {
		return fmt.Errorf("publish room %s: %w", kind, err)
	}
	return nil
}
func (o *TurnRunner) saveMessage(ctx context.Context, job *roomJob, kind string, stream *agentruntime.NormalizedStreamEvent) error {
	updated, err := o.config.Messages.UpdateMessage(ctx, job.message)
	if err != nil {
		return fmt.Errorf("persist room message: %w", err)
	}
	job.message = updated
	snapshot := cloneRoomMessage(job.message)
	return o.publish(ctx, kind, job.project.ID, job.room.ID, job.agentID, &snapshot, nil, nil, stream)
}
func (o *TurnRunner) saveAgent(ctx context.Context, job *roomJob, agent chatroom.RoomAgent) error {
	agent.UpdatedAt = o.config.Clock.Now().UTC()
	if err := o.config.Rooms.UpdateRoomAgent(ctx, agent); err != nil {
		return fmt.Errorf("persist room agent: %w", err)
	}
	return o.publish(ctx, "agent.updated", job.project.ID, job.room.ID, job.agentID, nil, &agent, nil, nil)
}
func (o *TurnRunner) rememberFault(id string, err error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if err == nil {
		delete(o.faults, id)
	} else {
		o.faults[id] = err
	}
}

func cloneRoomMessage(message chatroom.RoomMessage) chatroom.RoomMessage {
	message.TouchedFiles = append([]string{}, message.TouchedFiles...)
	message.TraceSteps = append([]agentruntime.NormalizedStreamEvent{}, message.TraceSteps...)
	for i := range message.TraceSteps {
		message.TraceSteps[i].TouchedFiles = append([]string(nil), message.TraceSteps[i].TouchedFiles...)
		message.TraceSteps[i].RawJSON = append([]byte(nil), message.TraceSteps[i].RawJSON...)
	}
	if message.ConflictAlert != nil {
		snapshot := *message.ConflictAlert
		snapshot.Files = append([]string(nil), snapshot.Files...)
		snapshot.RoomAgentIDs = append([]string(nil), snapshot.RoomAgentIDs...)
		snapshot.MessageIDs = append([]string(nil), snapshot.MessageIDs...)
		message.ConflictAlert = &snapshot
	}
	return message
}

type turnNotices struct {
	events RoomEvents
	clock  Clock
}

func (n turnNotices) publishChanges(ctx context.Context, room chatroom.Room, run chatroom.Run, changed []chatroom.Turn) error {
	var err error
	for _, turn := range changed {
		err = errors.Join(err, n.updated(ctx, room, run, turn))
	}
	return err
}

func (n turnNotices) updated(ctx context.Context, room chatroom.Room, run chatroom.Run, turn chatroom.Turn) error {
	return n.events.PublishRoomEvent(ctx, chatroom.RoomEvent{ID: uuid.NewString(), Type: "turn.updated", RoomID: run.RoomID, SessionID: run.SessionID, ProjectID: room.ProjectID, RoomAgentID: turn.AgentID, Turn: &turn, OccurredAt: n.clock.Now().UTC()})
}
