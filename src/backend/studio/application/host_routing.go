package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

var ErrHostRouting = errors.New("主持人分工失败")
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
			return nil, fmt.Errorf("%s 未提供只读分工能力", kind)
		}
		return registry.Lookup(kind)
	}
	return nil, fmt.Errorf("未发现可用的 %s", kind)
}

// Host routing uses a native session distinct from the member's working session.
func (s *RoomService) routeWithHost(ctx context.Context, room chatroom.Room, members []chatroom.RoomAgent, input PostMessageRequest, runID string) (RunSpec, error) {
	var empty RunSpec
	hostID := room.HostAgentID
	if input.TemporaryHostAgentID != "" {
		hostID = input.TemporaryHostAgentID
	}
	index := slices.IndexFunc(members, func(m chatroom.RoomAgent) bool { return m.ID == hostID })
	if index < 0 {
		return empty, ErrHostRequired
	}
	host := members[index]
	driver, err := resolveHostDriver(ctx, s.config.Drivers, host.AgentType)
	if err != nil {
		return empty, fmt.Errorf("%w: %s: %w", ErrHostRequired, host.DisplayName, err)
	}
	project, err := s.config.Projects.GetProject(ctx, room.ProjectID)
	if err != nil {
		return empty, err
	}
	history, err := s.config.Runs.ListRuns(ctx, room.ID, room.ActiveSessionID)
	if err != nil {
		return empty, err
	}
	var artifacts, labels []string
	for _, run := range history {
		for _, turn := range run.Turns {
			for _, ref := range turn.Deliveries {
				artifacts = append(artifacts, ref.Path)
			}
		}
	}
	tokens, _, err := parseMentions(input.ContentMarkdown, input.Mentions, members)
	if err != nil {
		return empty, err
	}
	for _, m := range members {
		labels = append(labels, m.ArtifactDir)
		for i := range tokens {
			if tokens[i].AgentID == m.ID {
				tokens[i].DisplayName = m.ArtifactDir
			}
		}
	}
	payload, err := json.Marshal(map[string]any{"request": displayMentionText(input.ContentMarkdown, tokens), "members": labels, "available_files": artifacts})
	if err != nil {
		return empty, err
	}
	key, session := "host-"+room.ActiveSessionID+"-"+host.ID, room.HostProviderSessionID
	if input.TemporaryHostAgentID != "" {
		key = "once-" + runID
		session = ""
	}
	request := agentruntime.TurnRequest{RoomAgentID: key, WorkingDir: project.RootPath, ProviderSessionID: session, NoFileEditHint: true, Model: host.ModelName, ReasoningEffort: host.ReasoningEffort, FastMode: host.FastMode, Prompt: string(payload), SubmissionID: runID}
	if session == "" {
		request.Prompt = dispatchInstructions + "\n" + request.Prompt
	}
	for attempt := 0; attempt < 2; attempt++ {
		output, sessionID, err := hostTurn(ctx, driver, request, members)
		if err != nil {
			return empty, fmt.Errorf("%w: %w", ErrHostRouting, err)
		}
		if request.ProviderSessionID == "" {
			if input.TemporaryHostAgentID == "" {
				if err := s.config.Rooms.BindHostSession(ctx, room.ID, room.ActiveSessionID, host.ID, sessionID); err != nil {
					return empty, err
				}
			} else if sessionID == room.HostProviderSessionID {
				return empty, fmt.Errorf("%w: temporary host session collision", ErrHostRouting)
			}
			request.ProviderSessionID = sessionID
		}
		spec, err := decodeMemberWork(output, members)
		if err == nil {
			_, err = spec.materialize(chatroom.Run{ID: runID, RoomID: room.ID, SessionID: room.ActiveSessionID, TriggerMsgID: runID}, members, input)
		}
		if err == nil {
			return spec, nil
		}
		if attempt == 1 {
			return empty, fmt.Errorf("%w: %w", ErrHostRouting, err)
		}
		request.Prompt = fmt.Sprintf("分工校验失败：%v。请按以下契约更正 JSON。\n%s\n%s", err, dispatchInstructions, payload)
	}
	return empty, ErrHostRouting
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

type OrchestrationPatch struct {
	HostAgentID   *string `json:"host_agent_id"`
	AlwaysUseHost *bool   `json:"always_use_host"`
}

func (s *RoomService) Configure(ctx context.Context, roomID string, patch OrchestrationPatch) (chatroom.Room, error) {
	release, err := s.hostGate.Acquire(ctx, roomID)
	if err != nil {
		return chatroom.Room{}, err
	}
	defer release()
	room, err := s.config.Rooms.GetRoom(ctx, roomID)
	if err != nil {
		return room, err
	}
	if patch.HostAgentID != nil {
		room.HostAgentID = *patch.HostAgentID
		if room.HostAgentID != "" {
			members, err := s.config.Rooms.ListRoomAgents(ctx, roomID)
			if err != nil {
				return room, err
			}
			index := slices.IndexFunc(members, func(member chatroom.RoomAgent) bool { return member.ID == room.HostAgentID })
			if index < 0 {
				return room, fmt.Errorf("%w: 主持人已离开会话", chatroom.ErrInvalidArgument)
			}
			if _, err := resolveHostDriver(ctx, s.config.Drivers, members[index].AgentType); err != nil {
				return room, fmt.Errorf("%w: %w", chatroom.ErrInvalidArgument, err)
			}
		}
	}
	if patch.AlwaysUseHost != nil {
		room.AlwaysUseHost = *patch.AlwaysUseHost
	}
	return s.config.Rooms.UpdateOrchestration(ctx, roomID, room.HostAgentID, room.AlwaysUseHost)
}
