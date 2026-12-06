import type { ApiEnvelope } from "../types/api";
import type {
  AgentCatalogSnapshot,
  BackgroundService,
  ConsensusInput,
  ConsensusItem,
  DiscoveredProcess,
  ModelCatalog,
  RoomAgent,
  RoomAgentInput,
  RoomAgentSettings,
  RoomDetail,
  RoomInput,
  RoomMessage,
  ServiceInput,
  StudioAgentType,
  StudioProject,
  StudioRoom,
  StudioRoomSummary,
  TerminalOpened,
} from "../types/studio";
import { DesktopApiError, type JsonRequestOptions } from "./httpClient";
import { serviceClients } from "./serviceClients";

export async function requestStudio<T>(
  path: string,
  options: JsonRequestOptions = {},
): Promise<T> {
  const { body, revision, idempotencyKey, ...init } = options;
  const headers = new Headers(init.headers);
  headers.set("Accept", "application/json");
  if (body !== undefined) headers.set("Content-Type", "application/json");
  if (revision !== undefined) headers.set("If-Match", `"${revision}"`);
  if (idempotencyKey) headers.set("Idempotency-Key", idempotencyKey);
  const response = await serviceClients.studio.fetch(path, {
    ...init,
    headers,
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  let envelope: ApiEnvelope<T>;
  try {
    envelope = (await response.json()) as ApiEnvelope<T>;
  } catch {
    throw new DesktopApiError(
      `工作台返回了无效响应（HTTP ${response.status}）`,
      response.status,
      response.status,
      undefined,
      "studio",
    );
  }
  if (!response.ok || envelope.code !== 0)
    throw new DesktopApiError(
      studioErrorMessage(envelope.message),
      envelope.code,
      response.status,
      envelope.request_id,
      "studio",
    );
  return envelope.data;
}
export function studioErrorMessage(message: string): string {
  if (message.includes("NEW_SESSION_SUMMARY_FAILED"))
    return "总结未完成，当前会话与同步进度已保留，请重试";
  if (message.includes("room agent is busy"))
    return "智能体正在回复，请先停止生成";
  if (message.includes("new session snapshot changed"))
    return "会话状态已变化，请刷新后重试开启新会话";
  if (
    message.includes("process identity changed") ||
    message.includes("protected")
  )
    return "外部进程状态已变化或受系统保护，请重新扫描后再试";
  if (message.includes("explicit confirmation"))
    return "关闭外部进程前需要显式确认";
  if (
    message.includes("background service") &&
    (message.includes("conflict") || message.includes("already"))
  )
    return "后台服务名称已存在或状态冲突";
  const conflictPrefix = "studio resource conflict: ";
  if (message.startsWith(conflictPrefix))
    return message.slice(conflictPrefix.length);
  if (message.includes("studio resource conflict"))
    return "数据已更新或重复，请刷新后重试";
  return message || "工作台请求失败";
}
const id = encodeURIComponent;
export const studioApi = {
  health: (signal?: AbortSignal) =>
    requestStudio<{ status: string; service: string }>("/health", { signal }),
  catalog: (signal?: AbortSignal) =>
    requestStudio<AgentCatalogSnapshot>("/agents/catalog", {
      signal,
    }),
  models: (agentType: StudioAgentType, signal?: AbortSignal) =>
    requestStudio<ModelCatalog>(`/agents/${id(agentType)}/models`, { signal }),
  checkRelease: (agentType: StudioAgentType) =>
    requestStudio<{
      status:
        | "available"
        | "current"
        | "ahead"
        | "version_unknown"
        | "source_unknown";
      installed: string;
      latest?: string;
      source?: string;
    }>(`/agents/${id(agentType)}/release`),
  refreshCatalog: () =>
    requestStudio<AgentCatalogSnapshot>("/agents/catalog/refresh", {
      method: "POST",
    }),
  projects: (signal?: AbortSignal) =>
    requestStudio<{ projects: StudioProject[] }>("/projects", { signal }),
  createProject: (input: { name: string; root_path: string }) =>
    requestStudio<StudioProject>("/projects", { method: "POST", body: input }),
  deleteProject: (projectID: string) =>
    requestStudio<unknown>(`/projects/${id(projectID)}`, { method: "DELETE" }),
  rooms: (projectID: string, signal?: AbortSignal) =>
    requestStudio<{ rooms: StudioRoomSummary[] }>(
      `/projects/${id(projectID)}/rooms`,
      {
        signal,
      },
    ),
  updateProject: (
    projectID: string,
    input: { name: string; budget_limit_usd: number },
  ) =>
    requestStudio<StudioProject>(`/projects/${id(projectID)}`, {
      method: "PATCH",
      body: input,
    }),
  createRoom: (projectID: string, input: RoomInput) =>
    requestStudio<StudioRoom>(`/projects/${id(projectID)}/rooms`, {
      method: "POST",
      body: input,
    }),
  room: (roomID: string, signal?: AbortSignal) =>
    requestStudio<RoomDetail>(`/rooms/${id(roomID)}`, { signal }),
  deleteRoom: (roomID: string) =>
    requestStudio<unknown>(`/rooms/${id(roomID)}`, { method: "DELETE" }),
  addAgent: (roomID: string, input: RoomAgentInput) =>
    requestStudio<RoomAgent>(`/rooms/${id(roomID)}/agents`, {
      method: "POST",
      body: input,
    }),
  patchRoomAgent: (agentID: string, input: Partial<RoomAgentSettings>) =>
    requestStudio<RoomAgent>(`/room-agents/${id(agentID)}`, {
      method: "PATCH",
      body: input,
    }),
  openTerminal: (agentID: string) =>
    requestStudio<TerminalOpened>(`/room-agents/${id(agentID)}/terminal`, {
      method: "POST",
    }),
  detachTerminal: (terminalID: string) =>
    requestStudio<unknown>(`/terminals/${id(terminalID)}`, {
      method: "DELETE",
    }),
  closeTerminal: (agentID: string) =>
    requestStudio<unknown>(`/room-agents/${id(agentID)}/terminal`, {
      method: "DELETE",
    }),
  removeAgent: (_roomID: string, agentID: string) =>
    requestStudio<unknown>(`/room-agents/${id(agentID)}`, { method: "DELETE" }),
  messages: (roomID: string, signal?: AbortSignal) =>
    requestStudio<{ messages: RoomMessage[] }>(
      `/rooms/${id(roomID)}/messages`,
      { signal },
    ),
  newRoomSession: (room: StudioRoom) =>
    requestStudio<StudioRoom>(`/rooms/${id(room.id)}/new-session`, {
      method: "POST",
      body: { session_id: room.active_session_id },
    }),
  stopAgent: (_roomID: string, agentID: string) =>
    requestStudio<unknown>(`/room-agents/${id(agentID)}/stop-turn`, {
      method: "POST",
    }),
  cancelRoom: (roomID: string) =>
    requestStudio<unknown>(`/rooms/${id(roomID)}/cancel`, { method: "POST" }),
  rolloverAgent: (_roomID: string, agentID: string) =>
    requestStudio<unknown>(`/room-agents/${id(agentID)}/new-session`, {
      method: "POST",
    }),
  consensus: (projectID: string, signal?: AbortSignal) =>
    requestStudio<{ items: ConsensusItem[] }>(
      `/projects/${id(projectID)}/consensus`,
      { signal },
    ),
  addConsensus: (projectID: string, input: ConsensusInput) =>
    requestStudio<ConsensusItem>(`/projects/${id(projectID)}/consensus`, {
      method: "POST",
      body: input,
    }),
  deleteConsensus: (itemID: string) =>
    requestStudio<unknown>(`/consensus/${id(itemID)}`, { method: "DELETE" }),
  updateConsensus: (
    itemID: string,
    input: ConsensusInput & { revision: number },
  ) =>
    requestStudio<ConsensusItem>(`/consensus/${id(itemID)}`, {
      method: "PATCH",
      body: input,
    }),
  services: (signal?: AbortSignal) =>
    requestStudio<{ services: BackgroundService[] }>("/background-services", {
      signal,
    }),
  registerService: (input: ServiceInput) =>
    requestStudio<BackgroundService>("/background-services", {
      method: "POST",
      body: input,
    }),
  serviceAction: (serviceID: string, action: "start" | "stop" | "restart") =>
    requestStudio<BackgroundService>(
      `/background-services/${id(serviceID)}/${action}`,
      { method: "POST" },
    ),
  deleteService: (serviceID: string) =>
    requestStudio<unknown>(`/background-services/${id(serviceID)}`, {
      method: "DELETE",
    }),
  discoverProcesses: (signal?: AbortSignal) =>
    requestStudio<{ processes: DiscoveredProcess[] }>(
      "/background-services/discovered",
      { signal },
    ),
  terminateProcess: (process: DiscoveredProcess) =>
    requestStudio<unknown>(
      `/background-services/discovered/${process.pid}/terminate`,
      { method: "POST", body: { identity: process.identity, confirmed: true } },
    ),
};
