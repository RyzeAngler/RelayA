package application

import (
	"context"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

type PlanContextComposer struct {
	consensus   ConsensusReader
	checkpoints CheckpointReader
}

func NewPlanContextComposer(consensus ConsensusReader, checkpoints CheckpointReader) (*PlanContextComposer, error) {
	if consensus == nil || checkpoints == nil {
		return nil, errors.New("plan context requires consensus and checkpoint readers")
	}
	return &PlanContextComposer{consensus: consensus, checkpoints: checkpoints}, nil
}

// Compose supplies pinned project guidance and the handoff for a fresh native session.
func (s *PlanContextComposer) Compose(ctx context.Context, projectID string, agent chatroom.RoomAgent) (string, error) {
	return s.compose(ctx, projectID, agent, false)
}

func (s *PlanContextComposer) ComposeFileContext(ctx context.Context, projectID string, agent chatroom.RoomAgent) (string, error) {
	return s.compose(ctx, projectID, agent, true)
}

func (s *PlanContextComposer) compose(ctx context.Context, projectID string, agent chatroom.RoomAgent, fileSession bool) (string, error) {
	items, err := s.consensus.ListConsensus(ctx, projectID)
	if err != nil {
		return "", err
	}
	var pinned []string
	for _, item := range items {
		if item.Pinned {
			pinned = append(pinned, fmt.Sprintf("- [%s] %s\n%s\n", item.Category, item.Title, item.Content))
		}
	}
	var prompt strings.Builder
	if len(pinned) > 0 {
		sort.Strings(pinned)
		prompt.WriteString("项目共识：\n")
		prompt.WriteString(strings.Join(pinned, ""))
		prompt.WriteByte('\n')
	}
	if agent.ProviderSessionID == "" && agent.ActiveCheckpointID != "" {
		checkpoint, err := s.checkpoints.GetCheckpoint(ctx, agent.ActiveCheckpointID)
		if err != nil {
			return "", err
		}
		if checkpoint.RoomAgentID != agent.ID || checkpoint.CoveredThroughSeq > agent.LastSyncedSeq {
			return "", chatroom.ErrRolloverConflict
		}
		if prompt.Len() > 0 {
			prompt.WriteByte('\n')
		}
		if checkpoint.SummaryFile != "" {
			fmt.Fprintf(&prompt, "上次会话的交接文件：%s\n\n", checkpoint.SummaryFile)
		} else if !fileSession {
			fmt.Fprintf(&prompt, "开启新会话交接摘要（已覆盖至seq %d，不重新灌入旧历史）：\n%s\n", checkpoint.CoveredThroughSeq, checkpoint.SummaryMarkdown)
		}
	}
	return prompt.String(), nil
}

// composePlanTask is evaluated after acquiring the native session gate so a
// queued turn sees the session binding committed by its predecessor.
func composePlanTask(plan chatroom.ExecutionPlan, node chatroom.PlanNode, firstTurn bool) string {
	var prompt strings.Builder
	if firstTurn {
		fmt.Fprintf(&prompt, "[Suxuan Studio Protocol · session_id: %s]\n协同目录 docs/.suxuan/%s/。成员交接交由 Studio 调度，禁止自行启动其他 Agent CLI。每轮按任务卡读取输入。在最终回复中交付完整正文，Studio 会将其保存到输出路径。以 YAML frontmatter 标明 session_id、plan_seq、node_id、agent、role、verdict（done、pass、needs_fix 或 blocked），随后给出结论和证据。\n\n", plan.SessionID, plan.SessionID)
	}
	fmt.Fprintf(&prompt, "[Task · plan-%02d / %s]\n角色：%s\n任务：%s\n", plan.PlanSeq, node.ID, node.Role, node.Task)
	if len(node.InputFiles) > 0 {
		fmt.Fprintf(&prompt, "输入文件：\n- %s\n", strings.Join(node.InputFiles, "\n- "))
	}
	fmt.Fprintf(&prompt, "输出路径：%s", node.OutputFile)
	if node.Role == "verifier" {
		prompt.WriteString("\n回执格式：第一行用三个短横线开始 YAML，不要放进代码块。实际核验通过填 pass，需修订填 needs_fix，无法核验填 blocked。示例：\n---\nverdict: needs_fix\n---\n正文写本次核验结论和具体依据。")
	}
	for _, dep := range node.DependsOn {
		if predecessor := planNode(&plan, dep); predecessor != nil && predecessor.Status == chatroom.NodeStatusSkipped {
			fmt.Fprintf(&prompt, "\n已跳过 %s，其输出可能缺失。跳过原因：%s", predecessor.Title, predecessor.ErrorText)
		}
	}
	return prompt.String()
}

func composeMemberTask(plan chatroom.ExecutionPlan, node chatroom.PlanNode, member chatroom.RoomAgent, first bool) string {
	var prompt strings.Builder
	if first {
		folder := memberDirectory(plan.SessionID, member)
		fmt.Fprintf(&prompt, "本次会话你的交付目录是 %s/，会话共享记忆在 %s/memory.jsonl。按任务读取输入文件。需要交付的文件请直接写入自己的目录，最终回复列出相对于项目的文件路径。普通问答直接回答即可。\n\n阶段 Markdown 使用以下模板，替换占位文字；没有待处理事项时删除最后一节。任务指定的原样文档或 JSON 使用指定格式。\n\n%s\n\n", folder, path.Dir(folder), strings.TrimSpace(chatroom.StageDeliveryTemplate))
	}
	prompt.WriteString(node.Task)
	if len(node.InputFiles) > 0 {
		fmt.Fprintf(&prompt, "\n\n输入文件：\n- %s", strings.Join(node.InputFiles, "\n- "))
	}
	if len(node.Outputs) > 0 {
		prompt.WriteString("\n\n交付文件：")
		for _, spec := range node.Outputs {
			fmt.Fprintf(&prompt, "\n- %s", spec.Path)
			if spec.Format == "raw" {
				prompt.WriteString("（使用任务指定的原样格式）")
			}
		}
	} else if node.OutputFile != "" {
		fmt.Fprintf(&prompt, "\n\n交付文件：\n- %s", node.OutputFile)
	}
	return prompt.String()
}
