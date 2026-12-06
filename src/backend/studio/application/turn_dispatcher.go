package application

import (
	"context"
	"errors"
	"log/slog"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

type turnSubmitter interface {
	submit(context.Context, chatroom.Room, chatroom.Run, chatroom.Turn) error
}
type TurnDispatcher struct {
	runs  RunStore
	rooms interface {
		GetRoom(context.Context, string) (chatroom.Room, error)
	}
	pool    turnSubmitter
	notices turnNotices
}

func (d *TurnDispatcher) Advance(ctx context.Context, runID string) error {
	run, err := d.runs.GetRun(ctx, runID)
	if err != nil {
		return err
	}
	room, err := d.rooms.GetRoom(ctx, run.RoomID)
	if err != nil {
		return err
	}
	turns, err := d.runs.ClaimReadyTurns(ctx, runID)
	if err != nil {
		return err
	}
	var failures []error
	for _, turn := range turns {
		if err := d.notices.updated(ctx, room, run, turn); err != nil {
			slog.WarnContext(ctx, "publish queued turn update failed", "run_id", run.ID, "turn_id", turn.ID, "error", err)
		}
		if err := d.pool.submit(ctx, room, run, turn); err != nil {
			cleanup, cancel := cleanupContext(ctx)
			failed, saveErr := d.runs.FinishTurn(cleanup, turn.ID, chatroom.TurnFailed, err.Error(), nil, nil)
			publishErr := d.notices.publishChanges(cleanup, room, run, failed)
			cancel()
			failures = append(failures, errors.Join(err, saveErr, publishErr))
		}
	}
	return errors.Join(failures...)
}
