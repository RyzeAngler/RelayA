import type {
  AgentDetectionData,
  ApiEnvelope,
  ConnectionData,
  EventMessage,
  LocalAgentsData,
  LocalNode,
  SettingsData,
  SettingsPatch,
  TaskDetail,
  TaskListData,
  TeamListData,
  TeamMemberDetail,
} from "../types/api";

const API_BASE = import.meta.env.VITE_RELAYA_API_BASE ?? "/api/v1";
const API_TOKEN =
  (window as typeof window & { __RELAYA_API_TOKEN__?: string })
    .__RELAYA_API_TOKEN__ ?? import.meta.env.VITE_RELAYA_API_TOKEN;

interface RelayADesktopBridge {
  packaged: boolean;
  selectProjectDirectory: () => Promise<string | null>;
}

const desktopBridge = (
  window as typeof window & { relayaDesktop?: RelayADesktopBridge }
).relayaDesktop;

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

async function request<T>(
  path: string,
  options: RequestOptions = {},
): Promise<T> {
  const { body, revision, idempotencyKey, ...init } = options;
  const headers = new Headers(options.headers);
  headers.set("Accept", "application/json");
  if (body !== undefined) headers.set("Content-Type", "application/json");
  if (idempotencyKey) headers.set("Idempotency-Key", idempotencyKey);
  if (revision !== undefined) headers.set("If-Match", `"${revision}"`);
  applyAuthorization(headers);

  const response = await fetch(`${API_BASE}${path}`, {
    ...init,
    headers,
    body: body === undefined ? undefined : JSON.stringify(body),
  });

  let payload: ApiEnvelope<T>;
  try {
    payload = await response.json();
  } catch {
    throw new DesktopApiError(
      `RelayA 返回了无效响应（HTTP ${response.status}）`,
      response.status,
      response.status,
    );
  }
  if (!response.ok || payload.code !== 0) {
    throw new DesktopApiError(
      payload.message || "RelayA 请求失败",
      payload.code,
      response.status,
      payload.request_id,
    );
  }

  return payload.data;
}

export const desktopApi = {
  getLocalNode: (signal?: AbortSignal) =>
    request<LocalNode>("/local-node", { signal }),

  listTeamMembers: (
    params: {
      query?: string;
      presenceStatus?: "online" | "offline";
      canReceiveTasks?: boolean;
      page?: number;
      pageSize?: number;
    } = {},
    signal?: AbortSignal,
  ) => {
    const query = new URLSearchParams();
    if (params.query) query.set("query", params.query);
    if (params.presenceStatus)
      query.set("presence_status", params.presenceStatus);
    if (params.canReceiveTasks !== undefined)
      query.set("can_receive_tasks", String(params.canReceiveTasks));
    query.set("page", String(params.page ?? 1));
    query.set("page_size", String(params.pageSize ?? 20));
    query.set("sort", "-presence_status,-last_seen_at");
    return request<TeamListData>(`/team/members?${query.toString()}`, {
      signal,
    });
  },

  getTeamMember: (personId: string, signal?: AbortSignal) =>
    request<TeamMemberDetail>(`/team/members/${encodeURIComponent(personId)}`, {
      signal,
    }),

  listTasks: (
    mailbox: "inbox" | "sent",
    page = 1,
    pageSize = 20,
    signal?: AbortSignal,
  ) => {
    const sort = mailbox === "inbox" ? "-received_at" : "-created_at";
    return request<TaskListData>(
      `/tasks?mailbox=${mailbox}&page=${page}&page_size=${pageSize}&sort=${sort}`,
      { signal },
    );
  },

  getTask: (
    taskId: string,
    includeEligibleAgents = false,
    signal?: AbortSignal,
  ) =>
    request<TaskDetail>(
      `/tasks/${encodeURIComponent(taskId)}${includeEligibleAgents ? "?include=eligible_agents" : ""}`,
      { signal },
    ),

  decideTask: (
    taskId: string,
    decision: { status: "accepted" } | { status: "rejected" },
    revision: number,
  ) =>
    request<TaskDetail>(`/tasks/${encodeURIComponent(taskId)}`, {
      method: "PATCH",
      body: decision,
      revision,
      idempotencyKey: `desktop-task-decision-${taskId}-${revision}`,
    }),

  selectProjectDirectory: () => {
    if (!desktopBridge?.selectProjectDirectory) {
      return Promise.reject(
        new Error("native project directory picker is unavailable"),
      );
    }
    return desktopBridge.selectProjectDirectory();
  },

  hasDirectoryPicker: Boolean(desktopBridge?.selectProjectDirectory),

  getAvatar: async (url: string, signal?: AbortSignal) => {
    const mediaId = url.match(/\/api\/v1\/media\/([^/?#]+)$/)?.[1];
    if (!mediaId) throw new Error("头像地址无效");
    const headers = new Headers();
    applyAuthorization(headers);
    const response = await fetch(`${API_BASE}/media/${mediaId}`, {
      headers,
      signal,
    });
    if (!response.ok) throw new Error("头像加载失败");
    return response.blob();
  },

  startTask: (
    taskId: string,
    agentId: string,
    localProjectPath: string,
    revision: number,
  ) =>
    request<TaskDetail>(`/tasks/${encodeURIComponent(taskId)}/attempts`, {
      method: "POST",
      body: { agent_id: agentId, local_project_path: localProjectPath },
      revision,
      idempotencyKey: `desktop-task-execute-${taskId}-${revision}`,
    }),

  cancelTask: (taskId: string) =>
    request<TaskDetail>(`/tasks/${encodeURIComponent(taskId)}/cancel`, {
      method: "POST",
      idempotencyKey: `desktop-task-cancel-${taskId}-${Date.now()}`,
    }),

  downloadArtifact: async (artifactId: string, name: string) => {
    const headers = new Headers({ Accept: "application/octet-stream" });
    applyAuthorization(headers);
    const response = await fetch(
      `${API_BASE}/artifacts/${encodeURIComponent(artifactId)}`,
      { headers },
    );
    if (!response.ok) {
      let message = "结果文件下载失败";
      let code = response.status;
      let requestId: string | undefined;
      try {
        const payload = (await response.json()) as ApiEnvelope<unknown>;
        message = payload.message || message;
        code = payload.code;
        requestId = payload.request_id;
      } catch {
        // Preserve a transport failure when the server did not return JSON.
      }
      throw new DesktopApiError(message, code, response.status, requestId);
    }
    const blob = await response.blob();
    const objectURL = URL.createObjectURL(blob);
    const anchor = document.createElement("a");
    anchor.href = objectURL;
    anchor.download = name;
    document.body.appendChild(anchor);
    anchor.click();
    anchor.remove();
    window.setTimeout(() => URL.revokeObjectURL(objectURL), 1000);
  },

  listAgents: (signal?: AbortSignal) =>
    request<LocalAgentsData>("/local-agents", { signal }),

  detectAgents: (agentTypes: Array<"codex" | "claude"> = ["codex", "claude"]) =>
    request<AgentDetectionData>("/agent-detections", {
      method: "POST",
      body: { agent_types: agentTypes },
      idempotencyKey: `desktop-agent-detection-${Date.now()}`,
    }),

  getSettings: (signal?: AbortSignal) =>
    request<SettingsData>("/settings", { signal }),

  getConnection: (signal?: AbortSignal) =>
    request<ConnectionData>("/connection", { signal }),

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
    request<{
      settings: SettingsData;
      restart_required: boolean;
      restart_fields: string[];
    }>("/settings", {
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
    const payload = (await response.json()) as ApiEnvelope<{
      avatar_url: string;
    }>;
    if (!response.ok || payload.code !== 0) {
      throw new DesktopApiError(
        payload.message || "头像上传失败",
        payload.code,
        response.status,
        payload.request_id,
      );
    }
    return payload.data;
  },

  subscribe: (
    onEvent: (event: EventMessage) => void,
    onError?: () => void,
    onConnect?: () => void,
  ) => {
    const controller = new AbortController();
    let lastEventId = "";

    const connect = async () => {
      while (!controller.signal.aborted) {
        try {
          const headers = new Headers({ Accept: "text/event-stream" });
          if (lastEventId) headers.set("Last-Event-ID", lastEventId);
          applyAuthorization(headers);
          const response = await fetch(
            `${API_BASE}/events/stream?types=task.*,peer.*,agent.*,settings.*`,
            { headers, signal: controller.signal },
          );
          if (response.status === 410) lastEventId = "";
          if (!response.ok || !response.body)
            throw new Error(`event stream returned HTTP ${response.status}`);
          onConnect?.();
          const reader = response.body.getReader();
          const decoder = new TextDecoder();
          let buffer = "";
          while (!controller.signal.aborted) {
            const { value, done } = await reader.read();
            if (done) {
              onError?.();
              break;
            }
            buffer = (
              buffer + decoder.decode(value, { stream: true })
            ).replaceAll("\r\n", "\n");
            let boundary = buffer.indexOf("\n\n");
            while (boundary >= 0) {
              const block = buffer.slice(0, boundary);
              buffer = buffer.slice(boundary + 2);
              const fields = new Map<string, string>();
              const dataLines: string[] = [];
              block.split("\n").forEach((line) => {
                if (line.startsWith(":")) return;
                const colon = line.indexOf(":");
                if (colon < 0) return;
                const name = line.slice(0, colon);
                const value = line.slice(colon + 1).replace(/^ /, "");
                if (name === "data") dataLines.push(value);
                else fields.set(name, value);
              });
              if (fields.has("id")) lastEventId = fields.get("id")!;
              const data = dataLines.join("\n");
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
        if (!controller.signal.aborted)
          await new Promise((resolve) => window.setTimeout(resolve, 1500));
      }
    };

    void connect();
    return () => controller.abort();
  },
};
