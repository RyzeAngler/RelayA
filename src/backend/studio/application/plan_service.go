package application

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

type DraftPlanRequest struct {
	DeliveryMode         string                  `json:"delivery_mode,omitempty"`
	Outputs              []chatroom.DeliverySpec `json:"outputs,omitempty"`
	RoomID               string                  `json:"room_id"`
	SessionID            string                  `json:"session_id"`
	EncodedText          string                  `json:"encoded_text"`
	Mentions             []MentionToken          `json:"mentions"`
	AlwaysUseHost        bool                    `json:"always_use_host"`
	TemporaryHostAgentID string                  `json:"temporary_host_agent_id,omitempty"`
	ClientSubmissionID   string                  `json:"client_submission_id"`
}

// An explicit host choice participates in retry identity. Requests using
// the room's configured host have no override to fingerprint.
func (r DraftPlanRequest) hostChoiceDigest() string {
	if r.DeliveryMode != "" || len(r.Outputs) > 0 {
		data, _ := json.Marshal([]any{r.TemporaryHostAgentID, r.DeliveryMode, r.Outputs})
		return fmt.Sprintf("%x", sha256.Sum256(data))
	}
	if r.TemporaryHostAgentID == "" {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(r.TemporaryHostAgentID)))
}

type OrchestrationRooms interface {
	GetRoom(context.Context, string) (chatroom.Room, error)
	ListRoomAgents(context.Context, string) ([]chatroom.RoomAgent, error)
	UpdateOrchestration(context.Context, string, string, bool, int) (chatroom.Room, error)
	BindHostSession(context.Context, string, string, string, string) error
}
type planExecutor interface {
	ReadPlanArtifact(string, chatroom.ExecutionPlan, string) (string, error)
	Confirm(context.Context, string, string) (chatroom.ExecutionPlan, error)
}

type PlanService struct {
	plans     PlanStore
	rooms     OrchestrationRooms
	projects  ProjectStore
	messages  MessageStore
	drivers   StudioDriverRegistry
	events    RoomEvents
	scheduler planExecutor
	hostGate  RoomAgentGate
}

func NewPlanService(plans PlanStore, rooms OrchestrationRooms, projects ProjectStore, messages MessageStore, drivers StudioDriverRegistry, events RoomEvents, scheduler planExecutor) *PlanService {
	return &PlanService{plans: plans, rooms: rooms, projects: projects, messages: messages, drivers: drivers, events: events, scheduler: scheduler, hostGate: NewRoomAgentGate()}
}

func (s *PlanService) Draft(ctx context.Context, roomID string, request DraftPlanRequest) (chatroom.ExecutionPlan, error) {
	var plan chatroom.ExecutionPlan
	if request.RoomID != roomID || request.SessionID == "" || strings.TrimSpace(request.ClientSubmissionID) == "" || len(request.ClientSubmissionID) > 128 || strings.TrimSpace(request.EncodedText) == "" {
		return plan, fmt.Errorf("%w: 缺少房间、会话、提交标识或任务", chatroom.ErrInvalidArgument)
	}
	// Serialize host conversations before reading their native binding. Worker queues use a separate gate.
	release, err := s.hostGate.Acquire(ctx, roomID)
	if err != nil {
		return plan, err
	}
	defer release()
	room, err := s.rooms.GetRoom(ctx, roomID)
	if err != nil {
		return plan, err
	}
	if request.SessionID != room.ActiveSessionID {
		return plan, fmt.Errorf("%w: 当前聊天会话已改变", chatroom.ErrConflict)
	}
	previous, err := s.plans.PlanBySubmission(ctx, roomID, room.ActiveSessionID, request.ClientSubmissionID)
	if err == nil {
		message, err := s.messages.MessageByID(ctx, roomID, previous.SourceMsgID)
		if err != nil {
			return plan, err
		}
		if message.RequestDigest != request.hostChoiceDigest() || message.ContentMarkdown != request.EncodedText {
			return plan, fmt.Errorf("%w: 提交标识已用于其他任务", chatroom.ErrConflict)
		}
		return s.startDirect(ctx, previous)
	}
	if !errors.Is(err, chatroom.ErrNotFound) {
		return plan, err
	}
	if request.AlwaysUseHost != room.AlwaysUseHost {
		return plan, fmt.Errorf("%w: 主持人开关已改变，请刷新房间", chatroom.ErrConflict)
	}
	members, err := s.rooms.ListRoomAgents(ctx, roomID)
	if err != nil {
		return plan, err
	}
	if len(members) == 0 {
		return plan, fmt.Errorf("%w: 房间还没有可接收消息的成员", chatroom.ErrInvalidArgument)
	}
	mentions, body, err := parsePlanMentions(request.EncodedText, request.Mentions, members)
	if err != nil {
		return plan, err
	}
	plan = chatroom.ExecutionPlan{
		ID: uuid.NewString(), RoomID: room.ID, SessionID: room.ActiveSessionID,
		SourceMsgID: uuid.NewString(), ClientSubmissionID: request.ClientSubmissionID,
		Status: chatroom.PlanStatusDraft,
	}
	if !room.AlwaysUseHost {
		buildAddressedPlan(&plan, room, members, mentions, body, request)
	}
	if len(plan.Nodes) == 0 {
		plan.CreatedByHost = true
		project, err := s.projects.GetProject(ctx, room.ProjectID)
		if err != nil {
			return plan, err
		}
		draft, err := s.hostDraft(ctx, room, project, members, plan, request.EncodedText, request.TemporaryHostAgentID)
		if err != nil {
			return plan, err
		}
		plan.Summary, plan.Nodes = draft.Summary, draft.Nodes
	}
	if chatroom.IsFileSession(plan.SessionID) {
		if err := s.assignMemberDeliveries(ctx, &plan, members, request); err != nil {
			return plan, err
		}
	}
	if err := chatroom.ValidatePlanNodes(room.ActiveSessionID, plan.Nodes, members, room.MaxHandoffHops); err != nil {
		return plan, err
	}
	message := chatroom.RoomMessage{
		ID: plan.SourceMsgID, RoomID: room.ID, SenderKind: "user", Status: "completed",
		ContentMarkdown: request.EncodedText, RequestDigest: request.hostChoiceDigest(),
	}
	plan, err = s.plans.CreatePlan(ctx, plan, message, request.TemporaryHostAgentID)
	if err != nil {
		return plan, err
	}
	if err := s.publishPlan(ctx, room, "plan.created", plan); err != nil {
		return plan, err
	}
	return s.startDirect(ctx, plan)
}

func (s *PlanService) startDirect(ctx context.Context, plan chatroom.ExecutionPlan) (chatroom.ExecutionPlan, error) {
	if plan.Status == chatroom.PlanStatusDraft && plan.AutoConfirm {
		return s.scheduler.Confirm(ctx, plan.RoomID, plan.ID)
	}
	return plan, nil
}

func (s *PlanService) List(ctx context.Context, roomID string) ([]chatroom.ExecutionPlan, error) {
	room, err := s.rooms.GetRoom(ctx, roomID)
	if err != nil {
		return nil, err
	}
	return s.plans.ListPlans(ctx, roomID, room.ActiveSessionID)
}

func (s *PlanService) activePlan(ctx context.Context, roomID, planID string) (chatroom.Room, chatroom.ExecutionPlan, error) {
	room, err := s.rooms.GetRoom(ctx, roomID)
	if err != nil {
		return room, chatroom.ExecutionPlan{}, err
	}
	plan, err := s.plans.GetPlan(ctx, planID)
	if err == nil && (plan.RoomID != room.ID || plan.SessionID != room.ActiveSessionID) {
		err = chatroom.ErrNotFound
	}
	return room, plan, err
}

func (s *PlanService) Edit(ctx context.Context, roomID, planID string, revision int64, nodes []chatroom.PlanNode) (chatroom.ExecutionPlan, error) {
	room, plan, err := s.activePlan(ctx, roomID, planID)
	if err != nil {
		return plan, err
	}
	if plan.Status != chatroom.PlanStatusDraft || revision != plan.Revision {
		return plan, fmt.Errorf("%w: 该草案已改变", chatroom.ErrConflict)
	}
	if len(nodes) != len(plan.Nodes) {
		return plan, fmt.Errorf("%w: 请保留草案中的节点", chatroom.ErrInvalidArgument)
	}
	members, err := s.rooms.ListRoomAgents(ctx, roomID)
	if err != nil {
		return plan, err
	}
	memberByID := map[string]chatroom.RoomAgent{}
	for _, member := range members {
		memberByID[member.ID] = member
	}
	// Remove the old edge contributions as a set before changing their owners.
	// Explicit project inputs and references to earlier dispatches survive the edit.
	priorPaths := make(map[string]bool)
	for _, n := range plan.Nodes {
		for _, file := range nodeOutputPaths(n) {
			priorPaths[file] = true
		}
	}
	for i, patch := range nodes {
		n := &plan.Nodes[i]
		if n.ID != patch.ID {
			return plan, fmt.Errorf("%w: 无效的节点标识", chatroom.ErrInvalidArgument)
		}
		n.InputFiles = slices.DeleteFunc(n.InputFiles, func(f string) bool { return priorPaths[f] })
		if chatroom.IsFileSession(plan.SessionID) && n.AgentID != patch.AgentID {
			dir := memberDirectory(plan.SessionID, memberByID[patch.AgentID])
			for j := range n.Outputs {
				n.Outputs[j].Path = path.Join(dir, path.Base(n.Outputs[j].Path))
			}
			if n.OutputFile != "" {
				n.OutputFile = path.Join(dir, path.Base(n.OutputFile))
			}
		}
		n.AgentID, n.Task, n.DependsOn = patch.AgentID, patch.Task, patch.DependsOn
		n.Role = patch.Role
		if !chatroom.IsFileSession(plan.SessionID) {
			n.OnNeedsFix = patch.OnNeedsFix
		}
	}
	if chatroom.IsFileSession(plan.SessionID) {
		reserved, err := s.reservedPaths(ctx, plan)
		if err != nil {
			return plan, err
		}
		for _, n := range plan.Nodes {
			for _, dep := range n.DependsOn {
				up := planNode(&plan, dep)
				if up == nil || up.OutputFile != "" {
					continue
				}
				if up.DeliveryMode == "chat" {
					return plan, fmt.Errorf("%w: 纯问答任务无法提供交接文件", chatroom.ErrInvalidArgument)
				}
				up.OutputFile = taskFile(memberDirectory(plan.SessionID, memberByID[up.AgentID]), up.Task, reserved)
				up.DeliveryMode, up.OutputFormat = "files", "stage-markdown"
				up.Outputs = []chatroom.DeliverySpec{{Path: up.OutputFile, Format: up.OutputFormat}}
			}
		}
	}
	attachDependencyOutputs(plan.Nodes)
	if err := chatroom.ValidatePlanNodes(room.ActiveSessionID, plan.Nodes, members, room.MaxHandoffHops); err != nil {
		return plan, err
	}
	plan, err = s.plans.SavePlan(ctx, plan)
	if err == nil {
		err = s.publishPlan(ctx, room, "plan.updated", plan)
	}
	return plan, err
}

func (s *PlanService) Artifact(ctx context.Context, roomID, planID, nodeID string) (string, error) {
	room, plan, err := s.activePlan(ctx, roomID, planID)
	if err != nil {
		return "", err
	}
	project, err := s.projects.GetProject(ctx, room.ProjectID)
	if err != nil {
		return "", err
	}
	return s.scheduler.ReadPlanArtifact(project.RootPath, plan, nodeID)
}

type OrchestrationPatch struct {
	HostAgentID    *string `json:"host_agent_id"`
	AlwaysUseHost  *bool   `json:"always_use_host"`
	MaxHandoffHops *int    `json:"max_handoff_hops"`
}

func (s *PlanService) Configure(ctx context.Context, roomID string, patch OrchestrationPatch) (chatroom.Room, error) {
	release, err := s.hostGate.Acquire(ctx, roomID)
	if err != nil {
		return chatroom.Room{}, err
	}
	defer release()
	room, err := s.rooms.GetRoom(ctx, roomID)
	if err != nil {
		return room, err
	}
	if patch.HostAgentID != nil {
		room.HostAgentID = *patch.HostAgentID
		if room.HostAgentID != "" {
			members, err := s.rooms.ListRoomAgents(ctx, roomID)
			if err != nil {
				return room, err
			}
			index := slices.IndexFunc(members, func(member chatroom.RoomAgent) bool { return member.ID == room.HostAgentID })
			if index < 0 {
				return room, fmt.Errorf("%w: 主持人已离开会话", chatroom.ErrInvalidArgument)
			}
			if _, err := resolveHostDriver(ctx, s.drivers, members[index].AgentType); err != nil {
				return room, fmt.Errorf("%w: %w", chatroom.ErrInvalidArgument, err)
			}
		}
	}
	if patch.AlwaysUseHost != nil {
		room.AlwaysUseHost = *patch.AlwaysUseHost
	}
	if patch.MaxHandoffHops != nil {
		room.MaxHandoffHops = *patch.MaxHandoffHops
	}
	return s.rooms.UpdateOrchestration(ctx, roomID, room.HostAgentID, room.AlwaysUseHost, room.MaxHandoffHops)
}

func (s *PlanService) publishPlan(ctx context.Context, room chatroom.Room, kind string, plan chatroom.ExecutionPlan) error {
	return s.events.PublishRoomEvent(ctx, chatroom.RoomEvent{ID: uuid.NewString(), Type: kind, ProjectID: room.ProjectID, RoomID: room.ID, Plan: &plan, OccurredAt: time.Now().UTC()})
}

// Every dependency contributes its output to the receiving task card, in
// addition to any explicit project files or previous-session-plan artifacts.
func attachDependencyOutputs(nodes []chatroom.PlanNode) {
	outputs := make(map[string][]string, len(nodes))
	for _, node := range nodes {
		outputs[node.ID] = nodeOutputPaths(node)
	}
	for i := range nodes {
		for _, dep := range nodes[i].DependsOn {
			nodes[i].InputFiles = mergeStrings(nodes[i].InputFiles, outputs[dep])
		}
	}
}

func nodeOutputPaths(node chatroom.PlanNode) []string {
	var paths []string
	for _, spec := range node.Outputs {
		paths = append(paths, spec.Path)
	}
	for _, ref := range node.Deliveries {
		paths = mergeStrings(paths, []string{ref.Path})
	}
	if node.OutputFile != "" && !slices.Contains(paths, node.OutputFile) {
		paths = append(paths, node.OutputFile)
	}
	return paths
}
