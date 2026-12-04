import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { expect, it, vi } from "vitest";
import { SettingsPage } from "../../../src/frontend/src/features/settings/SettingsPage";
import { initialServicesState } from "../../../src/frontend/src/api/serviceClients";
import { queries } from "../../../src/frontend/src/api/queries";
import { fixtures } from "../fixtures/fixtures";

it("shows host-reported database paths independently of saved Hub directories and notification preferences", async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal("matchMedia", () => ({
    matches: false,
    addEventListener() {},
    removeEventListener() {},
  }));
  const client = new QueryClient({
    defaultOptions: { queries: { staleTime: Infinity } },
  });
  const settings = fixtures().settings;
  client.setQueryData(queries.settings().queryKey, settings);
  const state = initialServicesState();
  state.studio.databasePath = "/custom-user-data/data/studio.db";
  const services = { state, managed: false, restart: vi.fn() };
  const host = document.createElement("div");
  const root = createRoot(host);
  try {
    await act(async () =>
      root.render(
        createElement(
          QueryClientProvider,
          { client },
          createElement(SettingsPage, { services, openConnection: false }),
        ),
      ),
    );
    const paths = host.querySelector(
      '[aria-label="数据库文件位置"]',
    )!.textContent;
    expect(paths).toContain(state.studio.databasePath);
    expect(paths).toContain("服务未提供数据库路径");
    expect(paths).not.toContain(settings.storage.data_directory);
    expect(host.querySelector<HTMLInputElement>("#setFileDir")?.value).toBe(
      settings.storage.file_directory,
    );
    const appearance = [...host.querySelectorAll("button")].find(
      (button) => button.textContent === "外观与通知",
    )!;
    await act(async () => appearance.click());
    expect(host.textContent).toContain("任务通知偏好仅保存在本机");
    expect(host.querySelectorAll("input[type=checkbox]")).toHaveLength(2);
  } finally {
    await act(async () => root.unmount());
    client.clear();
  }
});
