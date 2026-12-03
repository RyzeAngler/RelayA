// Package chatroom defines local Studio projects, collaboration, and context.
package chatroom

import (
	"errors"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

var (
	ErrNotFound         = errors.New("studio resource not found")
	ErrConflict         = errors.New("studio resource conflict")
	ErrInvalidArgument  = errors.New("invalid studio argument")
	ErrAgentBusy        = errors.New("room agent is busy")
	ErrAgentBusyInChat  = errors.New("AGENT_BUSY_IN_CHAT")
	ErrAgentAttachedTUI = errors.New("AGENT_ATTACHED_TO_TUI")
	ErrSessionUnbound   = errors.New("AGENT_SESSION_UNBOUND")
	ErrSummaryFailed    = errors.New("NEW_SESSION_SUMMARY_FAILED")
	ErrRolloverConflict = errors.New("new session snapshot changed")
	ErrNotGitRepository = errors.New("not a Git repository")
)

type Project struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	RootPath       string    `json:"root_path"`
	GitBranch      string    `json:"git_branch"`
	IsGitRepo      bool      `json:"is_git_repo"`
	BudgetLimitUSD float64   `json:"budget_limit_usd"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type ProjectSync struct {
	Status string `json:"status"`
	Target string `json:"target,omitempty"`
}

type Room struct {
	ActiveSessionID       string                                 `json:"active_session_id"`
	HostAgentID           string                                 `json:"host_agent_id"`
	HostProviderSessionID string                                 `json:"host_provider_session_id"`
	AlwaysUseHost         bool                                   `json:"always_use_host"`
	ID                    string                                 `json:"id"`
	ProjectID             string                                 `json:"project_id"`
	Title                 string                                 `json:"title"`
	MaxHandoffHops        int                                    `json:"max_handoff_hops"`
	NextSeq               int64                                  `json:"next_seq"`
	CreatedAt             time.Time                              `json:"created_at"`
	UpdatedAt             time.Time                              `json:"updated_at"`
	ProjectSync           map[agentruntime.AgentType]ProjectSync `json:"project_sync,omitempty"`
}

type RoomAgent struct {
	ProtocolSessionID          string                 `json:"-"`
	ID                         string                 `json:"id"`
	RoomID                     string                 `json:"room_id"`
	AgentType                  agentruntime.AgentType `json:"agent_type"`
	DisplayName                string                 `json:"display_name"`
	ModelName                  string                 `json:"model_name"`
	ReasoningEffort            string                 `json:"reasoning_effort"`
	FastMode                   bool                   `json:"fast_mode"`
	DisplayOrder               int                    `json:"display_order"`
	ProviderSessionID          string                 `json:"provider_session_id"`
	NativeStorageHint          string                 `json:"native_storage_hint"`
	ActiveCheckpointID         string                 `json:"active_checkpoint_id"`
	LastSyncedSeq              int64                  `json:"last_synced_seq"`
	LastCumulativeInputTokens  int64                  `json:"last_cumulative_input_tokens"`
	LastCumulativeOutputTokens int64                  `json:"last_cumulative_output_tokens"`
	TurnStatus                 string                 `json:"turn_status"`
	ActivePID                  int                    `json:"active_pid"`
	ContextLimitTokens         int64                  `json:"context_limit_tokens"`
	LastContextTokens          int64                  `json:"last_context_tokens"`
	ContextOccupancyStatus     string                 `json:"context_occupancy_status"`
	LastError                  string                 `json:"last_error"`
	UpdatedAt                  time.Time              `json:"updated_at"`
	ProjectSync                *ProjectSync           `json:"project_sync,omitempty"`
}

func (m RoomMessage) InProgress() bool { return m.Status == "queued" || m.Status == "streaming" }

type RoomMessage struct {
	ReplyToMessageID    string                               `json:"reply_to_message_id,omitempty"`
	RequestDigest       string                               `json:"-"`
	ID                  string                               `json:"id"`
	RoomID              string                               `json:"room_id"`
	Seq                 int64                                `json:"seq"`
	SenderKind          string                               `json:"sender_kind"`
	SenderAgentID       string                               `json:"sender_agent_id"`
	NoFileEditRequested bool                                 `json:"no_file_edit_requested"`
	ContentMarkdown     string                               `json:"content_markdown"`
	TraceSteps          []agentruntime.NormalizedStreamEvent `json:"trace_steps"`
	TouchedFiles        []string                             `json:"touched_files"`
	ConflictAlert       *FileConflictAlert                   `json:"conflict_alert"`
	GitDiffStat         string                               `json:"git_diff_stat"`
	Status              string                               `json:"status"`
	CreatedAt           time.Time                            `json:"created_at"`
}

type ConsensusItem struct {
	ID              string    `json:"id"`
	ProjectID       string    `json:"project_id"`
	Category        string    `json:"category"`
	Title           string    `json:"title"`
	Content         string    `json:"content"`
	SourceMessageID string    `json:"source_message_id"`
	Pinned          bool      `json:"pinned"`
	Revision        int64     `json:"revision"`
	UpdatedAt       time.Time `json:"updated_at"`
}

type RolloverCheckpoint struct {
	ID                string    `json:"id"`
	RoomAgentID       string    `json:"room_agent_id"`
	PreviousSessionID string    `json:"previous_session_id"`
	CoveredThroughSeq int64     `json:"covered_through_seq"`
	SummaryMarkdown   string    `json:"summary_markdown"`
	CreatedAt         time.Time `json:"created_at"`
}

// RolloverSnapshot freezes committed history without keeping a DB transaction
// open while a model or another slow summary generator runs.
type RolloverSnapshot struct {
	Agent     RoomAgent
	Room      Room
	CutoffSeq int64
	Messages  []RoomMessage
}
