package drivers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

// DeepSeekHarnessDriver owns one SDK process per turn so native Session write
// ownership never remains held while Suxuan is idle. DSH_HOME is inherited.
type DeepSeekHarnessDriver struct{ config CommandConfig }

func NewDeepSeekHarness(config CommandConfig) (*DeepSeekHarnessDriver, error) {
	config, err := normalizeConfig(config)
	if err != nil {
		return nil, err
	}
	return &DeepSeekHarnessDriver{config: config}, nil
}

func deepSeekEfforts() []string { return []string{"off", "low", "high", "max"} }

func (*DeepSeekHarnessDriver) ModelSettingsCatalog(ctx context.Context) (agentruntime.ModelCatalog, error) {
	return agentruntime.ModelCatalog{CustomAllowed: true, ReasoningEfforts: deepSeekEfforts()}, ctx.Err()
}

func (*DeepSeekHarnessDriver) AgentType() agentruntime.AgentType { return agentruntime.DeepSeekHarness }

func (d *DeepSeekHarnessDriver) Describe(ctx context.Context) (agentruntime.CatalogEntry, error) {
	return describeCommand(ctx, d.config, agentruntime.CatalogEntry{
		AgentType:          agentruntime.DeepSeekHarness,
		InstallHint:        "安装 Node.js 24.9 或更新版本后运行 npm install -g @deepseek-ai/dsh。手动临时运行可用 npx --yes @deepseek-ai/dsh。模型调用需要用户原生凭据配置。",
		NativeStorageHint:  filepath.Join(nativeHome(d.config, "DSH_HOME", ".dsh"), "sessions"),
		VisibilityBoundary: "复用同一 DSH_HOME 与原生会话；每轮 SDK 完整退出并释放 session.lock 后，可回到 DeepSeek Harness Web 或桌面端继续。",
	})
}

func (d *DeepSeekHarnessDriver) RunTurn(ctx context.Context, request agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
	if request.FastMode {
		return errors.New("DeepSeek Harness SDK 未提供独立极速模式")
	}
	if request.NoFileEditHint {
		return errors.New("DeepSeek Harness SDK 未提供原生只读模式")
	}
	if err := validateTurn(request, emit); err != nil {
		return err
	}
	state := &deepseekTurnState{sessionID: request.ProviderSessionID, emit: emit, children: make(map[string]bool)}
	if state.sessionID == "" {
		state.sessionID = uuid.NewString()
	}
	state.storageHint = filepath.Join(nativeHome(d.config, "DSH_HOME", ".dsh"), "sessions")
	provider, model, err := deepSeekRoute(ctx, d.config, request.Model, request.WorkingDir)
	if err == nil {
		request.Model = model
		err = d.runSDK(ctx, request, state, provider)
	}
	event := agentruntime.NormalizedStreamEvent{Type: agentruntime.Completed, ProviderSessionID: state.sessionID, RawJSON: state.terminalRaw}
	if err != nil {
		if state.inTurn && errors.Is(err, errDeepseekDisconnected) && ctx.Err() == nil {
			err = errors.Join(agentruntime.ErrUnconfirmed, err)
		}
		event.Type, event.Error = terminalEventType(err), err.Error()
	} else {
		event.FinalText = state.finalText
	}
	if !state.announced {
		event.ProviderSessionID = request.ProviderSessionID
	}
	return errors.Join(err, emit(event))
}

func (d *DeepSeekHarnessDriver) runSDK(ctx context.Context, request agentruntime.TurnRequest, state *deepseekTurnState, provider string) (result error) {
	input, output, err := os.Pipe()
	if err != nil {
		return fmt.Errorf("create deepseek SDK input: %w", err)
	}
	defer func() { result = errors.Join(result, deepseekClose(input), deepseekClose(output)) }()
	turnCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var nativeErr error
	var cleanupTimer *time.Timer
	cleanupFinished := make(chan struct{})
	var cleanupTimedOut atomic.Bool
	process := processRequest{config: d.config, args: []string{"--profile", "sdk"}, workingDir: request.WorkingDir, stdin: input}
	result = runCommandWithCancellation(turnCtx, ctx, process, func(reader io.Reader) (err error) {
		if err := input.Close(); err != nil {
			return fmt.Errorf("close parent deepseek input reader: %w", err)
		}
		peer := newDeepseekPeer(reader, output, state)
		peer.responses = deepseekResponses{ctx: turnCtx, interact: request.Interact, stop: cancel, pending: make(map[string]*deepseekInteraction)}
		defer func() {
			cleanupTimer = time.AfterFunc(5*time.Second, func() {
				defer close(cleanupFinished)
				cleanupTimedOut.Store(true)
				cancel()
			})
			peer.ignoreEvents = true
			peer.responses.withdraw("", "")
			peer.responses.writers.Wait()
			err = errors.Join(err, peer.responses.err)
			if turnCtx.Err() == nil && !peer.exited {
				err = errors.Join(err, peer.call("shutdown", nil, nil))
			}
			err = errors.Join(err, deepseekClose(output))
		}()
		err = d.executeSDK(peer, request, state, provider)
		if errors.Is(ctx.Err(), context.Canceled) && errors.Is(err, errDeepseekDisconnected) {
			return ctx.Err()
		}
		if !peer.exited && state.terminalError != nil && errors.Is(err, state.terminalError) {
			nativeErr = err
			return nil
		}
		return err
	})
	result = errors.Join(result, nativeErr)
	if cleanupTimer != nil && !cleanupTimer.Stop() {
		<-cleanupFinished
	}
	if cleanupTimedOut.Load() {
		return fmt.Errorf("deepseek SDK shutdown timed out before releasing native session ownership: %w", errors.Join(context.DeadlineExceeded, result))
	}
	return result
}

func (d *DeepSeekHarnessDriver) executeSDK(peer *deepseekPeer, request agentruntime.TurnRequest, state *deepseekTurnState, provider string) error {
	var initialized struct {
		ServerInfo struct {
			Name string `json:"name"`
		} `json:"serverInfo"`
	}
	initialization := map[string]any{"cwd": request.WorkingDir}
	if request.Interact != nil {
		initialization["approvalRequests"] = true
		initialization["capabilities"] = map[string]bool{"userQuestions": true}
	}
	model := request.Model
	if provider != "" {
		initialization["provider"] = provider
	}
	if model != "" {
		initialization["model"] = model
	}
	if request.ReasoningEffort != "" {
		initialization["reasoningEffort"] = request.ReasoningEffort
	}
	if err := peer.call("initialize", initialization, &initialized); err != nil {
		if provider == "" || model == "" {
			return fmt.Errorf("DeepSeek Harness 原生初始化失败；如该 SDK 要求显式路由，请在启动环境设置 DSH_PROVIDER、DSH_MODEL，或在会话配置中指定模型: %w", err)
		}
		return err
	}
	if initialized.ServerInfo.Name != "deepseek-harness-sdk-runtime" {
		return errors.New("deepseek SDK returned an unsupported server identity")
	}
	if request.ProviderSessionID != "" {
		if err := peer.call("session/resume", map[string]string{"sessionId": state.sessionID}, nil); err != nil {
			return err
		}
		if err := state.announce(); err != nil {
			return err
		}
	}
	state.inTurn = true
	params := map[string]any{"sessionId": state.sessionID, "contentBlocks": []map[string]string{{"type": "text", "text": request.Prompt}}}
	var receipt struct{ MessageID string }
	if err := peer.call("session/prompt", params, &receipt); err != nil {
		return err
	}
	if err := state.announce(); err != nil {
		return err
	}
	state.receipt = receipt.MessageID
	if state.receipt == "" {
		return fmt.Errorf("%w: DeepSeek prompt missing enqueue receipt", agentruntime.ErrUnconfirmed)
	}
	if err := peer.call("session/wait", map[string]string{"sessionId": state.sessionID}, nil); err != nil {
		return err
	}
	return state.waitResult(peer.responses.ctx)
}

// On SIGTERM the native SDK can acknowledge session/wait after becoming
// idle without appending turn/end. Process-tree cleanup must still succeed.
func (state *deepseekTurnState) waitResult(ctx context.Context) error {
	if errors.Is(ctx.Err(), context.Canceled) && state.terminalRaw == nil && state.terminalError == nil {
		return context.Canceled
	}
	if len(state.claimed) != 1 || state.claimed[0] != state.receipt {
		return fmt.Errorf("%w: DeepSeek input consumption could not be attributed to this submission", agentruntime.ErrUnconfirmed)
	}
	if state.terminalError != nil {
		return state.terminalError
	}
	if !state.completed {
		return fmt.Errorf("%w: deepseek SDK became idle without a completed turn event", agentruntime.ErrUnconfirmed)
	}
	return nil
}

func deepSeekProvider(config CommandConfig) string {
	for _, provider := range []string{config.Provider, environmentValue(config.Environment, "SUXUAN_STUDIO_DEEPSEEK_PROVIDER"), environmentValue(config.Environment, "DSH_PROVIDER")} {
		if provider != "" {
			return provider
		}
	}
	return ""
}

func deepseekClose(file *os.File) error {
	err := file.Close()
	if errors.Is(err, os.ErrClosed) {
		return nil
	}
	return err
}

var _ application.StudioDriver = (*DeepSeekHarnessDriver)(nil)
