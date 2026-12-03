package application

import (
	"context"
	"errors"
	"fmt"
	"github.com/suxuan/suxuan/src/backend/domain/identity"
	"github.com/suxuan/suxuan/src/backend/domain/task"
)

// CancelTask lets the local origin person request cancellation from Desktop.
// The target person cannot use this path to impersonate the originator.
func (s *DesktopService) CancelTask(ctx context.Context, taskID identity.TaskID) (TaskDetailView, error) {
	personID, _, _, err := s.repo.GetLocalProfile(ctx)
	if err != nil {
		return TaskDetailView{}, err
	}
	current, err := s.tasks.Get(ctx, taskID)
	if err != nil {
		return TaskDetailView{}, err
	}
	if current.OriginPersonID != personID {
		return TaskDetailView{}, ErrForbidden
	}
	if err := s.tasks.Cancel(ctx, CancelTaskCommand{TaskID: taskID, ActorID: string(personID)}); err != nil {
		return TaskDetailView{}, err
	}
	return s.repo.GetTaskDetail(ctx, taskID, personID, false)
}

type TaskDecision struct {
	Status           task.Status
	ExpectedRevision uint64
}

func (s *DesktopService) DecideTask(ctx context.Context, taskID identity.TaskID, decision TaskDecision) (TaskDetailView, error) {
	if decision.Status != task.StatusAccepted && decision.Status != task.StatusRejected {
		return TaskDetailView{}, fmt.Errorf("only accepted or rejected is allowed: %w", ErrInvalidArgument)
	}
	personID, deviceID, _, err := s.repo.GetLocalProfile(ctx)
	if err != nil {
		return TaskDetailView{}, err
	}
	current, err := s.tasks.Get(ctx, taskID)
	if err != nil {
		return TaskDetailView{}, err
	}
	if current.TargetPersonID != personID || current.TargetDeviceID != deviceID {
		return TaskDetailView{}, ErrTaskNotRecipient
	}
	if decision.ExpectedRevision == 0 || current.Revision != decision.ExpectedRevision {
		return TaskDetailView{}, ErrRevisionConflict
	}
	if current.Status != task.StatusPendingAcceptance {
		if current.Status == task.StatusAccepted || current.Status == task.StatusRejected {
			return TaskDetailView{}, ErrTaskAlreadyDecided
		}
		return TaskDetailView{}, task.ErrInvalidTransition
	}

	if decision.Status == task.StatusRejected {
		if err := s.tasks.Reject(ctx, RejectTaskCommand{TaskID: taskID, ExpectedRevision: decision.ExpectedRevision, ActorID: string(personID)}); err != nil {
			return TaskDetailView{}, err
		}
		s.publish("task.updated", "task", string(taskID), current.Revision+1)
		return s.repo.GetTaskDetail(ctx, taskID, personID, false)
	}

	accepted, err := s.tasks.Accept(ctx, AcceptTaskCommand{TaskID: taskID, DeviceID: deviceID, ExpectedRevision: decision.ExpectedRevision, ActorID: string(personID)})
	if err != nil {
		return TaskDetailView{}, err
	}
	s.publish("task.updated", "task", string(taskID), accepted.Revision)
	return s.repo.GetTaskDetail(ctx, taskID, personID, true)
}

// ExecuteTask validates receiver-local execution inputs, creates the attempt,
// and places it on the local execution queue. The project path is never sent
// over the task wire.
func (s *DesktopService) ExecuteTask(ctx context.Context, taskID identity.TaskID, agentID identity.AgentID, localWorkingDir string, expectedRevision uint64) (TaskDetailView, error) {
	if agentID == "" {
		return TaskDetailView{}, fmt.Errorf("execution agent is required: %w", ErrInvalidArgument)
	}
	personID, deviceID, _, err := s.repo.GetLocalProfile(ctx)
	if err != nil {
		return TaskDetailView{}, err
	}
	current, err := s.tasks.Get(ctx, taskID)
	if err != nil {
		return TaskDetailView{}, err
	}
	if current.TargetPersonID != personID || current.TargetDeviceID != deviceID {
		return TaskDetailView{}, ErrTaskNotRecipient
	}
	if expectedRevision == 0 || current.Revision != expectedRevision {
		return TaskDetailView{}, ErrRevisionConflict
	}
	if current.Status != task.StatusAccepted {
		return TaskDetailView{}, task.ErrInvalidTransition
	}
	if current.CurrentAttemptID != nil {
		return TaskDetailView{}, ErrExecutionAlreadyStarted
	}
	ready, err := s.repo.TaskInputFilesReady(ctx, taskID)
	if err != nil {
		return TaskDetailView{}, err
	}
	if !ready {
		return TaskDetailView{}, ErrTaskFilesUnavailable
	}
	started, err := s.tasks.Start(ctx, StartTaskCommand{
		TaskID: taskID, DeviceID: deviceID, AgentID: agentID, LocalWorkingDir: localWorkingDir,
		ExpectedRevision: expectedRevision,
	})
	if err != nil {
		return TaskDetailView{}, err
	}
	return s.enqueueStartedTask(ctx, started, personID, agentID)
}

func (s *DesktopService) enqueueStartedTask(ctx context.Context, started *task.Task, personID identity.PersonID, agentID identity.AgentID) (TaskDetailView, error) {
	taskID := started.ID
	if started.CurrentAttemptID == nil {
		return TaskDetailView{}, fmt.Errorf("started task has no current attempt: %w", task.ErrInvalidAssignment)
	}
	if err := s.dispatcher.Enqueue(ctx, DispatchRequest{TaskID: taskID, AttemptID: *started.CurrentAttemptID, AgentID: agentID}); err != nil {
		if failErr := s.tasks.Fail(context.WithoutCancel(ctx), FailTaskCommand{TaskID: taskID, Code: "EXECUTION_ENQUEUE_FAILED", Message: err.Error(), ActorID: string(personID)}); failErr != nil {
			return TaskDetailView{}, fmt.Errorf("enqueue execution failed and failure state was not persisted: %w", errors.Join(err, failErr))
		}
		return TaskDetailView{}, fmt.Errorf("enqueue execution: %w", err)
	}
	s.publish("task.updated", "task", string(taskID), started.Revision)
	return s.repo.GetTaskDetail(ctx, taskID, personID, false)
}
