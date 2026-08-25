package application

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/relaya/relaya/src/backend/domain/agent"
	"github.com/relaya/relaya/src/backend/domain/contextbundle"
	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/domain/task"
)

const (
	defaultMCPWaitTimeout = 30 * time.Second
	maxMCPWaitTimeout     = 10 * time.Minute
	mcpPollInterval       = 250 * time.Millisecond
)

// MCPService is the application-facing facade for relay-mcp. Keeping this
// boundary in the application layer means MCP and Desktop share use cases,
// while the protocol process remains stateless and transport-focused.
type MCPService struct {
	repo      DesktopRepository
	tasks     *TaskService
	artifacts *ArtifactService
	clock     Clock
}

// NewMCPService constructs the narrow Agent collaboration facade.
func NewMCPService(repo DesktopRepository, tasks *TaskService, clock Clock) *MCPService {
	if clock == nil {
		clock = SystemClock{}
	}
	return &MCPService{repo: repo, tasks: tasks, clock: clock}
}

// SetArtifactService enables local file references in existing context items.
// It does not add a separate MCP tool or expose the local filesystem broadly.
func (s *MCPService) SetArtifactService(service *ArtifactService) {
	if s != nil {
		s.artifacts = service
	}
}

// Profile returns the local Hub identity visible to an MCP client.
func (s *MCPService) Profile(ctx context.Context) (LocalNodeView, error) {
	return s.repo.GetLocalNode(ctx)
}

// Members lists people known to the local Hub.
func (s *MCPService) Members(ctx context.Context, input MCPMembersInput) (TeamMemberPage, error) {
	return (&DesktopService{repo: s.repo}).TeamMembers(ctx, TeamMemberFilter{
		Query: input.Query, PresenceStatus: input.PresenceStatus,
		CanReceiveTasks: input.CanReceiveTasks, Page: input.Page,
		PageSize: input.PageSize, Sort: input.Sort,
	})
}

// Agents lists selectable Agent endpoints registered on this Hub. Remote
// execution is still selected by the task route; this method does not pretend
// that remote providers are locally controllable.
func (s *MCPService) Agents(ctx context.Context, input MCPAgentsInput) (MCPAgentsResult, error) {
	_, deviceID, _, err := s.repo.GetLocalProfile(ctx)
	if err != nil {
		return MCPAgentsResult{}, err
	}
	if input.AgentType != "" && input.AgentType != "codex" && input.AgentType != "claude" {
		return MCPAgentsResult{}, fmt.Errorf("unsupported agent type: %w", ErrInvalidArgument)
	}
	items, err := s.repo.ListLocalAgents(ctx, deviceID, input.AgentType, input.IncludeCapability)
	if err != nil {
		return MCPAgentsResult{}, err
	}
	return MCPAgentsResult{Items: items}, nil
}

// Delegate creates one task through the same TaskService used by Desktop.
func (s *MCPService) Delegate(ctx context.Context, input MCPDelegateInput) (MCPTaskCreated, error) {
	targetID := strings.TrimSpace(input.TargetPersonID)
	title := strings.TrimSpace(input.Title)
	if targetID == "" || title == "" {
		return MCPTaskCreated{}, fmt.Errorf("target_person_id and title are required: %w", ErrInvalidArgument)
	}
	if input.TimeoutSeconds < 0 || input.TimeoutSeconds > 24*60*60 {
		return MCPTaskCreated{}, fmt.Errorf("timeout_seconds must be between 0 and 86400: %w", ErrInvalidArgument)
	}

	personID, deviceID, _, err := s.repo.GetLocalProfile(ctx)
	if err != nil {
		return MCPTaskCreated{}, err
	}
	provider, err := parseMCPProvider(input.PreferredProvider)
	if err != nil {
		return MCPTaskCreated{}, err
	}
	var preferredAgentID *identity.AgentID
	if value := strings.TrimSpace(input.PreferredAgentID); value != "" {
		converted := identity.AgentID(value)
		preferredAgentID = &converted
	}

	contextItems := append([]contextbundle.Item(nil), input.ContextItems...)
	if err := s.prepareLocalArtifacts(ctx, contextItems); err != nil {
		return MCPTaskCreated{}, err
	}
	contextValue := contextbundle.NewBundle(input.ContextSummary, contextItems, s.clock.Now())
	created, err := s.tasks.Create(ctx, CreateTaskCommand{
		OriginPersonID: personID, OriginDeviceID: deviceID,
		TargetPersonID: identity.PersonID(targetID), PreferredProvider: provider,
		PreferredAgentID: preferredAgentID, Title: title, Description: input.Description,
		ExpectedOutput: input.ExpectedOutput,
		Execution: task.ExecutionSpec{
			WorkingDir: input.WorkingDir, TimeoutSeconds: input.TimeoutSeconds,
			OutputSchema: append(json.RawMessage(nil), input.OutputSchema...),
		},
		Context: contextValue,
	})
	if err != nil {
		return MCPTaskCreated{}, err
	}
	return MCPTaskCreated{
		TaskID: string(created.ID), TraceID: created.TraceID, Status: string(created.Status),
		Revision: created.Revision, TargetPersonID: string(created.TargetPersonID),
	}, nil
}

func (s *MCPService) prepareLocalArtifacts(ctx context.Context, items []contextbundle.Item) error {
	if s.artifacts == nil {
		return nil
	}
	for index := range items {
		if items[index].Kind != contextbundle.KindFileReference && items[index].Kind != contextbundle.KindArtifact {
			continue
		}
		var metadata struct {
			Path     string `json:"path"`
			Name     string `json:"name"`
			MIMEType string `json:"mime_type"`
		}
		if len(items[index].MetadataJSON) == 0 || json.Unmarshal(items[index].MetadataJSON, &metadata) != nil || strings.TrimSpace(metadata.Path) == "" {
			continue
		}
		registered, err := s.artifacts.RegisterLocal(ctx, metadata.Path, metadata.Name, metadata.MIMEType, nil)
		if err != nil {
			return fmt.Errorf("register context artifact %q: %w", metadata.Path, err)
		}
		items[index].ArtifactID = &registered.ID
		items[index].URI = ""
		encoded, err := json.Marshal(struct {
			FileID       string `json:"file_id"`
			Name         string `json:"name"`
			MIMEType     string `json:"mime_type"`
			SizeBytes    int64  `json:"size_bytes"`
			SHA256       string `json:"sha256"`
			Availability string `json:"availability"`
		}{FileID: string(registered.ID), Name: registered.Name, MIMEType: registered.MIMEType, SizeBytes: registered.SizeBytes, SHA256: registered.SHA256, Availability: "ready"})
		if err != nil {
			return err
		}
		items[index].MetadataJSON = encoded
	}
	return nil
}

// Tasks lists task projections scoped to the local person's inbox or sent
// mailbox.
func (s *MCPService) Tasks(ctx context.Context, input MCPTasksInput) (TaskPage, error) {
	return (&DesktopService{repo: s.repo}).Tasks(ctx, TaskListFilter{
		Mailbox: input.Mailbox, StatusGroups: input.StatusGroups,
		Page: input.Page, PageSize: input.PageSize, Sort: input.Sort,
	})
}

// Task returns one task projection visible to the local person.
func (s *MCPService) Task(ctx context.Context, input MCPTaskInput) (TaskDetailView, error) {
	taskID := strings.TrimSpace(input.TaskID)
	if taskID == "" {
		return TaskDetailView{}, fmt.Errorf("task_id is required: %w", ErrInvalidArgument)
	}
	personID, _, _, err := s.repo.GetLocalProfile(ctx)
	if err != nil {
		return TaskDetailView{}, err
	}
	return s.repo.GetTaskDetail(ctx, identity.TaskID(taskID), personID, false)
}

// Wait polls a task until it reaches a terminal state or the caller's bounded
// timeout expires. It is intentionally implemented in the Hub, so MCP
// clients do not need a second long-lived transport channel.
func (s *MCPService) Wait(ctx context.Context, input MCPTaskWaitInput) (MCPTaskWaitResult, error) {
	if strings.TrimSpace(input.TaskID) == "" {
		return MCPTaskWaitResult{}, fmt.Errorf("task_id is required: %w", ErrInvalidArgument)
	}
	waitTimeout := defaultMCPWaitTimeout
	if input.TimeoutSeconds > 0 {
		waitTimeout = time.Duration(input.TimeoutSeconds) * time.Second
	}
	if waitTimeout > maxMCPWaitTimeout {
		return MCPTaskWaitResult{}, fmt.Errorf("timeout_seconds must be at most %d: %w", int(maxMCPWaitTimeout/time.Second), ErrInvalidArgument)
	}
	waitCtx, cancel := context.WithTimeout(ctx, waitTimeout)
	defer cancel()

	for {
		detail, err := s.Task(waitCtx, MCPTaskInput{TaskID: input.TaskID})
		if err != nil {
			return MCPTaskWaitResult{}, err
		}
		if isMCPTaskTerminal(detail.Status) {
			return MCPTaskWaitResult{Task: detail, Completed: true}, nil
		}
		timer := time.NewTimer(mcpPollInterval)
		select {
		case <-waitCtx.Done():
			if waitCtx.Err() == context.DeadlineExceeded {
				return MCPTaskWaitResult{Task: detail, TimedOut: true}, nil
			}
			return MCPTaskWaitResult{}, waitCtx.Err()
		case <-timer.C:
		}
	}
}

// Cancel only permits the originating local person to cancel a task. The
// target person uses the Desktop decision flow and cannot impersonate the
// origin through MCP.
func (s *MCPService) Cancel(ctx context.Context, input MCPTaskInput) (TaskDetailView, error) {
	taskID := strings.TrimSpace(input.TaskID)
	if taskID == "" {
		return TaskDetailView{}, fmt.Errorf("task_id is required: %w", ErrInvalidArgument)
	}
	personID, _, _, err := s.repo.GetLocalProfile(ctx)
	if err != nil {
		return TaskDetailView{}, err
	}
	current, err := s.tasks.Get(ctx, identity.TaskID(taskID))
	if err != nil {
		return TaskDetailView{}, err
	}
	if current.OriginPersonID != personID {
		return TaskDetailView{}, ErrForbidden
	}
	if err := s.tasks.Cancel(ctx, CancelTaskCommand{TaskID: current.ID, ActorID: string(personID)}); err != nil {
		return TaskDetailView{}, err
	}
	return s.repo.GetTaskDetail(ctx, current.ID, personID, false)
}

func parseMCPProvider(value string) (*agent.Provider, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil
	}
	var provider agent.Provider
	switch value {
	case string(agent.ProviderCodex):
		provider = agent.ProviderCodex
	case string(agent.ProviderClaudeCode):
		provider = agent.ProviderClaudeCode
	default:
		return nil, fmt.Errorf("unsupported preferred_provider: %w", ErrInvalidArgument)
	}
	return &provider, nil
}

func isMCPTaskTerminal(status string) bool {
	switch task.Status(status) {
	case task.StatusCompleted, task.StatusRejected, task.StatusFailed, task.StatusCancelled:
		return true
	default:
		return false
	}
}
