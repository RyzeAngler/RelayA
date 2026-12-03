package application

import (
	"context"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

// PlanStore commits a full graph and its revision together. A stale SavePlan
// returns ErrConflict so callers never overwrite concurrent node transitions.
type PlanStore interface {
	CreatePlan(context.Context, chatroom.ExecutionPlan, chatroom.RoomMessage, string) (chatroom.ExecutionPlan, error)
	GetPlan(context.Context, string) (chatroom.ExecutionPlan, error)
	ListPlans(context.Context, string, string) ([]chatroom.ExecutionPlan, error)
	PlanBySubmission(context.Context, string, string, string) (chatroom.ExecutionPlan, error)
	SavePlan(context.Context, chatroom.ExecutionPlan) (chatroom.ExecutionPlan, error)
}
