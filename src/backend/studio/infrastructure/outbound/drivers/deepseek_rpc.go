package drivers

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
)

var errDeepseekDisconnected = errors.New("deepseek SDK transport disconnected")

type deepseekPeer struct {
	scanner      *bufio.Scanner
	encoder      *json.Encoder
	nextID       int
	state        *deepseekTurnState
	ignoreEvents bool
	exited       bool
}

type deepseekFrame struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code    json.RawMessage `json:"code"`
		Message string          `json:"message"`
	} `json:"error"`
}

func newDeepseekPeer(reader io.Reader, writer io.Writer, state *deepseekTurnState) *deepseekPeer {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
	return &deepseekPeer{scanner: scanner, encoder: json.NewEncoder(writer), state: state}
}

func (p *deepseekPeer) call(method string, params, output any) error {
	p.nextID++
	id := p.nextID
	request := struct {
		JSONRPC string `json:"jsonrpc"`
		ID      int    `json:"id"`
		Method  string `json:"method"`
		Params  any    `json:"params,omitempty"`
	}{"2.0", id, method, params}
	if err := p.encoder.Encode(request); err != nil {
		p.exited = true
		return fmt.Errorf("write deepseek %s: %w", method, errors.Join(errDeepseekDisconnected, err))
	}
	for p.scanner.Scan() {
		raw := append(json.RawMessage(nil), p.scanner.Bytes()...)
		var frame deepseekFrame
		if err := json.Unmarshal(raw, &frame); err != nil || frame.JSONRPC != "2.0" {
			p.exited = true
			return errors.New("deepseek SDK emitted an invalid JSON-RPC frame")
		}
		if frame.Method != "" {
			if err := p.handleNotification(frame, raw); err != nil {
				return err
			}
			continue
		}
		if string(frame.ID) != strconv.Itoa(id) {
			p.exited = true
			return errors.New("deepseek SDK response ID does not match request")
		}
		if frame.Error != nil {
			return fmt.Errorf("deepseek %s failed (%s): %s", method, string(frame.Error.Code), frame.Error.Message)
		}
		if len(frame.Result) == 0 {
			p.exited = true
			return fmt.Errorf("deepseek %s response has no result", method)
		}
		if output != nil {
			if err := json.Unmarshal(frame.Result, output); err != nil {
				return fmt.Errorf("decode deepseek %s result: %w", method, err)
			}
		}
		return nil
	}
	p.exited = true
	if err := p.scanner.Err(); err != nil {
		if errors.Is(err, os.ErrClosed) || errors.Is(err, io.ErrClosedPipe) {
			return fmt.Errorf("read deepseek %s: %w", method, errors.Join(errDeepseekDisconnected, err))
		}
		return fmt.Errorf("read deepseek %s: %w", method, err)
	}
	return fmt.Errorf("deepseek SDK exited before answering %s: %w", method, errDeepseekDisconnected)
}

func (p *deepseekPeer) handleNotification(frame deepseekFrame, raw json.RawMessage) error {
	if len(frame.ID) > 0 && string(frame.ID) != "null" {
		// Approval and structured questions need a future explicit user responder.
		// Reject unexpected server requests; no implicit tool approval is granted.
		return p.encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": frame.ID, "error": map[string]any{
			"code": -32601, "message": "Suxuan has no interactive responder for this SDK request",
		}})
	}
	if p.ignoreEvents {
		return nil
	}
	return p.state.consume(frame, raw)
}
