package chatroom

import (
	"fmt"
	"time"
)

type TurnStatus string

const (
	TurnPending   TurnStatus = "pending"
	TurnQueued    TurnStatus = "queued"
	TurnRunning   TurnStatus = "running"
	TurnCompleted TurnStatus = "completed"
	TurnFailed    TurnStatus = "failed"
	TurnCancelled TurnStatus = "cancelled"
	TurnSkipped   TurnStatus = "skipped"
)

type DeliverySpec struct {
	Path   string `json:"path"`
	Format string `json:"format"`
}

type TurnEdge struct {
	FromTurnID string `json:"from_turn_id"`
	ToTurnID   string `json:"to_turn_id"`
}

type ReportedFile struct {
	Path  string `json:"path"`
	Error string `json:"error,omitempty"`
}

type Turn struct {
	ID            string         `json:"id"`
	RunID         string         `json:"run_id"`
	AgentID       string         `json:"agent_id"`
	SubmissionID  string         `json:"-"`
	MessageID     string         `json:"message_id"`
	Title         string         `json:"title"`
	Task          string         `json:"task"`
	InputFiles    []string       `json:"input_files,omitempty"`
	OutputFile    string         `json:"output_file,omitempty"`
	DeliveryMode  string         `json:"delivery_mode,omitempty"`
	Outputs       []DeliverySpec `json:"outputs,omitempty"`
	ReportedFiles []ReportedFile `json:"reported_files,omitempty"`
	Deliveries    []DeliveryRef  `json:"deliveries,omitempty"`
	Status        TurnStatus     `json:"status"`
	BlockedBy     string         `json:"blocked_by,omitempty"`
	ErrorText     string         `json:"error_text,omitempty"`
	StartedAt     *time.Time     `json:"started_at,omitempty"`
	FinishedAt    *time.Time     `json:"finished_at,omitempty"`
}

type Run struct {
	ID           string     `json:"id"`
	RoomID       string     `json:"room_id"`
	SessionID    string     `json:"session_id"`
	TriggerMsgID string     `json:"trigger_msg_id"`
	CreatedAt    time.Time  `json:"created_at"`
	Turns        []Turn     `json:"turns"`
	Edges        []TurnEdge `json:"edges"`
}

func (r Run) DerivedStatus() string {
	status := "completed"
	for _, t := range r.Turns {
		switch t.Status {
		case TurnPending, TurnQueued, TurnRunning:
			return "running"
		case TurnFailed:
			status = "failed"
		case TurnCancelled:
			if status != "failed" {
				status = "cancelled"
			}
		}
	}
	return status
}

// Validate checks the immutable topology before it enters storage. An empty
// graph is a chat message with no addressed members.
func (r Run) Validate() error {
	degree := make(map[string]int, len(r.Turns))
	children := make(map[string][]string)
	for _, t := range r.Turns {
		if _, duplicate := degree[t.ID]; duplicate || t.ID == "" || t.AgentID == "" {
			return fmt.Errorf("%w: missing or duplicate turn identity %q", ErrInvalidArgument, t.ID)
		}
		degree[t.ID] = 0
	}
	seen := make(map[TurnEdge]bool, len(r.Edges))
	for _, e := range r.Edges {
		_, source := degree[e.FromTurnID]
		_, target := degree[e.ToTurnID]
		if !source || !target || seen[e] {
			return fmt.Errorf("%w: invalid dependency %v", ErrInvalidArgument, e)
		}
		seen[e] = true
		degree[e.ToTurnID]++
		children[e.FromTurnID] = append(children[e.FromTurnID], e.ToTurnID)
	}
	var ready []string
	for id, count := range degree {
		if count == 0 {
			ready = append(ready, id)
		}
	}
	for i := 0; i < len(ready); i++ {
		for _, child := range children[ready[i]] {
			degree[child]--
			if degree[child] == 0 {
				ready = append(ready, child)
			}
		}
	}
	if len(ready) != len(r.Turns) {
		return fmt.Errorf("%w: cycle in turn dependencies", ErrInvalidArgument)
	}
	return nil
}
