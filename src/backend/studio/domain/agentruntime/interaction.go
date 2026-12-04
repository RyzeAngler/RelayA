package agentruntime

import (
	"context"
	"encoding/json"
	"errors"
)

const (
	WaitingForInput EventType = "waiting_for_input"
	Unconfirmed     EventType = "unconfirmed"
	Interrupted     EventType = "interrupted"
	LimitReached    EventType = "limit_reached"
)

var (
	ErrAwaitingInput = errors.New("等待人工处理")
	ErrUnconfirmed   = errors.New("原生回合结果待确认")
	ErrInterrupted   = errors.New("原生回合中断")
	ErrLimitReached  = errors.New("达到原生运行限制")
)

type NativeInteraction struct {
	ID        string                `json:"id"`
	AgentID   string                `json:"agent_id"`
	Kind      string                `json:"kind"`
	Title     string                `json:"title"`
	Questions []InteractionQuestion `json:"questions,omitempty"`
}

type InteractionQuestion struct {
	ID          string              `json:"id"`
	Question    string              `json:"question"`
	Detail      string              `json:"detail,omitempty"`
	Header      string              `json:"header,omitempty"`
	Options     []InteractionOption `json:"options,omitempty"`
	MultiSelect bool                `json:"multiSelect,omitempty"`
	Intent      json.RawMessage     `json:"intent,omitempty"`
}

type InteractionOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

type InteractionAnswer struct {
	Outcome string           `json:"outcome,omitempty"`
	Answers []QuestionAnswer `json:"answers,omitempty"`
}

type QuestionAnswer struct {
	ID       string   `json:"id"`
	Selected []string `json:"selected"`
	Custom   string   `json:"custom,omitempty"`
}

// Register returns a single-use reply channel. Removal releases an unanswered
// request when its native owner closes or withdraws it.
type InteractionHandler func(context.Context, NativeInteraction) (<-chan InteractionAnswer, func(), error)
