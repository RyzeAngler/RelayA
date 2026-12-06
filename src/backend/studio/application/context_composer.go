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

type TurnContextComposer struct {
	consensus   ConsensusReader
	checkpoints CheckpointReader
}

func NewTurnContextComposer(consensus ConsensusReader, checkpoints CheckpointReader) (*TurnContextComposer, error) {
	if consensus == nil || checkpoints == nil {
		return nil, errors.New("turn context requires consensus and checkpoint readers")
	}
	return &TurnContextComposer{consensus: consensus, checkpoints: checkpoints}, nil
}

// Compose supplies pinned project guidance and the handoff for a fresh native session.
func (s *TurnContextComposer) Compose(ctx context.Context, projectID string, agent chatroom.RoomAgent) (string, error) {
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
		if checkpoint.SummaryFile == "" {
			return "", fmt.Errorf("%w: handoff checkpoint has no summary file", chatroom.ErrConflict)
		}
		fmt.Fprintf(&prompt, "上次会话的交接文件：%s\n\n", checkpoint.SummaryFile)
	}
	return prompt.String(), nil
}

func composeMemberTask(run chatroom.Run, node chatroom.Turn, member chatroom.RoomAgent, first bool) string {
	var prompt strings.Builder
	if first {
		folder := memberDirectory(run.SessionID, member)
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
	}
	return prompt.String()
}
