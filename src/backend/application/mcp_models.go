package application

import "github.com/suxuan/suxuan/src/backend/domain/contextbundle"

// MCPMembersInput is the deliberately small, read-only team directory query
// exposed to MCP clients.
type MCPMembersInput struct {
	Query           string `json:"query,omitempty"`
	PresenceStatus  string `json:"presence_status,omitempty"`
	CanReceiveTasks *bool  `json:"can_receive_tasks,omitempty"`
	Page            int    `json:"page,omitempty"`
	PageSize        int    `json:"page_size,omitempty"`
	Sort            string `json:"sort,omitempty"`
}

// MCPAgentsInput limits discovery to Agent endpoints on the local Hub.
type MCPAgentsInput struct {
	AgentType           string `json:"agent_type,omitempty"`
	IncludeCapabilities bool   `json:"include_capabilities,omitempty"`
}

// MCPAgentsResult keeps the structured MCP output an object, as required by
// the MCP protocol's structuredContent representation.
type MCPAgentsResult struct {
	Items []LocalAgentView `json:"items"`
}

// MCPDelegateInput is the supported task-creation surface for Agent clients.
// It intentionally does not expose database, network, or provider-process
// controls.
type MCPDelegateInput struct {
	IdempotencyKey    string               `json:"idempotency_key,omitempty"`
	TargetPersonID    string               `json:"target_person_id"`
	PreferredProvider string               `json:"preferred_provider,omitempty"`
	PreferredAgentID  string               `json:"preferred_agent_id,omitempty"`
	Title             string               `json:"title"`
	Description       string               `json:"description"`
	ExpectedOutput    string               `json:"expected_output,omitempty"`
	TimeoutSeconds    int                  `json:"timeout_seconds,omitempty"`
	ContextSummary    string               `json:"context_summary,omitempty"`
	ContextItems      []contextbundle.Item `json:"context_items,omitempty"`
}

// MCPTaskCreated is returned after the task and its first outbox message have
// been committed locally.
type MCPTaskCreated struct {
	ReturnDelivery *ClientBinding `json:"return_delivery,omitempty"`
	TaskID         string         `json:"task_id"`
	TraceID        string         `json:"trace_id"`
	Status         string         `json:"status"`
	Revision       uint64         `json:"revision"`
	TargetPersonID string         `json:"target_person_id"`
}

// MCPTasksInput is a mailbox-scoped task query. Mailbox must be inbox or sent.
type MCPTasksInput struct {
	Mailbox      string   `json:"mailbox"`
	StatusGroups []string `json:"status_groups,omitempty"`
	Page         int      `json:"page,omitempty"`
	PageSize     int      `json:"page_size,omitempty"`
	Sort         string   `json:"sort,omitempty"`
}

// MCPTaskInput identifies one task visible to the local person.
type MCPTaskInput struct {
	TaskID string `json:"task_id"`
}

// MCPTaskWaitInput controls bounded polling of a task's terminal state.
type MCPTaskWaitInput struct {
	TaskID         string `json:"task_id"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty"`
}

// MCPTaskWaitResult returns the most recent task projection even when the
// bounded wait expires, allowing the caller to decide whether to poll again.
type MCPTaskWaitResult struct {
	Task      TaskDetailView `json:"task"`
	Completed bool           `json:"completed"`
	TimedOut  bool           `json:"timed_out"`
}

// MCPResultFetchInput selects a result file through its visible task.
type MCPResultFetchInput struct {
	TaskID     string `json:"task_id"`
	ArtifactID string `json:"artifact_id"`
}

type MCPResultFile struct {
	Path      string `json:"path"`
	Name      string `json:"name"`
	MIMEType  string `json:"mime_type"`
	SizeBytes int64  `json:"size_bytes"`
	SHA256    string `json:"sha256"`
}

// MCPResultAckInput confirms a terminal result after the original client has received it.
type MCPResultAckInput struct {
	TaskID           string `json:"task_id"`
	TerminalRevision uint64 `json:"terminal_revision"`
	NotificationID   string `json:"notification_id"`
}

type MCPResultAck struct {
	TaskID           string `json:"task_id"`
	TerminalRevision uint64 `json:"terminal_revision"`
	NotificationID   string `json:"notification_id"`
	State            string `json:"state"`
}
