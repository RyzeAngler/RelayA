package chatroom

import "time"

type PlanStatus string

const (
	PlanStatusDraft     PlanStatus = "draft"   // 草案已生成，等待用户确认
	PlanStatusRunning   PlanStatus = "running" // DAG 执行中
	PlanStatusPaused    PlanStatus = "paused"  // blocked、节点失败或超最大返工轮次，等待人工介入
	PlanStatusCompleted PlanStatus = "completed"
	PlanStatusCanceled  PlanStatus = "canceled"
)

type NodeStatus string

const (
	NodeStatusPending   NodeStatus = "pending"
	NodeStatusReady     NodeStatus = "ready"
	NodeStatusRunning   NodeStatus = "running"
	NodeStatusCompleted NodeStatus = "completed"
	NodeStatusFailed    NodeStatus = "failed"
	NodeStatusBlocked   NodeStatus = "blocked"
	NodeStatusSkipped   NodeStatus = "skipped"
)

type ExecutionMode string

const (
	ModeReadOnly    ExecutionMode = "read_only"    // 读锁并发：映射 NoFileEditHint = true
	ModeWriteShared ExecutionMode = "write_shared" // 写锁串行：映射 NoFileEditHint = false
)

type NodeVerdict string

const (
	VerdictDone     NodeVerdict = "done"
	VerdictPass     NodeVerdict = "pass"
	VerdictNeedsFix NodeVerdict = "needs_fix"
	VerdictBlocked  NodeVerdict = "blocked"
)

type LoopPolicy struct {
	ReturnToNodeID string `json:"return_to_node_id"`
	MaxRounds      int    `json:"max_rounds"`
}

type PlanNode struct {
	ID         string        `json:"id"`
	Title      string        `json:"title"`
	AgentID    string        `json:"agent_id"`
	Role       string        `json:"role"` // analyst | developer | verifier | summarizer
	Mode       ExecutionMode `json:"mode"`
	Task       string        `json:"task"`
	DependsOn  []string      `json:"depends_on"`
	InputFiles []string      `json:"input_files"`
	OutputFile string        `json:"output_file"`
	OnNeedsFix *LoopPolicy   `json:"on_needs_fix,omitempty"`
	Status     NodeStatus    `json:"status"`
	Round      int           `json:"round"`
	Verdict    NodeVerdict   `json:"verdict,omitempty"`
	MessageID  string        `json:"message_id,omitempty"`
	ErrorText  string        `json:"error_text,omitempty"`
}

type ExecutionPlan struct {
	AutoConfirm        bool       `json:"auto_confirm"`
	Revision           int64      `json:"revision"`
	ClientSubmissionID string     `json:"client_submission_id"`
	ID                 string     `json:"id"`
	SessionID          string     `json:"session_id"` // 所属房间/本次新建聊天的唯一 Session ID（同本地目录名）
	PlanSeq            int        `json:"plan_seq"`   // 该 Session 内的第几个调度计划（1, 2, 3...）
	RoomID             string     `json:"room_id"`
	SourceMsgID        string     `json:"source_msg_id"`
	CreatedByHost      bool       `json:"created_by_host"`
	Summary            string     `json:"summary"`
	Status             PlanStatus `json:"status"`
	Nodes              []PlanNode `json:"nodes"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
}
