package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

var ErrHostPlanning = errors.New("主持人规划失败")
var ErrHostRequired = errors.New("这次请谁安排？")

// Consult the discovered capabilities, then resolve the executable again.
func resolveHostDriver(ctx context.Context, registry StudioDriverRegistry, kind agentruntime.AgentType) (StudioDriver, error) {
	entries, err := registry.Catalog(ctx)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if entry.AgentType != kind {
			continue
		}
		if !entry.Available {
			return nil, fmt.Errorf("%s 当前不可用。%s", kind, entry.Diagnostic)
		}
		if !entry.Capabilities.StudioChat || !entry.Capabilities.ReadOnly {
			return nil, fmt.Errorf("%s 未提供只读规划能力", kind)
		}
		return registry.Lookup(kind)
	}
	return nil, fmt.Errorf("未发现可用的 %s", kind)
}

type hostDraft struct {
	Summary string              `json:"summary"`
	Nodes   []chatroom.PlanNode `json:"nodes"`
}

const hostInstructions = `你是素弦房间的独立主持人。只规划，不修改文件，不在 shell 启动任何 Agent。只输出单个 JSON 对象，包含 summary 和 nodes。
task 只描述任务与验收条件，执行端统一封装 Markdown 产物和 YAML frontmatter。请勿要求节点省略该封装。
节点必须有 id、title、agent_id、role、task、depends_on、input_files、output_file。只使用提供的成员 ID。
role 限 analyst、developer、verifier、summarizer，表示节点职责。
没有先后关系的节点使用空的 depends_on。有依赖的节点填写 depends_on，把上游输出路径加入 input_files。
核验节点提供 on_needs_fix 对象，return_to_node_id 指向所核验的祖先，max_rounds 不超过给出的上限。
每个 output_file 使用给出的 output_prefix 加独立文件名和 .md 后缀。已有产物只用作输入。`

// Each host session gets a dedicated native driver key, including when the
// selected room member also has a worker turn in progress.
func (s *PlanService) hostDraft(ctx context.Context, room chatroom.Room, project chatroom.Project, members []chatroom.RoomAgent, plan chatroom.ExecutionPlan, text, temporaryHostAgentID string) (hostDraft, error) {
	hostID := room.HostAgentID
	if temporaryHostAgentID != "" {
		hostID = temporaryHostAgentID
	}
	var host chatroom.RoomAgent
	roster := make([]map[string]string, 0, len(members))
	for _, member := range members {
		roster = append(roster, map[string]string{"agent_id": member.ID, "display_name": member.DisplayName, "type": string(member.AgentType)})
		if member.ID == hostID {
			host = member
		}
	}
	if host.ID == "" {
		if hostID != "" {
			return hostDraft{}, fmt.Errorf("%w 所选成员已离开会话。", ErrHostRequired)
		}
		return hostDraft{}, ErrHostRequired
	}
	driver, err := resolveHostDriver(ctx, s.drivers, host.AgentType)
	if err != nil {
		if ctx.Err() != nil {
			return hostDraft{}, ctx.Err()
		}
		return hostDraft{}, fmt.Errorf("%w %s 当前不可用：%w", ErrHostRequired, host.DisplayName, err)
	}
	history, err := s.plans.ListPlans(ctx, room.ID, room.ActiveSessionID)
	if err != nil {
		return hostDraft{}, err
	}
	var artifacts []string
	for _, previous := range history {
		for _, node := range previous.Nodes {
			if chatroom.IsFileSession(plan.SessionID) {
				for _, ref := range node.Deliveries {
					artifacts = append(artifacts, ref.Path)
				}
			} else if node.Verdict != "" && node.OutputFile != "" {
				artifacts = append(artifacts, node.OutputFile)
			}
		}
	}
	prefix := path.Join("docs/.suxuan", room.ActiveSessionID, plan.ID) + "-"
	instructions := hostInstructions
	values := map[string]any{"request": text, "members": roster, "available_artifacts": artifacts, "max_rounds": room.MaxHandoffHops, "output_prefix": prefix}
	if chatroom.IsFileSession(plan.SessionID) {
		instructions = dispatchInstructions
		labels := make([]string, 0, len(members))
		tokens, _, err := parsePlanMentions(text, nil, members)
		if err != nil {
			return hostDraft{}, err
		}
		for _, m := range members {
			labels = append(labels, m.ArtifactDir)
		}
		for i := range tokens {
			for _, m := range members {
				if m.ID == tokens[i].AgentID {
					tokens[i].DisplayName = m.ArtifactDir
					break
				}
			}
		}
		values = map[string]any{"request": displayMentionText(text, tokens), "members": labels, "available_files": artifacts}
	}
	payload, err := json.Marshal(values)
	if err != nil {
		return hostDraft{}, err
	}
	providerSessionID := room.HostProviderSessionID
	driverKey := "host-" + room.ActiveSessionID + "-" + host.ID
	if temporaryHostAgentID != "" {
		// A one-message choice has no right to resume or replace the room host.
		providerSessionID = ""
		driverKey = "once-" + plan.ID
	}
	prompt := string(payload)
	if providerSessionID == "" {
		prompt = instructions + "\n" + prompt
	}
	request := agentruntime.TurnRequest{
		RoomAgentID: driverKey,
		WorkingDir:  project.RootPath, ProviderSessionID: providerSessionID,
		NoFileEditHint: true, Model: host.ModelName, ReasoningEffort: host.ReasoningEffort,
		FastMode: host.FastMode, Prompt: prompt, SubmissionID: plan.ID,
	}
	err = s.events.PublishRoomEvent(ctx, chatroom.RoomEvent{
		ID: uuid.NewString(), Type: "plan.planning", OccurredAt: time.Now().UTC(),
		RoomID: room.ID, ProjectID: room.ProjectID, RoomAgentID: host.ID,
		SessionID: room.ActiveSessionID, ClientSubmissionID: plan.ClientSubmissionID,
	})
	if err != nil {
		return hostDraft{}, err
	}
	for attempt := 1; ; attempt++ {
		output, sessionID, err := hostTurn(ctx, driver, request, members)
		if err != nil {
			if ctx.Err() != nil {
				return hostDraft{}, ctx.Err()
			}
			// The executable can disappear between lookup and a driver turn.
			if _, availableErr := resolveHostDriver(ctx, s.drivers, host.AgentType); availableErr != nil {
				return hostDraft{}, fmt.Errorf("%w %s：%w", ErrHostRequired, host.DisplayName, errors.Join(err, availableErr))
			}
			return hostDraft{}, fmt.Errorf("%w: %w", ErrHostPlanning, err)
		}
		if request.ProviderSessionID == "" {
			if temporaryHostAgentID == "" {
				if err := s.rooms.BindHostSession(ctx, room.ID, room.ActiveSessionID, host.ID, sessionID); err != nil {
					return hostDraft{}, err
				}
			} else if sessionID == room.HostProviderSessionID {
				return hostDraft{}, fmt.Errorf("%w: 临时主持人与默认主持人共用了原生会话", ErrHostPlanning)
			}
			request.ProviderSessionID = sessionID
		}
		var draft hostDraft
		if chatroom.IsFileSession(plan.SessionID) {
			draft, err = decodeMemberWork(output, plan.SessionID, members)
		} else {
			draft, err = decodeHostDraft(output)
		}
		if err == nil {
			err = chatroom.ValidatePlanNodes(room.ActiveSessionID, draft.Nodes, members, room.MaxHandoffHops)
		}
		if err == nil && !chatroom.IsFileSession(plan.SessionID) {
			for _, node := range draft.Nodes {
				if !strings.HasPrefix(node.OutputFile, prefix) {
					err = errors.New("output_file must start with " + prefix)
					break
				}
			}
		}
		if err == nil {
			attachDependencyOutputs(draft.Nodes)
			return draft, nil
		}
		if attempt == 2 {
			return hostDraft{}, fmt.Errorf("%w: %w", ErrHostPlanning, err)
		}
		request.Prompt = fmt.Sprintf("计划校验失败：%v。按以下契约返回更正后的完整 JSON。\n%s\n%s", err, instructions, payload)
	}
}

func hostTurn(ctx context.Context, driver StudioDriver, request agentruntime.TurnRequest, members []chatroom.RoomAgent) (string, string, error) {
	var output strings.Builder
	sessionID := request.ProviderSessionID
	completed := false
	err := driver.RunTurn(ctx, request, func(event agentruntime.NormalizedStreamEvent) error {
		if len(event.TouchedFiles) > 0 {
			return errors.New("主持人报告修改了项目文件")
		}
		if id := event.ProviderSessionID; id != "" {
			if sessionID != "" && sessionID != id {
				return errors.New("主持人的原生会话发生变化")
			}
			for _, member := range members {
				if member.ProviderSessionID == id {
					return errors.New("主持人与工作成员共用了原生会话")
				}
			}
			sessionID = id
		}
		switch event.Type {
		case agentruntime.TextDelta:
			if output.Len()+len(event.Text) > 256<<10 {
				return errors.New("主持人输出超过大小限制")
			}
			output.WriteString(event.Text)
		case agentruntime.Completed:
			if event.FinalText != "" {
				if len(event.FinalText) > 256<<10 {
					return errors.New("主持人输出超过大小限制")
				}
				output.Reset()
				output.WriteString(event.FinalText)
			}
			completed = true
		case agentruntime.Failed:
			return fmt.Errorf("主持人执行失败: %s", event.Error)
		case agentruntime.Cancelled:
			return context.Canceled
		}
		return nil
	})
	if err == nil && (!completed || sessionID == "") {
		err = errors.New("主持人未返回已完成的独立会话")
	}
	return output.String(), sessionID, err
}

func decodeHostDraft(output string) (hostDraft, error) {
	value := strings.TrimSpace(output)
	if strings.HasPrefix(value, "```json\n") && strings.HasSuffix(value, "\n```") {
		value = strings.TrimSuffix(strings.TrimPrefix(value, "```json\n"), "\n```")
	}
	var draft hostDraft
	decoder := json.NewDecoder(strings.NewReader(value))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&draft); err != nil {
		return draft, err
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return draft, errors.New("主持人只能返回一个 JSON 对象")
	}
	if strings.TrimSpace(draft.Summary) == "" {
		return draft, errors.New("缺少计划摘要")
	}
	for index := range draft.Nodes {
		n := &draft.Nodes[index]
		if n.DependsOn == nil || n.InputFiles == nil {
			return draft, fmt.Errorf("节点 %q 的 depends_on 和 input_files 必须是数组；没有条目时传 []", n.ID)
		}
		if n.Status != "" && n.Status != chatroom.NodeStatusPending || n.Round != 0 || n.MessageID != "" || n.ErrorText != "" || n.Verdict != "" {
			return draft, errors.New("草案不能设置执行结果")
		}
		n.Status = chatroom.NodeStatusPending
	}
	return draft, nil
}
