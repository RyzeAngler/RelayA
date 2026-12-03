package application

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

type RoomAgentSettings struct {
	ModelName       *string `json:"model_name"`
	ReasoningEffort *string `json:"reasoning_effort"`
	FastMode        *bool   `json:"fast_mode"`
}

func (s *WorkspaceService) PatchRoomAgent(ctx context.Context, id string, patch RoomAgentSettings) (chatroom.RoomAgent, error) {
	agent, err := s.GetRoomAgent(ctx, id)
	if err != nil {
		return agent, err
	}
	lock, err := s.roomLifecycle(ctx, agent.RoomID)
	if err != nil {
		return agent, err
	}
	lock.RLock()
	defer lock.RUnlock()
	err = s.turns.WithIdleAgents(ctx, []string{id}, func() error {
		current, err := s.GetRoomAgent(ctx, id)
		if err != nil {
			return err
		}
		switch current.TurnStatus {
		case "running", "stopping", "tui_attached":
			return chatroom.ErrAgentBusy
		}
		if patch.ModelName != nil {
			current.ModelName = strings.TrimSpace(*patch.ModelName)
		}
		if patch.ReasoningEffort != nil {
			current.ReasoningEffort = strings.TrimSpace(*patch.ReasoningEffort)
		}
		if patch.FastMode != nil {
			current.FastMode = *patch.FastMode
		}
		if err := s.validateRoomAgentSettings(ctx, current); err != nil {
			return err
		}
		if err := s.UpdateRoomAgent(ctx, current); err != nil {
			return err
		}
		agent, err = s.GetRoomAgent(ctx, id)
		return err
	})
	return agent, err
}

func (s *WorkspaceService) validateRoomAgentSettings(ctx context.Context, agent chatroom.RoomAgent) error {
	if agentruntime.ValidateAgentType(agent.AgentType) != nil {
		return fmt.Errorf("%w: unknown room agent type", chatroom.ErrInvalidArgument)
	}
	if strings.TrimSpace(agent.DisplayName) == "" {
		return fmt.Errorf("%w: display name is required", chatroom.ErrInvalidArgument)
	}
	if _, builtin := agentruntime.AgentInfo(agent.AgentType); !builtin {
		if !agent.FastMode && agent.ReasoningEffort == "" {
			return nil
		}
		driver, err := s.turns.config.Drivers.Lookup(agent.AgentType)
		if err != nil {
			return err
		}
		provider, ok := driver.(interface {
			Models(context.Context, bool) (agentruntime.ModelCatalog, error)
		})
		if !ok {
			return fmt.Errorf("%w: adapter has no model catalog", chatroom.ErrInvalidArgument)
		}
		catalog, err := provider.Models(ctx, false)
		if err != nil {
			return err
		}
		return validateModelOptions(catalog, agent)
	}
	if agent.AgentType != agentruntime.Codex && agent.FastMode {
		return fmt.Errorf("%w: fast override is not exposed by this driver", chatroom.ErrInvalidArgument)
	}
	if validReasoningEffort(agent.AgentType, agent.ReasoningEffort) {
		return nil
	}
	return fmt.Errorf("%w: unsupported reasoning effort %q", chatroom.ErrInvalidArgument, agent.ReasoningEffort)
}

func validateModelOptions(catalog agentruntime.ModelCatalog, agent chatroom.RoomAgent) error {
	selected := agent.ModelName
	if selected == "" {
		selected = catalog.DefaultModel
	}
	fast, efforts := catalog.SupportsFastMode, catalog.ReasoningEfforts
	index := slices.IndexFunc(catalog.Models, func(option agentruntime.ModelOption) bool { return option.ID == selected })
	if index >= 0 {
		option := catalog.Models[index]
		fast = option.SupportsFastMode
		if option.ReasoningEfforts != nil {
			efforts = option.ReasoningEfforts
		}
	} else if selected != "" && !catalog.CustomAllowed {
		return fmt.Errorf("%w: unsupported model %q", chatroom.ErrInvalidArgument, selected)
	}
	if agent.FastMode && !fast {
		return fmt.Errorf("%w: fast mode is not exposed by this model", chatroom.ErrInvalidArgument)
	}
	if agent.ReasoningEffort != "" && !slices.Contains(efforts, agent.ReasoningEffort) {
		return fmt.Errorf("%w: unsupported reasoning effort %q", chatroom.ErrInvalidArgument, agent.ReasoningEffort)
	}
	return nil
}

func validReasoningEffort(kind agentruntime.AgentType, effort string) bool {
	if effort == "" {
		return true
	}
	switch kind {
	case agentruntime.Codex:
		return slices.Contains([]string{"none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra"}, effort)
	case agentruntime.Antigravity:
		return slices.Contains([]string{"low", "medium", "high", "xhigh", "max"}, effort)
	case agentruntime.DeepSeekHarness:
		return slices.Contains([]string{"off", "low", "high", "max"}, effort)
	default:
		return false
	}
}
