import { act, createElement } from "react";
import { createRoot, type Root } from "react-dom/client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, describe, expect, it, vi } from "vitest";
import { studioApi } from "../../../../src/frontend/src/api/studioApi";
import { AgentPresenceBar } from "../../../../src/frontend/src/features/studio/AgentPresenceBar";
import { AgentContext } from "../../../../src/frontend/src/features/studio/AgentContext";
import { roomAgent } from "../../fixtures/studioFixtures";
let root: Root | undefined;
let client: QueryClient | undefined;
afterEach(async () => {
  if (root) await act(async () => root?.unmount());
  root = undefined;
  client?.clear();
  client = undefined;
  document.body.replaceChildren();
  vi.useRealTimers();
});
describe("stop-generation feedback", () => {
  it.each(["room", "individual"] as const)(
    "keeps the native session and exposes a retry after a %s cancellation failure",
    async (kind) => {
      vi.useFakeTimers();
      vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
      const cancel = vi
        .spyOn(studioApi, "cancelRoom")
        .mockRejectedValue(new Error("取消请求失败"));
      const stop = vi
        .spyOn(studioApi, "stopAgent")
        .mockRejectedValue(new Error("停止请求失败"));
      const agent = { ...roomAgent(), turn_status: "running" as const };
      client = new QueryClient({
        defaultOptions: {
          queries: { retry: false },
          mutations: { retry: false },
        },
      });
      const container = document.createElement("div");
      document.body.append(container);
      root = createRoot(container);
      const element =
        kind === "room"
          ? createElement(AgentPresenceBar, {
              roomID: "room-1",
              agents: [agent],
              selectedID: agent.id,
              onSelect: () => {},
            })
          : createElement(AgentContext, {
              roomID: "room-1",
              agents: [agent],
              selectedID: agent.id,
              onSelect: () => {},
            });
      await act(async () =>
        root!.render(
          createElement(QueryClientProvider, { client: client! }, element),
        ),
      );
      const button = [...container.querySelectorAll("button")].find(
        (node) => node.textContent?.trim() === "停止生成",
      )!;
      await act(async () => {
        button.click();
        await vi.advanceTimersByTimeAsync(1);
      });
      const error = container.querySelector('[role="alert"]');
      expect(error?.textContent).toContain(
        kind === "room" ? "取消请求失败" : "停止请求失败",
      );
      expect(
        [...container.querySelectorAll("button")].some(
          (node) => node.textContent?.trim() === "停止生成",
        ),
      ).toBe(true);
      if (kind === "individual")
        expect(container.querySelector(".session-id")?.textContent).toBe(
          agent.provider_session_id,
        );
      const retry = [...error!.querySelectorAll("button")].find(
        (node) => node.textContent?.trim() === "重试",
      )!;
      await act(async () => {
        retry.click();
        await vi.advanceTimersByTimeAsync(1);
      });
      expect(kind === "room" ? cancel : stop).toHaveBeenCalledTimes(2);
      if (kind === "room") expect(cancel).toHaveBeenCalledWith("room-1");
      else expect(stop).toHaveBeenCalledWith("room-1", agent.id);
    },
  );
});
