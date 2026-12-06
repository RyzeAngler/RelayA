package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

type dispatchRuns struct {
	RunStore
	turn chatroom.Turn
}

func (s *dispatchRuns) GetRun(_ context.Context, id string) (chatroom.Run, error) {
	return chatroom.Run{ID: id, RoomID: "room"}, nil
}

func (s *dispatchRuns) ClaimReadyTurns(context.Context, string) ([]chatroom.Turn, error) {
	s.turn.Status = chatroom.TurnQueued
	return []chatroom.Turn{s.turn}, nil
}

func (s *dispatchRuns) FinishTurn(_ context.Context, _ string, status chatroom.TurnStatus, detail string, _ []chatroom.DeliveryRef, _ *chatroom.RoomMessage, _ ...chatroom.ReportedFile) ([]chatroom.Turn, error) {
	s.turn.Status, s.turn.ErrorText = status, detail
	return []chatroom.Turn{s.turn}, nil
}

type dispatchRooms struct{}

func (dispatchRooms) GetRoom(_ context.Context, id string) (chatroom.Room, error) {
	return chatroom.Room{ID: id}, nil
}

type dispatchClock struct{}

func (dispatchClock) Now() time.Time { return time.Now() }

type queuedNoticeFailure struct{ attempts int }

func (n *queuedNoticeFailure) PublishRoomEvent(_ context.Context, event chatroom.RoomEvent) error {
	if event.Turn.Status == chatroom.TurnQueued {
		n.attempts++
		return errors.New("queued notification failed")
	}
	return nil
}

type dispatchPool struct {
	submitted []chatroom.Turn
	err       error
}

func (p *dispatchPool) submit(_ context.Context, _ chatroom.Room, _ chatroom.Run, turn chatroom.Turn) error {
	p.submitted = append(p.submitted, turn)
	return p.err
}

func TestAdvanceSubmitsClaimedTurnAfterNoticeFailure(t *testing.T) {
	for _, tc := range []struct {
		name       string
		submitErr  error
		wantStatus chatroom.TurnStatus
	}{
		{"worker accepts", nil, chatroom.TurnQueued},
		{"worker rejects", errors.New("worker unavailable"), chatroom.TurnFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runs := &dispatchRuns{turn: chatroom.Turn{ID: "turn", Status: chatroom.TurnPending}}
			events := &queuedNoticeFailure{}
			pool := &dispatchPool{err: tc.submitErr}
			d := TurnDispatcher{runs: runs, rooms: dispatchRooms{}, pool: pool, notices: turnNotices{events, dispatchClock{}}}

			err := d.Advance(t.Context(), "run")
			if events.attempts != 1 || len(pool.submitted) != 1 {
				t.Fatalf("queued notices = %d, submissions = %d, want one of each", events.attempts, len(pool.submitted))
			}
			if got := pool.submitted[0]; got.ID != runs.turn.ID || got.Status != chatroom.TurnQueued {
				t.Fatalf("worker received %+v, want the claimed turn", got)
			}
			if !errors.Is(err, tc.submitErr) || runs.turn.Status != tc.wantStatus {
				t.Fatalf("Advance error = %v, status = %s, want %v, %s", err, runs.turn.Status, tc.submitErr, tc.wantStatus)
			}
			if tc.submitErr != nil && runs.turn.ErrorText != tc.submitErr.Error() {
				t.Errorf("failure reason = %q, want %q", runs.turn.ErrorText, tc.submitErr)
			}
		})
	}
}
