import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { expect, it, vi } from "vitest";
import { ContextDrawer } from "../../../../src/frontend/src/features/studio/ContextDrawer";
import { studioApi } from "../../../../src/frontend/src/api/studioApi";
import { roomAgent } from "../../fixtures/studioFixtures";
it("closes a native-session confirmation when its agent disappears instead of applying it to a fallback agent", async () => {
  vi.useFakeTimers();
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.spyOn(studioApi, "consensus").mockResolvedValue({ items: [] });
  const rollover = vi.spyOn(studioApi, "rolloverAgent").mockResolvedValue({});
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  const container = document.createElement("div");
  document.body.append(container);
  const root = createRoot(container);
  const a = roomAgent();
  const b = roomAgent("antigravity");
  const render = (agents: (typeof a)[]) =>
    root.render(
      createElement(
        QueryClientProvider,
        { client },
        createElement(ContextDrawer, {
          projectID: "project-1",
          roomID: "room-1",
          agents,
          selectedID: a.id,
          onSelect: () => {},
        }),
      ),
    );
  try {
    await act(async () => {
      render([a, b]);
      await vi.advanceTimersByTimeAsync(1);
    });
    const open = [...container.querySelectorAll("button")].find(
      (button) => button.textContent?.trim() === "开启新会话",
    )!;
    expect(container.querySelector(".session-id")?.textContent).toBe(
      a.provider_session_id,
    );
    await act(async () => {
      open.click();
      await vi.advanceTimersByTimeAsync(20);
    });
    expect(document.querySelector(".confirm-dialog")).not.toBeNull();
    await act(async () => {
      render([b]);
      await vi.advanceTimersByTimeAsync(300);
    });
    expect(document.querySelector(".confirm-dialog")).toBeNull();
    expect(container.querySelector(".session-id")?.textContent).toBe(
      b.provider_session_id,
    );
    expect(rollover).not.toHaveBeenCalled();
  } finally {
    await act(async () => root.unmount());
    client.clear();
    container.remove();
    vi.useRealTimers();
  }
});
