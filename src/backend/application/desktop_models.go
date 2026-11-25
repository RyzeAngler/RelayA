package application

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/relaya/relaya/src/backend/domain/agent"
	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/domain/task"
)

var (
	ErrNotFound                = errors.New("resource not found")
	ErrInvalidArgument         = errors.New("invalid argument")
	ErrForbidden               = errors.New("forbidden")
	ErrRevisionConflict        = errors.New("revision conflict")
	ErrTaskNotRecipient        = errors.New("task recipient does not match local profile")
	ErrTaskAlreadyDecided      = errors.New("task was already accepted or rejected")
	ErrTaskFilesUnavailable    = errors.New("task input files are unavailable")
	ErrAgentNotFound           = errors.New("agent not found")
	ErrAgentOffline            = errors.New("agent is offline")
	ErrAgentBusy               = errors.New("agent is busy")
	ErrAgentUnavailable        = errors.New("agent is unavailable")
	ErrAgentNotLocal           = errors.New("agent does not belong to the local device")
	ErrSettingsInvalid         = errors.New("settings are invalid")
	ErrSettingsPathInvalid     = errors.New("settings path is unavailable")
	ErrIdempotencyConflict     = errors.New("idempotency key conflict")
	ErrIdempotencyInProgress   = errors.New("idempotency request is still in progress")
	ErrMediaIntegrity          = errors.New("media integrity check failed")
	ErrArtifactNotReady        = errors.New("artifact is not ready")
	ErrArtifactIntegrity       = errors.New("artifact integrity check failed")
	ErrLocalStateLost          = errors.New("local execution state is unavailable")
	ErrSessionMismatch         = errors.New("provider session does not match task attempt")
	ErrSessionNotResumable     = errors.New("provider session is not resumable")
	ErrSessionNotActive        = errors.New("provider session is not active")
	ErrSessionProcessUntracked = errors.New("provider session process is untracked")
	ErrExecutionLeaseLost      = errors.New("execution lease is no longer owned")
	ErrExecutionNotRunnable    = errors.New("execution attempt is no longer runnable")
)

type PersonRef struct {
	PersonID    string  `json:"person_id"`
	DisplayName string  `json:"display_name"`
	AvatarURL   *string `json:"avatar_url"`
}

type RelayAState struct {
	HubID           string     `json:"hub_id"`
	Name            string     `json:"name"`
	Status          string     `json:"status"`
	NetworkStatus   string     `json:"network_status"`
	LatencyMS       int        `json:"latency_ms"`
	ListenAddress   string     `json:"listen_address,omitempty"`
	AppVersion      string     `json:"app_version,omitempty"`
	ProtocolVersion string     `json:"protocol_version,omitempty"`
	LastSeenAt      *time.Time `json:"last_seen_at,omitempty"`
}

type DeviceRef struct {
	DeviceID string `json:"device_id"`
	Name     string `json:"name"`
}

type LocalNodeView struct {
	Person PersonRef   `json:"person"`
	Device DeviceRef   `json:"device"`
	RelayA RelayAState `json:"relaya"`
}

type TaskSummary struct {
	TaskID      string     `json:"task_id"`
	Title       string     `json:"title"`
	Sender      PersonRef  `json:"sender"`
	Recipient   PersonRef  `json:"recipient"`
	CreatedAt   time.Time  `json:"created_at"`
	ReceivedAt  *time.Time `json:"received_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	Status      string     `json:"status"`
	StatusGroup string     `json:"status_group"`
	Revision    uint64     `json:"revision"`
}

type TaskCounts struct {
	PendingInbox   int       `json:"pending_inbox"`
	Running        int       `json:"running"`
	CompletedToday int       `json:"completed_today"`
	SentToday      int       `json:"sent_today"`
	Timezone       string    `json:"timezone"`
	DayStartedAt   time.Time `json:"day_started_at"`
}

type OnlineMembersView struct {
	Total int         `json:"total"`
	Items []PersonRef `json:"items"`
}

type CurrentTaskRef struct {
	TaskID string `json:"task_id"`
	Title  string `json:"title"`
}

type AgentCapabilitiesView struct {
	Start        bool `json:"start"`
	Resume       bool `json:"resume"`
	Cancel       bool `json:"cancel"`
	StreamEvents bool `json:"stream_events"`
}

type LocalAgentView struct {
	AgentID           string                 `json:"agent_id"`
	AgentType         string                 `json:"agent_type"`
	DisplayName       string                 `json:"display_name"`
	CapabilityLabel   string                 `json:"capability_label,omitempty"`
	Version           string                 `json:"version"`
	Status            string                 `json:"status"`
	Availability      string                 `json:"availability"`
	CurrentTask       *CurrentTaskRef        `json:"current_task"`
	CurrentTaskID     *string                `json:"current_task_id"`
	LastHeartbeatAt   *time.Time             `json:"last_heartbeat_at"`
	ProbeLatencyMS    int                    `json:"probe_latency_ms"`
	IsDefault         bool                   `json:"is_default"`
	Capabilities      *AgentCapabilitiesView `json:"capabilities,omitempty"`
	Selectable        bool                   `json:"selectable,omitempty"`
	UnavailableReason *string                `json:"unavailable_reason,omitempty"`
}

type OverviewView struct {
	RelayA        RelayAState       `json:"relaya"`
	TaskCounts    TaskCounts        `json:"task_counts"`
	RecentTasks   []TaskSummary     `json:"recent_tasks"`
	OnlineMembers OnlineMembersView `json:"online_members"`
	LocalAgents   []LocalAgentView  `json:"local_agents"`
	GeneratedAt   time.Time         `json:"generated_at"`
}

type TeamDeviceView struct {
	DeviceID          string       `json:"device_id"`
	Name              string       `json:"name"`
	Hostname          string       `json:"hostname,omitempty"`
	OS                string       `json:"os,omitempty"`
	Arch              string       `json:"arch,omitempty"`
	RelayAVersion     string       `json:"relaya_version,omitempty"`
	RelayA            *RelayAState `json:"relaya,omitempty"`
	LastSeenAt        *time.Time   `json:"-"`
	HasSupportedAgent bool         `json:"-"`
}

type TeamMemberView struct {
	PersonID            string           `json:"person_id"`
	DisplayName         string           `json:"display_name"`
	AvatarURL           *string          `json:"avatar_url"`
	Timezone            string           `json:"timezone,omitempty"`
	PresenceStatus      string           `json:"presence_status"`
	CurrentDevice       *TeamDeviceView  `json:"current_device,omitempty"`
	CurrentDeviceID     *string          `json:"current_device_id,omitempty"`
	Devices             []TeamDeviceView `json:"devices,omitempty"`
	LatencyMS           *int             `json:"latency_ms"`
	CanReceiveTasks     bool             `json:"can_receive_tasks"`
	CannotReceiveReason *string          `json:"cannot_receive_reason"`
	LastSeenAt          *time.Time       `json:"last_seen_at"`
}

type Pagination struct {
	Page        int  `json:"page"`
	PageSize    int  `json:"page_size"`
	Total       int  `json:"total"`
	TotalPages  int  `json:"total_pages"`
	HasPrevious bool `json:"has_previous"`
	HasNext     bool `json:"has_next"`
}

func NewPagination(page, pageSize, total int) Pagination {
	totalPages := 0
	if total > 0 {
		totalPages = (total + pageSize - 1) / pageSize
	}
	return Pagination{Page: page, PageSize: pageSize, Total: total, TotalPages: totalPages, HasPrevious: page > 1, HasNext: page < totalPages}
}

type TeamMemberFilter struct {
	Query           string
	PresenceStatus  string
	CanReceiveTasks *bool
	Page            int
	PageSize        int
	Sort            string
}

type TeamMemberPage struct {
	Items      []TeamMemberView `json:"items"`
	Pagination Pagination       `json:"pagination"`
}

type TaskListFilter struct {
	Mailbox      string
	StatusGroups []string
	Page         int
	PageSize     int
	Sort         string
}

type TaskPage struct {
	Items      []TaskSummary `json:"items"`
	Pagination Pagination    `json:"pagination"`
}

type TaskInputFileView struct {
	FileID       string `json:"file_id"`
	Name         string `json:"name"`
	MIMEType     string `json:"mime_type"`
	SizeBytes    int64  `json:"size_bytes"`
	Availability string `json:"availability"`
}

type TaskContextItemView struct {
	Kind  string `json:"kind"`
	Title string `json:"title"`
	Text  string `json:"text,omitempty"`
	URI   string `json:"uri,omitempty"`
}

type TaskPayloadView struct {
	Title          string                `json:"title"`
	Description    string                `json:"description"`
	InputFiles     []TaskInputFileView   `json:"input_files"`
	ExpectedResult string                `json:"expected_result"`
	ContextItems   []TaskContextItemView `json:"context_items"`
}

type TaskPermissions struct {
	CanAccept  bool `json:"can_accept"`
	CanReject  bool `json:"can_reject"`
	CanExecute bool `json:"can_execute"`
}

type TaskDetailView struct {
	ReturnDelivery    *ReturnNotification `json:"return_delivery,omitempty"`
	TaskID            string              `json:"task_id"`
	Payload           TaskPayloadView     `json:"payload"`
	Sender            PersonRef           `json:"sender"`
	Recipient         PersonRef           `json:"recipient"`
	CreatedAt         time.Time           `json:"created_at"`
	ReceivedAt        *time.Time          `json:"received_at"`
	UpdatedAt         time.Time           `json:"updated_at"`
	Status            string              `json:"status"`
	StatusGroup       string              `json:"status_group"`
	AssignedAgentID   *string             `json:"assigned_agent_id"`
	AcceptedAt        *time.Time          `json:"accepted_at,omitempty"`
	CancelRequestedAt *time.Time          `json:"cancel_requested_at,omitempty"`
	Revision          uint64              `json:"revision"`
	Permissions       TaskPermissions     `json:"permissions"`
	EligibleAgents    []LocalAgentView    `json:"eligible_agents,omitempty"`
	Outcome           *TaskOutcomeView    `json:"outcome,omitempty"`
}

type TaskOutcomeView struct {
	Status      string           `json:"status"`
	Summary     string           `json:"summary,omitempty"`
	Items       []ResultItemView `json:"items,omitempty"`
	Artifacts   []ResultArtifact `json:"artifacts,omitempty"`
	Failure     *FailureView     `json:"failure,omitempty"`
	StartedAt   *time.Time       `json:"started_at,omitempty"`
	CompletedAt *time.Time       `json:"completed_at,omitempty"`
}

type ResultItemView struct {
	ID         string  `json:"id"`
	Ordinal    int     `json:"ordinal"`
	Kind       string  `json:"kind"`
	Title      string  `json:"title"`
	Content    string  `json:"content"`
	ArtifactID *string `json:"artifact_id,omitempty"`
}

type ResultArtifact struct {
	ArtifactID   string `json:"artifact_id"`
	Name         string `json:"name"`
	MIMEType     string `json:"mime_type"`
	SizeBytes    int64  `json:"size_bytes"`
	Availability string `json:"availability"`
}

type FailureView struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type StorageSettings struct {
	DataDirectory string `json:"data_directory"`
	FileDirectory string `json:"file_directory"`
}

type NotificationSettings struct {
	TaskReceived  bool `json:"task_received"`
	TaskCompleted bool `json:"task_completed"`
}

type SettingsView struct {
	Profile          PersonRef            `json:"profile"`
	RelayA           RelayAState          `json:"relaya"`
	DefaultAgentID   *string              `json:"default_agent_id"`
	DefaultAgentType *string              `json:"default_agent_type"`
	Storage          StorageSettings      `json:"storage"`
	Notifications    NotificationSettings `json:"notifications"`
	Timezone         string               `json:"timezone"`
	LastSavedAt      time.Time            `json:"last_saved_at"`
	Revision         uint64               `json:"revision"`
}

type ProfileSettingsPatch struct {
	DisplayName *string `json:"display_name,omitempty"`
}

type RelayASettingsPatch struct {
	Name *string `json:"name,omitempty"`
}

type StorageSettingsPatch struct {
	DataDirectory *string `json:"data_directory,omitempty"`
	FileDirectory *string `json:"file_directory,omitempty"`
}

type NotificationSettingsPatch struct {
	TaskReceived  *bool `json:"task_received,omitempty"`
	TaskCompleted *bool `json:"task_completed,omitempty"`
}

type SettingsPatch struct {
	Profile        *ProfileSettingsPatch      `json:"profile,omitempty"`
	RelayA         *RelayASettingsPatch       `json:"relaya,omitempty"`
	DefaultAgentID *string                    `json:"default_agent_id,omitempty"`
	Storage        *StorageSettingsPatch      `json:"storage,omitempty"`
	Notifications  *NotificationSettingsPatch `json:"notifications,omitempty"`
}

type SettingsUpdateResult struct {
	Settings        SettingsView `json:"settings"`
	RestartRequired bool         `json:"restart_required"`
	RestartFields   []string     `json:"restart_fields"`
}

// ConnectionPeerView describes a RelayA peer discovered on the local network.
// The view intentionally contains only operational identity and presence data;
// the connection key itself is never returned by the desktop API.
type ConnectionPeerView struct {
	HubID           string     `json:"hub_id"`
	PersonID        string     `json:"person_id"`
	DeviceID        string     `json:"device_id"`
	DisplayName     string     `json:"display_name"`
	DeviceName      string     `json:"device_name"`
	Address         string     `json:"address"`
	Port            int        `json:"port"`
	Status          string     `json:"status"`
	NetworkStatus   string     `json:"network_status"`
	ConnectionState string     `json:"connection_state"`
	LatencyMS       int        `json:"latency_ms"`
	AppVersion      string     `json:"app_version,omitempty"`
	ProtocolVersion string     `json:"protocol_version,omitempty"`
	LastSeenAt      *time.Time `json:"last_seen_at,omitempty"`
}

// ConnectionView is the complete local-network connection state rendered by
// the Settings page.
type ConnectionView struct {
	Enabled           bool                 `json:"enabled"`
	KeyConfigured     bool                 `json:"key_configured"`
	KeyFingerprint    string               `json:"key_fingerprint,omitempty"`
	DiscoveryAddress  string               `json:"discovery_address"`
	PeerListenAddress string               `json:"peer_listen_address"`
	Revision          uint64               `json:"revision"`
	Peers             []ConnectionPeerView `json:"peers"`
}

// ConnectionPatch changes the shared LAN namespace key. An empty key is
// rejected; clearing is exposed as an explicit DELETE operation.
type ConnectionPatch struct {
	Key string `json:"key"`
}

// ConnectionManager owns LAN discovery and peer-channel lifecycle.
type ConnectionManager interface {
	Connection(context.Context) (ConnectionView, error)
	UpdateKey(context.Context, string) (ConnectionView, error)
	ClearKey(context.Context) (ConnectionView, error)
}

type Media struct {
	ID        string
	MIMEType  string
	SizeBytes int64
	SHA256    string
	Content   []byte
	UpdatedAt time.Time
}

type ReadSeekCloser interface {
	io.Reader
	io.Seeker
	io.Closer
}

type ArtifactDownload struct {
	ID        string
	Name      string
	MIMEType  string
	SizeBytes int64
	SHA256    string
	UpdatedAt time.Time
	Content   ReadSeekCloser
}

type MediaView struct {
	MediaID   string    `json:"media_id"`
	AvatarURL string    `json:"avatar_url"`
	MIMEType  string    `json:"mime_type"`
	SizeBytes int64     `json:"size_bytes"`
	UpdatedAt time.Time `json:"updated_at"`
}

type DetectionResult struct {
	AgentType      string             `json:"agent_type"`
	Detected       bool               `json:"detected"`
	AgentID        *string            `json:"agent_id"`
	Version        string             `json:"version,omitempty"`
	Status         string             `json:"status"`
	ProbeLatencyMS int                `json:"probe_latency_ms"`
	Command        string             `json:"-"`
	Capabilities   agent.Capabilities `json:"capabilities"`
	Error          *string            `json:"error"`
}

type DetectionView struct {
	DetectionID string            `json:"detection_id"`
	Status      string            `json:"status"`
	StartedAt   time.Time         `json:"started_at"`
	CompletedAt time.Time         `json:"completed_at"`
	Results     []DetectionResult `json:"results"`
}

type ResourceEvent struct {
	EventID      string    `json:"event_id"`
	Type         string    `json:"type"`
	ResourceType string    `json:"resource_type"`
	ResourceID   string    `json:"resource_id"`
	Revision     uint64    `json:"revision"`
	OccurredAt   time.Time `json:"occurred_at"`
}

type ResourceEventPublisher interface {
	PublishResource(ResourceEvent)
}

type AgentDetector interface {
	Detect(context.Context, []string) ([]DetectionResult, error)
}

type DispatchRequest struct {
	TaskID    identity.TaskID
	AttemptID identity.AttemptID
	AgentID   identity.AgentID
}

type AttemptDispatcher interface {
	Enqueue(context.Context, DispatchRequest) error
}

type DesktopRepository interface {
	GetLocalNode(context.Context) (LocalNodeView, error)
	GetOverview(context.Context, identity.PersonID, int, int, time.Time) (OverviewView, error)
	ListTeamMembers(context.Context, TeamMemberFilter) (TeamMemberPage, error)
	GetTeamMember(context.Context, identity.PersonID) (TeamMemberView, error)
	ListTaskViews(context.Context, identity.PersonID, TaskListFilter) (TaskPage, error)
	GetTaskDetail(context.Context, identity.TaskID, identity.PersonID, bool) (TaskDetailView, error)
	ListLocalAgents(context.Context, identity.DeviceID, string, bool) ([]LocalAgentView, error)
	GetLocalAgent(context.Context, identity.AgentID, identity.DeviceID, bool) (LocalAgentView, error)
	GetSettings(context.Context) (SettingsView, error)
	UpdateSettings(context.Context, uint64, SettingsPatch, time.Time) (SettingsUpdateResult, error)
	PutAvatar(context.Context, identity.PersonID, string, []byte, time.Time) (MediaView, error)
	GetMedia(context.Context, string) (Media, error)
	OpenArtifact(context.Context, identity.ArtifactID, identity.PersonID) (ArtifactDownload, error)
	UpsertDetection(context.Context, identity.DeviceID, DetectionResult, time.Time) (DetectionResult, error)
	GetLocalProfile(context.Context) (identity.PersonID, identity.DeviceID, identity.HubID, error)
	TaskInputFilesReady(context.Context, identity.TaskID) (bool, error)
}

type IdempotencyRecord struct {
	Key          string
	Method       string
	Path         string
	RequestHash  string
	State        string
	HTTPStatus   int
	ResponseJSON []byte
	CreatedAt    time.Time
}

const (
	IdempotencyStateProcessing = "processing"
	IdempotencyStateCompleted  = "completed"
)

type IdempotencyRepository interface {
	GetIdempotency(context.Context, string) (IdempotencyRecord, bool, error)
	BeginIdempotency(context.Context, IdempotencyRecord) (IdempotencyRecord, bool, error)
	CompleteIdempotency(context.Context, IdempotencyRecord) error
}

func TaskStatusGroup(status task.Status) string {
	switch status {
	case task.StatusQueued, task.StatusPendingAcceptance:
		return "pending"
	case task.StatusAccepted, task.StatusStarting, task.StatusRunning:
		return "running"
	case task.StatusCompleted:
		return "completed"
	case task.StatusRejected:
		return "rejected"
	case task.StatusFailed:
		return "failed"
	case task.StatusCancelled:
		return "cancelled"
	default:
		return "failed"
	}
}
