package application

import (
	"context"

	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"sync"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

// PlanScheduler serializes graph transitions from REST and worker callbacks.
// Driver calls run outside this lock in the existing per-agent worker queue.
type PlanScheduler struct {
	PlanArtifacts
	writers sessionWriters
	mu      sync.Mutex
	plans   PlanStore
	before  map[string][]string // keyed by the in-flight message, guarded by mu
	turns   *RoomOrchestrator
}

func NewPlanScheduler(plans PlanStore, turns *RoomOrchestrator, artifacts PlanArtifacts) *PlanScheduler {
	s := &PlanScheduler{PlanArtifacts: artifacts, plans: plans, turns: turns, before: make(map[string][]string)}
	if _, ok := artifacts.(SessionFiles); ok {
		turns.fileDispatch = s
	}
	return s
}

func planNode(plan *chatroom.ExecutionPlan, id string) *chatroom.PlanNode {
	for index := range plan.Nodes {
		if plan.Nodes[index].ID == id {
			return &plan.Nodes[index]
		}
	}
	return nil
}

func (s *PlanScheduler) current(ctx context.Context, roomID, planID string) (chatroom.ExecutionPlan, chatroom.Room, error) {
	plan, err := s.plans.GetPlan(ctx, planID)
	if err != nil {
		return plan, chatroom.Room{}, err
	}
	if plan.RoomID != roomID {
		return chatroom.ExecutionPlan{}, chatroom.Room{}, chatroom.ErrNotFound
	}
	room, err := s.turns.config.Rooms.GetRoom(ctx, roomID)
	if err == nil && room.ActiveSessionID != plan.SessionID {
		err = chatroom.ErrRolloverConflict
	}
	return plan, room, err
}

func (s *PlanScheduler) publish(ctx context.Context, kind string, plan chatroom.ExecutionPlan, projectID string) error {
	if chatroom.IsFileSession(plan.SessionID) {
		project, err := s.turns.config.Projects.GetProject(ctx, projectID)
		if err != nil {
			return err
		}
		files, err := s.sessionFiles()
		if err != nil {
			return err
		}
		plans, err := s.plans.ListPlans(ctx, plan.RoomID, plan.SessionID)
		if err != nil {
			return err
		}
		if err := files.SyncGraph(project.RootPath, plans); err != nil {
			return err
		}
	}
	return s.turns.config.Events.PublishRoomEvent(ctx, chatroom.RoomEvent{
		ID: uuid.NewString(), Type: kind, RoomID: plan.RoomID, ProjectID: projectID, Plan: &plan, OccurredAt: s.turns.config.Clock.Now().UTC(),
	})
}

func (s *PlanScheduler) Confirm(ctx context.Context, roomID, planID string) (chatroom.ExecutionPlan, error) {
	return s.confirm(ctx, roomID, planID, 0)
}

func (s *PlanScheduler) ConfirmRevision(ctx context.Context, roomID, planID string, revision int64) (chatroom.ExecutionPlan, error) {
	if revision <= 0 {
		return chatroom.ExecutionPlan{}, fmt.Errorf("%w: draft revision required", chatroom.ErrInvalidArgument)
	}
	return s.confirm(ctx, roomID, planID, revision)
}

func (s *PlanScheduler) confirm(ctx context.Context, roomID, planID string, revision int64) (chatroom.ExecutionPlan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	plan, room, err := s.current(ctx, roomID, planID)
	if err != nil {
		return plan, err
	}
	if revision != 0 && plan.Revision != revision {
		return plan, fmt.Errorf("%w: 草案版本已改变，请重新查看后确认", chatroom.ErrConflict)
	}
	if plan.Status == chatroom.PlanStatusRunning {
		return s.advance(ctx, plan, room.ProjectID)
	}
	if plan.Status == chatroom.PlanStatusCompleted {
		return plan, nil
	}
	if plan.Status != chatroom.PlanStatusDraft {
		return plan, fmt.Errorf("%w: only drafts can be confirmed", chatroom.ErrConflict)
	}
	agents, err := s.turns.config.Rooms.ListRoomAgents(ctx, roomID)
	if err != nil {
		return plan, err
	}
	if err := chatroom.ValidatePlanNodes(plan.SessionID, plan.Nodes, agents, room.MaxHandoffHops); err != nil {
		return plan, err
	}
	project, err := s.turns.config.Projects.GetProject(ctx, room.ProjectID)
	if err != nil {
		return plan, err
	}
	if excluder, ok := s.turns.config.Git.(interface {
		ExcludeSessionArtifacts(context.Context, string) error
	}); ok {
		if err := excluder.ExcludeSessionArtifacts(ctx, project.RootPath); err != nil {
			return plan, err
		}
	}
	plan.Status = chatroom.PlanStatusRunning
	plan, err = s.plans.SavePlan(ctx, plan)
	if err != nil {
		return plan, err
	}
	if err := s.EnsureSnapshot(project.RootPath, plan); err != nil {
		// No turn has been queued. A failed snapshot leaves the draft editable.
		plan.Status = chatroom.PlanStatusDraft
		cleanup, cancel := s.turns.cleanupContext(ctx)
		defer cancel()
		restored, restoreErr := s.plans.SavePlan(cleanup, plan)
		return restored, errors.Join(err, restoreErr)
	}
	return s.advance(ctx, plan, project.ID)
}

func (s *PlanScheduler) Advance(ctx context.Context, planID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	plan, err := s.plans.GetPlan(ctx, planID)
	if err != nil {
		return err
	}
	room, err := s.turns.config.Rooms.GetRoom(ctx, plan.RoomID)
	if err != nil {
		return err
	}
	_, err = s.advance(ctx, plan, room.ProjectID)
	return err
}

func (s *PlanScheduler) advance(ctx context.Context, plan chatroom.ExecutionPlan, projectID string) (chatroom.ExecutionPlan, error) {
	if plan.Status != chatroom.PlanStatusRunning {
		return plan, nil
	}
	// Confirmation has committed. An HTTP disconnect must not orphan a durable claim.
	ctx = context.WithoutCancel(ctx)
	if chatroom.IsFileSession(plan.SessionID) {
		attachDependencyOutputs(plan.Nodes)
	}
	done := make(map[string]bool)
	for _, node := range plan.Nodes {
		if node.Status == chatroom.NodeStatusCompleted || node.Status == chatroom.NodeStatusSkipped {
			done[node.ID] = true
		}
	}
	if len(done) == len(plan.Nodes) {
		plan.Status = chatroom.PlanStatusCompleted
		saved, err := s.plans.SavePlan(ctx, plan)
		if err == nil {
			err = s.publish(ctx, "plan.completed", saved, projectID)
		}
		return saved, err
	}
	for i := range plan.Nodes {
		node := plan.Nodes[i]
		if node.Status != chatroom.NodeStatusPending || !dependenciesSatisfied(node.DependsOn, done) {
			continue
		}
		plan.Nodes[i].Status = chatroom.NodeStatusReady
		saved, err := s.plans.SavePlan(ctx, plan)
		if err != nil {
			return plan, err
		}
		plan = saved
		err = s.publish(ctx, "plan.node.updated", plan, projectID)
		if err == nil {
			err = s.turns.EnqueuePlanNode(ctx, plan, plan.Nodes[i], s)
		}
		if err != nil {
			plan.Nodes[i].Status = chatroom.NodeStatusFailed
			plan.Nodes[i].ErrorText = err.Error()
			plan.Status = chatroom.PlanStatusPaused
			saved, saveErr := s.plans.SavePlan(ctx, plan)
			if saveErr == nil {
				saveErr = s.publish(ctx, "plan.paused", saved, projectID)
			}
			return saved, errors.Join(err, saveErr)
		}
	}
	return plan, nil
}

func dependenciesSatisfied(dependencies []string, done map[string]bool) bool {
	for _, id := range dependencies {
		if !done[id] {
			return false
		}
	}
	return true
}

func (s *PlanScheduler) OnNodeTurnStarted(ctx context.Context, planID, nodeID, messageID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	plan, err := s.plans.GetPlan(ctx, planID)
	if err != nil {
		return err
	}
	if plan.Status == chatroom.PlanStatusCanceled {
		return context.Canceled
	}
	node := planNode(&plan, nodeID)
	if node == nil || node.Status != chatroom.NodeStatusReady {
		return chatroom.ErrConflict
	}
	room, err := s.turns.config.Rooms.GetRoom(ctx, plan.RoomID)
	if err != nil {
		return err
	}
	if room.ActiveSessionID != plan.SessionID {
		return chatroom.ErrRolloverConflict
	}
	if plan.Status == chatroom.PlanStatusPaused {
		node.Status, node.MessageID = chatroom.NodeStatusPending, ""
		updated, err := s.plans.SavePlan(ctx, plan)
		if err != nil {
			return err
		}
		if err := s.publish(ctx, "plan.node.updated", updated, room.ProjectID); err != nil {
			return err
		}
		return errPlanPaused
	}
	project, err := s.turns.config.Projects.GetProject(ctx, room.ProjectID)
	if err != nil {
		return err
	}
	if chatroom.IsFileSession(plan.SessionID) {
		if err := s.beginMemberDelivery(ctx, project.RootPath, plan, *node, messageID); err != nil {
			return err
		}
	} else if err := s.RequireNewOutput(project.RootPath, plan.SessionID, node.OutputFile); err != nil {
		return err
	}
	node.Status, node.MessageID = chatroom.NodeStatusRunning, messageID
	updated, err := s.plans.SavePlan(ctx, plan)
	if err != nil {
		return err
	}
	return s.publish(ctx, "plan.node.updated", updated, room.ProjectID)
}

func (s *PlanScheduler) OnNodeTurnFinished(ctx context.Context, planID, nodeID, projectRoot string, message chatroom.RoomMessage, runErr error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	plan, err := s.plans.GetPlan(ctx, planID)
	if err != nil {
		return err
	}
	if plan.Status == chatroom.PlanStatusCanceled {
		return nil
	}
	node := planNode(&plan, nodeID)
	if node == nil {
		return chatroom.ErrNotFound
	}
	if node.Status != chatroom.NodeStatusReady && node.Status != chatroom.NodeStatusRunning {
		return nil
	}
	room, err := s.turns.config.Rooms.GetRoom(ctx, plan.RoomID)
	if err != nil {
		return err
	}
	defer delete(s.before, message.ID)
	node.MessageID = message.ID
	if runErr == nil && chatroom.IsFileSession(plan.SessionID) {
		node.NativeCompleted = true
		// Commit the native receipt before opening the output. A restart can
		// recheck a named file without sending the task to the provider again.
		plan, err = s.plans.SavePlan(ctx, plan)
		if err != nil {
			return err
		}
		node = planNode(&plan, nodeID)
		runErr = s.finishMemberDelivery(ctx, projectRoot, plan, node, message)
	} else if runErr == nil {
		node.Verdict, runErr = s.Capture(projectRoot, plan, *node, message.ContentMarkdown)
	}
	kind := "plan.node.updated"
	switch {
	case runErr != nil:
		node.Status, node.ErrorText = chatroom.NodeStatusFailed, runErr.Error()
	case node.Verdict == chatroom.VerdictBlocked:
		node.Status, node.ErrorText = chatroom.NodeStatusBlocked, "节点未能完成，计划已暂停"
	case node.Verdict == chatroom.VerdictNeedsFix:
		if node.OnNeedsFix == nil || node.Round >= min(node.OnNeedsFix.MaxRounds, room.MaxHandoffHops) {
			node.Status, node.ErrorText = chatroom.NodeStatusBlocked, "核验未通过，已达到返工上限或未设置回流目标"
		} else {
			node.Status = chatroom.NodeStatusCompleted
			if err := appendReworkPair(&plan, *node); err != nil {
				node.Status, node.ErrorText = chatroom.NodeStatusFailed, err.Error()
			}
		}
	default:
		node.Status = chatroom.NodeStatusCompleted
	}
	if node.Status == chatroom.NodeStatusFailed || node.Status == chatroom.NodeStatusBlocked {
		plan.Status = chatroom.PlanStatusPaused
		kind = "plan.paused"
	}
	saved, err := s.plans.SavePlan(ctx, plan)
	if err != nil {
		return err
	}
	if err := s.publish(ctx, kind, saved, room.ProjectID); err != nil {
		return err
	}
	_, err = s.advance(ctx, saved, room.ProjectID)
	return err
}

func (s *PlanScheduler) Cancel(ctx context.Context, roomID, planID string) (chatroom.ExecutionPlan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	plan, room, err := s.current(ctx, roomID, planID)
	if err != nil {
		return plan, err
	}
	if plan.Status == chatroom.PlanStatusCanceled {
		return plan, nil
	}
	if plan.Status == chatroom.PlanStatusCompleted {
		return plan, chatroom.ErrConflict
	}
	for i := range plan.Nodes {
		node := &plan.Nodes[i]
		if node.Status != chatroom.NodeStatusCompleted && node.Status != chatroom.NodeStatusSkipped {
			node.Status = chatroom.NodeStatusSkipped
			node.ErrorText = "计划已取消"
		}
	}
	plan.Status = chatroom.PlanStatusCanceled
	plan, err = s.plans.SavePlan(ctx, plan)
	if err != nil {
		return plan, err
	}
	s.turns.cancelPlanJobs(planID)
	return plan, s.publish(ctx, "plan.canceled", plan, room.ProjectID)
}

func (s *PlanScheduler) Resume(ctx context.Context, roomID, planID, nodeID, decision, instruction string) (chatroom.ExecutionPlan, error) {
	return s.resolveNode(ctx, roomID, planID, nodeID, decision, instruction, nil)
}

func (s *PlanScheduler) Recheck(ctx context.Context, roomID, planID, nodeID string, paths []string) (chatroom.ExecutionPlan, error) {
	return s.resolveNode(ctx, roomID, planID, nodeID, "recheck", "", paths)
}

func (s *PlanScheduler) resolveNode(ctx context.Context, roomID, planID, nodeID, decision, instruction string, selected []string) (chatroom.ExecutionPlan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	plan, room, err := s.current(ctx, roomID, planID)
	if err != nil {
		return plan, err
	}
	node := planNode(&plan, nodeID)
	if plan.Status != chatroom.PlanStatusPaused || node == nil || node.Status != chatroom.NodeStatusFailed && node.Status != chatroom.NodeStatusBlocked {
		return plan, chatroom.ErrConflict
	}
	project, err := s.turns.config.Projects.GetProject(ctx, room.ProjectID)
	if err != nil {
		return plan, err
	}
	if err := s.EnsureSnapshot(project.RootPath, plan); err != nil {
		return plan, err
	}
	switch decision {
	case "recheck":
		if !node.NativeCompleted {
			return plan, fmt.Errorf("%w: 尚未确认原生回合成功", chatroom.ErrConflict)
		}
		if len(node.Outputs) == 0 {
			if len(selected) == 0 {
				return plan, fmt.Errorf("%w: 请选择本轮产生的文件", chatroom.ErrInvalidArgument)
			}
			seen := map[string]bool{}
			for _, candidate := range selected {
				if !slices.Contains(node.Candidates, candidate) || seen[candidate] {
					return plan, chatroom.ErrInvalidArgument
				}
				seen[candidate] = true
				format := "stage-markdown"
				if strings.EqualFold(path.Ext(candidate), ".json") {
					format = "json"
				}
				node.Outputs = append(node.Outputs, chatroom.DeliverySpec{Path: candidate, Format: format})
			}
			node.OutputFile = node.Outputs[0].Path
		}
		if err := s.finishMemberDelivery(ctx, project.RootPath, plan, node, chatroom.RoomMessage{}); err != nil {
			return plan, err
		}
		node.Status, node.ErrorText = chatroom.NodeStatusCompleted, ""
	case "skip":
		node.Status, node.ErrorText = chatroom.NodeStatusSkipped, instruction
	case "retry", "continue":
		node.Status, node.MessageID, node.Verdict, node.ErrorText = chatroom.NodeStatusPending, "", "", ""
		if strings.TrimSpace(instruction) != "" {
			node.Task += "\n人工裁决：" + instruction
		}
		if chatroom.IsFileSession(plan.SessionID) {
			node.NativeCompleted, node.Candidates = false, nil
			node.Round++
			node.Deliveries, node.OutputSHA256, node.OutputBytes = nil, "", 0
			for j := range node.Outputs {
				spec := &node.Outputs[j]
				previous := spec.Path
				ext := path.Ext(previous)
				spec.Path = fmt.Sprintf("%s-修订%d%s", strings.TrimSuffix(previous, ext), node.Round, ext)
				for i := range plan.Nodes {
					replaceReferences(plan.Nodes[i].InputFiles, previous, spec.Path)
				}
			}
			if len(node.Outputs) > 0 {
				node.OutputFile = node.Outputs[0].Path
			} else {
				node.OutputFile = ""
			}
		} else {
			previous := node.OutputFile
			node.OutputFile = freshOutput(plan, "retry")
			for i := range plan.Nodes {
				replaceReferences(plan.Nodes[i].InputFiles, previous, node.OutputFile)
			}
		}
	default:
		return plan, fmt.Errorf("%w: expected retry or skip", chatroom.ErrInvalidArgument)
	}
	plan.Status = chatroom.PlanStatusRunning
	for _, other := range plan.Nodes {
		if other.Status == chatroom.NodeStatusFailed || other.Status == chatroom.NodeStatusBlocked {
			plan.Status = chatroom.PlanStatusPaused
		}
	}
	plan, err = s.plans.SavePlan(ctx, plan)
	if err != nil {
		return plan, err
	}
	eventErr := s.publish(ctx, "plan.node.updated", plan, room.ProjectID)
	plan, err = s.advance(ctx, plan, room.ProjectID)
	return plan, errors.Join(eventErr, err)
}
