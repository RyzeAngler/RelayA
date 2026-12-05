import { act, createElement } from "react";
import { createRoot, type Root } from "react-dom/client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { DesktopApiError } from "../../../../src/frontend/src/api/httpClient";
import { studioApi } from "../../../../src/frontend/src/api/studioApi";
import { studioRuns } from "../../../../src/frontend/src/api/studioRuns";
import type { Run } from "../../../../src/frontend/src/types/studioRuns";
import { RoomComposer } from "../../../../src/frontend/src/features/studio/RoomComposer";
import { useStudioWorkspace } from "../../../../src/frontend/src/state/studioWorkspace";
import { roomAgent } from "../../fixtures/studioFixtures";

const roomID = "composer-test";
const room = {
  id: roomID,
  active_session_id: roomID,
  project_id: "project",
  title: "Room",
  host_agent_id: "host",
  always_use_host: false,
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
    const send = vi.spyOn(studioRuns, "create").mockResolvedValue({} as Run);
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
      ["studio", "runs", roomID],
      ["studio", "messages", roomID],
      ["studio", "rooms", room.project_id],
    ]);
    expect(send).toHaveBeenCalledTimes(1);
    expect(send.mock.calls[0][0]).toMatchObject({
      room_id: roomID,
      session_id: roomID,
      delivery_mode: "chat",
      content_markdown: "@{agent-codex:Codex} 继续",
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
      .spyOn(studioRuns, "create")
      .mockRejectedValueOnce(new Error("连接中断"))
      .mockResolvedValue({} as Run);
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
      .spyOn(studioRuns, "create")
      .mockRejectedValueOnce(
        new DesktopApiError(
          "这次请谁安排？Codex 当前不可用",
          10012,
          409,
          "",
          "studio",
        ),
      )
      .mockResolvedValue({} as Run);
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
      content_markdown: "帮我看看这个项目还缺什么",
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
      .spyOn(studioRuns, "create")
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
  it("attaches a local file via the desktop bridge without a delivery mode selector", async () => {
    expect(document.querySelector('[aria-label="交付方式"]')).toBeNull();
    const selectFile = vi.fn().mockResolvedValue("/work/RelayA/spec.md");
    const win = window as typeof window & {
      suxuanDesktop?: {
        packaged: boolean;
        notify: () => Promise<boolean>;
        selectFile: typeof selectFile;
      };
    };
    const previousBridge = win.suxuanDesktop;
    win.suxuanDesktop = {
      packaged: false,
      notify: vi.fn().mockResolvedValue(true),
      selectFile,
    };
    const send = vi.spyOn(studioRuns, "create").mockResolvedValue({} as Run);
    try {
      const attachBtn = document.querySelector<HTMLButtonElement>(
        '[aria-label="添加附件"]',
      )!;
      await act(async () => {
        attachBtn.click();
        await vi.advanceTimersByTimeAsync(5);
      });
      expect(selectFile).toHaveBeenCalledTimes(1);
      expect(document.querySelector(".attach-chip-name")?.textContent).toBe(
        "spec.md",
      );
      await type("@Codex 审查附件");
      await act(async () => {
        enter();
        await vi.advanceTimersByTimeAsync(5);
      });
      expect(send).toHaveBeenCalledTimes(1);
      expect(send.mock.calls[0][0].content_markdown).toContain(
        "/work/RelayA/spec.md",
      );
      expect(document.querySelector(".attach-chip")).toBeNull();
    } finally {
      win.suxuanDesktop = previousBridge;
    }
  });
});
