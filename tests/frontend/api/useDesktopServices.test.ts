import { createElement, act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, describe, expect, it, vi } from "vitest";
import { useDesktopServices } from "../../../src/frontend/src/api/useDesktopServices";
import { ServiceUnavailable } from "../../../src/frontend/src/components/ServiceUnavailable";
import type { ServicesState } from "../../../src/frontend/src/lib/desktopBridge";

let root: Root | undefined;
afterEach(async () => {
  if (root) await act(async () => root?.unmount());
  root = undefined;
  document.body.replaceChildren();
});

function render(element: Parameters<Root["render"]>[0]) {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  const container = document.createElement("div");
  document.body.append(container);
  root = createRoot(container);
  return act(async () => root!.render(element));
}

describe("desktop service recovery", () => {
  it("cancels in-flight Hub queries and drops stale data while retaining Studio data", async () => {
    let state: ServicesState = {
      hub: {
        status: "ready",
        baseUrl: "http://127.0.0.1:41001",
        apiToken: "hub-token",
        diagnostics: "",
      },
      studio: {
        status: "ready",
        baseUrl: "http://127.0.0.1:41002",
        apiToken: "studio-token",
        diagnostics: "",
      },
    };
    let emit!: (value: ServicesState) => void;
    const unsubscribe = vi.fn();
    const restart = vi.fn(async () => state);
    vi.stubGlobal(
      "window",
      Object.assign(window, {
        suxuanDesktop: {
          services: {
            getState: async () => state,
            onStateChange(listener: typeof emit) {
              emit = listener;
              return unsubscribe;
            },
            restart,
          },
        },
      }),
    );
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    let services!: ReturnType<typeof useDesktopServices>;
    function Probe() {
      services = useDesktopServices();
      return createElement("span", null, services.state.hub.status);
    }
    await render(
      createElement(QueryClientProvider, { client }, createElement(Probe)),
    );
    client.setQueryData(["node"], { person: "old-node" });
    client.setQueryData(["avatar", "old-media"], "old-avatar");
    client.setQueryData(["studio", "health"], "studio-online");
    let signal!: AbortSignal;
    const pending = client
      .fetchQuery({
        queryKey: ["tasks"],
        queryFn: ({ signal: incoming }) => {
          signal = incoming;
          return new Promise((_resolve, reject) => {
            signal.addEventListener("abort", () => reject(signal.reason));
          });
        },
      })
      .catch((error: unknown) => error);

    state = {
      ...state,
      hub: { ...state.hub, status: "failed", diagnostics: "Hub exited" },
    };
    await act(async () => emit(state));
    expect(signal.aborted).toBe(true);
    expect(await pending).toBeInstanceOf(Error);
    expect(client.getQueryData(["node"])).toBeUndefined();
    expect(client.getQueryData(["avatar", "old-media"])).toBeUndefined();
    expect(client.getQueryData(["tasks"])).toBeUndefined();
    expect(client.getQueryData(["studio", "health"])).toBe("studio-online");
    expect(services.state.hub.status).toBe("failed");
    expect(services.state.studio.status).toBe("ready");

    await services.restart("hub");
    expect(restart).toHaveBeenCalledExactlyOnceWith("hub");
    state = {
      ...state,
      hub: {
        ...state.hub,
        status: "ready",
        baseUrl: "http://127.0.0.1:42001",
        apiToken: "new-token",
        diagnostics: "",
      },
    };
    await act(async () => emit(state));
    expect(document.body.textContent).toBe("ready");
    expect(services.state.hub.apiToken).toBe("new-token");
    await act(async () => root?.unmount());
    root = undefined;
    expect(unsubscribe).toHaveBeenCalledOnce();
    client.clear();
  });

  it("shows diagnostics and a working retry action without hiding a retry failure", async () => {
    const restart = vi.fn().mockRejectedValue(new Error("port still in use"));
    await render(
      createElement(ServiceUnavailable, {
        service: {
          status: "failed",
          baseUrl: "",
          apiToken: "",
          diagnostics: "Hub exited: 39192 in use",
        },
        restart,
      }),
    );
    expect(document.querySelector('[role="alert"]')?.textContent).toContain(
      "跨机服务暂不可用",
    );
    expect(document.querySelector("pre")?.textContent).toBe(
      "Hub exited: 39192 in use",
    );
    await act(async () => document.querySelector("button")!.click());
    expect(restart).toHaveBeenCalledOnce();
    expect(document.body.textContent).toContain("port still in use");
    expect(document.querySelector("button")!.disabled).toBe(false);
  });
});
