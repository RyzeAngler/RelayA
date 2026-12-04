import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { expect, it, vi } from "vitest";
import { AgentModelControls } from "../../../../src/frontend/src/features/studio/AgentModelControls";
import { studioQueries } from "../../../../src/frontend/src/api/studioQueries";

it.each([false, true])(
  "presents catalog diagnostics only for a failed model probe (probeFailed=%s)",
  (probeFailed) => {
    const client = new QueryClient();
    const diagnostic = probeFailed ? "读取本机目录失败" : "提供方模型说明";
    client.setQueryData(studioQueries.models("test-cli").queryKey, {
      default_model: "",
      models: [
        {
          id: "local-model",
          display_name: "Local Model",
          reasoning_efforts: [],
          supports_fast_mode: false,
        },
      ],
      reasoning_efforts: [],
      custom_allowed: true,
      supports_fast_mode: false,
      diagnostic,
      probe_failed: probeFailed,
    });
    const container = document.createElement("div");
    container.innerHTML = renderToStaticMarkup(
      createElement(
        QueryClientProvider,
        { client },
        createElement(AgentModelControls, {
          provider: "test-cli",
          value: { model_name: "" },
          change: vi.fn(),
        }),
      ),
    );
    expect(container.querySelector("select option")?.textContent).toBe("默认");
    expect(
      container.querySelector('option[value="local-model"]')?.textContent,
    ).toBe("Local Model");
    const alert = container.querySelector('[role="alert"]');
    if (probeFailed) {
      expect(alert?.textContent).toContain(diagnostic);
      expect(alert?.querySelector("button")?.textContent).toBe("重试");
    } else {
      expect(alert).toBeNull();
      expect(container.textContent).not.toContain(diagnostic);
    }
    client.clear();
  },
);
