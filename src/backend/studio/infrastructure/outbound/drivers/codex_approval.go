package drivers

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

func approvalMethod(m string) bool {
	switch m {
	case "item/commandExecution/requestApproval", "item/fileChange/requestApproval", "item/permissions/requestApproval", "item/tool/requestUserInput", "mcpServer/elicitation/request", "execCommandApproval", "applyPatchApproval":
		return true
	}
	return false
}
func (app *codexApp) requestDecision(ctx context.Context, source *websocket.Conn, frame rpcFrame, state *codexEventState) error {
	if !approvalMethod(frame.Method) {
		return rpcReject(ctx, source, frame, "Studio does not provide this app-server request")
	}
	var p struct{ ThreadID, TurnID string }
	if err := json.Unmarshal(frame.Params, &p); err != nil {
		return err
	}
	if (p.ThreadID != "" && p.ThreadID != state.thread) || (p.TurnID != "" && p.TurnID != state.turn) {
		return rpcReject(ctx, source, frame, "approval outside current turn")
	}
	key := "suxuan-approval-" + uuid.NewString()
	app.mu.Lock()
	v := app.endpointLocked()
	v.approvals[key] = nativeApproval{source, frame}
	var clients []*websocket.Conn
	for c, ready := range v.clients {
		if ready {
			clients = append(clients, c)
		}
	}
	app.mu.Unlock()
	frame.ID, _ = json.Marshal(key)
	for _, c := range clients {
		writeCtx, cancel := context.WithTimeout(ctx, time.Second)
		err := wsjson.Write(writeCtx, c, frame)
		cancel()
		if err != nil {
			_ = c.CloseNow()
		}
	}
	return state.emit(agentruntime.NormalizedStreamEvent{Type: agentruntime.WaitingForInput, ProviderSessionID: state.thread, Name: frame.Method, Text: "等待在原生终端确认", RawJSON: frame.Params})
}
func (app *codexApp) ready(ctx context.Context, c *websocket.Conn) {
	app.mu.Lock()
	v := app.viewer
	if v.clients[c] {
		app.mu.Unlock()
		return
	}
	v.clients[c] = true
	var frames []rpcFrame
	for key, approval := range v.approvals {
		frame := approval.frame
		frame.ID, _ = json.Marshal(key)
		frames = append(frames, frame)
	}
	app.mu.Unlock()
	for _, f := range frames {
		if wsjson.Write(ctx, c, f) != nil {
			return
		}
	}
}
func (app *codexApp) answer(ctx context.Context, f rpcFrame) error {
	var key string
	if err := json.Unmarshal(f.ID, &key); err != nil {
		return err
	}
	if !strings.HasPrefix(key, "suxuan-approval-") {
		return errors.New("unknown native approval")
	}
	app.mu.Lock()
	a, found := app.viewer.approvals[key]
	if found {
		delete(app.viewer.approvals, key)
	}
	app.mu.Unlock()
	if !found {
		return nil
	}
	f.ID = a.frame.ID
	if err := wsjson.Write(ctx, a.source, f); err != nil {
		_ = a.source.CloseNow()
		return err
	}
	return nil
}
func (app *codexApp) clearApprovals(c *websocket.Conn) {
	app.mu.Lock()
	defer app.mu.Unlock()
	if app.viewer == nil {
		return
	}
	for key, r := range app.viewer.approvals {
		if r.source == c {
			delete(app.viewer.approvals, key)
		}
	}
}
