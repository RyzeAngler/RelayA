package application

import (
	"context"
	"errors"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

func (o *TurnRunner) commitTurn(ctx context.Context, job *roomJob, status chatroom.TurnStatus, cause error, deliveries []chatroom.DeliveryRef, reply *chatroom.RoomMessage) error {
	turn, run := job.turn, job.run
	var detail string
	if cause != nil {
		detail = cause.Error()
	}
	changed, err := o.config.Runs.FinishTurn(ctx, turn.ID, status, detail, deliveries, reply, turn.ReportedFiles...)
	if errors.Is(err, chatroom.ErrConflict) {
		// An unstarted turn may have been cancelled while the worker was admitted.
		// Preserve that committed result when the worker observes the old claim.
		terminal, lookupErr := o.isTerminal(ctx, run.ID, turn.ID)
		if lookupErr != nil {
			return errors.Join(err, lookupErr)
		}
		if terminal {
			return nil
		}
	}
	if err != nil {
		return err
	}
	eventErr := o.notices.publishChanges(ctx, job.room, run, changed)
	if reply != nil {
		err := o.publish(ctx, "message.updated", job.room.ProjectID, run.RoomID, turn.AgentID, reply, nil, nil, nil)
		eventErr = errors.Join(eventErr, err)
	}
	// Read the derived member badge after the same durable transition used by
	// REST clients, even if a separate SSE notification failed.
	updated, agentErr := o.config.Rooms.GetRoomAgent(ctx, turn.AgentID)
	if agentErr == nil {
		agentErr = o.publish(ctx, "agent.updated", job.room.ProjectID, job.room.ID, turn.AgentID, nil, &updated, nil, nil)
	}
	return errors.Join(eventErr, agentErr, o.advance(ctx, run.ID))
}

func (o *TurnRunner) isTerminal(ctx context.Context, runID, turnID string) (bool, error) {
	run, err := o.config.Runs.GetRun(ctx, runID)
	if err != nil {
		return false, err
	}
	for _, turn := range run.Turns {
		if turn.ID == turnID {
			switch turn.Status {
			case chatroom.TurnCompleted, chatroom.TurnFailed, chatroom.TurnCancelled, chatroom.TurnSkipped:
				return true, nil
			default:
				return false, nil
			}
		}
	}
	return false, chatroom.ErrNotFound
}
