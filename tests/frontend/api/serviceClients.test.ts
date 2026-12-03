import { afterEach, describe, expect, it, vi } from "vitest";
import type {
  DesktopServicesBridge,
  ServicesState,
} from "../../../src/frontend/src/lib/desktopBridge";
import {
  getServiceConnection,
  serviceClients,
  subscribeServices,
} from "../../../src/frontend/src/api/serviceClients";
import { desktopApi } from "../../../src/frontend/src/api/desktopApi";

function readyState(): ServicesState {
  return {
    hub: {
      status: "ready",
      baseUrl: "http://127.0.0.1:41001",
      apiToken: "hub-secret",
      diagnostics: "",
    },
    studio: {
      status: "ready",
      baseUrl: "http://127.0.0.1:41002",
      apiToken: "studio-secret",
      diagnostics: "",
    },
  };
}

function desktopBridge(getState: DesktopServicesBridge["getState"]) {
  const services = {
    getState,
    restart: vi.fn(),
    onStateChange: vi.fn<DesktopServicesBridge["onStateChange"]>(() => vi.fn()),
  };
  vi.stubGlobal("window", { suxuanDesktop: { services } });
  return services;
}

afterEach(() => vi.unstubAllEnvs());

describe("dynamic service clients", () => {
  it("routes Hub and Studio to independent origins and reads rotated credentials", async () => {
    let state = readyState();
    desktopBridge(async () => state);
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      status: 200,
      json: async () => ({ code: 0, data: { node: "local" } }),
    });
    vi.stubGlobal("fetch", fetchMock);

    await expect(desktopApi.getLocalNode()).resolves.toEqual({ node: "local" });
    await serviceClients.studio.fetch("/health");
    state = {
      ...state,
      hub: {
        ...state.hub,
        baseUrl: "http://127.0.0.1:42001",
        apiToken: "rotated-secret",
      },
    };
    await desktopApi.getLocalNode();

    expect(fetchMock.mock.calls.map(([url]) => url)).toEqual([
      "http://127.0.0.1:41001/api/v1/local-node",
      "http://127.0.0.1:41002/api/studio/v1/health",
      "http://127.0.0.1:42001/api/v1/local-node",
    ]);
    expect(
      fetchMock.mock.calls.map(([, init]) =>
        new Headers(init.headers).get("Authorization"),
      ),
    ).toEqual([
      "Bearer hub-secret",
      "Bearer studio-secret",
      "Bearer rotated-secret",
    ]);
  });

  it("keeps Studio usable when Hub fails and never falls back to the UI origin", async () => {
    const state = readyState();
    state.hub = { ...state.hub, status: "failed", diagnostics: "port in use" };
    desktopBridge(async () => state);
    const fetchMock = vi.fn().mockResolvedValue({ status: 200 });
    vi.stubGlobal("fetch", fetchMock);

    await expect(desktopApi.getLocalNode()).rejects.toThrow("port in use");
    expect(fetchMock).not.toHaveBeenCalled();
    await serviceClients.studio.fetch("/health");
    expect(fetchMock.mock.calls[0][0]).toBe(
      "http://127.0.0.1:41002/api/studio/v1/health",
    );
  });

  it("rejects untrusted or malformed IPC addresses before disclosing tokens", async () => {
    const state = readyState();
    desktopBridge(async () => state);
    const fetchMock = vi.fn();
    vi.stubGlobal("fetch", fetchMock);
    for (const baseUrl of [
      "https://outside.example",
      "http://127.0.0.1:41001/api",
      "http://user@127.0.0.1:41001",
      "http://127.0.0.1:41001?redirect=1",
    ]) {
      state.hub.baseUrl = baseUrl;
      await expect(desktopApi.getLocalNode()).rejects.toThrow(
        "本机服务连接信息无效",
      );
    }
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("retains browser development routing and separate Studio configuration", async () => {
    vi.stubGlobal("window", { __SUXUAN_API_TOKEN__: "injected-token" });
    vi.stubEnv("VITE_SUXUAN_API_BASE", "/dev/hub");
    vi.stubEnv("VITE_SUXUAN_API_TOKEN", "env-hub-token");
    vi.stubEnv(
      "VITE_SUXUAN_STUDIO_API_BASE",
      "http://localhost:43002/api/studio/v1",
    );
    vi.stubEnv("VITE_SUXUAN_STUDIO_API_TOKEN", "env-studio-token");
    await expect(getServiceConnection("hub")).resolves.toEqual({
      apiBase: "/dev/hub",
      apiToken: "injected-token",
    });
    await expect(getServiceConnection("studio")).resolves.toEqual({
      apiBase: "http://localhost:43002/api/studio/v1",
      apiToken: "env-studio-token",
    });
  });

  it("does not overwrite a live IPC update with a late initial snapshot", async () => {
    let resolveInitial!: (state: ServicesState) => void;
    const services = desktopBridge(
      () => new Promise((resolve) => (resolveInitial = resolve)),
    );
    const unsubscribe = vi.fn();
    let emit!: (state: ServicesState) => void;
    services.onStateChange.mockImplementation((listener) => {
      emit = listener;
      return unsubscribe;
    });
    const listener = vi.fn();
    const stop = subscribeServices(listener);
    const fresh = readyState();
    emit(fresh);
    resolveInitial({
      ...fresh,
      hub: { ...fresh.hub, status: "starting", apiToken: "stale-token" },
    });
    await Promise.resolve();
    expect(listener).toHaveBeenCalledExactlyOnceWith(fresh);
    stop();
    emit(fresh);
    expect(unsubscribe).toHaveBeenCalledOnce();
    expect(listener).toHaveBeenCalledOnce();
  });

  it("reports an IPC read failure instead of claiming the services are ready", async () => {
    desktopBridge(async () => {
      throw new Error("IPC disconnected");
    });
    const listener = vi.fn();
    const stop = subscribeServices(listener);
    await Promise.resolve();
    expect(listener).toHaveBeenCalledWith({
      hub: {
        status: "failed",
        baseUrl: "",
        apiToken: "",
        diagnostics: "IPC disconnected",
      },
      studio: {
        status: "failed",
        baseUrl: "",
        apiToken: "",
        diagnostics: "IPC disconnected",
      },
    });
    stop();
  });
});
