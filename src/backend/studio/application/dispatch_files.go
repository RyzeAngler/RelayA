package application

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path"
	"slices"
	"strings"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

func (s *PlanScheduler) sessionFiles() (SessionFiles, error) {
	files, ok := s.PlanArtifacts.(SessionFiles)
	if !ok {
		return nil, errors.New("Studio 会话文件存储未接入")
	}
	return files, nil
}

func (s *PlanScheduler) beginMemberDelivery(ctx context.Context, root string, plan chatroom.ExecutionPlan, node chatroom.PlanNode, messageID string) error {
	files, err := s.sessionFiles()
	if err != nil {
		return err
	}
	agent, err := s.turns.config.Rooms.GetRoomAgent(ctx, node.AgentID)
	if err != nil {
		return err
	}
	if err = files.EnsureMember(root, plan.SessionID, agent.ArtifactDir); err != nil {
		return err
	}
	specs := node.Outputs
	if len(specs) == 0 && node.OutputFile != "" {
		specs = []chatroom.DeliverySpec{{Path: node.OutputFile, Format: node.OutputFormat}}
	}
	for _, spec := range specs {
		if err := s.RequireNewOutput(root, plan.SessionID, spec.Path); err != nil {
			return err
		}
	}
	if err := s.verifyInputs(ctx, files, root, plan, node); err != nil {
		return err
	}
	prior, err := files.SnapshotMember(root, plan.SessionID, agent.ArtifactDir)
	if err != nil {
		return err
	}
	s.before[messageID] = prior
	return nil
}

func (s *PlanScheduler) verifyInputs(ctx context.Context, files SessionFiles, root string, plan chatroom.ExecutionPlan, node chatroom.PlanNode) error {
	prefix := path.Join("docs", ".suxuan") + "/"
	var managed []string
	for _, file := range node.InputFiles {
		if strings.HasPrefix(file, prefix) {
			managed = append(managed, file)
		}
	}
	if len(managed) == 0 {
		return nil
	}
	history, err := s.plans.ListPlans(ctx, plan.RoomID, plan.SessionID)
	if err != nil {
		return err
	}
	refs := map[string]chatroom.DeliveryRef{}
	for _, graph := range history {
		for _, n := range graph.Nodes {
			for _, ref := range n.Deliveries {
				refs[ref.Path] = ref
			}
		}
	}
	for _, file := range managed {
		ref, ok := refs[file]
		if !ok {
			return fmt.Errorf("输入尚未交付：%s", file)
		}
		if err := files.VerifyDelivery(root, plan.SessionID, ref); err != nil {
			return err
		}
	}
	return nil
}

// Resolve explicitly reported paths against newly created files. Directory changes
// alone never choose what is delivered, and existing files are never re-published.
func (s *PlanScheduler) finishMemberDelivery(ctx context.Context, root string, plan chatroom.ExecutionPlan, node *chatroom.PlanNode, message chatroom.RoomMessage) error {
	files, err := s.sessionFiles()
	if err != nil {
		return err
	}
	if err := s.verifyInputs(ctx, files, root, plan, *node); err != nil {
		return err
	}
	specs := node.Outputs
	if len(specs) == 0 && node.OutputFile != "" {
		specs = []chatroom.DeliverySpec{{Path: node.OutputFile, Format: node.OutputFormat}}
	}
	if len(specs) == 0 && node.DeliveryMode != "chat" {
		agent, err := s.turns.config.Rooms.GetRoomAgent(ctx, node.AgentID)
		if err != nil {
			return err
		}
		after, err := files.SnapshotMember(root, plan.SessionID, agent.ArtifactDir)
		if err != nil {
			return err
		}
		before, ok := s.before[message.ID]
		if !ok {
			return errors.New("本轮文件基线缺失，交付待确认")
		}
		node.Candidates = nil
		var unreported []string
		for _, file := range after {
			if slices.Contains(before, file) {
				continue
			}
			node.Candidates = append(node.Candidates, file)
			if !reportsFile(message.ContentMarkdown, file) {
				unreported = append(unreported, file)
				continue
			}
			format := "stage-markdown"
			if strings.EqualFold(path.Ext(file), ".json") {
				format = "json"
			}
			specs = append(specs, chatroom.DeliverySpec{Path: file, Format: format})
		}
		if len(specs) == 0 && len(unreported) != 0 {
			return fmt.Errorf("未收到这些新增文件的最终交付路径：%s", strings.Join(unreported, "、"))
		}
		if len(specs) == 0 && (node.DeliveryMode == "files" || strings.Contains(message.ContentMarkdown, memberDirectory(plan.SessionID, agent)+"/")) {
			return errors.New("本轮要求或引用的交付文件未生成")
		}
	}
	if len(specs) > 0 {
		node.Outputs = specs
		node.OutputFile, node.OutputFormat = specs[0].Path, specs[0].Format
	}
	refs := make([]chatroom.DeliveryRef, 0, len(specs))
	for _, spec := range specs {
		ref, err := files.InspectDelivery(root, plan.SessionID, spec.Path, spec.Format)
		if err != nil {
			return fmt.Errorf("交付 %s：%w", spec.Path, err)
		}
		refs = append(refs, ref)
	}
	node.Deliveries = refs
	node.Candidates = nil
	if len(refs) > 0 {
		node.OutputFile, node.OutputSHA256, node.OutputBytes = refs[0].Path, refs[0].SHA256, refs[0].Bytes
	}
	node.Verdict = chatroom.VerdictDone
	return nil
}

func reportsFile(text, file string) bool {
	// Match a complete path, including names with spaces. A substring such as
	// "result.md" inside "result.md.bak" does not designate the shorter file.
	if decoded, err := url.PathUnescape(text); err == nil {
		text = decoded
	}
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "- ")) == file || strings.Contains(line, "`"+file+"`") || strings.Contains(line, "("+file+")") || strings.Contains(line, "(<"+file+">)") {
			return true
		}
	}
	return false
}

func (s *PlanService) ArtifactAt(ctx context.Context, roomID, planID, nodeID, filename string) (string, error) {
	if filename == "" {
		return s.Artifact(ctx, roomID, planID, nodeID)
	}
	room, plan, err := s.activePlan(ctx, roomID, planID)
	if err != nil {
		return "", err
	}
	node := planNode(&plan, nodeID)
	if node == nil {
		return "", chatroom.ErrNotFound
	}
	for _, ref := range node.Deliveries {
		if ref.Path != filename {
			continue
		}
		project, err := s.projects.GetProject(ctx, room.ProjectID)
		if err != nil {
			return "", err
		}
		scheduler, ok := s.scheduler.(interface {
			ReadVerifiedFile(string, string, chatroom.DeliveryRef) (string, error)
		})
		if !ok {
			return "", errors.New("Studio 文件读取服务未接入")
		}
		return scheduler.ReadVerifiedFile(project.RootPath, plan.SessionID, ref)
	}
	return "", chatroom.ErrNotFound
}

func (s *PlanScheduler) ReadVerifiedFile(root, session string, ref chatroom.DeliveryRef) (string, error) {
	files, err := s.sessionFiles()
	if err != nil {
		return "", err
	}
	return files.ReadDelivery(root, session, ref)
}
