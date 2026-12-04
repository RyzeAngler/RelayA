package drivers

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

type AntigravityDriver struct{ config CommandConfig }

func NewAntigravity(config CommandConfig) (*AntigravityDriver, error) {
	normalized, err := normalizeConfig(config)
	if err != nil {
		return nil, err
	}
	return &AntigravityDriver{config: normalized}, nil
}

func antigravityEfforts() []string { return []string{"low", "medium", "high", "xhigh", "max"} }

func (*AntigravityDriver) ModelSettingsCatalog(ctx context.Context) (agentruntime.ModelCatalog, error) {
	return agentruntime.ModelCatalog{CustomAllowed: true, ReasoningEfforts: antigravityEfforts()}, ctx.Err()
}

func (*AntigravityDriver) AgentType() agentruntime.AgentType { return agentruntime.Antigravity }

func (d *AntigravityDriver) RunTurn(ctx context.Context, request agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
	if request.FastMode {
		return errors.New("Antigravity CLI 未提供独立极速模式")
	}
	args := []string{"--input-format", "stream-json", "--output-format", "stream-json"}
	if request.ProviderSessionID != "" {
		args = append(args, "--conversation", request.ProviderSessionID)
	}
	if request.NoFileEditHint {
		args = append(args, "--mode=plan")
	}
	if request.Model != "" {
		args = append(args, "--model", request.Model)
	}
	if request.ReasoningEffort != "" {
		args = append(args, "--effort", request.ReasoningEffort)
	}
	input, err := json.Marshal(struct {
		Event   string `json:"event"`
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	}{Event: "user", Message: struct {
		Content string `json:"content"`
	}{Content: request.Prompt}})
	if err != nil {
		return fmt.Errorf("encode Antigravity stdin prompt: %w", err)
	}
	command := processRequest{config: d.config, args: args, workingDir: request.WorkingDir, input: string(input) + "\n"}
	return runStructuredTurn(ctx, request, command, d.nativeHint(), parseAntigravity, emit)
}

func (d *AntigravityDriver) nativeHint() string {
	return filepath.Join(nativeHome(d.config, "HOME", ""), ".gemini", "antigravity-cli")
}

func (d *AntigravityDriver) Describe(ctx context.Context) (agentruntime.CatalogEntry, error) {
	return describeCommand(ctx, d.config, agentruntime.CatalogEntry{
		AgentType: agentruntime.Antigravity, NativeStorageHint: d.nativeHint(),
		DesktopAppAvailable: antigravityDesktopAvailable(d.config),
		InstallHint:         "安装官方 agy CLI（https://antigravity.google/docs/cli/）；仅安装桌面 App 不等于安装 CLI。",
		VisibilityBoundary:  "会话可在 agy 终端 /resume 续聊；antigravity-cli 与桌面 App 目录独立，不自动反向同步桌面侧边栏。",
	})
}

type antigravityStep struct {
	ConversationID string          `json:"conversation_id"`
	State          string          `json:"state"`
	StepType       string          `json:"step_type"`
	TextDelta      string          `json:"text_delta"`
	ToolName       string          `json:"tool_name"`
	Usage          json.RawMessage `json:"usage"`
	ToolInfo       struct {
		Name       string          `json:"name"`
		Parameters json.RawMessage `json:"parameters"`
	} `json:"tool_info"`
}

type antigravityEvent struct {
	Event          string          `json:"event"`
	ConversationID string          `json:"conversation_id"`
	Step           antigravityStep `json:"step_update"`
	Result         struct {
		ConversationID string `json:"conversation_id"`
		Status         string `json:"status"`
		Response       string `json:"response"`
		DeniedActions  []struct {
			Action      string `json:"action"`
			DisplayName string `json:"display_name"`
		} `json:"denied_actions"`
		Error json.RawMessage `json:"error"`
		Usage json.RawMessage `json:"usage"`
	} `json:"result"`
}

func parseAntigravity(raw json.RawMessage, stream *turnStream) error {
	var event antigravityEvent
	if err := json.Unmarshal(raw, &event); err != nil {
		return fmt.Errorf("parse Antigravity event: %w", err)
	}
	for _, id := range []string{event.ConversationID, event.Step.ConversationID, event.Result.ConversationID} {
		if err := stream.acceptSession(id, raw); err != nil {
			return err
		}
	}
	switch event.Event {
	case "init":
		stream.initialized = event.ConversationID != ""
		if event.ConversationID == "" {
			return errors.New("Antigravity init is missing conversation_id")
		}
	case "step_update":
		return publishAntigravityStep(event.Step, raw, stream)
	case "result":
		if !stream.initialized && event.Result.Status != "ERROR" && event.Result.Status != "INVALID" {
			return fmt.Errorf("%w: Antigravity result before init", agentruntime.ErrUnconfirmed)
		}
		stream.terminalRaw = raw
		stream.terminal = true
		if event.Result.Status != "SUCCESS" {
			stream.terminalErr = fmt.Errorf("Antigravity turn failed (%s): %s", event.Result.Status, event.Result.Error)
			switch event.Result.Status {
			case "WAITING":
				stream.terminalErr = errors.Join(agentruntime.ErrAwaitingInput, stream.terminalErr)
			case "CANCELED":
				stream.terminalErr = context.Canceled
			case "INTERRUPTED":
				stream.terminalErr = errors.Join(agentruntime.ErrInterrupted, stream.terminalErr)
			case "ERROR":
				// agy 1.5.24 emits ERROR with the literal "interrupted" on SIGTERM.
				var message string
				if json.Unmarshal(event.Result.Error, &message) == nil && message == "interrupted" {
					stream.terminalErr = errors.Join(agentruntime.ErrInterrupted, stream.terminalErr)
				}
			case "INVALID":
			default:
				stream.terminalErr = errors.Join(agentruntime.ErrUnconfirmed, stream.terminalErr)
			}
			return nil
		}
		stream.finalText = event.Result.Response
		for _, denial := range event.Result.DeniedActions {
			name := cmp.Or(denial.DisplayName, denial.Action, "工具")
			if err := stream.publish(agentruntime.NormalizedStreamEvent{Type: agentruntime.ToolStep, CapabilityKind: "runtime", Name: name + " 操作被拒绝"}); err != nil {
				return err
			}
		}
		if denied := event.Result.DeniedActions; len(denied) > 0 && strings.TrimSpace(event.Result.Response) == "" && strings.TrimSpace(stream.texts["agy_response"]) == "" {
			name := cmp.Or(strings.TrimSpace(denied[0].DisplayName), strings.TrimSpace(denied[0].Action), "工具")
			stream.terminal = true
			stream.terminalErr = fmt.Errorf("Antigravity 的 %s 操作被拒绝，此轮未返回正文", name)
			return nil
		}
		if err := publishAntigravityResult(event.Result.Response, raw, stream); err != nil {
			return err
		}
		if len(event.Result.Usage) > 0 && string(event.Result.Usage) != "null" {
			if err := stream.publish(agentruntime.NormalizedStreamEvent{Type: agentruntime.RawUsage, UsageKind: "session_cumulative", RawJSON: raw}); err != nil {
				return err
			}
		}
		stream.terminal = true
	case "error":
		stream.terminalRaw = raw
		return fmt.Errorf("Antigravity stream error: %s", raw)
	case "":
		return errors.New("Antigravity event is missing event type")
	default:
		return publishCapabilityEvent(event.Event, raw, stream)
	}
	return nil
}

func publishAntigravityResult(response string, raw json.RawMessage, stream *turnStream) error {
	previous := stream.texts["agy_response"]
	if previous != "" {
		// Result repeats the full turn. CLI formatting may add or trim whitespace;
		// streamed text is already complete and must not be appended a second time.
		if strings.Join(strings.Fields(previous), " ") == strings.Join(strings.Fields(response), " ") {
			return nil
		}
		if strings.HasPrefix(response, previous) {
			return stream.publishText("agy_response", response, true, raw)
		}
		if strings.HasPrefix(strings.TrimSpace(response), strings.TrimSpace(previous)) {
			suffix := strings.TrimPrefix(strings.TrimSpace(response), strings.TrimSpace(previous))
			return stream.publishText("agy_response", suffix, false, raw)
		}
		// A final response may replace progress text entirely. It is carried
		// by Completed.FinalText without appending the same text to the stream.
		return nil
	}
	return stream.publishText("agy_response", response, true, raw)
}

func publishAntigravityStep(step antigravityStep, raw json.RawMessage, stream *turnStream) error {
	if step.TextDelta != "" {
		stream.texts["agy_response"] += step.TextDelta
		if err := stream.publishText("agy_response", step.TextDelta, false, raw); err != nil {
			return err
		}
	}
	if len(step.Usage) > 0 && string(step.Usage) != "null" {
		if err := stream.publish(agentruntime.NormalizedStreamEvent{Type: agentruntime.RawUsage, UsageKind: "step_reported", RawJSON: raw}); err != nil {
			return err
		}
	}
	name := step.ToolInfo.Name
	if name == "" {
		name = step.ToolName
	}
	if name == "" && !strings.Contains(step.StepType, "tool") {
		return publishCapabilityEvent(step.StepType, raw, stream)
	}
	return stream.publish(agentruntime.NormalizedStreamEvent{
		Type: agentruntime.ToolStep, CapabilityKind: capabilityKind(step.StepType + " " + name),
		Name: name, TouchedFiles: touchedFiles(name, step.ToolInfo.Parameters), RawJSON: raw,
	})
}

var _ application.StudioDriver = (*AntigravityDriver)(nil)
