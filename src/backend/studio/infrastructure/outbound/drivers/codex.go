package drivers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

type CodexDriver struct {
	config  CommandConfig
	servers *CodexAppServers
}

func NewCodex(config CommandConfig) (*CodexDriver, error) {
	normalized, err := normalizeConfig(config)
	if err != nil {
		return nil, err
	}
	return &CodexDriver{config: normalized}, nil
}

func (*CodexDriver) ModelSettingsCatalog(ctx context.Context) (agentruntime.ModelCatalog, error) {
	return agentruntime.ModelCatalog{CustomAllowed: true, SupportsFastMode: true, ReasoningEfforts: []string{"none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra"}}, ctx.Err()
}

func (*CodexDriver) AgentType() agentruntime.AgentType { return agentruntime.Codex }

func (d *CodexDriver) RunTurn(ctx context.Context, request agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
	if d.servers != nil {
		return d.runAppTurn(ctx, request, emit)
	}
	args := []string{"exec"}
	if request.ProviderSessionID != "" {
		args = append(args, "resume")
	}
	args = append(args, "--json", "--skip-git-repo-check")
	if request.ProviderSessionID == "" {
		args = append(args, "-C", request.WorkingDir)
	}
	if d.config.ThreadSource != "" {
		args = append(args, "--thread-source", d.config.ThreadSource)
	}
	args = append(args, codexModelArgs(request)...)
	if request.NoFileEditHint {
		if request.ProviderSessionID == "" {
			args = append(args, "-s", "read-only")
		} else {
			args = append(args, "-c", `sandbox_mode="read-only"`)
		}
	}
	if request.ProviderSessionID != "" {
		args = append(args, request.ProviderSessionID)
	}
	args = append(args, "-")
	command := processRequest{config: d.config, args: args, workingDir: request.WorkingDir, input: request.Prompt}
	return runStructuredTurn(ctx, request, command, d.nativeHint(), parseCodex, emit)
}

func codexModelArgs(request agentruntime.TurnRequest) []string {
	var args []string
	if request.Model != "" {
		args = append(args, "--model", request.Model)
	}
	if request.ReasoningEffort != "" {
		args = append(args, "-c", "model_reasoning_effort="+strconv.Quote(request.ReasoningEffort))
	}
	if request.FastMode {
		args = append(args, "-c", `service_tier="fast"`)

	}
	return args
}

func (d *CodexDriver) nativeHint() string {
	return filepath.Join(nativeHome(d.config, "CODEX_HOME", ".codex"), "sessions")
}

func (d *CodexDriver) Describe(ctx context.Context) (agentruntime.CatalogEntry, error) {
	entry, err := describeCommand(ctx, d.config, agentruntime.CatalogEntry{
		AgentType: agentruntime.Codex, NativeStorageHint: d.nativeHint(),
		InstallHint:        "安装 Codex CLI。",
		VisibilityBoundary: "会话保存在用户原生目录，可用 codex resume <会话ID> 续聊；桌面侧边栏可见性需单独验证。",
	})
	if err == nil && entry.Available && d.servers != nil {
		var probeErr error
		entry.NativeTUI, probeErr = d.servers.supports(ctx, d.config)
		if ctx.Err() != nil {
			return entry, ctx.Err()
		}
		if probeErr != nil {
			entry.Diagnostic = fmt.Sprintf("原生终端暂不可用。%s", probeErr)
		}
	}
	return entry, err
}

type codexEvent struct {
	Type     string `json:"type"`
	ThreadID string `json:"thread_id"`
	Message  string `json:"message"`
	Error    struct {
		Message string `json:"message"`
	} `json:"error"`
	Usage json.RawMessage `json:"usage"`
	Item  struct {
		ID      string `json:"id"`
		Type    string `json:"type"`
		Phase   string `json:"phase"`
		Text    string `json:"text"`
		Command string `json:"command"`
		Server  string `json:"server"`
		Tool    string `json:"tool"`
		Name    string `json:"name"`
		Changes []struct {
			Path string `json:"path"`
		} `json:"changes"`
	} `json:"item"`
}

func parseCodex(raw json.RawMessage, stream *turnStream) error {
	var event codexEvent
	if err := json.Unmarshal(raw, &event); err != nil {
		return fmt.Errorf("parse Codex event: %w", err)
	}
	if err := stream.acceptSession(event.ThreadID, raw); err != nil {
		return err
	}
	switch event.Type {
	case "":
		return errors.New("Codex event is missing type")
	case "thread.started":
		if event.ThreadID == "" {
			return errors.New("Codex thread.started is missing thread_id")
		}
	case "turn.completed":
		stream.terminal, stream.terminalRaw = true, raw
		if len(event.Usage) > 0 && string(event.Usage) != "null" {
			return stream.publish(agentruntime.NormalizedStreamEvent{Type: agentruntime.RawUsage, UsageKind: "turn_aggregate", RawJSON: raw})
		}
	case "error":
		return stream.publish(agentruntime.NormalizedStreamEvent{Type: agentruntime.ToolStep, Name: "error", CapabilityKind: "runtime", Text: event.Message, RawJSON: raw})
	case "turn.failed":
		stream.terminal = true
		stream.terminalRaw = raw
		message := event.Error.Message
		if message == "" {
			message = event.Message
		}
		stream.terminalErr = fmt.Errorf("Codex turn failed: %s", message)
		return nil
	case "item.started", "item.updated", "item.completed":
		return publishCodexItem(event, raw, stream)
	default:
		return publishCapabilityEvent(event.Type, raw, stream)
	}
	return nil
}

func publishCodexItem(event codexEvent, raw json.RawMessage, stream *turnStream) error {
	item := event.Item
	if item.Type == "agent_message" {
		if event.Type == "item.completed" && item.Phase == "final_answer" {
			stream.finalText = item.Text
		}
		return stream.publishText(item.ID, item.Text, true, raw)
	}
	capability, name := "tool", item.Name
	if name == "" {
		name = item.Type
	}
	if item.Type == "mcp_tool_call" {
		capability, name = "mcp", item.Server+"/"+item.Tool
	}
	if item.Type == "skill_loaded" {
		capability = "skill"
	}
	if item.Type == "reasoning" || item.Type == "todo_list" {
		return nil
	}
	files := make([]string, 0, len(item.Changes))
	for _, change := range item.Changes {
		if event.Type == "item.completed" {
			files = append(files, change.Path)
		}
	}
	return stream.publish(agentruntime.NormalizedStreamEvent{
		Type: agentruntime.ToolStep, CapabilityKind: capability, Name: name, TouchedFiles: files, RawJSON: raw,
	})
}

var _ application.StudioDriver = (*CodexDriver)(nil)
