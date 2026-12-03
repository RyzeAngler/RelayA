package application

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

var errPlanPaused = errors.New("plan paused before turn began")

// PlanTurnObserver links the per-agent worker to a durable graph transition.
type PlanTurnObserver interface {
	OnNodeTurnStarted(context.Context, string, string, string) error
	OnNodeTurnFinished(context.Context, string, string, string, chatroom.RoomMessage, error) error
}

type planTurn struct {
	plan     chatroom.ExecutionPlan
	node     chatroom.PlanNode
	observer PlanTurnObserver
}

func (o *RoomOrchestrator) enqueueLocked(job *roomJob) {
	worker := o.workers[job.agentID]
	if worker == nil {
		worker = &roomWorker{}
		o.workers[job.agentID] = worker
		o.wait.Add(1)
		go o.work(job.agentID, worker)
	}
	worker.queue = append(worker.queue, job)
}

func (o *RoomOrchestrator) EnqueuePlanNode(ctx context.Context, plan chatroom.ExecutionPlan, node chatroom.PlanNode, observer PlanTurnObserver) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed {
		return errors.New("studio is shutting down")
	}
	room, err := o.config.Rooms.GetRoom(ctx, plan.RoomID)
	if err != nil {
		return err
	}
	if room.ActiveSessionID != plan.SessionID {
		return chatroom.ErrRolloverConflict
	}
	project, err := o.config.Projects.GetProject(ctx, room.ProjectID)
	if err != nil {
		return err
	}
	agent, err := o.config.Rooms.GetRoomAgent(ctx, node.AgentID)
	if err != nil {
		return err
	}
	if agent.RoomID != room.ID {
		return chatroom.ErrInvalidArgument
	}
	if err := o.validateRecipientsAvailable([]chatroom.RoomAgent{agent}); err != nil {
		return err
	}
	message, err := o.config.Messages.AppendMessage(ctx, chatroom.RoomMessage{
		ID: uuid.NewString(), RoomID: room.ID, ReplyToMessageID: plan.SourceMsgID,
		SenderKind: "agent", SenderAgentID: agent.ID, Status: "queued",
		NoFileEditRequested: node.Mode == chatroom.ModeReadOnly,
	})
	if err != nil {
		return err
	}
	jobCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	job := &roomJob{
		context: jobCtx, cancel: cancel, room: room, project: project, message: message,
		submissionID: message.ID, agentID: agent.ID, noFileEdit: message.NoFileEditRequested,
		planTurn: &planTurn{plan: plan, node: node, observer: observer},
	}
	if err := o.publish(ctx, "turn.queued", project.ID, room.ID, agent.ID, &message, nil, nil, nil); err != nil {
		return errors.Join(err, o.discardJobs(ctx, []*roomJob{job}, err))
	}
	o.enqueueLocked(job)
	return nil
}

func (o *RoomOrchestrator) cancelPlanJobs(planID string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, worker := range o.workers {
		cancel := func(job *roomJob) {
			if job != nil && job.planTurn != nil && job.planTurn.plan.ID == planID {
				// Already-committing callbacks observe the persisted canceled state.
				_ = job.requestCancel()
			}
		}
		cancel(worker.current)
		for _, job := range worker.queue {
			cancel(job)
		}
	}
}
