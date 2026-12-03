package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

type ContextComposer struct {
	projects    ProjectStore
	rooms       RoomStore
	messages    MessageStore
	consensus   ConsensusStore
	checkpoints CheckpointReader
}

type contextSnapshot struct {
	agent    chatroom.RoomAgent
	cutoff   int64
	trigger  int64
	messages []chatroom.RoomMessage
	items    []chatroom.ConsensusItem
}

func NewContextComposer(projects ProjectStore, rooms RoomStore, messages MessageStore, consensus ConsensusStore, checkpoints CheckpointReader) (*ContextComposer, error) {
	if projects == nil || rooms == nil || messages == nil || consensus == nil || checkpoints == nil {
		return nil, errors.New("context composer requires all project, room, message, consensus and checkpoint dependencies")
	}
	return &ContextComposer{projects: projects, rooms: rooms, messages: messages, consensus: consensus, checkpoints: checkpoints}, nil
}

func (s *ContextComposer) Compose(ctx context.Context, agentID string) (ComposedContext, error) {
	return s.compose(ctx, agentID, -1)
}

// ComposeThrough excludes later queued triggers from an earlier agent turn.
func (s *ContextComposer) ComposeThrough(ctx context.Context, agentID string, through int64) (ComposedContext, error) {
	if through < 0 {
		return ComposedContext{}, fmt.Errorf("%w: negative context cutoff", chatroom.ErrInvalidArgument)
	}
	return s.compose(ctx, agentID, through)
}

func (s *ContextComposer) compose(ctx context.Context, agentID string, through int64) (ComposedContext, error) {
	snapshot, err := s.snapshot(ctx, agentID, through)
	if err != nil {
		return ComposedContext{}, err
	}
	consensus, digest := renderConsensus(snapshot.items)
	included := !consensusWasSynced(snapshot, digest)
	var prompt strings.Builder
	if included {
		prompt.WriteString(consensus)
	}
	if err := s.appendContextBody(ctx, &prompt, snapshot); err != nil {
		return ComposedContext{}, err
	}
	return ComposedContext{
		Prompt: prompt.String(), CutoffSeq: snapshot.cutoff,
		ConsensusDigest: digest, ConsensusIncluded: included,
	}, nil
}

func (s *ContextComposer) snapshot(ctx context.Context, agentID string, through int64) (contextSnapshot, error) {
	agent, err := s.rooms.GetRoomAgent(ctx, agentID)
	if err != nil {
		return contextSnapshot{}, err
	}
	room, err := s.rooms.GetRoom(ctx, agent.RoomID)
	if err != nil {
		return contextSnapshot{}, err
	}
	project, err := s.projects.GetProject(ctx, room.ProjectID)
	if err != nil {
		return contextSnapshot{}, err
	}
	cutoff, err := s.messages.MaxMessageSeq(ctx, room.ID)
	if err != nil {
		return contextSnapshot{}, err
	}
	if through >= 0 && through < cutoff {
		cutoff = through
	}
	if cutoff < agent.LastSyncedSeq {
		return contextSnapshot{}, fmt.Errorf("%w: context trigger precedes synced cursor", chatroom.ErrConflict)
	}
	messages, err := s.messages.MessagesAfter(ctx, room.ID, agent.LastSyncedSeq)
	if err != nil {
		return contextSnapshot{}, err
	}
	items, err := s.consensus.ListConsensus(ctx, project.ID)
	if err != nil {
		return contextSnapshot{}, err
	}
	return contextSnapshot{agent: agent, cutoff: cutoff, trigger: through, messages: messages, items: items}, nil
}

func renderConsensus(items []chatroom.ConsensusItem) (string, string) {
	blocks := make([]string, 0, len(items))
	for _, item := range items {
		blocks = append(blocks, fmt.Sprintf("- [%s] %s\n%s\n", item.Category, item.Title, item.Content))
	}
	sort.Strings(blocks)
	text := "项目共识：\n" + strings.Join(blocks, "")
	digest := sha256.Sum256([]byte(text))
	return text, hex.EncodeToString(digest[:])
}

func consensusWasSynced(snapshot contextSnapshot, digest string) bool {
	for _, message := range snapshot.messages {
		ownCompleted := message.SenderKind == "agent" && message.SenderAgentID == snapshot.agent.ID && message.Status == "completed"
		if !ownCompleted {
			continue
		}
		for _, event := range message.TraceSteps {
			previous, ok := agentruntime.ContextSyncedDigest(event, snapshot.agent.ProviderSessionID, snapshot.agent.LastSyncedSeq)
			if ok && previous == digest {
				return true
			}
		}
	}
	return false
}

func (s *ContextComposer) appendContextBody(ctx context.Context, prompt *strings.Builder, snapshot contextSnapshot) error {
	startContextSection(prompt, fmt.Sprintf("新增发言（%d < seq <= %d）", snapshot.agent.LastSyncedSeq, snapshot.cutoff))
	if err := s.appendCheckpoint(ctx, prompt, snapshot.agent); err != nil {
		return err
	}
	if err := s.appendParallel(ctx, prompt, snapshot.agent); err != nil {
		return err
	}
	appendMessages(prompt, snapshot)
	return nil
}

func appendMessages(prompt *strings.Builder, snapshot contextSnapshot) {
	current := currentInput(snapshot)
	for i, message := range snapshot.messages {
		own := message.SenderKind == "agent" && message.SenderAgentID == snapshot.agent.ID
		if i == current || own || message.InProgress() || message.Seq > snapshot.cutoff {
			continue
		}
		fmt.Fprintf(prompt, "\n[%d][%s:%s]\n%s\n", message.Seq, message.SenderKind, message.SenderAgentID, message.ContentMarkdown)
	}
	startContextSection(prompt, "本轮输入：")
	if current >= 0 {
		prompt.WriteString(snapshot.messages[current].ContentMarkdown)
		prompt.WriteByte('\n')
	}
}

func currentInput(snapshot contextSnapshot) int {
	current := -1
	for i, message := range snapshot.messages {
		if message.SenderKind != "user" || message.InProgress() || message.Seq > snapshot.cutoff {
			continue
		}
		if snapshot.trigger < 0 || message.Seq == snapshot.trigger {
			current = i
		}
	}
	return current
}

func startContextSection(prompt *strings.Builder, title string) {
	if prompt.Len() > 0 {
		prompt.WriteByte('\n')
	}
	prompt.WriteString(title)
	prompt.WriteByte('\n')
}

func (s *ContextComposer) appendCheckpoint(ctx context.Context, prompt *strings.Builder, agent chatroom.RoomAgent) error {
	if agent.ProviderSessionID != "" || agent.ActiveCheckpointID == "" {
		return nil
	}
	checkpoint, err := s.checkpoints.GetCheckpoint(ctx, agent.ActiveCheckpointID)
	if err != nil {
		return err
	}
	if checkpoint.RoomAgentID != agent.ID || checkpoint.CoveredThroughSeq > agent.LastSyncedSeq {
		return chatroom.ErrRolloverConflict
	}
	startContextSection(prompt, fmt.Sprintf("开启新会话交接摘要（已覆盖至seq %d，不重新灌入旧历史）：", checkpoint.CoveredThroughSeq))
	fmt.Fprintln(prompt, checkpoint.SummaryMarkdown)
	return nil
}

func (s *ContextComposer) appendParallel(ctx context.Context, prompt *strings.Builder, agent chatroom.RoomAgent) error {
	agents, err := s.rooms.ListRoomAgents(ctx, agent.RoomID)
	if err != nil {
		return err
	}
	for _, other := range agents {
		if other.ID != agent.ID && (other.TurnStatus == "running" || other.TurnStatus == "stopping") {
			startContextSection(prompt, fmt.Sprintf("并行协作知情：%s（%s）正在处理该聊天室的另一轮任务，请协调共享文件改动。", other.DisplayName, other.ID))
		}
	}
	return nil
}

// composePlanTask is evaluated after acquiring the native session gate so a
// queued turn sees the session binding committed by its predecessor.
func composePlanTask(plan chatroom.ExecutionPlan, node chatroom.PlanNode, firstTurn bool) string {
	var prompt strings.Builder
	if firstTurn {
		fmt.Fprintf(&prompt, "[Suxuan Studio Protocol · session_id: %s]\n协同目录 docs/.suxuan/%s/。成员交接交由 Studio 调度，禁止自行启动其他 Agent CLI。每轮按任务卡读取输入。可写时把结果写到输出路径，只读时把同样内容放在最终回复。以 YAML frontmatter 标明 session_id、plan_seq、node_id、agent、role、verdict（done、pass、needs_fix 或 blocked），随后给出结论和证据。\n\n", plan.SessionID, plan.SessionID)
	}
	fmt.Fprintf(&prompt, "[Task · plan-%02d / %s]\n角色：%s（%s）\n任务：%s\n", plan.PlanSeq, node.ID, node.Role, node.Mode, node.Task)
	if len(node.InputFiles) > 0 {
		fmt.Fprintf(&prompt, "输入文件：\n- %s\n", strings.Join(node.InputFiles, "\n- "))
	}
	fmt.Fprintf(&prompt, "输出路径：%s", node.OutputFile)
	if node.Mode == chatroom.ModeReadOnly {
		prompt.WriteString("\n本轮只读。优先用文件读取工具查看输入文件和项目资料，在最终回复中交付正文。")
	}
	if node.Role == "verifier" {
		prompt.WriteString("\n回执格式：第一行用三个短横线开始 YAML，不要放进代码块。实际核验通过填 pass，需修订填 needs_fix，无法核验填 blocked。示例：\n---\nverdict: needs_fix\n---\n正文写本次核验结论和具体依据。")
	}
	for _, dep := range node.DependsOn {
		if predecessor := planNode(&plan, dep); predecessor != nil && predecessor.Status == chatroom.NodeStatusSkipped {
			fmt.Fprintf(&prompt, "\n已人工跳过 %s，其输出可能缺失。裁决说明：%s", predecessor.Title, predecessor.ErrorText)
		}
	}
	return prompt.String()
}

// planContext reuses the project's pinned guidance and a member's rollover summary.
func (s *ContextComposer) planContext(ctx context.Context, projectID string, agent chatroom.RoomAgent) (string, error) {
	items, err := s.consensus.ListConsensus(ctx, projectID)
	if err != nil {
		return "", err
	}
	var prompt strings.Builder
	var pinned []chatroom.ConsensusItem
	for _, item := range items {
		if item.Pinned {
			pinned = append(pinned, item)
		}
	}
	if len(pinned) > 0 {
		text, _ := renderConsensus(pinned)
		prompt.WriteString(text)
		prompt.WriteByte('\n')
	}
	if err := s.appendCheckpoint(ctx, &prompt, agent); err != nil {
		return "", err
	}
	return prompt.String(), nil
}
