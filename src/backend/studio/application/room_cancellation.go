package application

import (
	"context"
	"errors"
	"fmt"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

// requestCancel and beginTerminalCommit share one per-turn linearization point.
// The mutex is never held while a driver, repository or event publisher runs.
func (job *roomJob) requestCancel() error {
	job.terminalMu.Lock()
	defer job.terminalMu.Unlock()
	if job.terminalCommit {
		return fmt.Errorf("%w: room turn is committing its final state", chatroom.ErrConflict)
	}
	job.cancel()
	return nil
}

// After this point cancellation is rejected while terminal persistence finishes.
// A cancellation accepted first is reflected in the persisted turn status.
func (job *roomJob) beginTerminalCommit() error {
	job.terminalMu.Lock()
	defer job.terminalMu.Unlock()
	job.terminalCommit = true
	return job.context.Err()
}

func (o *TurnRunner) cancelMatching(ctx context.Context, room chatroom.Room, agentID string) error {
	runs, err := o.config.Runs.ListRuns(ctx, room.ID, room.ActiveSessionID)
	if err != nil {
		return err
	}
	var failures []error
	for _, run := range runs {
		for _, turn := range run.Turns {
			if agentID != "" && turn.AgentID != agentID {
				continue
			}
			switch turn.Status {
			case chatroom.TurnPending, chatroom.TurnQueued, chatroom.TurnRunning:
			default:
				continue
			}
			if found, err := o.cancelRegistered(turn.ID); found {
				failures = append(failures, err)
				continue
			}
			changed, err := o.config.Runs.CancelUnstartedTurn(ctx, turn.ID)
			if errors.Is(err, chatroom.ErrConflict) {
				// The runner registered and entered the provider between the two checks.
				_, err = o.cancelRegistered(turn.ID)
			}
			failures = append(failures, errors.Join(err, o.notices.publishChanges(ctx, room, run, changed)))
		}
	}
	return errors.Join(failures...)
}

func (o *TurnRunner) cancelRegistered(id string) (bool, error) {
	o.mu.Lock()
	job := o.registry[id]
	o.mu.Unlock()
	if job == nil {
		return false, nil
	}
	return true, job.requestCancel()
}

func (o *TurnRunner) CancelAgent(ctx context.Context, id string) error {
	agent, err := o.config.Rooms.GetRoomAgent(ctx, id)
	if err != nil {
		return err
	}
	room, err := o.config.Rooms.GetRoom(ctx, agent.RoomID)
	if err != nil {
		return err
	}
	return o.cancelMatching(ctx, room, id)
}
func (o *TurnRunner) CancelRoom(ctx context.Context, id string) error {
	room, err := o.config.Rooms.GetRoom(ctx, id)
	if err != nil {
		return err
	}
	return o.cancelMatching(ctx, room, "")
}
