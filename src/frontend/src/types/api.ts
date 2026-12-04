/** Shared DTOs returned by the Suxuan Desktop REST API. */

export type PresenceStatus = "online" | "offline";
export type NetworkStatus = "connected" | "disconnected" | "degraded";
export type AgentType = string;
export type AgentStatus = "online" | "offline" | "degraded";
export type AgentAvailability = "idle" | "busy" | "unavailable";
export type TaskStatusGroup =
  | "pending"
  | "running"
  | "completed"
  | "rejected"
  | "failed"
  | "cancelled";
export type TaskStatus =
  | "queued"
  | "pending_acceptance"
  | "accepted"
  | "starting"
  | "running"
  | "completed"
  | "rejected"
  | "failed"
  | "cancelled";

export interface ApiEnvelope<T> {
  code: number;
  message: string;
  data: T;
  request_id: string;
  details?: Array<{ field: string; reason: string }>;
}

export interface SuxuanState {
  name: string;
  status: "online" | "offline";
  network_status: NetworkStatus;
  latency_ms: number | null;
  listen_address?: string;
  app_version?: string;
  protocol_version?: string;
}

export interface PersonRef {
  person_id: string;
  display_name: string;
  avatar_url: string | null;
}

export interface LocalNode {
  person: PersonRef;
  device: {
    device_id: string;
    name: string;
  };
  suxuan: SuxuanState;
}

export interface TaskSummary {
  task_id: string;
  title: string;
  sender: PersonRef;
  recipient: PersonRef;
  created_at: string;
  received_at: string | null;
  updated_at: string;
  status: TaskStatus;
  status_group: TaskStatusGroup;
  revision: number;
}

export type FileAvailability = "ready" | "receiving" | "failed" | "missing";

export interface TaskInputFile {
  file_id: string;
  name: string;
  mime_type: string;
  size_bytes: number;
  availability: FileAvailability;
}

export interface TaskPayload {
  title: string;
  description: string;
  input_files: TaskInputFile[];
  expected_result: string;
  context_items: Array<{
    kind: string;
    title: string;
    text?: string;
    uri?: string;
  }>;
}

export interface EligibleAgent {
  agent_id: string;
  agent_type: AgentType;
  display_name: string;
  status: AgentStatus;
  availability: AgentAvailability;
  current_task_id: string | null;
  capabilities?: {
    start: boolean;
    resume: boolean;
    cancel: boolean;
    stream_events: boolean;
  };
  selectable: boolean;
  unavailable_reason: string | null;
}

export interface TaskDetail extends Omit<TaskSummary, "title"> {
  payload: TaskPayload;
  assigned_agent_id: string | null;
  outcome?: TaskOutcome;
  cancel_requested_at?: string;
  permissions: {
    can_accept: boolean;
    can_reject: boolean;
    can_execute: boolean;
  };
  eligible_agents?: EligibleAgent[];
}

export interface TaskOutcome {
  status: TaskStatus;
  summary?: string;
  items?: Array<{
    id: string;
    ordinal: number;
    kind: string;
    title: string;
    content: string;
    artifact_id?: string;
  }>;
  artifacts?: Array<{
    artifact_id: string;
    name: string;
    mime_type: string;
    size_bytes: number;
    availability: FileAvailability;
  }>;
  failure?: { code: string; message: string };
  started_at?: string;
  completed_at?: string;
}

export interface Pagination {
  page: number;
  page_size: number;
  total: number;
  total_pages: number;
  has_previous: boolean;
  has_next: boolean;
}

export interface TeamMember {
  person_id: string;
  display_name: string;
  avatar_url: string | null;
  presence_status: PresenceStatus;
  current_device: {
    device_id: string;
    name: string;
    suxuan_version: string;
  } | null;
  latency_ms: number | null;
  can_receive_tasks: boolean;
  cannot_receive_reason: string | null;
  last_seen_at: string | null;
}

export interface TeamMemberDetail extends TeamMember {
  timezone: string;
  current_device_id: string | null;
  devices: Array<{
    device_id: string;
    name: string;
    hostname: string;
    os: string;
    arch: string;
    suxuan: {
      status: "online" | "offline";
      app_version: string;
      protocol_version: string;
      last_seen_at: string | null;
    };
  }>;
}

export interface LocalAgent {
  agent_id: string;
  agent_type: AgentType;
  display_name: string;
  capability_label: string;
  version: string;
  status: AgentStatus;
  availability: AgentAvailability;
  current_task: { task_id: string; title: string } | null;
  current_task_id?: string | null;
  last_heartbeat_at: string | null;
  probe_latency_ms: number;
  is_default: boolean;
}

export interface SettingsData {
  profile: {
    person_id: string;
    display_name: string;
    avatar_url: string | null;
  };
  suxuan: SuxuanState;
  default_agent_id: string | null;
  default_agent_type: AgentType | null;
  storage: {
    data_directory: string;
    file_directory: string;
  };
  notifications: {
    task_received: boolean;
    task_completed: boolean;
  };
  timezone: string;
  last_saved_at: string;
  revision: number;
}

export interface ConnectionPeer {
  hub_id: string;
  person_id: string;
  device_id: string;
  display_name: string;
  device_name: string;
  address: string;
  port: number;
  status: PresenceStatus;
  network_status: NetworkStatus;
  connection_state:
    | "discovered"
    | "connecting"
    | "handshaking"
    | "authenticated"
    | "disconnected"
    | "authentication_failed";
  latency_ms: number;
  app_version?: string;
  protocol_version?: string;
  last_seen_at: string | null;
}

export interface ConnectionData {
  enabled: boolean;
  key_configured: boolean;
  key_fingerprint?: string;
  discovery_address: string;
  peer_listen_address: string;
  revision: number;
  peers: ConnectionPeer[];
}

export interface TaskListData {
  items: TaskSummary[];
  pagination: Pagination;
}

export interface TeamListData {
  items: TeamMember[];
  pagination: Pagination;
}

export interface LocalAgentsData {
  items: LocalAgent[];
  checked_at: string;
}

export interface DetectionResult {
  agent_type: AgentType;
  detected: boolean;
  agent_id: string | null;
  version: string | null;
  status: AgentStatus | null;
  probe_latency_ms: number | null;
  error: string | null;
}

export interface AgentDetectionData {
  detection_id: string;
  status: "queued" | "running" | "completed" | "failed";
  started_at: string;
  completed_at: string | null;
  results: DetectionResult[];
}

export interface SettingsPatch {
  profile?: { display_name?: string };
  suxuan?: { name?: string };
  default_agent_id?: string;
  storage?: Partial<SettingsData["storage"]>;
  notifications?: Partial<SettingsData["notifications"]>;
}

export interface EventMessage {
  event_id: string;
  type: string;
  resource_type: string;
  resource_id: string;
  revision: number;
  occurred_at: string;
}
