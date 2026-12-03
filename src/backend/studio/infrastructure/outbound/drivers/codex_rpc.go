package drivers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

type rpcFrame struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *struct {
		Code    int             `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data,omitempty"`
	} `json:"error,omitempty"`
}

type codexRPC struct {
	conn    *websocket.Conn
	next    int
	pending []rpcFrame
}

func (rpc *codexRPC) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	rpc.next++
	id := fmt.Sprint(rpc.next)
	if err := wsjson.Write(ctx, rpc.conn, map[string]any{"id": rpc.next, "method": method, "params": params}); err != nil {
		return nil, err
	}
	for {
		var f rpcFrame
		if err := wsjson.Read(ctx, rpc.conn, &f); err != nil {
			return nil, err
		}
		if f.Method != "" {
			if len(rpc.pending) >= 4096 {
				return nil, errors.New("Codex sent too many events before replying")
			}
			rpc.pending = append(rpc.pending, f)
			continue
		}
		if string(f.ID) != id {
			return nil, fmt.Errorf("unexpected Codex response ID %s", f.ID)
		}
		if f.Error != nil {
			return nil, fmt.Errorf("Codex %s (%d): %s", method, f.Error.Code, f.Error.Message)
		}
		return f.Result, nil
	}
}
func (rpc *codexRPC) read(ctx context.Context) (rpcFrame, error) {
	if len(rpc.pending) > 0 {
		f := rpc.pending[0]
		rpc.pending = rpc.pending[1:]
		return f, nil
	}
	var f rpcFrame
	err := wsjson.Read(ctx, rpc.conn, &f)
	return f, err
}

const codexHandshakeTimeout = 20 * time.Second

func (app *codexApp) connect(ctx context.Context) (*codexRPC, error) {
	c, err := app.dial(ctx)
	if err != nil {
		return nil, err
	}
	r := &codexRPC{conn: c}
	handshake, cancel := context.WithTimeout(ctx, codexHandshakeTimeout)
	defer cancel()
	_, err = r.call(handshake, "initialize", map[string]any{"clientInfo": map[string]string{"name": "suxuan-studio", "version": "1"}, "capabilities": map[string]bool{"experimentalApi": true}})
	if err == nil {
		err = wsjson.Write(handshake, c, map[string]string{"method": "initialized"})
	}
	if err != nil {
		_ = c.CloseNow()
		return nil, err
	}
	return r, nil
}

func (d *CodexDriver) runAppTurn(ctx context.Context, req agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) (result error) {
	if err := validateTurn(req, emit); err != nil {
		return err
	}
	app, release, err := d.servers.acquire(ctx, req.RoomAgentID, d.config, req.WorkingDir)
	if err != nil {
		return err
	}
	defer release()
	rpc, err := app.connect(ctx)
	if err != nil {
		return err
	}
	defer rpc.conn.CloseNow()
	// Complete the short start handshake even on cancellation; afterwards the
	// known provider turn can always be interrupted without starting a replacement.
	handshake, cancel := context.WithTimeout(context.WithoutCancel(ctx), codexHandshakeTimeout)
	defer cancel()
	method := "thread/start"
	params := map[string]any{"cwd": req.WorkingDir}
	if req.ProviderSessionID != "" {
		method = "thread/resume"
		params["threadId"] = req.ProviderSessionID
		params["excludeTurns"] = true
	} else if d.config.ThreadSource != "" {
		params["threadSource"] = d.config.ThreadSource
	}
	if req.Model != "" {
		params["model"] = req.Model
	}
	if req.NoFileEditHint {
		params["sandbox"] = "read-only"
	}
	raw, err := rpc.call(handshake, method, params)
	if err != nil {
		return err
	}
	var thread struct{ Thread struct{ ID string } }
	if err = json.Unmarshal(raw, &thread); err != nil {
		return err
	}
	id := thread.Thread.ID
	if !validSessionID(id) || (req.ProviderSessionID != "" && req.ProviderSessionID != id) {
		return errors.New("Codex session identity changed")
	}
	if err := emit(agentruntime.NormalizedStreamEvent{Type: agentruntime.SessionStarted, ProviderSessionID: id, NativeStorageHint: d.nativeHint()}); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	params = map[string]any{"threadId": id, "input": []any{map[string]any{"type": "text", "text": req.Prompt}}}
	if req.ReasoningEffort != "" {
		params["effort"] = req.ReasoningEffort
	}
	if req.FastMode {
		params["serviceTierForTurn"] = "fast"
	}
	if req.SubmissionID != "" {
		params["clientUserMessageId"] = req.SubmissionID
	}
	raw, err = rpc.call(handshake, "turn/start", params)
	app.started(req.SubmissionID, raw, err)
	if err != nil {
		// A dropped response leaves the provider's start outcome ambiguous.
		app.cancel()
		return err
	}
	var turn struct{ Turn struct{ ID string } }
	if err := json.Unmarshal(raw, &turn); err != nil || turn.Turn.ID == "" {
		app.cancel()
		return errors.New("Codex turn/start returned no turn ID")
	}
	active := turn.Turn.ID
	terminal := false
	defer func() {
		app.clearApprovals(rpc.conn)
		if !terminal {
			cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			// read cancellation closes the websocket, so send the interrupt over a
			// fresh client connection and wait for the terminal receipt on that client.
			result = errors.Join(result, app.interrupt(cleanup, id, active))
		}
	}()
	eventState := codexEventState{thread: id, turn: active, emit: emit, text: map[string]string{}}
	for {
		f, err := rpc.read(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		if len(f.ID) > 0 && f.Method != "" {
			if err := app.requestDecision(ctx, rpc.conn, f, &eventState); err != nil {
				return err
			}
			continue
		}
		terminal, err = eventState.consume(f)
		if terminal || err != nil {
			return err
		}
	}
}

func (app *codexApp) interrupt(ctx context.Context, id, turn string) (result error) {
	defer func() {
		if result != nil {
			app.cancel()
		}
	}()
	r, err := app.connect(ctx)
	if err != nil {
		return err
	}
	defer r.conn.CloseNow()
	if _, err = r.call(ctx, "thread/resume", map[string]any{"threadId": id, "excludeTurns": true}); err != nil {
		return err
	}
	_, err = r.call(ctx, "turn/interrupt", map[string]string{"threadId": id, "turnId": turn})
	if err != nil {
		return err
	}
	for {
		f, err := r.read(ctx)
		if err != nil {
			return err
		}
		if f.Method == "turn/completed" {
			var p struct {
				ThreadID string
				Turn     struct{ ID string }
			}
			if err = json.Unmarshal(f.Params, &p); err != nil {
				return err
			}
			if p.ThreadID == id && p.Turn.ID == turn {
				return nil
			}
		}
	}
}
