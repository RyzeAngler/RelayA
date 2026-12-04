package drivers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

type deepseekInteraction struct {
	session, request string
	cancel           context.CancelFunc
	remove           func()
}

type deepseekResponses struct {
	ctx      context.Context
	interact agentruntime.InteractionHandler
	stop     context.CancelFunc
	mu       sync.Mutex
	pending  map[string]*deepseekInteraction
	writers  sync.WaitGroup
	err      error
}

func (p *deepseekPeer) serverRequest(f deepseekFrame) error {
	var arg struct {
		SessionID, RequestID, ToolName, Reason string
		Questions                              []agentruntime.InteractionQuestion
	}
	if err := json.Unmarshal(f.Params, &arg); err != nil {
		return err
	}
	req := agentruntime.NativeInteraction{}
	switch f.Method {
	case "approval/request":
		req.Kind = "approval"
		req.Title = strings.TrimSpace(arg.ToolName + " " + arg.Reason)
	case "user-question/ask":
		req.Kind, req.Title, req.Questions = "questions", "请回答成员的问题", arg.Questions
	}
	if req.Kind == "" || p.responses.interact == nil || !p.state.inTurn || p.ignoreEvents || (arg.SessionID != p.state.sessionID && !p.state.children[arg.SessionID]) {
		return p.write(map[string]any{"jsonrpc": "2.0", "id": f.ID, "error": map[string]any{"code": -32601, "message": "No responder for this request or session"}})
	}
	if req.Kind == "questions" && (arg.RequestID == "" || len(req.Questions) == 0) {
		return errors.New("DeepSeek question has no request identity or questions")
	}
	key := string(f.ID)
	responses := &p.responses
	ctx, cancel := context.WithCancel(responses.ctx)
	reply, remove, err := responses.interact(ctx, req)
	if err != nil {
		cancel()
		return err
	}
	entry := &deepseekInteraction{session: arg.SessionID, request: arg.RequestID, cancel: cancel, remove: remove}
	responses.mu.Lock()
	if responses.pending[key] != nil {
		responses.mu.Unlock()
		cancel()
		remove()
		return fmt.Errorf("DeepSeek repeated pending request %s", key)
	}
	responses.pending[key] = entry
	responses.mu.Unlock()
	if err := p.state.emit(agentruntime.NormalizedStreamEvent{Type: agentruntime.WaitingForInput, ProviderSessionID: p.state.sessionID, Name: "interaction_requested", Text: req.Title}); err != nil {
		return err
	}
	responses.writers.Add(1)
	go func() {
		defer responses.writers.Done()
		select {
		case <-ctx.Done():
			return
		case answer := <-reply:
			responses.mu.Lock()
			defer responses.mu.Unlock()
			if responses.pending[key] != entry || ctx.Err() != nil {
				return
			}
			delete(responses.pending, key)
			defer cancel()
			defer remove()
			for i := range answer.Answers {
				if answer.Answers[i].Selected == nil {
					answer.Answers[i].Selected = []string{}
				}
			}
			var result any = answer
			if req.Kind == "questions" && answer.Outcome == "cancelled" {
				result = map[string]bool{"cancelled": true}
			}
			if err := p.write(map[string]any{"jsonrpc": "2.0", "id": f.ID, "result": result}); err != nil {
				responses.err = errors.Join(responses.err, errDeepseekDisconnected, err)
				responses.stop()
			}
		}
	}()
	return nil
}

func (r *deepseekResponses) withdraw(session, request string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for k, p := range r.pending {
		if session == "" || (session == p.session && request != "" && p.request == request) {
			delete(r.pending, k)
			p.cancel()
			p.remove()
		}
	}
}

func (p *deepseekPeer) write(frame any) error {
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	return p.encoder.Encode(frame)
}
