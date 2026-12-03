package drivers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

// Each native client connects to its own upstream app-server client. Native text
// enters the room's ordinary submission path; its reply carries the actual turn
// created by that path. Closing the display never interrupts the provider turn.
type codexViewerEndpoint struct {
	path, thread string
	submit       func(context.Context, string, string) error
	clients      map[*websocket.Conn]bool
	starts       map[string]chan nativeStart
	approvals    map[string]nativeApproval
}
type nativeStart struct {
	result json.RawMessage
	err    error
}
type nativeApproval struct {
	source *websocket.Conn
	frame  rpcFrame
}

func (app *codexApp) endpointLocked() *codexViewerEndpoint {
	if app.viewer == nil {
		app.viewer = &codexViewerEndpoint{clients: make(map[*websocket.Conn]bool), starts: make(map[string]chan nativeStart), approvals: make(map[string]nativeApproval)}
	}
	return app.viewer
}

func (registry *ConfiguredDriverRegistry) nativeTerminal(ctx context.Context, snapshot *inventory, target application.TerminalTarget) (application.TerminalCommand, error) {
	if target.Agent.AgentType != agentruntime.Codex {
		return application.TerminalCommand{}, fmt.Errorf("%w: 此智能体提供实时执行记录", chatroom.ErrInvalidArgument)
	}
	cfg, entry, err := registry.commandFor(snapshot, target.Agent.AgentType)
	if err != nil {
		return application.TerminalCommand{}, err
	}
	if !entry.NativeTUI {
		if entry.Diagnostic != "" {
			return application.TerminalCommand{}, fmt.Errorf("%w: %s", chatroom.ErrInvalidArgument, entry.Diagnostic)
		}
		return application.TerminalCommand{}, fmt.Errorf("%w: 当前 Codex 版本提供实时执行记录，未声明共享终端能力", chatroom.ErrInvalidArgument)
	}
	app, release, err := registry.codexServers.acquire(ctx, target.Agent.ID, cfg, target.Project.RootPath)
	if err != nil {
		return application.TerminalCommand{}, err
	}
	path, err := app.viewEndpoint(target)
	if err != nil {
		release()
		return application.TerminalCommand{}, err
	}
	return application.TerminalCommand{
		Executable: cfg.Executable, Args: []string{"resume", "--remote", "unix://" + path, target.Agent.ProviderSessionID},
		Directory: target.Project.RootPath, Environment: cfg.Environment, Release: func() error { release(); return nil },
	}, nil
}

func (app *codexApp) viewEndpoint(target application.TerminalTarget) (string, error) {
	app.mu.Lock()
	defer app.mu.Unlock()
	v := app.endpointLocked()
	if v.path != "" {
		if v.thread != target.Agent.ProviderSessionID {
			return "", errors.New("native thread changed while a viewer was attached")
		}
		return v.path, nil
	}
	path := filepath.Join(app.local, "view")
	listener, err := net.Listen("unix", path)
	if err != nil {
		return "", err
	}
	v.path, v.thread, v.submit = path, target.Agent.ProviderSessionID, target.Submit
	server := &http.Server{Handler: http.HandlerFunc(app.serveViewer), ReadHeaderTimeout: 5 * time.Second}
	go func() { <-app.ctx.Done(); _ = server.Close() }()
	go func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			app.cancel()
		}
	}()
	return path, nil
}

func (app *codexApp) serveViewer(w http.ResponseWriter, r *http.Request) {
	// Unix socket lives inside the owner-only directory. Browser-origin clients
	// are not supported here; the Desktop bridge separately authenticates the PTY.
	if r.Header.Get("Origin") != "" {
		http.Error(w, "native client required", http.StatusForbidden)
		return
	}
	client, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer client.CloseNow()
	client.SetReadLimit(16 << 20)
	ctx, cancel := context.WithCancel(app.ctx)
	defer cancel()
	upstream, err := app.dial(ctx)
	if err != nil {
		return
	}
	defer upstream.CloseNow()
	// A native catalog or history page can be much larger than a turn event.
	upstream.SetReadLimit(64 << 20)
	app.mu.Lock()
	v := app.viewer
	v.clients[client] = false
	thread := v.thread
	app.mu.Unlock()
	defer func() { app.mu.Lock(); delete(v.clients, client); app.mu.Unlock() }()
	// Responses and notifications belong to the native client's protocol version.
	// Preserve the complete frame unless Studio must restrict a list to this thread.
	var lists sync.Map // request ID -> native list method, private to this client
	go func() {
		defer cancel()
		for {
			_, raw, err := upstream.Read(ctx)
			if err != nil {
				return
			}
			var header struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
			}
			if err := json.Unmarshal(raw, &header); err != nil {
				return
			}
			if header.Method != "" && len(header.ID) > 0 && approvalMethod(header.Method) {
				continue // only the initiating Studio connection mirrors this request
			}
			if header.Method == "" {
				if method, ok := lists.LoadAndDelete(string(header.ID)); ok {
					raw, err = scopeViewerList(raw, method.(string), thread)
					if err != nil {
						if rpcReject(ctx, client, rpcFrame{ID: header.ID}, "无法读取当前会话列表") != nil {
							return
						}
						continue
					}
				}
			}
			if err := client.Write(ctx, websocket.MessageText, raw); err != nil {
				return
			}
		}
	}()
	for {
		_, raw, err := client.Read(ctx)
		if err != nil {
			return
		}
		var f rpcFrame
		if err := json.Unmarshal(raw, &f); err != nil {
			return
		}
		if f.Method == "" && strings.Contains(string(f.ID), "suxuan-approval-") {
			if err := app.answer(ctx, f); err != nil {
				return
			}
			continue
		}
		var p struct {
			ThreadID            string
			ClientUserMessageID string
			ExcludeTurns        bool
		}
		if len(f.Params) > 0 && string(f.Params) != "null" {
			if json.Unmarshal(f.Params, &p) != nil {
				if rpcReject(ctx, client, f, "请求参数无效") != nil {
					return
				}
				continue
			}
		}
		if p.ThreadID != "" && thread != p.ThreadID {
			if rpcReject(ctx, client, f, "此终端仅连接当前会话") != nil {
				return
			}
			continue
		}
		if f.Method == "turn/start" || f.Method == "turn/steer" {
			var text strings.Builder
			var submission struct{ Input []struct{ Type, Text string } }
			valid := json.Unmarshal(f.Params, &submission) == nil && len(submission.Input) > 0
			for _, input := range submission.Input {
				if input.Type != "text" {
					valid = false
					break
				}
				text.WriteString(input.Text)
			}
			if !valid || strings.TrimSpace(text.String()) == "" {
				if rpcReject(ctx, client, f, "此工作台支持文字消息") != nil {
					return
				}
				continue
			}
			key := p.ClientUserMessageID
			if key == "" {
				key = uuid.NewString()
			}
			key = uuid.NewSHA1(uuid.NameSpaceURL, []byte(thread+"\x00"+key)).String()
			go app.submitNative(ctx, client, f, key, text.String())
			continue
		}
		if f.Method != "" && !nativeViewerMethod(f.Method) {
			slog.Warn("native TUI requested unsupported operation", "method", f.Method)
			if rpcReject(ctx, client, f, "请在工作台聊天区执行此操作") != nil {
				return
			}
			continue
		}
		if f.Method == "thread/resume" {
			if p.ThreadID != thread {
				if rpcReject(ctx, client, f, "需要当前会话 ID") != nil {
					return
				}
				continue
			}
			// The renderer can subscribe, but cannot replace the turn owner's cwd,
			// model or permission profile when it reconnects.
			f.Params, _ = json.Marshal(map[string]any{"threadId": thread, "excludeTurns": p.ExcludeTurns})
			raw, _ = json.Marshal(f)
		}
		switch f.Method {
		case "thread/list", "thread/loaded/list":
			lists.Store(string(f.ID), f.Method)
		case "threadSection/list":
			// Only the bound thread can contribute a section to this viewer.
			lists.Store(string(f.ID), f.Method)
			f.Method = "thread/read"
			f.Params, _ = json.Marshal(map[string]string{"threadId": thread})
			raw, _ = json.Marshal(f)
		}
		if err := upstream.Write(ctx, websocket.MessageText, raw); err != nil {
			return
		}
		if f.Method == "thread/resume" {
			app.ready(ctx, client)
		}
	}
}
func rpcReject(ctx context.Context, c *websocket.Conn, f rpcFrame, msg string) error {
	if len(f.ID) == 0 {
		return nil
	}
	return wsjson.Write(ctx, c, map[string]any{"id": f.ID, "error": map[string]any{"code": -32602, "message": msg}})
}
func nativeViewerMethod(m string) bool {
	switch m {
	case "initialize", "initialized",
		"thread/resume", "thread/turns/list", "thread/items/list", "collaborationMode/list",
		"thread/goal/get", "hooks/list", "permissionProfile/list", "threadSection/list", "account/usage/read", "account/workspaceMessages/read",
		"thread/loaded/list", "thread/list", "configRequirements/read", "getAccountInfo", "getAuthStatus", "getUserAgent", "model/list",
		"modelProvider/capabilities/read", "skills/list", "app/list", "app/installed", "plugin/list", "experimentalFeature/list",
		"mcpServerStatus/list", "account/read", "account/rateLimits/read", "config/read", "thread/read", "thread/unsubscribe", "model/avoidanceWarnings/list", "listMcpServerStatus",
		"windowsSandbox/readiness", "fs/readFile", "fuzzyFileSearch":
		return true
	default:
		return false
	}
}
func (app *codexApp) submitNative(ctx context.Context, c *websocket.Conn, f rpcFrame, key, text string) {
	app.mu.Lock()
	v := app.viewer
	done := make(chan nativeStart, 1)
	if v.starts[key] != nil {
		app.mu.Unlock()
		_ = rpcReject(ctx, c, f, "此消息已在提交中")
		return
	}
	v.starts[key] = done
	submit := v.submit
	app.mu.Unlock()
	defer func() { app.mu.Lock(); delete(v.starts, key); app.mu.Unlock() }()
	if err := submit(ctx, key, text); err != nil {
		_ = rpcReject(ctx, c, f, err.Error())
		return
	}
	select {
	case result := <-done:
		if result.err != nil {
			_ = rpcReject(ctx, c, f, result.err.Error())
			return
		}
		reply := result.result
		if f.Method == "turn/steer" {
			var started struct{ Turn struct{ ID string } }
			if err := json.Unmarshal(reply, &started); err != nil || started.Turn.ID == "" {
				_ = rpcReject(ctx, c, f, "未收到此次提交的原生轮次 ID")
				return
			}
			reply, _ = json.Marshal(map[string]string{"turnId": started.Turn.ID})
		}
		_ = wsjson.Write(ctx, c, rpcFrame{ID: f.ID, Result: reply})
	case <-ctx.Done():
	case <-time.After(2 * time.Minute):
		_ = rpcReject(ctx, c, f, "消息已接收，请在聊天区查看排队和执行状态")
	}
}
func (app *codexApp) started(key string, raw json.RawMessage, err error) {
	app.mu.Lock()
	defer app.mu.Unlock()
	if app.viewer != nil {
		if ch := app.viewer.starts[key]; ch != nil {
			select {
			case ch <- nativeStart{raw, err}:
			default:
			}
		}
	}
}
