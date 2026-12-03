package restapi

import (
	"context"

	"github.com/suxuan/suxuan/src/backend/application"
	"github.com/suxuan/suxuan/src/backend/domain/identity"
)

// DesktopFacade is the narrow application boundary required by the Desktop
// REST server so HTTP handlers do not depend on a concrete service struct.
type DesktopFacade interface {
	LocalNode(context.Context) (application.LocalNodeView, error)
	Overview(context.Context, int, int) (application.OverviewView, error)
	TeamMembers(context.Context, application.TeamMemberFilter) (application.TeamMemberPage, error)
	TeamMember(context.Context, string) (application.TeamMemberView, error)
	Tasks(context.Context, application.TaskListFilter) (application.TaskPage, error)
	Task(context.Context, string, bool) (application.TaskDetailView, error)
	DecideTask(context.Context, identity.TaskID, application.TaskDecision) (application.TaskDetailView, error)
	ExecuteTask(context.Context, identity.TaskID, identity.AgentID, string, uint64) (application.TaskDetailView, error)
	AcceptAndExecuteTask(context.Context, identity.TaskID, identity.AgentID, string, uint64) (application.TaskDetailView, error)
	CancelTask(context.Context, identity.TaskID) (application.TaskDetailView, error)
	LocalAgents(context.Context, string, bool) ([]application.LocalAgentView, error)
	LocalAgent(context.Context, string) (application.LocalAgentView, error)
	DetectAgents(context.Context, []string) (application.DetectionView, error)
	Settings(context.Context) (application.SettingsView, error)
	UpdateSettings(context.Context, uint64, application.SettingsPatch) (application.SettingsUpdateResult, error)
	Connection(context.Context) (application.ConnectionView, error)
	UpdateConnectionKey(context.Context, string) (application.ConnectionView, error)
	ClearConnectionKey(context.Context) (application.ConnectionView, error)
	PutAvatar(context.Context, string, []byte) (application.MediaView, error)
	Media(context.Context, string) (application.Media, error)
	Artifact(context.Context, string) (application.ArtifactDownload, error)
}

var _ DesktopFacade = (*application.DesktopService)(nil)
