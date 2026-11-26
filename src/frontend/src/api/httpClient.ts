import type { ApiEnvelope } from "../types/api";

export const API_BASE = import.meta.env.VITE_RELAYA_API_BASE ?? "/api/v1";

function getApiToken(): string | undefined {
  return (
    (window as typeof window & { __RELAYA_API_TOKEN__?: string })
      .__RELAYA_API_TOKEN__ ?? import.meta.env.VITE_RELAYA_API_TOKEN
  );
}

export function applyAuthorization(headers: Headers): void {
  const token = getApiToken();
  if (token) headers.set("Authorization", `Bearer ${token}`);
}

export class DesktopApiError extends Error {
  constructor(
    message: string,
    readonly code: number,
    readonly status: number,
    readonly requestId?: string,
  ) {
    super(message);
    this.name = "DesktopApiError";
  }
}

export interface JsonRequestOptions extends Omit<RequestInit, "body"> {
  body?: unknown;
  idempotencyKey?: string;
  revision?: number;
}

export async function requestJson<T>(
  path: string,
  options: JsonRequestOptions = {},
): Promise<T> {
  const { body, revision, idempotencyKey, ...init } = options;
  const headers = new Headers(options.headers);
  headers.set("Accept", "application/json");
  if (body !== undefined) headers.set("Content-Type", "application/json");
  if (idempotencyKey) headers.set("Idempotency-Key", idempotencyKey);
  if (revision !== undefined) headers.set("If-Match", `"${revision}"`);
  applyAuthorization(headers);

  const response = await fetch(`${API_BASE}${path}`, {
    ...init,
    headers,
    body: body === undefined ? undefined : JSON.stringify(body),
  });

  let payload: ApiEnvelope<T>;
  try {
    payload = await response.json();
  } catch {
    throw new DesktopApiError(
      `RelayA 返回了无效响应（HTTP ${response.status}）`,
      response.status,
      response.status,
    );
  }
  if (!response.ok || payload.code !== 0) {
    throw new DesktopApiError(
      payload.message || "RelayA 请求失败",
      payload.code,
      response.status,
      payload.request_id,
    );
  }

  return payload.data;
}

export function fetchAuthorized(
  path: string,
  init: RequestInit = {},
): Promise<Response> {
  const headers = new Headers(init.headers);
  applyAuthorization(headers);
  return fetch(`${API_BASE}${path}`, { ...init, headers });
}
