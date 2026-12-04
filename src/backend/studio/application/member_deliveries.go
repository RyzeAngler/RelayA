package application

import (
	"context"
	"fmt"
	"path"
	"strings"
	"unicode"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

func memberDirectory(sessionID string, member chatroom.RoomAgent) string {
	return path.Join("docs", ".suxuan", sessionID, member.ArtifactDir)
}

// The file name stays meaningful when a person opens the project outside Studio.
func taskFile(dir, task string, reserved map[string]bool) string {
	var name []rune
	for _, r := range task {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' {
			name = append(name, r)
		}
		if len(name) >= 24 {
			break
		}
	}
	if len(name) == 0 {
		name = []rune("交付")
	}
	stem := path.Join(dir, string(name))
	file := stem + ".md"
	for version := 2; reserved[strings.ToLower(file)]; version++ {
		file = fmt.Sprintf("%s-%d.md", stem, version)
	}
	reserved[strings.ToLower(file)] = true
	return file
}

func (s *PlanService) reservedPaths(ctx context.Context, plan chatroom.ExecutionPlan) (map[string]bool, error) {
	history, err := s.plans.ListPlans(ctx, plan.RoomID, plan.SessionID)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	for _, previous := range history {
		for _, n := range previous.Nodes {
			for _, f := range nodeOutputPaths(n) {
				seen[strings.ToLower(f)] = true
			}
		}
	}
	return seen, nil
}

func (s *PlanService) assignMemberDeliveries(ctx context.Context, plan *chatroom.ExecutionPlan, members []chatroom.RoomAgent, request DraftPlanRequest) error {
	byID := map[string]chatroom.RoomAgent{}
	for _, member := range members {
		byID[member.ID] = member
	}
	mode := request.DeliveryMode
	if mode == "" {
		mode = "auto"
	}
	if mode == "chat" && (len(request.Outputs) > 0 || len(plan.Nodes) > 1 && hasDataEdges(plan.Nodes)) {
		return fmt.Errorf("%w: 纯问答与文件交接要求冲突", chatroom.ErrInvalidArgument)
	}
	// An explicit filename is relative to its receiving member. It can be used
	// independently by two members without colliding in the session directory.
	reserved, err := s.reservedPaths(ctx, *plan)
	if err != nil {
		return err
	}
	feeds := map[string]bool{}
	for _, n := range plan.Nodes {
		for _, id := range n.DependsOn {
			feeds[id] = true
		}
	}
	for i := range plan.Nodes {
		node := &plan.Nodes[i]
		member, ok := byID[node.AgentID]
		if !ok || member.ArtifactDir == "" {
			return fmt.Errorf("%w: 无法定位成员目录", chatroom.ErrInvalidArgument)
		}
		parent := memberDirectory(plan.SessionID, member)
		node.DeliveryMode = mode
		// The legacy router assigned opaque filenames before dependency resolution.
		// Replace them in both directions before saving this new session.
		previous := node.OutputFile
		var specs []chatroom.DeliverySpec
		requested := request.Outputs
		if feeds[node.ID] {
			requested = nil
		}
		for _, spec := range requested {
			if spec.Path != path.Base(spec.Path) || spec.Path == "" || strings.HasPrefix(spec.Path, ".") || strings.ContainsAny(spec.Path, "\\:\x00\r\n") {
				return fmt.Errorf("%w: 请填写成员目录内的文件名", chatroom.ErrInvalidArgument)
			}
			spec.Path = path.Join(parent, spec.Path)
			if spec.Format == "" {
				spec.Format = "stage-markdown"
			}
			specs = append(specs, spec)
		}
		if len(specs) == 0 && plan.CreatedByHost && previous != "" && mode != "chat" {
			specs = []chatroom.DeliverySpec{{Path: previous, Format: node.OutputFormat}}
		}
		if len(specs) == 0 && (mode == "files" || hasDataEdges(plan.Nodes)) {
			specs = []chatroom.DeliverySpec{{Path: taskFile(parent, node.Task, reserved), Format: "stage-markdown"}}
		}
		for _, spec := range specs {
			reserved[strings.ToLower(spec.Path)] = true
		}
		node.OutputFile, node.OutputFormat = "", ""
		node.Outputs = specs
		if len(specs) > 0 {
			node.OutputFile, node.OutputFormat = specs[0].Path, specs[0].Format
			node.DeliveryMode = "files"
		}
		node.OnNeedsFix = nil
		if previous != "" {
			for j := range plan.Nodes {
				kept := plan.Nodes[j].InputFiles[:0]
				for _, file := range plan.Nodes[j].InputFiles {
					if file != previous {
						kept = append(kept, file)
					}
				}
				plan.Nodes[j].InputFiles = kept
			}
		}
	}
	for i := range plan.Nodes {
		for _, dep := range plan.Nodes[i].DependsOn {
			if upstream := planNode(plan, dep); upstream != nil {
				for _, spec := range upstream.Outputs {
					plan.Nodes[i].InputFiles = mergeStrings(plan.Nodes[i].InputFiles, []string{spec.Path})
				}
			}
		}
	}
	return nil
}

func hasDataEdges(nodes []chatroom.PlanNode) bool {
	for _, node := range nodes {
		if len(node.DependsOn) > 0 {
			return true
		}
	}
	return false
}
