package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/domain/agent"
	"github.com/suxuan/suxuan/src/backend/domain/contextbundle"
	"github.com/suxuan/suxuan/src/backend/domain/identity"
	"github.com/suxuan/suxuan/src/backend/domain/task"
	"github.com/suxuan/suxuan/src/backend/pkg/localapi"
)

const (
	defaultMCPWaitTimeout = 30 * time.Second
	maxMCPWaitTimeout     = 10 * time.Minute
	mcpPollInterval       = 250 * time.Millisecond
)

// MCPService is the application-facing facade for suxuan-mcp. Keeping this
// boundary in the application layer means MCP and Desktop share use cases,
// while the protocol process remains stateless and transport-focused.
type MCPService struct {
	repo           MCPReadRepository
	tasks          MCPTaskCommands
	artifacts      ArtifactRegistrar
	files          ArtifactFileStore
	returns        ReturnRepository
	clock          Clock
	mu             sync.RWMutex
	returnAdapters map[string]ReturnAdapter
}

// NewMCPService constructs the narrow Agent collaboration facade.
func NewMCPService(repo MCPReadRepository, tasks MCPTaskCommands, artifacts ArtifactRegistrar, files ArtifactFileStore, returns ReturnRepository, clock Clock) (*MCPService, error) {
	if repo == nil || tasks == nil || artifacts == nil || files == nil || returns == nil {
		return nil, fmt.Errorf("MCP service dependencies are required")
	}
	if clock == nil {
		clock = SystemClock{}
	}
	return &MCPService{repo: repo, tasks: tasks, artifacts: artifacts, files: files, returns: returns, clock: clock}, nil
}

// SetReturnAdapter configures the default Codex host adapter before serving requests.
func (s *MCPService) SetReturnAdapter(adapter ReturnAdapter) {
	s.RegisterReturnAdapter(ClientKindCodex, adapter)
}

// RegisterReturnAdapter registers a client-specific ReturnAdapter keyed by client kind.
func (s *MCPService) RegisterReturnAdapter(clientKind string, adapter ReturnAdapter) {
	kind := strings.TrimSpace(clientKind)
	if kind == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if adapter == nil {
		delete(s.returnAdapters, kind)
		return
	}
	if s.returnAdapters == nil {
		s.returnAdapters = make(map[string]ReturnAdapter)
	}
	s.returnAdapters[kind] = adapter
}

func (s *MCPService) returnAdapterFor(clientKind string) ReturnAdapter {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.returnAdapters == nil {
		return nil
	}
	return s.returnAdapters[strings.TrimSpace(clientKind)]
}

// Profile returns the local Hub identity visible to an MCP client.
func (s *MCPService) Profile(ctx context.Context) (LocalNodeView, error) {
	return s.repo.GetLocalNode(ctx)
}

// Members lists people known to the local Hub.
func (s *MCPService) Members(ctx context.Context, input MCPMembersInput) (TeamMemberPage, error) {
	filter := TeamMemberFilter{
		Query: input.Query, PresenceStatus: input.PresenceStatus,
		CanReceiveTasks: input.CanReceiveTasks, Page: input.Page,
		PageSize: input.PageSize, Sort: input.Sort,
	}
	if err := normalizePage(&filter.Page, &filter.PageSize); err != nil {
		return TeamMemberPage{}, err
	}
	if filter.PresenceStatus != "" && filter.PresenceStatus != "online" && filter.PresenceStatus != "offline" {
		return TeamMemberPage{}, fmt.Errorf("unsupported presence status: %w", ErrInvalidArgument)
	}
	return s.repo.ListTeamMembers(ctx, filter)
}

// Agents lists selectable Agent endpoints registered on this Hub. Remote
// execution is still selected by the task route; this method does not pretend
// that remote providers are locally controllable.
func (s *MCPService) Agents(ctx context.Context, input MCPAgentsInput) (MCPAgentsResult, error) {
	_, deviceID, _, err := s.repo.GetLocalProfile(ctx)
	if err != nil {
		return MCPAgentsResult{}, err
	}
	if input.AgentType != "" {
		if _, ok := agent.ParseExternalType(input.AgentType); !ok {
			return MCPAgentsResult{}, fmt.Errorf("unsupported agent type: %w", ErrInvalidArgument)
		}
	}
	items, err := s.repo.ListLocalAgents(ctx, deviceID, input.AgentType, input.IncludeCapabilities)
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
	provider, err := ParseMCPProvider(input.PreferredProvider)
	if err != nil {
		return MCPTaskCreated{}, err
	}
	var preferredAgentID *identity.AgentID
	if value := strings.TrimSpace(input.PreferredAgentID); value != "" {
		converted := identity.AgentID(value)
		preferredAgentID = &converted
	}

	caller := localapi.CallerFromContext(ctx)
	clientKind := strings.TrimSpace(caller.ClientKind)
	if clientKind == "" {
		clientKind = ClientKindCodex
	}
	binding := &ClientBinding{
		ID:         uuid.NewString(),
		ClientKind: clientKind,
		ThreadID:   caller.ThreadID,
		CallID:     caller.CallID,
		Mode:       "query_only",
		Reason:     "client call metadata threadId is missing",
	}
	if caller.ThreadID != "" {
		binding.Reason = "original client host is not configured or verified"
		if adapter := s.returnAdapterFor(clientKind); adapter != nil {
			capability, checkErr := adapter.Check(ctx, caller.ThreadID)
			binding.ProfileRef = capability.ProfileRef
			binding.Reason = capability.Reason
			if checkErr != nil {
				binding.Reason = checkErr.Error()
			} else if capability.Available {
				binding.Mode = "automatic"
			}
		}
	}
	var creation *TaskCreationRecord
	if key := strings.TrimSpace(input.IdempotencyKey); key != "" {
		if len(key) > 200 {
			return MCPTaskCreated{}, fmt.Errorf("idempotency_key exceeds 200 characters: %w", ErrInvalidArgument)
		}
		encoded, err := json.Marshal(input)
		if err != nil {
			return MCPTaskCreated{}, err
		}
		hash := sha256.Sum256(encoded)
		creation = &TaskCreationRecord{Scope: string(personID) + "/" + string(deviceID) + "/" + caller.ThreadID, Key: key, Hash: hex.EncodeToString(hash[:])}
		existing, found, err := s.returns.FindCreation(ctx, creation.Scope, creation.Key)
		if err != nil {
			return MCPTaskCreated{}, err
		}
		if found {
			if existing.Hash != creation.Hash {
				return MCPTaskCreated{}, fmt.Errorf("idempotency_key already used with different task content: %w", ErrInvalidArgument)
			}
			current, err := s.tasks.Get(ctx, existing.TaskID)
			if err != nil {
				return MCPTaskCreated{}, err
			}
			return s.createdResponse(ctx, current)
		}
	}
	contextItems := append([]contextbundle.Item(nil), input.ContextItems...)
	registeredArtifactIDs, err := s.prepareLocalArtifacts(ctx, contextItems)
	if err != nil {
		return MCPTaskCreated{}, err
	}
	contextValue := contextbundle.NewBundle(input.ContextSummary, contextItems, s.clock.Now())
	created, err := s.tasks.Create(ctx, CreateTaskCommand{
		ClientBinding: binding, Creation: creation,
		OriginPersonID: personID, OriginDeviceID: deviceID,
		TargetPersonID: identity.PersonID(targetID), PreferredProvider: provider,
		PreferredAgentID: preferredAgentID, Title: title, Description: input.Description,
		ExpectedOutput: input.ExpectedOutput,
		Execution: task.ExecutionSpec{
			TimeoutSeconds: input.TimeoutSeconds,
		},
		Context: contextValue,
	})
	if err != nil {
		if cleanupErr := s.cleanupLocalArtifacts(ctx, registeredArtifactIDs); cleanupErr != nil {
			return MCPTaskCreated{}, errors.Join(err, cleanupErr)
		}
		return MCPTaskCreated{}, err
	}
	// A concurrent retry may have committed first. Remove only this call's unbound files.
	for _, id := range registeredArtifactIDs {
		if err := s.artifacts.DeleteLocalIfUnbound(ctx, id); err != nil {
			return MCPTaskCreated{}, err
		}
	}
	return s.createdResponse(ctx, created)
}

func (s *MCPService) createdResponse(ctx context.Context, created *task.Task) (MCPTaskCreated, error) {
	binding, found, err := s.returns.Binding(ctx, created.ID)
	if err != nil {
		return MCPTaskCreated{}, err
	}
	output := MCPTaskCreated{TaskID: string(created.ID), TraceID: created.TraceID, Status: string(created.Status), Revision: created.Revision, TargetPersonID: string(created.TargetPersonID)}
	if found {
		output.ReturnDelivery = &binding
	}
	return output, nil
}

func (s *MCPService) prepareLocalArtifacts(ctx context.Context, items []contextbundle.Item) ([]identity.ArtifactID, error) {
	registeredIDs := make([]identity.ArtifactID, 0)
	fail := func(err error) ([]identity.ArtifactID, error) {
		if cleanupErr := s.cleanupLocalArtifacts(ctx, registeredIDs); cleanupErr != nil {
			return nil, errors.Join(err, cleanupErr)
		}
		return nil, err
	}
	for index := range items {
		if items[index].Kind != contextbundle.KindArtifact {
			continue
		}
		var metadata struct {
			Path     string `json:"path"`
			Name     string `json:"name"`
			MIMEType string `json:"mime_type"`
		}
		if len(items[index].MetadataJSON) == 0 {
			return fail(fmt.Errorf("artifact context item %q must include a local path: %w", items[index].Title, ErrInvalidArgument))
		}
		if err := json.Unmarshal(items[index].MetadataJSON, &metadata); err != nil {
			return fail(fmt.Errorf("decode artifact context item %q metadata: %w", items[index].Title, err))
		}
		if strings.TrimSpace(metadata.Path) == "" {
			return fail(fmt.Errorf("artifact context item %q must include a local path: %w", items[index].Title, ErrInvalidArgument))
		}
		registered, err := s.artifacts.RegisterLocal(ctx, metadata.Path, metadata.Name, metadata.MIMEType, nil)
		if err != nil {
			return fail(fmt.Errorf("register context artifact %q: %w", metadata.Path, err))
		}
		registeredIDs = append(registeredIDs, registered.ID)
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
			return fail(err)
		}
		items[index].MetadataJSON = encoded
	}
	return registeredIDs, nil
}

func (s *MCPService) cleanupLocalArtifacts(ctx context.Context, ids []identity.ArtifactID) error {
	var cleanupErr error
	for index := len(ids) - 1; index >= 0; index-- {
		if err := s.artifacts.DeleteLocal(ctx, ids[index]); err != nil {
			cleanupErr = errors.Join(cleanupErr, fmt.Errorf("delete unbound context artifact %s: %w", ids[index], err))
		}
	}
	return cleanupErr
}

// Tasks lists task projections scoped to the local person's inbox or sent
// mailbox.
func (s *MCPService) Tasks(ctx context.Context, input MCPTasksInput) (TaskPage, error) {
	filter := TaskListFilter{
		Mailbox: input.Mailbox, StatusGroups: input.StatusGroups,
		Page: input.Page, PageSize: input.PageSize, Sort: input.Sort,
	}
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
	detail, err := s.repo.GetTaskDetail(ctx, identity.TaskID(taskID), personID, false)
	if err != nil {
		return TaskDetailView{}, err
	}
	detail.ReturnDelivery, err = s.returns.Status(ctx, identity.TaskID(taskID))
	if detail.ReturnDelivery != nil {
		caller := localapi.CallerFromContext(ctx)
		binding := detail.ReturnDelivery.Binding
		detail.ReturnDelivery.CanAcknowledge = caller.ClientKind != "" && caller.ThreadID != "" && binding.ClientKind == caller.ClientKind && binding.ThreadID == caller.ThreadID
	}
	return detail, err
}

// Wait polls a task until it reaches a terminal state or the caller's bounded
// timeout expires. It is intentionally implemented in the Hub, so MCP
// clients do not need a second long-lived transport channel.
func (s *MCPService) Wait(ctx context.Context, input MCPTaskWaitInput) (MCPTaskWaitResult, error) {
	if strings.TrimSpace(input.TaskID) == "" {
		return MCPTaskWaitResult{}, fmt.Errorf("task_id is required: %w", ErrInvalidArgument)
	}
	if input.TimeoutSeconds < 0 {
		return MCPTaskWaitResult{}, fmt.Errorf("timeout_seconds cannot be negative: %w", ErrInvalidArgument)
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
			timer.Stop()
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

// ParseMCPProvider maps an external MCP provider name to a domain provider.
func ParseMCPProvider(value string) (*agent.Provider, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil
	}
	provider, ok := agent.ParseExternalType(value)
	if !ok {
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
