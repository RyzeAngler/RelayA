import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ExecutionPlan } from "../../../src/frontend/src/types/studioPlans";
import { studioPlans } from "../../../src/frontend/src/api/studioPlans";
import { studioApi } from "../../../src/frontend/src/api/studioApi";
import { monitorApi } from "../../../src/frontend/src/api/monitorApi";
import { formatErrorMessage } from "../../../src/frontend/src/api/queries";
import { DesktopApiError } from "../../../src/frontend/src/api/httpClient";
const fetchMock = vi.fn();
beforeEach(() => {
  vi.stubGlobal("window", {
    suxuanDesktop: {
      services: {
        getState: async () => ({
          hub: {
            status: "failed",
            baseUrl: "",
            apiToken: "",
            diagnostics: "Hub exited",
          },
          studio: {
            status: "ready",
            baseUrl: "http://127.0.0.1:44002",
            apiToken: "studio-token",
            diagnostics: "",
          },
        }),
      },
    },
  });
  vi.stubGlobal("fetch", fetchMock);
  fetchMock.mockReset().mockResolvedValue({
    ok: true,
    status: 200,
    json: async () => ({ code: 0, data: { id: "saved" } }),
  });
});
afterEach(() => vi.unstubAllGlobals());
describe("Studio REST contracts", () => {
  it("sends local project and room operations to Studio while Hub is unavailable", async () => {
    await studioApi.createProject({ name: "项目", root_path: "/work/project" });
    await studioApi.updateProject("p/1", {
      name: "新名称",
      budget_limit_usd: 5,
    });
    await studioApi.createRoom("p/1", "开发室");
    expect(fetchMock.mock.calls.map(([url]) => url)).toEqual([
      "http://127.0.0.1:44002/api/studio/v1/projects",
      "http://127.0.0.1:44002/api/studio/v1/projects/p%2F1",
      "http://127.0.0.1:44002/api/studio/v1/projects/p%2F1/rooms",
    ]);
    expect(JSON.parse(fetchMock.mock.calls[1][1].body)).toEqual({
      name: "新名称",
      budget_limit_usd: 5,
    });
    for (const [, init] of fetchMock.mock.calls)
      expect(new Headers(init.headers).get("Authorization")).toBe(
        "Bearer studio-token",
      );
  });
  it("posts room-scoped plan drafts with their stable submission ID", async () => {
    const input = {
      room_id: "room/1",
      session_id: "sess",
      always_use_host: true,
      encoded_text: "复核",
      mentions: [],
      client_submission_id: "request",
    };
    await studioPlans.draft(input);
    expect(fetchMock.mock.calls[0][0]).toBe(
      "http://127.0.0.1:44002/api/studio/v1/rooms/room%2F1/plans/draft",
    );
    expect(JSON.parse(fetchMock.mock.calls[0][1].body)).toEqual(input);
  });
  it("confirms the exact revision returned after a draft edit", async () => {
    const saved: ExecutionPlan = {
      session_id: "session",
      plan_seq: 1,
      source_msg_id: "source",
      created_by_host: true,
      summary: "检查",
      status: "draft",
      updated_at: "2026-12-03T01:00:00Z",
      id: "plan",
      room_id: "room",
      revision: 8,
      nodes: [],
    };
    fetchMock.mockResolvedValueOnce({
      ok: true,
      status: 200,
      json: async () => ({ code: 0, data: saved }),
    });
    const updated = await studioPlans.edit({ ...saved, revision: 7 }, []);
    await studioPlans.action(updated, "confirm");
    expect(JSON.parse(fetchMock.mock.calls[0][1].body)).toEqual({
      revision: 7,
      nodes: [],
    });
    expect(JSON.parse(fetchMock.mock.calls[1][1].body)).toEqual({
      revision: 8,
    });
  });
  it("uses native stop-turn and new-session endpoints and propagates failed summaries", async () => {
    await studioApi.stopAgent("room-1", "agent/1");
    await studioApi.rolloverAgent("room-1", "agent/1");
    expect(fetchMock.mock.calls.map(([url]) => url)).toEqual([
      "http://127.0.0.1:44002/api/studio/v1/room-agents/agent%2F1/stop-turn",
      "http://127.0.0.1:44002/api/studio/v1/room-agents/agent%2F1/new-session",
    ]);
    fetchMock.mockResolvedValueOnce({
      ok: false,
      status: 502,
      json: async () => ({
        code: 10009,
        message: "NEW_SESSION_SUMMARY_FAILED: unavailable",
      }),
    });
    await expect(
      studioApi.rolloverAgent("room-1", "agent-1"),
    ).rejects.toMatchObject({
      status: 502,
      service: "studio",
      message: "总结未完成，当前会话与同步进度已保留，请重试",
    });
  });
  it("preserves localized Studio 409 conflict messages through formatErrorMessage while keeping Hub 409 intact", async () => {
    fetchMock.mockResolvedValueOnce({
      ok: false,
      status: 409,
      json: async () => ({
        code: 10007,
        message: "room agent is busy",
      }),
    });
    const studioBusy = await studioApi
      .rolloverAgent("room-1", "agent-1")
      .catch((error: unknown) => error);
    expect(formatErrorMessage(studioBusy)).toBe("智能体正在回复，请先停止生成");

    fetchMock.mockResolvedValueOnce({
      ok: false,
      status: 409,
      json: async () => ({
        code: 10007,
        message: "process identity changed or is protected",
      }),
    });
    const procConflict = await studioApi
      .terminateProcess({
        pid: 1234,
        identity: "expired",
      } as Parameters<typeof studioApi.terminateProcess>[0])
      .catch((error: unknown) => error);
    expect(formatErrorMessage(procConflict)).toBe(
      "外部进程状态已变化或受系统保护，请重新扫描后再试",
    );

    const hubConflict = new DesktopApiError("revision mismatch", 10007, 409);
    expect(formatErrorMessage(hubConflict)).toBe("数据已更新，请刷新后重试");
  });
  it("requires the scanner identity and explicit confirmation for external termination", async () => {
    await studioApi.terminateProcess({
      pid: 1234,
      identity: "scanner-issued",
    } as Parameters<typeof studioApi.terminateProcess>[0]);
    expect(fetchMock.mock.calls[0][0]).toContain("/discovered/1234/terminate");
    expect(JSON.parse(fetchMock.mock.calls[0][1].body)).toEqual({
      identity: "scanner-issued",
      confirmed: true,
    });
  });
  it("scopes capability queries to one selected agent and one capability type", async () => {
    await monitorApi.capabilities("antigravity", "mcp");
    await monitorApi.summary("deepseek-harness");
    expect(fetchMock.mock.calls.map(([url]) => url)).toEqual([
      "http://127.0.0.1:44002/api/studio/v1/usage/agents/antigravity/capabilities?kind=mcp",
      "http://127.0.0.1:44002/api/studio/v1/usage/agents/deepseek-harness/summary",
    ]);
  });
});
