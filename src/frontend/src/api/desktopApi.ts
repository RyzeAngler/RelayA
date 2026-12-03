import {
  hasProjectDirectoryPicker,
  selectProjectDirectory,
} from "../lib/desktopBridge";
import { triggerBrowserDownload } from "../lib/download";
import type {
  AgentDetectionData,
  AgentType,
  ApiEnvelope,
  ConnectionData,
  LocalAgentsData,
  LocalNode,
  SettingsData,
  SettingsPatch,
  TaskDetail,
  TaskListData,
  TeamListData,
  TeamMemberDetail,
} from "../types/api";
import { subscribeEventStream } from "./eventStream";
import { DesktopApiError, fetchAuthorized, requestJson } from "./httpClient";

export { DesktopApiError };

export const desktopApi = {
  getLocalNode: (signal?: AbortSignal) =>
    requestJson<LocalNode>("/local-node", { signal }),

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
    if (params.presenceStatus) {
      query.set("presence_status", params.presenceStatus);
    }
    if (params.canReceiveTasks !== undefined) {
      query.set("can_receive_tasks", String(params.canReceiveTasks));
    }
    query.set("page", String(params.page ?? 1));
    query.set("page_size", String(params.pageSize ?? 20));
    query.set("sort", "-presence_status,-last_seen_at");
    return requestJson<TeamListData>(`/team/members?${query.toString()}`, {
      signal,
    });
  },

  getTeamMember: (personId: string, signal?: AbortSignal) =>
    requestJson<TeamMemberDetail>(
      `/team/members/${encodeURIComponent(personId)}`,
      { signal },
    ),

  listTasks: (
    mailbox: "inbox" | "sent",
    page = 1,
    pageSize = 20,
    signal?: AbortSignal,
  ) => {
    const sort = mailbox === "inbox" ? "-received_at" : "-created_at";
    return requestJson<TaskListData>(
      `/tasks?mailbox=${mailbox}&page=${page}&page_size=${pageSize}&sort=${sort}`,
      { signal },
    );
  },

  getTask: (
    taskId: string,
    includeEligibleAgents = false,
    signal?: AbortSignal,
  ) =>
    requestJson<TaskDetail>(
      `/tasks/${encodeURIComponent(taskId)}${includeEligibleAgents ? "?include=eligible_agents" : ""}`,
      { signal },
    ),

  decideTask: (
    taskId: string,
    decision: { status: "accepted" } | { status: "rejected" },
    revision: number,
  ) =>
    requestJson<TaskDetail>(`/tasks/${encodeURIComponent(taskId)}`, {
      method: "PATCH",
      body: decision,
      revision,
      idempotencyKey: `desktop-task-decision-${taskId}-${revision}`,
    }),

  selectProjectDirectory,

  get hasDirectoryPicker(): boolean {
    return hasProjectDirectoryPicker();
  },

  getAvatar: async (url: string, signal?: AbortSignal) => {
    const mediaId = url.match(/\/api\/v1\/media\/([^/?#]+)$/)?.[1];
    if (!mediaId) throw new Error("头像地址无效");
    const response = await fetchAuthorized(`/media/${mediaId}`, { signal });
    if (!response.ok) throw new Error("头像加载失败");
    return response.blob();
  },

  startTask: (
    taskId: string,
    agentId: string,
    localProjectPath: string,
    revision: number,
  ) =>
    requestJson<TaskDetail>(`/tasks/${encodeURIComponent(taskId)}/attempts`, {
      method: "POST",
      body: { agent_id: agentId, local_project_path: localProjectPath },
      revision,
      idempotencyKey: `desktop-task-execute-${taskId}-${revision}`,
    }),

  acceptAndExecuteTask: (
    taskId: string,
    agentId: string,
    localProjectPath: string,
    revision: number,
  ) =>
    requestJson<TaskDetail>(
      `/tasks/${encodeURIComponent(taskId)}/accept-and-execute`,
      {
        method: "POST",
        body: { agent_id: agentId, local_project_path: localProjectPath },
        revision,
        idempotencyKey: `desktop-task-accept-and-execute-${taskId}-${revision}`,
      },
    ),

  cancelTask: (taskId: string) =>
    requestJson<TaskDetail>(`/tasks/${encodeURIComponent(taskId)}/cancel`, {
      method: "POST",
      idempotencyKey: `desktop-task-cancel-${taskId}-${Date.now()}`,
    }),

  downloadArtifact: async (artifactId: string, name: string) => {
    const response = await fetchAuthorized(
      `/artifacts/${encodeURIComponent(artifactId)}`,
      { headers: { Accept: "application/octet-stream" } },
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
    triggerBrowserDownload(blob, name);
  },

  listAgents: (signal?: AbortSignal) =>
    requestJson<LocalAgentsData>("/local-agents", { signal }),

  detectAgents: (agentTypes: AgentType[] = ["codex", "claude"]) =>
    requestJson<AgentDetectionData>("/agent-detections", {
      method: "POST",
      body: { agent_types: agentTypes },
      idempotencyKey: `desktop-agent-detection-${Date.now()}`,
    }),

  getSettings: (signal?: AbortSignal) =>
    requestJson<SettingsData>("/settings", { signal }),

  getConnection: (signal?: AbortSignal) =>
    requestJson<ConnectionData>("/connection", { signal }),

  updateConnectionKey: (key: string) =>
    requestJson<ConnectionData>("/connection", {
      method: "PATCH",
      body: { key },
      idempotencyKey: `desktop-connection-key-${Date.now()}`,
    }),

  clearConnectionKey: () =>
    requestJson<ConnectionData>("/connection", {
      method: "DELETE",
      idempotencyKey: `desktop-connection-clear-${Date.now()}`,
    }),

  updateSettings: (patch: SettingsPatch, revision: number) =>
    requestJson<{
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
    const response = await fetchAuthorized("/profile/avatar", {
      method: "PUT",
      headers: {
        Accept: "application/json",
        "Content-Type": file.type,
        "Idempotency-Key": `desktop-avatar-${Date.now()}`,
      },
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

  subscribe: subscribeEventStream,
};
