package application

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

type DraftPlanRequest struct {
	NoFileEditRequested  bool           `json:"no_file_edit_requested,omitempty"`
	RoomID               string         `json:"room_id"`
	SessionID            string         `json:"session_id"`
	EncodedText          string         `json:"encoded_text"`
	Mentions             []MentionToken `json:"mentions"`
	AlwaysUseHost        bool           `json:"always_use_host"`
	TemporaryHostAgentID string         `json:"temporary_host_agent_id,omitempty"`
	ClientSubmissionID   string         `json:"client_submission_id"`
}

// Older submissions and requests using the room's configured host both use the
// empty digest. An explicit host choice participates in retry identity.
func (r DraftPlanRequest) hostChoiceDigest() string {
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
		if message.RequestDigest != request.hostChoiceDigest() || message.ContentMarkdown != request.EncodedText || message.NoFileEditRequested != request.NoFileEditRequested {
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
		task := request.EncodedText
		if request.NoFileEditRequested {
			task += "\n用户要求本轮全部节点只读。"
		}
		draft, err := s.hostDraft(ctx, room, project, members, plan, task, request.TemporaryHostAgentID)
		if err != nil {
			return plan, err
		}
		plan.Summary, plan.Nodes = draft.Summary, draft.Nodes
	}
	if err := chatroom.ValidatePlanNodes(room.ActiveSessionID, plan.Nodes, members, room.MaxHandoffHops); err != nil {
		return plan, err
	}
	if request.NoFileEditRequested {
		for i := range plan.Nodes {
			plan.Nodes[i].Mode = chatroom.ModeReadOnly
		}
	}
	message := chatroom.RoomMessage{
		ID: plan.SourceMsgID, RoomID: room.ID, SenderKind: "user", Status: "completed",
		ContentMarkdown: request.EncodedText, RequestDigest: request.hostChoiceDigest(), NoFileEditRequested: request.NoFileEditRequested,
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
	// Transport input may change assignments, instructions, permissions and edges. Keep execution-owned fields.
	for index, patch := range nodes {
		node := &plan.Nodes[index]
		if node.ID != patch.ID {
			return plan, fmt.Errorf("%w: 无效的节点标识", chatroom.ErrInvalidArgument)
		}
		if !slices.Equal(node.DependsOn, patch.DependsOn) {
			for _, previousID := range node.DependsOn {
				if !slices.Contains(patch.DependsOn, previousID) {
					if previous := planNode(&plan, previousID); previous != nil {
						node.InputFiles = slices.DeleteFunc(node.InputFiles, func(file string) bool { return file == previous.OutputFile })
					}
				}
			}
		}
		node.AgentID, node.Mode, node.Task, node.DependsOn = patch.AgentID, patch.Mode, patch.Task, patch.DependsOn
		node.Role, node.OnNeedsFix = patch.Role, patch.OnNeedsFix
	}
	members, err := s.rooms.ListRoomAgents(ctx, roomID)
	if err != nil {
		return plan, err
	}
	if err := chatroom.ValidatePlanNodes(room.ActiveSessionID, plan.Nodes, members, room.MaxHandoffHops); err != nil {
		return plan, err
	}
	attachDependencyOutputs(plan.Nodes)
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
	outputs := make(map[string]string, len(nodes))
	for _, node := range nodes {
		outputs[node.ID] = node.OutputFile
	}
	for index := range nodes {
		node := &nodes[index]
		for _, dependency := range node.DependsOn {
			file := outputs[dependency]
			if !slices.Contains(node.InputFiles, file) {
				node.InputFiles = append(node.InputFiles, file)
			}
		}
	}
}
