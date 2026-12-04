import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { AgentsPage } from "../../../../src/frontend/src/features/agents/AgentsPage";
import { studioApi } from "../../../../src/frontend/src/api/studioApi";
import { desktopApi } from "../../../../src/frontend/src/api/desktopApi";

afterEach(() => vi.restoreAllMocks());

describe("rescan CLI installations", () => {
  it.each([false, true])(
    "refreshes Studio independently with hubReady=%s",
    async (hubReady) => {
      vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
      const container = document.createElement("div");
      const root = createRoot(container);
      const client = new QueryClient({
        defaultOptions: { queries: { retry: false } },
      });
      const catalog = { agents: [], adapter_dirs: [], diagnostics: [] };
      client.setQueryData(["studio", "catalog"], catalog);
      vi.spyOn(studioApi, "catalog").mockResolvedValue(catalog);
      const scan = vi
        .spyOn(studioApi, "refreshCatalog")
        .mockResolvedValue(catalog);
      const cross = vi
        .spyOn(desktopApi, "detectAgents")
        .mockRejectedValue(new Error("Hub 探测超时"));
      const invalidate = vi.spyOn(client, "invalidateQueries");
      try {
        await act(async () =>
          root.render(
            createElement(
              QueryClientProvider,
              { client },
              createElement(AgentsPage, { hubReady }),
            ),
          ),
        );
        await act(async () => {
          container
            .querySelector<HTMLButtonElement>("[aria-label=重新扫描本机]")!
            .click();
        });
        expect(scan).toHaveBeenCalledTimes(1);
        expect(cross).toHaveBeenCalledTimes(hubReady ? 1 : 0);
        if (hubReady) {
          await act(async () => {
            await new Promise((resolve) => setTimeout(resolve, 15));
          });
          expect(container.textContent).toContain("跨机执行者扫描失败");
          expect(container.textContent).not.toContain("本机工作台扫描失败");
          for (const key of ["agents", "task", "tasks"])
            expect(invalidate).toHaveBeenCalledWith({ queryKey: [key] });
          await act(async () => {
            container
              .querySelector<HTMLButtonElement>("[role=alert] button")!
              .click();
          });
          expect(scan).toHaveBeenCalledTimes(1);
          expect(cross).toHaveBeenCalledTimes(2);
        }
      } finally {
        await act(async () => root.unmount());
        client.clear();
        vi.unstubAllGlobals();
      }
    },
  );
});
