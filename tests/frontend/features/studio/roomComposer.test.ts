import { act, createElement } from "react";
import { createRoot, type Root } from "react-dom/client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { studioApi } from "../../../../src/frontend/src/api/studioApi";
import { RoomComposer } from "../../../../src/frontend/src/features/studio/RoomComposer";
import { MessageCard } from "../../../../src/frontend/src/features/studio/MessageCard";
import { useStudioWorkspace } from "../../../../src/frontend/src/state/studioWorkspace";
import { roomAgent, roomMessage } from "../../fixtures/studioFixtures";

const roomID = "composer-test";
let root: Root;
let client: QueryClient;
let input: HTMLTextAreaElement;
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
    Object.getOwnPropertyDescriptor(
      HTMLTextAreaElement.prototype,
      "value",
    )!.set!.call(input, value);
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
          roomID,
          agents: [
            { ...roomAgent(), turn_status: "running" },
            roomAgent("antigravity"),
          ],
        }),
      ),
    ),
  );
  input = document.querySelector("textarea")!;
});
afterEach(async () => {
  await act(async () => root.unmount());
  client.clear();
  document.body.replaceChildren();
  vi.useRealTimers();
});
describe("live room composer", () => {
  it("uses the displayed mention target during a running turn and sends once on Enter", async () => {
    const send = vi.spyOn(studioApi, "sendMessage").mockResolvedValue({});
    await type("@codex继续");
    const button = document.querySelector<HTMLButtonElement>(
      'button[aria-label="发送协作消息给Codex"]',
    )!;
    expect(button.disabled).toBe(false);
    expect(input.value).toBe("@codex继续");
    expect(document.querySelector('[aria-label="接收智能体"]')).toBeNull();
    expect(document.querySelector('[role="option"]')).toBeNull();
    expect(document.body.textContent).toContain("停止全部任务");
    await act(async () => {
      enter();
      enter();
      await vi.advanceTimersByTimeAsync(5);
    });
    expect(send).toHaveBeenCalledTimes(1);
    expect(send).toHaveBeenCalledWith(
      roomID,
      expect.objectContaining({
        content_markdown: "继续",
        agent_ids: ["agent-codex"],
        mention_all: false,
        client_submission_id: expect.any(String),
      }),
    );
    expect(input.value).toBe("");
  });
  it("leaves IME confirmation and Shift+Enter alone, and completes a mention before sending", async () => {
    const send = vi.spyOn(studioApi, "sendMessage").mockResolvedValue({});
    await type("@Co");
    await act(async () => {
      expect(enter({ isComposing: true })).toBe(true);
      expect(enter({ shiftKey: true })).toBe(true);
      enter();
    });
    expect(input.value).toBe("@Codex ");
    expect(
      document
        .querySelector('button[aria-label="发送协作消息给Codex"]')
        ?.hasAttribute("disabled"),
    ).toBe(true);
    await type(input.value + "请复核 @Antigravity 的意见");
    expect(send).not.toHaveBeenCalled();
    await act(async () => {
      enter({ metaKey: true });
      await vi.advanceTimersByTimeAsync(5);
    });
    expect(send).toHaveBeenCalledTimes(1);
    expect(send.mock.calls[0][1]).toMatchObject({
      content_markdown: "请复核 @Antigravity 的意见",
      agent_ids: ["agent-codex"],
    });
  });
  it("updates recipients when addresses are edited or removed and keeps multiline content verbatim", async () => {
    const send = vi.spyOn(studioApi, "sendMessage").mockResolvedValue({});
    await type("@Codex @An");
    await act(async () =>
      document.querySelector<HTMLButtonElement>('[role="option"]')!.click(),
    );
    expect(input.value).toBe("@Codex @Antigravity ");
    const body = "第一行\n    说明 @Codex 的反馈。";
    await type("@Antigravity" + body);
    await act(async () => {
      enter();
      await vi.advanceTimersByTimeAsync(5);
    });
    expect(send.mock.calls[0][1]).toMatchObject({
      content_markdown: body,
      agent_ids: ["agent-antigravity"],
      mention_all: false,
    });
    await type(body);
    await act(async () => {
      enter();
      await vi.advanceTimersByTimeAsync(5);
    });
    expect(send.mock.calls[1][1]).toMatchObject({
      content_markdown: body,
      agent_ids: [],
      mention_all: true,
    });
  });
  it("keeps failed text and reuses its submission ID until receipt, then permits an intentional repeat", async () => {
    const send = vi
      .spyOn(studioApi, "sendMessage")
      .mockRejectedValueOnce(new Error("连接中断"))
      .mockResolvedValue({});
    await type("@Codex 保留草稿");
    await act(async () => {
      enter();
      await vi.advanceTimersByTimeAsync(5);
    });
    expect(document.querySelector('[role="alert"]')?.textContent).toContain(
      "连接中断",
    );
    expect(input.value).toBe("@Codex 保留草稿");
    await act(async () => {
      enter();
      await vi.advanceTimersByTimeAsync(5);
    });
    await type("@Codex 保留草稿");
    await act(async () => {
      enter();
      await vi.advanceTimersByTimeAsync(5);
    });
    const ids = send.mock.calls.map(([, body]) => body.client_submission_id);
    expect(ids).toHaveLength(3);
    expect(ids[1]).toBe(ids[0]);
    expect(ids[2]).not.toBe(ids[1]);
  });
  it("retries a historical broadcast only for its failed member, retaining literal mentions", async () => {
    const send = vi.spyOn(studioApi, "sendMessage").mockResolvedValue({});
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
            original: {
              ...roomMessage(),
              sender_kind: "user",
              content_markdown: body,
            },
            agents: [roomAgent(), agent],
            onDiff: () => {},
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
    expect(send.mock.calls[0][1]).toMatchObject({
      content_markdown: body,
      agent_ids: [agent.id],
      mention_all: false,
    });
  });
});
