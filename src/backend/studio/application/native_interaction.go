package application

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

// NativeInteractions belongs to a running Studio process. Replies are scoped
// to the requesting room and expire with the CLI request that owns them.
type NativeInteractions struct {
	mu      sync.Mutex
	pending map[string]pendingInteraction
}
type pendingInteraction struct {
	room    string
	request agentruntime.NativeInteraction
	reply   chan agentruntime.InteractionAnswer
	ctx     context.Context
}

func (s *NativeInteractions) Request(room, agent string) agentruntime.InteractionHandler {
	return func(ctx context.Context, request agentruntime.NativeInteraction) (<-chan agentruntime.InteractionAnswer, func(), error) {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		request.ID, request.AgentID = uuid.NewString(), agent
		reply := make(chan agentruntime.InteractionAnswer, 1)
		s.mu.Lock()
		if s.pending == nil {
			s.pending = make(map[string]pendingInteraction)
		}
		s.pending[request.ID] = pendingInteraction{room, request, reply, ctx}
		s.mu.Unlock()
		remove := func() { s.mu.Lock(); delete(s.pending, request.ID); s.mu.Unlock() }
		stop := context.AfterFunc(ctx, remove)
		return reply, func() { stop(); remove() }, nil
	}
}

func (s *NativeInteractions) Pending(room string) []agentruntime.NativeInteraction {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := []agentruntime.NativeInteraction{}
	for _, pending := range s.pending {
		if pending.room == room && pending.ctx.Err() == nil {
			result = append(result, pending.request)
		}
	}
	slices.SortFunc(result, func(a, b agentruntime.NativeInteraction) int { return strings.Compare(a.ID, b.ID) })
	return result
}

func (s *NativeInteractions) Answer(room, id string, answer agentruntime.InteractionAnswer) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.pending[id]
	if !ok || p.room != room || p.ctx.Err() != nil {
		return chatroom.ErrNotFound
	}
	if !validInteractionAnswer(p.request, answer) {
		return fmt.Errorf("%w: 请选择该请求提供的选项，或为问题填写回答", chatroom.ErrInvalidArgument)
	}
	delete(s.pending, id)
	p.reply <- answer
	return nil
}

func validInteractionAnswer(req agentruntime.NativeInteraction, answer agentruntime.InteractionAnswer) bool {
	if answer.Outcome != "" {
		if len(answer.Answers) != 0 {
			return false
		}
		return answer.Outcome == "cancelled" || req.Kind == "approval" && (answer.Outcome == "allowed-once" || answer.Outcome == "rejected")
	}
	if req.Kind != "questions" || len(answer.Answers) != len(req.Questions) {
		return false
	}
	seen := map[string]bool{}
	for _, item := range answer.Answers {
		i := slices.IndexFunc(req.Questions, func(q agentruntime.InteractionQuestion) bool { return q.ID == item.ID })
		if i < 0 || seen[item.ID] {
			return false
		}
		seen[item.ID] = true
		q := req.Questions[i]
		selected := map[string]bool{}
		for _, label := range item.Selected {
			if selected[label] || !slices.ContainsFunc(q.Options, func(o agentruntime.InteractionOption) bool { return o.Label == label }) {
				return false
			}
			selected[label] = true
		}
		n := len(selected)
		if strings.TrimSpace(item.Custom) != "" {
			var intent struct{ Kind string }
			if len(q.Intent) > 0 && (json.Unmarshal(q.Intent, &intent) != nil || intent.Kind == "approval") {
				return false
			}
			n++
		}
		if n == 0 || !q.MultiSelect && n != 1 {
			return false
		}
	}
	return true
}
