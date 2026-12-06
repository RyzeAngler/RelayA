import { act, createElement, type ReactElement } from "react";
import { createRoot, type Root } from "react-dom/client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { MessageCard } from "../../../../src/frontend/src/features/studio/MessageCard";
import { SharedMemory } from "../../../../src/frontend/src/features/studio/SharedMemory";
import { studioRuns } from "../../../../src/frontend/src/api/studioRuns";
import {
  studioMemory,
  memoryKey,
} from "../../../../src/frontend/src/api/studioMemory";
import { DesktopApiError } from "../../../../src/frontend/src/api/httpClient";
import type { Turn } from "../../../../src/frontend/src/types/studioRuns";
import { roomAgent, roomMessage } from "../../fixtures/studioFixtures";

const room = {
  id: "room-1",
  project_id: "project",
  next_seq: 1,
  active_session_id: "session",
  title: "",
  host_agent_id: "",
  always_use_host: false,
  created_at: "",
  updated_at: "",
};
const entry = {
  id: "entry-id",
  version: 1,
  agent: "Codex",
  timestamp: "2026-12-04T04:00:00Z",
  content: "原摘录",
};
const file = "docs/.suxuan/session/codex/项目 概览.md";
const turn: Turn = {
  id: "turn",
  run_id: "run",
  agent_id: "agent-codex",
  message_id: "message-1",
  task: "",
  title: "",
  status: "completed",
};

let root: Root;
let client: QueryClient;
beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.useFakeTimers();
  const node = document.createElement("div");
  document.body.append(node);
  root = createRoot(node);
  client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  });
});
afterEach(async () => {
  await act(async () => root.unmount());
  client.clear();
  document.body.replaceChildren();
  vi.useRealTimers();
});

async function render(element: ReactElement) {
  await act(async () =>
    root.render(createElement(QueryClientProvider, { client }, element)),
  );
}
function button(label: string) {
  const found = [...document.querySelectorAll("button")].find(
    (b) => b.textContent === label,
  );
  if (!found) throw new Error("Missing button " + label);
  return found;
}
async function click(label: string) {
  await act(async () => {
    button(label).click();
    await vi.advanceTimersByTimeAsync(10);
  });
}
async function typeEdit(value: string) {
  const textarea = document.querySelector<HTMLTextAreaElement>("li textarea")!;
  await act(async () => {
    Object.getOwnPropertyDescriptor(
      HTMLTextAreaElement.prototype,
      "value",
    )!.set!.call(textarea, value);
    textarea.dispatchEvent(new Event("input", { bubbles: true }));
  });
}

it("opens a reported historical file for an expired reply and shows its current-version source", async () => {
  const read = vi
    .spyOn(studioRuns, "artifact")
    .mockResolvedValue({ content: "# 历史文件" });
  await render(
    createElement(MessageCard, {
      turn: {
        ...turn,
        reported_files: [
          { path: file },
          { path: "lost.md", error: "登记失败" },
        ],
      },
      agents: [roomAgent()],
      message: {
        ...roomMessage(),
        content_markdown: "",
        body_unavailable: true,
      },
    }),
  );
  expect(read).not.toHaveBeenCalled();
  expect(document.querySelector('[data-artifact-path="lost.md"]')).toBeNull();
  expect(document.body.textContent).toContain("lost.md · 登记失败");
  await click("预览当前文件 · 项目 概览.md");
  expect(read).toHaveBeenCalledWith(
    room.id,
    turn.run_id,
    turn.id,
    file,
    expect.any(AbortSignal),
  );
  expect(document.querySelector(".artifact-source")?.textContent).toContain(
    "磁盘上的当前版本",
  );
  expect(document.querySelector(".studio-artifact-body h1")?.textContent).toBe(
    "历史文件",
  );
  await click("关闭");
  read.mockRejectedValueOnce(
    new DesktopApiError(
      "studio resource not found",
      10006,
      404,
      undefined,
      "studio",
    ),
  );
  await click("预览当前文件 · 项目 概览.md");
  expect(read).toHaveBeenCalledTimes(2);
  expect(
    document.querySelector(".studio-artifact-body [role=alert]")?.textContent,
  ).toContain("当前会话中找不到这个文件");
  expect(document.querySelector(".studio-artifact-body h1")).toBeNull();
});

it("opens only server-listed local Markdown links and prioritizes the registered receipt", async () => {
  const read = vi
    .spyOn(studioRuns, "artifact")
    .mockRejectedValue(new Error("交付文件已变化"));
  await render(
    createElement(MessageCard, {
      turn: {
        ...turn,
        deliveries: [{ path: file, sha256: "receipt", bytes: 2 }],
        reported_files: [{ path: file }],
      },
      agents: [roomAgent()],
      message: {
        ...roomMessage(),
        content_markdown: `[阅读报告](${encodeURI(file)}) [其他文件](docs/secret.md)\n\n文件：\`${file}\`\n\n${file}`,
      },
    }),
  );
  expect(document.querySelectorAll(".message-file-link")).toHaveLength(3);
  expect(
    document.querySelector(".message-content code button")?.textContent,
  ).toBe(file);
  expect(
    [...document.querySelectorAll(".message-file-link")].every(
      (item) => item.getAttribute("title") === file,
    ),
  ).toBe(true);
  expect(document.querySelectorAll("[data-artifact-path]")).toHaveLength(1);
  await click("阅读报告");
  expect(read).toHaveBeenCalledTimes(1);
  expect(document.querySelector(".artifact-source")?.textContent).toContain(
    "交付时登记",
  );
  expect(
    document.querySelector(".studio-artifact-body [role=alert]")?.textContent,
  ).toContain("交付文件已变化");
  expect(
    document.querySelector(".studio-artifact-body .message-content"),
  ).toBeNull();
});

it("preserves a conflicting edit draft, refreshes the original and retries the new version", async () => {
  client.setQueryData(memoryKey(room), { entries: [entry] });
  const remote = {
    ...entry,
    version: 2,
    agent: "user",
    content: "其他人的更改",
  };
  const edited = { ...remote, version: 3, content: "我的草稿" };
  vi.spyOn(studioMemory, "list")
    .mockResolvedValueOnce({ entries: [remote] })
    .mockResolvedValue({ entries: [edited] });
  const edit = vi
    .spyOn(studioMemory, "edit")
    .mockRejectedValueOnce(
      new DesktopApiError("版本冲突", 10007, 409, undefined, "studio"),
    )
    .mockResolvedValue({
      id: entry.id,
      version: 3,
      digest: "digest",
      status: "edited",
    });
  await render(createElement(SharedMemory, { room }));
  await click("编辑");
  await typeEdit(edited.content);
  await click("保存");
  expect(
    document.querySelector<HTMLTextAreaElement>("li textarea")?.value,
  ).toBe(edited.content);
  expect(document.querySelector("li p")?.textContent).toBe(entry.content);
  expect(button("保存").disabled).toBe(true);
  await click("刷新条目");
  expect(document.querySelector("li p")?.textContent).toBe(remote.content);
  expect(
    document.querySelector<HTMLTextAreaElement>("li textarea")?.value,
  ).toBe(edited.content);
  await click("保存");
  expect(
    edit.mock.calls.map(([, id, request]) => [
      id,
      request.expected_version,
      request.content,
    ]),
  ).toEqual([
    [entry.id, 1, edited.content],
    [entry.id, 2, edited.content],
  ]);
  expect(edit.mock.calls[0][2].request_id).not.toBe(
    edit.mock.calls[1][2].request_id,
  );
  expect(document.querySelector("li small")?.textContent).toContain(
    "我 · 已编辑",
  );
  expect(document.querySelector("li time")?.getAttribute("datetime")).toBe(
    entry.timestamp,
  );
  expect(document.querySelector("li p")?.textContent).toBe(edited.content);
});

it("confirms removal and reuses its operation ID after a failed network response", async () => {
  client.setQueryData(memoryKey(room), { entries: [entry] });
  vi.spyOn(studioMemory, "list").mockResolvedValue({ entries: [] });
  const remove = vi
    .spyOn(studioMemory, "remove")
    .mockRejectedValueOnce(new Error("网络中断"))
    .mockResolvedValue({
      id: entry.id,
      version: 2,
      digest: "digest",
      status: "deleted",
    });
  await render(createElement(SharedMemory, { room }));
  await click("编辑");
  await typeEdit("不保存");
  await click("取消");
  expect(document.querySelector("li p")?.textContent).toBe(entry.content);
  await click("删除");
  await click("取消");
  expect(remove).not.toHaveBeenCalled();
  await click("删除");
  await click("确认删除");
  expect(document.querySelector("li [role=alert]")?.textContent).toContain(
    "网络中断",
  );
  expect(document.querySelector("li p")?.textContent).toBe(entry.content);
  await click("确认删除");
  expect(remove.mock.calls[0]).toEqual(remove.mock.calls[1]);
  expect(remove).toHaveBeenCalledWith(room, entry.id, {
    request_id: expect.any(String),
    expected_version: 1,
  });
  expect(document.body.textContent).toContain("此会话尚无共享记忆");
  expect(document.body.textContent).not.toContain(entry.content);
});
