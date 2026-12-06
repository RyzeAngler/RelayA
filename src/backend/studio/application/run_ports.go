package application

import (
	"context"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

// RunStore owns the transaction boundaries for immutable graphs and their turns.
type RunStore interface {
	CreateRunAtomic(context.Context, chatroom.RoomMessage, chatroom.Run) (chatroom.Run, bool, error)
	GetRun(context.Context, string) (chatroom.Run, error)
	RestoreReportedFiles(context.Context, string, string) error
	ListRuns(context.Context, string, string) ([]chatroom.Run, error)
	ClaimReadyTurns(context.Context, string) ([]chatroom.Turn, error)
	StartTurn(context.Context, string) (chatroom.Turn, error)
	FinishTurn(context.Context, string, chatroom.TurnStatus, string, []chatroom.DeliveryRef, *chatroom.RoomMessage, ...chatroom.ReportedFile) ([]chatroom.Turn, error)
	CancelUnstartedTurn(context.Context, string) ([]chatroom.Turn, error)
	ReconcileInterruptedTurns(context.Context) ([]string, error)
}
