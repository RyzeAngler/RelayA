package adapters

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/projectdir"
)

type ExternalAdapter struct {
	manifest           agentruntime.AdapterManifest
	catalog            agentruntime.CatalogEntry
	entry              string
	entryFile, cliFile os.FileInfo
	execute            Execute
}

func (adapter *ExternalAdapter) AgentType() agentruntime.AgentType { return adapter.manifest.ID }
func (adapter *ExternalAdapter) Probed() bool                      { return adapter.cliFile != nil }
func (adapter *ExternalAdapter) RequireStudioChat() error {
	if !adapter.catalog.Available {
		return fmt.Errorf("%w: %s does not support Studio chat", chatroom.ErrInvalidArgument, adapter.AgentType())
	}
	return nil
}
func (adapter *ExternalAdapter) Describe(ctx context.Context) (agentruntime.CatalogEntry, error) {
	return adapter.catalog, ctx.Err()
}
func (adapter *ExternalAdapter) Check() error {
	if err := checkFile(adapter.entry, adapter.entryFile); err != nil {
		return err
	}
	return checkFile(adapter.catalog.Executable, adapter.cliFile)
}
func (adapter *ExternalAdapter) call(ctx context.Context, op, dir string, request map[string]any, visit func([]byte) error) error {
	if err := checkFile(adapter.entry, adapter.entryFile); err != nil {
		return err
	}
	if op != "probe" {
		if err := adapter.Check(); err != nil {
			return err
		}
	}
	request["protocol"], request["op"] = agentruntime.AdapterProtocol, op
	data, err := json.Marshal(request)
	if err != nil {
		return err
	}
	return adapter.execute(ctx, adapter.entry, dir, string(data)+"\n", func(reader io.Reader) error {
		const limit = 4 << 20
		scanner := bufio.NewScanner(reader)
		scanner.Buffer(make([]byte, 64<<10), limit+2)
		for scanner.Scan() {
			line := scanner.Bytes()
			if len(line) > limit {
				return errors.New("adapter frame exceeds 4 MiB")
			}
			if err := visit(line); err != nil {
				return err
			}
		}
		return scanner.Err()
	})
}
func (adapter *ExternalAdapter) single(ctx context.Context, timeout time.Duration, op, kind, dir string, request map[string]any, result any) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	seen := false
	err := adapter.call(ctx, op, dir, request, func(line []byte) error {
		var frame struct{ Type string }
		if err := json.Unmarshal(line, &frame); err != nil {
			return err
		}
		if seen || frame.Type != kind {
			return fmt.Errorf("unexpected %s frame %q", op, frame.Type)
		}
		seen = true
		return json.Unmarshal(line, result)
	})
	if err == nil && !seen {
		return fmt.Errorf("missing %s response", kind)
	}
	return err
}
func (adapter *ExternalAdapter) probe(ctx context.Context, hint string) {
	var reply struct {
		Available                       bool
		Executable, Version, Diagnostic string
		Capabilities                    *agentruntime.AdapterCapabilities
	}
	err := adapter.single(ctx, 8*time.Second, "probe", "probe_result", "", map[string]any{"env_hint_path": hint}, &reply)
	if err == nil && reply.Available && (reply.Capabilities == nil || strings.TrimSpace(reply.Version) == "") {
		err = errors.New("available probe_result requires version and capabilities")
	}
	if err == nil && reply.Available {
		adapter.cliFile, err = executable(reply.Executable)
	}
	if err != nil {
		adapter.catalog.Diagnostic = err.Error()
		return
	}
	// A manifest or an unavailable probe with a guessed path is not a local installation.
	if !reply.Available && reply.Executable != "" {
		if _, err := executable(reply.Executable); err != nil {
			reply.Executable = ""
		}
	}
	adapter.catalog.Executable, adapter.catalog.Version, adapter.catalog.Diagnostic = reply.Executable, reply.Version, reply.Diagnostic
	caps := adapter.manifest.Capabilities
	if reported := reply.Capabilities; reported != nil {
		caps.ReadOnly = caps.ReadOnly && reported.ReadOnly
		caps.StudioChat = caps.StudioChat && reported.StudioChat
		caps.NativeTUI = caps.NativeTUI && reported.NativeTUI
		caps.ProjectRegister = caps.ProjectRegister && reported.ProjectRegister
		caps.ListModels = caps.ListModels && reported.ListModels
		caps.HubTask = caps.HubTask && reported.HubTask
	}
	adapter.catalog.Capabilities = caps
	adapter.catalog.Available = reply.Available && caps.StudioChat
	adapter.catalog.NativeTUI = reply.Available && caps.NativeTUI
	if !reply.Available && adapter.catalog.Diagnostic == "" {
		adapter.catalog.Diagnostic = "local CLI unavailable"
	}
}
func (adapter *ExternalAdapter) PrepareProject(ctx context.Context, root string) (chatroom.ProjectSync, error) {
	dir, err := projectdir.Resolve(root)
	if err != nil {
		return chatroom.ProjectSync{}, err
	}
	if err = adapter.Check(); err != nil {
		return chatroom.ProjectSync{}, err
	}
	if !adapter.catalog.Capabilities.ProjectRegister {
		return chatroom.ProjectSync{Status: "cwd_only"}, nil
	}
	var reply struct {
		chatroom.ProjectSync
		Diagnostic string
	}
	if err := adapter.single(ctx, 10*time.Second, "prepare_project", "project_sync", dir, map[string]any{"working_dir": dir}, &reply); err != nil {
		return chatroom.ProjectSync{}, err
	}
	if reply.Status != "registered" && reply.Status != "cwd_only" {
		return chatroom.ProjectSync{}, fmt.Errorf("project preparation %q: %s", reply.Status, reply.Diagnostic)
	}
	return reply.ProjectSync, nil
}
func (adapter *ExternalAdapter) Models(ctx context.Context) (agentruntime.ModelCatalog, error) {
	var result agentruntime.ModelCatalog
	if !adapter.catalog.Capabilities.ListModels {
		return agentruntime.ModelCatalog{Models: []agentruntime.ModelOption{}, ReasoningEfforts: []string{}, CustomAllowed: true}, nil
	}
	err := adapter.single(ctx, 8*time.Second, "list_models", "model_catalog", "", map[string]any{"executable": adapter.catalog.Executable}, &result)
	return result, err
}
func validSession(id string) bool {
	return id != "" && len(id) <= 256 && id[0] != '-' && strings.IndexFunc(id, func(ch rune) bool {
		return !unicode.IsLetter(ch) && !unicode.IsDigit(ch) && !strings.ContainsRune("._:-", ch)
	}) < 0
}
func (adapter *ExternalAdapter) RunTurn(ctx context.Context, request agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
	if err := adapter.RequireStudioChat(); err != nil {
		return err
	}
	if request.NoFileEditHint && !adapter.catalog.Capabilities.ReadOnly {
		return fmt.Errorf("%w: %s adapter does not support read-only turns", chatroom.ErrInvalidArgument, adapter.AgentType())
	}
	if emit == nil || strings.TrimSpace(request.Prompt) == "" {
		return errors.New("turn requires prompt and event consumer")
	}
	dir, err := projectdir.Resolve(request.WorkingDir)
	if err != nil {
		return err
	}
	session := request.ProviderSessionID
	started := false
	var end agentruntime.NormalizedStreamEvent
	err = adapter.call(ctx, "run_turn", dir, map[string]any{"executable": adapter.catalog.Executable, "request": request}, func(line []byte) error {
		var event agentruntime.NormalizedStreamEvent
		if err := json.Unmarshal(line, &event); err != nil {
			return err
		}
		if end.Type != "" {
			return errors.New("adapter sent frame after terminal event")
		}
		if id := event.ProviderSessionID; id != "" && (!validSession(id) || session != "" && id != session) {
			return errors.New("invalid or changed provider_session_id")
		}
		switch event.Type {
		case agentruntime.SessionStarted:
			if started || !validSession(event.ProviderSessionID) {
				return errors.New("missing or duplicate provider_session_id")
			}
			session = event.ProviderSessionID
			started = true
		case agentruntime.TextDelta, agentruntime.ToolStep, agentruntime.RawUsage:
			if !started {
				return errors.New("adapter event before session_started")
			}
		case agentruntime.Completed:
			if !started {
				return errors.New("missing provider_session_id")
			}
			event.ProviderSessionID = session
			end = event
			return nil
		case agentruntime.Failed, agentruntime.Cancelled:
			event.ProviderSessionID = session
			end = event
			return nil
		default:
			return fmt.Errorf("unauthorized adapter event %q", event.Type)
		}
		event.ProviderSessionID = session
		return emit(event)
	})
	if err == nil {
		switch end.Type {
		case agentruntime.Cancelled:
			err = fmt.Errorf("%w: %s", context.Canceled, end.Error)
		case agentruntime.Failed:
			err = fmt.Errorf("adapter failed: %s", end.Error)
		case agentruntime.Completed:
		default:
			err = errors.New("adapter turn missing completed or provider_session_id")
		}
	}
	if err != nil {
		kind := agentruntime.Failed
		if errors.Is(err, context.Canceled) {
			kind = agentruntime.Cancelled
		}
		end = agentruntime.NormalizedStreamEvent{Type: kind, Error: err.Error(), ProviderSessionID: session}
	}
	return errors.Join(err, emit(end))
}
func (adapter *ExternalAdapter) Terminal(ctx context.Context, target application.TerminalTarget, environment []string) (application.TerminalCommand, error) {
	var command application.TerminalCommand
	if !adapter.catalog.NativeTUI {
		return command, fmt.Errorf("%w: adapter has no native TUI", chatroom.ErrInvalidArgument)
	}
	var reply struct {
		Executable string
		Args       []string
		ExtraEnv   map[string]string `json:"extra_env"`
	}
	dir := target.Project.RootPath
	if err := adapter.single(ctx, 5*time.Second, "resolve_terminal", "terminal_spec", dir, map[string]any{"executable": adapter.catalog.Executable, "working_dir": dir, "provider_session_id": target.Agent.ProviderSessionID}, &reply); err != nil {
		return command, err
	}
	if _, err := executable(reply.Executable); err != nil {
		return command, err
	}
	for key, value := range reply.ExtraEnv {
		if (key == "TERM" || key == "COLORTERM" || key == "LANG" || strings.HasPrefix(key, "LC_")) && !strings.ContainsAny(key+value, "\x00") && !strings.Contains(key, "=") {
			environment = append(environment, key+"="+value)
		}
	}
	return application.TerminalCommand{Executable: reply.Executable, Args: reply.Args, Directory: dir, Environment: environment}, nil
}
