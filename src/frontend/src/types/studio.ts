import type { Run, Turn } from "./studioRuns";
export type StudioAgentType = string;
export type AdapterSource = "builtin" | "bundled" | "user" | "env";
export interface AdapterCapabilities {
  read_only: boolean;
  studio_chat: boolean;
  native_tui: boolean;
  hub_task: boolean;
  project_register: boolean;
  list_models: boolean;
}
export type AgentActivity = "idle" | "running" | "error";
export interface RoomAgentSettings {
  model_name: string;
  reasoning_effort?: string;
  fast_mode?: boolean;
}
export interface RoomAgentInput extends RoomAgentSettings {
  agent_type: StudioAgentType;
  display_name: string;
}
export interface RoomInput {
  host_agent_type?: StudioAgentType;
  title: string;
  agents: RoomAgentInput[];
}
export interface ModelOption {
  id: string;
  display_name: string;
  reasoning_efforts: string[] | null;
  supports_fast_mode: boolean;
}
export interface ModelCatalog {
  default_model: string;
  models: ModelOption[] | null;
  reasoning_efforts: string[] | null;
  supports_fast_mode: boolean;
  custom_allowed: boolean;
  diagnostic: string;
  probe_failed?: boolean;
}
export interface TerminalOpened {
  terminal_id: string;
  ws_path: string;
  command: string;
  session_id: string;
}
export interface StudioProject {
  id: string;
  name: string;
  root_path: string;
  is_git_repo: boolean;
  git_branch: string;
  budget_limit_usd: number;
  created_at: string;
  updated_at: string;
}
export interface StudioRoom {
  id: string;
  project_id: string;
  title: string;
  next_seq: number;
  active_session_id: string;
  host_agent_id: string;
  always_use_host: boolean;
  created_at: string;
  updated_at: string;
}
export interface StudioRoomSummary extends StudioRoom {
  member_agent_types: StudioAgentType[];
}
export interface RoomAgent {
  artifact_dir?: string;
  id: string;
  room_id: string;
  agent_type: StudioAgentType;
  display_name: string;
  model_name: string;
  reasoning_effort?: string;
  fast_mode?: boolean;
  provider_session_id: string;
  native_storage_hint: string;
  active_checkpoint_id: string | null;
  last_synced_seq: number;
  turn_status: AgentActivity;
  active_pid: number;
  context_limit_tokens: number;
  last_context_tokens: number;
  context_occupancy_status: "exact" | "unknown";
  last_error: string;
  updated_at: string;
}
export interface StreamTrace {
  type: string;
  provider_session_id?: string;
  text?: string;
  capability_kind?: string;
  name?: string;
  touched_files?: string[];
  usage_kind?: string;
  native_storage_hint?: string;
  error?: string;
  raw_json?: unknown;
}
export interface FileConflict {
  files: string[];
  room_agent_ids: string[];
  message: string;
  detected_at: string;
  message_ids?: string[];
}
export interface RoomMessage {
  body_unavailable?: boolean;
  id: string;
  room_id: string;
  seq: number;
  sender_kind: "user" | "agent" | "system";
  sender_agent_id: string;
  content_markdown: string;
  trace_steps: StreamTrace[];
  touched_files: string[];
  conflict_alert: FileConflict | null;
  git_diff_stat: string;
  reply_to_message_id?: string;
  status:
    | "queued"
    | "streaming"
    | "completed"
    | "failed"
    | "cancelled"
    | "skipped";
  created_at: string;
}
export type ConsensusCategory =
  | "goal"
  | "decision"
  | "constraint"
  | "file_change";
export interface ConsensusItem {
  id: string;
  project_id: string;
  category: ConsensusCategory;
  title: string;
  content: string;
  source_message_id: string;
  pinned: boolean;
  revision: number;
  updated_at: string;
}
export interface AgentCatalogEntry {
  hub_available: boolean;
  native_tui: boolean;
  agent_type: StudioAgentType;
  display_name: string;
  source: AdapterSource;
  plugin_version: string;
  plugin_path: string;
  protocol: string;
  capabilities: AdapterCapabilities;
  available: boolean;
  executable: string;
  version: string;
  install_hint: string;
  native_storage_hint: string;
  visibility_boundary: string;
  desktop_app_available: boolean;
  diagnostic: string;
}
export interface AgentCatalogSnapshot {
  agents: AgentCatalogEntry[];
  adapter_dirs: string[] | null;
  diagnostics: string[] | null;
}
export function supportsStudio(entry: AgentCatalogEntry): boolean {
  return entry.available && entry.capabilities.studio_chat;
}
export function hostAgentTypes(
  entries: AgentCatalogEntry[] = [],
): Set<StudioAgentType> {
  return new Set(
    entries
      .filter((entry) => supportsStudio(entry) && entry.capabilities.read_only)
      .map((entry) => entry.agent_type),
  );
}
export function supportsNativeTUI(entry: AgentCatalogEntry): boolean {
  return entry.available && entry.native_tui && entry.capabilities.native_tui;
}
export function supportsHubTask(entry: AgentCatalogEntry): boolean {
  return entry.hub_available;
}
export function formatAgentFallback(agentType: string): string {
  return agentType
    .split(/[-_]+/)
    .filter(Boolean)
    .map((part) => part.slice(0, 1).toUpperCase() + part.slice(1))
    .join(" ");
}
export function adapterToneClass(agentType: string): string {
  if (agentType === "codex") return "codex";
  if (agentType === "antigravity") return "antigravity";
  if (agentType === "deepseek-harness") return "deepseek-harness";
  if (agentType === "claude") return "claude";
  return "external";
}
export interface BackgroundService {
  id: string;
  name: string;
  command: string;
  args: string[];
  working_dir: string;
  port_hint: number;
  status: "stopped" | "starting" | "running" | "stopping" | "crashed";
  pid: number;
  pgid: number;
  started_at: string | null;
  last_error: string;
  updated_at: string;
}
export interface DiscoveredProcess {
  pid: number;
  parent_pid: number;
  name: string;
  executable: string;
  script_path?: string;
  arguments?: string[];
  arguments_known?: boolean;
  arguments_error?: string;
  started_at: string;
  runtime_seconds: number;
  identity: string;
  can_terminate: boolean;
  protection_reason?: string;
  ports: number[] | null;
  ports_known: boolean;
  port_error?: string;
}
export interface StudioEvent {
  run?: Run;
  turn?: Turn;
  stream_event?: { type: string; name?: string };
  message?: RoomMessage;
  type: string;
  room_id?: string;
  project_id?: string;
  room_agent_id?: string;
  session_id?: string;
  client_submission_id?: string;
}
export interface RoomDetail {
  room: StudioRoom;
  agents: RoomAgent[];
}
export interface ConsensusInput {
  category: ConsensusCategory;
  title: string;
  content: string;
  source_message_id?: string;
}
export type ServiceInput = Pick<
  BackgroundService,
  "name" | "command" | "args" | "working_dir" | "port_hint"
>;

export const BUILTIN_AGENT_LABELS: Record<string, string> = {
  codex: "Codex",
  antigravity: "Antigravity",
  "deepseek-harness": "DeepSeek Harness",
  claude: "Claude Code",
};
