import {
  getDesktopBridge,
  type ServiceName,
  type ServiceState,
  type ServicesState,
} from "../lib/desktopBridge";

export interface ServiceConnection {
  apiBase: string;
  apiToken: string;
}

const apiPaths = { hub: "/api/v1", studio: "/api/studio/v1" } as const;

function browserConnection(service: ServiceName): ServiceConnection {
  const injectedToken = (
    window as typeof window & { __SUXUAN_API_TOKEN__?: string }
  ).__SUXUAN_API_TOKEN__;
  return service === "hub"
    ? {
        apiBase: import.meta.env.VITE_SUXUAN_API_BASE ?? apiPaths.hub,
        apiToken: injectedToken ?? import.meta.env.VITE_SUXUAN_API_TOKEN ?? "",
      }
    : {
        apiBase: import.meta.env.VITE_SUXUAN_STUDIO_API_BASE ?? apiPaths.studio,
        apiToken: import.meta.env.VITE_SUXUAN_STUDIO_API_TOKEN ?? "",
      };
}

export function initialServicesState(): ServicesState {
  const status = getDesktopBridge()?.services ? "starting" : "ready";
  const state = (): ServiceState => ({
    status,
    baseUrl: "",
    apiToken: "",
    diagnostics: "",
  });
  return { hub: state(), studio: state() };
}

export class ServiceUnavailableError extends Error {
  constructor(
    readonly service: ServiceName,
    state: ServiceState,
  ) {
    super(
      state.diagnostics ||
        (service === "hub" ? "跨机服务尚未就绪" : "工作台服务尚未就绪"),
    );
    this.name = "ServiceUnavailableError";
  }
}

export function connectionFromState(
  service: ServiceName,
  state: ServiceState,
): ServiceConnection {
  if (state.status !== "ready")
    throw new ServiceUnavailableError(service, state);
  const url = new URL(state.baseUrl);
  if (
    url.protocol !== "http:" ||
    !["127.0.0.1", "localhost", "[::1]"].includes(url.hostname) ||
    url.username ||
    url.password ||
    url.pathname !== "/" ||
    url.search ||
    url.hash ||
    !state.apiToken
  ) {
    throw new Error("本机服务连接信息无效");
  }
  return {
    apiBase: `${url.origin}${apiPaths[service]}`,
    apiToken: state.apiToken,
  };
}

export async function getServiceConnection(
  service: ServiceName,
): Promise<ServiceConnection> {
  const services = getDesktopBridge()?.services;
  if (!services) return browserConnection(service);
  return connectionFromState(service, (await services.getState())[service]);
}

export function subscribeServices(
  listener: (state: ServicesState) => void,
): () => void {
  const services = getDesktopBridge()?.services;
  if (!services) {
    listener(initialServicesState());
    return () => {};
  }
  let active = true;
  let receivedUpdate = false;
  const unsubscribe = services.onStateChange((state) => {
    receivedUpdate = true;
    if (active) listener(state);
  });
  void services.getState().then(
    (state) => {
      if (active && !receivedUpdate) listener(state);
    },
    (error: unknown) => {
      if (!active || receivedUpdate) return;
      const failed: ServiceState = {
        status: "failed",
        baseUrl: "",
        apiToken: "",
        diagnostics:
          error instanceof Error ? error.message : "无法读取本机服务状态",
      };
      listener({ hub: failed, studio: { ...failed } });
    },
  );
  return () => {
    active = false;
    unsubscribe();
  };
}

export function fetchConnection(
  connection: ServiceConnection,
  path: string,
  init: RequestInit = {},
): Promise<Response> {
  const headers = new Headers(init.headers);
  if (connection.apiToken) {
    headers.set("Authorization", `Bearer ${connection.apiToken}`);
  }
  return fetch(`${connection.apiBase}${path}`, { ...init, headers });
}

function createServiceClient(service: ServiceName) {
  return Object.freeze({
    async fetch(path: string, init: RequestInit = {}) {
      const connection = await getServiceConnection(service);
      if (init.signal?.aborted) throw init.signal.reason;
      return fetchConnection(connection, path, init);
    },
  });
}

// The clients hold no mutable credentials; every request reads the current IPC state.
export const serviceClients = Object.freeze({
  hub: createServiceClient("hub"),
  studio: createServiceClient("studio"),
});
