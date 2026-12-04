import { act, createElement } from "react";
import { createRoot, type Root } from "react-dom/client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { DesktopApiError } from "../../../../src/frontend/src/api/httpClient";
import { studioApi } from "../../../../src/frontend/src/api/studioApi";
import { studioQueries } from "../../../../src/frontend/src/api/studioQueries";
import { studioPlans } from "../../../../src/frontend/src/api/studioPlans";
import type { ExecutionPlan } from "../../../../src/frontend/src/types/studioPlans";
import { RoomComposer } from "../../../../src/frontend/src/features/studio/RoomComposer";
import { MessageCard } from "../../../../src/frontend/src/features/studio/MessageCard";
import { useStudioWorkspace } from "../../../../src/frontend/src/state/studioWorkspace";
import { roomAgent, roomMessage } from "../../fixtures/studioFixtures";

const roomID = "composer-test";
const room = {
  id: roomID,
  active_session_id: roomID,
  project_id: "project",
  title: "Room",
  host_agent_id: "host",
  always_use_host: false,
  max_handoff_hops: 2,
  next_seq: 1,
  created_at: "",
  updated_at: "",
};
let root: Root;
let client: QueryClient;
let input: HTMLDivElement;
const enter = (options: KeyboardEventInit = {}) =>
  input.dispatchEvent(
    new KeyboardEvent("keydown", {
      key: "Enter",
      bubbles: true,
      cancelable: true,
      ...options,
    }),
  );
async function type(value: string) {
  await act(async () => {
    input.textContent = value;
    const selection = window.getSelection()!;
    selection.collapse(input.firstChild ?? input, value.length);
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
}
beforeEach(async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      disconnect() {}
    },
  );
  vi.useFakeTimers();
  useStudioWorkspace.getState().setDraft(roomID, "");
  client = new QueryClient();
  const container = document.createElement("div");
  document.body.append(container);
  root = createRoot(container);
  await act(async () =>
    root.render(
      createElement(
        QueryClientProvider,
        { client },
        createElement(RoomComposer, {
          room,
          agents: [
            { ...roomAgent(), turn_status: "running" },
            roomAgent("antigravity"),
          ],
        }),
      ),
    ),
  );
  input = document.querySelector('[role="textbox"]')!;
});
afterEach(async () => {
  await act(async () => root.unmount());
  client.clear();
  vi.restoreAllMocks();
  document.body.replaceChildren();
  vi.useRealTimers();
});
describe("live room composer", () => {
  it("sends once while another member runs and refreshes only this room and its project list", async () => {
    const invalidate = vi.spyOn(client, "invalidateQueries");
    const send = vi
      .spyOn(studioPlans, "draft")
      .mockResolvedValue({} as ExecutionPlan);
    await type("@Co");
    await act(async () => {
      expect(enter({ isComposing: true })).toBe(true);
      enter();
    });
    expect(input.querySelector('[contenteditable="false"]')?.textContent).toBe(
      "@Codex",
    );
    expect(
      document.querySelector<HTMLButtonElement>("button[type=submit]")
        ?.disabled,
    ).toBe(true);
    await act(async () => {
      input.append("继续");
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await act(async () => {
      enter();
      enter();
      await vi.advanceTimersByTimeAsync(5);
    });
    expect(invalidate.mock.calls.map(([filter]) => filter?.queryKey)).toEqual([
      ["studio", "plans", roomID],
      ["studio", "messages", roomID],
      ["studio", "rooms", room.project_id],
    ]);
    expect(send).toHaveBeenCalledTimes(1);
    expect(send.mock.calls[0][0]).toMatchObject({
      room_id: roomID,
      session_id: roomID,
      encoded_text: "@{agent-codex:Codex} 继续",
      mentions: [
        {
          agent_id: "agent-codex",
          display_name: "Codex",
          start: 0,
          end: 20,
          in_leading_prefix: true,
        },
      ],
    });
    expect(input.textContent).toBe("");
  });
  it("keeps failed text and reuses its submission ID until receipt, then permits an intentional repeat", async () => {
    const send = vi
      .spyOn(studioPlans, "draft")
      .mockRejectedValueOnce(new Error("连接中断"))
      .mockResolvedValue({} as ExecutionPlan);
    await type("@Codex 保留草稿");
    await act(async () => {
      enter();
      await vi.advanceTimersByTimeAsync(5);
    });
    expect(document.querySelector('[role="alert"]')?.textContent).toContain(
      "连接中断",
    );
    expect(input.textContent).toBe("@Codex 保留草稿");
    await act(async () => {
      enter();
      await vi.advanceTimersByTimeAsync(5);
    });
    await type("@Codex 保留草稿");
    await act(async () => {
      enter();
      await vi.advanceTimersByTimeAsync(5);
    });
    const ids = send.mock.calls.map(([body]) => body.client_submission_id);
    expect(ids).toHaveLength(3);
    expect(ids[1]).toBe(ids[0]);
    expect(ids[2]).not.toBe(ids[1]);
  });
  it("shows the host selected by Studio while the matching submission is pending", async () => {
    let complete!: (plan: ExecutionPlan) => void;
    const send = vi.spyOn(studioPlans, "draft").mockImplementation(
      () =>
        new Promise((resolve) => {
          complete = resolve;
        }),
    );
    await type("请安排这项工作");
    await act(async () => {
      enter();
      await vi.advanceTimersByTimeAsync(5);
    });
    const id = send.mock.calls[0][0].client_submission_id;
    await act(async () => {
      client.setQueryData(
        studioQueries.planning(roomID, "another-submission").queryKey,
        "agent-codex",
      );
      await vi.advanceTimersByTimeAsync(5);
    });
    expect(document.body.textContent).not.toContain("Codex 正在拟定分工");
    await act(async () => {
      client.setQueryData(
        studioQueries.planning(roomID, id).queryKey,
        "agent-codex",
      );
      await vi.advanceTimersByTimeAsync(5);
    });
    expect(document.body.textContent).toContain("Codex 正在拟定分工");
    await act(async () => {
      complete({} as ExecutionPlan);
      await vi.advanceTimersByTimeAsync(5);
    });
    expect(document.body.textContent).not.toContain("正在拟定分工");
    expect(input.textContent).toBe("");
  });
  it("resolves a host prompt in place for just this submission", async () => {
    vi.spyOn(studioApi, "catalog").mockResolvedValue({
      adapter_dirs: [],
      diagnostics: [],
      agents: [
        {
          agent_type: "antigravity",
          display_name: "Antigravity",
          source: "builtin",
          plugin_path: "",
          plugin_version: "builtin",
          protocol: "builtin",
          native_tui: false,
          hub_available: false,
          available: true,
          capabilities: {
            studio_chat: true,
            read_only: true,
            native_tui: false,
            hub_task: false,
            project_register: false,
            list_models: false,
          },
          executable: "/fixture/agy",
          version: "1.0",
          install_hint: "",
          native_storage_hint: "",
          visibility_boundary: "",
          desktop_app_available: false,
          diagnostic: "",
        },
      ],
    });
    const send = vi
      .spyOn(studioPlans, "draft")
      .mockRejectedValueOnce(
        new DesktopApiError(
          "这次请谁安排？Codex 当前不可用",
          10012,
          409,
          "",
          "studio",
        ),
      )
      .mockResolvedValue({} as ExecutionPlan);
    await type("帮我看看这个项目还缺什么");
    await act(async () => {
      enter();
      await vi.advanceTimersByTimeAsync(5);
    });
    expect(input.textContent).toBe("帮我看看这个项目还缺什么");
    await act(async () => {
      await vi.advanceTimersByTimeAsync(5);
    });
    const choice = document.querySelector<HTMLElement>(
      '[aria-label="选择本次主持人"]',
    )!;
    expect(choice.textContent).toContain("Codex 当前不可用");
    expect(
      [...choice.querySelectorAll("button")].some(
        (button) => button.textContent === "Codex",
      ),
    ).toBe(false);
    const host = [...choice.querySelectorAll("button")].find(
      (button) => button.textContent === "Antigravity",
    )!;
    await act(async () => {
      host.click();
      await vi.advanceTimersByTimeAsync(5);
    });
    expect(send.mock.calls[1][0]).toMatchObject({
      temporary_host_agent_id: "agent-antigravity",
      client_submission_id: send.mock.calls[0][0].client_submission_id,
      encoded_text: "帮我看看这个项目还缺什么",
    });
    expect(input.textContent).toBe("");
    await type("第二条指令");
    await act(async () => {
      enter();
      await vi.advanceTimersByTimeAsync(5);
    });
    expect(send.mock.calls[2][0].temporary_host_agent_id).toBeUndefined();
  });
  it("returns to editing without sending or losing the draft when a host prompt is cancelled", async () => {
    const send = vi
      .spyOn(studioPlans, "draft")
      .mockRejectedValueOnce(
        new DesktopApiError("请选择", 10012, 409, "", "studio"),
      );
    await type("整理项目能力");
    await act(async () => {
      enter();
      await vi.advanceTimersByTimeAsync(5);
    });
    await act(async () => {
      [...document.querySelectorAll("button")]
        .find((button) => button.textContent === "返回编辑")!
        .click();
    });
    expect(send).toHaveBeenCalledTimes(1);
    expect(document.querySelector('[aria-label="选择本次主持人"]')).toBeNull();
    expect(input.textContent).toBe("整理项目能力");
  });
  it("retries a historical broadcast only for its failed member, retaining literal mentions", async () => {
    const send = vi
      .spyOn(studioPlans, "draft")
      .mockResolvedValue({} as ExecutionPlan);
    const agent = roomAgent("antigravity");
    const body = "@全部 请说明 @Codex 的反馈，并保留邮箱 dev@example.com。";
    await act(async () =>
      root.render(
        createElement(
          QueryClientProvider,
          { client },
          createElement(MessageCard, {
            message: {
              ...roomMessage(),
              sender_agent_id: agent.id,
              status: "failed",
            },
            retryRoom: room,
            original: {
              ...roomMessage(),
              sender_kind: "user",
              content_markdown: body,
            },
            agents: [roomAgent(), agent],
          }),
        ),
      ),
    );
    const retry = [...document.querySelectorAll("button")].find((b) =>
      b.textContent.includes("将原指令重发给 Antigravity"),
    )!;
    expect(retry.closest("details")).toBeNull();
    await act(async () => {
      retry.click();
      await vi.advanceTimersByTimeAsync(5);
    });
    expect(send).toHaveBeenCalledTimes(1);
    expect(send.mock.calls[0][0]).toMatchObject({
      encoded_text: "@{agent-antigravity:Antigravity} " + body,
      mentions: [expect.objectContaining({ agent_id: agent.id })],
    });
  });
});
