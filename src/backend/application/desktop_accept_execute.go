package application

import (
	"context"

	"github.com/suxuan/suxuan/src/backend/domain/identity"
)

func (service *DesktopService) AcceptAndExecuteTask(ctx context.Context, taskID identity.TaskID, agentID identity.AgentID, directory string, revision uint64) (TaskDetailView, error) {
	personID, deviceID, _, err := service.repo.GetLocalProfile(ctx)
	if err != nil {
		return TaskDetailView{}, err
	}
	started, err := service.tasks.AcceptAndStart(ctx, StartTaskCommand{TaskID: taskID, DeviceID: deviceID, AgentID: agentID,
		LocalWorkingDir: directory, ExpectedRevision: revision}, personID)
	if err != nil {
		return TaskDetailView{}, err
	}
	return service.enqueueStartedTask(ctx, started, personID, agentID)
}
