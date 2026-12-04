import { beforeEach, describe, expect, it, vi } from "vitest";

const fetchMock = vi.fn();

function jsonResponse(payload: unknown, status = 200) {
  return {
    ok: status >= 200 && status < 300,
    status,
    json: vi.fn().mockResolvedValue(payload),
  };
}

async function loadApi() {
  vi.resetModules();
  vi.stubGlobal("window", { __SUXUAN_API_TOKEN__: "test-token" });
  vi.stubGlobal("fetch", fetchMock);
  return import("../../../src/frontend/src/api/desktopApi");
}

describe("desktopApi", () => {
  beforeEach(() => {
    fetchMock.mockReset();
  });

  it("lets the Hub choose discovery providers, including newly registered ones", async () => {
    fetchMock.mockResolvedValue(
      jsonResponse({ code: 0, data: { results: [] } }),
    );
    const { desktopApi } = await loadApi();
    await desktopApi.detectAgents();
    await desktopApi.detectAgents(["external-cli"]);
    const [[url, first], [, second]] = fetchMock.mock.calls;
    expect(url).toBe("/api/v1/agent-detections");
    expect(first.method).toBe("POST");
    expect(JSON.parse(first.body)).toEqual({ agent_types: [] });
    expect(JSON.parse(second.body)).toEqual({ agent_types: ["external-cli"] });
  });

  it("sends the execution project, revision and idempotency contracts", async () => {
    fetchMock.mockResolvedValue(
      jsonResponse({ code: 0, message: "", data: { id: "task-1" } }),
    );
    const { desktopApi } = await loadApi();

    await expect(
      desktopApi.startTask("task/1", "agent-1", "/work/project", 7),
    ).resolves.toEqual({ id: "task-1" });

    const [url, options] = fetchMock.mock.calls[0] as [string, RequestInit];
    const headers = new Headers(options.headers);
    expect(url).toBe("/api/v1/tasks/task%2F1/attempts");
    expect(options.method).toBe("POST");
    expect(JSON.parse(String(options.body))).toEqual({
      agent_id: "agent-1",
      local_project_path: "/work/project",
    });
    expect(headers.get("Authorization")).toBe("Bearer test-token");
    expect(headers.get("If-Match")).toBe('"7"');
    expect(headers.get("Idempotency-Key")).toBe(
      "desktop-task-execute-task/1-7",
    );
  });

  it("turns an API failure envelope into a typed error", async () => {
    fetchMock.mockResolvedValue(
      jsonResponse(
        {
          code: 10003,
          message: "invalid local session credential",
          data: null,
          request_id: "req-1",
        },
        401,
      ),
    );
    const { DesktopApiError, desktopApi } = await loadApi();

    const error = await desktopApi.getLocalNode().catch((value) => value);
    expect(error).toBeInstanceOf(DesktopApiError);
    expect(error).toMatchObject({
      code: 10003,
      status: 401,
      requestId: "req-1",
      message: "invalid local session credential",
    });
  });

  it("does not pretend a browser has the native project picker", async () => {
    const { desktopApi } = await loadApi();

    await expect(desktopApi.selectProjectDirectory()).rejects.toThrow(
      "native project directory picker is unavailable",
    );
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("preserves transport errors when the server returns non-JSON", async () => {
    fetchMock.mockResolvedValue({
      ok: false,
      status: 502,
      json: () => Promise.reject(new SyntaxError("not JSON")),
    });
    const { desktopApi } = await loadApi();
    await expect(desktopApi.getLocalNode()).rejects.toMatchObject({
      status: 502,
    });
  });

  it("loads protected avatar media using the local session credential", async () => {
    const blob = new Blob(["avatar"], { type: "image/png" });
    fetchMock.mockResolvedValue({ ok: true, blob: async () => blob });
    const { desktopApi } = await loadApi();
    await expect(desktopApi.getAvatar("/api/v1/media/avatar-1")).resolves.toBe(
      blob,
    );
    expect(fetchMock.mock.calls[0][0]).toBe("/api/v1/media/avatar-1");
    expect(
      new Headers(fetchMock.mock.calls[0][1].headers).get("Authorization"),
    ).toBe("Bearer test-token");
  });

  it("parses SSE frames split across CRLF boundaries and multiline data", async () => {
    const encoder = new TextEncoder();
    const chunks = [
      "id: 1\r",
      '\ndata: {"code":0,\r',
      '\ndata: "data":{"type":"task.updated","id":"event-1"}}\r\n\r',
      "\n",
    ];
    fetchMock.mockResolvedValue({
      ok: true,
      body: new ReadableStream({
        start(controller) {
          chunks.forEach((chunk) => controller.enqueue(encoder.encode(chunk)));
        },
      }),
    });
    const { desktopApi } = await loadApi();
    const onError = vi.fn();
    let stop: () => void;
    const event = await new Promise((resolve) => {
      stop = desktopApi.subscribe((value) => {
        stop();
        resolve(value);
      }, onError);
    });
    expect(event).toMatchObject({ type: "task.updated", id: "event-1" });
    expect(onError).not.toHaveBeenCalled();
  });
});
