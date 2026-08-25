package application

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/domain/task"
)

type DesktopService struct {
	repo       DesktopRepository
	tasks      *TaskService
	detector   AgentDetector
	dispatcher AttemptDispatcher
	clock      Clock
	events     ResourceEventPublisher
	connection ConnectionManager
}

func NewDesktopService(repo DesktopRepository, tasks *TaskService, detector AgentDetector, dispatcher AttemptDispatcher, clock Clock, events ResourceEventPublisher) *DesktopService {
	if clock == nil {
		clock = SystemClock{}
	}
	return &DesktopService{repo: repo, tasks: tasks, detector: detector, dispatcher: dispatcher, clock: clock, events: events}
}

// SetConnectionManager attaches the optional LAN transport after service
// construction, preserving the stable constructor used by embedders/tests.
func (s *DesktopService) SetConnectionManager(manager ConnectionManager) {
	s.connection = manager
}

func (s *DesktopService) LocalNode(ctx context.Context) (LocalNodeView, error) {
	return s.repo.GetLocalNode(ctx)
}

func (s *DesktopService) Overview(ctx context.Context, recentLimit, onlineLimit int) (OverviewView, error) {
	if recentLimit < 1 || recentLimit > 20 || onlineLimit < 1 || onlineLimit > 20 {
		return OverviewView{}, fmt.Errorf("limits must be between 1 and 20: %w", ErrInvalidArgument)
	}
	personID, _, _, err := s.repo.GetLocalProfile(ctx)
	if err != nil {
		return OverviewView{}, err
	}
	return s.repo.GetOverview(ctx, personID, recentLimit, onlineLimit, s.clock.Now())
}

func (s *DesktopService) TeamMembers(ctx context.Context, filter TeamMemberFilter) (TeamMemberPage, error) {
	if err := normalizePage(&filter.Page, &filter.PageSize); err != nil {
		return TeamMemberPage{}, err
	}
	if filter.PresenceStatus != "" && filter.PresenceStatus != "online" && filter.PresenceStatus != "offline" {
		return TeamMemberPage{}, fmt.Errorf("unsupported presence status: %w", ErrInvalidArgument)
	}
	return s.repo.ListTeamMembers(ctx, filter)
}

func (s *DesktopService) TeamMember(ctx context.Context, personID string) (TeamMemberView, error) {
	if strings.TrimSpace(personID) == "" {
		return TeamMemberView{}, fmt.Errorf("person id is required: %w", ErrInvalidArgument)
	}
	return s.repo.GetTeamMember(ctx, identity.PersonID(personID))
}

func (s *DesktopService) Tasks(ctx context.Context, filter TaskListFilter) (TaskPage, error) {
	if filter.Mailbox != "inbox" && filter.Mailbox != "sent" {
		return TaskPage{}, fmt.Errorf("mailbox must be inbox or sent: %w", ErrInvalidArgument)
	}
	if err := normalizePage(&filter.Page, &filter.PageSize); err != nil {
		return TaskPage{}, err
	}
	for _, value := range filter.StatusGroups {
		if !validStatusGroup(value) {
			return TaskPage{}, fmt.Errorf("unsupported status group %q: %w", value, ErrInvalidArgument)
		}
	}
	personID, _, _, err := s.repo.GetLocalProfile(ctx)
	if err != nil {
		return TaskPage{}, err
	}
	return s.repo.ListTaskViews(ctx, personID, filter)
}

func (s *DesktopService) Task(ctx context.Context, taskID string, includeEligibleAgents bool) (TaskDetailView, error) {
	personID, _, _, err := s.repo.GetLocalProfile(ctx)
	if err != nil {
		return TaskDetailView{}, err
	}
	return s.repo.GetTaskDetail(ctx, identity.TaskID(taskID), personID, includeEligibleAgents)
}

type TaskDecision struct {
	Status           task.Status
	AssignedAgentID  *identity.AgentID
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
		if decision.AssignedAgentID != nil {
			return TaskDetailView{}, fmt.Errorf("rejected task cannot have an agent: %w", task.ErrInvalidAssignment)
		}
		if err := s.tasks.Reject(ctx, RejectTaskCommand{TaskID: taskID, ActorID: string(personID)}); err != nil {
			return TaskDetailView{}, err
		}
		s.publish("task.updated", "task", string(taskID), current.Revision+1)
		return s.repo.GetTaskDetail(ctx, taskID, personID, false)
	}

	if decision.AssignedAgentID == nil {
		return TaskDetailView{}, task.ErrInvalidAssignment
	}
	ready, err := s.repo.TaskInputFilesReady(ctx, taskID)
	if err != nil {
		return TaskDetailView{}, err
	}
	if !ready {
		return TaskDetailView{}, ErrTaskFilesUnavailable
	}
	agentView, err := s.repo.GetLocalAgent(ctx, *decision.AssignedAgentID, deviceID, false)
	if err != nil {
		return TaskDetailView{}, err
	}
	if agentView.Status != "online" {
		return TaskDetailView{}, ErrAgentOffline
	}
	if agentView.Availability == "busy" {
		return TaskDetailView{}, ErrAgentBusy
	}
	accepted, err := s.tasks.Accept(ctx, AcceptTaskCommand{
		TaskID: taskID, DeviceID: deviceID, AgentID: decision.AssignedAgentID,
		Mode: task.AssignmentAgent, ActorID: string(personID),
	})
	if err != nil {
		return TaskDetailView{}, err
	}
	s.publish("task.updated", "task", string(taskID), accepted.Revision)
	if s.dispatcher != nil && accepted.CurrentAttemptID != nil {
		_ = s.dispatcher.Enqueue(ctx, DispatchRequest{TaskID: taskID, AttemptID: *accepted.CurrentAttemptID, AgentID: *decision.AssignedAgentID})
	}
	return s.repo.GetTaskDetail(ctx, taskID, personID, false)
}

func (s *DesktopService) LocalAgents(ctx context.Context, agentType string, includeCapabilities bool) ([]LocalAgentView, error) {
	if agentType != "" && agentType != "codex" && agentType != "claude" {
		return nil, fmt.Errorf("unsupported agent type: %w", ErrInvalidArgument)
	}
	_, deviceID, _, err := s.repo.GetLocalProfile(ctx)
	if err != nil {
		return nil, err
	}
	return s.repo.ListLocalAgents(ctx, deviceID, agentType, includeCapabilities)
}

func (s *DesktopService) LocalAgent(ctx context.Context, agentID string) (LocalAgentView, error) {
	_, deviceID, _, err := s.repo.GetLocalProfile(ctx)
	if err != nil {
		return LocalAgentView{}, err
	}
	return s.repo.GetLocalAgent(ctx, identity.AgentID(agentID), deviceID, true)
}

func (s *DesktopService) DetectAgents(ctx context.Context, agentTypes []string) (DetectionView, error) {
	if s.detector == nil {
		return DetectionView{}, ErrAgentDetectionUnavailable
	}
	for _, value := range agentTypes {
		if value != "codex" && value != "claude" {
			return DetectionView{}, fmt.Errorf("unsupported agent type %q: %w", value, ErrInvalidArgument)
		}
	}
	started := s.clock.Now()
	results, err := s.detector.Detect(ctx, agentTypes)
	if err != nil {
		return DetectionView{}, err
	}
	_, deviceID, _, err := s.repo.GetLocalProfile(ctx)
	if err != nil {
		return DetectionView{}, err
	}
	for index := range results {
		updated, upsertErr := s.repo.UpsertDetection(ctx, deviceID, results[index], s.clock.Now())
		if upsertErr != nil {
			return DetectionView{}, upsertErr
		}
		results[index] = updated
		if updated.AgentID != nil {
			s.publish("agent.updated", "agent", *updated.AgentID, 0)
		}
	}
	return DetectionView{
		DetectionID: string(identity.NewEventID()), Status: "completed", StartedAt: started,
		CompletedAt: s.clock.Now(), Results: results,
	}, nil
}

var ErrAgentDetectionUnavailable = errors.New("agent detector is unavailable")

func (s *DesktopService) Settings(ctx context.Context) (SettingsView, error) {
	return s.repo.GetSettings(ctx)
}

func (s *DesktopService) UpdateSettings(ctx context.Context, expectedRevision uint64, patch SettingsPatch) (SettingsUpdateResult, error) {
	if expectedRevision == 0 {
		return SettingsUpdateResult{}, ErrRevisionConflict
	}
	result, err := s.repo.UpdateSettings(ctx, expectedRevision, patch, s.clock.Now())
	if err != nil {
		return SettingsUpdateResult{}, err
	}
	s.publish("settings.updated", "settings", "local", result.Settings.Revision)
	return result, nil
}

// Connection returns the current LAN discovery and peer-channel state.
func (s *DesktopService) Connection(ctx context.Context) (ConnectionView, error) {
	if s.connection == nil {
		return ConnectionView{Enabled: false, Peers: []ConnectionPeerView{}}, nil
	}
	return s.connection.Connection(ctx)
}

// UpdateConnectionKey replaces the shared LAN namespace key.
func (s *DesktopService) UpdateConnectionKey(ctx context.Context, key string) (ConnectionView, error) {
	if s.connection == nil {
		return ConnectionView{}, ErrConnectionUnavailable
	}
	return s.connection.UpdateKey(ctx, key)
}

// ClearConnectionKey disables LAN discovery and closes current peer sessions.
func (s *DesktopService) ClearConnectionKey(ctx context.Context) (ConnectionView, error) {
	if s.connection == nil {
		return ConnectionView{}, ErrConnectionUnavailable
	}
	return s.connection.ClearKey(ctx)
}

func (s *DesktopService) PutAvatar(ctx context.Context, mimeType string, content []byte) (MediaView, error) {
	if mimeType != "image/png" && mimeType != "image/jpeg" && mimeType != "image/webp" {
		return MediaView{}, ErrAvatarInvalid
	}
	if len(content) == 0 || len(content) > 5*1024*1024 {
		return MediaView{}, ErrAvatarInvalid
	}
	personID, _, _, err := s.repo.GetLocalProfile(ctx)
	if err != nil {
		return MediaView{}, err
	}
	view, err := s.repo.PutAvatar(ctx, personID, mimeType, content, s.clock.Now())
	if err == nil {
		s.publish("settings.updated", "settings", "local", 0)
	}
	return view, err
}

func (s *DesktopService) Media(ctx context.Context, mediaID string) (Media, error) {
	return s.repo.GetMedia(ctx, mediaID)
}

var ErrAvatarInvalid = errors.New("avatar is invalid")
var ErrConnectionUnavailable = errors.New("LAN connection manager is unavailable")

func (s *DesktopService) publish(eventType, resourceType, resourceID string, revision uint64) {
	if s.events == nil {
		return
	}
	s.events.PublishResource(ResourceEvent{
		EventID: string(identity.NewEventID()), Type: eventType, ResourceType: resourceType,
		ResourceID: resourceID, Revision: revision, OccurredAt: s.clock.Now(),
	})
}

func normalizePage(page, pageSize *int) error {
	if *page == 0 {
		*page = 1
	}
	if *pageSize == 0 {
		*pageSize = 20
	}
	if *page < 1 || *pageSize < 1 || *pageSize > 100 {
		return fmt.Errorf("invalid pagination: %w", ErrInvalidArgument)
	}
	return nil
}

func validStatusGroup(value string) bool {
	switch value {
	case "pending", "running", "completed", "rejected", "failed", "cancelled":
		return true
	default:
		return false
	}
}
