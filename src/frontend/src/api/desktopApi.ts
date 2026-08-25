import type {
  AgentDetectionData,
  ApiEnvelope,
  ConnectionData,
  EventMessage,
  LocalAgent,
  LocalAgentsData,
  LocalNode,
  OverviewData,
  SettingsData,
  SettingsPatch,
  TaskDetail,
  TaskListData,
  TeamListData,
  TeamMemberDetail,
} from "../types/api";

const API_BASE = import.meta.env.VITE_RELAYA_API_BASE ?? "/api/v1";
const API_TOKEN = (window as typeof window & { __RELAYA_API_TOKEN__?: string }).__RELAYA_API_TOKEN__ ?? import.meta.env.VITE_RELAYA_API_TOKEN;

function applyAuthorization(headers: Headers) {
  if (API_TOKEN) headers.set("Authorization", `Bearer ${API_TOKEN}`);
}

export class DesktopApiError extends Error {
  constructor(
    message: string,
    readonly code: number,
    readonly status: number,
    readonly requestId?: string,
  ) {
    super(message);
    this.name = "DesktopApiError";
  }
}

interface RequestOptions extends Omit<RequestInit, "body"> {
  body?: unknown;
  idempotencyKey?: string;
  revision?: number;
}

async function request<T>(path: string, options: RequestOptions = {}): Promise<T> {
  const headers = new Headers(options.headers);
  headers.set("Accept", "application/json");
  if (options.body !== undefined) headers.set("Content-Type", "application/json");
  if (options.idempotencyKey) headers.set("Idempotency-Key", options.idempotencyKey);
  if (options.revision !== undefined) headers.set("If-Match", `"${options.revision}"`);
  applyAuthorization(headers);

  const response = await fetch(`${API_BASE}${path}`, {
    ...options,
    headers,
    body: options.body === undefined ? undefined : JSON.stringify(options.body),
  });

  const payload = (await response.json()) as ApiEnvelope<T>;
  if (!response.ok || payload.code !== 0) {
    throw new DesktopApiError(payload.message || "RelayA 请求失败", payload.code, response.status, payload.request_id);
  }

  return payload.data;
}

export const desktopApi = {
  getLocalNode: () => request<LocalNode>("/local-node"),

  getOverview: (params: { recentTaskLimit?: number; onlineMemberLimit?: number } = {}) => {
    const query = new URLSearchParams();
    if (params.recentTaskLimit) query.set("recent_task_limit", String(params.recentTaskLimit));
    if (params.onlineMemberLimit) query.set("online_member_limit", String(params.onlineMemberLimit));
    return request<OverviewData>(`/overview${query.size ? `?${query.toString()}` : ""}`);
  },

  listTeamMembers: (params: {
    query?: string;
    presenceStatus?: "online" | "offline";
    canReceiveTasks?: boolean;
    page?: number;
    pageSize?: number;
  } = {}) => {
    const query = new URLSearchParams();
    if (params.query) query.set("query", params.query);
    if (params.presenceStatus) query.set("presence_status", params.presenceStatus);
    if (params.canReceiveTasks !== undefined) query.set("can_receive_tasks", String(params.canReceiveTasks));
    query.set("page", String(params.page ?? 1));
    query.set("page_size", String(params.pageSize ?? 20));
    query.set("sort", "-presence_status,-last_seen_at");
    return request<TeamListData>(`/team/members?${query.toString()}`);
  },

  getTeamMember: (personId: string) => request<TeamMemberDetail>(`/team/members/${encodeURIComponent(personId)}`),

  listTasks: (mailbox: "inbox" | "sent", page = 1, pageSize = 20) => {
    const sort = mailbox === "inbox" ? "-received_at" : "-created_at";
    return request<TaskListData>(`/tasks?mailbox=${mailbox}&page=${page}&page_size=${pageSize}&sort=${sort}`);
  },

  getTask: (taskId: string, includeEligibleAgents = false) =>
    request<TaskDetail>(`/tasks/${encodeURIComponent(taskId)}${includeEligibleAgents ? "?include=eligible_agents" : ""}`),

  decideTask: (
    taskId: string,
    decision: { status: "accepted"; assigned_agent_id: string } | { status: "rejected" },
    revision: number,
  ) =>
    request<{
      task_id: string;
      status: string;
      status_group: string;
      assigned_agent_id: string | null;
      accepted_at?: string;
      updated_at: string;
      revision: number;
    }>(`/tasks/${encodeURIComponent(taskId)}`, {
      method: "PATCH",
      body: decision,
      revision,
      idempotencyKey: `desktop-task-decision-${taskId}-${Date.now()}`,
    }),

  listAgents: () => request<LocalAgentsData>("/local-agents"),

  getAgent: (agentId: string) => request<LocalAgent>(`/local-agents/${encodeURIComponent(agentId)}`),

  detectAgents: (agentTypes: Array<"codex" | "claude"> = ["codex", "claude"]) =>
    request<AgentDetectionData>("/agent-detections", {
      method: "POST",
      body: { agent_types: agentTypes },
      idempotencyKey: `desktop-agent-detection-${Date.now()}`,
    }),

  getSettings: () => request<SettingsData>("/settings"),

  getConnection: () => request<ConnectionData>("/connection"),

  updateConnectionKey: (key: string) =>
    request<ConnectionData>("/connection", {
      method: "PATCH",
      body: { key },
      idempotencyKey: `desktop-connection-key-${Date.now()}`,
    }),

  clearConnectionKey: () =>
    request<ConnectionData>("/connection", {
      method: "DELETE",
      idempotencyKey: `desktop-connection-clear-${Date.now()}`,
    }),

  updateSettings: (patch: SettingsPatch, revision: number) =>
    request<{ settings: SettingsData; restart_required: boolean; restart_fields: string[] }>("/settings", {
      method: "PATCH",
      body: patch,
      revision,
      idempotencyKey: `desktop-settings-${Date.now()}`,
    }),

  uploadAvatar: async (file: File) => {
    const headers = new Headers({
      Accept: "application/json",
      "Content-Type": file.type,
      "Idempotency-Key": `desktop-avatar-${Date.now()}`,
    });
    applyAuthorization(headers);
    const response = await fetch(`${API_BASE}/profile/avatar`, {
      method: "PUT",
      headers,
      body: file,
    });
    const payload = (await response.json()) as ApiEnvelope<{ avatar_url: string }>;
    if (!response.ok || payload.code !== 0) {
      throw new DesktopApiError(payload.message || "头像上传失败", payload.code, response.status, payload.request_id);
    }
    return payload.data;
  },

  subscribe: (onEvent: (event: EventMessage) => void, onError?: () => void) => {
    const controller = new AbortController();
    let lastEventId = "";

    const connect = async () => {
      while (!controller.signal.aborted) {
        try {
          const headers = new Headers({ Accept: "text/event-stream" });
          if (lastEventId) headers.set("Last-Event-ID", lastEventId);
          applyAuthorization(headers);
          const response = await fetch(`${API_BASE}/events/stream?types=task.*,peer.*,agent.*,settings.*`, { headers, signal: controller.signal });
          if (response.status === 410) lastEventId = "";
          if (!response.ok || !response.body) throw new Error(`event stream returned HTTP ${response.status}`);
          const reader = response.body.getReader();
          const decoder = new TextDecoder();
          let buffer = "";
          while (!controller.signal.aborted) {
            const { value, done } = await reader.read();
            if (done) break;
            buffer += decoder.decode(value, { stream: true }).replaceAll("\r\n", "\n");
            let boundary = buffer.indexOf("\n\n");
            while (boundary >= 0) {
              const block = buffer.slice(0, boundary);
              buffer = buffer.slice(boundary + 2);
              const fields = new Map<string, string>();
              block.split("\n").forEach((line) => {
                if (line.startsWith(":")) return;
                const colon = line.indexOf(":");
                if (colon >= 0) fields.set(line.slice(0, colon), line.slice(colon + 1).trimStart());
              });
              if (fields.get("id")) lastEventId = fields.get("id") as string;
              const data = fields.get("data");
              if (data) {
                const envelope = JSON.parse(data) as ApiEnvelope<EventMessage>;
                if (envelope.code === 0) onEvent(envelope.data);
              }
              boundary = buffer.indexOf("\n\n");
            }
          }
        } catch {
          if (!controller.signal.aborted) onError?.();
        }
        if (!controller.signal.aborted) await new Promise((resolve) => window.setTimeout(resolve, 1500));
      }
    };

    void connect();
    return () => controller.abort();
  },
};
